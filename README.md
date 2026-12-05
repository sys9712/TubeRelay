# TubeRelay｜影流轉（純單機版）

跨平台（**Linux / macOS / Windows 11**）純本機桌面應用程式，**完全不需架設後端伺服器（No Server）**，整合多平台影音下載、格式轉換、批次佇列與 **指定 YouTube 帳號上傳** 功能。

## 核心功能

- **多平台影音下載（yt-dlp）**：支援 YouTube、Bilibili、X (Twitter)、Instagram 等數百個網站；支援瀏覽器 Cookies 或 `cookies.txt` 下載高畫質或受限內容。
- **格式轉換與音訊擷取（FFmpeg）**：
  - `MP4 (最佳畫質 / 1080p / 720p)`
  - `MKV (原始高畫質封裝)`
  - `MP3 (320kbps)`、`M4A (AAC 256kbps)`
  - 內建獨立「本機轉檔 / 直接上傳 YouTube」分頁。
- **批次貼上與即時佇列**：一次貼上多行連結、多執行緒並發處理、即時進度條、下載速度與剩餘時間顯示、隨時取消任務。
- **多組 YouTube 帳號管理與指定帳號上傳**：
  - 支援在本機登入並保存多組 YouTube 頻道 / 品牌帳號（各自獨立 OAuth Token，無需架設外部伺服器）。
  - 下載任務可勾選「下載完成後自動上傳至指定 YouTube 帳號」，並可指定隱私權（私人 / 不公開 / 公開）、標題、說明、標籤與分類。
  - 若選擇純音訊（MP3 / M4A）並自動上傳 YouTube，程式會自動以縮圖封面透過 FFmpeg 封裝為 YouTube 相容 MP4 再上傳。

---

## 環境需求與安裝執行

### 1. 安裝 FFmpeg（合併高畫質與轉檔必備）

- **Linux (Ubuntu / Debian)**：`sudo apt install ffmpeg`
- **macOS (Homebrew)**：`brew install ffmpeg`
- **Windows 11 (Winget)**：`winget install Gyan.FFmpeg`

### 2. 啟動桌面應用程式

```bash
python3 -m venv .venv
# Linux / macOS:
source .venv/bin/activate
# Windows 11 PowerShell:
# .\.venv\Scripts\Activate.ps1

pip install -e ".[dev]"
tuberelay
# 或直接執行：
python -m media_transfer
```

---

## 設定 YouTube 指定帳號上傳（雙模式任選，完全免費、免架設伺服器）

### 模式一：瀏覽器登入（推薦、免申請 Google Cloud Console）
1. 確認電腦已安裝 **Google Chrome** 或 **Microsoft Edge**（或執行 `playwright install chromium`）。
2. 開啟 **TubeRelay｜影流轉** → **「YouTube 帳號管理」** 分頁 → 點選 **「＋ 瀏覽器登入（免 Google Cloud）」**。
3. 在自動開啟的瀏覽器視窗登入您的 YouTube 帳號並選擇目標頻道，進入 YouTube Studio 後程式會自動記錄獨立 Profile 並關閉視窗。
4. **優點**：免任何 API 申請、**無每日 6 支影片配額限制**、可直接設定「公開 / 不公開 / 私人」，且支援登入多組獨立 YouTube 帳號自由切換。

### 模式二：官方 API 模式（Google Cloud Desktop OAuth 2.0，免費）
1. 前往 [Google Cloud Console](https://console.cloud.google.com/) 建立或選取一個專案（免費，不需綁信用卡）。
2. 至 **API 和服務 → 程式庫**，啟用 **YouTube Data API v3**。
3. 至 **API 和服務 → OAuth 同意畫面**，設定為「外部 (External)」並將要上傳的 Google 帳號加入「測試使用者 (Test users)」。
4. 至 **API 和服務 → 憑證 → 建立憑證 → OAuth 用戶端 ID**，應用程式類型選擇 **「電腦版應用程式 (Desktop app)」**，下載 `client_secrets.json`。
5. 在 **「YouTube 帳號管理」** 分頁匯入 `client_secrets.json`，點選 **「＋ 官方 API 授權登入」** 即可。

> 所有設定檔、OAuth Token 與各帳號獨立瀏覽器 Profile 皆僅儲存在本機（Linux `~/.config/TubeRelay`、macOS `~/Library/Application Support/TubeRelay`、Windows `%LOCALAPPDATA%\TubeRelay`），絕不上傳第三方伺服器。

---

## 打包成三平台獨立執行檔

本專案已內建三平台應用程式圖示（`assets/icon.png`、`assets/icon.icns`、`assets/icon.ico`），並提供 PyInstaller 打包腳本與 GitHub Actions 自動建置流程（`.github/workflows/build-release.yml`）：

- **Linux**：`bash build_scripts/build_linux.sh` → `dist/TubeRelay/`
- **macOS**：`bash build_scripts/build_macos.sh` → `dist/TubeRelay.app`
- **Windows 11**：`pwsh -File build_scripts/build_win11.ps1` → `dist\TubeRelay\TubeRelay.exe`

---

## 執行自動化測試

```bash
QT_QPA_PLATFORM=offscreen pytest -v
```
