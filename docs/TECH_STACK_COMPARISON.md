# TECH_STACK_COMPARISON.md — 行雲流影（TubeRelay）跨平台語言與框架選型比較

> 最後更新：2026-12-30 ｜ 用途：供日後評估「桌面端維護」與「行動端（Android / iOS）開發」技術選型參考。

---

## 1. 評估基準（結合「行雲流影」產品特性）

本專案屬於**重本機系統整合的單機影音工具**，選型不能只看 UI 跨平台宣傳，必須同時衡量以下 6 個硬指標：
1. **單機體積與依賴乾淨度**：免裝環境、無伺服器、避免動態函式庫相依地獄。
2. **外部引擎整合能力**：呼叫 `yt-dlp`、`FFmpeg`/`FFprobe`、處理即時 stdout/stderr 串流與子行程取消。
3. **並發佇列與背景執行**：多任務下載、轉檔、翻譯、4MB 分塊上傳與背景防休眠。
4. **YouTube 雙模式支援**：官方 OAuth 2.0 + Data API v3（全平台可行）；瀏覽器 CDP（僅限桌面）。
5. **行動端（Android / iOS）真實可行性**：系統沙盒限制、原生分享選單（Share Sheet）與前景服務。
6. **維護與 AI 協作效率**：編譯速度、跨平台 CI 複雜度、除錯與單一語言維護成本。

---

## 2. 各語言與框架總比較表

| 語言 / 框架 | 支援平台 | 預估體積 | 呼叫 `yt-dlp` / `FFmpeg` | 優點 | 缺點 / 限制 | 推薦定位 |
| --- | --- | --- | --- | --- | --- | --- |
| **Go + Wails v2**（目前桌面版） | Win / macOS / Linux | **~15–20 MB** | ⭐⭐⭐⭐⭐ 極順手 | 編譯飛快、並發佇列與子行程控制一流、純 Go `chromedp` 零依賴、AI 迭代除錯最快 | 已進入維護模式（Bug 修復至 2027/04/26，僅安全更新）；不支援行動端 | **目前穩定桌面版** |
| **Go + Wails v3.2.0**（2026/12 新版） | Win / macOS / Linux / Android / iOS | 桌面 **~15–20 MB**<br>Android ~60–85 MB* | 桌面 ⭐⭐⭐⭐⭐<br>Android ⭐⭐⭐（需接 `youtubedl-android`） | **免換語言**、沿用現有 Go 邏輯與 `frontend/`、多視窗／系統匣／自動更新器、v3.2 起正式支援 Android | 從 v2 遷移屬大改版（Services / `@wailsio/runtime` / Taskfile）；Android 仍須 Java/Gradle 橋接 `youtubedl-android` | **想維持 Go 並未來延伸 Android 的升級首選** |
| **Rust + Tauri v2** | Win / macOS / Linux / Android / iOS | 桌面 **~5–10 MB**<br>Android ~60–90 MB* | 桌面 ⭐⭐⭐⭐⭐<br>Android ⭐⭐⭐（需 Kotlin 橋接） | 桌面體積最小、記憶體極省、**現有 `frontend/` HTML/CSS/JS 可直接沿用** | 編譯與 CI 較慢；Android 仍須另寫 Kotlin Plugin，易演變成 **Rust + JS + Kotlin 三語維護** | 追求桌面極致輕量＋想沿用網頁前端跨 Android |
| **Kotlin（Jetpack Compose / KMP）** | Android（原生首選）<br>可擴充 Win/Mac/Linux/iOS | Android ~60–85 MB* | Android ⭐⭐⭐⭐⭐（原生零橋接） | 直接整合 `youtubedl-android`、Share Sheet 分享選單、Foreground Service 零橋接痛點；KMP/CMP 近年已能跨桌機與 iOS | 若只做桌面不如 Go 輕巧（JVM 打包體積較大） | **專攻 Android 行動端最穩首選** |
| **Dart + Flutter** | Win / macOS / Linux / Android / iOS / Web | 桌面 ~35–60 MB<br>Android ~70–95 MB* | 桌面 ⭐⭐⭐<br>Android ⭐⭐⭐⭐（MethodChannel） | 真正 6 平台統一自繪 UI、手機手感與動畫最佳、徹底擺脫 WebView 差異 | 桌面體積較大；桌面呼叫外部 CLI／CDP 不如 Go/Rust 順手；Android 仍需少量 Kotlin 橋接 | **重心轉向手機＋希望一套碼跨所有平台** |
| **TypeScript（React Native / Electron）** | Web / 手機 / 桌面 | Electron 150–250 MB<br>RN Android ~70+ MB | 中等 | 套件與社群最大、AI 寫碼準確率最高 | Electron 體積過胖違背輕量初衷；RN 接底層影音庫常踩原生橋接坑 | 偏 Web / 商業應用團隊，非本專案首選 |
| **C# + Avalonia UI** | Win / macOS / Linux（行動端實驗性） | ~40–80 MB | ⭐⭐⭐⭐ | 桌面原生跨平台穩定、不靠 WebView、語法現代 | NativeAOT 跨平台打包較繁瑣、行動端生態較弱 | 偏傳統企業桌面軟體 |
| **Python（PySide6 / PyInstaller）** | Win / macOS / Linux | ~180–220 MB | ⭐⭐⭐⭐ | 開發原型快 | **已實測放棄**：體積龐大、Linux Mint/Ubuntu 易遇 `libEGL` / `GLIBC` / `libxcb` 動態庫閃退 | ❌ 不建議使用 |

> \*註：Android 端體積包含內嵌 `youtubedl-android`（打包好的 Python + `yt-dlp` + `FFmpeg` 原生 `.so` 函式庫，約佔 50–80 MB），此為 Android 沙盒硬性成本，**與選用哪個語言無關**。

---

## 3. 深入評估：Rust + Tauri v2 對 Android / iOS 的支援現況

Tauri v2 已正式支援打包 Android（APK / AAB）與 iOS（IPA），但套用到「行雲流影」各模組的實際相容性如下：

| 模組 | 桌面 (Tauri v2) | Android (Tauri v2) | iOS (Tauri v2) |
| --- | :---: | :---: | :---: |
| 前端 UI（HTML/CSS/JS） | ✅ 直接共用 | ✅ 直接共用（調響應式） | ✅ 直接共用 |
| YouTube 官方 API v3 上傳 | ✅ 純 Rust HTTP | ✅ 直接共用（加前景服務） | ⚠️ 可行，但切背景易被中斷 |
| Google / Gemini 自動翻譯 | ✅ 純 Rust HTTP | ✅ 直接共用 | ✅ 直接共用 |
| `yt-dlp` 多平台下載 | ✅ 呼叫執行檔 | ⚠️ **必須寫 Kotlin Plugin 接 `youtubedl-android`** | ❌ **iOS 沙盒禁止執行外部二進位／Python** |
| `FFmpeg` 轉檔與封裝 | ✅ 呼叫執行檔 | ⚠️ 包於 `youtubedl-android` 或 `ffmpeg-kit` | ⚠️ 需靜態連結進 App |
| 瀏覽器 CDP 上傳模式 | ✅ 本機 Chrome | ❌ 手機不適用（一律改用官方 API） | ❌ 不可用 |

---

## 4. 行動端（Android vs iOS）關鍵限制與設計重點

### Android（完全可行，是行動端主力）
1. **不可直接下載執行 Linux `yt-dlp` 二進位檔**：受 Android 10+ `noexec` 與 SELinux 限制，需改用開源的 **`youtubedl-android`**（以 `.so` 原生函式庫方式執行）。
2. **背景防休眠**：必須實作 **Foreground Service（前景通知列服務）**，確保鎖螢幕或切換 App 時下載與上傳不會被系統回收。
3. **上傳模式**：手機端**僅使用官方 YouTube Data API v3**（每日 100 支免費配額、純背景 HTTP 續傳、穩定度遠高於瀏覽器模擬）。
4. **行動端殺手級體驗 — 系統分享（Share Sheet）**：註冊 Android `ACTION_SEND` Intent，在 YouTube / Bilibili / X / IG 看到影片時直接按「**分享 → 行雲流影**」，免複製貼上網址即可背景下載、翻譯並直傳指定頻道。

### iOS（已定案放棄，不納入主專案）
1. **沙盒限制**：無法在獨立 App 中執行 `yt-dlp` 與外部直譯器，最多僅能製作「本機相簿影片轉檔＋翻譯＋上傳 YouTube」。
2. **上架與簽章限制**：多平台影音下載 App 無法通過 App Store 審核；若採自簽側載，免費 Apple ID 每 7 天過期需重簽，且建置必須依賴 macOS + Xcode。
3. **背景限制**：App 退至背景約 30 秒後即會被系統暫停長耗時轉檔或大檔上傳。
4. **日後若真有個人需求（單獨處理）**：改採 **`a-Shell`（完整版）＋ 精簡 Python 腳本（`yt-dlp` + 翻譯 + YouTube API v3）＋ iOS 捷徑（Shortcuts）** 獨立實作，不與主專案混在一起。

---

## 5. 最終演進路線建議（決策口訣）

- **情境 1：桌面版維持日常穩定使用**
  → **保留現有 Go + Wails v2「行雲流影」**；若需要長期新功能／系統匣／自動更新或同專案延伸 Android，再另開分支升級至 **Go + Wails v3.2.0**。
- **情境 2：目標專攻 Android 行動端（最穩、最直接、零橋接痛苦）**
  → 新開 Android 專案，採用 **Kotlin（Jetpack Compose）**＋ `youtubedl-android` ＋ Foreground Service ＋ Share Sheet。
- **情境 3：目標以 Android 為主，但未來希望一套語言統一手機＋桌面 UI**
  → 採用 **Dart（Flutter）**，Android 底層透過 MethodChannel 串接 `youtubedl-android`。
- **情境 4：想把現有桌面 HTML/CSS/JS 前端搬去 Android 且追求極致小桌機版**
  → 採用 **Rust + Tauri v2**（需接受 Android 端額外維護 Kotlin Plugin）。
- **iOS**：**已定案放棄**，有個人需求再另外用 `a-Shell` + Python + 捷徑單獨撰寫。
