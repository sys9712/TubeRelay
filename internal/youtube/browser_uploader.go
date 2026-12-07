package youtube

import (
	"context"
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

var (
	reChannelID = regexp.MustCompile(`studio\.youtube\.com/channel/([A-Za-z0-9_-]+)`)
	reVideoID   = regexp.MustCompile(`(?:youtu\.be/|youtube\.com/watch\?v=|youtube\.com/shorts/)([A-Za-z0-9_-]{11})`)
	rePercent   = regexp.MustCompile(`(\d{1,3})\s*%`)
)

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

// AuthorizeBrowserAccount opens Chrome/Edge via native CDP (zero Playwright/Node.js) to log into YouTube Studio.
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
			// User manually closed the browser window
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

func uploadViaBrowserCDP(
	ctx context.Context,
	profileDir, channelID, videoPath string,
	opts models.UploadOptions,
	fallbackTitle, fallbackDesc, configuredBrowser string,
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

	// Wait for title textbox
	titleSel := `#title-textarea #textbox[contenteditable="true"]`
	if err := chromedp.Run(tabCtx, chromedp.WaitVisible(titleSel, chromedp.ByQuery)); err != nil {
		return "", "", "", fmt.Errorf("等待影片標題表單逾時：%w", err)
	}
	logf("填寫標題、說明與隱私權設定...")

	// Fill title, description, made-for-kids, and privacy via JS + clicks
	privVal := strings.ToUpper(opts.PrivacyStatus)
	if privVal == "" {
		privVal = "PRIVATE"
	}
	kidsName := "VIDEO_MADE_FOR_KIDS_NOT_MFK"
	if opts.MadeForKids {
		kidsName = "VIDEO_MADE_FOR_KIDS_MFK"
	}

	_ = chromedp.Run(tabCtx,
		chromedp.Click(titleSel, chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const el = document.querySelector(%q);
			if (el) { el.textContent = %q; el.dispatchEvent(new Event('input', {bubbles: true})); }
		})()`, titleSel, title), nil),
	)
	if desc != "" {
		descSel := `#description-textarea #textbox[contenteditable="true"]`
		_ = chromedp.Run(tabCtx, chromedp.Evaluate(fmt.Sprintf(`(() => {
			const el = document.querySelector(%q);
			if (el) { el.textContent = %q; el.dispatchEvent(new Event('input', {bubbles: true})); }
		})()`, descSel, desc), nil))
	}

	_ = chromedp.Run(tabCtx, chromedp.Click(fmt.Sprintf(`tp-yt-paper-radio-button[name="%s"]`, kidsName), chromedp.ByQuery))

	// Click Next x3 to reach Visibility
	for i := 0; i < 3; i++ {
		_ = chromedp.Run(tabCtx,
			chromedp.WaitVisible(`#next-button`, chromedp.ByQuery),
			chromedp.Click(`#next-button`, chromedp.ByQuery),
		)
		time.Sleep(900 * time.Millisecond)
	}

	// Select visibility
	privSel := fmt.Sprintf(`tp-yt-paper-radio-button[name="%s"]`, privVal)
	if err := chromedp.Run(tabCtx,
		chromedp.WaitVisible(privSel, chromedp.ByQuery),
		chromedp.Click(privSel, chromedp.ByQuery),
	); err != nil {
		return "", "", "", fmt.Errorf("設定隱私權失敗：%w", err)
	}

	// Monitor upload progress until finished
	var videoID, videoURL string
	upDeadline := time.Now().Add(60 * time.Minute)
	for time.Now().Before(upDeadline) {
		if ctx.Err() != nil {
			return "", "", "", ctx.Err()
		}
		var href, label string
		_ = chromedp.Run(tabCtx,
			chromedp.Evaluate(`(document.querySelector("a.style-scope.ytcp-video-info") && document.querySelector("a.style-scope.ytcp-video-info").getAttribute("href")) || ""`, &href),
			chromedp.Evaluate(`(document.querySelector("span.progress-label") && document.querySelector("span.progress-label").innerText.trim()) || ""`, &label),
		)
		if videoID == "" && href != "" {
			if m := reVideoID.FindStringSubmatch(href); m != nil {
				videoID = m[1]
				videoURL = "https://www.youtube.com/watch?v=" + videoID
			}
		}
		if m := rePercent.FindStringSubmatch(label); m != nil {
			if v, err := strconv.ParseFloat(m[1], 64); err == nil && onProgress != nil {
				if v > 98 {
					v = 98
				}
				onProgress(v, fmt.Sprintf("瀏覽器上傳中 %.0f%%", v))
			}
		}
		low := strings.ToLower(label)
		if (strings.Contains(low, "checks complete") || strings.Contains(low, "processing") ||
			strings.Contains(low, "upload complete") || strings.Contains(low, "上傳完成") ||
			strings.Contains(low, "正在處理") || strings.Contains(low, "檢查完成") ||
			strings.Contains(low, "sd") || strings.Contains(low, "hd")) &&
			!strings.Contains(low, "uploading") && !strings.Contains(low, "正在上傳") {
			break
		}
		time.Sleep(2 * time.Second)
	}

	logf("點擊儲存 / 發布...")
	if err := chromedp.Run(tabCtx,
		chromedp.WaitVisible(`#done-button`, chromedp.ByQuery),
		chromedp.Click(`#done-button`, chromedp.ByQuery),
	); err != nil {
		return "", "", "", fmt.Errorf("點擊發布按鈕失敗：%w", err)
	}
	time.Sleep(3 * time.Second)

	if onProgress != nil {
		onProgress(100, "上傳完成")
	}
	return videoID, videoURL, title, nil
}
