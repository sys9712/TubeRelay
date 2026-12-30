// 檔案用途：YouTube 多帳號管理模組（持久化儲存帳號清單、OAuth Token 路徑與瀏覽器 Profile 路徑）。
// 運作方式：
//   - 帳號索引存於 `~/.config/TubeRelay/youtube_accounts.json`（權限 0600，採用暫存檔原子寫入）。
//   - 支援兩種認證模式並存：
//     1. `"api"`：對應 `~/.config/TubeRelay/tokens/<AccountID>.json` 的 OAuth 2.0 Token。
//     2. `"browser"`：對應 `~/.config/TubeRelay/browser_profiles/<AccountID>/` 的獨立瀏覽器設定檔。
//   - 提供新增/更新（upsert）、設為預設、修改自訂標籤、移除帳號（連同清理 Token 或 Profile）等執行緒安全操作。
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

// AccountManager 以讀寫鎖保護 YouTube 帳號索引檔的並發存取。
type AccountManager struct {
	mu  sync.RWMutex
	cfg *config.Manager
}

// NewAccountManager 建立帳號管理器實例。
func NewAccountManager(cfg *config.Manager) *AccountManager {
	return &AccountManager{cfg: cfg}
}

// newID 產生指定位元組長度的隨機十六進位識別碼（用於 AccountID 與 OAuth state）。
func newID(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// loadUnlocked 在持有鎖的前提下讀取 youtube_accounts.json，並即時檢查每個帳號的憑證/Profile 是否就緒。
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

// saveUnlocked 在持有鎖的前提下以 0600 權限與原子改名方式寫回帳號清單。
func (m *AccountManager) saveUnlocked(accounts []models.YouTubeAccount) error {
	raw, err := json.MarshalIndent(accounts, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.cfg.AccountsFile + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, m.cfg.AccountsFile); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// TokenPath 計算指定帳號的 OAuth 2.0 Token JSON 檔案完整路徑。
func (m *AccountManager) TokenPath(acc models.YouTubeAccount) string {
	name := acc.TokenFilename
	if name == "" {
		name = acc.AccountID + ".json"
	}
	return filepath.Join(m.cfg.TokensDir, name)
}

// ClientSecretsPath 回傳指定帳號封存於 tokens/ 的專屬 client_secrets.json 路徑；若該帳號尚未封存則回傳空字串。
func (m *AccountManager) ClientSecretsPath(acc models.YouTubeAccount) string {
	if strings.TrimSpace(acc.ClientSecretsFilename) == "" {
		return ""
	}
	return filepath.Join(m.cfg.TokensDir, acc.ClientSecretsFilename)
}

// ProfilePath 計算指定帳號的獨立瀏覽器 Profile 資料夾完整路徑。
func (m *AccountManager) ProfilePath(acc models.YouTubeAccount) string {
	if acc.ProfileDir != "" {
		return acc.ProfileDir
	}
	return filepath.Join(m.cfg.ProfilesDir, acc.AccountID)
}

// isAccountReadyUnlocked 檢查帳號是否已具備有效憑證（browser 模式檢查 Profile 目錄非空；api 模式檢查 Token 檔存在）。
func (m *AccountManager) isAccountReadyUnlocked(acc models.YouTubeAccount) bool {
	if acc.AuthMode == "browser" {
		entries, err := os.ReadDir(m.ProfilePath(acc))
		return err == nil && len(entries) > 0
	}
	st, err := os.Stat(m.TokenPath(acc))
	return err == nil && !st.IsDir()
}

// ListAccounts 列出所有已儲存的 YouTube 帳號（含即時 Ready 狀態）。
func (m *AccountManager) ListAccounts() []models.YouTubeAccount {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loadUnlocked()
}

// GetAccount 依 AccountID 查詢單一帳號副本。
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

// GetDefaultAccount 取得使用者設定的預設帳號；若尚未指定預設則自動退回清單中的第一個帳號。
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

// SetDefaultAccount 將指定帳號設為唯一預設上傳帳號。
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

// RenameAccount 更新指定帳號在介面上顯示的自訂標籤（CustomLabel）。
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

// RemoveAccount 移除指定帳號，同步刪除對應的瀏覽器 Profile 目錄或 OAuth Token 與專屬憑證副本；
// 若移除的是預設帳號，會自動將剩餘清單的第一個帳號遞補為預設。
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
		profPath := filepath.Clean(m.ProfilePath(*removed))
		rootPath := filepath.Clean(m.cfg.ProfilesDir)
		if removed.AccountID != "" && profPath != rootPath && profPath != "." && profPath != "/" {
			_ = os.RemoveAll(profPath)
		}
	} else {
		_ = os.Remove(m.TokenPath(*removed))
		if secPath := m.ClientSecretsPath(*removed); secPath != "" {
			_ = os.Remove(secPath)
		}
	}
	if removed.IsDefault && len(remaining) > 0 {
		remaining[0].IsDefault = true
	}
	return m.saveUnlocked(remaining)
}

// upsertAccount 新增或覆寫既有帳號；若這是第一個加入的帳號會自動標記為預設帳號。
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
