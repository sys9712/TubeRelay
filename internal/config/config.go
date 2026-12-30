// 檔案用途：跨平台應用程式設定管理與本機資料目錄初始化。
// 運作方式：透過 Go 標準函式庫 os.UserConfigDir() 自動對應各平台標準設定路徑
//          （Linux: ~/.config/TubeRelay、macOS: ~/Library/Application Support/TubeRelay、
//          Windows: %APPDATA%\TubeRelay），並以原子寫入（.tmp -> Rename）確保設定檔不損毀。
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/sys9712/TubeRelay/internal/models"
)

// Manager 負責管理本機設定檔（settings.json）以及各類資料子目錄（bin / tokens / browser_profiles）。
// 所有公開讀寫方法皆受 sync.RWMutex 保護，可安全於多執行緒間並發呼叫。
type Manager struct {
	mu           sync.RWMutex
	BaseDir      string // 應用程式根設定目錄
	BinDir       string // 自動下載的 yt-dlp / ffmpeg 執行檔存放目錄
	TokensDir    string // YouTube 官方 API OAuth Token 存放目錄
	ProfilesDir  string // YouTube 瀏覽器模式獨立 Profile 存放目錄
	SettingsFile string // settings.json 完整路徑
	AccountsFile string // youtube_accounts.json 完整路徑
	settings     models.AppSettings
}

// NewManager 建立並初始化設定管理器；若 customBaseDir 為空則使用系統預設使用者設定目錄。
func NewManager(customBaseDir string) (*Manager, error) {
	base := customBaseDir
	if base == "" {
		cfgDir, err := os.UserConfigDir()
		if err != nil {
			home, _ := os.UserHomeDir()
			cfgDir = filepath.Join(home, ".config")
		}
		base = filepath.Join(cfgDir, models.AppName)
	}

	m := &Manager{
		BaseDir:      base,
		BinDir:       filepath.Join(base, "bin"),
		TokensDir:    filepath.Join(base, "tokens"),
		ProfilesDir:  filepath.Join(base, "browser_profiles"),
		SettingsFile: filepath.Join(base, "settings.json"),
		AccountsFile: filepath.Join(base, "youtube_accounts.json"),
	}
	for _, dir := range []string{m.BaseDir, m.BinDir, m.TokensDir, m.ProfilesDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}

	m.settings = m.loadFromDisk()
	return m, nil
}

// DefaultSettings 回傳首次啟動時的預設設定值。
// 預設輸出資料夾使用 TubeRelay_Downloads，避免與使用者解壓的 TubeRelay 執行檔同名衝突。
func DefaultSettings() models.AppSettings {
	home, _ := os.UserHomeDir()
	downloads := filepath.Join(home, "Downloads", "TubeRelay_Downloads")
	return models.AppSettings{
		OutputDir:            downloads,
		MaxConcurrentTasks:   2,
		DefaultPrivacy:       "private",
		DefaultCategoryID:    "22",
		KeepLocalAfterUpload: true,
		AutoUploadDefault:    true,
		BrowserHeadless:      false,
		TranslateProvider:    "google",
		TranslateTargetLang:  "",
		TranslateScope:       "title_desc",
		GeminiModel:          "gemini-2.5-flash",
	}
}

// resolveSafeOutputDir 檢查輸出路徑是否與現有檔案（例如執行檔本身）同名，若是則自動附加 _Downloads。
func resolveSafeOutputDir(dir string) string {
	if dir == "" {
		return DefaultSettings().OutputDir
	}
	if st, err := os.Stat(dir); err == nil && !st.IsDir() {
		return dir + "_Downloads"
	}
	return dir
}

// normalizeSettings 統一正規化並補齊應用程式設定的預設值與安全邊界（供 loadFromDisk 與 Save 共用）。
func normalizeSettings(s models.AppSettings) models.AppSettings {
	s.OutputDir = resolveSafeOutputDir(s.OutputDir)
	if s.MaxConcurrentTasks < 1 {
		s.MaxConcurrentTasks = 1
	} else if s.MaxConcurrentTasks > 6 {
		s.MaxConcurrentTasks = 6
	}
	if s.DefaultPrivacy == "" {
		s.DefaultPrivacy = "private"
	}
	if s.DefaultCategoryID == "" {
		s.DefaultCategoryID = "22"
	}
	if s.TranslateProvider == "" {
		s.TranslateProvider = "google"
	}
	if s.TranslateScope == "" {
		s.TranslateScope = "title_desc"
	}
	if s.GeminiModel == "" {
		s.GeminiModel = "gemini-2.5-flash"
	}
	return s
}

// loadFromDisk 從磁碟讀取 settings.json；若檔案不存在或解析失敗則自動建立預設設定。
func (m *Manager) loadFromDisk() models.AppSettings {
	def := DefaultSettings()
	data, err := os.ReadFile(m.SettingsFile)
	if err != nil {
		_ = m.saveToDisk(def)
		return def
	}
	s := def
	if err := json.Unmarshal(data, &s); err != nil {
		return def
	}
	return normalizeSettings(s)
}

// saveToDisk 以暫存檔搭配 os.Rename 原子性寫入 settings.json（權限 0600 僅本人可讀寫）。
func (m *Manager) saveToDisk(s models.AppSettings) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.SettingsFile + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, m.SettingsFile); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Get 回傳目前記憶體中最新設定的複本（執行緒安全）。
func (m *Manager) Get() models.AppSettings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.settings
}

// Save 驗證、正規化並儲存新設定至記憶體與磁碟。
func (m *Manager) Save(s models.AppSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s = normalizeSettings(s)
	m.settings = s
	return m.saveToDisk(s)
}
