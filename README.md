# TubeRelay｜影流轉（Go + Wails 輕量單機版）

跨平台（**Linux / macOS / Windows 11**）原生單一執行檔桌面應用，**完全不架設後端伺服器（No Server）**，成品僅 **約 15–20 MB**（比 Python + Qt6 縮小 10 倍以上），整合多平台影音下載、FFmpeg 轉檔、批次佇列與 **指定 YouTube 帳號上傳**。

## 核心特色

- **極致輕量原生單一執行檔（Go + Wails v2）**：
  - 使用系統原生 WebView（Win11 WebView2 / macOS WebKit / Linux WebKit2GTK），不打包 Qt6、不打包 Electron、不打包 Playwright Node.js。
- **多平台影音下載（內建一鍵下載／更新 `yt-dlp`）**：
  - 支援 YouTube、Bilibili、X (Twitter)、Instagram 等數百個網站。
  - 若電腦尚未安裝 `yt-dlp`，首次下載或點擊「一鍵下載 / 更新 yt-dlp」會自動取得最新版官方引擎，日後 YouTube 改版免重新編譯軟體。
- **格式轉換與音訊擷取（FFmpeg）**：
  - `MP4 (最佳畫質 / 1080p / 720p)`、`MKV`、`MP3 (320kbps)`、`M4A (256kbps)`。
  - 純音訊上傳 YouTube 時自動封裝成 MP4。
- **雙模式多組 YouTube 帳號管理**：
  - **官方 API 模式（推薦純背景）**：Google Cloud Console 免費版（免信用卡），授權一次後 100% 純網路背景上傳、絕不跳瀏覽器驗證。
  - **瀏覽器模式（免 Google Cloud）**：使用 Go 原生 `chromedp` (CDP) 直接連線本機 Chrome / Edge，無每日 6 支影片配額限制。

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
