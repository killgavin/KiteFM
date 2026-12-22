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

	// Wide render shows three columns; 80 shows two; 50 shows one.
	frame := w.render(120, 24)
	for _, want := range []string{"登記專案", "樹狀圖", "目錄", "Alpha", "Ghost"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("120 render missing %q:\n%s", want, frame)
		}
	}
	if f := w.render(80, 24); !strings.Contains(f, "登記專案") || strings.Contains(f, "樹狀圖") {
		t.Fatalf("80 render should be left+main(right):\n%s", f)
	}
	if f := w.render(50, 24); strings.Contains(f, "樹狀圖") || strings.Contains(f, "目錄") {
		t.Fatalf("50 render should be single column:\n%s", f)
	}

	// Left: typing filters; Enter on missing does not jump.
	for _, r := range "ghost" {
		w.handleKey(runeKey(r))
	}
	if action, _, _ := w.handleKey(Key{Type: KeyEnter}); action != wsNone {
		t.Fatal("Enter on missing project must not jump")
	}
	w.handleKey(Key{Type: KeyRune, Rune: 'u', Ctrl: true})
	// Right arrow starts browsing Alpha as tree root, focus tree.
	action, _, _ := w.handleKey(Key{Type: KeyRight})
	if action != wsNone || w.root != proj || w.focus != paneTree {
		t.Fatalf("browse start wrong: root=%s focus=%v", w.root, w.focus)
	}
	// Tree: expand root children visible; move to inner, right pane syncs.
	nodes := w.nodes()
	if len(nodes) != 2 { // Alpha + inner (expanded root)
		t.Fatalf("nodes wrong: %+v", nodes)
	}
	w.handleKey(Key{Type: KeyDown})
	if w.browsePath != inner {
		t.Fatalf("tree cursor path wrong: %s", w.browsePath)
	}
	// g jumps to tree cursor.
	if action, _, jump := w.handleKey(runeKey('g')); action != wsJumpPath || jump != inner {
		t.Fatalf("g wrong: %v %s", action, jump)
	}
	// Tab to right pane; a registers cursor target (empty dir -> browsePath).
	w.handleKey(Key{Type: KeyTab})
	if w.focus != paneRight {
		t.Fatalf("tab focus wrong: %v", w.focus)
	}
	w.handleKey(runeKey('a'))
	if !w.naming || w.namePath != inner {
		t.Fatalf("naming wrong: %v %s", w.naming, w.namePath)
	}
	if action, _, _ := w.handleKey(Key{Type: KeyEnter}); action != wsRegister || string(w.name) != "inner" {
		t.Fatalf("register wrong: %v %q", action, string(w.name))
	}
	// Backspace lifts above root eventually to parent of Alpha.
	w.handleKey(Key{Type: KeyBackspace}) // inner -> Alpha
	if w.browsePath != proj {
		t.Fatalf("parent wrong: %s", w.browsePath)
	}
	w.handleKey(Key{Type: KeyBackspace}) // Alpha -> root (lift)
	if w.browsePath != root || w.root != root {
		t.Fatalf("lift root wrong: browse=%s root=%s", w.browsePath, w.root)
	}
	// Right pane lists hidden folders too.
	found := false
	for _, e := range w.rightEntries() {
		if e == ".hidden" {
			found = true
		}
	}
	if !found {
		t.Fatal("hidden folder missing in right pane")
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
	w := newWorkspace(nil, "", true, root, false)
	w.handleKey(runeKey('a')) // register Alpha, name prefilled, cursor at end
	if !w.naming || string(w.name) != "Alpha" || w.nameCur != 5 {
		t.Fatalf("naming start wrong: %q cur=%d", string(w.name), w.nameCur)
	}
	// Move left twice, insert X in the middle: AlpXha
	w.handleKey(Key{Type: KeyLeft})
	w.handleKey(Key{Type: KeyLeft})
	w.handleKey(runeKey('X'))
	if string(w.name) != "AlpXha" || w.nameCur != 4 {
		t.Fatalf("insert wrong: %q cur=%d", string(w.name), w.nameCur)
	}
	// Delete removes char at cursor (h), Backspace removes X.
	w.handleKey(Key{Type: KeyDelete})
	w.handleKey(Key{Type: KeyBackspace})
	if string(w.name) != "Alpa" {
		t.Fatalf("delete wrong: %q", string(w.name))
	}
	// Home + insert prefix, End + append.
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
	// P1-01: tree End resets stale right cursor/filter.
	w := newWorkspace(nil, "", true, root, false)
	w.rightCur = 2
	w.rightQuery = []rune("a")
	w.focus = paneTree
	w.handleKey(Key{Type: KeyEnd})
	if w.rightCur != 0 || len(w.rightQuery) != 0 || w.rightFilt {
		t.Fatalf("tree End did not sync right pane: cur=%d q=%q", w.rightCur, string(w.rightQuery))
	}
	// Filter no-match: a/g must not fall back to current directory.
	w2 := newWorkspace(nil, "", true, root, false)
	w2.handleKey(runeKey('/'))
	for _, r := range "zzz" {
		w2.handleKey(runeKey(r))
	}
	w2.handleKey(Key{Type: KeyEnter}) // finish filter editing, keep results
	if w2.rightFilt || len(w2.rightQuery) == 0 {
		t.Fatal("filter Enter should keep query, exit editing")
	}
	if action, _, _ := w2.handleKey(runeKey('g')); action != wsNone {
		t.Fatal("g with filter no-match must not jump")
	}
	w2.handleKey(runeKey('a'))
	if w2.naming {
		t.Fatal("a with filter no-match must not start naming")
	}
	// P2-02: filter match then a works on selection.
	w2.handleKey(Key{Type: KeyEscape}) // clear filter
	w2.handleKey(runeKey('/'))
	for _, r := range "a2" {
		w2.handleKey(runeKey(r))
	}
	w2.handleKey(Key{Type: KeyEnter})
	w2.handleKey(runeKey('a'))
	if !w2.naming || w2.namePath != filepath.Join(root, "a2") {
		t.Fatalf("a after filter wrong: %v %s", w2.naming, w2.namePath)
	}
	w2.handleKey(Key{Type: KeyEscape})
	// P1-03: g validates deleted target and CR/LF.
	w3 := newWorkspace(nil, "", true, root, false)
	w3.browsePath = filepath.Join(root, "gone")
	w3.focus = paneTree
	if action, _, _ := w3.handleKey(runeKey('g')); action != wsNone || !strings.Contains(w3.message, "不存在") {
		t.Fatalf("g deleted should stay with message: %v %q", action, w3.message)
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
	// selected was A; cursor must still point at A after refresh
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
	// P2-04: goParent locates origin dir in right pane; ← collapses root first.
	w6 := newWorkspace(nil, "", true, root, false)
	w6.enterPath(filepath.Join(root, "a3"))
	w6.goParent()
	if w6.browsePath != root || w6.rightEntries()[w6.rightCur] != "a3" {
		t.Fatalf("goParent locate wrong: %s cur=%d", w6.browsePath, w6.rightCur)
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
	// P2-03: tiny render stays in bounds; target line shown.
	tiny := newWorkspace(nil, "", true, root, false).render(10, 3)
	for _, line := range strings.Split(tiny, "\r\n") {
		if stringWidth(line) > 12 { // includes escape prefix on first line
			t.Fatalf("tiny render line too wide: %q", line)
		}
	}
	if f := newWorkspace(nil, "", true, root, false).render(120, 24); !strings.Contains(f, "目標：") {
		t.Fatal("target line missing")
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
	// R2-P1-01: select C, collapse, external delete B/C, re-expand:
	// right selection must relocate visibly to A before any a/g.
	w := newWorkspace(nil, "", true, root, false)
	w.rightCur = 2 // C
	w.focus = paneTree
	w.handleKey(Key{Type: KeyLeft}) // collapse root
	for _, d := range []string{"B", "C"} {
		if err := os.RemoveAll(filepath.Join(root, d)); err != nil {
			t.Fatal(err)
		}
	}
	w.handleKey(Key{Type: KeyRight}) // re-expand, refresh list
	if w.rightCur != 0 || w.rightEntries()[w.rightCur] != "A" {
		t.Fatalf("refresh relocate wrong: cur=%d entries=%v", w.rightCur, w.rightEntries())
	}
	if target, ok := w.rightTarget(); !ok || target != filepath.Join(root, "A") {
		t.Fatalf("target after refresh wrong: %s %v", target, ok)
	}
	// Invalid cursor refuses g instead of silently clamping to another entry.
	w.focus = paneRight
	w.rightCur = 5
	if action, _, _ := w.handleKey(runeKey('g')); action != wsNone || w.rightCur != 5 {
		t.Fatalf("g with invalid cursor must refuse without clamp: %v cur=%d", action, w.rightCur)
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
	w2.focus = paneTree
	w2.moveTreeTo(aPath)
	w2.handleKey(Key{Type: KeyRight})
	if w2.readErr[aPath] != nil {
		t.Fatal("explicit expand should retry failed node")
	}
	if nodes := w2.nodes(); nodes[w2.treeCur].path != w2.browsePath {
		t.Fatalf("tree cursor desync after retry: %s vs %s", nodes[w2.treeCur].path, w2.browsePath)
	}
	// childrenFresh failure drops stale cache; first-read failure is not empty.
	gone := filepath.Join(root, "gone")
	w2.cache[gone] = []string{"stale"}
	if _, err := w2.childrenFresh(gone); err == nil {
		t.Fatal("childrenFresh on missing dir should fail")
	}
	if _, cached := w2.cache[gone]; cached {
		t.Fatal("failed fresh read must drop stale cache")
	}
	w3 := newWorkspace(nil, "", true, root, false)
	w3.browsePath = filepath.Join(root, "never-read")
	if _, ok := w3.rightTarget(); ok {
		t.Fatal("first-read failure must not be judged empty directory")
	}
	// enterPath failure keeps browsePath consistent.
	w3.browsePath = root
	w3.enterPath(gone)
	if w3.browsePath != root {
		t.Fatalf("failed enterPath changed browsePath: %s", w3.browsePath)
	}
	// R2-P2-01: filter editing hint with empty query.
	w4 := newWorkspace(nil, "", true, root, false)
	w4.handleKey(runeKey('/'))
	if f := w4.render(120, 24); !strings.Contains(f, "輸入篩選") || !strings.Contains(f, "Enter 完成") {
		t.Fatal("filter editing hint missing")
	}
	// R2-P2-02: long CJK name cursor visible at 20/50 cols, Home/End/middle.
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
					if stringWidth(line) > width+2 { // escape prefix allowance
						t.Fatalf("naming line too wide width=%d: %q", width, line)
					}
				}
			}
			if !found {
				t.Fatal("naming line missing")
			}
		}
	}
	// R2-P2-03: stale message cleared on selection change; empty states.
	w6 := newWorkspace(nil, "", true, root, false)
	w6.message = "已登記"
	w6.handleKey(Key{Type: KeyDown})
	if w6.message != "" {
		t.Fatal("selection change should clear stale message")
	}
	if f := w6.render(120, 24); !strings.Contains(f, "目標：") {
		t.Fatal("target line should return after message cleared")
	}
	w6.rightQuery = []rune("zzz")
	if row := w6.rightColumn().rows[0]; !strings.Contains(row, "篩選無結果") {
		t.Fatalf("filter-empty row wrong: %s", row)
	}
	w6.rightQuery = nil
	w6.readErr[root] = os.ErrPermission
	delete(w6.cache, root)
	if row := w6.rightColumn().rows[0]; !strings.Contains(row, "無法讀取") {
		t.Fatalf("read-failure row wrong: %s", row)
	}
	empty := t.TempDir()
	w7 := newWorkspace(nil, "", true, empty, false)
	if row := w7.rightColumn().rows[0]; !strings.Contains(row, "沒有子資料夾") {
		t.Fatalf("true-empty row wrong: %s", row)
	}
	// R2-P2-04: drive-letter case-insensitive locate at virtual root.
	if i := locateRightEntry([]string{`C:\`, `D:\`}, "", `d:\`); i != 1 {
		t.Fatalf("drive locate case wrong: %d", i)
	}
	if i := locateRightEntry([]string{"a1", "a2"}, root, filepath.Join(root, "a2")); i != 1 {
		t.Fatalf("origin locate wrong: %d", i)
	}
}

func TestStaleMessageClearedOnFilterCancelAndTreeEnter(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := newWorkspace(nil, "", true, root, false)
	w.message = "舊錯誤"
	w.rightFilt = true
	w.rightQuery = []rune("sub")
	w.handleKey(Key{Type: KeyEscape})
	if w.message != "" {
		t.Fatalf("filter cancel kept stale message %q", w.message)
	}
	w.message = "舊錯誤"
	w.focus = paneTree
	w.handleKey(Key{Type: KeyEnter})
	if w.message != "" || w.focus != paneRight {
		t.Fatalf("tree enter kept stale message %q focus=%v", w.message, w.focus)
	}
}
