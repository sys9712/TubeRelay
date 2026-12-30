// 檔案用途：internal/config 設定管理器單元測試。
// 測試內容：驗證預設值初始化、設定寫入 settings.json 以及重新載入後的欄位一致性。
package config

import (
	"path/filepath"
	"testing"
)

// TestConfigRoundtrip 驗證設定檔建立、修改儲存與重新讀取的完整循環。
func TestConfigRoundtrip(t *testing.T) {
	tmp := t.TempDir()
	mgr, err := NewManager(tmp)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	s := mgr.Get()
	if s.MaxConcurrentTasks != 2 || !s.AutoUploadDefault {
		t.Fatalf("unexpected defaults: %+v", s)
	}

	s.OutputDir = filepath.Join(tmp, "dl")
	s.MaxConcurrentTasks = 4
	s.DefaultTags = "動物, 療癒"
	if err := mgr.Save(s); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	mgr2, err := NewManager(tmp)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	s2 := mgr2.Get()
	if s2.OutputDir != s.OutputDir || s2.MaxConcurrentTasks != 4 || s2.DefaultTags != "動物, 療癒" {
		t.Fatalf("reloaded mismatch: %+v", s2)
	}

	// 驗證 Save() 會統一正規化空預設值與越界數值
	if err := mgr2.Save(s2); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	s3 := s2
	s3.DefaultPrivacy = ""
	s3.DefaultCategoryID = ""
	s3.TranslateProvider = ""
	s3.TranslateScope = ""
	s3.GeminiModel = ""
	s3.MaxConcurrentTasks = 99
	if err := mgr2.Save(s3); err != nil {
		t.Fatalf("Save empty defaults failed: %v", err)
	}
	got := mgr2.Get()
	if got.DefaultPrivacy != "private" || got.DefaultCategoryID != "22" ||
		got.TranslateProvider != "google" || got.TranslateScope != "title_desc" ||
		got.GeminiModel != "gemini-2.5-flash" || got.MaxConcurrentTasks != 6 {
		t.Fatalf("Save did not normalize settings: %+v", got)
	}
}
