package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeDisplayEscapesControl(t *testing.T) {
	got := sanitizeDisplay("a\x1b[31mb\nc")
	if strings.Contains(got, "\x1b") {
		t.Fatalf("ESC not escaped: %q", got)
	}
	if !strings.Contains(got, `\x1b`) || !strings.Contains(got, `\n`) {
		t.Fatalf("unexpected: %q", got)
	}
}

func TestStringWidthCJK(t *testing.T) {
	if w := stringWidth("中文a"); w != 5 {
		t.Fatalf("width = %d, want 5", w)
	}
	if got := truncateWidth("中文中文", 5); stringWidth(got) > 5 {
		t.Fatalf("truncate too wide: %q", got)
	}
}

func TestKeyParserArrowsAndAlt(t *testing.T) {
	p := &keyParser{}
	keys := p.feed([]byte("\x1b[A\x1b[1;3D\x1b[3;2~\x1b[Z"))
	if len(keys) != 4 {
		t.Fatalf("keys = %+v", keys)
	}
	if keys[0].Type != KeyUp || keys[1].Type != KeyLeft || !keys[1].Alt {
		t.Fatalf("unexpected keys: %+v", keys)
	}
	if keys[2].Type != KeyDelete || !keys[2].Shift {
		t.Fatalf("shift-delete not parsed: %+v", keys[2])
	}
	if keys[3].Type != KeyTab || !keys[3].Shift {
		t.Fatalf("shift-tab not parsed: %+v", keys[3])
	}
}

func TestKeyParserSplitSequence(t *testing.T) {
	p := &keyParser{}
	if keys := p.feed([]byte("\x1b[")); len(keys) != 0 {
		t.Fatalf("partial sequence emitted: %+v", keys)
	}
	keys := p.feed([]byte("B"))
	if len(keys) != 1 || keys[0].Type != KeyDown {
		t.Fatalf("split sequence failed: %+v", keys)
	}
}

func TestConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := defaultConfig()
	cfg.Favorites = []Favorite{{Name: "工作", Path: dir}}
	cfg.addRecent(dir)
	if err := saveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Favorites) != 1 || loaded.Favorites[0].Name != "工作" {
		t.Fatalf("favorites lost: %+v", loaded.Favorites)
	}
	if loaded.LastPath != dir {
		t.Fatalf("last path = %q", loaded.LastPath)
	}
}

func TestCopyMoveAndTrash(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	errs := copyOrMove([]string{src}, dst, false, PolicyOverwrite, nil, nil)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	data, err := os.ReadFile(filepath.Join(dst, "src", "sub", "a.txt"))
	if err != nil || string(data) != "hello" {
		t.Fatalf("copy failed: %v %q", err, data)
	}
	// Conflict with rename policy creates "src (2)".
	errs = copyOrMove([]string{src}, dst, false, PolicyRename, nil, nil)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if _, err := os.Stat(filepath.Join(dst, "src (2)")); err != nil {
		t.Fatal("renamed copy missing", err)
	}
	// Copy into own descendant is rejected.
	errs = copyOrMove([]string{src}, filepath.Join(src, "sub"), false, PolicyOverwrite, nil, nil)
	if len(errs) == 0 {
		t.Fatal("descendant copy should fail")
	}
	// Trash + restore.
	configPath := filepath.Join(dir, "cfg", "config.json")
	records, errs := moveToTrash([]string{filepath.Join(dst, "src (2)")}, configPath, nil, nil)
	if len(errs) > 0 || len(records) != 1 {
		t.Fatalf("trash failed: %v %+v", errs, records)
	}
	if errs := restoreTrash(records); len(errs) > 0 {
		t.Fatal(errs)
	}
	if _, err := os.Stat(filepath.Join(dst, "src (2)")); err != nil {
		t.Fatal("restore failed", err)
	}
}

func TestValidateName(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`} {
		if err := validateName(bad); err == nil {
			t.Fatalf("validateName(%q) should fail", bad)
		}
	}
	if err := validateName("報告 2026.txt"); err != nil {
		t.Fatal(err)
	}
}

func TestSearchAndFilter(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "deep", "needle.txt"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "other.txt"), []byte("x"), 0o644)
	found, truncated, err := searchEntries(dir, "needle", false, 100, nil)
	if err != nil || truncated || len(found) != 1 {
		t.Fatalf("search: %v truncated=%v found=%+v", err, truncated, found)
	}
	entries, err := listEntries(dir, false, "other", "name", false)
	if err != nil || len(entries) != 1 {
		t.Fatalf("filter: %v %+v", err, entries)
	}
}

func TestProtectedPath(t *testing.T) {
	home, _ := os.UserHomeDir()
	if !isProtectedPath(home, "") {
		t.Fatal("home should be protected")
	}
	if !isProtectedPath(string(filepath.Separator), "") {
		t.Fatal("root should be protected")
	}
}

func TestCursorDir(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "root")
	sub := filepath.Join(root, "sub")
	a := &App{cwd: root, focus: focusRight, entries: []Entry{
		{Name: "sub", Path: sub, IsDir: true},
		{Name: "a.txt", Path: filepath.Join(sub, "a.txt")},
	}}
	if got := a.cursorDir(); got != sub {
		t.Fatalf("dir cursor: %q", got)
	}
	a.cursor = 1
	if got := a.cursorDir(); got != sub {
		t.Fatalf("file cursor should give parent: %q", got)
	}
	a.focus = focusLeft
	a.leftItems = []LeftItem{{Label: "常用", Header: true}, {Label: "sub", Path: sub, Kind: "favorite"}}
	a.leftCursor = 1
	if got := a.cursorDir(); got != sub {
		t.Fatalf("left cursor: %q", got)
	}
	a.leftCursor = 0
	if got := a.cursorDir(); got != root {
		t.Fatalf("header cursor should fall back to cwd: %q", got)
	}
	a.quitToCursor()
	if !a.quit || a.exitDir != root {
		t.Fatalf("quitToCursor: quit=%v exitDir=%q", a.quit, a.exitDir)
	}
}
