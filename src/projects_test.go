package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAddProjectRejectsDuplicatesAndReserved(t *testing.T) {
	root := t.TempDir()
	a := mkdir(t, filepath.Join(root, "a"))
	b := mkdir(t, filepath.Join(root, "b"))
	var store projectStore
	if _, err := addProject(&store, "Alpha", a); err != nil {
		t.Fatal(err)
	}
	if _, err := addProject(&store, "alpha", b); err == nil {
		t.Fatal("duplicate name (case-insensitive) should fail")
	}
	if _, err := addProject(&store, "Beta", a); err == nil {
		t.Fatal("duplicate path should fail")
	}
	if _, err := addProject(&store, "list", b); err == nil {
		t.Fatal("reserved name should fail")
	}
	if _, err := addProject(&store, "Ghost", filepath.Join(root, "nope")); err == nil {
		t.Fatal("missing directory should fail")
	}
	if len(store.Projects) != 1 {
		t.Fatalf("projects = %d, want 1", len(store.Projects))
	}
}

func TestMatchRankingAndResolve(t *testing.T) {
	now := time.Now()
	projects := []Project{
		{Name: "DreamStory", Path: `E:\MyProjects\DreamStory`, LastUsed: now.Add(-time.Hour)},
		{Name: "DreamTools", Path: `E:\MyProjects\DreamTools`, LastUsed: now},
		{Name: "KiteFM", Path: `E:\MyProjects\KiteFM`, LastUsed: now},
		{Name: "Notes", Path: `D:\dream-archive`, LastUsed: now},
	}
	matches := matchProjects(projects, "dream")
	if len(matches) != 3 {
		t.Fatalf("matches = %d, want 3", len(matches))
	}
	// prefix matches first (recent first within rank), path-only match last
	if matches[0].Name != "DreamTools" || matches[1].Name != "DreamStory" || matches[2].Name != "Notes" {
		t.Fatalf("ranking wrong: %v", []string{matches[0].Name, matches[1].Name, matches[2].Name})
	}
	proj, _ := resolveKeyword(projects, "kite")
	if proj == nil || proj.Name != "KiteFM" {
		t.Fatalf("unique prefix should resolve to KiteFM, got %+v", proj)
	}
	proj, candidates := resolveKeyword(projects, "dream")
	if proj != nil || len(candidates) != 3 {
		t.Fatalf("ambiguous keyword should not resolve, got proj=%+v candidates=%d", proj, len(candidates))
	}
	proj, _ = resolveKeyword(projects, "DreamStory")
	if proj == nil || proj.Name != "DreamStory" {
		t.Fatalf("exact name should resolve, got %+v", proj)
	}
}

func TestProjectsSaveLoadRoundTripChineseSpacePath(t *testing.T) {
	root := t.TempDir()
	projDir := mkdir(t, filepath.Join(root, "我的 專案"))
	storePath := filepath.Join(root, "cfg", "projects.json")
	store := projectStore{Projects: []Project{{Name: "我的專案", Path: projDir}}}
	if err := saveProjects(storePath, store); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadProjects(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Projects) != 1 || loaded.Projects[0].Path != projDir || loaded.Projects[0].Name != "我的專案" {
		t.Fatalf("round trip mismatch: %+v", loaded.Projects)
	}
	// missing file loads as empty, not an error
	empty, err := loadProjects(filepath.Join(root, "none", "projects.json"))
	if err != nil || len(empty.Projects) != 0 {
		t.Fatalf("missing file: err=%v projects=%d", err, len(empty.Projects))
	}
}

func TestProjectCommandsEndToEnd(t *testing.T) {
	root := t.TempDir()
	projDir := mkdir(t, filepath.Join(root, "DreamStory"))
	storePath := filepath.Join(root, "projects.json")
	var out bytes.Buffer

	// add with explicit name+path, add current dir by default name
	if err := runProjectCommand([]string{"add", "DreamStory", projDir}, storePath, root, &out); err != nil {
		t.Fatal(err)
	}
	other := mkdir(t, filepath.Join(root, "KiteFM"))
	if err := runProjectCommand([]string{"add"}, storePath, other, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runProjectCommand([]string{"list"}, storePath, root, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "DreamStory") || !strings.Contains(out.String(), "KiteFM") {
		t.Fatalf("list output missing projects:\n%s", out.String())
	}

	// simulate a moved project: check reports it, update fixes it
	moved := mkdir(t, filepath.Join(root, "moved", "DreamStory"))
	if err := os.Remove(projDir); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runProjectCommand([]string{"check"}, storePath, root, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "不存在") || !strings.Contains(out.String(), "DreamStory") {
		t.Fatalf("check should report missing DreamStory:\n%s", out.String())
	}
	if err := runProjectCommand([]string{"update", "DreamStory", moved}, storePath, root, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runProjectCommand([]string{"check"}, storePath, root, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "全部專案路徑都存在") {
		t.Fatalf("check after update:\n%s", out.String())
	}

	if err := runProjectCommand([]string{"remove", "KiteFM"}, storePath, root, &out); err != nil {
		t.Fatal(err)
	}
	store, err := loadProjects(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(store.Projects) != 1 || store.Projects[0].Name != "DreamStory" || store.Projects[0].Path != moved {
		t.Fatalf("after remove: %+v", store.Projects)
	}
	// removing a project must not delete files
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("remove deleted the directory: %v", err)
	}
}
