package downloader

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/sys9712/TubeRelay/internal/binaries"
	"github.com/sys9712/TubeRelay/internal/models"
)

var (
	reProgress = regexp.MustCompile(`^__TR_PROG__\|([^|]*)\|([^|]*)\|([^|]*)\|([^|]*)\|([^|]*)$`)
	rePct      = regexp.MustCompile(`(\d+(?:\.\d+)?)%`)
)

type Result struct {
	Title         string
	FilePath      string
	ThumbnailPath string
	Description   string
}

type Options struct {
	URL            string
	OutputDir      string
	Format         models.OutputFormat
	FFmpegPath     string
	YtDlpPath      string
	AppBinDir      string
	CookiesBrowser string
	CookiesFile    string
	WriteThumbnail bool
	OnProgress     func(percent float64, speed, eta, phase string)
	OnLog          func(string)
}

func BuildArgs(o Options, ffmpegBin string) []string {
	outTmpl := filepath.Join(o.OutputDir, "%(title).120B [%(id)s].%(ext)s")
	args := []string{
		"--no-playlist",
		"--newline",
		"--windows-filenames",
		"--concurrent-fragments", "4",
		"--retries", "3",
		"--fragment-retries", "3",
		"--socket-timeout", "30",
		"--progress-template", "download:__TR_PROG__|%(progress._percent_str)s|%(progress._speed_str)s|%(progress._eta_str)s|%(progress.fragment_index)s|%(progress.fragment_count)s",
		"--print", "before_dl:__TR_TITLE__%(title)s",
		"--print", "after_move:__TR_FILE__%(filepath)s",
		"-o", outTmpl,
	}

	if ffmpegBin != "" {
		args = append(args, "--ffmpeg-location", filepath.Dir(ffmpegBin))
	}
	if _, err := exec.LookPath("deno"); err != nil {
		if nodePath, err2 := exec.LookPath("node"); err2 == nil {
			args = append(args, "--js-runtimes", "node:"+nodePath)
		}
	}
	if o.CookiesFile != "" {
		if _, err := os.Stat(o.CookiesFile); err == nil {
			args = append(args, "--cookies", o.CookiesFile)
		}
	} else if o.CookiesBrowser != "" {
		args = append(args, "--cookies-from-browser", strings.ToLower(o.CookiesBrowser))
	}
	if o.WriteThumbnail {
		args = append(args, "--write-thumbnail")
	}

	switch o.Format {
	case models.FormatMP41080p:
		args = append(args, "-f", "bv*[height<=1080][ext=mp4]+ba[ext=m4a]/bv*[height<=1080]+ba/b[height<=1080]/b", "--merge-output-format", "mp4")
	case models.FormatMP4720p:
		args = append(args, "-f", "bv*[height<=720][ext=mp4]+ba[ext=m4a]/bv*[height<=720]+ba/b[height<=720]/b", "--merge-output-format", "mp4")
	case models.FormatMKVBest:
		args = append(args, "-f", "bv*+ba/b", "--merge-output-format", "mkv")
	case models.FormatMP3320:
		args = append(args, "-f", "ba/b", "-x", "--audio-format", "mp3", "--audio-quality", "320K")
	case models.FormatM4A256:
		args = append(args, "-f", "ba[ext=m4a]/ba/b", "-x", "--audio-format", "m4a", "--audio-quality", "256K")
	default: // FormatMP4Best
		args = append(args, "-f", "bv*[ext=mp4]+ba[ext=m4a]/b[ext=mp4]/bv*+ba/b", "--merge-output-format", "mp4")
	}

	args = append(args, o.URL)
	return args
}

func Download(ctx context.Context, o Options) (*Result, error) {
	if st, err := os.Stat(o.OutputDir); err == nil && !st.IsDir() {
		fallback := o.OutputDir + "_Downloads"
		if o.OnLog != nil {
			o.OnLog(fmt.Sprintf("輸出路徑「%s」與執行檔同名，自動改存至：%s", o.OutputDir, fallback))
		}
		o.OutputDir = fallback
	}
	if err := os.MkdirAll(o.OutputDir, 0o755); err != nil {
		return nil, err
	}

	ytdlp := binaries.FindBinary("yt-dlp", o.YtDlpPath, o.AppBinDir)
	if ytdlp == "" {
		if o.OnLog != nil {
			o.OnLog("本機未偵測到 yt-dlp，正在自動下載官方最新版引擎...")
		}
		downloaded, err := binaries.DownloadLatestYtDlp(ctx, o.AppBinDir, o.OnLog)
		if err != nil {
			return nil, fmt.Errorf("找不到 yt-dlp 且自動下載失敗：%w", err)
		}
		ytdlp = downloaded
	}

	ffmpegBin := binaries.FindBinary("ffmpeg", o.FFmpegPath, o.AppBinDir)
	if ffmpegBin == "" {
		if o.OnLog != nil {
			o.OnLog("本機未偵測到 FFmpeg，正在自動下載安裝...")
		}
		if installedFF, err := binaries.DownloadLatestFFmpeg(ctx, o.AppBinDir, o.OnLog); err == nil {
			ffmpegBin = installedFF
		} else if o.OnLog != nil {
			o.OnLog(fmt.Sprintf("[警告] 自動安裝 FFmpeg 失敗（%v），將嘗試繼續下載...", err))
		}
	}
	args := BuildArgs(o, ffmpegBin)

	if o.OnLog != nil {
		o.OnLog("開始解析網址：" + o.URL)
	}
	if o.OnProgress != nil {
		o.OnProgress(0, "正在解析網址...", "", "downloading")
	}

	cmd := exec.CommandContext(ctx, ytdlp, args...)
	binaries.HideWindow(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("無法啟動 yt-dlp：%w", err)
	}

	var (
		title     string
		finalFile string
		lastErr   string
	)

	// Drain stderr concurrently so yt-dlp never blocks on pipe buffer
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			if strings.Contains(line, "ERROR:") {
				lastErr = line
			}
			if o.OnLog != nil {
				o.OnLog(line)
			}
		}
	}()

	sc := bufio.NewScanner(stdout)
	buf := make([]byte, 0, 64*1024)
	sc.Buffer(buf, 512*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "__TR_TITLE__") {
			title = strings.TrimSpace(strings.TrimPrefix(line, "__TR_TITLE__"))
			continue
		}
		if strings.HasPrefix(line, "__TR_FILE__") {
			finalFile = strings.TrimSpace(strings.TrimPrefix(line, "__TR_FILE__"))
			continue
		}
		if m := reProgress.FindStringSubmatch(line); m != nil {
			pct := parsePercent(m[1], m[4], m[5])
			speed := cleanNA(m[2])
			eta := cleanNA(m[3])
			if o.OnProgress != nil {
				o.OnProgress(pct, speed, eta, "downloading")
			}
			continue
		}
		if strings.HasPrefix(line, "[Merger]") || strings.HasPrefix(line, "[ExtractAudio]") {
			if o.OnProgress != nil {
				o.OnProgress(99.5, "合併 / 後處理中", "", "converting")
			}
		}
		if o.OnLog != nil && !strings.HasPrefix(line, "[download]") {
			o.OnLog(line)
		}
	}

	<-stderrDone
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if lastErr != "" {
			return nil, fmt.Errorf("下載失敗：%s", lastErr)
		}
		return nil, fmt.Errorf("下載失敗：%w", err)
	}

	if finalFile == "" {
		return nil, fmt.Errorf("下載完成但無法定位輸出檔案")
	}
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(finalFile), filepath.Ext(finalFile))
	}

	thumb := ""
	if o.WriteThumbnail {
		base := strings.TrimSuffix(finalFile, filepath.Ext(finalFile))
		for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
			cand := base + ext
			if _, err := os.Stat(cand); err == nil {
				thumb = cand
				break
			}
		}
	}

	if o.OnLog != nil {
		o.OnLog(fmt.Sprintf("下載完成：%s -> %s", title, finalFile))
	}
	return &Result{
		Title:         title,
		FilePath:      finalFile,
		ThumbnailPath: thumb,
	}, nil
}

func cleanNA(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "NA" || s == "N/A" || s == "Unknown" {
		return ""
	}
	return s
}

func parsePercent(pctStr, fragIdx, fragCnt string) float64 {
	if m := rePct.FindStringSubmatch(pctStr); m != nil {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			if v > 99 {
				return 99
			}
			return v
		}
	}
	if idx, err1 := strconv.ParseFloat(strings.TrimSpace(fragIdx), 64); err1 == nil {
		if cnt, err2 := strconv.ParseFloat(strings.TrimSpace(fragCnt), 64); err2 == nil && cnt > 0 {
			pct := (idx / cnt) * 100
			if pct > 99 {
				return 99
			}
			return pct
		}
	}
	return 0
}
