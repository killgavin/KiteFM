package main

import (
	"errors"
	"fmt"
	"os"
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
	readErr    map[string]error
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
		readErr:  map[string]error{},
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
	w.cache = map[string][]string{}
	w.readErr = map[string]error{}
	w.treeCur = 0
	w.resetRight()
}

// resetRight clears right-pane selection/filter. Every browsePath change
// goes through setBrowsePath so the right pane can never keep a stale
// cursor or filter from the previous directory (P1-01).
func (w *workspace) resetRight() {
	w.rightCur = 0
	w.rightQuery = nil
	w.rightFilt = false
}

func (w *workspace) setBrowsePath(path string) {
	if path != w.browsePath {
		w.browsePath = path
		w.resetRight()
	}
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
		w.setBrowsePath(nodes[w.treeCur].path)
	}
}

func (w *workspace) moveTreeTo(path string) bool {
	for i, n := range w.nodes() {
		if n.path == path {
			w.treeCur = i
			w.setBrowsePath(path)
			return true
		}
	}
	return false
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

func (w *workspace) clampRight() {
	entries := w.rightEntries()
	if w.rightCur > len(entries)-1 {
		w.rightCur = len(entries) - 1
	}
	if w.rightCur < 0 {
		w.rightCur = 0
	}
}

// selectedRightName returns the highlighted right entry name, if valid.
func (w *workspace) selectedRightName() (string, bool) {
	entries := w.rightEntries()
	if w.rightCur < 0 || w.rightCur >= len(entries) {
		return "", false
	}
	return entries[w.rightCur], true
}

// relocateRight repositions the right cursor after the current directory's
// list was refreshed, before redraw: prefer the previously selected name,
// otherwise clamp visibly now rather than silently at a/g time (R2-P1-01).
func (w *workspace) relocateRight(prevName string, hadPrev bool) {
	if hadPrev {
		for i, e := range w.rightEntries() {
			if e == prevName {
				w.rightCur = i
				return
			}
		}
	}
	w.clampRight()
}

// locateRightEntry finds old among entries of parent, tolerating Windows
// drive-letter case at the virtual root (R2-P2-04).
func locateRightEntry(entries []string, parent, old string) int {
	for i, e := range entries {
		if parent == "" {
			if samePath(e, old) || strings.EqualFold(e, old) {
				return i
			}
		} else if e == filepath.Base(old) || samePath(filepath.Join(parent, e), old) {
			return i
		}
	}
	return -1
}

// rightTarget returns the a/g target and whether it is valid. Only a truly
// empty directory targets the current directory; filter-no-match, read
// failure, or an invalid cursor must not silently fall back (P1-01).
func (w *workspace) rightTarget() (string, bool) {
	entries := w.rightEntries() // triggers first read; judge error after
	if _, failed := w.readErr[w.browsePath]; failed {
		return "", false
	}
	if len(entries) == 0 {
		if len(w.rightQuery) > 0 || w.browsePath == "" {
			return "", false
		}
		return w.browsePath, true
	}
	if w.rightCur < 0 || w.rightCur >= len(entries) {
		return "", false
	}
	if w.browsePath == "" {
		return entries[w.rightCur], true
	}
	return filepath.Join(w.browsePath, entries[w.rightCur]), true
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

// enterPath makes path the browse location, expanding tree ancestors.
func (w *workspace) enterPath(path string) {
	if _, err := w.childrenFresh(path); err != nil {
		w.message = fmt.Sprintf("無法進入 %s：%v", path, err)
		return
	}
	oldRoot, oldExpanded := w.root, w.expanded
	candidate := make(map[string]bool, len(w.expanded)+4)
	for k, v := range w.expanded {
		candidate[k] = v
	}
	w.expanded = candidate
	if w.root == "" {
		// Expand virtual root, the drive root, and every ancestor (P1-02).
		w.expanded[""] = true
		vol := filepath.VolumeName(path) + string(filepath.Separator)
		cur := vol
		w.expanded[cur] = true
		if rel, err := filepath.Rel(vol, path); err == nil && rel != "." {
			for _, part := range strings.Split(rel, string(filepath.Separator)) {
				cur = filepath.Join(cur, part)
				w.expanded[cur] = true
			}
		}
	} else if withinDir(w.root, path) {
		cur := w.root
		w.expanded[cur] = true
		if rel, err := filepath.Rel(w.root, path); err == nil && rel != "." {
			for _, part := range strings.Split(rel, string(filepath.Separator)) {
				cur = filepath.Join(cur, part)
				w.expanded[cur] = true
			}
		}
	} else {
		w.setRoot(path)
	}
	if !w.moveTreeTo(path) {
		// Do not leave browsePath/treeCur inconsistent (R2-P1-02).
		w.root, w.expanded = oldRoot, oldExpanded
		w.moveTreeTo(w.browsePath)
		w.message = "樹狀圖無法定位：" + path
		return
	}
	w.resetRight()
	w.message = ""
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
	w.resetRight()
	// Locate the directory we came from in the right pane (P2-04).
	if i := locateRightEntry(w.rightEntries(), parent, old); i >= 0 {
		w.rightCur = i
	}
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
		w.message = ""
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
		w.focus = paneRight
		w.lastMain = paneRight
		w.message = ""
	case KeyRight:
		if len(nodes) == 0 {
			return wsNone, nil, ""
		}
		path := nodes[w.treeCur].path
		if _, failed := w.readErr[path]; failed || !w.expanded[path] {
			// Explicit expand (or retry of a failed node) refreshes the
			// list; relocate selections before redraw (R2-P1-01/02).
			prevName, hadPrev := w.selectedRightName()
			if _, err := w.childrenFresh(path); err != nil {
				w.message = fmt.Sprintf("無法展開 %s：%v", path, err)
				return wsNone, nil, ""
			}
			w.expanded[path] = true
			w.moveTreeTo(w.browsePath)
			if path == w.browsePath {
				w.relocateRight(prevName, hadPrev)
			}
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

func (w *workspace) rightKey(key Key) (wsAction, *Project, string) {
	// No silent clamp here: an invalid cursor must refuse a/g/Enter
	// instead of acting on a different, unhighlighted entry (R2-P1-01).
	entries := w.rightEntries()
	if delta, ok := navDelta(key); ok {
		w.rightCur = moveCursor(w.rightCur, delta, len(entries))
		w.message = ""
		return wsNone, nil, ""
	}
	switch key.Type {
	case KeyEscape:
		if w.rightFilt || len(w.rightQuery) > 0 {
			w.rightFilt = false
			w.rightQuery = nil
			w.rightCur = 0
			w.message = ""
			return wsNone, nil, ""
		}
		return wsCancel, nil, ""
	case KeyHome:
		w.rightCur = 0
		w.message = ""
	case KeyEnd:
		w.rightCur = moveCursor(len(entries), 0, len(entries))
		w.message = ""
	case KeyEnter:
		if w.rightFilt {
			// Finish filter editing, keep results and cursor for a/g.
			w.rightFilt = false
			return wsNone, nil, ""
		}
		if target, ok := w.rightTarget(); ok && len(entries) > 0 {
			w.enterPath(target)
		} else if len(entries) > 0 {
			w.message = "目前選取無效，請重新選擇"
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
			target, ok := w.rightTarget()
			if !ok {
				w.message = "目前沒有可登記的目標（篩選無結果或目錄無法讀取）"
				return wsNone, nil, ""
			}
			w.startNaming(target)
		case 'g':
			target, ok := w.rightTarget()
			if !ok {
				w.message = "目前沒有可跳轉的目標（篩選無結果或目錄無法讀取）"
				return wsNone, nil, ""
			}
			return w.jumpTo(target)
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

func (w *workspace) rightColumn() column {
	entries := w.rightEntries()
	var rows []string
	if len(entries) == 0 {
		switch {
		case w.readErr[w.browsePath] != nil:
			rows = []string{"（無法讀取此目錄）"}
		case len(w.rightQuery) > 0:
			rows = []string{"（篩選無結果）"}
		default:
			rows = []string{"（沒有子資料夾）"}
		}
	}
	for _, e := range entries {
		rows = append(rows, sanitizeDisplay(e))
	}
	title := "目錄"
	if w.rightFilt {
		title += " 輸入篩選 /" + sanitizeDisplay(string(w.rightQuery))
	} else if len(w.rightQuery) > 0 {
		title += " /" + sanitizeDisplay(string(w.rightQuery)) + "（篩選）"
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

func (w *workspace) currentTarget() (string, bool) {
	switch w.focus {
	case paneTree:
		if w.browsePath == "" {
			return "", false
		}
		return w.browsePath, true
	case paneRight:
		return w.rightTarget()
	}
	return "", false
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
	case w.focus == paneTree:
		lines = append(lines, "↑↓ 移動  → 展開  ← 收合  Enter 到目錄  a 登記  g 跳轉  Tab 切欄  Esc 取消")
	default:
		if w.rightFilt {
			lines = append(lines, "輸入篩選  Enter 完成  Esc 取消")
		} else {
			lines = append(lines, "↑↓ 選擇  Enter 進入  Backspace 上一層  a 登記  g 跳轉  / 篩選  Tab 切欄  Esc 取消")
		}
	}
	for i := range lines {
		if !strings.Contains(lines[i], "\x1b[7m") {
			lines[i] = truncateWidth(lines[i], width)
		}
	}
	return "\x1b[H" + strings.Join(lines, "\x1b[K\r\n") + "\x1b[K"
}
