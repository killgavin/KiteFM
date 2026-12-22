package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

// workspace is the single three-pane screen agreed in the 2026-12-22
// roundtable: left registered projects (fast jump), middle folder tree
// (hierarchy), right direct subfolders of the tree cursor. One model,
// rendered as three/two/one columns by terminal width; resizing never
// resets state.
type pane int

const (
	paneLeft pane = iota
	paneTree
	paneRight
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
	browsePath string // tree cursor path; right pane lists its children
	expanded   map[string]bool
	cache      map[string][]string
	treeCur    int
	rightCur   int
	rightQuery []rune
	rightFilt  bool

	focus    pane
	lastMain pane // tree or right, for two-column rendering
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
		focus:    paneLeft,
		lastMain: paneRight,
		color:    color,
	}
	w.setRoot(browseStart)
	if startBrowse {
		w.focus = paneRight
	}
	return w
}

func (w *workspace) setRoot(root string) {
	w.root = root
	w.browsePath = root
	w.expanded = map[string]bool{root: true}
	w.treeCur = 0
	w.rightCur = 0
	w.rightQuery = nil
	w.rightFilt = false
}

func (w *workspace) children(dir string) []string {
	if names, ok := w.cache[dir]; ok {
		return names
	}
	names, err := listDirs(dir)
	if err != nil {
		w.message = fmt.Sprintf("無法讀取 %s：%v", displayDir(dir), err)
		names = nil
	}
	w.cache[dir] = names
	return names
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
		for _, drive := range w.children("") {
			walk(drive, 0)
		}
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

func (w *workspace) moveTreeTo(path string) {
	for i, n := range w.nodes() {
		if n.path == path {
			w.treeCur = i
			w.browsePath = path
			return
		}
	}
}

func (w *workspace) rightEntries() []string {
	all := w.children(w.browsePath)
	if len(w.rightQuery) == 0 {
		return all
	}
	q := strings.ToLower(string(w.rightQuery))
	var out []string
	for _, e := range all {
		if strings.Contains(strings.ToLower(e), q) {
			out = append(out, e)
		}
	}
	return out
}

func (w *workspace) rightTarget() string {
	entries := w.rightEntries()
	if len(entries) > 0 && w.rightCur < len(entries) {
		if w.browsePath == "" {
			return entries[w.rightCur]
		}
		return filepath.Join(w.browsePath, entries[w.rightCur])
	}
	return w.browsePath
}

// enterPath makes path the browse location, expanding tree ancestors.
func (w *workspace) enterPath(path string) {
	if _, err := listDirs(path); err != nil {
		w.message = fmt.Sprintf("無法進入 %s：%v", path, err)
		return
	}
	// Expand every ancestor between root and path.
	if w.root != "" && strings.HasPrefix(path, w.root) {
		cur := w.root
		w.expanded[cur] = true
		rel, err := filepath.Rel(w.root, path)
		if err == nil && rel != "." {
			for _, part := range strings.Split(rel, string(filepath.Separator)) {
				cur = filepath.Join(cur, part)
				w.expanded[cur] = true
			}
		}
	} else if w.root == "" {
		w.expanded[path] = true
	} else {
		w.setRoot(path)
	}
	w.browsePath = path
	w.moveTreeTo(path)
	w.rightCur = 0
	w.rightQuery = nil
	w.rightFilt = false
	w.message = ""
}

func (w *workspace) goParent() {
	parent := parentDir(w.browsePath)
	if parent == w.browsePath {
		return
	}
	old := w.browsePath
	if w.root != "" && !strings.HasPrefix(parent, w.root) && parent != w.root {
		// Above the root: lift the root one level, keep selection.
		w.root = parent
		w.expanded[parent] = true
		w.expanded[old] = true
	}
	if parent == "" {
		w.root = ""
	}
	w.browsePath = parent
	w.moveTreeTo(parent)
	w.rightCur = 0
	w.rightQuery = nil
	w.rightFilt = false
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
		if key.Shift {
			w.focus = (w.focus + 2) % 3
		} else {
			w.focus = (w.focus + 1) % 3
		}
		if w.focus != paneLeft {
			w.lastMain = w.focus
		}
		return wsNone, nil, ""
	}
	if key.Type == KeyRune && key.Ctrl && key.Rune == 'c' {
		return wsCancel, nil, ""
	}

	switch w.focus {
	case paneLeft:
		return w.leftKey(key)
	case paneTree:
		return w.treeKey(key)
	default:
		return w.rightKey(key)
	}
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

func (w *workspace) leftKey(key Key) (wsAction, *Project, string) {
	matches := w.filteredProjects()
	if delta, ok := navDelta(key); ok {
		w.leftCur = moveCursor(w.leftCur, delta, len(matches))
		return wsNone, nil, ""
	}
	switch key.Type {
	case KeyEscape:
		return wsCancel, nil, ""
	case KeyHome:
		w.leftCur = 0
	case KeyEnd:
		w.leftCur = moveCursor(len(matches), 0, len(matches))
	case KeyEnter:
		if len(matches) == 0 {
			return wsNone, nil, ""
		}
		proj := matches[w.leftCur]
		if !projectExists(proj) {
			w.message = fmt.Sprintf("路徑不存在：%s（搬家後用 kitefm update %s 更新）", proj.Path, proj.Name)
			return wsNone, nil, ""
		}
		return wsJumpProject, &proj, ""
	case KeyRight:
		if len(matches) == 0 {
			return wsNone, nil, ""
		}
		proj := matches[w.leftCur]
		if !projectExists(proj) {
			w.message = fmt.Sprintf("路徑不存在：%s（搬家後用 kitefm update %s 更新）", proj.Path, proj.Name)
			return wsNone, nil, ""
		}
		w.setRoot(proj.Path)
		w.focus = paneTree
		w.lastMain = paneTree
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
		w.rightCur = 0
		w.rightQuery = nil
		w.rightFilt = false
		return wsNone, nil, ""
	}
	switch key.Type {
	case KeyEscape:
		return wsCancel, nil, ""
	case KeyHome:
		w.treeCur = 0
		w.syncTreeCursor()
	case KeyEnd:
		w.treeCur = moveCursor(len(nodes), 0, len(nodes))
		w.syncTreeCursor()
	case KeyEnter:
		w.focus = paneRight
		w.lastMain = paneRight
	case KeyRight:
		if len(nodes) == 0 {
			return wsNone, nil, ""
		}
		path := nodes[w.treeCur].path
		if !w.expanded[path] {
			if _, err := listDirs(path); err != nil {
				w.message = fmt.Sprintf("無法展開 %s：%v", path, err)
				return wsNone, nil, ""
			}
			w.expanded[path] = true
		} else if w.treeCur+1 < len(nodes) && nodes[w.treeCur+1].depth > nodes[w.treeCur].depth {
			w.treeCur++
			w.syncTreeCursor()
			w.rightCur = 0
		}
	case KeyLeft:
		if len(nodes) == 0 {
			return wsNone, nil, ""
		}
		path := nodes[w.treeCur].path
		if w.expanded[path] && path != w.root {
			delete(w.expanded, path)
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
			w.startNaming(w.browsePath)
		case 'g':
			if w.browsePath == "" {
				w.message = "先進入一個磁碟機再跳轉"
				return wsNone, nil, ""
			}
			return wsJumpPath, nil, w.browsePath
		}
	}
	return wsNone, nil, ""
}

func (w *workspace) rightKey(key Key) (wsAction, *Project, string) {
	entries := w.rightEntries()
	if delta, ok := navDelta(key); ok {
		w.rightCur = moveCursor(w.rightCur, delta, len(entries))
		return wsNone, nil, ""
	}
	switch key.Type {
	case KeyEscape:
		if w.rightFilt {
			w.rightFilt = false
			w.rightQuery = nil
			w.rightCur = 0
			return wsNone, nil, ""
		}
		return wsCancel, nil, ""
	case KeyHome:
		w.rightCur = 0
	case KeyEnd:
		w.rightCur = moveCursor(len(entries), 0, len(entries))
	case KeyEnter:
		if len(entries) > 0 {
			w.enterPath(w.rightTarget())
		}
	case KeyBackspace:
		if w.rightFilt {
			if len(w.rightQuery) > 0 {
				w.rightQuery = w.rightQuery[:len(w.rightQuery)-1]
				w.rightCur = 0
			}
			return wsNone, nil, ""
		}
		w.goParent()
	case KeyPaste:
		if w.rightFilt {
			for _, r := range key.Text {
				if r >= 0x20 && r != 0x7f {
					w.rightQuery = append(w.rightQuery, r)
				}
			}
			w.rightCur = 0
		}
	case KeyRune:
		if key.Ctrl {
			if key.Rune == 'u' && w.rightFilt {
				w.rightQuery = nil
				w.rightCur = 0
			}
			return wsNone, nil, ""
		}
		if key.Alt {
			return wsNone, nil, ""
		}
		if w.rightFilt {
			w.rightQuery = append(w.rightQuery, key.Rune)
			w.rightCur = 0
			return wsNone, nil, ""
		}
		switch key.Rune {
		case '/':
			w.rightFilt = true
			w.message = ""
		case 'a':
			w.startNaming(w.rightTarget())
		case 'g':
			target := w.rightTarget()
			if target == "" {
				w.message = "先進入一個磁碟機再跳轉"
				return wsNone, nil, ""
			}
			return wsJumpPath, nil, target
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
			rows = []string{"尚無登記專案", "Tab 到目錄按 a 登記"}
		} else {
			rows = []string{"沒有符合的專案"}
		}
	}
	for _, p := range matches {
		mark := "  "
		if p.Path == w.root {
			mark = "* "
		}
		text := mark + sanitizeDisplay(p.Name)
		if !projectExists(p) {
			text += " [不存在]"
		}
		rows = append(rows, text)
	}
	title := "登記專案"
	if len(w.query) > 0 {
		title += " > " + string(w.query)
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

func (w *workspace) rightColumn() column {
	entries := w.rightEntries()
	var rows []string
	if len(entries) == 0 {
		rows = []string{"（沒有子資料夾）"}
	}
	for _, e := range entries {
		rows = append(rows, sanitizeDisplay(e))
	}
	title := "目錄"
	if w.rightFilt {
		title += " /" + string(w.rightQuery)
	}
	return column{title: title, rows: rows, cursor: w.rightCur, focus: w.focus == paneRight}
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

func (w *workspace) render(width, height int) string {
	if width < 20 {
		width = 20
	}
	if height < 6 {
		height = 6
	}
	var cols []column
	var widths []int
	switch {
	case width >= 100:
		left := width * 22 / 100
		tree := width * 30 / 100
		right := width - left - tree - 2
		cols = []column{w.leftColumn(), w.treeColumn(), w.rightColumn()}
		widths = []int{left, tree, right}
	case width >= 60:
		left := 22
		main := width - left - 1
		mainCol := w.rightColumn()
		if w.lastMain == paneTree {
			mainCol = w.treeColumn()
		}
		cols = []column{w.leftColumn(), mainCol}
		widths = []int{left, main}
	default:
		var col column
		switch w.focus {
		case paneLeft:
			col = w.leftColumn()
		case paneTree:
			col = w.treeColumn()
		default:
			col = w.rightColumn()
		}
		cols = []column{col}
		widths = []int{width}
	}

	var b strings.Builder
	b.WriteString("\x1b[H")
	line := func(s string) {
		b.WriteString(truncateWidth(s, width))
		b.WriteString("\x1b[K\r\n")
	}
	line("KiteFM  目前瀏覽：" + displayDir(w.browsePath))
	if w.naming {
		line("登記名稱：" + string(w.name[:w.nameCur]) + "▏" + string(w.name[w.nameCur:]) + "  （" + sanitizeDisplay(w.namePath) + "）")
	} else {
		line("")
	}
	rows := height - 5
	for _, l := range renderColumns(cols, widths, rows, w.color) {
		// Column lines may contain ANSI; write as-is with clear-to-eol.
		b.WriteString(l)
		b.WriteString("\x1b[K\r\n")
	}
	if w.message != "" {
		line(w.message)
	} else {
		line("")
	}
	switch {
	case w.naming:
		line("←→ 移動游標  Home/End 首尾  Delete 刪字  Enter 確認登記  Esc 取消")
	case w.focus == paneLeft:
		line("打字篩選  Enter 跳轉  → 瀏覽此專案  Tab 切欄  Esc 取消")
	case w.focus == paneTree:
		line("↑↓ 移動  → 展開  ← 收合  Enter 到目錄  a 登記  g 跳轉  Tab 切欄  Esc 取消")
	default:
		line("↑↓ 選擇  Enter 進入  Backspace 上一層  a 登記  g 跳轉  / 篩選  Tab 切欄  Esc 取消")
	}
	return b.String()
}
