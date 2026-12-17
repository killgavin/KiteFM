package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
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
	if remaining, errs := restoreTrash(records); len(errs) > 0 || len(remaining) > 0 {
		t.Fatalf("restore: remaining=%+v errs=%v", remaining, errs)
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

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCopyOverwriteCancelKeepsTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	dst := filepath.Join(dir, "dst.txt")
	writeTestFile(t, src, strings.Repeat("new", 100000))
	writeTestFile(t, dst, "original")
	var done int64
	calls := 0
	cancel := func() bool {
		calls++
		return calls > 1 // let one chunk through, then cancel mid-copy
	}
	err := copyPath(src, dst, PolicyOverwrite, &done, nil, cancel)
	if err == nil {
		t.Fatal("cancelled copy should fail")
	}
	if got := readTestFile(t, dst); got != "original" {
		t.Fatalf("target destroyed by cancelled copy: %q", got)
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(des) != 2 {
		t.Fatalf("staging files left behind: %v", des)
	}
}

func TestCopyOverwriteSuccess(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	dst := filepath.Join(dir, "dst.txt")
	writeTestFile(t, src, "new content")
	writeTestFile(t, dst, "old content")
	var done int64
	if err := copyPath(src, dst, PolicyOverwrite, &done, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, dst); got != "new content" {
		t.Fatalf("dst = %q", got)
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(des) != 2 {
		t.Fatalf("backup/staging files left behind: %v", des)
	}
}

func TestCopySameFileRejected(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	writeTestFile(t, src, "data")
	var done int64
	if err := copyPath(src, src, PolicyOverwrite, &done, nil, nil); err == nil {
		t.Fatal("copy onto itself should fail")
	}
	hard := filepath.Join(dir, "hard.txt")
	if err := os.Link(src, hard); err == nil {
		if err := copyPath(src, hard, PolicyOverwrite, &done, nil, nil); err == nil {
			t.Fatal("copy onto hard link of itself should fail")
		}
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(src, link); err == nil {
		if err := copyPath(src, link, PolicyOverwrite, &done, nil, nil); err == nil {
			t.Fatal("copy onto symlink to itself should fail")
		}
	}
	if got := readTestFile(t, src); got != "data" {
		t.Fatalf("source destroyed: %q", got)
	}
}

func TestCopyDirIntoSymlinkedDescendantRejected(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	writeTestFile(t, filepath.Join(src, "a.txt"), "x")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(src, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	errs := copyOrMove([]string{src}, link, false, PolicyOverwrite, nil, nil)
	if len(errs) == 0 {
		t.Fatal("copy into own descendant through symlink should fail")
	}
}

func TestMoveOverwriteAndFailureKeepsTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	dst := filepath.Join(dir, "dst.txt")
	writeTestFile(t, src, "moved")
	writeTestFile(t, dst, "original")
	var done int64
	if err := movePath(src, dst, PolicyOverwrite, &done, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, dst); got != "moved" {
		t.Fatalf("dst = %q", got)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatal("source should be gone after move")
	}
	// Failed move (source missing) must not destroy the existing target.
	if err := movePath(filepath.Join(dir, "missing.txt"), dst, PolicyOverwrite, &done, nil, nil); err == nil {
		t.Fatal("move of missing source should fail")
	}
	if got := readTestFile(t, dst); got != "moved" {
		t.Fatalf("target destroyed by failed move: %q", got)
	}
	// Without overwrite policy an existing target is refused, not replaced.
	other := filepath.Join(dir, "other.txt")
	writeTestFile(t, other, "other")
	if err := movePath(other, dst, PolicyRename, &done, nil, nil); err == nil {
		t.Fatal("move onto existing target without overwrite should fail")
	}
	if got := readTestFile(t, dst); got != "moved" {
		t.Fatalf("target replaced without overwrite policy: %q", got)
	}
}

func TestMoveDirOverwriteReplaces(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	writeTestFile(t, filepath.Join(src, "a.txt"), "new")
	writeTestFile(t, filepath.Join(dst, "stale.txt"), "stale")
	var done int64
	if err := movePath(src, dst, PolicyOverwrite, &done, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(dst, "a.txt")); got != "new" {
		t.Fatalf("dst/a.txt = %q", got)
	}
	if _, err := os.Lstat(filepath.Join(dst, "stale.txt")); !os.IsNotExist(err) {
		t.Fatal("overwrite move should replace the whole directory")
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatal("source dir should be gone after move")
	}
}

func TestRestoreTrashKeepsFailures(t *testing.T) {
	dir := t.TempDir()
	stored := filepath.Join(dir, "trash", "a.txt")
	writeTestFile(t, stored, "keep")
	records := []trashRecord{
		{Original: filepath.Join(dir, "a.txt"), Stored: stored},
		{Original: filepath.Join(dir, "b.txt"), Stored: filepath.Join(dir, "trash", "missing.txt")},
	}
	remaining, errs := restoreTrash(records)
	if len(errs) != 1 {
		t.Fatalf("errs = %v", errs)
	}
	if len(remaining) != 1 || remaining[0].Original != records[1].Original {
		t.Fatalf("failed record not kept for retry: %+v", remaining)
	}
	if got := readTestFile(t, filepath.Join(dir, "a.txt")); got != "keep" {
		t.Fatalf("restored content = %q", got)
	}
}

func TestNavigationKeyFilter(t *testing.T) {
	keep := []Key{
		{Type: KeyUp}, {Type: KeyDown},
		{Type: KeyHome}, {Type: KeyEnd}, {Type: KeyPageUp}, {Type: KeyPageDown},
	}
	for _, k := range keep {
		if !isNavigationKey(k) {
			t.Fatalf("navigation key dropped: %+v", k)
		}
	}
	drop := []Key{
		{Type: KeyLeft}, {Type: KeyRight},
		{Type: KeyDelete}, {Type: KeyEnter}, {Type: KeyF5}, {Type: KeyF8},
		{Type: KeyRune, Rune: 'd'}, {Type: KeyRune, Rune: 'q'},
		{Type: KeyUp, Ctrl: true}, {Type: KeyDown, Alt: true},
		{Type: KeyPaste, Text: "x"}, {Type: KeyTab}, {Type: KeyBackspace},
	}
	for _, k := range drop {
		if isNavigationKey(k) {
			t.Fatalf("action key queued: %+v", k)
		}
	}
}

func TestCopyMoveOntoAncestorRejected(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "a")
	src := filepath.Join(parent, "a")
	writeTestFile(t, filepath.Join(src, "keep.txt"), "keep")
	var done int64
	if err := copyPath(src, parent, PolicyOverwrite, &done, nil, nil); err == nil {
		t.Fatal("copy onto own parent should fail")
	}
	if err := movePath(src, parent, PolicyOverwrite, &done, nil, nil); err == nil {
		t.Fatal("move onto own parent should fail")
	}
	// Through a symlink to the parent as well.
	link := filepath.Join(dir, "link")
	if err := os.Symlink(parent, link); err == nil {
		if err := copyPath(src, link, PolicyOverwrite, &done, nil, nil); err == nil {
			t.Fatal("copy onto symlinked parent should fail")
		}
	}
	if got := readTestFile(t, filepath.Join(src, "keep.txt")); got != "keep" {
		t.Fatalf("source destroyed: %q", got)
	}
	// copyOrMove into the grandparent would land on the parent: rejected.
	if errs := copyOrMove([]string{src}, dir, false, PolicyOverwrite, nil, nil); len(errs) == 0 {
		t.Fatal("copyOrMove onto parent should fail")
	}
}

func TestReplacePathPolicies(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "dst.txt")
	writeTestFile(t, dst, "appeared")

	// Skip: existing target untouched, staging removed.
	tmp := filepath.Join(dir, "tmp1")
	writeTestFile(t, tmp, "new")
	final, skipped, err := replacePath(tmp, dst, PolicySkip)
	if err != nil || !skipped || final != dst {
		t.Fatalf("skip: final=%q skipped=%v err=%v", final, skipped, err)
	}
	if got := readTestFile(t, dst); got != "appeared" {
		t.Fatalf("skip overwrote target: %q", got)
	}
	if _, err := os.Lstat(tmp); !os.IsNotExist(err) {
		t.Fatal("staging file not cleaned up on skip")
	}

	// Rename: lands next to the existing target.
	tmp = filepath.Join(dir, "tmp2")
	writeTestFile(t, tmp, "new")
	final, skipped, err = replacePath(tmp, dst, PolicyRename)
	if err != nil || skipped {
		t.Fatalf("rename: skipped=%v err=%v", skipped, err)
	}
	if got := readTestFile(t, final); got != "new" {
		t.Fatalf("renamed content = %q", got)
	}
	if got := readTestFile(t, dst); got != "appeared" {
		t.Fatalf("rename overwrote target: %q", got)
	}

	// Ask: refuses instead of overwriting.
	tmp = filepath.Join(dir, "tmp3")
	writeTestFile(t, tmp, "new")
	if _, _, err := replacePath(tmp, dst, PolicyAsk); err == nil {
		t.Fatal("ask policy should refuse existing target")
	}
	if got := readTestFile(t, dst); got != "appeared" {
		t.Fatalf("ask overwrote target: %q", got)
	}
	_ = os.Remove(tmp)
}

func TestCopyReadOnlySourceAndTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	dst := filepath.Join(dir, "dst.txt")
	writeTestFile(t, src, "new")
	writeTestFile(t, dst, "old")
	if err := os.Chmod(src, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dst, 0o444); err != nil {
		t.Fatal(err)
	}
	var done int64
	if err := copyPath(src, dst, PolicyOverwrite, &done, nil, nil); err != nil {
		t.Fatalf("read-only overwrite copy failed: %v", err)
	}
	if got := readTestFile(t, dst); got != "new" {
		t.Fatalf("dst = %q", got)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o200 != 0 {
		t.Fatalf("read-only permission not applied after replace: %v", info.Mode())
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(des) != 2 {
		t.Fatalf("staging/backup files left behind: %v", des)
	}
	_ = os.Chmod(dst, 0o644)
	_ = os.Chmod(src, 0o644)
}

func TestProcessKeyBatchDropsActionKeysAfterOp(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim.txt")
	writeTestFile(t, victim, "keep")
	a := &App{
		cwd:      dir,
		entries:  []Entry{{Name: "victim.txt", Path: victim}},
		selected: map[string]bool{},
		undo:     []trashRecord{{Original: filepath.Join(dir, "x.txt"), Stored: filepath.Join(dir, "missing.txt")}},
	}
	// 'u' runs a synchronous restore (which fails and keeps the record);
	// the Delete parsed in the same batch must not fire afterwards.
	a.processKeyBatch([]Key{{Type: KeyRune, Rune: 'u'}, {Type: KeyDelete}, {Type: KeyDown}})
	if _, err := os.Lstat(victim); err != nil {
		t.Fatalf("queued Delete fired after operation: %v", err)
	}
	if !strings.Contains(a.message, "忽略 1 個按鍵") {
		t.Fatalf("dropped key not reported: %q", a.message)
	}
}

func TestRemoveAllWritableKeepsExternalPerms(t *testing.T) {
	dir := t.TempDir()
	external := filepath.Join(dir, "external.txt")
	writeTestFile(t, external, "keep")
	if err := os.Chmod(external, 0o444); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(external, 0o644)
	tree := filepath.Join(dir, "tree")
	writeTestFile(t, filepath.Join(tree, "sub", "inner.txt"), "inner")
	if err := os.Chmod(filepath.Join(tree, "sub", "inner.txt"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(tree, "link.txt")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	// A hard link inside the tree shares the external inode; deleting
	// the tree must not chmod it either.
	_ = os.Link(external, filepath.Join(tree, "hard.txt"))
	if err := removeAllWritable(tree); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(tree); !os.IsNotExist(err) {
		t.Fatal("tree not removed")
	}
	info, err := os.Stat(external)
	if err != nil {
		t.Fatal(err)
	}
	// On Windows the read-only attribute is shared through hard links
	// and must be cleared to delete the link inside the tree, so the
	// external name loses it too; that is known, unavoidable behavior
	// there. On Unix the external inode must stay untouched.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o444 {
		t.Fatalf("external file permissions changed: %v", info.Mode())
	}
	if got := readTestFile(t, external); got != "keep" {
		t.Fatalf("external content changed: %q", got)
	}
	// Removing a symlink itself must not touch its target.
	link := filepath.Join(dir, "only-link")
	if err := os.Symlink(external, link); err == nil {
		if err := removeAllWritable(link); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(external); err != nil ||
			(runtime.GOOS != "windows" && info.Mode().Perm() != 0o444) {
			t.Fatalf("symlink removal touched target: %v %v", info, err)
		}
	}
}

func TestPlaceNoReplaceRefusesExisting(t *testing.T) {
	dir := t.TempDir()
	// File: dst created by "another process" is never overwritten.
	tmp := filepath.Join(dir, "tmp.txt")
	dst := filepath.Join(dir, "dst.txt")
	writeTestFile(t, tmp, "new")
	writeTestFile(t, dst, "racer")
	if err := placeNoReplace(tmp, dst); err != errTargetExists {
		t.Fatalf("err = %v, want errTargetExists", err)
	}
	if got := readTestFile(t, dst); got != "racer" {
		t.Fatalf("existing target overwritten: %q", got)
	}
	if got := readTestFile(t, tmp); got != "new" {
		t.Fatalf("staging file lost: %q", got)
	}
	// Free name: lands, staging name gone.
	free := filepath.Join(dir, "free.txt")
	if err := placeNoReplace(tmp, free); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, free); got != "new" {
		t.Fatalf("landed content = %q", got)
	}
	if _, err := os.Lstat(tmp); !os.IsNotExist(err) {
		t.Fatal("staging name left behind")
	}
	// Directory: existing dst refused, contents intact on both sides.
	srcDir := filepath.Join(dir, "srcdir")
	writeTestFile(t, filepath.Join(srcDir, "a.txt"), "a")
	dstDir := filepath.Join(dir, "dstdir")
	writeTestFile(t, filepath.Join(dstDir, "b.txt"), "b")
	if err := placeNoReplace(srcDir, dstDir); err != errTargetExists {
		t.Fatalf("dir err = %v, want errTargetExists", err)
	}
	if got := readTestFile(t, filepath.Join(dstDir, "b.txt")); got != "b" {
		t.Fatalf("existing dir overwritten: %q", got)
	}
	if got := readTestFile(t, filepath.Join(srcDir, "a.txt")); got != "a" {
		t.Fatalf("source dir damaged: %q", got)
	}
	// Directory onto a free name moves the whole tree.
	moved := filepath.Join(dir, "moveddir")
	if err := placeNoReplace(srcDir, moved); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(moved, "a.txt")); got != "a" {
		t.Fatalf("moved content = %q", got)
	}
	if _, err := os.Lstat(srcDir); !os.IsNotExist(err) {
		t.Fatal("source dir left behind")
	}
}

func TestReplacePathRenameSkipsTakenNames(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "dst.txt")
	writeTestFile(t, dst, "one")
	writeTestFile(t, filepath.Join(dir, "dst (2).txt"), "two")
	tmp := filepath.Join(dir, "tmp.txt")
	writeTestFile(t, tmp, "new")
	final, skipped, err := replacePath(tmp, dst, PolicyRename)
	if err != nil || skipped {
		t.Fatalf("skipped=%v err=%v", skipped, err)
	}
	if filepath.Base(final) != "dst (3).txt" {
		t.Fatalf("final = %q, want dst (3).txt", final)
	}
	if got := readTestFile(t, dst); got != "one" {
		t.Fatalf("dst overwritten: %q", got)
	}
	if got := readTestFile(t, filepath.Join(dir, "dst (2).txt")); got != "two" {
		t.Fatalf("dst (2) overwritten: %q", got)
	}
}

func TestRestoreBackupKeepsOccupiedTarget(t *testing.T) {
	dir := t.TempDir()
	backup := filepath.Join(dir, ".kitefm-backup-1")
	dst := filepath.Join(dir, "dst.txt")
	writeTestFile(t, backup, "original")
	writeTestFile(t, dst, "racer")
	if err := restoreBackup(backup, dst); err == nil {
		t.Fatal("restore onto occupied target should fail")
	}
	if got := readTestFile(t, dst); got != "racer" {
		t.Fatalf("racer target deleted or overwritten: %q", got)
	}
	if got := readTestFile(t, backup); got != "original" {
		t.Fatalf("backup lost: %q", got)
	}
	// Free name: backup lands back.
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if err := restoreBackup(backup, dst); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, dst); got != "original" {
		t.Fatalf("restored content = %q", got)
	}
}

func TestCopyDirChildrenWarningDoesNotAbort(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	writeTestFile(t, filepath.Join(src, "a.txt"), "a")
	writeTestFile(t, filepath.Join(src, "b.txt"), "b")
	writeTestFile(t, filepath.Join(src, "c.txt"), "c")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	var done int64
	stub := func(childSrc, childDst string, policy ConflictPolicy, done *int64, report func(string), cancel func() bool) error {
		if err := copyPath(childSrc, childDst, policy, done, report, cancel); err != nil {
			return err
		}
		if filepath.Base(childSrc) == "a.txt" {
			return &warningError{msg: "備份刪除失敗（模擬）"}
		}
		return nil
	}
	copied, warnings, err := copyDirChildren(src, dst, PolicyOverwrite, &done, nil, nil, stub)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !isWarningError(joinWarnings(warnings)) {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(copied) != 3 {
		t.Fatalf("copied = %v", copied)
	}
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		if _, err := os.Lstat(filepath.Join(dst, name)); err != nil {
			t.Fatalf("child %s not copied after warning: %v", name, err)
		}
	}
	// A real error still aborts and is not downgraded to a warning.
	dst2 := filepath.Join(dir, "dst2")
	if err := os.MkdirAll(dst2, 0o755); err != nil {
		t.Fatal(err)
	}
	failStub := func(childSrc, childDst string, policy ConflictPolicy, done *int64, report func(string), cancel func() bool) error {
		if filepath.Base(childSrc) == "b.txt" {
			return os.ErrPermission
		}
		return copyPath(childSrc, childDst, policy, done, report, cancel)
	}
	_, _, err = copyDirChildren(src, dst2, PolicyOverwrite, &done, nil, nil, failStub)
	if err == nil || isWarningError(err) {
		t.Fatalf("real error mishandled: %v", err)
	}
}

func TestRollbackPlacedReportsResidual(t *testing.T) {
	dir := t.TempDir()
	tmp := filepath.Join(dir, "tmp")
	dst := filepath.Join(dir, "dst")
	writeTestFile(t, filepath.Join(dst, "a.txt"), "a")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	// Success path: placed child moves back, dst directory removed,
	// original error returned unwrapped by errRollbackFailed.
	orig := errors.New("boom")
	err := rollbackPlaced(tmp, dst, []string{"a.txt"}, orig)
	if err != orig {
		t.Fatalf("err = %v, want original", err)
	}
	if got := readTestFile(t, filepath.Join(tmp, "a.txt")); got != "a" {
		t.Fatalf("rolled back content = %q", got)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Fatal("dst directory left behind after rollback")
	}
	// Failure path: a placed child that cannot be moved back (here it
	// vanished, standing in for any rollback error) must surface as
	// errRollbackFailed naming the residual path.
	writeTestFile(t, filepath.Join(dst, "keep.txt"), "keep")
	err = rollbackPlaced(tmp, dst, []string{"gone.txt"}, orig)
	if !errors.Is(err, errRollbackFailed) {
		t.Fatalf("err = %v, want errRollbackFailed", err)
	}
	if !errors.Is(err, orig) {
		t.Fatalf("err = %v, want wrapping original", err)
	}
	if !strings.Contains(err.Error(), filepath.Join(dst, "gone.txt")) {
		t.Fatalf("err does not name residual path: %v", err)
	}
}

func TestIsLinkUnsupportedClassification(t *testing.T) {
	for _, err := range []error{syscall.EXDEV, syscall.EPERM, syscall.EOPNOTSUPP} {
		if !isLinkUnsupported(err) {
			t.Fatalf("%v should allow rename fallback", err)
		}
	}
	for _, err := range []error{syscall.ENOENT, syscall.ENAMETOOLONG, errors.New("other")} {
		if isLinkUnsupported(err) {
			t.Fatalf("%v must be reported, not fall back", err)
		}
	}
}

func TestCopyDirPolicyDoesNotMergeIntoExisting(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	writeTestFile(t, filepath.Join(src, "a.txt"), "a")
	dst := filepath.Join(dir, "dst")
	writeTestFile(t, filepath.Join(dst, "racer.txt"), "racer")
	var done int64
	// Skip: existing directory untouched, skip reported as warning.
	err := copyPath(src, dst, PolicySkip, &done, nil, nil)
	if !isWarningError(err) {
		t.Fatalf("skip err = %v, want warning", err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "a.txt")); !os.IsNotExist(err) {
		t.Fatal("skip merged into existing directory")
	}
	// Rename: lands under a fresh name, existing directory untouched.
	done = 0
	if err := copyPath(src, dst, PolicyRename, &done, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := readTestFile(t, filepath.Join(dir, "dst (2)", "a.txt")); got != "a" {
		t.Fatalf("renamed copy content = %q", got)
	}
	if _, err := os.Lstat(filepath.Join(dst, "a.txt")); !os.IsNotExist(err) {
		t.Fatal("rename merged into existing directory")
	}
	if got := readTestFile(t, filepath.Join(dst, "racer.txt")); got != "racer" {
		t.Fatalf("existing directory damaged: %q", got)
	}
}

func TestRollbackFailedNotMaskedAsTargetExists(t *testing.T) {
	dir := t.TempDir()
	tmp := filepath.Join(dir, "tmp")
	dst := filepath.Join(dir, "dst")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dst, "keep.txt"), "keep")
	// Original failure is a name conflict, but the rollback itself
	// fails: callers must see errRollbackFailed and must not mistake
	// it for a plain errTargetExists they may rename/skip around.
	err := rollbackPlaced(tmp, dst, []string{"gone.txt"}, errTargetExists)
	if !errors.Is(err, errRollbackFailed) {
		t.Fatalf("err = %v, want errRollbackFailed", err)
	}
	if errors.Is(err, errTargetExists) {
		t.Fatalf("err = %v, must not match errTargetExists", err)
	}
	if !strings.Contains(err.Error(), errTargetExists.Error()) {
		t.Fatalf("err should keep original message as text: %v", err)
	}
	if !strings.Contains(err.Error(), filepath.Join(dst, "gone.txt")) {
		t.Fatalf("err does not name residual path: %v", err)
	}
	// Nested rollback failures keep the same guarantee.
	err = rollbackPlaced(tmp, dst, []string{"gone.txt"}, err)
	if !errors.Is(err, errRollbackFailed) || errors.Is(err, errTargetExists) {
		t.Fatalf("nested err = %v", err)
	}
}

func TestCopyDirChildrenOwnership(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	writeTestFile(t, filepath.Join(src, "a.txt"), "a")
	writeTestFile(t, filepath.Join(src, "b.txt"), "b")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	var done int64
	// b.txt: another process creates the destination and our copy
	// fails. It must not be registered as copied, so rollback cleanup
	// leaves the other process's file alone.
	stub := func(childSrc, childDst string, policy ConflictPolicy, done *int64, report func(string), cancel func() bool) error {
		if filepath.Base(childSrc) == "b.txt" {
			writeTestFile(t, childDst, "racer")
			return os.ErrPermission
		}
		return copyPath(childSrc, childDst, policy, done, report, cancel)
	}
	copied, _, err := copyDirChildren(src, dst, PolicyOverwrite, &done, nil, nil, stub)
	if err == nil {
		t.Fatal("expected copy error")
	}
	if len(copied) != 1 || copied[0].path != filepath.Join(dst, "a.txt") {
		t.Fatalf("copied = %+v, want only a.txt", copied)
	}
	if residual := removeCopiedChildren(copied); len(residual) != 0 {
		t.Fatalf("residual = %v", residual)
	}
	if _, err := os.Lstat(filepath.Join(dst, "a.txt")); !os.IsNotExist(err) {
		t.Fatal("copied a.txt not removed by rollback")
	}
	if got := readTestFile(t, filepath.Join(dst, "b.txt")); got != "racer" {
		t.Fatalf("other process file damaged: %q", got)
	}

	// A same-name replacement after landing is not ours either: the
	// identity check must refuse to delete it and report it residual.
	writeTestFile(t, filepath.Join(dst, "c.txt"), "ours")
	child, err := snapshotCopiedChild(filepath.Join(dst, "c.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dst, "c.txt")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dst, "c.txt"), "theirs")
	residual := removeCopiedChildren([]copiedChild{child})
	if len(residual) != 1 || residual[0] != filepath.Join(dst, "c.txt") {
		t.Fatalf("residual = %v, want c.txt", residual)
	}
	if got := readTestFile(t, filepath.Join(dst, "c.txt")); got != "theirs" {
		t.Fatalf("replacement file damaged: %q", got)
	}

	// Extra files another process adds inside a copied directory are
	// kept; only the recorded nodes are removed.
	writeTestFile(t, filepath.Join(dst, "sub", "x.txt"), "x")
	child, err = snapshotCopiedChild(filepath.Join(dst, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dst, "sub", "extra.txt"), "extra")
	residual = removeCopiedChildren([]copiedChild{child})
	if _, err := os.Lstat(filepath.Join(dst, "sub", "x.txt")); !os.IsNotExist(err) {
		t.Fatal("copied x.txt not removed")
	}
	if got := readTestFile(t, filepath.Join(dst, "sub", "extra.txt")); got != "extra" {
		t.Fatalf("extra file damaged: %q", got)
	}
	if len(residual) != 1 || residual[0] != filepath.Join(dst, "sub") {
		t.Fatalf("residual = %v, want sub directory", residual)
	}
}

func TestRestoreTrashWarningIsSuccess(t *testing.T) {
	dir := t.TempDir()
	stored := filepath.Join(dir, "trash", "a.txt")
	writeTestFile(t, stored, "keep")
	records := []trashRecord{{Original: filepath.Join(dir, "a.txt"), Stored: stored}}
	// The item lands back but cleanup warns: the record must be
	// dropped as restored, with the warning still reported.
	stub := func(src, dst string, policy ConflictPolicy, done *int64, report func(string), cancel func() bool) error {
		if err := os.Rename(src, dst); err != nil {
			return err
		}
		return &warningError{msg: "暫存清理失敗（模擬）"}
	}
	remaining, errs := restoreTrashWith(records, stub)
	if len(remaining) != 0 {
		t.Fatalf("warning restore kept record for retry: %+v", remaining)
	}
	if len(errs) != 1 || !isWarningError(errs[0]) {
		t.Fatalf("errs = %v, want one warning", errs)
	}
	if got := readTestFile(t, filepath.Join(dir, "a.txt")); got != "keep" {
		t.Fatalf("restored content = %q", got)
	}
}

func TestMovedSourceCleanupKeepsNewFiles(t *testing.T) {
	dir := t.TempDir()
	// Directory moved, then another process adds a file to the source
	// directory before cleanup retries: the new file was never moved
	// and must survive; the residual source path is named in a warning.
	src := filepath.Join(dir, "src")
	writeTestFile(t, filepath.Join(src, "new.txt"), "new")
	srcInfo, err := os.Lstat(src)
	if err != nil {
		t.Fatal(err)
	}
	err = retryMovedSourceCleanup(src, srcInfo)
	if !isWarningError(err) {
		t.Fatalf("err = %v, want warning naming residual source", err)
	}
	if !strings.Contains(err.Error(), src) {
		t.Fatalf("err does not name residual path: %v", err)
	}
	if got := readTestFile(t, filepath.Join(src, "new.txt")); got != "new" {
		t.Fatalf("file added after move damaged: %q", got)
	}
	// An empty source directory is still cleaned up silently.
	empty := filepath.Join(dir, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	emptyInfo, err := os.Lstat(empty)
	if err != nil {
		t.Fatal(err)
	}
	if err := retryMovedSourceCleanup(empty, emptyInfo); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(empty); !os.IsNotExist(err) {
		t.Fatal("empty source directory not removed")
	}
	// A single read-only source file is still removed.
	ro := filepath.Join(dir, "ro.txt")
	writeTestFile(t, ro, "ro")
	if err := os.Chmod(ro, 0o444); err != nil {
		t.Fatal(err)
	}
	roInfo, err := os.Lstat(ro)
	if err != nil {
		t.Fatal(err)
	}
	if err := retryMovedSourceCleanup(ro, roInfo); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(ro); !os.IsNotExist(err) {
		t.Fatal("read-only source file not removed")
	}
}

func TestCleanupCopiedSourceKeepsFilesAddedDuringCopy(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	writeTestFile(t, filepath.Join(src, "a.txt"), "a")
	writeTestFile(t, filepath.Join(src, "sub", "b.txt"), "b")
	// Snapshot is taken before the cross-device copy starts; the copy
	// itself is simulated by doing nothing to src. While it runs,
	// another process adds a file that is never copied.
	nodes, err := snapshotSourceTree(src)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(src, "sub", "new.txt"), "new")
	err = cleanupCopiedSource(src, nodes)
	if !isWarningError(err) {
		t.Fatalf("err = %v, want warning naming residual source", err)
	}
	if !strings.Contains(err.Error(), src) {
		t.Fatalf("err does not name residual path: %v", err)
	}
	if got := readTestFile(t, filepath.Join(src, "sub", "new.txt")); got != "new" {
		t.Fatalf("file added during copy damaged: %q", got)
	}
	// Nodes confirmed copied are gone; only the chain holding the
	// new file remains.
	for _, gone := range []string{filepath.Join(src, "a.txt"), filepath.Join(src, "sub", "b.txt")} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Fatalf("copied node not removed: %s", gone)
		}
	}
}

func TestCleanupCopiedSourceKeepsChangedFileAndRemovesCleanTree(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	writeTestFile(t, filepath.Join(src, "a.txt"), "a")
	nodes, err := snapshotSourceTree(src)
	if err != nil {
		t.Fatal(err)
	}
	// The file changes while copying, so the copy may not hold the
	// current content; the source must be kept with a warning.
	writeTestFile(t, filepath.Join(src, "a.txt"), "changed-and-longer")
	if err := cleanupCopiedSource(src, nodes); !isWarningError(err) {
		t.Fatalf("err = %v, want warning for changed source file", err)
	}
	if got := readTestFile(t, filepath.Join(src, "a.txt")); got != "changed-and-longer" {
		t.Fatalf("changed source file damaged: %q", got)
	}
	// An unchanged tree is removed completely and silently,
	// including a read-only file.
	clean := filepath.Join(dir, "clean")
	writeTestFile(t, filepath.Join(clean, "sub", "ro.txt"), "ro")
	if err := os.Chmod(filepath.Join(clean, "sub", "ro.txt"), 0o444); err != nil {
		t.Fatal(err)
	}
	nodes, err = snapshotSourceTree(clean)
	if err != nil {
		t.Fatal(err)
	}
	if err := cleanupCopiedSource(clean, nodes); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(clean); !os.IsNotExist(err) {
		t.Fatal("unchanged source tree not removed")
	}
}

func TestCopyRollbackKeepsFilesAddedDuringCopy(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	writeTestFile(t, filepath.Join(src, "sub", "x.txt"), "x")
	writeTestFile(t, filepath.Join(src, "plain.txt"), "plain")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	var done int64
	// While sub is being copied, another process adds extra.txt
	// inside the destination directory. A post-copy snapshot would
	// claim it as ours; rollback must keep the whole sub tree and
	// report it residual instead of deleting the other file.
	stub := func(childSrc, childDst string, policy ConflictPolicy, done *int64, report func(string), cancel func() bool) error {
		if err := copyPath(childSrc, childDst, policy, done, report, cancel); err != nil {
			return err
		}
		if filepath.Base(childSrc) == "sub" {
			writeTestFile(t, filepath.Join(childDst, "extra.txt"), "extra")
		}
		return nil
	}
	copied, _, err := copyDirChildren(src, dst, PolicyOverwrite, &done, nil, nil, stub)
	if err != nil {
		t.Fatal(err)
	}
	residual := removeCopiedChildren(copied)
	if got := readTestFile(t, filepath.Join(dst, "sub", "extra.txt")); got != "extra" {
		t.Fatalf("file added during copy damaged: %q", got)
	}
	if got := readTestFile(t, filepath.Join(dst, "sub", "x.txt")); got != "x" {
		t.Fatalf("unverified tree should be kept whole, x.txt = %q", got)
	}
	found := false
	for _, r := range residual {
		if r == filepath.Join(dst, "sub") {
			found = true
		}
	}
	if !found {
		t.Fatalf("residual = %v, want sub directory named", residual)
	}
	// The plain file child was verifiably ours and is rolled back.
	if _, err := os.Lstat(filepath.Join(dst, "plain.txt")); !os.IsNotExist(err) {
		t.Fatal("verified plain.txt not removed by rollback")
	}
}
