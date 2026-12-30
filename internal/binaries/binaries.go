// 檔案用途：外部執行檔（yt-dlp、FFmpeg、FFprobe、本機瀏覽器）的自動偵測、版本比對與一鍵下載安裝模組。
// 運作方式：
//   - 偵測順序：1) 使用者手動設定路徑 → 2) 應用專屬 bin 目錄（~/.config/TubeRelay/bin）→
//     3) 執行檔旁與各作業系統常見安裝路徑（Homebrew / WinGet / /usr/bin）→ 4) 系統 PATH。
//   - 自動安裝：若系統未安裝 yt-dlp 或 FFmpeg，自動從官方可信來源下載對應平台靜態執行檔
//     （yt-dlp 官方 GitHub Releases、BtbN FFmpeg-Builds、macOS GitHub ffmpeg-static / Martin Riedl 備援），
//     採用「先寫入 .tmp 暫存檔再原子改名（os.Rename）」機制避免下載中斷造成檔案毀損。
package binaries

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// exeName 依目前作業系統補上副檔名（Windows 回傳 name.exe，Linux/macOS 維持原名）。
func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// isFile 判斷指定路徑是否存在且為一般檔案（排除資料夾）。
func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// extraSearchDirs 回傳額外搜尋外部執行檔的候選資料夾列表（涵蓋應用 bin、執行檔同層、Homebrew、WinGet 等）。
func extraSearchDirs(appBinDir string) []string {
	var dirs []string
	if appBinDir != "" {
		dirs = append(dirs, appBinDir)
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		dirs = append(dirs, dir, filepath.Join(dir, "bin"))
	}
	switch runtime.GOOS {
	case "darwin":
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			dirs = append(dirs, filepath.Join(local, "Microsoft", "WinGet", "Links"))
		}
		dirs = append(dirs, `C:\ffmpeg\bin`, `C:\Program Files\ffmpeg\bin`)
	default:
		dirs = append(dirs, "/usr/local/bin", "/usr/bin")
	}
	return dirs
}

// FindBinary 搜尋指定名稱（ffmpeg / ffprobe / yt-dlp）的執行檔路徑。
// 若尋找 ffprobe 且使用者設定的是 ffmpeg 執行檔路徑，會自動嘗試同目錄下的 ffprobe。
func FindBinary(name, configuredPath, appBinDir string) string {
	target := exeName(name)
	if configuredPath != "" {
		if isFile(configuredPath) {
			base := strings.ToLower(filepath.Base(configuredPath))
			if name == "ffprobe" && strings.HasPrefix(base, "ffmpeg") {
				sib := filepath.Join(filepath.Dir(configuredPath), target)
				if isFile(sib) {
					return sib
				}
			}
			return configuredPath
		}
		cand := filepath.Join(configuredPath, target)
		if isFile(cand) {
			return cand
		}
	}

	for _, dir := range extraSearchDirs(appBinDir) {
		cand := filepath.Join(dir, target)
		if isFile(cand) {
			return cand
		}
	}

	if found, err := exec.LookPath(name); err == nil {
		return found
	}
	return ""
}

// FindBrowser 偵測本機已安裝的 Chromium 系瀏覽器（Chrome / Edge / Brave / Chromium），
// 供 YouTube 瀏覽器登入與 chromedp 自動上傳使用。
func FindBrowser(configuredPath string) string {
	if configuredPath != "" && isFile(configuredPath) {
		return configuredPath
	}

	var candidates []string
	switch runtime.GOOS {
	case "windows":
		candidates = []string{
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		}
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
	default:
		for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"} {
			if found, err := exec.LookPath(name); err == nil {
				return found
			}
		}
	}

	for _, p := range candidates {
		if isFile(p) {
			return p
		}
	}
	return ""
}

// DownloadLatestYtDlp 從 yt-dlp 官方 GitHub Releases 下載對應作業系統的獨立執行檔至 appBinDir，
// 並設定可執行權限（0755）。
func DownloadLatestYtDlp(ctx context.Context, appBinDir string, logFn func(string)) (string, error) {
	if err := os.MkdirAll(appBinDir, 0o755); err != nil {
		return "", err
	}

	var url string
	switch runtime.GOOS {
	case "windows":
		url = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp.exe"
	case "darwin":
		url = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_macos"
	default:
		if runtime.GOARCH == "arm64" {
			url = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux_aarch64"
		} else {
			url = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux"
		}
	}

	if logFn != nil {
		logFn("正在下載最新版 yt-dlp 引擎：" + url)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 3 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下載 yt-dlp 失敗：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下載 yt-dlp 失敗 (HTTP %d)", resp.StatusCode)
	}

	dest := filepath.Join(appBinDir, exeName("yt-dlp"))
	tmp := dest + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmp, 0o755); err != nil {
			_ = os.Remove(tmp)
			return "", err
		}
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}

	if logFn != nil {
		logFn("yt-dlp 引擎已更新完成：" + dest)
	}
	return dest, nil
}

// GetYtDlpVersion 執行本機 `yt-dlp --version` 取得目前版本號字串（例如 "2026.11.23"）；未安裝或失敗時回傳空字串。
func GetYtDlpVersion(ctx context.Context, configuredPath, appBinDir string) string {
	bin := FindBinary("yt-dlp", configuredPath, appBinDir)
	if bin == "" {
		return ""
	}
	c, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, bin, "--version")
	HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// FetchLatestYtDlpTag 查詢 GitHub Releases API 取得 yt-dlp 官方最新發佈的版本標籤（tag_name）。
func FetchLatestYtDlpTag(ctx context.Context) (string, error) {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(c, http.MethodGet, "https://api.github.com/repos/yt-dlp/yt-dlp/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "TubeRelay")

	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub API HTTP %d", resp.StatusCode)
	}
	var payload struct {
		TagName string `json:"tag_name"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", err
	}
	return strings.TrimSpace(payload.TagName), nil
}

// downloadToFile 將指定 HTTP URL 的檔案串流下載並寫入本機 dest 路徑（逾時 8 分鐘，適用於大型壓縮檔）。
func downloadToFile(ctx context.Context, url, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "TubeRelay")
	client := &http.Client{Timeout: 8 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		_ = f.Close()
		_ = os.Remove(dest)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(dest)
		return err
	}
	return nil
}

// copyFileAtomic 以串流方式將 src 複製到 dst.tmp，賦予權限後原子改名，避免將大型執行檔整包讀入記憶體。
func copyFileAtomic(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmp, perm); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// extractFromZip 從 ZIP 壓縮檔中找出檔名符合 targetBaseName 的執行檔，解壓至 destPath 並賦予 0755 權限。
func extractFromZip(zipPath, targetBaseName, destPath string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	want := strings.ToLower(targetBaseName)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if strings.ToLower(filepath.Base(f.Name)) == want {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			tmp := destPath + ".tmp"
			out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if err != nil {
				rc.Close()
				return err
			}
			_, copyErr := io.Copy(out, rc)
			rc.Close()
			closeErr := out.Close()
			if copyErr != nil {
				_ = os.Remove(tmp)
				return copyErr
			}
			if closeErr != nil {
				_ = os.Remove(tmp)
				return closeErr
			}
			if runtime.GOOS != "windows" {
				_ = os.Chmod(tmp, 0o755)
			}
			if err := os.Rename(tmp, destPath); err != nil {
				_ = os.Remove(tmp)
				return err
			}
			return nil
		}
	}
	return fmt.Errorf("壓縮檔內找不到 %s", targetBaseName)
}

// extractFromGzip 解壓 .gz 單檔至 destPath，採用暫存檔原子改名並賦予 0755 可執行權限。
func extractFromGzip(gzPath, destPath string) error {
	in, err := os.Open(gzPath)
	if err != nil {
		return err
	}
	defer in.Close()

	gr, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	defer gr.Close()

	tmp := destPath + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, gr)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(tmp, 0o755)
	}
	if err := os.Rename(tmp, destPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// DownloadLatestFFmpeg 依作業系統與 CPU 架構自動下載並解壓靜態編譯版 ffmpeg 與 ffprobe 至 appBinDir：
//   - Windows：下載 BtbN win64-gpl.zip 並解出 ffmpeg.exe / ffprobe.exe
//   - macOS：依架構（arm64 / amd64）優先從 GitHub eugeneware/ffmpeg-static 下載原生 .gz，
//            若主源失敗自動改用 Martin Riedl 官方 macOS Build Server (.zip) 備援，並移除隔離屬性
//   - Linux：依架構下載 BtbN linux64-gpl / linuxarm64-gpl .tar.xz，透過系統 tar 解壓並串流原子複製
func DownloadLatestFFmpeg(ctx context.Context, appBinDir string, logFn func(string)) (string, error) {
	if err := os.MkdirAll(appBinDir, 0o755); err != nil {
		return "", err
	}

	tmpDir, err := os.MkdirTemp("", "tuberelay-ffmpeg-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	ffmpegDest := filepath.Join(appBinDir, exeName("ffmpeg"))
	ffprobeDest := filepath.Join(appBinDir, exeName("ffprobe"))

	switch runtime.GOOS {
	case "windows":
		url := "https://github.com/BtbN/FFmpeg-Builds/releases/latest/download/ffmpeg-master-latest-win64-gpl.zip"
		if logFn != nil {
			logFn("正在自動下載 Windows 版 FFmpeg...")
		}
		archive := filepath.Join(tmpDir, "ffmpeg.zip")
		if err := downloadToFile(ctx, url, archive); err != nil {
			return "", fmt.Errorf("下載 FFmpeg 失敗：%w", err)
		}
		if err := extractFromZip(archive, "ffmpeg.exe", ffmpegDest); err != nil {
			return "", err
		}
		_ = extractFromZip(archive, "ffprobe.exe", ffprobeDest)

	case "darwin":
		// 依 macOS CPU 架構選擇對應原生執行檔（Apple Silicon: arm64 / Intel: amd64）
		ghArch := "x64"
		mrArch := "amd64"
		if runtime.GOARCH == "arm64" {
			ghArch = "arm64"
			mrArch = "arm64"
		}
		if logFn != nil {
			logFn(fmt.Sprintf("正在自動下載 macOS (%s) 原生版 FFmpeg...", mrArch))
		}

		// 主源：GitHub Releases (eugeneware/ffmpeg-static)
		ffGzURL := fmt.Sprintf("https://github.com/eugeneware/ffmpeg-static/releases/latest/download/ffmpeg-darwin-%s.gz", ghArch)
		fpGzURL := fmt.Sprintf("https://github.com/eugeneware/ffmpeg-static/releases/latest/download/ffprobe-darwin-%s.gz", ghArch)
		ffGz := filepath.Join(tmpDir, "ffmpeg.gz")

		if err := downloadToFile(ctx, ffGzURL, ffGz); err == nil {
			if exErr := extractFromGzip(ffGz, ffmpegDest); exErr != nil {
				return "", fmt.Errorf("解壓 macOS FFmpeg 失敗：%w", exErr)
			}
			fpGz := filepath.Join(tmpDir, "ffprobe.gz")
			if err2 := downloadToFile(ctx, fpGzURL, fpGz); err2 == nil {
				_ = extractFromGzip(fpGz, ffprobeDest)
			}
		} else {
			// 備援：Martin Riedl macOS Build Server
			if logFn != nil {
				logFn(fmt.Sprintf("GitHub 主源下載失敗（%v），改用備援來源下載 macOS FFmpeg...", err))
			}
			ffZip := filepath.Join(tmpDir, "ffmpeg.zip")
			mrFFURL := fmt.Sprintf("https://ffmpeg.martin-riedl.de/redirect/latest/macos/%s/release/ffmpeg.zip", mrArch)
			if err2 := downloadToFile(ctx, mrFFURL, ffZip); err2 != nil {
				return "", fmt.Errorf("下載 macOS FFmpeg 失敗（主源：%v；備援：%w）", err, err2)
			}
			if err2 := extractFromZip(ffZip, "ffmpeg", ffmpegDest); err2 != nil {
				return "", err2
			}
			fpZip := filepath.Join(tmpDir, "ffprobe.zip")
			mrFPURL := fmt.Sprintf("https://ffmpeg.martin-riedl.de/redirect/latest/macos/%s/release/ffprobe.zip", mrArch)
			if err2 := downloadToFile(ctx, mrFPURL, fpZip); err2 == nil {
				_ = extractFromZip(fpZip, "ffprobe", ffprobeDest)
			}
		}
		// 移除 macOS Gatekeeper 隔離屬性，避免執行時被系統攔截
		_ = exec.Command("xattr", "-d", "com.apple.quarantine", ffmpegDest).Run()
		_ = exec.Command("xattr", "-d", "com.apple.quarantine", ffprobeDest).Run()

	default: // linux
		archAsset := "linux64"
		if runtime.GOARCH == "arm64" {
			archAsset = "linuxarm64"
		}
		url := fmt.Sprintf("https://github.com/BtbN/FFmpeg-Builds/releases/latest/download/ffmpeg-master-latest-%s-gpl.tar.xz", archAsset)
		if logFn != nil {
			logFn(fmt.Sprintf("正在自動下載 Linux (%s) 版 FFmpeg（約 90MB，請稍候）...", archAsset))
		}
		archive := filepath.Join(tmpDir, "ffmpeg.tar.xz")
		if err := downloadToFile(ctx, url, archive); err != nil {
			return "", fmt.Errorf("下載 Linux FFmpeg 失敗：%w", err)
		}
		extractDir := filepath.Join(tmpDir, "out")
		_ = os.MkdirAll(extractDir, 0o755)
		cmd := exec.CommandContext(ctx, "tar", "-xf", archive, "-C", extractDir)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("解壓 Linux FFmpeg 失敗：%s (%w)", strings.TrimSpace(string(out)), err)
		}
		foundFF := false
		_ = filepath.WalkDir(extractDir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			base := filepath.Base(p)
			if base == "ffmpeg" {
				if cErr := copyFileAtomic(p, ffmpegDest, 0o755); cErr == nil {
					foundFF = true
				}
			} else if base == "ffprobe" {
				_ = copyFileAtomic(p, ffprobeDest, 0o755)
			}
			return nil
		})
		if !foundFF {
			return "", fmt.Errorf("解壓後找不到 ffmpeg 執行檔")
		}
	}

	if logFn != nil {
		logFn("FFmpeg 自動安裝完成：" + ffmpegDest)
	}
	return ffmpegDest, nil
}
