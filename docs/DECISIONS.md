# DECISIONS.md — 決策與避坑紀錄

> 本檔記錄已放棄的技術方案、跨平台實戰踩坑與明確「不做（Out of Scope）」的邊界，避免後續對話重蹈覆轍。

## 1. 已放棄的技術方案與原因
| 放棄方案 | 採用替代方案 | 決策原因 |
| --- | --- | --- |
| **Python + PySide6 (Qt6) + PyInstaller** | **Go + Wails** | 打包體積高達 ~200 MB；Ubuntu CI 缺 `libEGL.so.1`；Linux Mint 遭遇 GLIBC / `libxcb-cursor0` 靜默閃退；`QComboBox` 對 `(str, Enum)` 型別轉換異常。改用 Go + Wails 後單一執行檔輕量且原生相容三平台。 |
| **Wails v2 (`v2.10.1`, maintenance-only)** | **Wails v3.2.0 (`Go 1.26` + GTK4 / WebKitGTK 6.0)** | Wails v2 僅維護至 2027-04-26；v3.2.0 已正式穩定，提供 Service 生命週期、強型別事件與原生 ES Module bindings（`-b -names` 零 npm 依賴）。使用者要求直升並刪除所有舊檔，因此同步移除 `wails.json`、`frontend/wailsjs/`、`build/TubeRelay/` 與重複的 `assets/`。 |
| **Playwright + Node.js（瀏覽器上傳）** | **純 Go `chromedp` (CDP)** | 避免額外打包 Node.js 與 Chromium 驅動（省去上百 MB），直接複用使用者本機 Chrome/Edge/Chromium。 |
| **macOS FFmpeg 使用 `evermeet.cx`** | **GitHub `eugeneware/ffmpeg-static` + Martin Riedl 備援** | `evermeet.cx/ffmpeg/getrelease/zip` 已停用回傳 `HTTP 410 Gone`，且僅提供 Intel x86_64 無原生 Apple Silicon `arm64`。新方案原生支援 `arm64`/`amd64`、GitHub CDN 穩定且僅 ~18 MB。 |
| **全域單一 `client_secrets.json` 路徑 / 金鑰寫死程式碼** | **每帳號獨立封存 `tokens/<AccountID>_client_secrets.json`** | 寫死金鑰有外洩風險且無法換帳；單一外部路徑無法讓 N 個帳號對應 N 個 Google Cloud 專案，且原檔被刪即失效。封存副本最安全且互不干擾。 |
| **內嵌離線翻譯模型（ONNX / llama.cpp）** | **純 `net/http` Google 免費翻譯 + Gemini AI** | 離線模型會增加 500 MB–4 GB 體積與高記憶體負擔；純 HTTP 雙引擎僅增加約 30 KB，保持輕量定位。 |

## 2. 實戰踩坑與正確解法
- **Linux WebKit2GTK 停用 `prompt()` / `confirm()` 與右鍵選單**：
  - 現象：帳號管理「修改標籤」「移除」無反應、輸入框右鍵無法貼上、`<select>` 下拉白底白字。
  - 解法：全部改用自訂 HTML Modal（`#app-modal` / `showModal`）、自訂深色右鍵選單（`#ctx-menu` 呼叫 Wails 原生 `ClipboardGetText`/`ClipboardSetText`），並在 CSS 設定 `color-scheme: dark` 與明確 `select option` 深色背景。
- **預設輸出資料夾與執行檔同名衝突**：
  - 現象：使用者將 `TubeRelay` 執行檔放在 `~/下載/`，導致 `mkdir ~/下載/TubeRelay: not a directory`。
  - 解法：預設輸出目錄改為 `TubeRelay_Downloads`，並在 `config.go`、`downloader.go`、`converter.go` 統一加入 `resolveSafeOutputDir` 防呆（偵測到同名檔案自動附加 `_Downloads`）。
- **macOS 自動下載靜態執行檔被 Gatekeeper 攔截**：
  - 解法：`DownloadLatestFFmpeg` 解壓完成後自動執行 `xattr -d com.apple.quarantine` 移除隔離屬性。
- **YouTube Studio 瀏覽器自動化（`chromedp`）四大坑**：
  1. `HeadlessChrome` UA 被導向「不支援的瀏覽器」→ 偽裝 OS 對應的標準桌面 Chrome UA 並自動點擊「直接前往 YOUTUBE 工作室」。
  2. `<input type="file">` 與表單藏在 Shadow DOM → 使用 `dom.Enable()` + `dom.GetDocument().WithDepth(-1).WithPierce(true)` 與遞迴 `deepQuery`。
  3. Polymer `contenteditable` 直接改 `innerText` 不觸發內部狀態 → 改用 `focus()` + `document.execCommand('selectAll')` + `document.execCommand('insertText')`。
  4. Google 風險控管偶發「驗證您的身分」或 `#done-button` 系統錯誤 → 無頭模式偵測到身分驗證直接提示改用可見視窗或切換至更穩定的**官方 API 模式**。
- **Google OAuth `403: access_denied`**：
  - 原因：未發佈的 Google Cloud 測試專案，僅允許在「OAuth 同意畫面 → 測試人員（Test Users）」名單內的 Gmail 登入。此為使用者端 Google Cloud 設定，非程式 Bug。
- **YouTube API 影片說明／標籤未寫入**：
  - 原因：`yt-dlp` 未擷取原影片說明與標籤；標籤若含 `<`/`>` 或總長超過 500 字元會被 API 拒收。
  - 解法：以 `--print before_dl:...%(description)j` / `%(tags)j` 安全解析 JSON，並經 `sanitizeYouTubeTags` 淨化控管 ≤ 480 字元。
- **YouTube Data API v3 配額資訊**：
  - 已依 2026 官方政策更正：免費專案每日擁有 **100 支影片獨立上傳配額**，免審核即可公開／不公開；已全面刪除舊版「每日 6 支」過時說明。

## 3. 已定案的規格取捨（Out of Scope）
- **不做後端伺服器 / 雲端帳號系統 / 多裝置同步**：維持純本機單機工具。
- **不做播放清單整包自動展開**：`yt-dlp` 刻意帶 `--no-playlist`，避免貼上帶 `&list=` 的單支連結意外下載數百支影片。
- **不做破解驗證碼／繞過 Google 身分驗證**：遇到 CAPTCHA 或 Google 身分驗證一律交由使用者手動處理或建議改用官方 API 模式。
- **放棄 iOS 支援（Out of Scope）**：受限於 iOS 沙盒禁止執行外部二進位、App Store 審核限制與背景約 30 秒暫停機制，主專案確定**不開發 iOS 版本**。若日後個人有 iPhone / iPad 使用需求，再另外單獨撰寫（例如 `a-Shell` ＋ Python 腳本 ＋ iOS 捷徑）。
- **暫緩 Android APK 模組**：使用者明確表示等桌面 Go 版完全穩定後再評估新增（可選 `Wails v3.2.0` 同專案延伸或獨立 `Kotlin` App），不主動開發行動端程式碼。
- **不在介面暴露複雜 FFmpeg 參數編輯器**：僅提供精選常用預設格式（MP4 最佳/1080p/720p、MKV、MP3 320k、M4A 256k）以維持操作簡潔。
