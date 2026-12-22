package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShowHiddenDefaultsOnWithOneTimeMigration(t *testing.T) {
	dir := t.TempDir()

	// No config file: hidden entries shown by default.
	cfg, err := loadConfig(filepath.Join(dir, "none.json"))
	if err != nil || !cfg.ShowHidden {
		t.Fatalf("fresh config: err=%v showHidden=%v, want true", err, cfg.ShowHidden)
	}

	// Config written before the default changed: show_hidden=false was the
	// old default, so it migrates to true once.
	old := filepath.Join(dir, "old.json")
	if err := os.WriteFile(old, []byte(`{"show_hidden":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = loadConfig(old)
	if err != nil || !cfg.ShowHidden || !cfg.ShowHiddenSet {
		t.Fatalf("old config migration: err=%v cfg=%+v", err, cfg)
	}

	// After migration, an explicit user choice to hide persists.
	choice := filepath.Join(dir, "choice.json")
	if err := os.WriteFile(choice, []byte(`{"show_hidden":false,"show_hidden_set":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = loadConfig(choice)
	if err != nil || cfg.ShowHidden {
		t.Fatalf("explicit choice: err=%v showHidden=%v, want false", err, cfg.ShowHidden)
	}
}
