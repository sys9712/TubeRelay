// 檔案用途：Wails v3 前後端橋接服務（Service IPC Controller），定義暴露給前端 JavaScript 的所有公開方法。
// 運作方式：透過 `application.NewService(app)` 註冊為 Wails v3 服務，並以 `wails3 generate bindings -b -names`
//          自動產生零 npm 依賴的原生 ES Module 綁定檔至 `frontend/bindings/`；
//          當後端有即時狀態更新（任務進度、執行紀錄、帳號變更、依賴安裝完成）時，
//          透過 `a.app.Event.Emit` 主動推送事件給前端。
// 主要職責：
//   1. 應用程式資訊與設定檔讀寫（GetSettings / SaveSettings）
//   2. 外部依賴（yt-dlp / FFmpeg / 瀏覽器）偵測、版本檢查與一鍵自動下載安裝
//   3. YouTube 帳號管理（官方 API OAuth 登入、瀏覽器 Studio Profile 登入、預設/改名/移除）
//   4. 批次網址下載佇列與本機影音轉檔上傳佇列控制（新增、取消、重試、清除、補傳）
//   5. 呼叫作業系統原生對話框（選取資料夾/檔案）、原生剪貼簿與開啟外部連結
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
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/sys9712/TubeRelay/internal/binaries"
	"github.com/sys9712/TubeRelay/internal/config"
	"github.com/sys9712/TubeRelay/internal/models"
	"github.com/sys9712/TubeRelay/internal/queue"
	"github.com/sys9712/TubeRelay/internal/translator"
	"github.com/sys9712/TubeRelay/internal/youtube"
)

// reTagSplit 支援以半形逗號 `,` 或全形逗號 `，` 切分使用者輸入的 YouTube 標籤字串。
var reTagSplit = regexp.MustCompile(`[,，]`)

// App 封裝所有後端核心服務（設定、帳號、任務佇列），作為 Wails v3 的主 Service 物件。
type App struct {
	app      *application.App           // Wails v3 應用程式實例（事件匯流排、剪貼簿、瀏覽器、對話框）
	window   *application.WebviewWindow // 主視窗實例（用於原生檔案/資料夾對話框掛載）
	ctx      context.Context            // Service 生命週期 Context（於應用程式結束時取消）
	cfg      *config.Manager            // 本機設定檔與目錄管理器
	accounts *youtube.AccountManager    // YouTube 多帳號管理器（API + 瀏覽器雙模式）
	queue    *queue.Manager             // 背景並發下載/轉檔/上傳任務佇列
	checking atomic.Bool                // 防止 EnsureDependencies 重複並發啟動自動安裝
}

// NewApp 建立並組裝後端所有核心管理器，並將佇列的狀態變更與日誌回呼連接至 Wails v3 事件匯流排。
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
			a.emit("task:updated", task)
		},
		func(msg string) {
			a.emit("log:line", msg)
		},
	)
	return a, nil
}

// attach 注入 Wails v3 應用程式與主視窗實例。
func (a *App) attach(app *application.App, win *application.WebviewWindow) {
	a.app = app
	a.window = win
}

// emit 安全地透過 Wails v3 事件匯流排推送事件。
func (a *App) emit(name string, payload any) {
	if a.app != nil {
		a.app.Event.Emit(name, payload)
	}
}

// lifeCtx 取得目前有效的生命週期 Context（若尚未啟動則回傳 context.Background()）。
func (a *App) lifeCtx() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

// ServiceStartup 實作 Wails v3 application.ServiceStartup 介面，於服務啟動時注入生命週期 context。
func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.ctx = ctx
	return nil
}

// ServiceShutdown 實作 Wails v3 application.ServiceShutdown 介面，安全中止所有執行中的背景工作。
func (a *App) ServiceShutdown() error {
	if a.queue != nil {
		a.queue.Shutdown()
	}
	return nil
}

// --- 設定檔與系統環境偵測 ---

// GetAppInfo 回傳應用程式基本資訊（名稱、版本、目前作業系統、設定檔根目錄），供介面標題與診斷顯示。
func (a *App) GetAppInfo() map[string]string {
	return map[string]string{
		"name":         models.AppName,
		"display_name": models.AppDisplayName,
		"version":      models.AppVersion,
		"os":           runtime.GOOS,
		"config_dir":   a.cfg.BaseDir,
	}
}

// GetSettings 讀取目前生效的應用程式設定副本。
func (a *App) GetSettings() models.AppSettings {
	return a.cfg.Get()
}

// SaveSettings 將前端修改後的設定正規化並寫回本機 settings.json。
func (a *App) SaveSettings(s models.AppSettings) error {
	return a.cfg.Save(s)
}

// GetBinaryStatus 偵測系統與應用專屬 bin 目錄中 FFmpeg、yt-dlp 與本機瀏覽器的可用路徑與版本。
func (a *App) GetBinaryStatus() models.BinaryStatus {
	s := a.cfg.Get()
	ff := binaries.FindBinary("ffmpeg", s.FFmpegPath, a.cfg.BinDir)
	yt := binaries.FindBinary("yt-dlp", s.YtDlpPath, a.cfg.BinDir)
	br := binaries.FindBrowser(s.BrowserExecutablePath)
	ytVer := ""
	if yt != "" {
		ytVer = binaries.GetYtDlpVersion(a.lifeCtx(), s.YtDlpPath, a.cfg.BinDir)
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

// CheckYtDlpVersion 比對本機 yt-dlp 版本與 GitHub 官方最新 Release 版本，回傳是否有新版可更新。
func (a *App) CheckYtDlpVersion() models.YtDlpVersionInfo {
	ctx := a.lifeCtx()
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

// GetClipboardText 透過 Wails v3 原生 API 讀取系統剪貼簿文字（避開 WebView 權限限制）。
func (a *App) GetClipboardText() string {
	if a.app == nil {
		return ""
	}
	txt, ok := a.app.Clipboard.Text()
	if !ok {
		return ""
	}
	return txt
}

// SetClipboardText 透過 Wails v3 原生 API 寫入文字至系統剪貼簿。
func (a *App) SetClipboardText(text string) error {
	if a.app == nil {
		return nil
	}
	if !a.app.Clipboard.SetText(text) {
		return fmt.Errorf("寫入剪貼簿失敗")
	}
	return nil
}

// UpdateYtDlp 從 GitHub 官方下載最新獨立版 yt-dlp 執行檔至應用 bin 目錄，完成後通知前端更新狀態徽章。
func (a *App) UpdateYtDlp() (string, error) {
	p, err := binaries.DownloadLatestYtDlp(a.lifeCtx(), a.cfg.BinDir, func(msg string) {
		a.emit("log:line", msg)
	})
	if err == nil {
		a.emit("binaries:updated", a.GetBinaryStatus())
	}
	return p, err
}

// InstallFFmpeg 依作業系統與架構自動下載靜態編譯版 FFmpeg / FFprobe 至應用 bin 目錄，免除使用者手動安裝。
func (a *App) InstallFFmpeg() (string, error) {
	p, err := binaries.DownloadLatestFFmpeg(a.lifeCtx(), a.cfg.BinDir, func(msg string) {
		a.emit("log:line", msg)
	})
	if err == nil {
		a.emit("binaries:updated", a.GetBinaryStatus())
	}
	return p, err
}

// EnsureDependencies 於應用啟動時在背景非同步檢查：若偵測不到 yt-dlp 或 FFmpeg，立即自動下載安裝（避免重複並發執行）。
func (a *App) EnsureDependencies() {
	if !a.checking.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer a.checking.Store(false)
		st := a.GetBinaryStatus()
		if !st.YtDlpFound {
			_, _ = a.UpdateYtDlp()
		}
		if !st.FFmpegFound {
			_, _ = a.InstallFFmpeg()
		}
	}()
}

// --- YouTube 帳號管理 ---

// ListAccounts 列出所有已連結的 YouTube 帳號（包含官方 API 與瀏覽器登入模式）。
func (a *App) ListAccounts() []models.YouTubeAccount {
	return a.accounts.ListAccounts()
}

// LoginBrowserAccount 啟動本機瀏覽器讓使用者登入 YouTube Studio，並保存獨立 Profile 供後續自動上傳使用。
func (a *App) LoginBrowserAccount(customLabel, existingAccountID string) (models.YouTubeAccount, error) {
	s := a.cfg.Get()
	acc, err := a.accounts.AuthorizeBrowserAccount(a.lifeCtx(), customLabel, existingAccountID, s.BrowserExecutablePath)
	if err == nil {
		a.emit("accounts:updated", a.accounts.ListAccounts())
	}
	return acc, err
}

// LoginAPIAccount 啟動標準 OAuth 2.0 授權流程（搭配指定或全域 client_secrets.json），
// 取得 YouTube Data API v3 Token 並自動為該帳號封存一份專屬憑證副本（支援 N 帳號對應 N 份憑證）。
func (a *App) LoginAPIAccount(customLabel, existingAccountID, clientSecretsPath string) (models.YouTubeAccount, error) {
	secretsPath := strings.TrimSpace(clientSecretsPath)
	if secretsPath == "" {
		secretsPath = a.cfg.Get().ClientSecretsPath
	}
	acc, err := a.accounts.AuthorizeAPIAccount(a.lifeCtx(), secretsPath, customLabel, existingAccountID)
	if err == nil {
		a.emit("accounts:updated", a.accounts.ListAccounts())
	}
	return acc, err
}

// SetDefaultAccount 指定某個 YouTube 帳號為預設上傳目標，並通知前端刷新下拉選單。
func (a *App) SetDefaultAccount(accountID string) error {
	err := a.accounts.SetDefaultAccount(accountID)
	if err == nil {
		a.emit("accounts:updated", a.accounts.ListAccounts())
	}
	return err
}

// RenameAccount 修改指定 YouTube 帳號在介面上顯示的自訂標籤名稱。
func (a *App) RenameAccount(accountID, customLabel string) error {
	err := a.accounts.RenameAccount(accountID, customLabel)
	if err == nil {
		a.emit("accounts:updated", a.accounts.ListAccounts())
	}
	return err
}

// RemoveAccount 移除指定 YouTube 帳號並清除其對應的 OAuth Token / 專屬憑證副本或瀏覽器 Profile 目錄。
func (a *App) RemoveAccount(accountID string) error {
	err := a.accounts.RemoveAccount(accountID)
	if err == nil {
		a.emit("accounts:updated", a.accounts.ListAccounts())
	}
	return err
}

// --- 下載與轉檔上傳任務佇列 ---

// ExtractURLs 從使用者貼上的多行文字中擷取所有去重後的 http/https 連結（供前端即時顯示連結數量）。
func (a *App) ExtractURLs(raw string) []string {
	return queue.ExtractURLs(raw)
}

// parseTags 解析以半形或全形逗號分隔的標籤字串；若輸入為空則退回使用全域預設標籤。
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

// BatchEnqueueRequest 封裝前端「批次連結下載」表單提交的參數。
type BatchEnqueueRequest struct {
	RawText             string `json:"raw_text"`              // 使用者貼上的多行網址原始文字
	OutputDir           string `json:"output_dir"`            // 輸出資料夾（留空則用全域設定）
	OutputFormat        string `json:"output_format"`         // 目標輸出格式
	AutoUpload          bool   `json:"auto_upload"`           // 下載完成後是否自動上傳至 YouTube
	AccountID           string `json:"account_id"`            // 指定上傳的 YouTube 帳號 ID
	PrivacyStatus       string `json:"privacy_status"`        // 上傳隱私權（private / unlisted / public）
	TagsRaw             string `json:"tags_raw"`              // 逗號分隔的影片標籤
	Description         string `json:"description"`           // 影片說明（留空沿用設定預設值或原影片說明）
	TranslateTargetLang string `json:"translate_target_lang"` // 自動翻譯目標語系（空字串表示不翻譯）
}

// EnqueueBatch 解析多行連結文字，驗證必要參數與外部工具（yt-dlp / FFmpeg）後逐一建立任務加入背景下載佇列，回傳成功加入的任務數。
func (a *App) EnqueueBatch(req BatchEnqueueRequest) (int, error) {
	st := a.GetBinaryStatus()
	var missing []string
	if !st.YtDlpFound {
		missing = append(missing, "yt-dlp")
	}
	if !st.FFmpegFound {
		missing = append(missing, "FFmpeg")
	}
	if len(missing) > 0 {
		return 0, fmt.Errorf("尚未安裝 %s，請先於「設定」完成安裝後再開始", strings.Join(missing, " 與 "))
	}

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
	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = strings.TrimSpace(s.DefaultDescription)
	}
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
				Enabled:             req.AutoUpload,
				AccountID:           req.AccountID,
				Description:         desc,
				Tags:                tags,
				PrivacyStatus:       priv,
				CategoryID:          s.DefaultCategoryID,
				MadeForKids:         s.DefaultMadeForKids,
				TranslateTargetLang: strings.TrimSpace(req.TranslateTargetLang),
			},
		})
	}
	return len(urls), nil
}

// LocalTaskRequest 封裝前端「本機檔案轉檔 / 上傳」表單提交的參數。
type LocalTaskRequest struct {
	SourceFile          string `json:"source_file"`           // 本機影音檔案絕對路徑
	OutputDir           string `json:"output_dir"`            // 轉檔後的輸出資料夾
	OutputFormat        string `json:"output_format"`         // 目標格式（留空表示直接沿用原檔不重複轉檔）
	EnableUpload        bool   `json:"enable_upload"`         // 是否上傳至 YouTube
	AccountID           string `json:"account_id"`            // 目標 YouTube 帳號 ID
	Title               string `json:"title"`                 // 上傳標題（留空自動取檔名）
	Description         string `json:"description"`           // 影片說明文字
	TagsRaw             string `json:"tags_raw"`              // 逗號分隔標籤
	PrivacyStatus       string `json:"privacy_status"`        // 隱私權設定
	MadeForKids         bool   `json:"made_for_kids"`         // 是否為兒童專屬內容
	TranslateTargetLang string `json:"translate_target_lang"` // 自動翻譯目標語系（空字串表示不翻譯）
}

// EnqueueLocalTask 驗證 FFmpeg 與本機檔案存在後，建立本機轉檔/上傳任務加入佇列。
func (a *App) EnqueueLocalTask(req LocalTaskRequest) error {
	if !a.GetBinaryStatus().FFmpegFound {
		return fmt.Errorf("尚未安裝 FFmpeg，請先於「設定」完成安裝後再執行本機轉檔/上傳")
	}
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
	priv := req.PrivacyStatus
	if priv == "" {
		priv = s.DefaultPrivacy
	}
	a.queue.Enqueue(models.MediaTask{
		URL:             "local://" + filepath.Base(req.SourceFile),
		Title:           title,
		OutputDir:       outDir,
		OutputFormat:    models.OutputFormat(req.OutputFormat),
		SourceLocalFile: req.SourceFile,
		UploadOptions: models.UploadOptions{
			Enabled:             req.EnableUpload,
			AccountID:           req.AccountID,
			TitleOverride:       title,
			Description:         strings.TrimSpace(req.Description),
			Tags:                parseTags(req.TagsRaw, s.DefaultTags),
			PrivacyStatus:       priv,
			CategoryID:          s.DefaultCategoryID,
			MadeForKids:         req.MadeForKids,
			TranslateTargetLang: strings.TrimSpace(req.TranslateTargetLang),
		},
	})
	return nil
}

// TestTranslate 供「設定」頁面測試目前選擇的翻譯引擎（Google 免費翻譯 / Gemini）與 API Key 是否正常運作。
func (a *App) TestTranslate(text, targetLang, provider, geminiKey, geminiModel string) (string, error) {
	translated, used, err := translator.TranslateText(a.lifeCtx(), text, targetLang, provider, geminiKey, geminiModel)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("[%s] %s", used, translated), nil
}

// UploadCompletedTask 將佇列中已完成下載但尚未上傳的檔案，一鍵建立為新的上傳任務送往指定 YouTube 帳號，
// 完整保留原影片說明、標籤與封面縮圖（音訊檔用），並跳過重複轉檔。
func (a *App) UploadCompletedTask(taskID, accountID, privacyStatus, tagsRaw, descOverride, translateLang string) error {
	if !a.GetBinaryStatus().FFmpegFound {
		return fmt.Errorf("尚未安裝 FFmpeg，請先於「設定」完成安裝後再上傳")
	}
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
	if _, err := os.Stat(target.OutputPath); err != nil {
		return fmt.Errorf("本機檔案已不存在或被移動：%s", target.OutputPath)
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
	priv := strings.TrimSpace(privacyStatus)
	if priv == "" {
		priv = s.DefaultPrivacy
	}
	desc := strings.TrimSpace(descOverride)
	if desc == "" {
		desc = strings.TrimSpace(target.OriginalDescription)
	}
	if desc == "" {
		desc = strings.TrimSpace(s.DefaultDescription)
	}
	tags := parseTags(tagsRaw, "")
	if len(tags) == 0 && len(target.OriginalTags) > 0 {
		tags = target.OriginalTags
	}
	if len(tags) == 0 {
		tags = parseTags("", s.DefaultTags)
	}
	trLang := strings.TrimSpace(translateLang)
	if trLang == "" {
		trLang = strings.TrimSpace(s.TranslateTargetLang)
	}

	a.queue.Enqueue(models.MediaTask{
		URL:                 "local://" + filepath.Base(target.OutputPath),
		Title:               target.Title,
		OutputDir:           target.OutputDir,
		OutputFormat:        "", // 已完成下載，不重複轉檔（純音訊會於上傳階段自動封裝 MP4）
		ThumbnailPath:       target.ThumbnailPath,
		SourceLocalFile:     target.OutputPath,
		OriginalDescription: target.OriginalDescription,
		OriginalTags:        target.OriginalTags,
		UploadOptions: models.UploadOptions{
			Enabled:             true,
			AccountID:           accountID,
			TitleOverride:       target.Title,
			Description:         desc,
			Tags:                tags,
			PrivacyStatus:       priv,
			CategoryID:          s.DefaultCategoryID,
			MadeForKids:         s.DefaultMadeForKids,
			TranslateTargetLang: trLang,
		},
	})
	return nil
}

// ListTasks 回傳目前佇列中的所有任務快照。
func (a *App) ListTasks() []models.MediaTask {
	return a.queue.ListTasks()
}

// CancelTask 取消指定任務（透過 cancel context 中斷執行中的 yt-dlp/FFmpeg/上傳流程）。
func (a *App) CancelTask(taskID string) {
	a.queue.Cancel(taskID)
}

// RetryTask 重新執行先前失敗或已取消的任務。
func (a *App) RetryTask(taskID string) {
	a.queue.Retry(taskID)
}

// ClearFinishedTasks 清除所有已完成、失敗或已取消的歷史任務，回傳剩餘進行中任務清單。
func (a *App) ClearFinishedTasks() []models.MediaTask {
	return a.queue.ClearFinished()
}

// --- 作業系統原生對話框與檔案總管整合 ---

// newOpenDialog 建立掛載於主視窗的 Wails v3 原生開啟對話框。
func (a *App) newOpenDialog(title string) *application.OpenFileDialogStruct {
	dlg := a.app.Dialog.OpenFile().SetTitle(title)
	if a.window != nil {
		dlg.AttachToWindow(a.window)
	}
	return dlg
}

// SelectFolder 開啟系統原生資料夾選擇視窗，回傳使用者選取的絕對路徑。
func (a *App) SelectFolder(title string) (string, error) {
	return a.newOpenDialog(title).
		CanChooseFiles(false).
		CanChooseDirectories(true).
		PromptForSingleSelection()
}

// SelectMediaFile 開啟原生檔案選擇器，過濾常見影片與音訊副檔名。
func (a *App) SelectMediaFile() (string, error) {
	return a.newOpenDialog("選擇本機影音檔案").
		CanChooseFiles(true).
		AddFilter("影音檔案", "*.mp4;*.mkv;*.mov;*.avi;*.webm;*.mp3;*.m4a;*.wav;*.flac").
		AddFilter("所有檔案", "*").
		PromptForSingleSelection()
}

// SelectTextFileContent 讓使用者挑選 .txt 網址清單檔案，讀取並直接回傳文字內容供批次匯入。
func (a *App) SelectTextFileContent() (string, error) {
	path, err := a.newOpenDialog("選擇網址清單文字檔").
		CanChooseFiles(true).
		AddFilter("文字檔 (*.txt)", "*.txt").
		AddFilter("所有檔案", "*").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// SelectJSONFile 開啟原生檔案選擇器挑選 JSON 檔案（主要用於選擇 Google OAuth client_secrets.json）。
func (a *App) SelectJSONFile(title string) (string, error) {
	return a.newOpenDialog(title).
		CanChooseFiles(true).
		AddFilter("JSON 檔案 (*.json)", "*.json").
		AddFilter("所有檔案", "*").
		PromptForSingleSelection()
}

// SelectAnyFile 開啟不限副檔名的原生檔案選擇器（用於手動指定 ffmpeg / yt-dlp / 瀏覽器執行檔）。
func (a *App) SelectAnyFile(title string) (string, error) {
	return a.newOpenDialog(title).
		CanChooseFiles(true).
		PromptForSingleSelection()
}

// OpenPath 使用作業系統預設檔案總管開啟指定資料夾（若傳入的是檔案路徑，會自動開啟其所在資料夾）。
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

// OpenExternalURL 使用作業系統預設瀏覽器開啟外部網址（例如已上傳完成的 YouTube 影片連結）。
func (a *App) OpenExternalURL(u string) {
	if a.app != nil && u != "" {
		_ = a.app.Browser.OpenURL(u)
	}
}
