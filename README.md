# TubeRelay｜影流轉（Go + Wails 輕量單機版）

跨平台（**Linux / macOS / Windows 11**）原生單一執行檔桌面應用，**完全不架設後端伺服器（No Server）**，成品僅 **約 15–20 MB**（比 Python + Qt6 縮小 10 倍以上），整合多平台影音下載、FFmpeg 轉檔、批次佇列與 **指定 YouTube 帳號上傳**。

## 核心特色

- **極致輕量原生單一執行檔（Go + Wails v2）**：
  - 使用系統原生 WebView（Win11 WebView2 / macOS WebKit / Linux WebKit2GTK），不打包 Qt6、不打包 Electron、不打包 Playwright Node.js。
- **多平台影音下載與自動引擎安裝（`yt-dlp` + `FFmpeg`）**：
  - 支援 YouTube、Bilibili、X (Twitter)、Instagram 等數百個網站。
  - 若電腦尚未安裝 `yt-dlp` 或 `FFmpeg`，啟動或執行時會自動偵測並下載安裝至本機設定目錄，開箱即用。
- **格式轉換與音訊擷取（FFmpeg）**：
  - `MP4 (最佳畫質 / 1080p / 720p)`、`MKV`、`MP3 (320kbps)`、`M4A (256kbps)`。
  - 純音訊上傳 YouTube 時自動封裝成 MP4。
- **雙模式多組 YouTube 帳號管理**：
  - **官方 API 模式（推薦純背景）**：Google Cloud Console 免費版（每日 100 支影片獨立上傳配額、免信用卡），授權一次後 100% 純網路背景上傳、絕不跳瀏覽器驗證。
  - **瀏覽器模式（免 Google Cloud）**：使用 Go 原生 `chromedp` (CDP) 直接連線本機 Chrome / Edge 登入 YouTube Studio 上傳。

---

## 本機開發與建置

### 環境需求
- **Go 1.24+** 與 **Wails v2 CLI**（`go install github.com/wailsapp/wails/v2/cmd/wails@v2.10.1`）
- **FFmpeg**（`sudo apt install ffmpeg` / `brew install ffmpeg` / `winget install Gyan.FFmpeg`）
- **Linux 額外需求**：`sudo apt install libgtk-3-dev libwebkit2gtk-4.1-dev pkg-config`

### 建置單一執行檔
```bash
# Linux (Ubuntu 22.04/24.04 / Linux Mint 21/22)
wails build -tags webkit2_41 -ldflags "-s -w"

# macOS (.app)
wails build -ldflags "-s -w"

# Windows 11 (.exe)
wails build -ldflags "-s -w"
```

### 執行測試
```bash
go test ./... -v
```

---

## 程式碼架構與模組說明

本專案採用 **Go 後端 + Wails v2 原生 WebView 前端** 架構，前端靜態檔案於編譯期透過 `//go:embed` 直接嵌入單一執行檔；前後端完全透過 Wails 記憶體內 IPC 溝通，**不啟動任何本機 HTTP 伺服器**。

### 檔案與模組總覽

| 路徑 | 用途 | 運作方式與關鍵資訊 |
| --- | --- | --- |
| `main.go` | 應用程式主進入點 | 使用 `//go:embed` 嵌入 `frontend/` 與圖示，設定視窗尺寸與深海藍背景，並將 `App` 結構體綁定至 Wails。 |
| `app.go` | 前後端 IPC 橋接層 | 暴露所有供前端 `window.go.main.App.*` 呼叫的公開方法（設定讀寫、帳號管理、任務入列、原生檔案選擇框與剪貼簿），並以 `EventsEmit` 推送 `task:updated`、`log:line`、`accounts:updated`、`binaries:updated` 事件。 |
| `internal/models/models.go` | 核心資料模型定義 | 集中定義 `OutputFormat`、`TaskStatus`、`YouTubeAccount`、`UploadOptions`、`MediaTask`、`AppSettings`、`BinaryStatus` 與 `YtDlpVersionInfo`，確保 Go 與前端 JSON 欄位一致。 |
| `internal/config/config.go` | 本機設定與目錄管理 | 依作業系統建立設定根目錄（Linux `~/.config/TubeRelay`、macOS `~/Library/Application Support/TubeRelay`、Windows `%APPDATA%\TubeRelay`），負責 `settings.json` 讀寫（0600 權限＋原子寫入）與預設輸出資料夾防撞名處理。 |
| `internal/binaries/binaries.go` | 外部工具偵測與自動安裝 | 依序搜尋使用者指定路徑、應用專屬 `bin/`、常見系統路徑與 `PATH`；提供 `yt-dlp` 版本比對與一鍵下載，以及跨平台靜態版 `FFmpeg` / `FFprobe` 自動下載安裝（Windows/Linux 取自 BtbN、macOS 原生支援 arm64/amd64 取自 GitHub `ffmpeg-static` 與 Martin Riedl 備援）。 |
| `internal/binaries/cmd_windows.go` / `cmd_unix.go` | 跨平台子行程視窗控制 | 透過 Go build tags 條件編譯：Windows 設定 `CREATE_NO_WINDOW` 避免呼叫 `yt-dlp`/`ffmpeg` 時閃出黑框；Linux/macOS 為空實作。 |
| `internal/downloader/downloader.go` | 多平台影音下載引擎 | 封裝 `yt-dlp` CLI，以自訂 `--progress-template` 與 `--print` 解析百分比、速度、ETA、標題與最終檔案路徑，另開 goroutine 排空 `stderr` 防死鎖，並支援 Cookies 與自動縮圖下載。 |
| `internal/converter/converter.go` | 影音轉檔與音訊封裝 | 封裝 `ffprobe`（測總時長）與 `ffmpeg`（`-progress pipe:1` 即時回報進度），支援 MP4/MKV/MP3/M4A 轉檔，並可將純音訊自動搭配封面縮圖封裝成 YouTube 可接受的 MP4。 |
| `internal/queue/queue.go` | 並發任務佇列管線 | 以信號量（`chan struct{}`）限制同時執行任務數（1~6），串聯「網址下載 / 本機轉檔 → 音訊封裝 → 自動語文翻譯 → YouTube 上傳」全流程，並提供單筆取消、重試、清除已完成項目與 `ExtractURLs` 多連結解析。 |
| `internal/translator/translator.go` | 標題／說明／標籤自動翻譯 | 純 Go 標準庫實作（約 +30 KB），支援 **Google 免費翻譯（免 Key）** 與 **Google Gemini AI（結構化 JSON 翻譯）** 雙引擎切換，支援保留原文與失敗自動降級。 |
| `internal/youtube/accounts.go` | YouTube 多帳號管理 | 讀寫鎖保護 `youtube_accounts.json`，同時管理 API 模式（Token 檔）與瀏覽器模式（獨立 Profile 目錄）的新增、設為預設、修改標籤與移除清理。 |
| `internal/youtube/api_uploader.go` | 官方 API v3 授權與上傳 | 以一次性 `127.0.0.1` 隨機埠完成 OAuth 2.0 授權並立即關閉（無常駐伺服器）；上傳時自動續期 Token 並以 4MB 分塊續傳（`videos.insert`）即時回報進度。 |
| `internal/youtube/browser_uploader.go` | 瀏覽器 CDP 登入與上傳 | 使用純 Go `chromedp` 控制本機 Chrome/Edge，透過 `dom.GetDocument(WithPierce)` 與 `deepQuery` 穿透 YouTube Studio 的 Shadow DOM 完成送檔、填寫表單、隱私權與發布。 |
| `internal/youtube/uploader.go` | YouTube 上傳分派層 | 依目標帳號的 `auth_mode` 自動分派至官方 API 或瀏覽器 CDP 上傳引擎。 |
| `frontend/index.html` | 桌面介面 HTML 結構 | 定義 4 大分頁、自訂深色右鍵選單（`#ctx-menu`）、自訂 Modal 對話框（`#app-modal`）與底部狀態列。 |
| `frontend/app.js` | 前端互動與事件控制器 | 綁定所有按鈕、表單與 Wails 後端即時事件；實作自訂右鍵剪貼簿選單與自訂 Modal，確保 Linux WebKit2GTK 下行為一致。 |
| `frontend/style.css` | 深海藍主題樣式表 | 定義深色主題 CSS 變數、表單/表格/進度條樣式，以及 `color-scheme: dark` 修正下拉選單配色。 |

### 本機資料儲存位置

所有設定與授權資料皆僅儲存於使用者本機（檔案權限 `0600`），不經過任何第三方伺服器：
- **Linux**：`~/.config/TubeRelay/`
- **macOS**：`~/Library/Application Support/TubeRelay/`
- **Windows**：`%APPDATA%\TubeRelay\`

目錄內容包含：`settings.json`（全域設定）、`youtube_accounts.json`（帳號索引）、`tokens/`（OAuth Token）、`browser_profiles/`（獨立瀏覽器 Profile）與 `bin/`（自動安裝的 `yt-dlp`、`ffmpeg`、`ffprobe`）。

