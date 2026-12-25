package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runeKey(r rune) Key { return Key{Type: KeyRune, Rune: r} }

func TestWorkspaceThreePaneFlow(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "Alpha")
	inner := filepath.Join(proj, "inner")
	other := filepath.Join(root, "Beta")
	for _, d := range []string{inner, other, filepath.Join(root, ".hidden")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	projects := []Project{{Name: "Alpha", Path: proj}, {Name: "Ghost", Path: filepath.Join(root, "gone")}}
	w := newWorkspace(projects, "", false, root, false)

	// Default: tree root/cursor at cwd (browseStart), focus left,
	// preview shows cwd's subfolders.
	if w.root != root || w.browsePath != root || w.treeCur != 0 || w.focus != paneLeft {
		t.Fatalf("default position wrong: root=%s browse=%s cur=%d focus=%v", w.root, w.browsePath, w.treeCur, w.focus)
	}
	// Wide render shows three columns; 80 left+tree (no preview); 50 one.
	frame := w.render(120, 24)
	for _, want := range []string{"登記專案", "樹狀圖", "目錄預覽", "Alpha", "Ghost", ".hidden"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("120 render missing %q:\n%s", want, frame)
		}
	}
	if f := w.render(80, 24); !strings.Contains(f, "登記專案") || !strings.Contains(f, "樹狀圖") || strings.Contains(f, "目錄預覽") {
		t.Fatalf("80 render should be left+tree:\n%s", f)
	}
	if f := w.render(50, 24); strings.Contains(f, "樹狀圖") || strings.Contains(f, "目錄預覽") {
		t.Fatalf("50 render should be single column (left):\n%s", f)
	}
	w.focus = paneTree
	if f := w.render(50, 24); !strings.Contains(f, "樹狀圖") || strings.Contains(f, "登記專案") {
		t.Fatalf("50 render tree focus should show tree only:\n%s", f)
	}
	w.focus = paneLeft
	// Preview column has no cursor/focus.
	if col := w.previewColumn(); col.cursor != -1 || col.focus || col.title != "目錄預覽" {
		t.Fatalf("preview must be display-only: %+v", col)
	}
	// Tab toggles left<->tree only, never preview; Shift+Tab same.
	for i, want := range []pane{paneTree, paneLeft, paneTree, paneLeft} {
		key := Key{Type: KeyTab, Shift: i%2 == 1}
		w.handleKey(key)
		if w.focus != want {
			t.Fatalf("tab %d focus=%v want %v", i, w.focus, want)
		}
	}

	// Left: typing filters; Enter on missing does not jump.
	for _, r := range "ghost" {
		w.handleKey(runeKey(r))
	}
	if action, _, _ := w.handleKey(Key{Type: KeyEnter}); action != wsNone {
		t.Fatal("Enter on missing project must not jump")
	}
	w.handleKey(Key{Type: KeyRune, Rune: 'u', Ctrl: true})
	// Right arrow starts browsing Alpha as tree root, focus tree, cursor root.
	action, _, _ := w.handleKey(Key{Type: KeyRight})
	if action != wsNone || w.root != proj || w.browsePath != proj || w.treeCur != 0 || w.focus != paneTree {
		t.Fatalf("browse start wrong: root=%s browse=%s cur=%d focus=%v", w.root, w.browsePath, w.treeCur, w.focus)
	}
	nodes := w.nodes()
	if len(nodes) != 2 { // Alpha + inner (expanded root)
		t.Fatalf("nodes wrong: %+v", nodes)
	}
	w.handleKey(Key{Type: KeyDown})
	if w.browsePath != inner {
		t.Fatalf("tree cursor path wrong: %s", w.browsePath)
	}
	// g and Enter both jump to tree cursor.
	if action, _, jump := w.handleKey(runeKey('g')); action != wsJumpPath || jump != inner {
		t.Fatalf("g wrong: %v %s", action, jump)
	}
	if action, _, jump := w.handleKey(Key{Type: KeyEnter}); action != wsJumpPath || jump != inner {
		t.Fatalf("tree Enter should jump like g: %v %s", action, jump)
	}
	// a registers tree cursor.
	w.handleKey(runeKey('a'))
	if !w.naming || w.namePath != inner {
		t.Fatalf("naming wrong: %v %s", w.naming, w.namePath)
	}
	if action, _, _ := w.handleKey(Key{Type: KeyEnter}); action != wsRegister || string(w.name) != "inner" {
		t.Fatalf("register wrong: %v %q", action, string(w.name))
	}
	// Backspace lifts above root eventually to parent of Alpha; tree
	// cursor locates parent and preview lists its children incl. origin.
	w.handleKey(Key{Type: KeyBackspace}) // inner -> Alpha
	if w.browsePath != proj {
		t.Fatalf("parent wrong: %s", w.browsePath)
	}
	w.handleKey(Key{Type: KeyBackspace}) // Alpha -> root (lift)
	if w.browsePath != root || w.root != root {
		t.Fatalf("lift root wrong: browse=%s root=%s", w.browsePath, w.root)
	}
	if nodes := w.nodes(); nodes[w.treeCur].path != root {
		t.Fatalf("tree cursor should locate parent after lift: %s", nodes[w.treeCur].path)
	}
	found := false
	for _, e := range w.previewEntries() {
		if e == ".hidden" {
			found = true
		}
	}
	if !found {
		t.Fatal("hidden folder missing in preview")
	}
	// Esc cancels.
	if action, _, _ := w.handleKey(Key{Type: KeyEscape}); action != wsCancel {
		t.Fatal("Esc should cancel")
	}
	// Left Enter jumps existing project.
	w2 := newWorkspace(projects, "alpha", false, root, false)
	action, selected, _ := w2.handleKey(Key{Type: KeyEnter})
	if action != wsJumpProject || selected == nil || selected.Path != proj {
		t.Fatalf("left Enter wrong: %v %+v", action, selected)
	}
	// browse: focus tree, cursor at cwd.
	w3 := newWorkspace(projects, "", true, proj, false)
	if w3.focus != paneTree || w3.root != proj || w3.browsePath != proj || w3.treeCur != 0 {
		t.Fatalf("browse start wrong: focus=%v root=%s browse=%s cur=%d", w3.focus, w3.root, w3.browsePath, w3.treeCur)
	}
	if entries := w3.previewEntries(); len(entries) != 1 || entries[0] != "inner" {
		t.Fatalf("browse preview wrong: %v", entries)
	}
	// Empty registry hint.
	if f := newWorkspace(nil, "", false, root, false).render(120, 24); !strings.Contains(f, "尚無登記專案") {
		t.Fatalf("empty hint missing:\n%s", f)
	}
}

func TestNamingCursorEditing(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "Alpha")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	w := newWorkspace(nil, "", true, target, false)
	w.handleKey(runeKey('a')) // register tree cursor (Alpha), cursor at end
	if !w.naming || string(w.name) != "Alpha" || w.nameCur != 5 {
		t.Fatalf("naming start wrong: %q cur=%d", string(w.name), w.nameCur)
	}
	w.handleKey(Key{Type: KeyLeft})
	w.handleKey(Key{Type: KeyLeft})
	w.handleKey(runeKey('X'))
	if string(w.name) != "AlpXha" || w.nameCur != 4 {
		t.Fatalf("insert wrong: %q cur=%d", string(w.name), w.nameCur)
	}
	w.handleKey(Key{Type: KeyDelete})
	w.handleKey(Key{Type: KeyBackspace})
	if string(w.name) != "Alpa" {
		t.Fatalf("delete wrong: %q", string(w.name))
	}
	w.handleKey(Key{Type: KeyHome})
	w.handleKey(runeKey('>'))
	w.handleKey(Key{Type: KeyEnd})
	w.handleKey(runeKey('<'))
	if string(w.name) != ">Alpa<" {
		t.Fatalf("home/end wrong: %q", string(w.name))
	}
	if frame := w.render(120, 24); !strings.Contains(frame, "▏") {
		t.Fatal("cursor marker missing in render")
	}
}

func TestReviewRound1Fixes(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"a1", "a2", "a3", filepath.Join("solo", "only")} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Tree End syncs browsePath to last node; preview follows.
	w := newWorkspace(nil, "", true, root, false)
	w.handleKey(Key{Type: KeyEnd})
	if nodes := w.nodes(); w.browsePath != nodes[len(nodes)-1].path {
		t.Fatalf("tree End desync: browse=%s", w.browsePath)
	}
	// a/g/Enter target is tree cursor even when preview is empty.
	w2 := newWorkspace(nil, "", true, filepath.Join(root, "a2"), false)
	if len(w2.previewEntries()) != 0 {
		t.Fatal("a2 should preview empty")
	}
	w2.handleKey(runeKey('a'))
	if !w2.naming || w2.namePath != filepath.Join(root, "a2") {
		t.Fatalf("a target wrong: %v %s", w2.naming, w2.namePath)
	}
	w2.handleKey(Key{Type: KeyEscape})
	if action, _, jump := w2.handleKey(Key{Type: KeyEnter}); action != wsJumpPath || jump != filepath.Join(root, "a2") {
		t.Fatalf("Enter target wrong: %v %s", action, jump)
	}
	// P1-03: g/Enter validate deleted target, virtual root, CR/LF.
	w3 := newWorkspace(nil, "", true, root, false)
	w3.browsePath = filepath.Join(root, "gone")
	if action, _, _ := w3.handleKey(runeKey('g')); action != wsNone || !strings.Contains(w3.message, "不存在") {
		t.Fatalf("g deleted should stay with message: %v %q", action, w3.message)
	}
	if action, _, _ := w3.handleKey(Key{Type: KeyEnter}); action != wsNone {
		t.Fatal("Enter deleted should not jump")
	}
	w3.browsePath = ""
	if action, _, _ := w3.handleKey(Key{Type: KeyEnter}); action != wsNone || !strings.Contains(w3.message, "磁碟機") {
		t.Fatalf("Enter at virtual root should be blocked: %v %q", action, w3.message)
	}
	w3.handleKey(runeKey('a'))
	if w3.naming {
		t.Fatal("a at virtual root must not start naming")
	}
	if err := validateJumpPath(root + "/bad\nname"); err == nil {
		t.Fatal("validateJumpPath must reject CR/LF")
	}
	if err := validateJumpPath("relative/path"); err == nil {
		t.Fatal("validateJumpPath must reject relative path")
	}
	// P1-04: refresh relocates / clamps left cursor.
	projects := []Project{{Name: "A", Path: root}, {Name: "B", Path: root}, {Name: "C", Path: root}}
	w4 := newWorkspace(projects, "", false, root, false)
	w4.leftCur = 2
	w4.refreshProjects(projects[:1])
	if w4.leftCur != 0 {
		t.Fatalf("refresh clamp wrong: %d", w4.leftCur)
	}
	w4.refreshProjects([]Project{{Name: "C", Path: root}, {Name: "A", Path: root}})
	if got := w4.filteredProjects()[w4.leftCur].Name; got != "A" {
		t.Fatalf("refresh relocate wrong: pointing at %s", got)
	}
	// P1-06: sanitize dynamic display text.
	w5 := newWorkspace(nil, "", true, root, false)
	w5.message = "bad\x1b[31mred"
	w5.browsePath = root + "/x\x1by"
	frame := w5.render(120, 24)
	if strings.Contains(frame, "\x1b[31m") || strings.Contains(frame, "x\x1by") {
		t.Fatal("render leaked raw control characters")
	}
	// goParent: tree cursor locates parent, preview includes origin;
	// ← collapses root first.
	w6 := newWorkspace(nil, "", true, root, false)
	w6.moveTreeTo(filepath.Join(root, "a3"))
	w6.goParent()
	if w6.browsePath != root || w6.nodes()[w6.treeCur].path != root {
		t.Fatalf("goParent locate wrong: %s cur=%d", w6.browsePath, w6.treeCur)
	}
	found := false
	for _, e := range w6.previewEntries() {
		if e == "a3" {
			found = true
		}
	}
	if !found {
		t.Fatal("preview after goParent should include origin dir")
	}
	w7 := newWorkspace(nil, "", false, root, false)
	w7.focus = paneTree
	w7.handleKey(Key{Type: KeyLeft}) // collapse root, stay
	if w7.expanded[root] || w7.browsePath != root {
		t.Fatal("left should collapse expanded root before lifting")
	}
	// P2-06: path boundary.
	if withinDir("/tmp/proj", "/tmp/proj2") {
		t.Fatal("withinDir prefix boundary wrong")
	}
	if !withinDir("/tmp/proj", "/tmp/proj/sub") || !withinDir("/tmp/proj", "/tmp/proj") {
		t.Fatal("withinDir should accept self and children")
	}
	// P2-03: tiny render stays in bounds; target line shown in tree focus.
	tiny := newWorkspace(nil, "", true, root, false).render(10, 3)
	for _, line := range strings.Split(tiny, "\r\n") {
		if stringWidth(line) > 12 {
			t.Fatalf("tiny render line too wide: %q", line)
		}
	}
	if f := newWorkspace(nil, "", true, root, false).render(120, 24); !strings.Contains(f, "目標："+root) {
		t.Fatal("target line missing/wrong")
	}
	// P2-01: failed read not cached as empty.
	w8 := newWorkspace(nil, "", true, root, false)
	gone := filepath.Join(root, "nope")
	_ = w8.children(gone)
	if _, cached := w8.cache[gone]; cached {
		t.Fatal("failed read must not be cached")
	}
	if err := os.MkdirAll(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := w8.childrenFresh(gone); err != nil {
		t.Fatalf("retry after failure should succeed: %v", err)
	}
}

func TestReviewRound2Fixes(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"A", "B", "C", filepath.Join("A", "x")} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Refresh: collapse, external delete B/C, re-expand. Tree cursor
	// stays on root (browsePath), preview shows only A, a/g target root.
	w := newWorkspace(nil, "", true, root, false)
	w.handleKey(Key{Type: KeyLeft}) // collapse root
	for _, d := range []string{"B", "C"} {
		if err := os.RemoveAll(filepath.Join(root, d)); err != nil {
			t.Fatal(err)
		}
	}
	w.handleKey(Key{Type: KeyRight}) // re-expand, refresh list
	if w.browsePath != root || w.nodes()[w.treeCur].path != root {
		t.Fatalf("refresh desync: browse=%s cur=%d", w.browsePath, w.treeCur)
	}
	if entries := w.previewEntries(); len(entries) != 1 || entries[0] != "A" {
		t.Fatalf("preview after refresh wrong: %v", entries)
	}
	if target, ok := w.currentTarget(); !ok || target != root {
		t.Fatalf("target after refresh wrong: %s %v", target, ok)
	}
	// R2-P1-02: failed node not implicitly retried by nodes/render.
	w2 := newWorkspace(nil, "", true, root, false)
	aPath := filepath.Join(root, "A")
	w2.expanded[aPath] = true
	w2.readErr[aPath] = os.ErrPermission
	delete(w2.cache, aPath)
	for _, n := range w2.nodes() {
		if n.path == filepath.Join(aPath, "x") {
			t.Fatal("failed node must not be retried implicitly")
		}
	}
	_ = w2.render(120, 24)
	if w2.readErr[aPath] == nil {
		t.Fatal("render must not clear read error via implicit retry")
	}
	// Explicit expand retries and relocates tree cursor to browsePath.
	w2.moveTreeTo(aPath)
	w2.handleKey(Key{Type: KeyRight})
	if w2.readErr[aPath] != nil {
		t.Fatal("explicit expand should retry failed node")
	}
	if nodes := w2.nodes(); nodes[w2.treeCur].path != w2.browsePath {
		t.Fatalf("tree cursor desync after retry: %s vs %s", nodes[w2.treeCur].path, w2.browsePath)
	}
	// childrenFresh failure drops stale cache.
	gone := filepath.Join(root, "gone")
	w2.cache[gone] = []string{"stale"}
	if _, err := w2.childrenFresh(gone); err == nil {
		t.Fatal("childrenFresh on missing dir should fail")
	}
	if _, cached := w2.cache[gone]; cached {
		t.Fatal("failed fresh read must drop stale cache")
	}
	// Preview read-failure vs true-empty rows.
	w6 := newWorkspace(nil, "", true, root, false)
	w6.readErr[root] = os.ErrPermission
	delete(w6.cache, root)
	if row := w6.previewColumn().rows[0]; !strings.Contains(row, "無法讀取") {
		t.Fatalf("read-failure row wrong: %s", row)
	}
	empty := t.TempDir()
	w7 := newWorkspace(nil, "", true, empty, false)
	if row := w7.previewColumn().rows[0]; !strings.Contains(row, "沒有子資料夾") {
		t.Fatalf("true-empty row wrong: %s", row)
	}
	// Long CJK name cursor visible at 20/50 cols, Home/End/middle.
	for _, width := range []int{20, 50} {
		for _, cur := range []int{0, 10, 20} {
			w5 := newWorkspace(nil, "", true, root, false)
			w5.naming = true
			w5.name = []rune(strings.Repeat("中", 20))
			w5.nameCur = cur
			w5.namePath = root
			frame := w5.render(width, 10)
			found := false
			for _, line := range strings.Split(frame, "\r\n") {
				if strings.Contains(line, "登記名稱") {
					found = true
					if !strings.Contains(line, "▏") {
						t.Fatalf("cursor not visible width=%d cur=%d: %q", width, cur, line)
					}
					if stringWidth(line) > width+2 {
						t.Fatalf("naming line too wide width=%d: %q", width, line)
					}
				}
			}
			if !found {
				t.Fatal("naming line missing")
			}
		}
	}
	// Stale message cleared on selection change; target line returns.
	w8 := newWorkspace(nil, "", true, root, false)
	w8.message = "已登記"
	w8.handleKey(Key{Type: KeyDown})
	if w8.message != "" {
		t.Fatal("selection change should clear stale message")
	}
	if f := w8.render(120, 24); !strings.Contains(f, "目標：") {
		t.Fatal("target line should return after message cleared")
	}
}

func TestStaleMessageClearedOnTabAndTreeMove(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := newWorkspace(nil, "", false, root, false)
	w.message = "舊錯誤"
	w.handleKey(Key{Type: KeyTab})
	if w.message != "" || w.focus != paneTree {
		t.Fatalf("tab kept stale message %q focus=%v", w.message, w.focus)
	}
	w.message = "舊錯誤"
	w.handleKey(Key{Type: KeyDown})
	if w.message != "" || w.browsePath != filepath.Join(root, "sub") {
		t.Fatalf("tree move kept stale message %q browse=%s", w.message, w.browsePath)
	}
}
