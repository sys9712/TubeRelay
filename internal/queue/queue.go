package queue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/sys9712/TubeRelay/internal/config"
	"github.com/sys9712/TubeRelay/internal/converter"
	"github.com/sys9712/TubeRelay/internal/downloader"
	"github.com/sys9712/TubeRelay/internal/models"
	"github.com/sys9712/TubeRelay/internal/youtube"
)

var (
	reConcatURL = regexp.MustCompile(`(https?://)`)
	reURL       = regexp.MustCompile(`https?://[^\s,;\"'<>]+`)
)

// ExtractURLs extracts multiple deduplicated http(s) URLs across newlines, spaces, commas, or concatenated strings.
func ExtractURLs(raw string) []string {
	normalized := reConcatURL.ReplaceAllString(raw, " $1")
	seen := map[string]struct{}{}
	var out []string
	for _, line := range strings.Split(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		for _, m := range reURL.FindAllString(trimmed, -1) {
			clean := strings.TrimRight(m, ".,;)")
			if clean == "" {
				continue
			}
			if _, ok := seen[clean]; !ok {
				seen[clean] = struct{}{}
				out = append(out, clean)
			}
		}
	}
	return out
}

func newTaskID() string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type Manager struct {
	mu       sync.RWMutex
	cfg      *config.Manager
	accounts *youtube.AccountManager
	onTask   func(models.MediaTask)
	onLog    func(string)

	tasks   map[string]*models.MediaTask
	order   []string
	cancels map[string]context.CancelFunc
	sem     chan struct{}
}

func NewManager(
	cfg *config.Manager,
	accounts *youtube.AccountManager,
	onTask func(models.MediaTask),
	onLog func(string),
) *Manager {
	maxConc := cfg.Get().MaxConcurrentTasks
	if maxConc < 1 {
		maxConc = 2
	}
	return &Manager{
		cfg:      cfg,
		accounts: accounts,
		onTask:   onTask,
		onLog:    onLog,
		tasks:    make(map[string]*models.MediaTask),
		cancels:  make(map[string]context.CancelFunc),
		sem:      make(chan struct{}, maxConc),
	}
}

func (m *Manager) ListTasks() []models.MediaTask {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]models.MediaTask, 0, len(m.order))
	for _, id := range m.order {
		if t, ok := m.tasks[id]; ok {
			res = append(res, *t)
		}
	}
	return res
}

func (m *Manager) Enqueue(task models.MediaTask) models.MediaTask {
	if task.TaskID == "" {
		task.TaskID = newTaskID()
	}
	task.Status = models.StatusQueued
	task.Progress = 0
	if task.OutputDir == "" {
		task.OutputDir = m.cfg.Get().OutputDir
	}

	ctx, cancel := context.WithCancel(context.Background())

	m.mu.Lock()
	cp := task
	m.tasks[task.TaskID] = &cp
	m.order = append(m.order, task.TaskID)
	m.cancels[task.TaskID] = cancel
	m.mu.Unlock()

	m.emit(cp)
	go m.run(ctx, task.TaskID)
	return cp
}

func (m *Manager) Cancel(taskID string) {
	m.mu.Lock()
	cancel, ok := m.cancels[taskID]
	t := m.tasks[taskID]
	if ok {
		cancel()
	}
	if t != nil && t.Status == models.StatusQueued {
		t.Status = models.StatusCancelled
		t.ErrorMessage = "已取消"
		cp := *t
		m.mu.Unlock()
		m.emit(cp)
		return
	}
	m.mu.Unlock()
}

func (m *Manager) Retry(taskID string) (models.MediaTask, bool) {
	m.mu.RLock()
	t, ok := m.tasks[taskID]
	if !ok {
		m.mu.RUnlock()
		return models.MediaTask{}, false
	}
	clone := *t
	m.mu.RUnlock()

	clone.TaskID = ""
	clone.Status = models.StatusQueued
	clone.Progress = 0
	clone.SpeedText = ""
	clone.ETAText = ""
	clone.ErrorMessage = ""
	clone.YouTubeURL = ""
	clone.YouTubeVideoID = ""
	return m.Enqueue(clone), true
}

func (m *Manager) ClearFinished() []models.MediaTask {
	m.mu.Lock()
	var kept []string
	for _, id := range m.order {
		t := m.tasks[id]
		if t == nil || t.Status == models.StatusCompleted || t.Status == models.StatusFailed || t.Status == models.StatusCancelled {
			delete(m.tasks, id)
			delete(m.cancels, id)
			continue
		}
		kept = append(kept, id)
	}
	m.order = kept
	m.mu.Unlock()
	return m.ListTasks()
}

func (m *Manager) Shutdown() {
	m.mu.Lock()
	for _, cancel := range m.cancels {
		cancel()
	}
	m.mu.Unlock()
}

func (m *Manager) emit(t models.MediaTask) {
	if m.onTask != nil {
		m.onTask(t)
	}
}

func (m *Manager) log(msg string) {
	if m.onLog != nil {
		m.onLog(msg)
	}
}

func (m *Manager) update(taskID string, fn func(*models.MediaTask)) {
	m.mu.Lock()
	t, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return
	}
	fn(t)
	cp := *t
	m.mu.Unlock()
	m.emit(cp)
}

func (m *Manager) run(ctx context.Context, taskID string) {
	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-ctx.Done():
		m.update(taskID, func(t *models.MediaTask) {
			t.Status = models.StatusCancelled
			t.ErrorMessage = "已取消"
		})
		return
	}

	m.mu.RLock()
	tPtr, ok := m.tasks[taskID]
	if !ok {
		m.mu.RUnlock()
		return
	}
	task := *tPtr
	m.mu.RUnlock()

	settings := m.cfg.Get()
	var desc string

	if task.SourceLocalFile != "" {
		src := task.SourceLocalFile
		stem := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
		if task.Title == "" {
			task.Title = stem
		}
		srcExt := strings.TrimPrefix(strings.ToLower(filepath.Ext(src)), ".")
		if task.OutputFormat != "" && srcExt != task.OutputFormat.Extension() {
			m.update(taskID, func(t *models.MediaTask) {
				t.Title = task.Title
				t.Status = models.StatusConverting
				t.Progress = 0
			})
			m.log("開始轉檔：" + filepath.Base(src))
			outPath, err := converter.ConvertMedia(ctx, src, task.OutputDir, task.OutputFormat, settings.FFmpegPath, m.cfg.BinDir, func(pct float64) {
				m.update(taskID, func(t *models.MediaTask) { t.Progress = pct })
			})
			if err != nil {
				m.failOrCancel(ctx, taskID, task.Title, err)
				return
			}
			task.OutputPath = outPath
		} else {
			task.OutputPath = src
		}
		m.update(taskID, func(t *models.MediaTask) {
			t.Title = task.Title
			t.OutputPath = task.OutputPath
		})
	} else {
		m.update(taskID, func(t *models.MediaTask) {
			t.Status = models.StatusDownloading
			t.Progress = 0
			t.SpeedText = "正在解析網址..."
		})

		dlRes, err := downloader.Download(ctx, downloader.Options{
			URL:            task.URL,
			OutputDir:      task.OutputDir,
			Format:         task.OutputFormat,
			FFmpegPath:     settings.FFmpegPath,
			YtDlpPath:      settings.YtDlpPath,
			AppBinDir:      m.cfg.BinDir,
			CookiesBrowser: settings.CookiesBrowser,
			CookiesFile:    settings.CookiesFile,
			WriteThumbnail: task.UploadOptions.Enabled && task.OutputFormat.IsAudioOnly(),
			OnProgress: func(pct float64, speed, eta, phase string) {
				m.update(taskID, func(t *models.MediaTask) {
					t.Progress = pct
					t.SpeedText = speed
					t.ETAText = eta
					if phase == "converting" {
						t.Status = models.StatusConverting
					} else {
						t.Status = models.StatusDownloading
					}
				})
			},
			OnLog: m.log,
		})
		if err != nil {
			m.failOrCancel(ctx, taskID, task.URL, err)
			return
		}
		task.Title = dlRes.Title
		task.OutputPath = dlRes.FilePath
		task.ThumbnailPath = dlRes.ThumbnailPath
		desc = dlRes.Description
		m.update(taskID, func(t *models.MediaTask) {
			t.Title = task.Title
			t.OutputPath = task.OutputPath
			t.ThumbnailPath = task.ThumbnailPath
			t.SpeedText = ""
			t.ETAText = ""
		})
	}

	if task.UploadOptions.Enabled {
		uploadFile := task.OutputPath
		tempWrapped := ""
		ext := strings.ToLower(filepath.Ext(uploadFile))
		if ext == ".mp3" || ext == ".m4a" || ext == ".wav" || ext == ".flac" || ext == ".ogg" || ext == ".opus" {
			m.update(taskID, func(t *models.MediaTask) {
				t.Status = models.StatusConverting
				t.Progress = 0
				t.SpeedText = "封裝音訊為 MP4..."
			})
			wrapped, err := converter.WrapAudioAsMP4ForYouTube(ctx, uploadFile, task.ThumbnailPath, settings.FFmpegPath, m.cfg.BinDir, func(pct float64) {
				m.update(taskID, func(t *models.MediaTask) { t.Progress = pct })
			})
			if err != nil {
				m.failOrCancel(ctx, taskID, task.Title, err)
				return
			}
			tempWrapped = wrapped
			uploadFile = wrapped
		}

		m.update(taskID, func(t *models.MediaTask) {
			t.Status = models.StatusUploading
			t.Progress = 0
			t.SpeedText = "準備上傳 YouTube..."
			t.ETAText = ""
		})
		m.log("開始上傳 YouTube：" + task.Title)

		upRes, err := youtube.UploadVideo(
			ctx,
			m.accounts,
			settings,
			uploadFile,
			task.UploadOptions,
			task.Title,
			desc,
			func(pct float64, statusText string) {
				m.update(taskID, func(t *models.MediaTask) {
					t.Progress = pct
					t.SpeedText = statusText
				})
			},
			m.log,
		)
		if tempWrapped != "" {
			_ = os.Remove(tempWrapped)
		}
		if err != nil {
			m.failOrCancel(ctx, taskID, task.Title, err)
			return
		}
		m.log("YouTube 上傳完成：" + upRes.URL)
		if !settings.KeepLocalAfterUpload && task.SourceLocalFile == "" {
			_ = os.Remove(task.OutputPath)
		}
		m.update(taskID, func(t *models.MediaTask) {
			t.YouTubeVideoID = upRes.VideoID
			t.YouTubeURL = upRes.URL
		})
	} else {
		m.log("未勾選自動上傳，已完成本機下載（可點右側「上傳 YouTube」補傳）。")
	}

	m.update(taskID, func(t *models.MediaTask) {
		t.Status = models.StatusCompleted
		t.Progress = 100
		t.SpeedText = ""
		t.ETAText = ""
	})
}

func (m *Manager) failOrCancel(ctx context.Context, taskID, label string, err error) {
	if errors.Is(err, context.Canceled) || ctx.Err() != nil {
		m.log("任務已取消：" + label)
		m.update(taskID, func(t *models.MediaTask) {
			t.Status = models.StatusCancelled
			t.ErrorMessage = "已取消"
			t.SpeedText = ""
			t.ETAText = ""
		})
		return
	}
	m.log("[失敗] " + label + " -> " + err.Error())
	m.update(taskID, func(t *models.MediaTask) {
		t.Status = models.StatusFailed
		t.ErrorMessage = err.Error()
		t.SpeedText = ""
		t.ETAText = ""
	})
}
