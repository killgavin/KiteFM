package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (a *App) openCurrent() {
	e := a.currentEntry()
	if e == nil {
		return
	}
	if e.IsDir {
		a.navigate(e.Path, true)
		return
	}
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		if isBinaryFile(e.Path) {
			a.setMessage("二進位檔不直接開啟；按 e 可強制用編輯器開啟", true)
			return
		}
		a.editPath(e.Path)
		return
	}
	if err := openWithDefaultApp(e.Path); err != nil {
		a.setMessage("開啟失敗："+err.Error()+"（可按 e 編輯）", true)
		return
	}
	a.setMessage("已開啟 "+e.Name, false)
}

func (a *App) editCurrent() {
	e := a.currentEntry()
	if e == nil || e.IsDir {
		return
	}
	a.editPath(e.Path)
}

func editorCommand(path string) *exec.Cmd {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = defaultEditor()
	}
	parts := strings.Fields(editor)
	if len(parts) == 0 {
		parts = []string{defaultEditor()}
	}
	args := append(parts[1:], path)
	return exec.Command(parts[0], args...)
}

func (a *App) suspendAndRun(cmd *exec.Cmd, waitEnter bool) error {
	a.exitScreen()
	_ = a.restore()
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	if waitEnter {
		fmt.Fprint(os.Stdout, "\n[按 Enter 返回 KiteFM]")
		var line string
		_, _ = fmt.Scanln(&line)
	}
	restore, rerr := enableRawMode()
	if rerr == nil {
		a.restore = restore
	}
	a.enterScreen()
	a.lastW, a.lastH = 0, 0
	return err
}

func (a *App) editPath(path string) {
	if err := a.suspendAndRun(editorCommand(path), false); err != nil {
		a.setMessage("編輯器結束："+err.Error(), true)
	} else {
		a.setMessage("已編輯 "+filepath.Base(path), false)
	}
	a.refresh()
}

func (a *App) runShell(command string) {
	if strings.TrimSpace(command) == "" {
		return
	}
	cmd := shellCommand(command, a.cwd)
	if err := a.suspendAndRun(cmd, true); err != nil {
		a.setMessage("指令結束："+err.Error(), true)
	} else {
		a.setMessage("指令完成", false)
	}
	a.refresh()
}

func (a *App) runSearch(query string) {
	if strings.TrimSpace(query) == "" {
		return
	}
	a.cancelOp = false
	a.progress = &Progress{Label: "搜尋", Current: a.cwd}
	a.draw()
	entries, truncated, err := searchEntries(a.cwd, query, a.cfg.ShowHidden, 5000, func() bool {
		return a.pollCancel()
	})
	a.progress = nil
	if err != nil {
		a.setMessage("搜尋失敗："+err.Error(), true)
		return
	}
	a.searching = true
	a.searchRoot = a.cwd
	a.searchText = query
	a.entries = entries
	a.cursor = 0
	a.offset = 0
	a.selected = map[string]bool{}
	msg := fmt.Sprintf("搜尋「%s」：%d 筆", query, len(entries))
	if truncated {
		msg += "（已達 5000 筆上限）"
	}
	a.setMessage(msg, false)
}

// pollCancel drains pending input during a synchronous operation. Esc cancels;
// other keys are queued and processed after the operation finishes.
func (a *App) pollCancel() bool {
	for {
		select {
		case chunk := <-a.rawChan:
			if chunk == nil {
				a.cancelOp = true
				return true
			}
			for _, key := range a.parser.feed(chunk) {
				if key.Type == KeyEscape {
					a.cancelOp = true
				} else {
					a.queuedKeys = append(a.queuedKeys, key)
				}
			}
		default:
			return a.cancelOp
		}
	}
}

func (a *App) reportProgress(p Progress) {
	a.progress = &p
	if time.Since(a.lastDraw) < 50*time.Millisecond && p.Done < p.Total {
		return
	}
	a.lastDraw = time.Now()
	a.draw()
}

func (a *App) finishOp(label string, errs []error) {
	a.progress = nil
	a.cancelOp = false
	a.selected = map[string]bool{}
	a.refresh()
	if len(errs) == 0 {
		a.setMessage(label+"完成", false)
		return
	}
	msg := fmt.Sprintf("%s有 %d 個錯誤：%s", label, len(errs), errs[0].Error())
	a.setMessage(msg, true)
}

func (a *App) setClipboard(cut bool) {
	paths := a.selectedPaths()
	if len(paths) == 0 {
		return
	}
	a.clipboard = paths
	a.clipCut = cut
	verb := "複製"
	if cut {
		verb = "剪下"
	}
	a.setMessage(fmt.Sprintf("已%s %d 個項目，按 p 貼上", verb, len(paths)), false)
}

func (a *App) pasteClipboard() {
	if len(a.clipboard) == 0 {
		a.setMessage("剪貼簿是空的", true)
		return
	}
	a.startCopyMove(a.clipboard, a.cwd, a.clipCut, func() {
		a.clipboard = nil
		a.clipCut = false
	})
}

func (a *App) copyMovePrompt(move bool) {
	if len(a.selectedPaths()) == 0 {
		return
	}
	kind, title := "copyto", "複製到目錄"
	if move {
		kind, title = "moveto", "移動到目錄"
	}
	a.openPrompt(kind, title, a.cwd, "")
}

func (a *App) copyMoveTo(dest string, move bool) {
	expanded, err := expandPath(dest, a.cwd)
	if err != nil {
		a.setMessage(err.Error(), true)
		return
	}
	if st, err := os.Stat(expanded); err != nil {
		if err := os.MkdirAll(expanded, 0o755); err != nil {
			a.setMessage("無法建立目標目錄："+err.Error(), true)
			return
		}
	} else if !st.IsDir() {
		a.setMessage("目標不是目錄："+expanded, true)
		return
	}
	a.startCopyMove(a.selectedPaths(), expanded, move, nil)
}

func (a *App) startCopyMove(paths []string, destDir string, move bool, onSuccess func()) {
	if len(paths) == 0 {
		return
	}
	conflicts := 0
	for _, src := range paths {
		dst := filepath.Join(destDir, filepath.Base(src))
		if samePath(src, dst) {
			continue
		}
		if _, err := os.Lstat(dst); err == nil {
			conflicts++
		}
	}
	run := func(policy ConflictPolicy) {
		a.cancelOp = false
		label := "複製"
		if move {
			label = "移動"
		}
		a.progress = &Progress{Label: label}
		a.draw()
		errs := copyOrMove(paths, destDir, move, policy, a.reportProgress, a.pollCancel)
		if len(errs) == 0 && onSuccess != nil {
			onSuccess()
		}
		a.finishOp(label, errs)
	}
	if conflicts == 0 {
		run(PolicyOverwrite)
		return
	}
	a.choice = &Choice{
		Title:   "目標已存在",
		Body:    fmt.Sprintf("有 %d 個項目與目標同名，要如何處理？", conflicts),
		Options: []string{"覆寫 (o)", "略過 (s)", "自動改名 (r)"},
		Keys:    []rune{'o', 's', 'r'},
		Action: func(idx int) {
			policies := []ConflictPolicy{PolicyOverwrite, PolicySkip, PolicyRename}
			run(policies[idx])
		},
	}
}

func (a *App) deleteToTrash() {
	paths := a.selectedPaths()
	if len(paths) == 0 {
		return
	}
	a.cancelOp = false
	a.progress = &Progress{Label: "移到回收區"}
	a.draw()
	records, errs := moveToTrash(paths, a.configPath, a.reportProgress, a.pollCancel)
	if len(records) > 0 {
		a.undo = records
	}
	a.finishOp("刪除", errs)
	if len(errs) == 0 {
		a.setMessage(fmt.Sprintf("已移到回收區 %d 個項目，按 u 復原", len(records)), false)
	}
}

func (a *App) deletePermanent() {
	paths := a.selectedPaths()
	if len(paths) == 0 {
		return
	}
	for _, p := range paths {
		if isProtectedPath(p, a.configPath) {
			a.setMessage("受保護路徑，拒絕刪除："+p, true)
			return
		}
	}
	a.confirm = &Confirm{
		Title: "永久刪除",
		Body:  fmt.Sprintf("確定永久刪除 %d 個項目？此動作無法復原。", len(paths)),
		Action: func() {
			var errs []error
			for _, p := range paths {
				if err := os.RemoveAll(p); err != nil {
					errs = append(errs, err)
				}
			}
			a.finishOp("永久刪除", errs)
		},
	}
}

func (a *App) undoDelete() {
	if len(a.undo) == 0 {
		a.setMessage("沒有可復原的刪除", true)
		return
	}
	errs := restoreTrash(a.undo)
	a.undo = nil
	a.finishOp("復原刪除", errs)
}

func (a *App) emptyTrash() {
	dir := trashDir(a.configPath)
	a.confirm = &Confirm{
		Title: "清空回收區",
		Body:  "確定永久刪除回收區內所有項目？\n" + dir,
		Action: func() {
			if err := os.RemoveAll(dir); err != nil {
				a.setMessage("清空失敗："+err.Error(), true)
				return
			}
			a.undo = nil
			a.setMessage("回收區已清空", false)
		},
	}
}

func (a *App) renamePrompt() {
	e := a.currentEntry()
	if e == nil {
		return
	}
	a.openPrompt("rename", "改名", e.Name, e.Path)
}

func (a *App) doRename(newName string) {
	e := a.currentEntry()
	if e == nil {
		return
	}
	if err := validateName(newName); err != nil {
		a.setMessage(err.Error(), true)
		return
	}
	dst := filepath.Join(filepath.Dir(e.Path), newName)
	if samePath(e.Path, dst) {
		return
	}
	if _, err := os.Lstat(dst); err == nil {
		a.setMessage("目標已存在："+newName, true)
		return
	}
	if err := os.Rename(e.Path, dst); err != nil {
		a.setMessage("改名失敗："+err.Error(), true)
		return
	}
	a.refresh()
	// Keep the cursor on the renamed entry.
	for i, entry := range a.entries {
		if samePath(entry.Path, dst) {
			a.cursor = i
			break
		}
	}
	a.setMessage("已改名為 "+newName, false)
}

func (a *App) doCreate(name string, isDir bool) {
	if err := validateName(name); err != nil {
		a.setMessage(err.Error(), true)
		return
	}
	path := filepath.Join(a.cwd, name)
	if _, err := os.Lstat(path); err == nil {
		a.setMessage("已存在："+name, true)
		return
	}
	var err error
	if isDir {
		err = os.Mkdir(path, 0o755)
	} else {
		var f *os.File
		f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			err = f.Close()
		}
	}
	if err != nil {
		a.setMessage("建立失敗："+err.Error(), true)
		return
	}
	a.refresh()
	for i, entry := range a.entries {
		if samePath(entry.Path, path) {
			a.cursor = i
			break
		}
	}
	a.setMessage("已建立 "+name, false)
}

func (a *App) addFavoritePrompt() {
	name := filepath.Base(a.cwd)
	if name == string(filepath.Separator) || name == "." {
		name = a.cwd
	}
	a.openPrompt("favorite", "加入常用路徑（名稱）", name, a.cwd)
}

func (a *App) doAddFavorite(name, path string) {
	if name == "" {
		name = filepath.Base(path)
	}
	for i, f := range a.cfg.Favorites {
		if samePath(f.Path, path) {
			a.cfg.Favorites[i].Name = name
			a.save()
			a.rebuildLeft()
			a.setMessage("常用路徑已更新："+name, false)
			return
		}
	}
	a.cfg.Favorites = append(a.cfg.Favorites, Favorite{Name: name, Path: path})
	a.save()
	a.rebuildLeft()
	a.setMessage("已加入常用路徑："+name, false)
}

func (a *App) removeFavorite() {
	if a.leftCursor < 0 || a.leftCursor >= len(a.leftItems) {
		return
	}
	item := a.leftItems[a.leftCursor]
	if item.Kind != "favorite" || item.FavIndex < 0 || item.FavIndex >= len(a.cfg.Favorites) {
		a.setMessage("只有常用路徑可以移除", true)
		return
	}
	name := a.cfg.Favorites[item.FavIndex].Name
	a.cfg.Favorites = append(a.cfg.Favorites[:item.FavIndex], a.cfg.Favorites[item.FavIndex+1:]...)
	a.save()
	a.rebuildLeft()
	a.setMessage("已移除常用路徑："+name, false)
}

func (a *App) renameFavoritePrompt() {
	if a.leftCursor < 0 || a.leftCursor >= len(a.leftItems) {
		return
	}
	item := a.leftItems[a.leftCursor]
	if item.Kind != "favorite" {
		return
	}
	a.openPrompt("favorite-rename", "常用路徑改名", item.Label, fmt.Sprintf("%d", item.FavIndex))
}

func (a *App) reorderFavorite(delta int) {
	if a.leftCursor < 0 || a.leftCursor >= len(a.leftItems) {
		return
	}
	item := a.leftItems[a.leftCursor]
	if item.Kind != "favorite" {
		return
	}
	i := item.FavIndex
	j := i + delta
	if j < 0 || j >= len(a.cfg.Favorites) {
		return
	}
	a.cfg.Favorites[i], a.cfg.Favorites[j] = a.cfg.Favorites[j], a.cfg.Favorites[i]
	a.save()
	a.rebuildLeft()
	// Follow the moved favorite.
	for idx, it := range a.leftItems {
		if it.Kind == "favorite" && it.FavIndex == j {
			a.leftCursor = idx
			break
		}
	}
}
