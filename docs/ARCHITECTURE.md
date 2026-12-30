# ARCHITECTURE.md — 行雲流影（TubeRelay）架構現況

> 本檔說明截至 `v2.0.0`（commit `cfa1d61`）的整體系統架構、模組職責、資料流與核心設計模式。

## 1. 目錄結構總覽

```text
media-transfer-desktop/
├── main.go                           # 程式進入點：//go:embed frontend/ 與圖示，啟動 Wails 原生視窗
├── app.go                            # Wails IPC 橋接層：暴露 window.go.main.App.* 與推送 EventsEmit
├── wails.json                        # Wails 專案與跨平台打包中繼資料（productName: 行雲流影）
├── frontend/
│   ├── index.html                    # 4 大分頁 UI + 自訂右鍵選單 (#ctx-menu) + 自訂 Modal (#app-modal)
│   ├── app.js                        # 前端狀態管理、IPC 呼叫、事件監聽與按鈕閘門控制
│   └── style.css                     # 深海藍主題 CSS 變數與 WebKit2GTK 下拉選單配色修正
├── internal/
│   ├── models/models.go              # 全域資料結構（MediaTask / YouTubeAccount / AppSettings 等）
│   ├── config/config.go              # 跨平台設定目錄建立、settings.json 原子讀寫與輸出路徑防撞名
│   ├── binaries/
│   │   ├── binaries.go               # yt-dlp / FFmpeg / 瀏覽器偵測、版本比對與跨平台靜態版自動下載
│   │   ├── cmd_windows.go            # Windows 條件編譯：CREATE_NO_WINDOW 隱藏子行程黑框
│   │   └── cmd_unix.go               # Linux / macOS 條件編譯：HideWindow 空實作
│   ├── downloader/downloader.go      # yt-dlp 參數組裝、進度/標題/說明/標籤 JSON 即時解析
│   ├── converter/converter.go        # ffprobe 時長探測、ffmpeg 轉檔與純音訊封裝 MP4
│   ├── translator/translator.go      # Google 免費翻譯 + Gemini AI 結構化 JSON 雙引擎翻譯
│   ├── youtube/
│   │   ├── accounts.go               # 多帳號讀寫鎖管理、Token/專屬憑證/Profile 路徑計算與清理
│   │   ├── api_uploader.go           # 一次性 Loopback OAuth 2.0、每帳號憑證封存、4MB 分塊續傳
│   │   ├── browser_uploader.go       # 純 Go chromedp 穿透 Shadow DOM 登入與 YouTube Studio 自動上傳
│   │   └── uploader.go               # 依帳號 auth_mode 分派至 API 或 Browser 上傳器
│   └── queue/queue.go                # 並發信號量佇列、URL 抽取、串聯「下載→轉檔→翻譯→上傳」管線
└── .github/workflows/build-release.yml # Linux / macOS (arm64) / Windows 11 三平台自動建置
```

## 2. 核心資料流與前後端契約

### 2.1 Wails IPC 與事件匯流排
- **前端 → 後端（同步/非同步 RPC）**：`window.go.main.App.<Method>()` 對應 `app.go` 所有公開方法。
- **後端 → 前端（事件推送 `wailsRuntime.EventsEmit`）**：
  - `task:updated`：單筆 `models.MediaTask` 快照，驅動佇列進度條與按鈕重繪。
  - `log:line`：`yt-dlp` / `FFmpeg` / 翻譯 / YouTube 上傳即時日誌行。
  - `accounts:updated`：帳號新增、改名、設預設或移除後同步刷新所有下拉選單與列表。
  - `binaries:updated`：`yt-dlp` 或 `FFmpeg` 自動下載安裝完成後刷新狀態列並解鎖主按鈕。

### 2.2 完整任務執行管線（`internal/queue/queue.go`）
1. **入列與並發控制**：前端提交 `BatchEnqueueRequest` 或 `LocalTaskRequest` → 驗證 `yt-dlp`/`FFmpeg` 就緒 → `queue.Manager.Enqueue` 以帶緩衝 `sem chan struct{}`（容量 1–6，預設 2）控管同時執行數，每筆任務配置獨立 `context.CancelFunc`。
2. **來源處理**：
   - 網路網址：`downloader.Download` 執行 `yt-dlp`，以 `--progress-template` 解析百分比/速度/ETA，並以 `--print before_dl:__TR_DESC_JSON__%(description)j` 與 `__TR_TAGS_JSON__%(tags)j` 安全擷取原始說明與標籤（另開 goroutine 排空 `stderr` 防 Pipe 阻塞）。
   - 本機檔案：若目標格式與副檔名不同，呼叫 `converter.ConvertMedia` 透過 `ffmpeg -progress pipe:1` 即時回報進度。
3. **純音訊封裝**：若啟用上傳且輸出為純音訊（`.mp3/.m4a/.wav/.flac/.ogg/.opus`），自動呼叫 `WrapAudioAsMP4ForYouTube` 搭配縮圖或深色底圖封裝為暫存 H.264/AAC MP4（上傳後自動刪除暫存檔）。
4. **自動翻譯（選用）**：若 `TranslateTargetLang != ""`，呼叫 `translator.TranslateMetadata` 翻譯標題、說明與（選配）標籤；翻譯失敗印警告並退回原文繼續上傳。
5. **YouTube 上傳**：`youtube.UploadVideo` 依帳號 `auth_mode` 分派至官方 API v3 或瀏覽器 CDP；完成後依 `KeepLocalAfterUpload` 決定是否保留本機下載檔。

### 2.3 本機持久化儲存結構
所有設定與憑證均以 `0600` 權限＋`.tmp` 原子改名寫入本機設定根目錄：
- **Linux**：`~/.config/TubeRelay/`
- **macOS**：`~/Library/Application Support/TubeRelay/`
- **Windows**：`%APPDATA%\TubeRelay\`

```text
<ConfigRoot>/
├── settings.json                         # AppSettings（全域設定、翻譯引擎、Gemini Key）
├── youtube_accounts.json                 # []YouTubeAccount 帳號索引
├── tokens/
│   ├── <AccountID>.json                  # API 模式 OAuth 2.0 Access/Refresh Token
│   └── <AccountID>_client_secrets.json   # 該帳號專屬封存的 Google Cloud client_secrets.json
├── browser_profiles/<AccountID>/         # 瀏覽器模式獨立 Chrome/Edge UserDataDir
└── bin/                                  # 自動下載安裝的 yt-dlp / ffmpeg / ffprobe
```

## 3. 關鍵設計模式
- **啟動依賴閘門與自動安裝**：`DOMContentLoaded` 觸發 `GetBinaryStatus()`（缺少工具時鎖定 `#btn-enqueue` 與 `#btn-submit-local`），同時背景執行 `EnsureDependencies()` 非同步補裝缺失工具，完成後推送 `binaries:updated` 自動解鎖。
- **跨平台 FFmpeg 靜態下載**：Windows/Linux 取自 `BtbN/FFmpeg-Builds`；macOS 依 `runtime.GOARCH`（`arm64`/`amd64`）優先從 GitHub `eugeneware/ffmpeg-static` 下載 `.gz`（約 18 MB），失敗自動切換 Martin Riedl Build Server `.zip` 備援，並執行 `xattr -d com.apple.quarantine`。
- **每帳號獨立憑證封存**：每次 `AuthorizeAPIAccount` 成功時，自動將當次 `client_secrets.json` 複製封存為 `tokens/<AccountID>_client_secrets.json` 並解析 `project_id` 顯示於列表；後續上傳與 Token 續期優先讀取該專屬副本，支援 N 個 API 帳號對應 N 個獨立 Google Cloud 專案。
- **中繼資料優先序與淨化**：說明與標籤依序取「本次輸入 → 設定預設值 → 原影片原始資料」；標籤經 `sanitizeYouTubeTags` 過濾 `<`/`>`、去重並控管總長度 ≤ 480 字元（標題 ≤ 100 字元、說明 ≤ 5000 字元）。
- **雙引擎翻譯降級機制**：Gemini 模式使用 `responseMimeType: "application/json"` 一次翻譯並保留 URL/Emoji/時間軸；若 Key 未填或 API 異常自動降級至 Google 免費翻譯（長文依換行每 1500 字元分段）。
- **Shadow DOM 穿透（瀏覽器模式）**：透過 CDP `dom.Enable()` + `dom.GetDocument().WithDepth(-1).WithPierce(true)` 尋找 `<input type="file">`，並以遞迴 `deepQuery` JS 與 `document.execCommand('insertText')` 操作 Polymer 表單。
