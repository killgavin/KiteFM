package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (a *App) draw() {
	w, h, err := terminalSize()
	if err != nil || w < 20 || h < 8 {
		w, h = 80, 24
	}
	a.lastW, a.lastH = w, h
	c := NewCanvas(w, h, a.color)

	// Header
	c.Fill(0, 0, w, 1, styleHeader)
	header := " KiteFM │ " + a.cwd
	if a.searching {
		header += fmt.Sprintf(" │ 搜尋「%s」", a.searchText)
	} else if a.filter != "" {
		header += " │ 篩選「" + a.filter + "」"
	}
	c.Text(0, 0, w, header, styleHeader)
	count := fmt.Sprintf("%d 個項目 ", len(a.entries))
	c.Text(w-stringWidth(count), 0, stringWidth(count), count, styleHeader)

	bodyY := 1
	bodyH := h - 3 // header + status + hint
	if bodyH < 1 {
		bodyH = 1
	}

	leftW := 0
	if w >= 72 {
		leftW = w / 4
		if leftW < 20 {
			leftW = 20
		}
		if leftW > 32 {
			leftW = 32
		}
	}
	previewW := 0
	if a.cfg.Preview && w >= 110 {
		previewW = w * 35 / 100
		if previewW < 30 {
			previewW = 30
		}
		if previewW > 52 {
			previewW = 52
		}
	}
	mainX := 0
	if leftW > 0 {
		a.drawLeft(c, 0, bodyY, leftW, bodyH)
		c.VLine(leftW, bodyY, bodyH, styleBorder)
		mainX = leftW + 1
	}
	mainW := w - mainX - previewW
	if previewW > 0 {
		mainW--
	}
	if mainW < 10 {
		mainW = 10
	}
	a.drawMain(c, mainX, bodyY, mainW, bodyH)
	if previewW > 0 {
		px := mainX + mainW
		c.VLine(px, bodyY, bodyH, styleBorder)
		a.drawPreview(c, px+1, bodyY, previewW, bodyH)
	}

	// Status + hint
	statusY := h - 2
	c.Fill(0, statusY, w, 1, styleStatus)
	status := a.statusText()
	style := styleStatus
	if a.messageErr {
		style = Style{Fg: 203, Bg: 238, Bold: true}
	}
	c.Text(0, statusY, w, " "+status, style)
	hint := " Tab 切換  Enter 開啟  Backspace 上一層  / 篩選  F 搜尋  Ctrl+D 常用  y/x/p 複製剪下貼上  ? 說明  q 離開  Q 切到游標目錄離開"
	c.Text(0, h-1, w, hint, styleHidden)

	if a.favOverlay {
		a.drawFavOverlay(c, w, h)
	}
	if a.help {
		a.drawHelp(c, w, h)
	}
	if a.confirm != nil {
		a.drawDialog(c, w, h, a.confirm.Title, a.confirm.Body, "y / Enter 確定    n / Esc 取消")
	}
	if a.choice != nil {
		a.drawChoice(c, w, h)
	}
	if a.progress != nil {
		a.drawProgress(c, w, h)
	}
	if a.prompt != nil {
		a.drawPrompt(c, w, h)
	}

	out := c.Render()
	if a.prompt != nil {
		out += fmt.Sprintf("\x1b[%d;%dH\x1b[?25h", a.promptY+1, a.promptX+1)
	} else {
		out += "\x1b[?25l"
	}
	fmt.Fprint(os.Stdout, out)
}

func (a *App) statusText() string {
	if a.message != "" {
		return a.message
	}
	parts := []string{}
	if e := a.currentEntry(); e != nil {
		parts = append(parts, e.Name)
		if e.IsLink && e.LinkTarget != "" {
			parts = append(parts, "→ "+e.LinkTarget)
		}
		if !e.IsDir {
			parts = append(parts, formatSize(e.Size))
		}
		parts = append(parts, formatTime(e.ModTime))
	}
	if len(a.selected) > 0 {
		parts = append(parts, fmt.Sprintf("已選 %d", len(a.selected)))
	}
	if len(a.clipboard) > 0 {
		verb := "複製"
		if a.clipCut {
			verb = "剪下"
		}
		parts = append(parts, fmt.Sprintf("剪貼簿 %s %d", verb, len(a.clipboard)))
	}
	parts = append(parts, "排序 "+sortLabel(a.cfg.Sort))
	if a.cfg.ShowHidden {
		parts = append(parts, "顯示隱藏")
	}
	return strings.Join(parts, " │ ")
}

func (a *App) drawLeft(c *Canvas, x, y, w, h int) {
	if a.leftCursor < a.leftOffset {
		a.leftOffset = a.leftCursor
	}
	if a.leftCursor >= a.leftOffset+h {
		a.leftOffset = a.leftCursor - h + 1
	}
	for row := 0; row < h; row++ {
		idx := a.leftOffset + row
		if idx >= len(a.leftItems) {
			break
		}
		item := a.leftItems[idx]
		if item.Header {
			c.Text(x, y+row, w, " "+item.Label, styleSection)
			continue
		}
		label := "  " + item.Label
		if item.Kind == "favorite" && item.FavIndex < 9 {
			label = fmt.Sprintf(" %d %s", item.FavIndex+1, item.Label)
		}
		style := styleDefault
		if samePath(item.Path, a.cwd) {
			style = Style{Fg: 81, Bg: -1, Bold: true}
		}
		if idx == a.leftCursor && a.focus == focusLeft {
			c.Fill(x, y+row, w, 1, styleSelected)
			style = styleSelected
		} else if idx == a.leftCursor {
			style = Style{Fg: -1, Bg: 238}
			c.Fill(x, y+row, w, 1, style)
		}
		c.Text(x, y+row, w, label, style)
	}
}

func (a *App) drawMain(c *Canvas, x, y, w, h int) {
	// Column header
	showType := w >= 64
	showDate := w >= 48
	sizeW, dateW, typeW := 10, 17, 11
	nameW := w - sizeW - 3
	if showDate {
		nameW -= dateW + 1
	}
	if showType {
		nameW -= typeW + 1
	}
	if nameW < 12 {
		nameW = 12
	}
	hdr := styleSection
	c.Text(x, y, nameW, "  名稱", hdr)
	cx := x + nameW + 1
	c.Text(cx, y, sizeW, padLeft("大小", sizeW), hdr)
	cx += sizeW + 1
	if showDate {
		c.Text(cx, y, dateW, "修改日期", hdr)
		cx += dateW + 1
	}
	if showType {
		c.Text(cx, y, typeW, "類型", hdr)
	}

	listH := h - 1
	if listH < 1 {
		return
	}
	if a.cursor < a.offset {
		a.offset = a.cursor
	}
	if a.cursor >= a.offset+listH {
		a.offset = a.cursor - listH + 1
	}
	if len(a.entries) == 0 {
		c.Text(x+2, y+1, w-2, "（沒有項目）", styleHidden)
		return
	}
	for row := 0; row < listH; row++ {
		idx := a.offset + row
		if idx >= len(a.entries) {
			break
		}
		e := a.entries[idx]
		ry := y + 1 + row
		style := styleDefault
		switch {
		case e.Hidden:
			style = styleHidden
		case e.IsLink:
			style = styleLink
		case e.IsDir:
			style = styleDir
		}
		if idx == a.cursor && a.focus == focusRight {
			c.Fill(x, ry, w, 1, styleSelected)
			style = styleSelected
		} else if idx == a.cursor {
			style = Style{Fg: -1, Bg: 238}
			c.Fill(x, ry, w, 1, style)
		}
		mark := " "
		markStyle := style
		if a.selected[pathKey(e.Path)] {
			mark = "●"
			if idx != a.cursor {
				markStyle = styleMarked
			}
		}
		c.Text(x, ry, 1, mark, markStyle)
		icon := "·"
		if e.IsDir {
			icon = "▸"
		} else if e.IsLink {
			icon = "↪"
		}
		name := e.Name
		if e.IsDir {
			name += "/"
		}
		if a.searching {
			if rel, err := filepath.Rel(a.searchRoot, e.Path); err == nil {
				name = rel
				if e.IsDir {
					name += "/"
				}
			}
		}
		c.Text(x+1, ry, nameW-1, icon+" "+name, style)
		cx := x + nameW + 1
		size := "-"
		if !e.IsDir {
			size = formatSize(e.Size)
		}
		c.Text(cx, ry, sizeW, padLeft(size, sizeW), style)
		cx += sizeW + 1
		if showDate {
			c.Text(cx, ry, dateW, formatTime(e.ModTime), style)
			cx += dateW + 1
		}
		if showType {
			c.Text(cx, ry, typeW, entryType(e), style)
		}
	}
}

func entryType(e Entry) string {
	if e.IsLink {
		return "連結"
	}
	if e.IsDir {
		return "資料夾"
	}
	ext := strings.TrimPrefix(filepath.Ext(e.Name), ".")
	if ext == "" {
		return "檔案"
	}
	return strings.ToUpper(ext)
}

func padLeft(s string, w int) string {
	if gap := w - stringWidth(s); gap > 0 {
		return strings.Repeat(" ", gap) + s
	}
	return truncateWidth(s, w)
}

func (a *App) drawPreview(c *Canvas, x, y, w, h int) {
	e := a.currentEntry()
	if e == nil {
		c.Text(x, y, w, "預覽", styleSection)
		return
	}
	c.Text(x, y, w, "預覽 "+e.Name, styleSection)
	if a.previewPath != e.Path {
		text, err := readPreview(e.Path, 64*1024)
		if err != nil {
			text = "無法預覽：" + err.Error()
		}
		a.previewPath = e.Path
		a.previewText = text
	}
	lines := strings.Split(a.previewText, "\n")
	for row := 0; row < h-1 && row < len(lines); row++ {
		c.Text(x, y+1+row, w, strings.ReplaceAll(lines[row], "\t", "  "), styleDefault)
	}
}

func (a *App) dialogRect(w, h, dw, dh int) (int, int) {
	if dw > w-2 {
		dw = w - 2
	}
	if dh > h-2 {
		dh = h - 2
	}
	return (w - dw) / 2, (h - dh) / 2
}

func (a *App) drawDialog(c *Canvas, w, h int, title, body, footer string) {
	dw := 64
	if dw > w-4 {
		dw = w - 4
	}
	lines := wrapText(body, dw-4)
	dh := len(lines) + 5
	x, y := a.dialogRect(w, h, dw, dh)
	c.Fill(x, y, dw, dh, styleDefault)
	c.Box(x, y, dw, dh, styleBorder)
	c.Text(x+2, y+1, dw-4, title, styleSection)
	for i, line := range lines {
		c.Text(x+2, y+2+i, dw-4, line, styleDefault)
	}
	c.Text(x+2, y+dh-2, dw-4, footer, styleHidden)
}

func (a *App) drawChoice(c *Canvas, w, h int) {
	ch := a.choice
	dw := 64
	if dw > w-4 {
		dw = w - 4
	}
	lines := wrapText(ch.Body, dw-4)
	dh := len(lines) + 6
	x, y := a.dialogRect(w, h, dw, dh)
	c.Fill(x, y, dw, dh, styleDefault)
	c.Box(x, y, dw, dh, styleBorder)
	c.Text(x+2, y+1, dw-4, ch.Title, styleSection)
	for i, line := range lines {
		c.Text(x+2, y+2+i, dw-4, line, styleDefault)
	}
	ox := x + 2
	oy := y + dh - 3
	for i, opt := range ch.Options {
		style := styleDefault
		label := " " + opt + " "
		if i == ch.Index {
			style = styleSelected
			c.Fill(ox, oy, stringWidth(label), 1, style)
		}
		c.Text(ox, oy, stringWidth(label), label, style)
		ox += stringWidth(label) + 2
	}
	c.Text(x+2, y+dh-2, dw-4, "←→ 選擇  Enter 確定  Esc 取消", styleHidden)
}

func (a *App) drawProgress(c *Canvas, w, h int) {
	p := a.progress
	dw := 64
	if dw > w-4 {
		dw = w - 4
	}
	dh := 7
	x, y := a.dialogRect(w, h, dw, dh)
	c.Fill(x, y, dw, dh, styleDefault)
	c.Box(x, y, dw, dh, styleBorder)
	c.Text(x+2, y+1, dw-4, p.Label+"中…（Esc 取消）", styleSection)
	c.Text(x+2, y+2, dw-4, p.Current, styleDefault)
	barW := dw - 4
	filled := 0
	label := ""
	if p.Total > 0 {
		filled = int(p.Done * int64(barW) / p.Total)
		if filled > barW {
			filled = barW
		}
		label = fmt.Sprintf("%s / %s", formatSize(p.Done), formatSize(p.Total))
	} else {
		label = formatSize(p.Done)
	}
	c.Text(x+2, y+3, barW, strings.Repeat("█", filled)+strings.Repeat("░", barW-filled), styleDir)
	c.Text(x+2, y+4, dw-4, label, styleHidden)
}

func (a *App) drawPrompt(c *Canvas, w, h int) {
	p := a.prompt
	dw := 72
	if dw > w-4 {
		dw = w - 4
	}
	dh := 5
	x, y := a.dialogRect(w, h, dw, dh)
	c.Fill(x, y, dw, dh, styleDefault)
	c.Box(x, y, dw, dh, stylePrompt)
	c.Text(x+2, y+1, dw-4, p.Title, styleSection)
	value := string(p.Value)
	innerW := dw - 4
	// Scroll so the cursor stays visible.
	cursorW := stringWidth(string(p.Value[:p.Cursor]))
	start := 0
	if cursorW >= innerW {
		start = cursorW - innerW + 1
	}
	display := truncateWidth(dropWidth(value, start), innerW)
	c.Text(x+2, y+2, innerW, display, styleDefault)
	a.promptX = x + 2 + (cursorW - start)
	a.promptY = y + 2
	c.Text(x+2, y+3, dw-4, "Enter 確定  Esc 取消  Tab 補全路徑", styleHidden)
}

func dropWidth(s string, n int) string {
	w := 0
	for i, r := range s {
		if w >= n {
			return s[i:]
		}
		w += runeWidth(r)
	}
	return ""
}

func (a *App) drawFavOverlay(c *Canvas, w, h int) {
	dw := 48
	if dw > w-4 {
		dw = w - 4
	}
	dh := len(a.cfg.Favorites) + 4
	if dh > h-4 {
		dh = h - 4
	}
	x, y := a.dialogRect(w, h, dw, dh)
	c.Fill(x, y, dw, dh, styleDefault)
	c.Box(x, y, dw, dh, styleBorder)
	c.Text(x+2, y+1, dw-4, "常用路徑", styleSection)
	for i, f := range a.cfg.Favorites {
		if y+2+i >= y+dh-1 {
			break
		}
		style := styleDefault
		if i == a.favCursor {
			style = styleSelected
			c.Fill(x+1, y+2+i, dw-2, 1, style)
		}
		c.Text(x+2, y+2+i, dw-4, fmt.Sprintf("%d %s  %s", i+1, f.Name, f.Path), style)
	}
}

var helpLines = []string{
	"KiteFM 快捷鍵",
	"",
	"移動",
	"  ↑↓ / j k          上下移動",
	"  PageUp/PageDown   翻頁",
	"  Home / End        第一個 / 最後一個",
	"  Enter             進入資料夾或開啟檔案",
	"  → / l             進入資料夾",
	"  Backspace / ← / h 回上一層",
	"  Alt+← / Alt+→     後退 / 前進",
	"  Tab               切換左側導覽與檔案清單",
	"  Ctrl+L / g        輸入路徑前往（Tab 補全）",
	"  1-9               跳到常用路徑",
	"  b                 常用路徑清單",
	"",
	"常用路徑",
	"  Ctrl+D            把目前目錄加入常用路徑",
	"  左側 F2           常用路徑改名",
	"  左側 Delete       移除常用路徑",
	"  左側 Ctrl+↑↓      調整順序",
	"",
	"檢視",
	"  / 或 Ctrl+F       篩選目前資料夾",
	"  F                 遞迴搜尋檔名",
	"  o / O             切換排序 / 反轉排序",
	"  .                 顯示或隱藏隱藏檔",
	"  v / F3            文字預覽開關",
	"  r / Ctrl+R        重新整理",
	"  Esc               清除選取、篩選或搜尋",
	"",
	"檔案操作",
	"  Space / Insert    多選",
	"  Ctrl+A            全選",
	"  y / x / p         複製 / 剪下 / 貼上",
	"  F5 / F6           複製到 / 移動到指定目錄",
	"  F2                改名",
	"  F7 / n            新增資料夾 / 新增檔案",
	"  Delete / F8       移到回收區",
	"  Shift+Delete      永久刪除",
	"  u                 復原上次刪除",
	"  T                 清空回收區",
	"  e                 用編輯器開啟",
	"  :                 在目前目錄執行 shell 指令",
	"",
	"  ? 說明    q / Ctrl+C 離開",
	"  Q         離開並讓 shell 切到游標所指目錄（需 wrapper）",
}

func (a *App) drawHelp(c *Canvas, w, h int) {
	dw := 64
	if dw > w-4 {
		dw = w - 4
	}
	dh := h - 4
	x, y := a.dialogRect(w, h, dw, dh)
	c.Fill(x, y, dw, dh, styleDefault)
	c.Box(x, y, dw, dh, styleBorder)
	maxOff := len(helpLines) - (dh - 3)
	if maxOff < 0 {
		maxOff = 0
	}
	if a.helpOff > maxOff {
		a.helpOff = maxOff
	}
	for row := 0; row < dh-3; row++ {
		idx := a.helpOff + row
		if idx >= len(helpLines) {
			break
		}
		style := styleDefault
		if idx == 0 {
			style = styleSection
		}
		c.Text(x+2, y+1+row, dw-4, helpLines[idx], style)
	}
	c.Text(x+2, y+dh-2, dw-4, "↑↓ 捲動  Esc / q 關閉", styleHidden)
}

func wrapText(s string, width int) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		if stringWidth(para) <= width {
			out = append(out, para)
			continue
		}
		line := ""
		for _, r := range para {
			if stringWidth(line)+runeWidth(r) > width {
				out = append(out, line)
				line = ""
			}
			line += string(r)
		}
		if line != "" {
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		out = []string{""}
	}
	return out
}
