// 檔案用途：官方 YouTube Data API v3 授權登入（OAuth 2.0）與分塊續傳上傳模組。
// 運作方式：
//   1. 授權流程（AuthorizeAPIAccount）：於 `127.0.0.1` 隨機可用埠開啟一次性臨時回呼監聽器，
//      開啟系統預設瀏覽器導向 Google OAuth 同意畫面，收到授權碼（code）換取 Access/Refresh Token
//      後立即關閉監聽器（完全無常駐伺服器），並呼叫 `channels.list(mine=true)` 取得頻道名稱。
//   2. 上傳流程（uploadViaOfficialAPI）：自動檢查並續期過期的 Access Token，使用自訂
//      `progressReader` 包裝影片檔案流，以 4MB 分塊（Resumable Upload）呼叫 `videos.insert`，
//      實時回報上傳百分比。
// 相關資訊（2026 官方政策）：免費專案每日擁有 100 支影片的獨立上傳配額，且免人工審核即可設為公開/不公開。
package youtube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
	yt "google.golang.org/api/youtube/v3"

	"github.com/sys9712/TubeRelay/internal/models"
)

// youtubeScopes 請求最小必要權限：上傳影片（youtube.upload）與讀取頻道名稱（youtube.readonly）。
var youtubeScopes = []string{
	yt.YoutubeUploadScope,
	yt.YoutubeReadonlyScope,
}

// openURLInBrowser 依作業系統開啟預設瀏覽器前往指定 OAuth 授權網址。
func openURLInBrowser(u string) {
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
	case "darwin":
		_ = exec.Command("open", u).Start()
	default:
		_ = exec.Command("xdg-open", u).Start()
	}
}

// loadOAuthConfig 讀取使用者從 Google Cloud Console 下載的桌面應用程式憑證 client_secrets.json，同時回傳原始位元組供封存副本使用。
func loadOAuthConfig(clientSecretsPath string) (*oauth2.Config, []byte, error) {
	if strings.TrimSpace(clientSecretsPath) == "" {
		return nil, nil, fmt.Errorf("尚未匯入 Google OAuth client_secrets.json 憑證檔")
	}
	raw, err := os.ReadFile(clientSecretsPath)
	if err != nil {
		return nil, nil, fmt.Errorf("無法讀取 client_secrets.json：%w", err)
	}
	cfg, err := google.ConfigFromJSON(raw, youtubeScopes...)
	if err != nil {
		return nil, nil, fmt.Errorf("client_secrets.json 格式錯誤：%w", err)
	}
	return cfg, raw, nil
}

// extractProjectID 從 client_secrets.json 原始內容擷取 Google Cloud 專案 ID（供帳號列表辨識各憑證所屬專案）。
func extractProjectID(raw []byte) string {
	var parsed struct {
		Installed struct {
			ProjectID string `json:"project_id"`
		} `json:"installed"`
		Web struct {
			ProjectID string `json:"project_id"`
		} `json:"web"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return ""
	}
	if parsed.Installed.ProjectID != "" {
		return parsed.Installed.ProjectID
	}
	return parsed.Web.ProjectID
}

// sanitizeYouTubeTags 依 YouTube Data API v3 規範清理標籤：移除非法字元 (< >)、去重、
// 並確保總長度不超過 480 字元（YouTube 官方上限 500 字元，超過會導致整批標籤被拒絕）。
func sanitizeYouTubeTags(tags []string) []string {
	var out []string
	seen := map[string]struct{}{}
	totalLen := 0
	for _, raw := range tags {
		t := strings.TrimSpace(strings.NewReplacer("<", "", ">", "", "\r", "", "\n", " ").Replace(raw))
		if t == "" {
			continue
		}
		key := strings.ToLower(t)
		if _, dup := seen[key]; dup {
			continue
		}
		// YouTube 計算含逗號與引號的總長度，保守加 3 字元緩衝
		addLen := len([]rune(t)) + 3
		if totalLen+addLen > 480 {
			break
		}
		seen[key] = struct{}{}
		out = append(out, t)
		totalLen += addLen
	}
	return out
}

// AuthorizeAPIAccount 執行一次性本機 Loopback OAuth 2.0 授權握手（無常駐伺服器），
// 取得 Refresh Token 寫入 `tokens/<AccountID>.json`，並自動封存一份專屬憑證副本
// `tokens/<AccountID>_client_secrets.json`（支援 N 個 API 帳號各自對應獨立的 Google Cloud 憑證檔）。
func (m *AccountManager) AuthorizeAPIAccount(
	ctx context.Context,
	clientSecretsPath, customLabel, existingAccountID string,
) (models.YouTubeAccount, error) {
	// 若是重新登入既有帳號且未提供新路徑，自動沿用該帳號已封存的專屬憑證檔
	effectiveSecretsPath := strings.TrimSpace(clientSecretsPath)
	if effectiveSecretsPath == "" && existingAccountID != "" {
		if existing, ok := m.GetAccount(existingAccountID); ok {
			if archived := m.ClientSecretsPath(*existing); archived != "" {
				if _, err := os.Stat(archived); err == nil {
					effectiveSecretsPath = archived
				}
			}
		}
	}

	oauthCfg, rawSecrets, err := loadOAuthConfig(effectiveSecretsPath)
	if err != nil {
		return models.YouTubeAccount{}, err
	}

	// 監聽 127.0.0.1:0 由作業系統分配隨機空閒埠，避免固定埠衝突
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return models.YouTubeAccount{}, fmt.Errorf("無法開啟本機 OAuth 回呼埠：%w", err)
	}
	defer ln.Close()

	port := ln.Addr().(*net.TCPAddr).Port
	oauthCfg.RedirectURL = fmt.Sprintf("http://127.0.0.1:%d/callback", port)

	state := newID(12)
	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") != state {
			http.Error(w, "Invalid state", http.StatusBadRequest)
			return
		}
		if e := r.URL.Query().Get("error"); e != "" {
			errCh <- fmt.Errorf("Google 授權被拒絕：%s", e)
			_, _ = w.Write([]byte("授權未完成，請關閉此分頁。"))
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" {
			http.Error(w, "Missing code", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<h2>行雲流影</h2><p>YouTube 帳號授權成功！請關閉此分頁並回到應用程式。</p>"))
		codeCh <- code
	})

	srv := &http.Server{Handler: mux}
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && serveErr != http.ErrServerClosed {
			errCh <- serveErr
		}
	}()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	// 使用 AccessTypeOffline + prompt=select_account consent 確保一定取得 Refresh Token 且可切換多帳號
	authURL := oauthCfg.AuthCodeURL(
		state,
		oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("prompt", "select_account consent"),
	)
	openURLInBrowser(authURL)

	var code string
	select {
	case code = <-codeCh:
	case e := <-errCh:
		return models.YouTubeAccount{}, e
	case <-ctx.Done():
		return models.YouTubeAccount{}, ctx.Err()
	case <-time.After(3 * time.Minute):
		return models.YouTubeAccount{}, fmt.Errorf("OAuth 授權逾時，請重新操作")
	}

	tok, err := oauthCfg.Exchange(ctx, code)
	if err != nil {
		return models.YouTubeAccount{}, fmt.Errorf("換取 OAuth Token 失敗：%w", err)
	}

	channelID, channelTitle := fetchChannelInfo(ctx, oauthCfg.TokenSource(ctx, tok))

	var target models.YouTubeAccount
	if existingAccountID != "" {
		if acc, ok := m.GetAccount(existingAccountID); ok {
			target = *acc
		}
	}
	if target.AccountID == "" {
		target = models.YouTubeAccount{
			AccountID: newID(6),
			AuthMode:  "api",
		}
		target.TokenFilename = target.AccountID + ".json"
	}
	target.AuthMode = "api"
	target.ClientSecretsFilename = target.AccountID + "_client_secrets.json"
	if pid := extractProjectID(rawSecrets); pid != "" {
		target.ClientProjectID = pid
	}
	if channelID != "" {
		target.ChannelID = channelID
	}
	if channelTitle != "" {
		target.ChannelTitle = channelTitle
	}
	if strings.TrimSpace(customLabel) != "" {
		target.CustomLabel = strings.TrimSpace(customLabel)
	}

	// 將當次使用的 client_secrets.json 封存為該帳號專屬副本（權限 0600），之後不依賴外部原檔
	if err := writeFileAtomic(m.ClientSecretsPath(target), rawSecrets, 0o600); err != nil {
		return models.YouTubeAccount{}, fmt.Errorf("封存帳號專屬憑證檔失敗：%w", err)
	}

	tokBytes, err := json.MarshalIndent(tok, "", "  ")
	if err != nil {
		return models.YouTubeAccount{}, err
	}
	if err := writeFileAtomic(m.TokenPath(target), tokBytes, 0o600); err != nil {
		return models.YouTubeAccount{}, err
	}
	return m.upsertAccount(target)
}

// writeFileAtomic 先寫入同目錄的 .tmp 暫存檔再原子改名（os.Rename），避免寫入中斷損毀憑證或 Token。
func writeFileAtomic(dest string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp := dest + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// fetchChannelInfo 呼叫 YouTube API `channels.list(mine=true)` 取得授權帳號的頻道 ID 與名稱。
func fetchChannelInfo(ctx context.Context, ts oauth2.TokenSource) (string, string) {
	svc, err := yt.NewService(ctx, option.WithTokenSource(ts))
	if err != nil {
		return "", "YouTube 頻道"
	}
	resp, err := svc.Channels.List([]string{"snippet"}).Mine(true).Do()
	if err != nil || len(resp.Items) == 0 {
		return "", "YouTube 頻道"
	}
	return resp.Items[0].Id, resp.Items[0].Snippet.Title
}

// progressReader 包裝 io.Reader，在每次讀取影片位元組時即時計算並回報上傳進度（上限 99.5% 保留給伺服器回應）。
type progressReader struct {
	r          io.Reader
	total      int64
	read       int64
	onProgress func(float64)
}

// Read 實作 io.Reader 介面，累計已送出位元組數並觸發 onProgress。
func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.r.Read(p)
	pr.read += int64(n)
	if pr.total > 0 && pr.onProgress != nil {
		pct := (float64(pr.read) / float64(pr.total)) * 100
		if pct > 99.5 {
			pct = 99.5
		}
		pr.onProgress(pct)
	}
	return n, err
}

// uploadViaOfficialAPI 透過官方 YouTube Data API v3 (`videos.insert`) 以 4MB 分塊上傳影片，
// 優先使用該帳號專屬封存的 client_secrets.json（找不到才退回全域路徑），自動處理 Token 續期、
// 說明與標籤（含原影片 fallback 與長度淨化），完成後回傳 (videoID, watchURL, finalTitle, error)。
func uploadViaOfficialAPI(
	ctx context.Context,
	mgr *AccountManager,
	acc models.YouTubeAccount,
	fallbackSecretsPath, videoPath string,
	opts models.UploadOptions,
	fallbackTitle, fallbackDesc string,
	fallbackTags []string,
	onProgress func(float64, string),
	onLog func(string),
) (string, string, string, error) {
	secretsPath := mgr.ClientSecretsPath(acc)
	if secretsPath == "" {
		secretsPath = fallbackSecretsPath
	} else if _, err := os.Stat(secretsPath); err != nil {
		secretsPath = fallbackSecretsPath
	}

	oauthCfg, _, err := loadOAuthConfig(secretsPath)
	if err != nil {
		return "", "", "", err
	}
	rawTok, err := os.ReadFile(mgr.TokenPath(acc))
	if err != nil {
		return "", "", "", fmt.Errorf("帳號「%s」缺少 OAuth Token，請重新登入", acc.DisplayName())
	}
	var tok oauth2.Token
	if err := json.Unmarshal(rawTok, &tok); err != nil {
		return "", "", "", fmt.Errorf("Token 損毀，請重新登入：%w", err)
	}

	ts := oauthCfg.TokenSource(ctx, &tok)
	newTok, err := ts.Token()
	if err != nil {
		return "", "", "", fmt.Errorf("OAuth Token 續期失敗，請重新登入：%w", err)
	}
	// 若 Token 已自動更新，以原子寫入回存至本機避免下次重複續期
	if newTok.AccessToken != tok.AccessToken {
		if b, e := json.MarshalIndent(newTok, "", "  "); e == nil {
			_ = writeFileAtomic(mgr.TokenPath(acc), b, 0o600)
		}
	}

	svc, err := yt.NewService(ctx, option.WithTokenSource(ts))
	if err != nil {
		return "", "", "", err
	}

	f, err := os.Open(videoPath)
	if err != nil {
		return "", "", "", fmt.Errorf("找不到要上傳的影片：%w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", "", "", err
	}

	title := strings.TrimSpace(opts.TitleOverride)
	if title == "" {
		title = strings.TrimSpace(fallbackTitle)
	}
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
	}
	// YouTube 標題上限為 100 個字元（以 Unicode rune 計算避免截斷中文字）
	if len([]rune(title)) > 100 {
		title = string([]rune(title)[:100])
	}

	desc := strings.TrimSpace(opts.Description)
	if desc == "" {
		desc = strings.TrimSpace(fallbackDesc)
	}
	// YouTube 說明上限為 5000 字元
	if len([]rune(desc)) > 5000 {
		desc = string([]rune(desc)[:5000])
	}

	rawTags := opts.Tags
	if len(rawTags) == 0 {
		rawTags = fallbackTags
	}
	tags := sanitizeYouTubeTags(rawTags)

	catID := opts.CategoryID
	if catID == "" {
		catID = "22"
	}
	priv := opts.PrivacyStatus
	if priv == "" {
		priv = "private"
	}

	video := &yt.Video{
		Snippet: &yt.VideoSnippet{
			Title:       title,
			Description: desc,
			CategoryId:  catID,
			Tags:        tags,
		},
		Status: &yt.VideoStatus{
			PrivacyStatus:           priv,
			SelfDeclaredMadeForKids: opts.MadeForKids,
		},
	}

	if onLog != nil {
		onLog(fmt.Sprintf("[YouTube API] 開始背景上傳：%s（%s｜說明 %d 字｜標籤 %d 個）", title, priv, len([]rune(desc)), len(tags)))
	}

	pr := &progressReader{
		r:     f,
		total: st.Size(),
		onProgress: func(pct float64) {
			if onProgress != nil {
				onProgress(pct, fmt.Sprintf("API 上傳中 %.0f%%", pct))
			}
		},
	}

	call := svc.Videos.Insert([]string{"snippet", "status"}, video)
	res, err := call.Media(pr, googleapi.ChunkSize(4*1024*1024)).Context(ctx).Do()
	if err != nil {
		return "", "", "", fmt.Errorf("YouTube API 上傳失敗：%w", err)
	}

	if onProgress != nil {
		onProgress(100, "上傳完成")
	}
	url := "https://www.youtube.com/watch?v=" + res.Id
	return res.Id, url, title, nil
}
