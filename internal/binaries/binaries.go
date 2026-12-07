package binaries

import (
	"archive/zip"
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

func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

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

// FindBinary locates ffmpeg, ffprobe, or yt-dlp across configured path, app bin dir, common dirs, and PATH.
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

// FindBrowser locates an installed Chrome / Edge / Chromium executable on Linux, macOS, or Windows 11.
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

// DownloadLatestYtDlp downloads the official standalone yt-dlp binary into appBinDir.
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
		url = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux"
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
		f.Close()
		_ = os.Remove(tmp)
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o755); err != nil && runtime.GOOS != "windows" {
		return "", err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return "", err
	}

	if logFn != nil {
		logFn("yt-dlp 引擎已更新完成：" + dest)
	}
	return dest, nil
}

// GetYtDlpVersion returns the local yt-dlp version string (e.g. "2026.11.23") or "" if unavailable.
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

// FetchLatestYtDlpTag queries GitHub Releases API for the latest official yt-dlp release tag.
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
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}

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
			out.Close()
			if copyErr != nil {
				_ = os.Remove(tmp)
				return copyErr
			}
			_ = os.Chmod(tmp, 0o755)
			return os.Rename(tmp, destPath)
		}
	}
	return fmt.Errorf("壓縮檔內找不到 %s", targetBaseName)
}

// DownloadLatestFFmpeg automatically downloads static ffmpeg & ffprobe binaries into appBinDir.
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
		if logFn != nil {
			logFn("正在自動下載 macOS 版 FFmpeg...")
		}
		ffZip := filepath.Join(tmpDir, "ffmpeg.zip")
		if err := downloadToFile(ctx, "https://evermeet.cx/ffmpeg/getrelease/zip", ffZip); err != nil {
			return "", fmt.Errorf("下載 macOS FFmpeg 失敗：%w", err)
		}
		if err := extractFromZip(ffZip, "ffmpeg", ffmpegDest); err != nil {
			return "", err
		}
		fpZip := filepath.Join(tmpDir, "ffprobe.zip")
		if err := downloadToFile(ctx, "https://evermeet.cx/ffmpeg/getrelease/ffprobe/zip", fpZip); err == nil {
			_ = extractFromZip(fpZip, "ffprobe", ffprobeDest)
		}

	default: // linux
		url := "https://github.com/BtbN/FFmpeg-Builds/releases/latest/download/ffmpeg-master-latest-linux64-gpl.tar.xz"
		if logFn != nil {
			logFn("正在自動下載 Linux 版 FFmpeg（約 90MB，請稍候）...")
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
				if b, rErr := os.ReadFile(p); rErr == nil {
					if wErr := os.WriteFile(ffmpegDest, b, 0o755); wErr == nil {
						foundFF = true
					}
				}
			} else if base == "ffprobe" {
				if b, rErr := os.ReadFile(p); rErr == nil {
					_ = os.WriteFile(ffprobeDest, b, 0o755)
				}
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
