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
	for _, want := range []string{"登記專案", "樹狀圖", "目錄", "Alpha", "Ghost", "[不存在]"} {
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
