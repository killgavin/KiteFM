package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// workspace is the single screen: left registered projects (fast jump),
// middle folder tree (the only browsing cursor, starting at the shell
// cwd), right a read-only preview of the tree cursor's subfolders so the
// user can confirm the selection without operating there (2026-12-26).
// One model, rendered as three/two/one columns by terminal width;
// resizing never resets state.
type pane int

const (
	paneLeft pane = iota
	paneTree
)

type treeNode struct {
	path  string
	depth int
}

type workspace struct {
	projects []Project
	query    []rune
	leftCur  int

	root       string // tree root; "" is the Windows drive list
	browsePath string // tree cursor path; preview lists its children
	expanded   map[string]bool
	cache      map[string][]string
	readErr    map[string]error
	treeCur    int

	focus    pane // paneLeft or paneTree; preview never takes focus
	naming   bool
	name     []rune
	nameCur  int
	namePath string
	message  string
	color    bool
}

func newWorkspace(projects []Project, initialQuery string, startBrowse bool, browseStart string, color bool) *workspace {
	w := &workspace{
		projects: projects,
		query:    []rune(initialQuery),
		expanded: map[string]bool{},
		cache:    map[string][]string{},
		readErr:  map[string]error{},
		focus:    paneLeft,
		color:    color,
	}
	// Tree root and cursor start at the shell cwd (browseStart), so the
	// preview immediately shows the current folder's contents.
	w.setRoot(browseStart)
	if startBrowse {
		w.focus = paneTree
	}
	return w
}

func (w *workspace) setRoot(root string) {
	w.root = root
	w.browsePath = root
	w.expanded = map[string]bool{root: true}
	w.cache = map[string][]string{}
	w.readErr = map[string]error{}
	w.treeCur = 0
}

func (w *workspace) children(dir string) []string {
	if names, ok := w.cache[dir]; ok {
		return names
	}
	if _, failed := w.readErr[dir]; failed {
		// A failed node is not an empty directory and is not retried
		// implicitly by render/nodes; only explicit expand/enter retries
		// via childrenFresh, so the visible tree cannot change under the
		// cursor between frames (R2-P1-02).
		return nil
	}
	names, err := listDirs(dir)
	if err != nil {
		// Do not cache failures as empty directories; allow retry (P2-01).
		w.readErr[dir] = err
		w.message = fmt.Sprintf("無法讀取 %s：%v", displayDir(dir), err)
		return nil
	}
	delete(w.readErr, dir)
	w.cache[dir] = names
	return names
}

// childrenFresh re-reads dir and updates the cache (explicit enter/expand).
func (w *workspace) childrenFresh(dir string) ([]string, error) {
	names, err := listDirs(dir)
	if err != nil {
		delete(w.cache, dir)
		w.readErr[dir] = err
		return nil, err
	}
	delete(w.readErr, dir)
	w.cache[dir] = names
	return names, nil
}

// withinDir reports whether child is parent or inside it, using filepath.Rel
// so /tmp/proj2 is not inside /tmp/proj (P2-06).
func withinDir(parent, child string) bool {
	if parent == "" {
		return true
	}
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func (w *workspace) filteredProjects() []Project {
	return matchProjects(w.projects, string(w.query))
}

// nodes flattens the visible tree.
func (w *workspace) nodes() []treeNode {
	var out []treeNode
	var walk func(path string, depth int)
	walk = func(path string, depth int) {
		out = append(out, treeNode{path: path, depth: depth})
		if !w.expanded[path] {
			return
		}
		for _, name := range w.children(path) {
			child := name
			if path != "" {
				child = filepath.Join(path, name)
			}
			walk(child, depth+1)
		}
	}
	if w.root == "" {
		// Virtual root node so selection and browsePath agree at drive level.
		walk("", 0)
	} else {
		walk(w.root, 0)
	}
	return out
}

func (w *workspace) syncTreeCursor() {
	nodes := w.nodes()
	if w.treeCur >= len(nodes) {
		w.treeCur = len(nodes) - 1
	}
	if w.treeCur < 0 {
		w.treeCur = 0
	}
	if len(nodes) > 0 {
		w.browsePath = nodes[w.treeCur].path
	}
}

func (w *workspace) moveTreeTo(path string) bool {
	for i, n := range w.nodes() {
		if n.path == path {
			w.treeCur = i
			w.browsePath = path
			return true
		}
	}
	return false
}

// previewEntries lists direct subfolders of the tree cursor for the
// read-only preview column (hidden folders included, via listDirs).
func (w *workspace) previewEntries() []string {
	return w.children(w.browsePath)
}

// validateJumpPath checks a g-jump target before leaving the UI (P1-03).
func validateJumpPath(path string) error {
	if path == "" {
		return errors.New("先進入一個磁碟機再跳轉")
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("路徑不是絕對路徑，無法跳轉：%s", path)
	}
	if strings.ContainsAny(path, "\r\n") {
		return fmt.Errorf("路徑含換行，無法跳轉：%q", path)
	}
	st, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("路徑不存在：%s", path)
		}
		return fmt.Errorf("路徑無法存取：%s（%v）", path, err)
	}
	if !st.IsDir() {
		return fmt.Errorf("路徑不是資料夾：%s", path)
	}
	return nil
}

func (w *workspace) jumpTo(target string) (wsAction, *Project, string) {
	if err := validateJumpPath(target); err != nil {
		w.message = err.Error()
		return wsNone, nil, ""
	}
	return wsJumpPath, nil, target
}

func (w *workspace) goParent() {
	parent := parentDir(w.browsePath)
	if parent == w.browsePath {
		return
	}
	old := w.browsePath
	oldRoot := w.root
	oldExpanded := make(map[string]bool, len(w.expanded))
	for k, v := range w.expanded {
		oldExpanded[k] = v
	}
	if w.root != "" && !withinDir(w.root, parent) {
		// Above the root: lift the root one level.
		w.root = parent
		w.expanded[parent] = true
		w.expanded[old] = true
	}
	if parent == "" {
		w.root = ""
		w.expanded[""] = true
	}
	if !w.moveTreeTo(parent) {
		w.root, w.expanded = oldRoot, oldExpanded
		w.moveTreeTo(old)
		w.message = "樹狀圖無法定位：" + parent
		return
	}
	// Tree cursor sits on the parent; preview shows its children,
	// including the directory we came from.
	w.message = ""
}

func insertRune(rs []rune, at int, r rune) []rune {
	rs = append(rs, 0)
	copy(rs[at+1:], rs[at:])
	rs[at] = r
	return rs
}

type wsAction int

const (
	wsNone wsAction = iota
	wsCancel
	wsJumpProject
	wsJumpPath
	wsRegister
)

// handleKey applies one key. For wsJumpProject, project is set; for
// wsJumpPath, jumpPath is set; wsRegister uses w.name/w.namePath.
func (w *workspace) handleKey(key Key) (action wsAction, project *Project, jumpPath string) {
	if w.naming {
		switch key.Type {
		case KeyEscape:
			w.naming = false
			w.message = "已取消登記"
		case KeyEnter:
			w.naming = false
			return wsRegister, nil, ""
		case KeyLeft:
			if w.nameCur > 0 {
				w.nameCur--
			}
		case KeyRight:
			if w.nameCur < len(w.name) {
				w.nameCur++
			}
		case KeyHome:
			w.nameCur = 0
		case KeyEnd:
			w.nameCur = len(w.name)
		case KeyBackspace:
			if w.nameCur > 0 {
				w.name = append(w.name[:w.nameCur-1], w.name[w.nameCur:]...)
				w.nameCur--
			}
		case KeyDelete:
			if w.nameCur < len(w.name) {
				w.name = append(w.name[:w.nameCur], w.name[w.nameCur+1:]...)
			}
		case KeyPaste:
			for _, r := range key.Text {
				if r >= 0x20 && r != 0x7f {
					w.name = insertRune(w.name, w.nameCur, r)
					w.nameCur++
				}
			}
		case KeyRune:
			if key.Ctrl && key.Rune == 'c' {
				return wsCancel, nil, ""
			}
			if key.Ctrl && key.Rune == 'u' {
				w.name = nil
				w.nameCur = 0
			}
			if !key.Ctrl && !key.Alt {
				w.name = insertRune(w.name, w.nameCur, key.Rune)
				w.nameCur++
			}
		}
		return wsNone, nil, ""
	}

	if key.Type == KeyTab {
		// Only left and tree take focus; preview is display-only.
		if w.focus == paneLeft {
			w.focus = paneTree
		} else {
			w.focus = paneLeft
		}
		w.message = ""
		return wsNone, nil, ""
	}
	if key.Type == KeyRune && key.Ctrl && key.Rune == 'c' {
		return wsCancel, nil, ""
	}

	if w.focus == paneLeft {
		return w.leftKey(key)
	}
	return w.treeKey(key)
}

func moveCursor(cur, delta, count int) int {
	cur += delta
	if cur > count-1 {
		cur = count - 1
	}
	if cur < 0 {
		cur = 0
	}
	return cur
}

func navDelta(key Key) (int, bool) {
	switch key.Type {
	case KeyUp:
		return -1, true
	case KeyDown:
		return 1, true
	case KeyPageUp:
		return -10, true
	case KeyPageDown:
		return 10, true
	}
	return 0, false
}

// refreshProjects replaces the registry after registration, relocating the
// left cursor by the previously selected name/path (P1-04).
func (w *workspace) refreshProjects(projects []Project) {
	var selName, selPath string
	if matches := w.filteredProjects(); w.leftCur >= 0 && w.leftCur < len(matches) {
		selName, selPath = matches[w.leftCur].Name, matches[w.leftCur].Path
	}
	w.projects = projects
	matches := w.filteredProjects()
	for i, p := range matches {
		if p.Name == selName && p.Path == selPath {
			w.leftCur = i
			return
		}
	}
	w.leftCur = moveCursor(w.leftCur, 0, len(matches))
}

func (w *workspace) leftKey(key Key) (wsAction, *Project, string) {
	matches := w.filteredProjects()
	if delta, ok := navDelta(key); ok {
		w.leftCur = moveCursor(w.leftCur, delta, len(matches))
		w.message = ""
		return wsNone, nil, ""
	}
	switch key.Type {
	case KeyEscape:
		return wsCancel, nil, ""
	case KeyHome:
		w.leftCur = 0
		w.message = ""
	case KeyEnd:
		w.leftCur = moveCursor(len(matches), 0, len(matches))
		w.message = ""
	case KeyEnter, KeyRight:
		if len(matches) == 0 {
			return wsNone, nil, ""
		}
		w.leftCur = moveCursor(w.leftCur, 0, len(matches))
		proj := matches[w.leftCur]
		if err := validateJumpPath(proj.Path); err != nil {
			w.message = fmt.Sprintf("%v（搬家後用 kitefm update %s 更新）", err, proj.Name)
			return wsNone, nil, ""
		}
		if key.Type == KeyEnter {
			return wsJumpProject, &proj, ""
		}
		w.setRoot(proj.Path)
		w.focus = paneTree
		w.message = ""
	case KeyBackspace:
		if len(w.query) > 0 {
			w.query = w.query[:len(w.query)-1]
			w.leftCur = 0
			w.message = ""
		}
	case KeyPaste:
		for _, r := range key.Text {
			if r >= 0x20 && r != 0x7f {
				w.query = append(w.query, r)
			}
		}
		w.leftCur = 0
		w.message = ""
	case KeyRune:
		if key.Ctrl {
			if key.Rune == 'u' {
				w.query = nil
				w.leftCur = 0
				w.message = ""
			}
			return wsNone, nil, ""
		}
		if !key.Alt {
			w.query = append(w.query, key.Rune)
			w.leftCur = 0
			w.message = ""
		}
	}
	return wsNone, nil, ""
}

func (w *workspace) startNaming(target string) {
	if target == "" {
		w.message = "先進入一個磁碟機再登記"
		return
	}
	w.naming = true
	w.namePath = target
	w.name = []rune(filepath.Base(target))
	w.nameCur = len(w.name)
	w.message = ""
}

func (w *workspace) treeKey(key Key) (wsAction, *Project, string) {
	nodes := w.nodes()
	if delta, ok := navDelta(key); ok {
		w.treeCur = moveCursor(w.treeCur, delta, len(nodes))
		w.syncTreeCursor()
		w.message = ""
		return wsNone, nil, ""
	}
	switch key.Type {
	case KeyEscape:
		return wsCancel, nil, ""
	case KeyHome:
		w.treeCur = 0
		w.syncTreeCursor()
		w.message = ""
	case KeyEnd:
		w.treeCur = moveCursor(len(nodes), 0, len(nodes))
		w.syncTreeCursor()
		w.message = ""
	case KeyEnter:
		// Enter jumps straight to the tree cursor, same as g.
		return w.jumpTo(w.browsePath)
	case KeyRight:
		if len(nodes) == 0 {
			return wsNone, nil, ""
		}
		path := nodes[w.treeCur].path
		if _, failed := w.readErr[path]; failed || !w.expanded[path] {
			// Explicit expand (or retry of a failed node) refreshes the
			// list; relocate the tree cursor by path before redraw so
			// it stays on browsePath (R2-P1-02).
			if _, err := w.childrenFresh(path); err != nil {
				w.message = fmt.Sprintf("無法展開 %s：%v", path, err)
				return wsNone, nil, ""
			}
			w.expanded[path] = true
			w.moveTreeTo(w.browsePath)
			w.message = ""
		} else if w.treeCur+1 < len(nodes) && nodes[w.treeCur+1].depth > nodes[w.treeCur].depth {
			w.treeCur++
			w.syncTreeCursor()
			w.message = ""
		}
	case KeyLeft:
		if len(nodes) == 0 {
			return wsNone, nil, ""
		}
		path := nodes[w.treeCur].path
		if w.expanded[path] {
			delete(w.expanded, path)
			w.syncTreeCursor()
			w.message = ""
		} else {
			w.goParent()
		}
	case KeyBackspace:
		w.goParent()
	case KeyRune:
		if key.Ctrl || key.Alt {
			return wsNone, nil, ""
		}
		switch key.Rune {
		case 'a':
			if w.browsePath == "" {
				w.message = "先進入一個磁碟機再登記"
				return wsNone, nil, ""
			}
			w.startNaming(w.browsePath)
		case 'g':
			return w.jumpTo(w.browsePath)
		}
	}
	return wsNone, nil, ""
}

// --- rendering ---

type column struct {
	title  string
	rows   []string
	cursor int
	focus  bool
}

func (w *workspace) leftColumn() column {
	matches := w.filteredProjects()
	var rows []string
	if len(matches) == 0 {
		if len(w.projects) == 0 {
			rows = []string{"尚無登記專案", "Tab 到樹狀圖按 a 登記"}
		} else {
			rows = []string{"沒有符合的專案"}
		}
	}
	for _, p := range matches {
		mark := "  "
		if p.Path == w.root {
			mark = "* "
		}
		// No per-render stat: a disconnected network path must not block
		// browsing; existence is validated on Enter/→ (P1-05).
		rows = append(rows, mark+sanitizeDisplay(p.Name))
	}
	title := "登記專案"
	if len(w.query) > 0 {
		title += " > " + sanitizeDisplay(string(w.query))
	}
	return column{title: title, rows: rows, cursor: w.leftCur, focus: w.focus == paneLeft}
}

func (w *workspace) treeColumn() column {
	nodes := w.nodes()
	var rows []string
	for _, n := range nodes {
		arrow := "▸ "
		if w.expanded[n.path] {
			arrow = "▾ "
		}
		name := filepath.Base(n.path)
		if n.path == "" || name == "." || name == string(filepath.Separator) {
			name = displayDir(n.path)
		}
		rows = append(rows, strings.Repeat("  ", n.depth)+arrow+sanitizeDisplay(name))
	}
	return column{title: "樹狀圖", rows: rows, cursor: w.treeCur, focus: w.focus == paneTree}
}

// previewColumn is display-only: no cursor, no focus marker.
func (w *workspace) previewColumn() column {
	entries := w.previewEntries()
	var rows []string
	if len(entries) == 0 {
		if w.readErr[w.browsePath] != nil {
			rows = []string{"（無法讀取此目錄）"}
		} else {
			rows = []string{"（沒有子資料夾）"}
		}
	}
	for _, e := range entries {
		rows = append(rows, sanitizeDisplay(e))
	}
	return column{title: "目錄預覽", rows: rows, cursor: -1}
}

func renderColumns(cols []column, widths []int, rows int, color bool) []string {
	lines := make([]string, rows+1)
	for ci, col := range cols {
		width := widths[ci]
		title := col.title
		if col.focus {
			title = "[" + title + "]"
		}
		lines[0] += padWidth(truncateWidth(title, width), width)
		start := 0
		if col.cursor >= rows {
			start = col.cursor - rows + 1
		}
		for i := 0; i < rows; i++ {
			idx := start + i
			text := ""
			if idx < len(col.rows) {
				marker := "  "
				if idx == col.cursor {
					marker = "> "
				}
				text = marker + col.rows[idx]
			}
			text = padWidth(truncateWidth(text, width), width)
			if idx == col.cursor && col.focus && color && text != "" {
				text = "\x1b[7m" + text + "\x1b[0m"
			}
			lines[i+1] += text
		}
		if ci < len(cols)-1 {
			for i := range lines {
				lines[i] += "│"
			}
		}
	}
	return lines
}

// currentTarget is the a/g/Enter target: the tree cursor, only while
// the tree has focus.
func (w *workspace) currentTarget() (string, bool) {
	if w.focus != paneTree || w.browsePath == "" {
		return "", false
	}
	return w.browsePath, true
}

// windowAroundCursor fits left+"▏"+right into avail display cells,
// windowing by cell width (not rune count) so the real cursor stays
// visible for long CJK names (R2-P2-02).
func windowAroundCursor(left, right string, avail int) string {
	if avail < 1 {
		return "▏"
	}
	if stringWidth(left)+1+stringWidth(right) <= avail {
		return left + "▏" + right
	}
	leftBudget := (avail - 1) / 2
	rightBudget := avail - 1 - leftBudget
	if lw := stringWidth(left); lw < leftBudget {
		rightBudget += leftBudget - lw
		leftBudget = lw
	}
	if rw := stringWidth(right); rw < rightBudget {
		leftBudget += rightBudget - rw
	}
	// Tail of left within leftBudget cells.
	lr := []rune(left)
	start := len(lr)
	for wdt := 0; start > 0; {
		rw := runeWidth(lr[start-1])
		if wdt+rw > leftBudget {
			break
		}
		wdt += rw
		start--
	}
	// Head of right within rightBudget cells.
	rr := []rune(right)
	end := 0
	for wdt := 0; end < len(rr); {
		rw := runeWidth(rr[end])
		if wdt+rw > rightBudget {
			break
		}
		wdt += rw
		end++
	}
	return string(lr[start:]) + "▏" + string(rr[:end])
}

func (w *workspace) render(width, height int) string {
	if width < 20 || height < 6 {
		lines := []string{"視窗太小", "需至少 20x6"}
		if height < len(lines) {
			lines = lines[:height]
		}
		for i := range lines {
			lines[i] = truncateWidth(lines[i], width)
		}
		return "\x1b[H" + strings.Join(lines, "\x1b[K\r\n") + "\x1b[K"
	}
	var cols []column
	var widths []int
	switch {
	case width >= 100:
		left := width * 22 / 100
		tree := width * 30 / 100
		right := width - left - tree - 2
		cols = []column{w.leftColumn(), w.treeColumn(), w.previewColumn()}
		widths = []int{left, tree, right}
	case width >= 60:
		// Preview hidden; left + tree only.
		left := 22
		cols = []column{w.leftColumn(), w.treeColumn()}
		widths = []int{left, width - left - 1}
	default:
		var col column
		if w.focus == paneLeft {
			col = w.leftColumn()
		} else {
			col = w.treeColumn()
		}
		cols = []column{col}
		widths = []int{width}
	}

	var lines []string
	lines = append(lines, "KiteFM  目前瀏覽："+sanitizeDisplay(displayDir(w.browsePath)))
	if w.naming {
		prefix := "登記名稱："
		suffix := "  （" + sanitizeDisplay(w.namePath) + "）"
		avail := width - stringWidth(prefix)
		name := windowAroundCursor(
			sanitizeDisplay(string(w.name[:w.nameCur])),
			sanitizeDisplay(string(w.name[w.nameCur:])), avail)
		line := prefix + name
		if stringWidth(line)+stringWidth(suffix) <= width {
			line += suffix
		}
		lines = append(lines, line)
	} else {
		lines = append(lines, "")
	}
	rows := height - 5
	lines = append(lines, renderColumns(cols, widths, rows, w.color)...)
	if w.message != "" {
		lines = append(lines, sanitizeDisplay(w.message))
	} else if target, ok := w.currentTarget(); ok {
		lines = append(lines, "目標："+sanitizeDisplay(target))
	} else {
		lines = append(lines, "")
	}
	switch {
	case w.naming:
		lines = append(lines, "←→ 移動游標  Home/End 首尾  Delete 刪字  Enter 確認登記  Esc 取消")
	case w.focus == paneLeft:
		lines = append(lines, "打字篩選  Enter 跳轉  → 瀏覽此專案  Tab 切欄  Esc 取消")
	default:
		lines = append(lines, "↑↓ 移動  → 展開  ← 收合  Backspace 上一層  Enter/g 跳轉  a 登記  Tab 切欄  Esc 取消")
	}
	for i := range lines {
		if !strings.Contains(lines[i], "\x1b[7m") {
			lines[i] = truncateWidth(lines[i], width)
		}
	}
	return "\x1b[H" + strings.Join(lines, "\x1b[K\r\n") + "\x1b[K"
}
