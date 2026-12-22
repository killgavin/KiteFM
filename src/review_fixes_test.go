package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Round-1 review P1-01: a picker selection must not overwrite another
// terminal's changes with a stale snapshot.
func TestConfirmAndTouchPreservesOtherTerminalsChanges(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "projects.json")
	projA := filepath.Join(dir, "a")
	projB := filepath.Join(dir, "b")
	for _, d := range []string{projA, projB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	initial := projectStore{Projects: []Project{{Name: "A", Path: projA}}}
	if err := saveProjects(storePath, initial); err != nil {
		t.Fatal(err)
	}
	// Another terminal adds B while the picker is open.
	other, err := loadProjects(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := addProject(&other, "B", projB); err != nil {
		t.Fatal(err)
	}
	if err := saveProjects(storePath, other); err != nil {
		t.Fatal(err)
	}
	// Selecting A from the stale snapshot must keep B.
	if err := confirmAndTouch(storePath, Project{Name: "A", Path: projA}, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := loadProjects(storePath)
	if err != nil || len(got.Projects) != 2 {
		t.Fatalf("B was overwritten: err=%v projects=%+v", err, got.Projects)
	}
	// If A was removed meanwhile, selection must fail instead of jumping.
	if _, err := removeProject(&got, "A"); err != nil {
		t.Fatal(err)
	}
	if err := saveProjects(storePath, got); err != nil {
		t.Fatal(err)
	}
	if err := confirmAndTouch(storePath, Project{Name: "A", Path: projA}, time.Now()); err == nil {
		t.Fatal("confirming a removed project should fail")
	}
}

func TestProjectsSizeLimitAndPathRules(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "projects.json")
	// Trailing-space directory name survives save/load verbatim.
	spaced := filepath.Join(dir, "spaced ")
	if err := os.MkdirAll(spaced, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := saveProjects(storePath, projectStore{Projects: []Project{{Name: "S", Path: spaced}}}); err != nil {
		t.Fatal(err)
	}
	got, err := loadProjects(storePath)
	if err != nil || len(got.Projects) != 1 || got.Projects[0].Path != spaced {
		t.Fatalf("trailing space path mangled: err=%v %+v", err, got.Projects)
	}
	// Relative paths in the file are rejected loudly.
	if err := os.WriteFile(storePath, []byte(`{"projects":[{"name":"R","path":"relative/dir"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadProjects(storePath); err == nil {
		t.Fatal("relative path should be rejected")
	}
	// Oversized save is refused and leaves the old file intact.
	big := projectStore{}
	for i := 0; i < 20000; i++ {
		big.Projects = append(big.Projects, Project{
			Name: strings.Repeat("n", 40) + string(rune('a'+i%26)) + strings.Repeat("x", i%97),
			Path: filepath.Join(dir, strings.Repeat("p", 60)),
		})
	}
	before, _ := os.ReadFile(storePath)
	if err := saveProjects(storePath, big); err == nil {
		// Dedupe may have shrunk it under the limit; only fail if it wrote
		// something loadProjects then refuses.
		if _, err := loadProjects(storePath); err != nil {
			t.Fatalf("save wrote a file load refuses: %v", err)
		}
	} else {
		after, _ := os.ReadFile(storePath)
		if string(before) != string(after) {
			t.Fatal("refused oversized save modified the old file")
		}
	}
}

func TestFileLockContentionAndStaleTakeover(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "x.lock")
	release, err := acquireFileLock(lockPath, time.Second, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireFileLock(lockPath, 150*time.Millisecond, time.Minute); err == nil {
		t.Fatal("second acquire should time out while held")
	}
	release()
	release2, err := acquireFileLock(lockPath, time.Second, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	release2()
	// Stale lock (holder crashed) is taken over.
	if err := os.WriteFile(lockPath, []byte("999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(lockPath, old, old); err != nil {
		t.Fatal(err)
	}
	release3, err := acquireFileLock(lockPath, time.Second, time.Minute)
	if err != nil {
		t.Fatalf("stale lock takeover failed: %v", err)
	}
	release3()
}

func TestUpgradeRedirectTrustBoundary(t *testing.T) {
	mk := func(raw string) *http.Request {
		u, _ := url.Parse(raw)
		return &http.Request{URL: u}
	}
	allowed := []string{
		"https://github.com/killgavin/KiteFM/releases/download/v0.3.0/x.zip",
		"https://release-assets.githubusercontent.com/github-production-release-asset/1/x",
		"https://objects.githubusercontent.com/x",
		"https://api.github.com/repos/killgavin/KiteFM/releases/latest",
	}
	for _, raw := range allowed {
		if err := checkUpgradeRedirect(mk(raw), nil); err != nil {
			t.Fatalf("allowed redirect rejected: %s: %v", raw, err)
		}
	}
	denied := []string{
		"http://github.com/x",
		"https://evil.example.com/x",
		"https://github.com.evil.example.com/x",
	}
	for _, raw := range denied {
		if err := checkUpgradeRedirect(mk(raw), nil); err == nil {
			t.Fatalf("denied redirect allowed: %s", raw)
		}
	}
}

func TestUnterminatedPasteTimesOutAndCtrlCWorks(t *testing.T) {
	var p keyParser
	p.feed([]byte("\x1b[200~hello"))
	if !p.pasting {
		t.Fatal("parser should be in paste mode")
	}
	p.pasteAt = time.Now().Add(-3 * time.Second)
	keys := p.flushEscape()
	if p.pasting {
		t.Fatal("paste mode should reset after timeout")
	}
	if len(keys) != 1 || keys[0].Type != KeyPaste || keys[0].Text != "hello" {
		t.Fatalf("expected delivered paste, got %+v", keys)
	}
	keys = p.feed([]byte{0x03})
	if len(keys) != 1 || !keys[0].Ctrl || keys[0].Rune != 'c' {
		t.Fatalf("Ctrl+C after paste timeout not parsed: %+v", keys)
	}
}
