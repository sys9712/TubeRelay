# RULES.md — 行雲流影（TubeRelay）AI 開發規範

> 本檔為每次開啟新對話的**最低限度開發紅線與工作契約**，請優先遵守且保持精簡。

## 1. 絕對紅線（不可破壞的架構原則）
- **純單機、零常駐伺服器（No Server）**：禁止引入常駐本機 HTTP/WebSocket 伺服器或第三方雲端中繼後端。前端只能透過 Wails 原生記憶體內 IPC（`window.go.main.App.*` 與 `window.runtime.EventsOn`）與 Go 溝通（唯一例外：Google OAuth 2.0 授權時於 `127.0.0.1:0` 開啟一次性回呼監聽器，收碼後立即關閉）。
- **單一輕量執行檔（~15–20 MB）**：禁止重新引入 Electron、Qt/PySide6、Playwright/Node.js 或肥大離線 AI 模型。前端維持零建置工具的原生 HTML/CSS/JS，透過 `//go:embed all:frontend` 打包。
- **無會員系統、憑證純本機**：所有設定、OAuth Token、專屬 `client_secrets.json` 與瀏覽器 Profile 皆以 `0600` 權限儲存於本機設定目錄，禁止寫死任何金鑰進程式碼或上傳至第三方。
- **本機設定目錄相容性**：產品顯示名稱為 **`行雲流影`**（`models.AppDisplayName`），但內部識別名 `models.AppName = "TubeRelay"` 與設定目錄 `~/.config/TubeRelay`（及 macOS/Windows 對應路徑）**不可隨意更名**，以免覆蓋或遺失既有使用者的帳號憑證與已安裝工具。
- **依賴就緒閘門**：`yt-dlp` 與 `FFmpeg` 未安裝就緒前，前後端皆須鎖定禁止加入下載佇列（本機轉檔需 `FFmpeg`）。
- **資料真實性**：YouTube Data API v3 採用 2026 官方政策（免費專案每日 100 支影片獨立上傳配額），**禁止**再寫入過時的「每日 6 支限制」說法。

## 2. 技術棧與命名規範
- **後端**：Go `1.24+` + Wails `v2.10.1`（Linux 建置需 `-tags webkit2_41`）。
- **核心外部依賴**：`chromedp`（瀏覽器 CDP 上傳）、`google.golang.org/api/youtube/v3`、`golang.org/x/oauth2`；翻譯引擎僅用 Go 標準庫 `net/http`（零外部套件）。
- **前端**：原生 Vanilla JS（`frontend/app.js`）、HTML（`frontend/index.html`）、深海藍 CSS（`frontend/style.css`）。
  - Linux WebKit2GTK 停用 `window.prompt` / `window.confirm` 與預設右鍵選單：**一律使用 `#app-modal`（`showModal`）與 `#ctx-menu`（呼叫 Wails 原生剪貼簿）**。
- **資料夾歸屬**：
  - `main.go` / `app.go`：Wails 進入點與公開 IPC 橋接方法。
  - `internal/models/`：跨模組共享結構與 JSON tag。
  - `internal/config/`：跨平台設定目錄與 `settings.json` 原子讀寫。
  - `internal/binaries/`：外部執行檔偵測、版本比對、自動安裝與跨平台 `HideWindow`。
  - `internal/downloader/`：`yt-dlp` 命令組裝與進度解析。
  - `internal/converter/`：`ffmpeg` / `ffprobe` 轉檔與純音訊封裝 MP4。
  - `internal/translator/`：Google 免費翻譯 + Gemini AI 雙引擎翻譯。
  - `internal/youtube/`：多帳號管理、API v3 上傳、CDP 瀏覽器上傳。
  - `internal/queue/`：並發信號量佇列與 URL 擷取。
- **註解規範**：所有程式碼檔案與新增函式均須附上**繁體中文**用途、運作方式與關鍵參數註解。

## 3. 溝通與交付習慣
- **全程使用繁體中文**回覆，回覆簡潔重點化；對同一檔案不可並行呼叫多次編輯工具。
- **修改範圍聚焦**：一次只處理單一功能或明確 Bug，不動無關程式碼與既有註解。
- **每次修改後必跑驗證指令**：
  ```bash
  go test ./... -v && go build -tags webkit2_41 ./...
  ```
- **發佈規則**：
  - 僅改文件/註解時，commit 訊息可附 `[skip ci]` 避免重跑三平台編譯。
  - 有功能或程式碼修正時，推送 `origin main` 後透過 GitHub Actions（workflow ID `441721472`）觸發 Linux / macOS / Windows 11 三平台打包並提供 run 連結。
