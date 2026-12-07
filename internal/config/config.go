package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/sys9712/TubeRelay/internal/models"
)

type Manager struct {
	mu           sync.RWMutex
	BaseDir      string
	BinDir       string
	TokensDir    string
	ProfilesDir  string
	SettingsFile string
	AccountsFile string
	settings     models.AppSettings
}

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
	}
}

func resolveSafeOutputDir(dir string) string {
	if dir == "" {
		return DefaultSettings().OutputDir
	}
	if st, err := os.Stat(dir); err == nil && !st.IsDir() {
		// Collides with an existing file (for example the TubeRelay binary in ~/Downloads/TubeRelay)
		return dir + "_Downloads"
	}
	return dir
}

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
	s.OutputDir = resolveSafeOutputDir(s.OutputDir)
	if s.MaxConcurrentTasks < 1 || s.MaxConcurrentTasks > 6 {
		s.MaxConcurrentTasks = 2
	}
	if s.DefaultPrivacy == "" {
		s.DefaultPrivacy = "private"
	}
	if s.DefaultCategoryID == "" {
		s.DefaultCategoryID = "22"
	}
	return s
}

func (m *Manager) saveToDisk(s models.AppSettings) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.SettingsFile + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.SettingsFile)
}

func (m *Manager) Get() models.AppSettings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.settings
}

func (m *Manager) Save(s models.AppSettings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.MaxConcurrentTasks < 1 {
		s.MaxConcurrentTasks = 1
	} else if s.MaxConcurrentTasks > 6 {
		s.MaxConcurrentTasks = 6
	}
	if s.OutputDir == "" {
		s.OutputDir = DefaultSettings().OutputDir
	}
	m.settings = s
	return m.saveToDisk(s)
}
