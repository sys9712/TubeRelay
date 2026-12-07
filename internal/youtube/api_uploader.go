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

var youtubeScopes = []string{
	yt.YoutubeUploadScope,
	yt.YoutubeReadonlyScope,
}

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

func loadOAuthConfig(clientSecretsPath string) (*oauth2.Config, error) {
	if strings.TrimSpace(clientSecretsPath) == "" {
		return nil, fmt.Errorf("尚未匯入 Google OAuth client_secrets.json 憑證檔")
	}
	raw, err := os.ReadFile(clientSecretsPath)
	if err != nil {
		return nil, fmt.Errorf("無法讀取 client_secrets.json：%w", err)
	}
	cfg, err := google.ConfigFromJSON(raw, youtubeScopes...)
	if err != nil {
		return nil, fmt.Errorf("client_secrets.json 格式錯誤：%w", err)
	}
	return cfg, nil
}

// AuthorizeAPIAccount runs a one-time local loopback OAuth 2.0 handshake (no persistent server).
func (m *AccountManager) AuthorizeAPIAccount(
	ctx context.Context,
	clientSecretsPath, customLabel, existingAccountID string,
) (models.YouTubeAccount, error) {
	oauthCfg, err := loadOAuthConfig(clientSecretsPath)
	if err != nil {
		return models.YouTubeAccount{}, err
	}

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
		_, _ = w.Write([]byte("<h2>TubeRelay｜影流轉</h2><p>YouTube 帳號授權成功！請關閉此分頁並回到應用程式。</p>"))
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
			AccountID:     newID(6),
			TokenFilename: "",
			AuthMode:      "api",
		}
		target.TokenFilename = target.AccountID + ".json"
	}
	target.AuthMode = "api"
	if channelID != "" {
		target.ChannelID = channelID
	}
	if channelTitle != "" {
		target.ChannelTitle = channelTitle
	}
	if strings.TrimSpace(customLabel) != "" {
		target.CustomLabel = strings.TrimSpace(customLabel)
	}

	tokBytes, err := json.MarshalIndent(tok, "", "  ")
	if err != nil {
		return models.YouTubeAccount{}, err
	}
	if err := os.WriteFile(m.TokenPath(target), tokBytes, 0o600); err != nil {
		return models.YouTubeAccount{}, err
	}
	return m.upsertAccount(target)
}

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

type progressReader struct {
	r          io.Reader
	total      int64
	read       int64
	onProgress func(float64)
}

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

func uploadViaOfficialAPI(
	ctx context.Context,
	mgr *AccountManager,
	acc models.YouTubeAccount,
	clientSecretsPath, videoPath string,
	opts models.UploadOptions,
	fallbackTitle, fallbackDesc string,
	onProgress func(float64, string),
	onLog func(string),
) (string, string, string, error) {
	oauthCfg, err := loadOAuthConfig(clientSecretsPath)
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
	if newTok.AccessToken != tok.AccessToken {
		if b, e := json.MarshalIndent(newTok, "", "  "); e == nil {
			_ = os.WriteFile(mgr.TokenPath(acc), b, 0o600)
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
	if len([]rune(title)) > 100 {
		title = string([]rune(title)[:100])
	}

	desc := strings.TrimSpace(opts.Description)
	if desc == "" {
		desc = strings.TrimSpace(fallbackDesc)
	}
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
			Tags:        opts.Tags,
		},
		Status: &yt.VideoStatus{
			PrivacyStatus:           priv,
			SelfDeclaredMadeForKids: opts.MadeForKids,
		},
	}

	if onLog != nil {
		onLog(fmt.Sprintf("[YouTube API] 開始背景上傳：%s（%s）", title, priv))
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
