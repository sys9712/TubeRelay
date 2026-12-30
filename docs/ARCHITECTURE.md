# ARCHITECTURE.md — 行雲流影（TubeRelay）架構現況

> 本檔說明 **`v3.0.0`（Wails v3.2.0 + Go 1.26）** 的整體系統架構、模組職責、資料流與核心設計模式。

## 1. 目錄結構總覽

```text
media-transfer-desktop/
├── main.go                           # 程式進入點：//go:embed all:frontend 與圖示，註冊 Service 與 Events，啟動 Wails v3 視窗
├── app.go                            # Wails v3 Service IPC 層：實作 ServiceStartup/ServiceShutdown，暴露 32 個公開方法
├── build/
│   ├── config.yml                    # Wails v3 桌面建置中繼設定（productName: 行雲流影，version: 3.0.0）
│   ├── appicon.png                   # 1024x1024 應用程式主圖示
│   ├── darwin/                       # macOS Info.plist 與 icons.icns
│   └── windows/                      # Windows icon.ico、info.json 與 wails.exe.manifest
├── frontend/
│   ├── index.html                    # 4 大分頁 UI + 自訂右鍵選單 (#ctx-menu) + 自訂 Modal (#app-modal)
│   ├── app.js                        # 原生 ES Module 主控腳本（匯入 /wails/runtime.js 與 ./bindings/）
│   ├── style.css                     # 深海藍主題 CSS 變數與下拉選單深色修正
│   └── bindings/                     # wails3 generate bindings -b -names -clean=true 產生的原生 JS 綁定與事件常數
├── internal/
│   ├── models/models.go              # 全域資料結構（含 MediaTask.OriginalDescription / OriginalTags，AppVersion = "3.0.0"）
│   ├── config/config.go              # 跨平台設定目錄建立、normalizeSettings 統一正規化與原子寫入
│   ├── binaries/
│   │   ├── binaries.go               # yt-dlp / FFmpeg / 瀏覽器偵測、Linux amd64/arm64 串流原子複製安裝
│   │   ├── cmd_windows.go            # Windows 條件編譯：CREATE_NO_WINDOW 隱藏子行程黑框
│   │   └── cmd_unix.go               # Linux / macOS 條件編譯：HideWindow 空實作
│   ├── downloader/downloader.go      # yt-dlp 參數組裝、進度/標題/說明/標籤 JSON 即時解析
│   ├── converter/converter.go        # ffprobe 時長探測、ffmpeg 轉檔與純音訊封裝 MP4
│   ├── translator/translator.go      # Google 免費翻譯 + Gemini AI（x-goog-api-key Header）雙引擎翻譯
│   ├── youtube/
│   │   ├── accounts.go               # 多帳號讀寫鎖管理、原子寫入與防誤刪根目錄保護
│   │   ├── api_uploader.go           # 一次性 Loopback OAuth 2.0、每帳號憑證原子封存、4MB 分塊續傳
│   │   ├── browser_uploader.go       # 純 Go chromedp 穿透 Shadow DOM 與 jsQuote 安全字串跳脫
│   │   └── uploader.go               # 依帳號 auth_mode 分派至 API 或 Browser 上傳器
│   └── queue/queue.go                # 並發信號量佇列、URL 抽取、串聯「下載→轉檔→翻譯→上傳」與資源清理
└── .github/workflows/build-release.yml # Ubuntu 24.04 (GTK4/WebKitGTK 6.0) / macOS arm64 / Windows 11 建置
```

## 2. 核心資料流與前後端契約

### 2.1 Wails v3 Service IPC 與事件匯流排
- **前端 → 後端**：透過 `frontend/bindings/github.com/sys9712/TubeRelay/app.js` 匯出函式呼叫（`$Call.ByName("main.App.<Method>", ...)`），免除 npm/Vite。
- **後端 → 前端（`app.Event.Emit` + `Events.On`；payload 位於 `ev.data`）**：
  - `task:updated`：單筆 `models.MediaTask` 快照（於 `main.go` 強型別註冊）。
  - `log:line`：`yt-dlp` / `FFmpeg` / 翻譯 / YouTube 上傳即時日誌行。
  - `accounts:updated`：帳號新增、改名、設預設或移除後同步刷新。
  - `binaries:updated`：`yt-dlp` 或 `FFmpeg` 自動下載安裝完成後刷新狀態列並解鎖主按鈕。

### 2.2 完整任務執行管線（`internal/queue/queue.go`）
1. **入列與並發控制**：前端提交 `BatchEnqueueRequest`、`LocalTaskRequest` 或 `UploadCompletedTask` → 驗證依賴就緒 → `queue.Manager.Enqueue` 以信號量控管並發（1–6，預設 2）。
2. **來源處理**：
   - 網路網址：`downloader.Download` 執行 `yt-dlp`，擷取標題、說明與標籤 JSON，同步保存於 `MediaTask.OriginalDescription` / `OriginalTags` 供後續補傳沿用。
   - 本機檔案：目標副檔名不同、或明確選擇 `mp4_1080p` / `mp4_720p` 降解析度時，執行 `converter.ConvertMedia`。補傳已完成下載任務時 `OutputFormat` 留空以跳過重複轉檔。
3. **純音訊封裝**：若啟用上傳且為純音訊，使用 `WrapAudioAsMP4ForYouTube` 搭配縮圖（補傳亦會沿用原任務 `ThumbnailPath`）封裝為暫存 H.264/AAC MP4。
4. **自動翻譯（選用）**：下載頁、本機轉檔頁與補傳皆支援指定 `TranslateTargetLang`；失敗時印警告並退回原文繼續上傳。
5. **YouTube 上傳與清理**：完成後若 `!KeepLocalAfterUpload && SourceLocalFile == ""`，同步刪除本機輸出檔與對應縮圖；任務結束 `defer` 釋放 `m.cancels[taskID]`。

### 2.3 本機持久化儲存結構
所有設定與憑證均以 `0600` 權限＋`.tmp` 原子改名（失敗清理 `.tmp`）寫入本機設定根目錄（Linux `~/.config/TubeRelay/`、macOS `~/Library/Application Support/TubeRelay/`、Windows `%APPDATA%\TubeRelay\`）。
