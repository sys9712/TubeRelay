package youtube

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sys9712/TubeRelay/internal/config"
	"github.com/sys9712/TubeRelay/internal/models"
)

type AccountManager struct {
	mu  sync.RWMutex
	cfg *config.Manager
}

func NewAccountManager(cfg *config.Manager) *AccountManager {
	return &AccountManager{cfg: cfg}
}

func newID(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (m *AccountManager) loadUnlocked() []models.YouTubeAccount {
	raw, err := os.ReadFile(m.cfg.AccountsFile)
	if err != nil {
		return []models.YouTubeAccount{}
	}
	var list []models.YouTubeAccount
	if err := json.Unmarshal(raw, &list); err != nil {
		return []models.YouTubeAccount{}
	}
	for i := range list {
		if list[i].AuthMode == "" {
			list[i].AuthMode = "api"
		}
		list[i].Ready = m.isAccountReadyUnlocked(list[i])
	}
	return list
}

func (m *AccountManager) saveUnlocked(accounts []models.YouTubeAccount) error {
	raw, err := json.MarshalIndent(accounts, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.cfg.AccountsFile + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.cfg.AccountsFile)
}

func (m *AccountManager) TokenPath(acc models.YouTubeAccount) string {
	name := acc.TokenFilename
	if name == "" {
		name = acc.AccountID + ".json"
	}
	return filepath.Join(m.cfg.TokensDir, name)
}

func (m *AccountManager) ProfilePath(acc models.YouTubeAccount) string {
	if acc.ProfileDir != "" {
		return acc.ProfileDir
	}
	return filepath.Join(m.cfg.ProfilesDir, acc.AccountID)
}

func (m *AccountManager) isAccountReadyUnlocked(acc models.YouTubeAccount) bool {
	if acc.AuthMode == "browser" {
		entries, err := os.ReadDir(m.ProfilePath(acc))
		return err == nil && len(entries) > 0
	}
	st, err := os.Stat(m.TokenPath(acc))
	return err == nil && !st.IsDir()
}

func (m *AccountManager) ListAccounts() []models.YouTubeAccount {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loadUnlocked()
}

func (m *AccountManager) GetAccount(accountID string) (*models.YouTubeAccount, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, acc := range m.loadUnlocked() {
		if acc.AccountID == accountID {
			cp := acc
			return &cp, true
		}
	}
	return nil, false
}

func (m *AccountManager) GetDefaultAccount() (*models.YouTubeAccount, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.loadUnlocked()
	for _, acc := range list {
		if acc.IsDefault {
			cp := acc
			return &cp, true
		}
	}
	if len(list) > 0 {
		cp := list[0]
		return &cp, true
	}
	return nil, false
}

func (m *AccountManager) SetDefaultAccount(accountID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.loadUnlocked()
	found := false
	for i := range list {
		list[i].IsDefault = (list[i].AccountID == accountID)
		if list[i].IsDefault {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("找不到帳號：%s", accountID)
	}
	return m.saveUnlocked(list)
}

func (m *AccountManager) RenameAccount(accountID, customLabel string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.loadUnlocked()
	for i := range list {
		if list[i].AccountID == accountID {
			list[i].CustomLabel = strings.TrimSpace(customLabel)
			return m.saveUnlocked(list)
		}
	}
	return fmt.Errorf("找不到帳號：%s", accountID)
}

func (m *AccountManager) RemoveAccount(accountID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.loadUnlocked()
	var remaining []models.YouTubeAccount
	var removed *models.YouTubeAccount
	for i := range list {
		if list[i].AccountID == accountID {
			cp := list[i]
			removed = &cp
		} else {
			remaining = append(remaining, list[i])
		}
	}
	if removed == nil {
		return nil
	}
	if removed.AuthMode == "browser" {
		_ = os.RemoveAll(m.ProfilePath(*removed))
	} else {
		_ = os.Remove(m.TokenPath(*removed))
	}
	if removed.IsDefault && len(remaining) > 0 {
		remaining[0].IsDefault = true
	}
	return m.saveUnlocked(remaining)
}

func (m *AccountManager) upsertAccount(acc models.YouTubeAccount) (models.YouTubeAccount, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.loadUnlocked()
	updated := false
	for i := range list {
		if list[i].AccountID == acc.AccountID {
			list[i] = acc
			updated = true
			break
		}
	}
	if !updated {
		if len(list) == 0 {
			acc.IsDefault = true
		}
		list = append(list, acc)
	}
	acc.Ready = m.isAccountReadyUnlocked(acc)
	if err := m.saveUnlocked(list); err != nil {
		return acc, err
	}
	return acc, nil
}
