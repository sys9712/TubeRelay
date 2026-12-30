// 檔案用途：定義整個應用程式共用的核心資料結構（Data Models）與常數。
// 運作方式：所有結構體均附上 JSON tag，作為本機設定檔持久化以及 Go 後端與 Wails 前端
//          透過 IPC 雙向傳遞資料的統一契約（Schema）。
package models

import "strings"

// 應用程式識別名稱、顯示名稱與版本常數。
const (
	AppName        = "TubeRelay" // 內部識別名（維持不變以沿用既有設定檔與帳號憑證目錄）
	AppDisplayName = "行雲流影"      // 應用程式視窗與介面顯示名稱
	AppVersion     = "3.0.0"
)

// OutputFormat 表示影音下載或本機轉檔的目標格式。
type OutputFormat string

const (
	FormatMP4Best  OutputFormat = "mp4_best"  // MP4 最佳畫質（自動合併最高畫質視訊與音訊）
	FormatMP41080p OutputFormat = "mp4_1080p" // MP4 限制最高 1080p
	FormatMP4720p  OutputFormat = "mp4_720p"  // MP4 限制最高 720p
	FormatMKVBest  OutputFormat = "mkv_best"  // MKV 原始高畫質無損封裝
	FormatMP3320   OutputFormat = "mp3_320"   // 擷取純音訊 MP3 320kbps
	FormatM4A256   OutputFormat = "m4a_256"   // 擷取純音訊 M4A (AAC 256kbps)
)

// Extension 回傳對應格式的標準副檔名（不含前導點）。
func (f OutputFormat) Extension() string {
	switch f {
	case FormatMKVBest:
		return "mkv"
	case FormatMP3320:
		return "mp3"
	case FormatM4A256:
		return "m4a"
	default:
		return "mp4"
	}
}

// IsAudioOnly 判斷是否為純音訊格式；若要自動上傳 YouTube，純音訊會先封裝為 MP4。
func (f OutputFormat) IsAudioOnly() bool {
	return f == FormatMP3320 || f == FormatM4A256
}

// TaskStatus 表示佇列中單一媒體任務目前的生命週期狀態。
type TaskStatus string

const (
	StatusQueued      TaskStatus = "queued"      // 已加入佇列等待工作執行緒
	StatusDownloading TaskStatus = "downloading" // 正在透過 yt-dlp 下載
	StatusConverting  TaskStatus = "converting"  // 正在透過 FFmpeg 合併、轉檔或音訊封裝
	StatusUploading   TaskStatus = "uploading"   // 正在上傳至指定 YouTube 帳號
	StatusCompleted   TaskStatus = "completed"   // 全部步驟完成
	StatusFailed      TaskStatus = "failed"      // 執行失敗（詳細原因見 ErrorMessage）
	StatusCancelled   TaskStatus = "cancelled"   // 由使用者主動取消
)

// YouTubeAccount 儲存單一已綁定 YouTube 帳號的中繼資料。
// 支援兩種驗證模式：
//   - "api"：官方 Google OAuth 2.0（憑證存於 tokens/<TokenFilename>）
//   - "browser"：Chrome DevTools Protocol 獨立瀏覽器設定檔（存於 ProfileDir）
type YouTubeAccount struct {
	AccountID             string `json:"account_id"`              // 內部唯一帳號識別碼
	ChannelID             string `json:"channel_id"`              // YouTube 頻道 ID（UC 開頭）
	ChannelTitle          string `json:"channel_title"`           // YouTube 頻道名稱
	CustomLabel           string `json:"custom_label"`            // 使用者自訂的備註標籤（例如：主頻道、備份帳）
	TokenFilename         string `json:"token_filename"`          // API 模式下的 OAuth Token 檔名
	ClientSecretsFilename string `json:"client_secrets_filename"` // API 模式下封存於 tokens/ 的專屬 client_secrets.json 檔名
	ClientProjectID       string `json:"client_project_id"`       // 從專屬 client_secrets.json 解析出的 Google Cloud 專案 ID
	IsDefault             bool   `json:"is_default"`              // 是否為預設上傳帳號
	AuthMode              string `json:"auth_mode"`               // 驗證模式："api" 或 "browser"
	ProfileDir            string `json:"profile_dir"`             // 瀏覽器模式下的獨立 Profile 資料夾路徑
	Ready                 bool   `json:"ready"`                   // 執行期計算：Token 或 Profile 是否完整可用
}

// DisplayName 組合用於下拉選單與提示訊息的可讀名稱，含模式前綴標籤。
func (a YouTubeAccount) DisplayName() string {
	tag := "[API]"
	if a.AuthMode == "browser" {
		tag = "[瀏覽器]"
	}
	base := a.ChannelTitle
	if a.CustomLabel != "" && a.CustomLabel != a.ChannelTitle {
		base = a.CustomLabel + " (" + a.ChannelTitle + ")"
	}
	if strings.TrimSpace(base) == "" {
		base = a.AccountID
	}
	return tag + " " + base
}

// UploadOptions 封裝單一任務上傳至 YouTube 時所需的全部參數與中繼資料。
type UploadOptions struct {
	Enabled             bool     `json:"enabled"`               // 是否啟用自動上傳至 YouTube
	AccountID           string   `json:"account_id"`            // 指定目標 YouTube 帳號 ID（空值則使用預設帳號）
	TitleOverride       string   `json:"title_override"`        // 自訂影片標題（留空則沿用下載標題或檔名）
	Description         string   `json:"description"`           // 影片說明文字
	Tags                []string `json:"tags"`                  // 影片標籤清單
	PrivacyStatus       string   `json:"privacy_status"`        // 隱私權："private" / "unlisted" / "public"
	CategoryID          string   `json:"category_id"`           // YouTube 分類代碼（預設 "22" 人物與網誌）
	MadeForKids         bool     `json:"made_for_kids"`         // 是否標記為「為兒童打造」
	TranslateTargetLang string   `json:"translate_target_lang"` // 自動翻譯目標語系（空字串表示不翻譯，如 "zh-TW"、"en"、"ja"）
}

// MediaTask 代表任務佇列中的一筆工作（網路下載轉存，或本機檔案轉檔／上傳）。
type MediaTask struct {
	TaskID          string        `json:"task_id"`           // 任務唯一 ID
	URL             string        `json:"url"`               // 來源網址（本機任務為 local://檔名）
	Title           string        `json:"title"`             // 影片標題
	OutputDir       string        `json:"output_dir"`        // 本機輸出資料夾
	OutputFormat    OutputFormat  `json:"output_format"`     // 目標輸出格式
	UploadOptions   UploadOptions `json:"upload_options"`    // YouTube 上傳設定
	Status          TaskStatus    `json:"status"`            // 目前任務狀態
	Progress        float64       `json:"progress"`          // 即時進度百分比（0 ~ 100）
	SpeedText       string        `json:"speed_text"`        // 下載速度或目前步驟說明
	ETAText         string        `json:"eta_text"`          // 預估剩餘時間
	OutputPath      string        `json:"output_path"`       // 下載或轉檔後的本機檔案絕對路徑
	ThumbnailPath   string        `json:"thumbnail_path"`    // 縮圖檔案路徑（供純音訊轉 MP4 封面用）
	YouTubeVideoID  string        `json:"youtube_video_id"`  // 上傳成功後的 YouTube 影片 ID
	YouTubeURL      string        `json:"youtube_url"`       // 上傳成功後的完整觀看連結
	ErrorMessage        string        `json:"error_message"`                  // 失敗時的詳細錯誤訊息
	SourceLocalFile     string        `json:"source_local_file"`              // 若非空代表本機轉檔／直接上傳任務
	OriginalDescription string        `json:"original_description,omitempty"` // 下載時取得的原始影片說明（供完成後補傳沿用）
	OriginalTags        []string      `json:"original_tags,omitempty"`        // 下載時取得的原始影片標籤（供完成後補傳沿用）
}

// AppSettings 儲存使用者的跨平台應用程式設定，持久化於本機 settings.json。
type AppSettings struct {
	OutputDir             string `json:"output_dir"`              // 預設下載與轉檔輸出資料夾
	MaxConcurrentTasks    int    `json:"max_concurrent_tasks"`    // 同時並發執行的任務數上限（1~6）
	FFmpegPath            string `json:"ffmpeg_path"`             // 使用者自訂 FFmpeg 路徑（留空自動偵測）
	YtDlpPath             string `json:"yt_dlp_path"`             // 使用者自訂 yt-dlp 路徑（留空自動偵測）
	CookiesBrowser        string `json:"cookies_browser"`         // 讀取瀏覽器 Cookies 來源（chrome/edge/firefox...）
	CookiesFile           string `json:"cookies_file"`            // Netscape 格式 cookies.txt 路徑
	ClientSecretsPath     string `json:"client_secrets_path"`     // Google Cloud Desktop OAuth client_secrets.json 路徑
	DefaultPrivacy        string `json:"default_privacy"`         // YouTube 預設隱私權
	DefaultCategoryID     string `json:"default_category_id"`     // YouTube 預設分類 ID
	DefaultTags           string `json:"default_tags"`            // YouTube 預設標籤（逗號分隔字串）
	DefaultDescription    string `json:"default_description"`     // YouTube 預設影片說明
	DefaultMadeForKids    bool   `json:"default_made_for_kids"`   // YouTube 預設是否為兒童打造
	KeepLocalAfterUpload  bool   `json:"keep_local_after_upload"` // 上傳成功後是否保留本機下載檔案
	AutoUploadDefault     bool   `json:"auto_upload_default"`     // 有帳號時是否預設勾選自動上傳
	BrowserExecutablePath string `json:"browser_executable_path"` // 自訂 Chrome/Edge/Chromium 執行檔路徑
	BrowserHeadless       bool   `json:"browser_headless"`        // 瀏覽器上傳模式是否啟用無頭隱藏視窗
	TranslateProvider     string `json:"translate_provider"`      // 翻譯引擎："google"（免 Key）或 "gemini"
	TranslateTargetLang   string `json:"translate_target_lang"`   // 預設翻譯目標語系（空字串表示不翻譯）
	TranslateScope        string `json:"translate_scope"`         // 翻譯範圍："title" / "title_desc" / "all"
	TranslateKeepOriginal bool   `json:"translate_keep_original"` // 是否於譯文後方附帶保留原文
	GeminiAPIKey          string `json:"gemini_api_key"`          // Google Gemini API Key（僅使用 Gemini 引擎時需要）
	GeminiModel           string `json:"gemini_model"`            // Gemini 模型名稱（預設 gemini-2.5-flash）
}

// BinaryStatus 回報外部依賴工具（FFmpeg / yt-dlp / 瀏覽器）在本機的偵測狀態與版本。
type BinaryStatus struct {
	FFmpegPath   string `json:"ffmpeg_path"`
	FFmpegFound  bool   `json:"ffmpeg_found"`
	YtDlpPath    string `json:"yt_dlp_path"`
	YtDlpFound   bool   `json:"yt_dlp_found"`
	YtDlpVersion string `json:"yt_dlp_version"`
	BrowserPath  string `json:"browser_path"`
	BrowserFound bool   `json:"browser_found"`
}

// YtDlpVersionInfo 封裝本機 yt-dlp 版本與 GitHub 官方最新 Release 的比對結果。
type YtDlpVersionInfo struct {
	InstalledPath  string `json:"installed_path"`
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	HasUpdate      bool   `json:"has_update"`
	StatusText     string `json:"status_text"`
}
