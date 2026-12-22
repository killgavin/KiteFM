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
	if _, err := confirmAndTouch(storePath, Project{Name: "A", Path: projA}, time.Now()); err != nil {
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
	if _, err := confirmAndTouch(storePath, Project{Name: "A", Path: projA}, time.Now()); err == nil {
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
	// Oversized save is refused and leaves the old file intact; oversized
	// load is refused too. Entries must differ or dedupe shrinks the file.
	big := projectStore{}
	for i := 0; i < 20000; i++ {
		big.Projects = append(big.Projects, Project{
			Name: "proj-" + strings.Repeat("n", 30) + "-" + string(rune('a'+i%26)) + strings.Repeat("x", i%89) + "-" + strings.TrimSpace(strings.Repeat("y ", i%7)),
			Path: filepath.Join(dir, "p"+strings.Repeat("p", 40)+"-"+strings.Repeat("z", i%83)+"-"+string(rune('a'+(i/26)%26))+string(rune('a'+i%26))),
		})
	}
	// Guarantee uniqueness regardless of the patterns above.
	seen := map[string]bool{}
	uniq := big.Projects[:0]
	for i, p := range big.Projects {
		p.Name = p.Name + "-" + strings.Repeat("q", i%13) + "-" + string(rune(0x4e00+i))
		p.Path = p.Path + "-" + string(rune(0x4e00+i))
		if seen[p.Name] {
			continue
		}
		seen[p.Name] = true
		uniq = append(uniq, p)
	}
	big.Projects = uniq
	before, _ := os.ReadFile(storePath)
	if err := saveProjects(storePath, big); err == nil {
		t.Fatal("oversized save should be refused")
	}
	after, _ := os.ReadFile(storePath)
	if string(before) != string(after) {
		t.Fatal("refused oversized save modified the old file")
	}
	if err := os.WriteFile(storePath, []byte(strings.Repeat(" ", maxProjectsBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadProjects(storePath); err == nil {
		t.Fatal("oversized load should be refused")
	}
}

func TestFileLockContentionAndLeftoverLock(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "x.lock")
	release, err := acquireFileLock(lockPath, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireFileLock(lockPath, 150*time.Millisecond); err == nil {
		t.Fatal("second acquire should time out while held")
	}
	release()
	release2, err := acquireFileLock(lockPath, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	release2()
	// A leftover lock is NOT auto-taken over (that races); it times out
	// with instructions instead.
	if err := os.WriteFile(lockPath, []byte("999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(lockPath, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := acquireFileLock(lockPath, 150*time.Millisecond); err == nil {
		t.Fatal("leftover lock should not be auto-taken over")
	} else if !strings.Contains(err.Error(), lockPath) {
		t.Fatalf("timeout error should name the lock file: %v", err)
	}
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
	// Simulate the ticker: 500ms flush must not drop the paste or clear
	// the state the 2s timeout depends on.
	p.pasteAt = time.Now().Add(-600 * time.Millisecond)
	p.pendingAt = time.Now().Add(-600 * time.Millisecond)
	if keys := p.flushEscape(); len(keys) != 0 || !p.pasting {
		t.Fatalf("500ms flush disturbed paste: keys=%+v pasting=%v", keys, p.pasting)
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

// Round-2 P2-01: the CLI path argument must not be trimmed; when both
// "foo" and "foo " exist, registering the latter must record the latter.
func TestAddViaCLIRespectsTrailingSpacePath(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "foo")
	spaced := filepath.Join(dir, "foo ")
	for _, d := range []string{plain, spaced} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	storePath := filepath.Join(dir, "projects.json")
	var out strings.Builder
	if err := runProjectCommand([]string{"add", "spaced", spaced}, storePath, dir, &out); err != nil {
		t.Fatal(err)
	}
	got, err := loadProjects(storePath)
	if err != nil || len(got.Projects) != 1 || got.Projects[0].Path != spaced {
		t.Fatalf("CLI add recorded wrong path: err=%v %+v", err, got.Projects)
	}
}

// Round-2 P1-02: upgrade must fail closed when the on-disk version cannot
// be confirmed, without downloading or touching the executable.
func TestUpgradeFailsClosedOnUnknownOnDiskVersion(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "kitefm")
	if err := os.WriteFile(exe, []byte("not a kitefm binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	u := &upgrader{
		client:         http.DefaultClient,
		apiURL:         "https://api.github.com/repos/killgavin/KiteFM/releases/latest",
		currentVersion: "0.2.0",
		exePath:        exe,
		goos:           "linux", goarch: "amd64", out: &out,
	}
	err := u.run(false)
	if err == nil || !strings.Contains(err.Error(), "中止更新") {
		t.Fatalf("expected fail-closed abort, err=%v", err)
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "not a kitefm binary" {
		t.Fatal("executable modified despite abort")
	}
}

// Round-3 P2-01: a relative final path (e.g. cwd deleted, Getwd fell back
// to ".") must be refused at registration, leaving the store untouched.
func TestAddRefusesRelativeFinalPath(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "projects.json")
	var out strings.Builder
	if err := runProjectCommand([]string{"add"}, storePath, ".", &out); err == nil {
		t.Fatal("add with relative cwd should be refused")
	}
	if _, err := os.Stat(storePath); !os.IsNotExist(err) {
		t.Fatal("refused add should not create the store")
	}
}
