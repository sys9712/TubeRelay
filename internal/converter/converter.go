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

// ConvertMedia converts a local media file into the chosen OutputFormat.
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

// WrapAudioAsMP4ForYouTube wraps an audio file with optional thumbnail into an MP4 for YouTube upload.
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
				"-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2",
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
