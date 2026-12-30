# 行雲流影（Go + Wails v3 輕量單機版）

跨平台（**Linux / macOS / Windows 11**）原生單一執行檔桌面應用，**完全不架設後端伺服器（No Server）**，基於 **Go 1.26 + Wails v3.2.0** 建構，整合多平台影音下載、FFmpeg 轉檔、自動語文翻譯、批次佇列與 **指定 YouTube 帳號上傳**。

## 核心特色

- **極致輕量原生單一執行檔（Go 1.26 + Wails v3.2.0）**：
  - 使用系統原生 WebView（Win11 WebView2 / macOS WebKit / Linux GTK4 + WebKitGTK 6.0），零 npm/Vite 依賴，直接以 Wails v3 原生 ES Module bindings 與 `/wails/runtime.js` 溝通。
- **多平台影音下載與自動引擎安裝（`yt-dlp` + `FFmpeg`）**：
  - 支援 YouTube、Bilibili、X (Twitter)、Instagram 等數百個網站，支援 `amd64` 與 Linux `arm64` 架構。
  - 若電腦尚未安裝 `yt-dlp` 或 `FFmpeg`，啟動時會自動偵測並串流下載安裝至本機設定目錄，開箱即用；未安裝就緒前自動鎖定執行按鈕防誤操作。
- **格式轉換與音訊擷取（FFmpeg）**：
  - `MP4 (最佳畫質 / 1080p / 720p)`、`MKV`、`MP3 (320kbps)`、`M4A (256kbps)`。
  - 純音訊上傳 YouTube 時自動封裝成 MP4（含縮圖封面）。
- **雙引擎自動語文翻譯（Google 免費翻譯 + Gemini AI）**：
  - 下載佇列與本機轉檔分頁皆可直接指定翻譯目標語系（10 種語系）；Gemini 金鑰透過 `x-goog-api-key` Header 安全傳遞，失敗自動降級 Google 免費翻譯。
- **雙模式多組 YouTube 帳號管理**：
  - **官方 API 模式（推薦純背景）**：Google Cloud Console 免費版（每日 100 支影片獨立上傳配額、免信用卡），每個 API 帳號自動封存獨立的 `client_secrets.json` 副本，授權一次後 100% 純網路背景上傳。
  - **瀏覽器模式（免 Google Cloud）**：使用 Go 原生 `chromedp` (CDP) 直接連線本機 Chrome / Edge 登入 YouTube Studio 上傳。

---

## 本機開發與建置

### 環境需求
- **Go 1.26+** 與 **Wails v3.2.0 CLI**（`go install github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0`）
- **FFmpeg**（`sudo apt install ffmpeg` / `brew install ffmpeg` / `winget install Gyan.FFmpeg`；亦可由程式自動安裝）
- **Linux 額外需求（Ubuntu 24.04+）**：`sudo apt install libgtk-4-dev libwebkitgtk-6.0-dev pkg-config`

### 產生綁定並建置單一執行檔
```bash
# 1. 產生原生 ES Module 前後端綁定檔（免 Node/npm）
wails3 generate bindings -b -names -clean=true

# 2. 編譯 Linux (GTK4 + WebKitGTK 6.0)
CGO_ENABLED=1 go build -tags production -trimpath -buildvcs=false -ldflags="-w -s" -o build/bin/TubeRelay .

# 3. 編譯 macOS (arm64)
CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 CGO_CFLAGS="-mmacosx-version-min=12.0" CGO_LDFLAGS="-mmacosx-version-min=12.0" \
  go build -tags production -trimpath -buildvcs=false -ldflags="-w -s" -o build/bin/TubeRelay .

# 4. 編譯 Windows 11 (amd64)
wails3 generate syso -arch amd64 -icon build/windows/icon.ico -manifest build/windows/wails.exe.manifest -info build/windows/info.json -out wails_windows_amd64.syso
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags production -trimpath -buildvcs=false -ldflags="-w -s -H windowsgui" -o build/bin/TubeRelay.exe .
rm -f wails_windows_amd64.syso
```

### 執行檢查與測試
```bash
go vet ./... && go test ./... -v && node --check frontend/app.js
```

---

## 程式碼架構與模組說明

本專案採用 **Go 後端 + Wails v3 Service IPC + 原生 WebView 前端** 架構，前端靜態檔案（含 `frontend/bindings/`）於編譯期透過 `//go:embed all:frontend` 直接嵌入單一執行檔；前後端透過 `/wails/runtime.js` 記憶體內 IPC 溝通，**不啟動任何本機 HTTP 伺服器**。

| 路徑 | 用途 | 運作方式與關鍵資訊 |
| --- | --- | --- |
| `main.go` | 應用程式主進入點 | 使用 `//go:embed` 嵌入 `frontend/` 與圖示，註冊自訂事件與 `App` Service，啟動 Wails v3 視窗（GTK4 / WebKit / WebView2）。 |
| `app.go` | Wails v3 Service 橋接層 | 實作 `ServiceStartup` / `ServiceShutdown`，暴露所有 RPC 方法給 `frontend/bindings/`，並以 `app.Event.Emit` 推送即時事件。 |
| `build/config.yml` | Wails v3 桌面建置設定 | 管理產品名稱「行雲流影」、識別碼 `com.sys9712.tuberelay` 與版本 `3.0.0`。 |
| `build/darwin/` / `build/windows/` | 平台打包資源 | macOS `Info.plist` + `icons.icns`；Windows `info.json` + `icon.ico` + `wails.exe.manifest`。 |
| `internal/models/models.go` | 核心資料模型定義 | 定義 `AppVersion = "3.0.0"`、`OutputFormat`、`TaskStatus`、`YouTubeAccount`、`UploadOptions`、`MediaTask`（含 `OriginalDescription` / `OriginalTags`）、`AppSettings` 等結構。 |
| `internal/config/config.go` | 本機設定與目錄管理 | 跨平台設定目錄初始化與 `normalizeSettings` 統一正規化（原子寫入 `0600` 並於錯誤時清理 `.tmp`）。 |
| `internal/binaries/binaries.go` | 外部工具偵測與自動安裝 | 支援 Linux `amd64`/`arm64` 的 `yt-dlp` 與 FFmpeg 下載；採用串流 `copyFileAtomic` 與完整 `.tmp` 清理；macOS 原生支援 `arm64`/`amd64`（`ffmpeg-static` + Martin Riedl 備援）。 |
| `internal/binaries/cmd_windows.go` / `cmd_unix.go` | 跨平台子行程視窗控制 | Windows 設定 `CREATE_NO_WINDOW` 避免呼叫 CLI 工具閃出黑框。 |
| `internal/downloader/downloader.go` | 多平台影音下載引擎 | 封裝 `yt-dlp` CLI，解析百分比、速度、ETA、標題、原始說明 JSON 與原始標籤 JSON，獨立 goroutine 排空 `stderr`。 |
| `internal/converter/converter.go` | 影音轉檔與音訊封裝 | 封裝 `ffprobe` 與 `ffmpeg -progress pipe:1`，支援本機 MP4 降解析度（1080p/720p）與純音訊封裝 MP4。 |
| `internal/queue/queue.go` | 並發任務佇列管線 | 信號量控管並發（1~6），保留下載原始說明與標籤供補傳沿用，完成後自動釋放 `cancels` 並於不保留本機檔時同步移除縮圖。 |
| `internal/translator/translator.go` | 標題／說明／標籤自動翻譯 | 純 Go 標準庫實作（約 +30 KB），Google 免費翻譯 + Gemini AI（`x-goog-api-key` Header）雙引擎，失敗自動降級。 |
| `internal/youtube/accounts.go` | YouTube 多帳號管理 | 讀寫鎖保護 `youtube_accounts.json`，原子寫入並於刪除瀏覽器帳號時防止誤刪根目錄 `ProfilesDir`。 |
| `internal/youtube/api_uploader.go` | 官方 API v3 授權與上傳 | 一次性 `127.0.0.1:0` OAuth 2.0 授權、原子封存每帳號 `client_secrets.json` 與續期 Token、4MB 分塊續傳。 |
| `internal/youtube/browser_uploader.go` | 瀏覽器 CDP 登入與上傳 | 純 Go `chromedp` 穿透 Shadow DOM；使用 `jsQuote`（`json.Marshal`）安全跳脫所有注入的 JS 字串。 |
| `internal/youtube/uploader.go` | YouTube 上傳分派層 | 依帳號 `auth_mode` 自動分派至官方 API 或瀏覽器 CDP 上傳引擎。 |
| `frontend/index.html` / `app.js` / `style.css` | 桌面介面前端 | 零 npm 依賴的原生 HTML/CSS/ES Module，涵蓋下載佇列、本機轉檔（含翻譯語系選單）、帳號管理、設定與自訂右鍵選單/Modal。 |

### 本機資料儲存位置

所有設定與授權資料皆僅儲存於使用者本機（檔案權限 `0600`），**沿用 `TubeRelay` 目錄確保無縫升級**：
- **Linux**：`~/.config/TubeRelay/`
- **macOS**：`~/Library/Application Support/TubeRelay/`
- **Windows**：`%APPDATA%\TubeRelay\`
