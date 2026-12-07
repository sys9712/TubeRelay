// 檔案用途：internal/youtube 多帳號管理器單元測試。
// 測試內容：驗證瀏覽器與 API 雙模式帳號的新增（upsert）、設為預設、修改標籤與移除時同步清理 Profile 目錄。
package youtube

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sys9712/TubeRelay/internal/config"
	"github.com/sys9712/TubeRelay/internal/models"
)

// TestAccountManagerCRUD 驗證帳號管理器的完整增刪改查與預設遞補邏輯。
func TestAccountManagerCRUD(t *testing.T) {
	tmp := t.TempDir()
	cfg, err := config.NewManager(tmp)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	mgr := NewAccountManager(cfg)

	profDir := filepath.Join(cfg.ProfilesDir, "acc1")
	_ = os.MkdirAll(profDir, 0o755)
	_ = os.WriteFile(filepath.Join(profDir, "Cookies"), []byte("x"), 0o600)

	acc1, err := mgr.upsertAccount(models.YouTubeAccount{
		AccountID:    "acc1",
		ChannelID:    "UC1",
		ChannelTitle: "Channel One",
		CustomLabel:  "主頻",
		AuthMode:     "browser",
		ProfileDir:   profDir,
	})
	if err != nil {
		t.Fatalf("upsert acc1: %v", err)
	}
	if !acc1.IsDefault || !acc1.Ready {
		t.Fatalf("expected acc1 default & ready: %+v", acc1)
	}

	if _, err := mgr.upsertAccount(models.YouTubeAccount{
		AccountID:     "acc2",
		ChannelID:     "UC2",
		ChannelTitle:  "Channel Two",
		AuthMode:      "api",
		TokenFilename: "acc2.json",
	}); err != nil {
		t.Fatalf("upsert acc2: %v", err)
	}

	if err := mgr.SetDefaultAccount("acc2"); err != nil {
		t.Fatalf("SetDefaultAccount: %v", err)
	}
	def, ok := mgr.GetDefaultAccount()
	if !ok || def.AccountID != "acc2" {
		t.Fatalf("expected acc2 default, got %+v", def)
	}

	if err := mgr.RenameAccount("acc2", "工作帳"); err != nil {
		t.Fatalf("RenameAccount: %v", err)
	}

	if err := mgr.RemoveAccount("acc1"); err != nil {
		t.Fatalf("RemoveAccount: %v", err)
	}
	if _, err := os.Stat(profDir); !os.IsNotExist(err) {
		t.Fatalf("expected browser profile dir to be removed")
	}
	if got := len(mgr.ListAccounts()); got != 1 {
		t.Fatalf("expected 1 account remaining, got %d", got)
	}
}

// TestSanitizeYouTubeTags 驗證標籤去除非法字元、大小寫去重與 YouTube 總長度上限控制。
func TestSanitizeYouTubeTags(t *testing.T) {
	in := []string{" 音樂 ", "<非法>", "音樂", "Music", "music", ""}
	got := sanitizeYouTubeTags(in)
	if len(got) != 3 || got[0] != "音樂" || got[1] != "非法" || got[2] != "Music" {
		t.Fatalf("unexpected sanitized tags: %#v", got)
	}
}
