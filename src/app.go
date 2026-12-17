package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type focusArea int

const (
	focusRight focusArea = iota
	focusLeft
)

type Prompt struct {
	Kind   string
	Title  string
	Value  []rune
	Cursor int
	Data   string
}

type Confirm struct {
	Title  string
	Body   string
	Action func()
}

type Choice struct {
	Title   string
	Body    string
	Options []string
	Keys    []rune
	Index   int
	Action  func(int)
}

type LeftItem struct {
	Label    string
	Path     string
	Kind     string // favorite, root, recent, header
	FavIndex int
	Header   bool
}

type App struct {
	cfg        Config
	configPath string
	cwd        string
	entries    []Entry
	cursor     int
	offset     int
	leftItems  []LeftItem
	leftCursor int
	leftOffset int
	focus      focusArea

	selected  map[string]bool
	clipboard []string
	clipCut   bool

	history []string
	histIdx int

	filter     string
	searching  bool
	searchRoot string
	searchText string

	message    string
	messageErr bool

	prompt     *Prompt
	confirm    *Confirm
	choice     *Choice
	help       bool
	helpOff    int
	favOverlay bool
	favCursor  int

	previewPath string
	previewText string

	color    bool
	cwdFile  string
	undo     []trashRecord
	progress *Progress
	cancelOp bool
	lastDraw time.Time

	rawChan     chan []byte
	queuedKeys  []Key
	droppedKeys int
	opJustRan   bool // a synchronous operation ran during the current key batch
	parser      keyParser
	restore     func() error
	quit        bool
	exitDir     string // Q 離開時要 shell 切換到的目錄
	lastW       int
	lastH       int
	promptX     int
	promptY     int
}

func NewApp(cfg Config, configPath, start string, color bool, cwdFile string) *App {
	return &App{
		cfg: cfg, configPath: configPath, cwd: start,
		selected: map[string]bool{}, color: color, cwdFile: cwdFile,
		rawChan: make(chan []byte, 16),
	}
}

func (a *App) Run() error {
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		return fmt.Errorf("需要在互動終端機中執行（或使用 --list <path>）")
	}
	restore, err := enableRawMode()
	if err != nil {
		return fmt.Errorf("無法切換終端機模式：%w", err)
	}
	a.restore = restore
	defer func() {
		a.exitScreen()
		_ = a.restore()
	}()
	a.enterScreen()

	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				a.rawChan <- chunk
			}
			if err != nil {
				a.rawChan <- nil
				return
			}
		}
	}()

	a.history = []string{a.cwd}
	a.histIdx = 0
	a.rebuildLeft()
	a.loadEntries()
	a.cfg.addRecent(a.cwd)
	a.save()

	dirty := true
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for !a.quit {
		if dirty {
			a.draw()
			dirty = false
		}
		select {
		case chunk := <-a.rawChan:
			if chunk == nil {
				a.quit = true
				break
			}
			a.processKeyBatch(a.parser.feed(chunk))
			for len(a.queuedKeys) > 0 && !a.quit {
				key := a.queuedKeys[0]
				a.queuedKeys = a.queuedKeys[1:]
				a.handleKey(key)
			}
			dirty = true
		case <-ticker.C:
			if !a.parser.pendingAt.IsZero() && time.Since(a.parser.pendingAt) > 40*time.Millisecond {
				a.processKeyBatch(a.parser.flushEscape())
				dirty = true
			}
			if w, h, err := terminalSize(); err == nil && (w != a.lastW || h != a.lastH) {
				dirty = true
			}
		}
	}

	finalDir := a.cwd
	if a.exitDir != "" {
		finalDir = a.exitDir
		a.cfg.addRecent(finalDir)
	}
	a.cfg.LastPath = finalDir
	a.save()
	if a.cwdFile != "" {
		_ = os.WriteFile(a.cwdFile, []byte(finalDir+"\n"), 0o600)
	}
	return nil
}

// processKeyBatch handles one batch of already-parsed keys. If a key in
// the batch triggers a synchronous file operation, the remaining keys in
// the same batch were pressed before the user saw the result, so only
// navigation keys are still honored; anything that could trigger another
// action is dropped and counted, same as keys pressed during the
// operation itself (see pollCancel).
func (a *App) processKeyBatch(keys []Key) {
	a.opJustRan = false
	droppedBefore := a.droppedKeys
	for _, key := range keys {
		if a.quit {
			break
		}
		if a.opJustRan && !isNavigationKey(key) {
			a.droppedKeys++
			continue
		}
		a.handleKey(key)
	}
	if a.droppedKeys > droppedBefore && a.message != "" {
		a.message += a.droppedKeysNote()
	}
}

func (a *App) enterScreen() {
	fmt.Fprint(os.Stdout, "\x1b[?1049h\x1b[?25l\x1b[?2004h\x1b[2J")
}

func (a *App) exitScreen() {
	fmt.Fprint(os.Stdout, "\x1b[?2004l\x1b[?25h\x1b[?1049l")
}

func (a *App) save() {
	if err := saveConfig(a.configPath, a.cfg); err != nil {
		a.setMessage("設定儲存失敗："+err.Error(), true)
	}
}

func (a *App) setMessage(msg string, isErr bool) {
	a.message = msg
	a.messageErr = isErr
}

func (a *App) rebuildLeft() {
	items := []LeftItem{{Label: "常用路徑", Kind: "header", Header: true, FavIndex: -1}}
	for i, f := range a.cfg.Favorites {
		items = append(items, LeftItem{Label: f.Name, Path: f.Path, Kind: "favorite", FavIndex: i})
	}
	items = append(items, LeftItem{Label: "磁碟／根目錄", Kind: "header", Header: true, FavIndex: -1})
	for _, r := range rootItems() {
		items = append(items, LeftItem{Label: r.Name, Path: r.Path, Kind: "root", FavIndex: -1})
	}
	if len(a.cfg.Recent) > 0 {
		items = append(items, LeftItem{Label: "最近路徑", Kind: "header", Header: true, FavIndex: -1})
		for i, p := range a.cfg.Recent {
			if i >= 8 {
				break
			}
			items = append(items, LeftItem{Label: filepath.Base(p), Path: p, Kind: "recent", FavIndex: -1})
		}
	}
	a.leftItems = items
	if a.leftCursor >= len(items) {
		a.leftCursor = len(items) - 1
	}
	a.ensureLeftCursor()
}

func (a *App) ensureLeftCursor() {
	if len(a.leftItems) == 0 {
		a.leftCursor = 0
		return
	}
	if a.leftCursor < 0 {
		a.leftCursor = 0
	}
	if a.leftCursor >= len(a.leftItems) {
		a.leftCursor = len(a.leftItems) - 1
	}
	for a.leftItems[a.leftCursor].Header && a.leftCursor < len(a.leftItems)-1 {
		a.leftCursor++
	}
	for a.leftItems[a.leftCursor].Header && a.leftCursor > 0 {
		a.leftCursor--
	}
}

func (a *App) loadEntries() {
	entries, err := listEntries(a.cwd, a.cfg.ShowHidden, a.filter, a.cfg.Sort, a.cfg.SortDesc)
	if err != nil {
		a.entries = nil
		a.setMessage("無法讀取目錄："+err.Error(), true)
		return
	}
	a.entries = entries
	if a.cursor >= len(entries) {
		a.cursor = len(entries) - 1
	}
	if a.cursor < 0 {
		a.cursor = 0
	}
	a.previewPath = ""
}

func (a *App) refresh() {
	current := ""
	if e := a.currentEntry(); e != nil {
		current = e.Path
	}
	if a.searching {
		entries, truncated, err := searchEntries(a.searchRoot, a.searchText, a.cfg.ShowHidden, 5000, nil)
		if err != nil {
			a.setMessage("搜尋失敗："+err.Error(), true)
			return
		}
		a.entries = entries
		_ = truncated
	} else {
		a.loadEntries()
	}
	if current != "" {
		for i, e := range a.entries {
			if samePath(e.Path, current) {
				a.cursor = i
				break
			}
		}
	}
	if a.cursor >= len(a.entries) {
		a.cursor = len(a.entries) - 1
	}
	if a.cursor < 0 {
		a.cursor = 0
	}
	a.previewPath = ""
	a.rebuildLeft()
}

func (a *App) navigate(path string, pushHistory bool) {
	expanded, err := expandPath(path, a.cwd)
	if err != nil {
		a.setMessage(err.Error(), true)
		return
	}
	st, err := os.Stat(expanded)
	if err != nil {
		a.setMessage("無法開啟路徑："+err.Error(), true)
		return
	}
	if !st.IsDir() {
		a.setMessage("不是資料夾："+expanded, true)
		return
	}
	a.cwd = expanded
	a.filter = ""
	a.searching = false
	a.searchText = ""
	a.selected = map[string]bool{}
	a.cursor = 0
	a.offset = 0
	a.focus = focusRight
	if pushHistory {
		if a.histIdx < len(a.history)-1 {
			a.history = a.history[:a.histIdx+1]
		}
		if len(a.history) == 0 || !samePath(a.history[len(a.history)-1], expanded) {
			a.history = append(a.history, expanded)
		}
		a.histIdx = len(a.history) - 1
	}
	a.loadEntries()
	a.cfg.addRecent(expanded)
	a.save()
	a.rebuildLeft()
	a.setMessage("", false)
}

func (a *App) currentEntry() *Entry {
	if a.cursor < 0 || a.cursor >= len(a.entries) {
		return nil
	}
	return &a.entries[a.cursor]
}

func (a *App) selectedPaths() []string {
	if len(a.selected) > 0 {
		var out []string
		for _, e := range a.entries {
			if a.selected[pathKey(e.Path)] {
				out = append(out, e.Path)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if e := a.currentEntry(); e != nil {
		return []string{e.Path}
	}
	return nil
}

func (a *App) moveCursor(delta int) {
	if len(a.entries) == 0 {
		return
	}
	a.cursor += delta
	if a.cursor < 0 {
		a.cursor = 0
	}
	if a.cursor >= len(a.entries) {
		a.cursor = len(a.entries) - 1
	}
}

func (a *App) moveLeft(delta int) {
	if len(a.leftItems) == 0 {
		return
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	for i := 0; i < abs(delta); i++ {
		next := a.leftCursor + step
		for next >= 0 && next < len(a.leftItems) && a.leftItems[next].Header {
			next += step
		}
		if next < 0 || next >= len(a.leftItems) {
			break
		}
		a.leftCursor = next
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (a *App) pageSize() int {
	_, h, _ := terminalSize()
	n := h - 6
	if n < 1 {
		n = 1
	}
	return n
}

func (a *App) handleKey(key Key) {
	if a.help {
		switch {
		case key.Type == KeyEscape, key.Type == KeyRune && (key.Rune == 'q' || key.Rune == '?'):
			a.help = false
		case key.Type == KeyDown, key.Type == KeyRune && key.Rune == 'j':
			a.helpOff++
		case key.Type == KeyUp, key.Type == KeyRune && key.Rune == 'k':
			if a.helpOff > 0 {
				a.helpOff--
			}
		case key.Type == KeyPageDown:
			a.helpOff += 10
		case key.Type == KeyPageUp:
			a.helpOff -= 10
			if a.helpOff < 0 {
				a.helpOff = 0
			}
		}
		return
	}
	if a.confirm != nil {
		switch {
		case key.Type == KeyEnter, key.Type == KeyRune && (key.Rune == 'y' || key.Rune == 'Y'):
			action := a.confirm.Action
			a.confirm = nil
			if action != nil {
				action()
			}
		case key.Type == KeyEscape, key.Type == KeyRune && (key.Rune == 'n' || key.Rune == 'N' || key.Rune == 'q'):
			a.confirm = nil
			a.setMessage("已取消", false)
		}
		return
	}
	if a.choice != nil {
		a.handleChoiceKey(key)
		return
	}
	if a.prompt != nil {
		a.handlePromptKey(key)
		return
	}
	if a.favOverlay {
		a.handleFavOverlayKey(key)
		return
	}
	if key.Type == KeyRune && key.Rune == 'Q' && !key.Ctrl && !key.Alt {
		a.quitToCursor()
		return
	}

	// Global keys
	if key.Ctrl {
		switch key.Rune {
		case 'c', 'q':
			a.quit = true
			return
		case 'l':
			a.openPrompt("goto", "前往路徑", a.cwd, "")
			return
		case 'd':
			a.addFavoritePrompt()
			return
		case 'r':
			a.refresh()
			a.setMessage("已重新整理", false)
			return
		case 'f':
			a.openPrompt("filter", "篩選目前資料夾", a.filter, "")
			return
		case 'a':
			if a.focus == focusRight {
				for _, e := range a.entries {
					a.selected[pathKey(e.Path)] = true
				}
				a.setMessage(fmt.Sprintf("已選取 %d 個項目", len(a.selected)), false)
			}
			return
		}
		if key.Type == KeyUp && a.focus == focusLeft {
			a.reorderFavorite(-1)
			return
		}
		if key.Type == KeyDown && a.focus == focusLeft {
			a.reorderFavorite(1)
			return
		}
	}
	if key.Alt {
		switch key.Type {
		case KeyLeft:
			a.historyMove(-1)
			return
		case KeyRight:
			a.historyMove(1)
			return
		case KeyUp:
			a.goParent()
			return
		}
		if key.Type == KeyRune && key.Rune >= '1' && key.Rune <= '9' {
			a.jumpFavorite(int(key.Rune - '1'))
			return
		}
	}

	switch key.Type {
	case KeyTab:
		if w, _, _ := terminalSize(); w >= 72 {
			if a.focus == focusRight {
				a.focus = focusLeft
			} else {
				a.focus = focusRight
			}
		} else {
			a.favOverlay = true
			a.favCursor = 0
		}
		return
	case KeyEscape:
		if len(a.selected) > 0 {
			a.selected = map[string]bool{}
			a.setMessage("已清除選取", false)
		} else if a.filter != "" || a.searching {
			a.filter = ""
			a.searching = false
			a.loadEntries()
			a.setMessage("已清除篩選／搜尋", false)
		}
		return
	}

	if a.focus == focusLeft {
		a.handleLeftKey(key)
		return
	}
	a.handleRightKey(key)
}

func (a *App) historyMove(delta int) {
	next := a.histIdx + delta
	if next < 0 || next >= len(a.history) {
		return
	}
	a.histIdx = next
	a.navigate(a.history[next], false)
}

func (a *App) goParent() {
	if a.searching {
		a.searching = false
		a.loadEntries()
		return
	}
	parent := filepath.Dir(a.cwd)
	if !samePath(parent, a.cwd) {
		a.navigate(parent, true)
	}
}

func (a *App) jumpFavorite(idx int) {
	if idx >= 0 && idx < len(a.cfg.Favorites) {
		a.navigate(a.cfg.Favorites[idx].Path, true)
	}
}

// cursorDir 回傳游標所指的目錄：右側資料夾本身、檔案的所在目錄、
// 左側常用／磁碟／最近路徑；無有效目標時回傳目前目錄。
func (a *App) cursorDir() string {
	if a.focus == focusLeft {
		if a.leftCursor >= 0 && a.leftCursor < len(a.leftItems) {
			item := a.leftItems[a.leftCursor]
			if !item.Header && item.Path != "" {
				return item.Path
			}
		}
		return a.cwd
	}
	if e := a.currentEntry(); e != nil {
		if e.IsDir {
			return e.Path
		}
		return filepath.Dir(e.Path)
	}
	return a.cwd
}

// quitToCursor 離開並要求 shell wrapper 切換到游標所指的目錄，
// 把「關閉 KiteFM」與「Set-Location 到該資料夾」合併成一個熱鍵。
func (a *App) quitToCursor() {
	a.exitDir = a.cursorDir()
	a.quit = true
}

func (a *App) handleLeftKey(key Key) {
	switch key.Type {
	case KeyUp:
		a.moveLeft(-1)
	case KeyDown:
		a.moveLeft(1)
	case KeyPageUp:
		a.moveLeft(-a.pageSize())
	case KeyPageDown:
		a.moveLeft(a.pageSize())
	case KeyHome:
		a.leftCursor = 0
		a.ensureLeftCursor()
	case KeyEnd:
		a.leftCursor = len(a.leftItems) - 1
		a.ensureLeftCursor()
	case KeyEnter, KeyRight:
		if a.leftCursor >= 0 && a.leftCursor < len(a.leftItems) {
			item := a.leftItems[a.leftCursor]
			if !item.Header && item.Path != "" {
				a.navigate(item.Path, true)
			}
		}
	case KeyLeft:
		a.focus = focusRight
	case KeyDelete:
		a.removeFavorite()
	case KeyF2:
		a.renameFavoritePrompt()
	case KeyRune:
		switch key.Rune {
		case 'j':
			a.moveLeft(1)
		case 'k':
			a.moveLeft(-1)
		case 'q':
			a.quit = true
		case '?':
			a.help = true
			a.helpOff = 0
		case '1', '2', '3', '4', '5', '6', '7', '8', '9':
			a.jumpFavorite(int(key.Rune - '1'))
		}
	}
}

func (a *App) handleRightKey(key Key) {
	switch key.Type {
	case KeyUp:
		a.moveCursor(-1)
		return
	case KeyDown:
		a.moveCursor(1)
		return
	case KeyPageUp:
		a.moveCursor(-a.pageSize())
		return
	case KeyPageDown:
		a.moveCursor(a.pageSize())
		return
	case KeyHome:
		a.cursor = 0
		return
	case KeyEnd:
		a.cursor = len(a.entries) - 1
		if a.cursor < 0 {
			a.cursor = 0
		}
		return
	case KeyEnter:
		a.openCurrent()
		return
	case KeyRight:
		if e := a.currentEntry(); e != nil && e.IsDir {
			a.navigate(e.Path, true)
		}
		return
	case KeyLeft, KeyBackspace:
		a.goParent()
		return
	case KeyInsert:
		a.toggleSelect(true)
		return
	case KeyDelete:
		if key.Shift {
			a.deletePermanent()
		} else {
			a.deleteToTrash()
		}
		return
	case KeyF2:
		a.renamePrompt()
		return
	case KeyF3:
		a.cfg.Preview = !a.cfg.Preview
		a.previewPath = ""
		a.save()
		return
	case KeyF5:
		a.copyMovePrompt(false)
		return
	case KeyF6:
		a.copyMovePrompt(true)
		return
	case KeyF7:
		a.openPrompt("mkdir", "新增資料夾", "", "")
		return
	case KeyF8:
		a.deleteToTrash()
		return
	}
	if key.Type != KeyRune || key.Ctrl || key.Alt {
		return
	}
	switch key.Rune {
	case 'q':
		a.quit = true
	case '?':
		a.help = true
		a.helpOff = 0
	case 'j':
		a.moveCursor(1)
	case 'k':
		a.moveCursor(-1)
	case 'h':
		a.goParent()
	case 'l':
		if e := a.currentEntry(); e != nil && e.IsDir {
			a.navigate(e.Path, true)
		}
	case ' ':
		a.toggleSelect(true)
	case 'y':
		a.setClipboard(false)
	case 'x':
		a.setClipboard(true)
	case 'p':
		a.pasteClipboard()
	case 'u':
		a.undoDelete()
	case 'T':
		a.emptyTrash()
	case 'e':
		a.editCurrent()
	case 'v':
		a.cfg.Preview = !a.cfg.Preview
		a.previewPath = ""
		a.save()
	case 'o':
		a.cycleSort()
	case 'O':
		a.cfg.SortDesc = !a.cfg.SortDesc
		a.save()
		a.refresh()
	case '.':
		a.cfg.ShowHidden = !a.cfg.ShowHidden
		a.save()
		a.refresh()
		if a.cfg.ShowHidden {
			a.setMessage("顯示隱藏檔", false)
		} else {
			a.setMessage("隱藏隱藏檔", false)
		}
	case '/':
		a.openPrompt("filter", "篩選目前資料夾", a.filter, "")
	case 'F':
		a.openPrompt("search", "遞迴搜尋檔名", a.searchText, "")
	case 'g':
		a.openPrompt("goto", "前往路徑", a.cwd, "")
	case 'b':
		a.favOverlay = true
		a.favCursor = 0
	case 'n':
		a.openPrompt("newfile", "新增檔案", "", "")
	case 'r':
		a.refresh()
		a.setMessage("已重新整理", false)
	case ':':
		a.openPrompt("shell", "在目前目錄執行指令", "", "")
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		a.jumpFavorite(int(key.Rune - '1'))
	}
}

func (a *App) toggleSelect(advance bool) {
	e := a.currentEntry()
	if e == nil {
		return
	}
	key := pathKey(e.Path)
	if a.selected[key] {
		delete(a.selected, key)
	} else {
		a.selected[key] = true
	}
	if advance {
		a.moveCursor(1)
	}
}

func (a *App) cycleSort() {
	order := []string{"name", "size", "date", "ext"}
	idx := 0
	for i, s := range order {
		if s == a.cfg.Sort {
			idx = i
			break
		}
	}
	a.cfg.Sort = order[(idx+1)%len(order)]
	a.save()
	a.refresh()
	a.setMessage("排序："+sortLabel(a.cfg.Sort), false)
}

func sortLabel(s string) string {
	switch s {
	case "size":
		return "大小"
	case "date":
		return "日期"
	case "ext":
		return "副檔名"
	default:
		return "名稱"
	}
}

func (a *App) openPrompt(kind, title, value, data string) {
	runes := []rune(value)
	a.prompt = &Prompt{Kind: kind, Title: title, Value: runes, Cursor: len(runes), Data: data}
}

func (a *App) handleChoiceKey(key Key) {
	c := a.choice
	switch key.Type {
	case KeyEscape:
		a.choice = nil
		a.setMessage("已取消", false)
		return
	case KeyLeft, KeyUp:
		if c.Index > 0 {
			c.Index--
		}
		return
	case KeyRight, KeyDown, KeyTab:
		if c.Index < len(c.Options)-1 {
			c.Index++
		}
		return
	case KeyEnter:
		action := c.Action
		idx := c.Index
		a.choice = nil
		if action != nil {
			action(idx)
		}
		return
	case KeyRune:
		for i, k := range c.Keys {
			if key.Rune == k {
				action := c.Action
				a.choice = nil
				if action != nil {
					action(i)
				}
				return
			}
		}
	}
}

func (a *App) handleFavOverlayKey(key Key) {
	switch key.Type {
	case KeyEscape, KeyTab:
		a.favOverlay = false
	case KeyUp:
		if a.favCursor > 0 {
			a.favCursor--
		}
	case KeyDown:
		if a.favCursor < len(a.cfg.Favorites)-1 {
			a.favCursor++
		}
	case KeyEnter:
		a.favOverlay = false
		a.jumpFavorite(a.favCursor)
	case KeyRune:
		switch key.Rune {
		case 'j':
			if a.favCursor < len(a.cfg.Favorites)-1 {
				a.favCursor++
			}
		case 'k':
			if a.favCursor > 0 {
				a.favCursor--
			}
		case 'q', 'b':
			a.favOverlay = false
		case 'Q':
			if a.favCursor >= 0 && a.favCursor < len(a.cfg.Favorites) {
				a.exitDir = a.cfg.Favorites[a.favCursor].Path
			}
			a.quit = true
		case '1', '2', '3', '4', '5', '6', '7', '8', '9':
			a.favOverlay = false
			a.jumpFavorite(int(key.Rune - '1'))
		}
	}
}

func (a *App) handlePromptKey(key Key) {
	p := a.prompt
	switch key.Type {
	case KeyEscape:
		a.prompt = nil
		a.setMessage("已取消", false)
		return
	case KeyEnter:
		value := strings.TrimSpace(string(p.Value))
		kind, data := p.Kind, p.Data
		a.prompt = nil
		a.submitPrompt(kind, value, data)
		return
	case KeyBackspace:
		if key.Alt {
			a.promptDeleteWord()
		} else if p.Cursor > 0 {
			p.Value = append(p.Value[:p.Cursor-1], p.Value[p.Cursor:]...)
			p.Cursor--
		}
		return
	case KeyDelete:
		if p.Cursor < len(p.Value) {
			p.Value = append(p.Value[:p.Cursor], p.Value[p.Cursor+1:]...)
		}
		return
	case KeyLeft:
		if p.Cursor > 0 {
			p.Cursor--
		}
		return
	case KeyRight:
		if p.Cursor < len(p.Value) {
			p.Cursor++
		}
		return
	case KeyHome:
		p.Cursor = 0
		return
	case KeyEnd:
		p.Cursor = len(p.Value)
		return
	case KeyTab:
		a.promptComplete()
		return
	case KeyPaste:
		text := strings.ReplaceAll(key.Text, "\r", " ")
		text = strings.ReplaceAll(text, "\n", " ")
		a.promptInsert(text)
		return
	case KeyRune:
		if key.Ctrl {
			switch key.Rune {
			case 'a':
				p.Cursor = 0
			case 'e':
				p.Cursor = len(p.Value)
			case 'k':
				p.Value = p.Value[:p.Cursor]
			case 'u':
				p.Value = p.Value[p.Cursor:]
				p.Cursor = 0
			case 'w':
				a.promptDeleteWord()
			case 'c':
				a.prompt = nil
				a.setMessage("已取消", false)
			}
			return
		}
		if key.Alt {
			return
		}
		a.promptInsert(string(key.Rune))
	}
}

func (a *App) promptInsert(text string) {
	p := a.prompt
	runes := []rune(sanitizeDisplay(text))
	// sanitizeDisplay escapes controls; for input we simply drop them.
	filtered := runes[:0]
	for _, r := range runes {
		if r >= 0x20 && r != 0x7f {
			filtered = append(filtered, r)
		}
	}
	p.Value = append(p.Value[:p.Cursor], append(filtered, p.Value[p.Cursor:]...)...)
	p.Cursor += len(filtered)
}

func (a *App) promptDeleteWord() {
	p := a.prompt
	i := p.Cursor
	for i > 0 && p.Value[i-1] == ' ' {
		i--
	}
	for i > 0 && p.Value[i-1] != ' ' && p.Value[i-1] != '/' && p.Value[i-1] != '\\' {
		i--
	}
	p.Value = append(p.Value[:i], p.Value[p.Cursor:]...)
	p.Cursor = i
}

func (a *App) promptComplete() {
	p := a.prompt
	if p.Kind != "goto" && p.Kind != "copyto" && p.Kind != "moveto" {
		return
	}
	value := string(p.Value[:p.Cursor])
	expanded := expandHome(value)
	dir := filepath.Dir(expanded)
	prefix := filepath.Base(expanded)
	if strings.HasSuffix(value, "/") || strings.HasSuffix(value, "\\") {
		dir = expanded
		prefix = ""
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(a.cwd, dir)
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var matches []string
	for _, de := range des {
		if strings.HasPrefix(strings.ToLower(de.Name()), strings.ToLower(prefix)) {
			name := de.Name()
			if de.IsDir() {
				name += string(filepath.Separator)
			}
			matches = append(matches, name)
		}
	}
	if len(matches) == 0 {
		return
	}
	common := matches[0]
	for _, m := range matches[1:] {
		common = commonPrefix(common, m)
	}
	if len(common) <= len(prefix) {
		a.setMessage("補全候選："+strings.Join(matches, "  "), false)
		return
	}
	completed := filepath.Join(dir, common)
	if strings.HasSuffix(common, string(filepath.Separator)) {
		completed += string(filepath.Separator)
	}
	rest := string(p.Value[p.Cursor:])
	p.Value = []rune(completed + rest)
	p.Cursor = len([]rune(completed))
}

func commonPrefix(a, b string) string {
	ra, rb := []rune(a), []rune(b)
	n := len(ra)
	if len(rb) < n {
		n = len(rb)
	}
	i := 0
	for i < n && ra[i] == rb[i] {
		i++
	}
	return string(ra[:i])
}

func (a *App) submitPrompt(kind, value, data string) {
	switch kind {
	case "goto":
		a.navigate(value, true)
	case "filter":
		a.filter = value
		a.searching = false
		a.cursor = 0
		a.loadEntries()
		if value != "" {
			a.setMessage("篩選："+value, false)
		}
	case "search":
		a.runSearch(value)
	case "rename":
		a.doRename(value)
	case "mkdir":
		a.doCreate(value, true)
	case "newfile":
		a.doCreate(value, false)
	case "copyto":
		a.copyMoveTo(value, false)
	case "moveto":
		a.copyMoveTo(value, true)
	case "favorite":
		a.doAddFavorite(value, data)
	case "favorite-rename":
		idx, _ := strconv.Atoi(data)
		if idx >= 0 && idx < len(a.cfg.Favorites) && value != "" {
			a.cfg.Favorites[idx].Name = value
			a.save()
			a.rebuildLeft()
		}
	case "shell":
		a.runShell(value)
	}
}
