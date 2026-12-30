# TASKS.md — 任務與進度交接檔

> 最後更新：2026-12-30 ｜ 目前版本：**`v3.0.0`**（直升 **Wails v3.2.0 + Go 1.26.0**，完成舊檔清理與全專案程式碼稽核修正）

## 1. 已完成並驗證
- [x] **直升 Wails v3.2.0 + Go 1.26.0**：
  - 移除 `wails.json`、`frontend/wailsjs/`、`build/TubeRelay/`（PyInstaller 殘留）、重複的 `assets/` 圖示（`icon.icns` 已搬移至 `build/darwin/icons.icns`）。
  - `main.go` / `app.go` 改寫為 Wails v3 Service（`ServiceStartup` / `ServiceShutdown`）＋ `RegisterEvent` 強型別事件。
  - 前端改用 `wails3 generate bindings -b -names -clean=true` 產生的零 npm 原生 ES Module bindings 與 `/wails/runtime.js`。
  - GitHub Actions 升級至 `ubuntu-24.04`（GTK4 + WebKitGTK 6.0）、Go `1.26`、`wails3@v3.2.0`。
- [x] **全專案資料與程式碼稽核修正（8+ 項）**：
  1. `internal/config/config.go`：抽取 `normalizeSettings` 供 `loadFromDisk` 與 `Save` 共用，補齊空預設值與並發上限裁切，並於寫入/改名失敗時清理 `.tmp`。
  2. `internal/models/models.go` + `internal/queue/queue.go` + `app.go`：新增 `MediaTask.OriginalDescription` / `OriginalTags`；修正「上傳 YouTube」補傳遺失原影片說明、標籤、縮圖與忽略 `#dl-desc`/`#dl-translate-lang` 的問題，並跳過重複轉檔。
  3. `internal/queue/queue.go`：修正本機 `.mp4` 轉 `mp4_1080p` / `mp4_720p` 被略過的問題；任務結束自動清理 `cancels` map；重試清空舊路徑；不保留本機檔時同步移除縮圖。
  4. `internal/binaries/binaries.go`：Linux `yt-dlp` 與 FFmpeg 支援 `arm64`；新增 `copyFileAtomic` 串流複製取代整包讀入記憶體；全面補齊 `.tmp` 失敗清理與 `Close()` 錯誤檢查。
  5. `internal/translator/translator.go`：Gemini API Key 由 URL query string 移至 `x-goog-api-key` HTTP Header。
  6. `internal/youtube/api_uploader.go`：新增 `writeFileAtomic`（`0600`）用於封存憑證副本、初次 Token 與續期 Token。
  7. `internal/youtube/accounts.go`：原子寫入失敗清理 `.tmp`，移除瀏覽器帳號時防止誤刪根目錄 `ProfilesDir`。
  8. `internal/youtube/browser_uploader.go`：新增 `jsQuote`（`json.Marshal` + 跳脫 U+2028/U+2029）取代 Go `%q` 避免 JS 跳脫錯誤。
  9. `frontend/index.html` + `frontend/app.js`：補齊「本機轉檔 / 上傳」頁的 `#local-translate-lang`；修正瀏覽器模式登入成功誤顯示「已自動封存專屬憑證」的 Toast；`EnsureDependencies` 加 `atomic.Bool` 防重複並發執行。

## 2. 待辦清單（Next Steps，依優先順序）
1. **實機驗收 Wails v3.2.0 三平台成品**（使用者端確認）：
   - Linux（Ubuntu 24.04+ / GTK4 + WebKitGTK 6.0）、macOS (`arm64`)、Windows 11 (`amd64`) 啟動、右鍵選單、Modal 對話框與原生檔案選擇器。
   - 驗證 macOS `FFmpeg` 自動下載安裝、多組 API 帳號專屬憑證切換、補傳保留說明/標籤、與雙引擎翻譯上傳效果。
2. **macOS Intel (`amd64`) / Universal 建置**（視需求）。
3. **Android 端模組**（暫緩，待桌面 v3 穩定後評估）。

## 3. 已知小問題（Known Issues）
- **Linux 系統執行期依賴**：Wails v3.1+ 改用 GTK4 + WebKitGTK 6.0，舊版僅有 WebKit2GTK 4.1 的系統（如 Ubuntu 22.04）需使用 Ubuntu 24.04+ 或自行安裝對應 runtime。
- **並發任務數滑桿需重啟生效**：修改「同時執行任務數（1–6）」後須重開程式才套用新上限（介面已標註「重啟生效」）。
- **瀏覽器模式無頭上傳偶遇 Google 風險驗證**：若帳號被 Google 要求「驗證您的身分」，無頭模式會中止並提示關閉無頭模式或改用「官方 API 模式」。
