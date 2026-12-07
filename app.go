package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/sys9712/TubeRelay/internal/binaries"
	"github.com/sys9712/TubeRelay/internal/config"
	"github.com/sys9712/TubeRelay/internal/models"
	"github.com/sys9712/TubeRelay/internal/queue"
	"github.com/sys9712/TubeRelay/internal/youtube"
)

var reTagSplit = regexp.MustCompile(`[,，]`)

type App struct {
	ctx      context.Context
	cfg      *config.Manager
	accounts *youtube.AccountManager
	queue    *queue.Manager
}

func NewApp() (*App, error) {
	cfg, err := config.NewManager("")
	if err != nil {
		return nil, err
	}
	accMgr := youtube.NewAccountManager(cfg)
	a := &App{
		cfg:      cfg,
		accounts: accMgr,
	}
	a.queue = queue.NewManager(
		cfg,
		accMgr,
		func(task models.MediaTask) {
			if a.ctx != nil {
				wailsRuntime.EventsEmit(a.ctx, "task:updated", task)
			}
		},
		func(msg string) {
			if a.ctx != nil {
				wailsRuntime.EventsEmit(a.ctx, "log:line", msg)
			}
		},
	)
	return a, nil
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
}

func (a *App) shutdown(_ context.Context) {
	if a.queue != nil {
		a.queue.Shutdown()
	}
}

// --- Settings & Environment ---

func (a *App) GetAppInfo() map[string]string {
	return map[string]string{
		"name":         models.AppName,
		"display_name": models.AppDisplayName,
		"version":      models.AppVersion,
		"os":           runtime.GOOS,
		"config_dir":   a.cfg.BaseDir,
	}
}

func (a *App) GetSettings() models.AppSettings {
	return a.cfg.Get()
}

func (a *App) SaveSettings(s models.AppSettings) error {
	return a.cfg.Save(s)
}

func (a *App) GetBinaryStatus() models.BinaryStatus {
	s := a.cfg.Get()
	ff := binaries.FindBinary("ffmpeg", s.FFmpegPath, a.cfg.BinDir)
	yt := binaries.FindBinary("yt-dlp", s.YtDlpPath, a.cfg.BinDir)
	br := binaries.FindBrowser(s.BrowserExecutablePath)
	ytVer := ""
	if yt != "" {
		ctx := a.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		ytVer = binaries.GetYtDlpVersion(ctx, s.YtDlpPath, a.cfg.BinDir)
	}
	return models.BinaryStatus{
		FFmpegPath:   ff,
		FFmpegFound:  ff != "",
		YtDlpPath:    yt,
		YtDlpFound:   yt != "",
		YtDlpVersion: ytVer,
		BrowserPath:  br,
		BrowserFound: br != "",
	}
}

func (a *App) CheckYtDlpVersion() models.YtDlpVersionInfo {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	s := a.cfg.Get()
	installed := binaries.FindBinary("yt-dlp", s.YtDlpPath, a.cfg.BinDir)
	curVer := binaries.GetYtDlpVersion(ctx, s.YtDlpPath, a.cfg.BinDir)
	latestVer, err := binaries.FetchLatestYtDlpTag(ctx)

	info := models.YtDlpVersionInfo{
		InstalledPath:  installed,
		CurrentVersion: curVer,
		LatestVersion:  latestVer,
	}

	switch {
	case err != nil && curVer == "":
		info.StatusText = fmt.Sprintf("尚未安裝 yt-dlp（無法連線檢查新版：%v）", err)
	case err != nil:
		info.StatusText = fmt.Sprintf("目前版本：%s（檢查新版失敗：%v）", curVer, err)
	case curVer == "":
		info.HasUpdate = true
		info.StatusText = fmt.Sprintf("尚未安裝（官方最新版：%s，可點右方一鍵下載）", latestVer)
	case strings.TrimPrefix(curVer, "v") != strings.TrimPrefix(latestVer, "v"):
		info.HasUpdate = true
		info.StatusText = fmt.Sprintf("目前版本：%s → 有新版可用：%s", curVer, latestVer)
	default:
		info.HasUpdate = false
		info.StatusText = fmt.Sprintf("目前版本：%s（已是最新版本）", curVer)
	}
	return info
}

func (a *App) GetClipboardText() string {
	if a.ctx == nil {
		return ""
	}
	txt, err := wailsRuntime.ClipboardGetText(a.ctx)
	if err != nil {
		return ""
	}
	return txt
}

func (a *App) SetClipboardText(text string) error {
	if a.ctx == nil {
		return nil
	}
	return wailsRuntime.ClipboardSetText(a.ctx, text)
}

func (a *App) UpdateYtDlp() (string, error) {
	p, err := binaries.DownloadLatestYtDlp(a.ctx, a.cfg.BinDir, func(msg string) {
		if a.ctx != nil {
			wailsRuntime.EventsEmit(a.ctx, "log:line", msg)
		}
	})
	if err == nil && a.ctx != nil {
		wailsRuntime.EventsEmit(a.ctx, "binaries:updated", a.GetBinaryStatus())
	}
	return p, err
}

func (a *App) InstallFFmpeg() (string, error) {
	p, err := binaries.DownloadLatestFFmpeg(a.ctx, a.cfg.BinDir, func(msg string) {
		if a.ctx != nil {
			wailsRuntime.EventsEmit(a.ctx, "log:line", msg)
		}
	})
	if err == nil && a.ctx != nil {
		wailsRuntime.EventsEmit(a.ctx, "binaries:updated", a.GetBinaryStatus())
	}
	return p, err
}

func (a *App) EnsureDependencies() {
	go func() {
		st := a.GetBinaryStatus()
		if !st.YtDlpFound {
			_, _ = a.UpdateYtDlp()
		}
		if !st.FFmpegFound {
			_, _ = a.InstallFFmpeg()
		}
	}()
}

// --- YouTube Accounts ---

func (a *App) ListAccounts() []models.YouTubeAccount {
	return a.accounts.ListAccounts()
}

func (a *App) LoginBrowserAccount(customLabel, existingAccountID string) (models.YouTubeAccount, error) {
	s := a.cfg.Get()
	acc, err := a.accounts.AuthorizeBrowserAccount(a.ctx, customLabel, existingAccountID, s.BrowserExecutablePath)
	if err == nil && a.ctx != nil {
		wailsRuntime.EventsEmit(a.ctx, "accounts:updated", a.accounts.ListAccounts())
	}
	return acc, err
}

func (a *App) LoginAPIAccount(customLabel, existingAccountID string) (models.YouTubeAccount, error) {
	s := a.cfg.Get()
	acc, err := a.accounts.AuthorizeAPIAccount(a.ctx, s.ClientSecretsPath, customLabel, existingAccountID)
	if err == nil && a.ctx != nil {
		wailsRuntime.EventsEmit(a.ctx, "accounts:updated", a.accounts.ListAccounts())
	}
	return acc, err
}

func (a *App) SetDefaultAccount(accountID string) error {
	err := a.accounts.SetDefaultAccount(accountID)
	if err == nil && a.ctx != nil {
		wailsRuntime.EventsEmit(a.ctx, "accounts:updated", a.accounts.ListAccounts())
	}
	return err
}

func (a *App) RenameAccount(accountID, customLabel string) error {
	err := a.accounts.RenameAccount(accountID, customLabel)
	if err == nil && a.ctx != nil {
		wailsRuntime.EventsEmit(a.ctx, "accounts:updated", a.accounts.ListAccounts())
	}
	return err
}

func (a *App) RemoveAccount(accountID string) error {
	err := a.accounts.RemoveAccount(accountID)
	if err == nil && a.ctx != nil {
		wailsRuntime.EventsEmit(a.ctx, "accounts:updated", a.accounts.ListAccounts())
	}
	return err
}

// --- Tasks & Queue ---

func (a *App) ExtractURLs(raw string) []string {
	return queue.ExtractURLs(raw)
}

func parseTags(raw, fallback string) []string {
	src := strings.TrimSpace(raw)
	if src == "" {
		src = strings.TrimSpace(fallback)
	}
	var tags []string
	for _, part := range reTagSplit.Split(src, -1) {
		if t := strings.TrimSpace(part); t != "" {
			tags = append(tags, t)
		}
	}
	return tags
}

type BatchEnqueueRequest struct {
	RawText       string `json:"raw_text"`
	OutputDir     string `json:"output_dir"`
	OutputFormat  string `json:"output_format"`
	AutoUpload    bool   `json:"auto_upload"`
	AccountID     string `json:"account_id"`
	PrivacyStatus string `json:"privacy_status"`
	TagsRaw       string `json:"tags_raw"`
}

func (a *App) EnqueueBatch(req BatchEnqueueRequest) (int, error) {
	urls := queue.ExtractURLs(req.RawText)
	if len(urls) == 0 {
		return 0, fmt.Errorf("請先貼上至少一個有效的 http:// 或 https:// 影音連結")
	}
	if req.AutoUpload && req.AccountID == "" {
		return 0, fmt.Errorf("您已開啟自動上傳 YouTube，請先於「YouTube 帳號管理」登入至少一個帳號")
	}

	s := a.cfg.Get()
	outDir := strings.TrimSpace(req.OutputDir)
	if outDir == "" {
		outDir = s.OutputDir
	}
	tags := parseTags(req.TagsRaw, s.DefaultTags)
	priv := req.PrivacyStatus
	if priv == "" {
		priv = s.DefaultPrivacy
	}

	for _, u := range urls {
		a.queue.Enqueue(models.MediaTask{
			URL:          u,
			OutputDir:    outDir,
			OutputFormat: models.OutputFormat(req.OutputFormat),
			UploadOptions: models.UploadOptions{
				Enabled:       req.AutoUpload,
				AccountID:     req.AccountID,
				Description:   s.DefaultDescription,
				Tags:          tags,
				PrivacyStatus: priv,
				CategoryID:    s.DefaultCategoryID,
				MadeForKids:   s.DefaultMadeForKids,
			},
		})
	}
	return len(urls), nil
}

type LocalTaskRequest struct {
	SourceFile    string `json:"source_file"`
	OutputDir     string `json:"output_dir"`
	OutputFormat  string `json:"output_format"`
	EnableUpload  bool   `json:"enable_upload"`
	AccountID     string `json:"account_id"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	TagsRaw       string `json:"tags_raw"`
	PrivacyStatus string `json:"privacy_status"`
	MadeForKids   bool   `json:"made_for_kids"`
}

func (a *App) EnqueueLocalTask(req LocalTaskRequest) error {
	if _, err := os.Stat(req.SourceFile); err != nil {
		return fmt.Errorf("找不到指定的本機檔案：%s", req.SourceFile)
	}
	if req.EnableUpload && req.AccountID == "" {
		return fmt.Errorf("請先選擇要上傳的 YouTube 帳號")
	}
	s := a.cfg.Get()
	outDir := strings.TrimSpace(req.OutputDir)
	if outDir == "" {
		outDir = s.OutputDir
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(req.SourceFile), filepath.Ext(req.SourceFile))
	}
	a.queue.Enqueue(models.MediaTask{
		URL:             "local://" + filepath.Base(req.SourceFile),
		Title:           title,
		OutputDir:       outDir,
		OutputFormat:    models.OutputFormat(req.OutputFormat),
		SourceLocalFile: req.SourceFile,
		UploadOptions: models.UploadOptions{
			Enabled:       req.EnableUpload,
			AccountID:     req.AccountID,
			TitleOverride: title,
			Description:   req.Description,
			Tags:          parseTags(req.TagsRaw, s.DefaultTags),
			PrivacyStatus: req.PrivacyStatus,
			CategoryID:    s.DefaultCategoryID,
			MadeForKids:   req.MadeForKids,
		},
	})
	return nil
}

func (a *App) UploadCompletedTask(taskID, accountID, privacyStatus, tagsRaw string) error {
	var target *models.MediaTask
	for _, t := range a.queue.ListTasks() {
		if t.TaskID == taskID {
			cp := t
			target = &cp
			break
		}
	}
	if target == nil || target.OutputPath == "" {
		return fmt.Errorf("找不到已下載的檔案")
	}
	if accountID == "" {
		if def, ok := a.accounts.GetDefaultAccount(); ok {
			accountID = def.AccountID
		}
	}
	if accountID == "" {
		return fmt.Errorf("請先於「YouTube 帳號管理」登入至少一個帳號")
	}
	s := a.cfg.Get()
	return a.EnqueueLocalTask(LocalTaskRequest{
		SourceFile:    target.OutputPath,
		OutputDir:     target.OutputDir,
		OutputFormat:  string(target.OutputFormat),
		EnableUpload:  true,
		AccountID:     accountID,
		Title:         target.Title,
		Description:   s.DefaultDescription,
		TagsRaw:       tagsRaw,
		PrivacyStatus: privacyStatus,
		MadeForKids:   s.DefaultMadeForKids,
	})
}

func (a *App) ListTasks() []models.MediaTask {
	return a.queue.ListTasks()
}

func (a *App) CancelTask(taskID string) {
	a.queue.Cancel(taskID)
}

func (a *App) RetryTask(taskID string) {
	a.queue.Retry(taskID)
}

func (a *App) ClearFinishedTasks() []models.MediaTask {
	return a.queue.ClearFinished()
}

// --- Native File / Folder Dialogs & OS Actions ---

func (a *App) SelectFolder(title string) (string, error) {
	return wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: title,
	})
}

func (a *App) SelectMediaFile() (string, error) {
	return wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "選擇本機影音檔案",
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "影音檔案", Pattern: "*.mp4;*.mkv;*.mov;*.avi;*.webm;*.mp3;*.m4a;*.wav;*.flac"},
			{DisplayName: "所有檔案", Pattern: "*"},
		},
	})
}

func (a *App) SelectTextFileContent() (string, error) {
	path, err := wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "選擇網址清單文字檔",
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "文字檔 (*.txt)", Pattern: "*.txt"},
			{DisplayName: "所有檔案", Pattern: "*"},
		},
	})
	if err != nil || path == "" {
		return "", err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (a *App) SelectJSONFile(title string) (string, error) {
	return wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: title,
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "JSON 檔案 (*.json)", Pattern: "*.json"},
			{DisplayName: "所有檔案", Pattern: "*"},
		},
	})
}

func (a *App) SelectAnyFile(title string) (string, error) {
	return wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: title,
	})
}

func (a *App) OpenPath(pathStr string) {
	if pathStr == "" {
		return
	}
	folder := pathStr
	if st, err := os.Stat(pathStr); err == nil && !st.IsDir() {
		folder = filepath.Dir(pathStr)
	}
	switch runtime.GOOS {
	case "windows":
		_ = exec.Command("explorer", folder).Start()
	case "darwin":
		_ = exec.Command("open", folder).Start()
	default:
		_ = exec.Command("xdg-open", folder).Start()
	}
}

func (a *App) OpenExternalURL(u string) {
	if a.ctx != nil && u != "" {
		wailsRuntime.BrowserOpenURL(a.ctx, u)
	}
}
