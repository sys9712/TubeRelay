# TASKS.md — 任務與進度交接檔

> 最後更新：2026-12-30 ｜ 目前穩定基準：**`v2.0.0`**（GitHub `sys9712/TubeRelay` 分支 `main`，最新程式 commit `cfa1d61`，三平台 Actions run `48299778775`）

## 1. 目前穩定版本狀態（已完成並驗證）
- [x] **跨平台 Go + Wails v2 輕量單一執行檔**：Linux (`webkit2_41`)、macOS (`arm64`)、Windows 11 (`amd64`) 三平台 GitHub Actions 自動編譯通過。
- [x] **外部依賴自動偵測、鎖定與補裝**：
  - `yt-dlp` 版本比對、一鍵更新與自動安裝。
  - `FFmpeg`/`FFprobe` 三平台自動下載（Windows/Linux 取自 BtbN；macOS 原生 `arm64`/`amd64` 取自 GitHub `eugeneware/ffmpeg-static` + Martin Riedl 備援，並自動移除 quarantine）。
  - 未安裝完成前，前後端雙重鎖定「加入佇列並開始」與「本機任務」按鈕，安裝完成自動解鎖。
- [x] **批次連結下載與本機轉檔佇列**：
  - 支援多格式混排網址解析去重（`ExtractURLs`）、`.txt` 匯入、即時網址計數器、並發控制（1–6）、單筆取消／重試／補傳 YouTube。
  - 支援 MP4（最佳/1080p/720p）、MKV、MP3 320k、M4A 256k，純音訊上傳自動封裝 MP4。
  - 下載時自動擷取原影片說明與標籤，上傳時依「本次輸入 → 設定預設 → 原影片」順序帶入並通過長度與字元淨化。
- [x] **多帳號雙模式 YouTube 上傳**：
  - 官方 API v3：每帳號獨立封存 `tokens/<AccountID>_client_secrets.json` 與顯示 Google Cloud `project_id`，支援 N 帳號對應 N 憑證、4MB 分塊續傳與自動 Token 續期。
  - 瀏覽器 CDP 模式：原生 `chromedp` 穿透 Shadow DOM 自動操作 YouTube Studio。
- [x] **自動語文翻譯（Google 免費翻譯 + Gemini AI）**：
  - 支援 10 種語系、翻譯範圍切換（僅標題／標題＋說明／全部）、保留原文選項、設定頁一鍵測試翻譯、Gemini 異常自動降級 Google 免費翻譯。
- [x] **品牌更名與完整註解**：介面與標題全面更新為 **`行雲流影`**（沿用既有 `TubeRelay` 設定目錄），全專案 21+ 檔案皆已補齊繁體中文用途與運作註解，單元測試（`config`、`queue`、`translator`、`youtube`）全數通過。

## 2. 待辦清單（Next Steps，依優先順序）
1. **實機驗收最新功能**（使用者端確認）：
   - 驗證 macOS `FFmpeg` 自動下載安裝（GitHub `ffmpeg-static`）是否順暢無 Gatekeeper 阻擋。
   - 驗證多組 API 帳號各自匯入不同 `client_secrets.json` 後切換上傳與續期。
   - 驗證影片說明、標籤寫入與 Google 免費翻譯 / Gemini 翻譯實際上傳到 YouTube 的呈現效果。
2. **「本機轉檔 / 上傳」分頁補上翻譯目標語系下拉選單**（小優化）：
   - 後端 `LocalTaskRequest.TranslateTargetLang` 與 `EnqueueLocalTask` 已預留完成，目前僅下載頁與設定頁有選單，可在 `#tab-local` 補上對應下拉框。
3. **建置產物檔名與版本號整理**（選配）：
   - 若希望下載的壓縮檔或執行檔名稱也從 `TubeRelay` 改為 `行雲流影` 或英文別名，需同步調整 `wails.json` `outputfilename` 與 `.github/workflows/build-release.yml`（維持設定目錄不變）。
4. **macOS Intel (`amd64`) 建置支援**（視需求）：
   - 目前 GitHub Actions 僅打包 macOS Apple Silicon (`arm64`)；若有 Intel Mac 需求可補上 `darwin/amd64` 或 universal binary。
5. **Android 端模組**（已明確暫緩）：
   - 待桌面 Go 版穩定後再規劃獨立架構。

## 3. 已知小問題（Known Issues）
- **並發任務數滑桿需重啟生效**：`queue.Manager` 的信號量通道在啟動時初始化，修改「同時執行任務數（1–6）」後須重開程式才套用新上限（介面已標註「重啟生效」）。
- **瀏覽器模式無頭上傳偶遇 Google 風險驗證**：若帳號被 Google 要求「驗證您的身分」，無頭模式無法互動會直接中止並提示改關閉無頭模式或切換至「官方 API 模式」。
- **YouTube 提取 JS Runtime 警告**：系統未安裝 `deno` 或 `node` 時，`yt-dlp` 日誌會印出 JS runtime deprecation warning（若系統有 `node`，`downloader.go` 已自動帶入 `--js-runtimes node:...`）。
- **`UploadCompletedTask` 補傳未沿用原下載頁即時填寫的說明**：已完成任務點右側「上傳 YouTube」補傳時，目前帶入 `settings.DefaultDescription` 與下載頁的 `dl-tags`、設定頁的預設翻譯語系，尚未把下載頁 `#dl-desc` 與 `#dl-translate-lang` 傳入。
