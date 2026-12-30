// 檔案用途：原生 Chrome DevTools Protocol（chromedp）YouTube Studio 登入與自動上傳模組。
// 運作方式：
//   - 完全不依賴 Playwright 或 Node.js，直接透過 Go `chromedp` 控制使用者本機 Chrome / Edge / Chromium。
//   - 每個帳號使用獨立的 `UserDataDir` Profile，因此可同時維護多個 YouTube 頻道的登入狀態。
//   - 上傳流程針對 YouTube Studio（Polymer / Web Components）大量使用 Shadow DOM 的特性：
//     1. 透過 `dom.Enable()` + `dom.GetDocument().WithDepth(-1).WithPierce(true)` 遞迴穿透 Shadow Root
//        尋找 `<input type="file">`，再呼叫 `dom.SetFileInputFiles` 直接送出影片檔。
//     2. 所有表單填寫（標題、說明、兒童選項、標籤、下一步、隱私權、發布/儲存按鈕）皆透過自訂
//        `deepQuery` JS 遞迴搜尋 Shadow DOM 並模擬真實點擊與輸入。
//     3. 偽裝與作業系統一致的標準桌面 Chrome User-Agent，避免無頭模式被擋在「不支援的瀏覽器」提示頁。
package youtube

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"

	"github.com/sys9712/TubeRelay/internal/binaries"
	"github.com/sys9712/TubeRelay/internal/models"
)

// jsQuote 以 JSON 字串編碼安全跳脫 JavaScript 字串常值，並額外跳脫 U+2028/U+2029 行分隔符。
func jsQuote(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	out := string(b)
	out = strings.ReplaceAll(out, "\u2028", `\u2028`)
	out = strings.ReplaceAll(out, "\u2029", `\u2029`)
	return out
}

var (
	// reChannelID 從 YouTube Studio 網址擷取頻道 ID（例如 UCxxxxxxxx）。
	reChannelID = regexp.MustCompile(`studio\.youtube\.com/channel/([A-Za-z0-9_-]+)`)
	// reVideoID 從頁面的分享連結（youtu.be / watch?v= / shorts/）擷取 11 碼影片 ID。
	reVideoID = regexp.MustCompile(`(?:youtu\.be/|youtube\.com/watch\?v=|youtube\.com/shorts/)([A-Za-z0-9_-]{11})`)
	// rePercent 從上傳進度標籤（如「已上傳 42%」）擷取百分比數字。
	rePercent = regexp.MustCompile(`(\d{1,3})\s*%`)
)

// desktopChromeUserAgent 回傳與目前作業系統相符的標準桌面 Chrome User-Agent，避免 HeadlessChrome 被 YouTube 阻擋。
func desktopChromeUserAgent() string {
	switch runtime.GOOS {
	case "windows":
		return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	case "darwin":
		return "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	default:
		return "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	}
}

// buildChromedpAllocator 建立 chromedp 瀏覽器啟動器，設定獨立 Profile 目錄、反自動化偵測旗標與是否無頭模式。
func buildChromedpAllocator(parent context.Context, profileDir, configuredBrowser string, headless bool) (context.Context, context.CancelFunc, error) {
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		return nil, nil, err
	}
	exe := binaries.FindBrowser(configuredBrowser)
	if exe == "" {
		return nil, nil, fmt.Errorf("找不到可用的 Chrome / Edge / Chromium 瀏覽器，請安裝或於「設定」指定路徑")
	}

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(exe),
		chromedp.UserDataDir(profileDir),
		chromedp.UserAgent(desktopChromeUserAgent()),
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
		chromedp.Flag("enable-automation", false),
		chromedp.Flag("no-first-run", true),
		chromedp.Flag("no-default-browser-check", true),
		chromedp.WindowSize(1280, 860),
	)
	if headless {
		opts = append(opts, chromedp.Flag("headless", "new"))
	} else {
		opts = append(opts, chromedp.Flag("headless", false))
	}
	allocCtx, cancel := chromedp.NewExecAllocator(parent, opts...)
	return allocCtx, cancel, nil
}

// walkFindFileInput 遞迴走訪完整 DOM 樹（包含 ShadowRoots 與 iframe ContentDocument）尋找 `<input type="file">` 節點。
func walkFindFileInput(n *cdp.Node) cdp.NodeID {
	if n == nil {
		return 0
	}
	if strings.EqualFold(n.LocalName, "input") || strings.EqualFold(n.NodeName, "INPUT") {
		for i := 0; i+1 < len(n.Attributes); i += 2 {
			if strings.EqualFold(n.Attributes[i], "type") && strings.EqualFold(n.Attributes[i+1], "file") {
				return n.NodeID
			}
		}
	}
	for _, sr := range n.ShadowRoots {
		if id := walkFindFileInput(sr); id != 0 {
			return id
		}
	}
	if n.ContentDocument != nil {
		if id := walkFindFileInput(n.ContentDocument); id != 0 {
			return id
		}
	}
	for _, ch := range n.Children {
		if id := walkFindFileInput(ch); id != 0 {
			return id
		}
	}
	return 0
}

// findShadowFileInputNodeID 啟用 CDP DOM 域並穿透 Shadow DOM 取得檔案上傳輸入框的 NodeID。
func findShadowFileInputNodeID(ctx context.Context) cdp.NodeID {
	var found cdp.NodeID
	_ = chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		_ = dom.Enable().Do(c)
		root, err := dom.GetDocument().WithDepth(-1).WithPierce(true).Do(c)
		if err != nil {
			return err
		}
		found = walkFindFileInput(root)
		return nil
	}))
	return found
}

// hasYouTubeAuthCookies 檢查目前瀏覽器工作階段是否已持有 Google/YouTube 登入驗證 Cookie。
func hasYouTubeAuthCookies(ctx context.Context) bool {
	var cookies []*network.Cookie
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(c context.Context) error {
		var err error
		cookies, err = network.GetCookies().Do(c)
		return err
	})); err != nil {
		return false
	}
	for _, c := range cookies {
		dom := strings.ToLower(c.Domain)
		if strings.Contains(dom, "youtube.com") || strings.Contains(dom, "google.com") {
			switch c.Name {
			case "SAPISID", "__Secure-3PAPISID", "LOGIN_INFO", "HSID", "SSID":
				return true
			}
		}
	}
	return false
}

// AuthorizeBrowserAccount 以可見視窗啟動本機瀏覽器開啟 YouTube Studio，等待使用者完成 Google 登入，
// 偵測到頻道 ID 與登入 Cookie 後自動擷取頻道名稱並保存獨立 Profile。
func (m *AccountManager) AuthorizeBrowserAccount(
	ctx context.Context,
	customLabel, existingAccountID, configuredBrowser string,
) (models.YouTubeAccount, error) {
	var target models.YouTubeAccount
	if existingAccountID != "" {
		if acc, ok := m.GetAccount(existingAccountID); ok {
			target = *acc
		}
	}
	isNew := target.AccountID == ""
	if isNew {
		target = models.YouTubeAccount{
			AccountID: newID(6),
			AuthMode:  "browser",
		}
	}
	profilePath := m.ProfilePath(target)
	target.ProfileDir = profilePath
	target.AuthMode = "browser"

	allocCtx, cancelAlloc, err := buildChromedpAllocator(ctx, profilePath, configuredBrowser, false)
	if err != nil {
		return models.YouTubeAccount{}, err
	}
	defer cancelAlloc()

	tabCtx, cancelTab := chromedp.NewContext(allocCtx)
	defer cancelTab()

	_ = chromedp.Run(tabCtx, chromedp.Navigate("https://studio.youtube.com"))

	deadline := time.Now().Add(5 * time.Minute)
	sawCookies := false
	bestCID := ""
	bestTitle := ""
	var studioSince time.Time

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			break
		}
		var curURL, curTitle, jsCID, jsName string
		err := chromedp.Run(tabCtx,
			chromedp.Location(&curURL),
			chromedp.Title(&curTitle),
		)
		if err != nil {
			// 使用者手動關閉瀏覽器視窗
			break
		}
		if hasYouTubeAuthCookies(tabCtx) {
			sawCookies = true
		}

		if !strings.Contains(curURL, "accounts.google.com") {
			if m := reChannelID.FindStringSubmatch(curURL); m != nil {
				bestCID = m[1]
			}
			_ = chromedp.Run(tabCtx,
				chromedp.Evaluate(`(window.ytcfg && window.ytcfg.get && (window.ytcfg.get("CHANNEL_ID") || "")) || ""`, &jsCID),
				chromedp.Evaluate(`(document.querySelector("#entity-name") && document.querySelector("#entity-name").innerText.trim()) || ""`, &jsName),
			)
			if bestCID == "" && strings.TrimSpace(jsCID) != "" {
				bestCID = strings.TrimSpace(jsCID)
			}
			if strings.TrimSpace(jsName) != "" {
				bestTitle = strings.TrimSpace(jsName)
			} else if clean := strings.TrimSpace(strings.ReplaceAll(curTitle, " - YouTube Studio", "")); clean != "" && !strings.EqualFold(clean, "YouTube Studio") {
				bestTitle = clean
			}

			if strings.Contains(curURL, "studio.youtube.com/channel/") && bestCID != "" {
				time.Sleep(1500 * time.Millisecond)
				break
			}
			if strings.Contains(curURL, "studio.youtube.com") && sawCookies {
				if studioSince.IsZero() {
					studioSince = time.Now()
				} else if time.Since(studioSince) >= 3*time.Second {
					break
				}
			}
		}
		time.Sleep(1 * time.Second)
	}

	if !sawCookies && bestCID == "" {
		if isNew {
			_ = os.RemoveAll(profilePath)
		}
		return models.YouTubeAccount{}, fmt.Errorf("尚未偵測到 YouTube 登入狀態（視窗已關閉或逾時），請登入完成並進入 YouTube Studio 後再關閉視窗")
	}

	if bestTitle == "" {
		if bestCID != "" {
			bestTitle = "YouTube 頻道 (" + bestCID[:min(8, len(bestCID))] + ")"
		} else {
			bestTitle = "YouTube 帳號"
		}
	}
	target.ChannelID = bestCID
	target.ChannelTitle = bestTitle
	if strings.TrimSpace(customLabel) != "" {
		target.CustomLabel = strings.TrimSpace(customLabel)
	}
	return m.upsertAccount(target)
}

// uploadViaBrowserCDP 載入已登入的獨立瀏覽器 Profile，自動完成 YouTube Studio 上傳精靈的每個步驟：
//   1. 開啟上傳網址並偵測是否遇到「驗證您的身分」或「不支援瀏覽器」提示頁。
//   2. 穿透 Shadow DOM 定位 `<input type="file">` 並送出本機影片檔案。
//   3. 填寫標題、說明、是否為兒童專屬內容與標籤，連按 3 次「繼續」切換至瀏覽權限頁。
//   4. 選擇指定隱私權（PRIVATE / UNLISTED / PUBLIC），輪詢進度標籤直到上傳完畢。
//   5. 點擊「儲存 / 發布」按鈕，擷取最終 YouTube 影片 ID 與觀看網址。
func uploadViaBrowserCDP(
	ctx context.Context,
	profileDir, channelID, videoPath string,
	opts models.UploadOptions,
	fallbackTitle, fallbackDesc string,
	fallbackTags []string,
	configuredBrowser string,
	headless bool,
	onProgress func(float64, string),
	onLog func(string),
) (string, string, string, error) {
	logf := func(msg string) {
		if onLog != nil {
			onLog("[YouTube 瀏覽器] " + msg)
		}
	}

	if _, err := os.Stat(videoPath); err != nil {
		return "", "", "", fmt.Errorf("找不到要上傳的影片：%w", err)
	}
	absVideo, err := filepath.Abs(videoPath)
	if err != nil {
		absVideo = videoPath
	}

	title := strings.TrimSpace(opts.TitleOverride)
	if title == "" {
		title = strings.TrimSpace(fallbackTitle)
	}
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
	}
	if len([]rune(title)) > 100 {
		title = string([]rune(title)[:100])
	}
	desc := strings.TrimSpace(opts.Description)
	if desc == "" {
		desc = strings.TrimSpace(fallbackDesc)
	}
	if len(opts.Tags) == 0 && len(fallbackTags) > 0 {
		opts.Tags = sanitizeYouTubeTags(fallbackTags)
	} else {
		opts.Tags = sanitizeYouTubeTags(opts.Tags)
	}

	logf(fmt.Sprintf("啟動本機瀏覽器 Profile（headless=%v）...", headless))
	allocCtx, cancelAlloc, err := buildChromedpAllocator(ctx, profileDir, configuredBrowser, headless)
	if err != nil {
		return "", "", "", err
	}
	defer cancelAlloc()

	tabCtx, cancelTab := chromedp.NewContext(allocCtx)
	defer cancelTab()

	uploadURL := "https://studio.youtube.com"
	if channelID != "" {
		uploadURL = fmt.Sprintf("https://studio.youtube.com/channel/%s/videos/upload?d=ud", channelID)
	}
	logf("開啟 YouTube Studio：" + uploadURL)
	if onProgress != nil {
		onProgress(2, "開啟 YouTube Studio")
	}
	if err := chromedp.Run(tabCtx, chromedp.Navigate(uploadURL)); err != nil {
		return "", "", "", fmt.Errorf("無法開啟 YouTube Studio：%w", err)
	}

	// Wait for file input (piercing Shadow DOM) or detect identity verification
	waitDur := 120 * time.Second
	if headless {
		waitDur = 30 * time.Second
	}
	deadline := time.Now().Add(waitDur)
	notifiedVerify := false
	var fileNodeID cdp.NodeID

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return "", "", "", ctx.Err()
		}
		var curURL string
		var needsVerify bool
		_ = chromedp.Run(tabCtx,
			chromedp.Location(&curURL),
			chromedp.Evaluate(`(() => {
				const txt = (document.body && document.body.innerText) || "";
				return /驗證您的身分|Verify it.?s you|確認這是您本人|Proceed to verify/i.test(txt);
			})()`, &needsVerify),
		)

		if strings.Contains(strings.ToLower(curURL), "accounts.google.com") || strings.Contains(strings.ToLower(curURL), "reauth") || needsVerify {
			if headless {
				return "", "", "", fmt.Errorf("YouTube 要求「驗證您的身分」，無頭模式無法手動驗證。請在「設定」關閉無頭模式，或改用免費的「官方 API 模式」")
			}
			if !notifiedVerify {
				logf("偵測到 YouTube「驗證您的身分」畫面，請在瀏覽器視窗完成驗證，完成後將自動繼續上傳...")
				if onProgress != nil {
					onProgress(5, "等待瀏覽器完成身分驗證...")
				}
				notifiedVerify = true
			}
			time.Sleep(1500 * time.Millisecond)
			continue
		}

		if id := findShadowFileInputNodeID(tabCtx); id != 0 {
			fileNodeID = id
			break
		}

		// Auto-click "直接前往 YOUTUBE 工作室" / "SKIP TO YOUTUBE STUDIO" if shown,
		// or click upload/create button (piercing Shadow DOM) if upload modal isn't open yet
		_ = chromedp.Run(tabCtx, chromedp.Evaluate(`(() => {
			for (const a of document.querySelectorAll('a, button')) {
				const t = (a.innerText || '').trim();
				if (/直接前往\s*YOUTUBE\s*工作室|SKIP\s*TO\s*YOUTUBE\s*STUDIO|CONTINUE\s*TO\s*STUDIO/i.test(t)) {
					a.click();
					return true;
				}
			}
			function deepQuery(root, sel) {
				const direct = root.querySelector(sel);
				if (direct) return direct;
				for (const el of root.querySelectorAll('*')) {
					if (el.shadowRoot) {
						const found = deepQuery(el.shadowRoot, sel);
						if (found) return found;
					}
				}
				return null;
			}
			const up = deepQuery(document, '#upload-icon, ytcp-icon-button#upload-icon');
			if (up) { up.click(); return true; }
			const cr = deepQuery(document, '#create-icon, ytcp-button#create-icon');
			if (cr) { cr.click(); setTimeout(() => {
				const item = deepQuery(document, '#text-item-0, tp-yt-paper-item[test-id="upload-beta"]');
				if (item) item.click();
			}, 600); return true; }
			return false;
		})()`, nil))

		time.Sleep(1 * time.Second)
	}

	if fileNodeID == 0 {
		var curURL, curTitle, bodySnippet string
		var pngBuf []byte
		_ = chromedp.Run(tabCtx,
			chromedp.Location(&curURL),
			chromedp.Title(&curTitle),
			chromedp.Evaluate(`((document.body && document.body.innerText) || "").replace(/\s+/g, " ").trim().slice(0, 260)`, &bodySnippet),
			chromedp.CaptureScreenshot(&pngBuf),
		)
		debugPath := filepath.Join(filepath.Dir(profileDir), "last_upload_debug.png")
		if len(pngBuf) > 0 {
			_ = os.WriteFile(debugPath, pngBuf, 0o600)
			logf("已儲存畫面截圖供診斷：" + debugPath)
		}
		if bodySnippet != "" {
			logf("頁面文字摘要：" + bodySnippet)
		}
		return "", "", "", fmt.Errorf("找不到 YouTube Studio 上傳欄位（頁面：%s | %s | 摘要：%s）。建議取消無頭模式查看畫面，或改用免費「官方 API 模式」最穩定", curTitle, curURL, bodySnippet)
	}

	logf("送出影片檔案：" + filepath.Base(absVideo))
	if err := chromedp.Run(tabCtx, chromedp.ActionFunc(func(c context.Context) error {
		return dom.SetFileInputFiles([]string{absVideo}).WithNodeID(fileNodeID).Do(c)
	})); err != nil {
		return "", "", "", fmt.Errorf("送出影片檔案失敗：%w", err)
	}
	if onProgress != nil {
		onProgress(10, "已送出影片檔，等待詳情表單")
	}

	const deepQueryJS = `
		function deepQuery(root, sel) {
			try {
				const direct = root.querySelector(sel);
				if (direct) return direct;
			} catch (e) {}
			for (const el of root.querySelectorAll('*')) {
				if (el.shadowRoot) {
					const found = deepQuery(el.shadowRoot, sel);
					if (found) return found;
				}
			}
			return null;
		}
	`

	// Wait up to 45s for title textbox (piercing Shadow DOM)
	titleSel := `#title-textarea #textbox[contenteditable="true"], ytcp-social-suggestions-textbox#title-textarea #textbox, #textbox[contenteditable="true"]`
	titleDeadline := time.Now().Add(45 * time.Second)
	titleReady := false
	for time.Now().Before(titleDeadline) {
		if ctx.Err() != nil {
			return "", "", "", ctx.Err()
		}
		var found bool
		_ = chromedp.Run(tabCtx, chromedp.Evaluate(fmt.Sprintf(`(() => {
			%s
			const el = deepQuery(document, %s);
			return !!(el && el.offsetParent !== null);
		})()`, deepQueryJS, jsQuote(titleSel)), &found))
		if found {
			titleReady = true
			break
		}
		time.Sleep(800 * time.Millisecond)
	}
	if !titleReady {
		var bodySnippet string
		_ = chromedp.Run(tabCtx, chromedp.Evaluate(`((document.body && document.body.innerText) || "").replace(/\s+/g, " ").trim().slice(0, 260)`, &bodySnippet))
		return "", "", "", fmt.Errorf("等待影片詳情表單逾時（摘要：%s）", bodySnippet)
	}

	logf("填寫標題、說明、標籤與隱私權設定...")

	privVal := strings.ToUpper(opts.PrivacyStatus)
	if privVal == "" {
		privVal = "PRIVATE"
	}
	kidsName := "VIDEO_MADE_FOR_KIDS_NOT_MFK"
	if opts.MadeForKids {
		kidsName = "VIDEO_MADE_FOR_KIDS_MFK"
	}

	// Fill title, description, and Made for Kids via native contenteditable commands + Shadow DOM
	_ = chromedp.Run(tabCtx, chromedp.Evaluate(fmt.Sprintf(`(() => {
		%s
		const titleEl = deepQuery(document, %s);
		if (titleEl) {
			titleEl.focus();
			document.execCommand('selectAll', false, null);
			document.execCommand('insertText', false, %s);
		}
		if (%s !== "") {
			const descEl = deepQuery(document, '#description-textarea #textbox[contenteditable="true"]');
			if (descEl) {
				descEl.focus();
				document.execCommand('selectAll', false, null);
				document.execCommand('insertText', false, %s);
			}
		}
		const kidsBtn = deepQuery(document, 'tp-yt-paper-radio-button[name="%s"]');
		if (kidsBtn) {
			kidsBtn.scrollIntoView({block: 'center'});
			const rc = (kidsBtn.shadowRoot && kidsBtn.shadowRoot.querySelector('#radioContainer')) || kidsBtn;
			rc.click();
			if (kidsBtn.getAttribute('aria-checked') !== 'true') kidsBtn.click();
		}
	})()`, deepQueryJS, jsQuote(titleSel), jsQuote(title), jsQuote(desc), jsQuote(desc), kidsName), nil))

	time.Sleep(1200 * time.Millisecond)

	// Fill Tags if provided
	if len(opts.Tags) > 0 {
		joinedTags := strings.Join(opts.Tags, ",")
		_ = chromedp.Run(tabCtx, chromedp.Evaluate(fmt.Sprintf(`(() => {
			%s
			const toggle = deepQuery(document, '#toggle-button');
			if (toggle) { toggle.scrollIntoView({block: 'center'}); toggle.click(); }
		})()`, deepQueryJS), nil))
		time.Sleep(700 * time.Millisecond)
		_ = chromedp.Run(tabCtx, chromedp.Evaluate(fmt.Sprintf(`(() => {
			%s
			const tagInput = deepQuery(document, '#tags-container input#text-input, ytcp-free-text-chip-bar input#text-input');
			if (tagInput) {
				tagInput.scrollIntoView({block: 'center'});
				tagInput.focus();
				tagInput.value = %s;
				tagInput.dispatchEvent(new Event('input', {bubbles: true, composed: true}));
				tagInput.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', code: 'Enter', keyCode: 13, bubbles: true, composed: true}));
			}
		})()`, deepQueryJS, jsQuote(joinedTags)), nil))
		time.Sleep(500 * time.Millisecond)
	}

	// Click Next x3 to reach Visibility (bounded 15s wait per step)
	for step := 1; step <= 3; step++ {
		if ctx.Err() != nil {
			return "", "", "", ctx.Err()
		}
		clicked := false
		stepDeadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(stepDeadline) {
			var ok bool
			_ = chromedp.Run(tabCtx, chromedp.Evaluate(fmt.Sprintf(`(() => {
				%s
				const btn = deepQuery(document, '#next-button');
				if (btn) {
					const inner = (btn.shadowRoot && btn.shadowRoot.querySelector('button')) || btn.querySelector('button') || btn;
					if (!btn.disabled && !inner.disabled && inner.offsetParent !== null) {
						inner.click();
						return true;
					}
				}
				return false;
			})()`, deepQueryJS), &ok))
			if ok {
				clicked = true
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		if !clicked {
			logf(fmt.Sprintf("第 %d 次「繼續」按鈕未找到，嘗試直接檢查瀏覽權限頁...", step))
			break
		}
		time.Sleep(1100 * time.Millisecond)
	}

	// Select visibility (PRIVATE / UNLISTED / PUBLIC) with 20s wait and aria-checked verification
	privSelected := false
	privDeadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(privDeadline) {
		var ok bool
		_ = chromedp.Run(tabCtx, chromedp.Evaluate(fmt.Sprintf(`(() => {
			%s
			const btn = deepQuery(document, 'tp-yt-paper-radio-button[name="%s"]');
			if (btn && btn.offsetParent !== null) {
				btn.scrollIntoView({block: 'center'});
				const rc = (btn.shadowRoot && btn.shadowRoot.querySelector('#radioContainer')) || btn;
				rc.click();
				if (btn.getAttribute('aria-checked') !== 'true') btn.click();
				return btn.getAttribute('aria-checked') === 'true' || btn.hasAttribute('checked');
			}
			return false;
		})()`, deepQueryJS, privVal), &ok))
		if ok {
			privSelected = true
			break
		}
		time.Sleep(600 * time.Millisecond)
	}
	if !privSelected {
		return "", "", "", fmt.Errorf("找不到隱私權選項 (%s)", privVal)
	}
	logf("已選擇隱私權：" + privVal + "，等待上傳進度完成...")

	// Monitor upload progress until finished uploading
	var videoID, videoURL string
	upDeadline := time.Now().Add(60 * time.Minute)
	lastLabel := ""
	readyTicks := 0
	for time.Now().Before(upDeadline) {
		if ctx.Err() != nil {
			return "", "", "", ctx.Err()
		}
		var href, label string
		var doneEnabled bool
		_ = chromedp.Run(tabCtx,
			chromedp.Evaluate(fmt.Sprintf(`(() => {
				%s
				const a = deepQuery(document, 'a.style-scope.ytcp-video-info, a[href*="youtu.be/"], a[href*="youtube.com/shorts/"]');
				return (a && a.getAttribute('href')) || '';
			})()`, deepQueryJS), &href),
			chromedp.Evaluate(fmt.Sprintf(`(() => {
				%s
				const s = deepQuery(document, 'span.progress-label, ytcp-video-upload-progress .progress-label');
				return (s && s.innerText && s.innerText.trim()) || '';
			})()`, deepQueryJS), &label),
			chromedp.Evaluate(fmt.Sprintf(`(() => {
				%s
				const b = deepQuery(document, '#done-button');
				return !!(b && !b.disabled && b.getAttribute('aria-disabled') !== 'true');
			})()`, deepQueryJS), &doneEnabled),
		)
		if videoID == "" && href != "" {
			if m := reVideoID.FindStringSubmatch(href); m != nil {
				videoID = m[1]
				videoURL = "https://www.youtube.com/watch?v=" + videoID
			}
		}
		if label != "" && label != lastLabel {
			lastLabel = label
			logf("狀態：" + label)
		}
		if m := rePercent.FindStringSubmatch(label); m != nil {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil && onProgress != nil {
				p := v
				if p > 98 {
					p = 98
				}
				onProgress(p, fmt.Sprintf("瀏覽器上傳中 %.0f%%", p))
			}
		}
		low := strings.ToLower(label)
		isUploading := strings.Contains(low, "uploading") || strings.Contains(low, "正在上傳") || strings.Contains(low, "上傳中")
		doneSignal := strings.Contains(low, "checks complete") || strings.Contains(low, "no issues") ||
			strings.Contains(low, "processing") || strings.Contains(low, "upload complete") ||
			strings.Contains(low, "完畢") || strings.Contains(low, "完成") ||
			strings.Contains(low, "未發現") || strings.Contains(low, "沒有發現") ||
			strings.Contains(low, "已上傳") || strings.Contains(low, "已處理") ||
			strings.Contains(low, "正在處理") || strings.Contains(low, "處理中") ||
			strings.Contains(low, "sd") || strings.Contains(low, "hd") || strings.Contains(low, "4k")

		if doneSignal && !isUploading {
			break
		}
		if doneEnabled && !isUploading {
			readyTicks++
			if readyTicks >= 2 {
				break
			}
		} else {
			readyTicks = 0
		}
		time.Sleep(2 * time.Second)
	}

	logf("點擊儲存 / 發布...")
	doneClicked := false
	doneDeadline := time.Now().Add(45 * time.Second)
	var lastDoneDiag string
	for time.Now().Before(doneDeadline) {
		if ctx.Err() != nil {
			return "", "", "", ctx.Err()
		}
		var diag string
		_ = chromedp.Run(tabCtx, chromedp.Evaluate(fmt.Sprintf(`(() => {
			%s
			function allElements(root, out = []) {
				for (const el of root.querySelectorAll('*')) {
					out.push(el);
					if (el.shadowRoot) allElements(el.shadowRoot, out);
				}
				return out;
			}
			// 1. Try #done-button and its inner <button>
			let b = deepQuery(document, '#done-button');
			if (b) {
				const inner = (b.shadowRoot && b.shadowRoot.querySelector('button')) || b.querySelector('button') || b;
				const isDis = !!(b.disabled || inner.disabled || b.getAttribute('aria-disabled') === 'true' || inner.getAttribute('aria-disabled') === 'true');
				if (!isDis) {
					inner.click();
					b.click();
					return 'CLICKED:#done-button';
				}
				return 'DISABLED:#done-button:' + (b.innerText || '').trim();
			}
			// 2. Fallback: find visible Save / Publish button by text
			for (const el of allElements(document)) {
				if (el.tagName === 'BUTTON' || el.tagName === 'YTCP-BUTTON') {
					const t = (el.innerText || el.getAttribute('aria-label') || '').trim();
					if (/^(儲存|發布|發佈|Save|Publish)$/i.test(t)) {
						const inner = (el.shadowRoot && el.shadowRoot.querySelector('button')) || el.querySelector('button') || el;
						const isDis = !!(el.disabled || inner.disabled || el.getAttribute('aria-disabled') === 'true' || inner.getAttribute('aria-disabled') === 'true');
						if (!isDis && inner.offsetParent !== null) {
							inner.click();
							return 'CLICKED:' + t;
						}
						return 'DISABLED:' + t;
					}
				}
			}
			return 'NOT_FOUND';
		})()`, deepQueryJS), &diag))
		lastDoneDiag = diag
		if strings.HasPrefix(diag, "CLICKED:") {
			doneClicked = true
			logf("已點擊發布/儲存按鈕 (" + diag + ")")
			break
		}
		time.Sleep(1 * time.Second)
	}
	if !doneClicked {
		var errHint string
		_ = chromedp.Run(tabCtx, chromedp.Evaluate(fmt.Sprintf(`(() => {
			%s
			const e = deepQuery(document, '.error-short, #error-message, ytcp-uploads-dialog .error');
			return (e && e.innerText && e.innerText.trim()) || '';
		})()`, deepQueryJS), &errHint))
		return "", "", "", fmt.Errorf("點擊發布/儲存按鈕失敗（狀態：%s | 提示：%s）", lastDoneDiag, errHint)
	}
	time.Sleep(3 * time.Second)

	if videoURL == "" {
		var href string
		_ = chromedp.Run(tabCtx, chromedp.Evaluate(fmt.Sprintf(`(() => {
			%s
			const a = deepQuery(document, 'a[href*="youtu.be/"], a[href*="youtube.com/watch"], a[href*="youtube.com/shorts/"]');
			return (a && a.getAttribute('href')) || '';
		})()`, deepQueryJS), &href))
		if m := reVideoID.FindStringSubmatch(href); m != nil {
			videoID = m[1]
			videoURL = "https://www.youtube.com/watch?v=" + videoID
		}
	}

	if onProgress != nil {
		onProgress(100, "上傳完成")
	}
	return videoID, videoURL, title, nil
}
