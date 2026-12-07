// 檔案用途：本機影音轉檔與音訊封裝模組（封裝 FFmpeg 與 FFprobe 命令列呼叫）。
// 運作方式：
//   1. 先以 `ffprobe` 探測來源影音的總秒數（Duration），作為進度計算基準。
//   2. 啟動 `ffmpeg` 並加上 `-progress pipe:1`，逐行解析 `out_time_us=` 換算即時百分比回報給前端。
//   3. 支援將本機檔案轉檔成 MP4（最佳 / 1080p / 720p）、MKV（無損封裝）、MP3 320k、M4A 256k。
//   4. 若使用者上傳純音訊（MP3 / M4A / WAV / FLAC）至 YouTube，自動以封面縮圖或深色底圖封裝成 MP4。
package converter

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sys9712/TubeRelay/internal/binaries"
	"github.com/sys9712/TubeRelay/internal/models"
)

// ProbeDurationSeconds 使用 ffprobe 取得影音檔案總長度（秒）；若找不到 ffprobe 或讀取失敗回傳 0。
func ProbeDurationSeconds(ctx context.Context, inputPath, configuredFFmpeg, appBinDir string) float64 {
	ffprobe := binaries.FindBinary("ffprobe", configuredFFmpeg, appBinDir)
	if ffprobe == "" {
		return 0
	}
	cmd := exec.CommandContext(ctx, ffprobe,
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		inputPath,
	)
	binaries.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	val, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || val < 0 {
		return 0
	}
	return val
}

// runFFmpeg 執行 FFmpeg 並即時讀取 `-progress pipe:1` 輸出，將已處理微秒數（out_time_us）換算為 0~100% 進度回呼。
func runFFmpeg(ctx context.Context, ffmpegPath string, args []string, totalDuration float64, onProgress func(float64)) error {
	fullArgs := append([]string{"-hide_banner", "-loglevel", "error", "-progress", "pipe:1", "-nostats"}, args...)
	cmd := exec.CommandContext(ctx, ffmpegPath, fullArgs...)
	binaries.HideWindow(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("啟動 ffmpeg 失敗：%w", err)
	}

	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "out_time_us=") && totalDuration > 0 {
			raw := strings.TrimPrefix(line, "out_time_us=")
			if us, err := strconv.ParseInt(raw, 10, 64); err == nil && us >= 0 {
				pct := (float64(us) / 1_000_000.0 / totalDuration) * 100.0
				if pct > 99.5 {
					pct = 99.5
				}
				if onProgress != nil {
					onProgress(pct)
				}
			}
		} else if line == "progress=end" && onProgress != nil {
			onProgress(100)
		}
	}

	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("FFmpeg 轉檔失敗：%s (%w)", strings.TrimSpace(stderrBuf.String()), err)
	}
	return nil
}

// ConvertMedia 將本機影音檔轉換成指定的 OutputFormat；若本機尚未安裝 FFmpeg 會自動下載安裝。
// 若輸出路徑與來源檔完全相同，會自動加上 `_converted` 後綴避免覆寫原檔。
func ConvertMedia(
	ctx context.Context,
	inputPath, outputDir string,
	targetFormat models.OutputFormat,
	configuredFFmpeg, appBinDir string,
	onProgress func(float64),
) (string, error) {
	ffmpeg := binaries.FindBinary("ffmpeg", configuredFFmpeg, appBinDir)
	if ffmpeg == "" {
		var err error
		ffmpeg, err = binaries.DownloadLatestFFmpeg(ctx, appBinDir, nil)
		if err != nil {
			return "", fmt.Errorf("找不到 ffmpeg 且自動安裝失敗：%w", err)
		}
	}
	if _, err := os.Stat(inputPath); err != nil {
		return "", fmt.Errorf("找不到來源檔案：%s", inputPath)
	}
	// 防呆：若 outputDir 與某個同名檔案衝突（例如執行檔），自動改用 _Downloads 子目錄
	if st, err := os.Stat(outputDir); err == nil && !st.IsDir() {
		outputDir = outputDir + "_Downloads"
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return "", err
	}

	stem := strings.TrimSuffix(filepath.Base(inputPath), filepath.Ext(inputPath))
	ext := targetFormat.Extension()
	outPath := filepath.Join(outputDir, stem+"."+ext)
	if absIn, err1 := filepath.Abs(inputPath); err1 == nil {
		if absOut, err2 := filepath.Abs(outPath); err2 == nil && absIn == absOut {
			outPath = filepath.Join(outputDir, stem+"_converted."+ext)
		}
	}

	dur := ProbeDurationSeconds(ctx, inputPath, configuredFFmpeg, appBinDir)

	var args []string
	switch targetFormat {
	case models.FormatMP3320:
		args = []string{"-y", "-i", inputPath, "-vn", "-c:a", "libmp3lame", "-b:a", "320k", outPath}
	case models.FormatM4A256:
		args = []string{"-y", "-i", inputPath, "-vn", "-c:a", "aac", "-b:a", "256k", outPath}
	case models.FormatMKVBest:
		args = []string{"-y", "-i", inputPath, "-c", "copy", outPath}
	case models.FormatMP41080p:
		args = []string{"-y", "-i", inputPath, "-vf", "scale='min(1920,iw)':-2", "-c:v", "libx264", "-preset", "medium", "-crf", "20", "-c:a", "aac", "-b:a", "192k", "-movflags", "+faststart", outPath}
	case models.FormatMP4720p:
		args = []string{"-y", "-i", inputPath, "-vf", "scale='min(1280,iw)':-2", "-c:v", "libx264", "-preset", "medium", "-crf", "21", "-c:a", "aac", "-b:a", "192k", "-movflags", "+faststart", outPath}
	default:
		args = []string{"-y", "-i", inputPath, "-c:v", "libx264", "-preset", "medium", "-crf", "19", "-c:a", "aac", "-b:a", "192k", "-movflags", "+faststart", outPath}
	}

	if err := runFFmpeg(ctx, ffmpeg, args, dur, onProgress); err != nil {
		return "", err
	}
	return outPath, nil
}

// WrapAudioAsMP4ForYouTube 將純音訊檔封裝成 YouTube 可接受的 H.264/AAC MP4 影片檔。
// 若提供有效封面縮圖（thumbnailPath），則以靜態圖片循環作為畫面；否則自動生成 1280x720 深色背景畫面。
func WrapAudioAsMP4ForYouTube(
	ctx context.Context,
	audioPath, thumbnailPath, configuredFFmpeg, appBinDir string,
	onProgress func(float64),
) (string, error) {
	ffmpeg := binaries.FindBinary("ffmpeg", configuredFFmpeg, appBinDir)
	if ffmpeg == "" {
		var err error
		ffmpeg, err = binaries.DownloadLatestFFmpeg(ctx, appBinDir, nil)
		if err != nil {
			return "", fmt.Errorf("找不到 ffmpeg 且自動安裝失敗：%w", err)
		}
	}

	stem := strings.TrimSuffix(filepath.Base(audioPath), filepath.Ext(audioPath))
	outPath := filepath.Join(filepath.Dir(audioPath), stem+"_youtube.mp4")
	dur := ProbeDurationSeconds(ctx, audioPath, configuredFFmpeg, appBinDir)

	var args []string
	if thumbnailPath != "" {
		if _, err := os.Stat(thumbnailPath); err == nil {
			args = []string{
				"-y", "-loop", "1", "-i", thumbnailPath, "-i", audioPath,
				"-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2", // 確保寬高為偶數，符合 yuv420p 編碼要求
				"-c:v", "libx264", "-tune", "stillimage", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-b:a", "192k", "-shortest", "-movflags", "+faststart", outPath,
			}
		}
	}
	if len(args) == 0 {
		args = []string{
			"-y", "-f", "lavfi", "-i", "color=c=0x111827:s=1280x720:r=1", "-i", audioPath,
			"-c:v", "libx264", "-tune", "stillimage", "-pix_fmt", "yuv420p",
			"-c:a", "aac", "-b:a", "192k", "-shortest", "-movflags", "+faststart", outPath,
		}
	}

	if err := runFFmpeg(ctx, ffmpeg, args, dur, onProgress); err != nil {
		return "", err
	}
	return outPath, nil
}
