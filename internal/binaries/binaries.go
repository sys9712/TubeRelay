package binaries

import (
	"context"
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
