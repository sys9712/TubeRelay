package config

import (
	"path/filepath"
	"testing"
)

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
}
