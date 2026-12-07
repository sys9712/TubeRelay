// 檔案用途：多平台影音下載核心模組（封裝 yt-dlp CLI 呼叫與即時進度解析）。
// 運作方式：
//   1. 執行前自動檢查 yt-dlp 與 FFmpeg 是否存在，若缺少則自動下載安裝至應用專屬 bin 目錄。
//   2. 組合 yt-dlp 參數：透過自訂 `--progress-template`（前綴 `__TR_PROG__|`）與 `--print`
//      （`__TR_TITLE__`、`__TR_FILE__`）精準擷取標題、下載百分比、速度、ETA 與最終檔案路徑。
//   3. 同時開啟獨立 goroutine 持續讀取 stderr，避免大量警告/錯誤輸出塞爆作業系統 Pipe 緩衝區。
//   4. 支援以 Cookies 檔或瀏覽器 Cookies 下載會員/年齡限制影片，並於需要音訊封裝時自動抓縮圖。
package downloader

import (
	"bufio"
	"context"
	"encoding/json"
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
	// reProgress 解析自訂 yt-dlp 進度樣板：`__TR_PROG__|百分比|速度|ETA|目前分片|總分片`
	reProgress = regexp.MustCompile(`^__TR_PROG__\|([^|]*)\|([^|]*)\|([^|]*)\|([^|]*)\|([^|]*)$`)
	// rePct 從進度字串（如 "45.2%"）抽取數值部分
	rePct = regexp.MustCompile(`(\d+(?:\.\d+)?)%`)
)

// Result 封裝單一連結下載完成後的結果資訊。
type Result struct {
	Title         string   // 影片原始標題（用於後續上傳 YouTube）
	FilePath      string   // 下載並合併完成後的本機檔案絕對路徑
	ThumbnailPath string   // 若有啟用 WriteThumbnail，對應的縮圖檔案路徑
	Description   string   // 影片原始說明（作為上傳時未填自訂說明的預設值）
	Tags          []string // 影片原始標籤（作為上傳時未填自訂標籤的預設值）
}

// Options 定義呼叫 Download 所需的下載參數與進度/日誌回呼。
type Options struct {
	URL            string                                          // 來源影音網址
	OutputDir      string                                          // 儲存目標資料夾
	Format         models.OutputFormat                             // 指定畫質或純音訊格式
	FFmpegPath     string                                          // 手動指定的 FFmpeg 路徑（可留空）
	YtDlpPath      string                                          // 手動指定的 yt-dlp 路徑（可留空）
	AppBinDir      string                                          // 應用專屬外部工具目錄
	CookiesBrowser string                                          // 讀取 Cookies 的瀏覽器名稱（chrome/edge/firefox 等）
	CookiesFile    string                                          // Netscape 格式 cookies.txt 檔案路徑
	WriteThumbnail bool                                            // 是否同步下載封面縮圖（音訊轉 MP4 上傳時使用）
	OnProgress     func(percent float64, speed, eta, phase string) // 即時進度回呼
	OnLog          func(string)                                    // 即時日誌回呼
}

// BuildArgs 依據 Options 與偵測到的 FFmpeg 路徑，組合完整的 yt-dlp 命令列參數。
func BuildArgs(o Options, ffmpegBin string) []string {
	// 限制檔名標題最長 120 bytes 並加上影片 ID，避免檔名過長或重複覆蓋
	outTmpl := filepath.Join(o.OutputDir, "%(title).120B [%(id)s].%(ext)s")
	args := []string{
		"--no-playlist",
		"--newline",
		"--windows-filenames", // 過濾跨平台非法檔名字元
		"--concurrent-fragments", "4",
		"--retries", "3",
		"--fragment-retries", "3",
		"--socket-timeout", "30",
		"--progress-template", "download:__TR_PROG__|%(progress._percent_str)s|%(progress._speed_str)s|%(progress._eta_str)s|%(progress.fragment_index)s|%(progress.fragment_count)s",
		"--print", "before_dl:__TR_TITLE__%(title)s",
		"--print", "before_dl:__TR_DESC_JSON__%(description)j",
		"--print", "before_dl:__TR_TAGS_JSON__%(tags)j",
		"--print", "after_move:__TR_FILE__%(filepath)s",
		"-o", outTmpl,
	}

	if ffmpegBin != "" {
		args = append(args, "--ffmpeg-location", filepath.Dir(ffmpegBin))
	}
	// 若系統沒有 deno 但有 node，主動指定 node 作為 yt-dlp EJS 解析器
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

// Download 執行完整的單一網址下載流程，期間持續透過 OnProgress/OnLog 回報進度，並支援 ctx 取消中斷。
func Download(ctx context.Context, o Options) (*Result, error) {
	// 防呆：若目標資料夾路徑剛好與本機檔案（如主程式執行檔）同名，自動切換至 `_Downloads`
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
		title       string
		description string
		tags        []string
		finalFile   string
		lastErr     string
	)

	// 另開 goroutine 非同步排空 stderr，防止 Pipe 緩衝區寫滿導致 yt-dlp 死鎖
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
	sc.Buffer(buf, 2*1024*1024) // 放大緩衝以容納較長的原始影片說明 JSON
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "__TR_TITLE__") {
			title = strings.TrimSpace(strings.TrimPrefix(line, "__TR_TITLE__"))
			continue
		}
		if strings.HasPrefix(line, "__TR_DESC_JSON__") {
			rawJSON := strings.TrimSpace(strings.TrimPrefix(line, "__TR_DESC_JSON__"))
			var parsed string
			if err := json.Unmarshal([]byte(rawJSON), &parsed); err == nil {
				description = strings.TrimSpace(parsed)
			}
			continue
		}
		if strings.HasPrefix(line, "__TR_TAGS_JSON__") {
			rawJSON := strings.TrimSpace(strings.TrimPrefix(line, "__TR_TAGS_JSON__"))
			var parsed []string
			if err := json.Unmarshal([]byte(rawJSON), &parsed); err == nil && len(parsed) > 0 {
				tags = parsed
			}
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
		Description:   description,
		Tags:          tags,
	}, nil
}

// cleanNA 過濾 yt-dlp 尚未估算出的 "NA" / "N/A" / "Unknown" 佔位字串。
func cleanNA(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "NA" || s == "N/A" || s == "Unknown" {
		return ""
	}
	return s
}

// parsePercent 優先解析百分比字串；若 HLS/DASH 串流無百分比則改用「目前分片 / 總分片」換算，上限保留 99% 留給後處理。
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
