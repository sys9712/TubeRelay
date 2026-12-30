// 檔案用途：並發任務佇列管理器（串聯「下載 → 轉檔/音訊封裝 → 上傳 YouTube」完整管線）。
// 運作方式：
//   - 使用帶緩衝的 channel（`sem chan struct{}`）作為信號量，嚴格限制同時執行的任務數（預設 2，可調 1~6）。
//   - 每個任務擁有獨立的 `context.CancelFunc`，可隨時從前端取消正在下載、轉檔或上傳中的單一任務。
//   - 透過 `sync.RWMutex` 保護任務狀態表（`tasks`）與顯示順序（`order`），每次狀態更新皆自動透過回呼
//     `onTask` 推送最新任務快照給 Wails 前端重繪列表。
package queue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/sys9712/TubeRelay/internal/config"
	"github.com/sys9712/TubeRelay/internal/converter"
	"github.com/sys9712/TubeRelay/internal/downloader"
	"github.com/sys9712/TubeRelay/internal/models"
	"github.com/sys9712/TubeRelay/internal/translator"
	"github.com/sys9712/TubeRelay/internal/youtube"
)

var (
	// reConcatURL 在緊鄰的 `http://` 或 `https://` 前補空白，支援使用者未換行直接連貼多個網址。
	reConcatURL = regexp.MustCompile(`(https?://)`)
	// reURL 擷取單一有效 http(s) 網址，排除空白、逗號、分號與引號等常見分隔符。
	reURL = regexp.MustCompile(`https?://[^\s,;\"'<>]+`)
)

// ExtractURLs 從任意多行/空白/逗號/相連文字中抽取所有不重複的 http(s) 網址，並自動略過 `#` 開頭的註解行。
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

// newTaskID 產生 10 碼隨機十六進位任務識別碼（5 bytes crypto/rand）。
func newTaskID() string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Manager 管理所有下載、轉檔、上傳任務的生命週期與背景並發排程。
type Manager struct {
	mu       sync.RWMutex
	cfg      *config.Manager
	accounts *youtube.AccountManager
	onTask   func(models.MediaTask) // 任務狀態/進度變更時的推送回呼
	onLog    func(string)           // 執行日誌推送回呼

	tasks   map[string]*models.MediaTask  // TaskID -> 任務物件
	order   []string                      // 保持加入先後順序的 TaskID 切片
	cancels map[string]context.CancelFunc // TaskID -> 用於取消該任務的 CancelFunc
	sem     chan struct{}                 // 控制最大同時執行任務數的信號量
}

// NewManager 建立任務佇列管理器，依據設定檔中的 MaxConcurrentTasks 初始化並發信號量。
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

// ListTasks 依加入順序回傳目前佇列中所有任務的副本切片（執行緒安全）。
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

// Enqueue 將新任務加入佇列，立即推送初始狀態（StatusQueued）並啟動背景 goroutine 等待信號量執行。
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

// Cancel 取消指定任務；若任務尚在排隊尚未取得信號量，立即將其狀態標記為已取消。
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

// Retry 複製指定任務的參數，重置進度與錯誤訊息後以新 TaskID 重新排入佇列執行。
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
	clone.OutputPath = ""
	clone.ThumbnailPath = ""
	clone.YouTubeURL = ""
	clone.YouTubeVideoID = ""
	return m.Enqueue(clone), true
}

// ClearFinished 移除佇列中所有已結束（已完成、失敗、已取消）的任務，保留排隊與執行中的項目。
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

// Shutdown 於應用程式關閉時呼叫，觸發所有任務的 CancelFunc 中止執行中的外部子行程。
func (m *Manager) Shutdown() {
	m.mu.Lock()
	for _, cancel := range m.cancels {
		cancel()
	}
	m.mu.Unlock()
}

// emit 安全呼叫任務更新回呼。
func (m *Manager) emit(t models.MediaTask) {
	if m.onTask != nil {
		m.onTask(t)
	}
}

// log 安全呼叫日誌回呼。
func (m *Manager) log(msg string) {
	if m.onLog != nil {
		m.onLog(msg)
	}
}

// update 在鎖保護下更新單一任務欄位，解鎖後立即推送最新狀態快照。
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

// run 單一任務的完整執行管線：
//   步驟 1：等待並發信號量（若排隊期間被取消則直接結束）。
//   步驟 2：若為本機檔案則依需要呼叫 FFmpeg 轉檔；若為網址則呼叫 yt-dlp 下載。
//   步驟 3：若啟用自動上傳，純音訊會先封裝為 MP4，再交由 YouTube 上傳器（API 或瀏覽器模式）上傳。
//   步驟 4：上傳完成後依設定決定是否刪除本機暫存檔，並更新任務為 StatusCompleted。
func (m *Manager) run(ctx context.Context, taskID string) {
	defer func() {
		m.mu.Lock()
		delete(m.cancels, taskID)
		m.mu.Unlock()
	}()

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
	desc := task.OriginalDescription
	dlTags := task.OriginalTags

	if task.SourceLocalFile != "" {
		// 分支 A：本機影音檔案轉檔 / 直接上傳
		src := task.SourceLocalFile
		stem := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
		if task.Title == "" {
			task.Title = stem
		}
		srcExt := strings.TrimPrefix(strings.ToLower(filepath.Ext(src)), ".")
		needConvert := task.OutputFormat != "" && (srcExt != task.OutputFormat.Extension() ||
			task.OutputFormat == models.FormatMP41080p ||
			task.OutputFormat == models.FormatMP4720p)
		if needConvert {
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
		// 分支 B：從網路連結透過 yt-dlp 下載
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
		task.OriginalDescription = dlRes.Description
		task.OriginalTags = dlRes.Tags
		desc = dlRes.Description
		dlTags = dlRes.Tags
		m.update(taskID, func(t *models.MediaTask) {
			t.Title = task.Title
			t.OutputPath = task.OutputPath
			t.ThumbnailPath = task.ThumbnailPath
			t.OriginalDescription = task.OriginalDescription
			t.OriginalTags = task.OriginalTags
			t.SpeedText = ""
			t.ETAText = ""
		})
	}

	if task.UploadOptions.Enabled {
		// 若目標檔為純音訊，YouTube 僅接受影片格式，因此先用 FFmpeg 封裝成暫存 MP4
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

		// 若使用者啟用自動翻譯，於上傳前翻譯標題、說明與（選配）標籤；翻譯失敗則自動退回原文不中斷上傳
		if lang := strings.TrimSpace(task.UploadOptions.TranslateTargetLang); lang != "" {
			m.update(taskID, func(t *models.MediaTask) {
				t.Status = models.StatusUploading
				t.Progress = 0
				t.SpeedText = fmt.Sprintf("翻譯中 (%s)...", lang)
				t.ETAText = ""
			})
			srcTitle := strings.TrimSpace(task.UploadOptions.TitleOverride)
			if srcTitle == "" {
				srcTitle = task.Title
			}
			srcDesc := strings.TrimSpace(task.UploadOptions.Description)
			if srcDesc == "" {
				srcDesc = desc
			}
			srcTags := task.UploadOptions.Tags
			if len(srcTags) == 0 {
				srcTags = dlTags
			}
			translated, usedEngine, trErr := translator.TranslateMetadata(ctx, translator.Metadata{
				Title:       srcTitle,
				Description: srcDesc,
				Tags:        srcTags,
			}, translator.Config{
				Provider:     settings.TranslateProvider,
				TargetLang:   lang,
				Scope:        settings.TranslateScope,
				KeepOriginal: settings.TranslateKeepOriginal,
				GeminiAPIKey: settings.GeminiAPIKey,
				GeminiModel:  settings.GeminiModel,
			}, m.log)
			if trErr != nil {
				m.log(fmt.Sprintf("[翻譯警告] 翻譯失敗（%v），將自動沿用原文繼續上傳。", trErr))
			} else {
				if translated.Title != "" {
					task.Title = translated.Title
					task.UploadOptions.TitleOverride = translated.Title
				}
				if translated.Description != "" {
					task.UploadOptions.Description = translated.Description
				}
				if len(translated.Tags) > 0 {
					task.UploadOptions.Tags = translated.Tags
				}
				m.update(taskID, func(t *models.MediaTask) { t.Title = task.Title })
				m.log(fmt.Sprintf("[翻譯完成 (%s → %s)] 標題：%s", usedEngine, lang, task.Title))
			}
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
			dlTags,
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
			if task.ThumbnailPath != "" {
				_ = os.Remove(task.ThumbnailPath)
			}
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

// failOrCancel 依錯誤是否源自 context.Canceled 區分「使用者取消」或「執行失敗」，寫入日誌並更新任務狀態。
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
