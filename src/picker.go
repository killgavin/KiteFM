package main

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// picker is the project selection list: type to filter, Enter to jump,
// Esc to cancel and stay where you are. It deliberately has no editing or
// file operations; registration is done with kitefm add/update/remove.
type picker struct {
	projects []Project
	query    []rune
	cursor   int
	message  string
	color    bool
}

func newPicker(projects []Project, initialQuery string, color bool) *picker {
	return &picker{projects: projects, query: []rune(initialQuery), color: color}
}

func (p *picker) filtered() []Project {
	return matchProjects(p.projects, string(p.query))
}

// handleKey applies one key. done=true means the picker should close;
// selected is non-nil when the user chose a project to jump to.
func (p *picker) handleKey(key Key) (done bool, selected *Project) {
	matches := p.filtered()
	switch key.Type {
	case KeyEscape:
		return true, nil
	case KeyEnter:
		if len(matches) == 0 {
			return false, nil
		}
		proj := matches[p.cursor]
		if !projectExists(proj) {
			p.message = fmt.Sprintf("路徑不存在：%s（搬家後用 kitefm update %s 更新）", proj.Path, proj.Name)
			return false, nil
		}
		return true, &proj
	case KeyUp:
		if p.cursor > 0 {
			p.cursor--
		}
	case KeyDown:
		if p.cursor < len(matches)-1 {
			p.cursor++
		}
	case KeyPageUp:
		p.cursor -= 10
		if p.cursor < 0 {
			p.cursor = 0
		}
	case KeyPageDown:
		p.cursor += 10
		if p.cursor > len(matches)-1 {
			p.cursor = len(matches) - 1
		}
		if p.cursor < 0 {
			p.cursor = 0
		}
	case KeyHome:
		p.cursor = 0
	case KeyEnd:
		if len(matches) > 0 {
			p.cursor = len(matches) - 1
		}
	case KeyBackspace:
		if len(p.query) > 0 {
			p.query = p.query[:len(p.query)-1]
			p.cursor = 0
			p.message = ""
		}
	case KeyPaste:
		for _, r := range key.Text {
			if r >= 0x20 && r != 0x7f {
				p.query = append(p.query, r)
			}
		}
		p.cursor = 0
		p.message = ""
	case KeyRune:
		if key.Ctrl {
			switch key.Rune {
			case 'c':
				return true, nil
			case 'u':
				p.query = nil
				p.cursor = 0
				p.message = ""
			}
			return false, nil
		}
		if key.Alt {
			return false, nil
		}
		p.query = append(p.query, key.Rune)
		p.cursor = 0
		p.message = ""
	}
	return false, nil
}

// render draws the whole picker as one frame. Kept separate from the
// terminal loop so tests can assert what the user actually sees.
func (p *picker) render(width, height int) string {
	if width < 20 {
		width = 20
	}
	if height < 6 {
		height = 6
	}
	matches := p.filtered()
	nameWidth := 0
	for _, proj := range matches {
		if w := stringWidth(proj.Name); w > nameWidth {
			nameWidth = w
		}
	}
	if nameWidth > 28 {
		nameWidth = 28
	}

	var b strings.Builder
	b.WriteString("\x1b[H")
	line := func(s string) {
		b.WriteString(truncateWidth(s, width))
		b.WriteString("\x1b[K\r\n")
	}
	line("KiteFM 專案跳轉")
	line("> " + string(p.query))

	rows := height - 4
	start := 0
	if p.cursor >= rows {
		start = p.cursor - rows + 1
	}
	if len(matches) == 0 {
		if len(p.projects) == 0 {
			line("  尚無登記專案。在專案資料夾執行 kitefm add 即可登記。")
		} else {
			line("  沒有符合的專案，Backspace 修改關鍵字。")
		}
		for i := 1; i < rows; i++ {
			line("")
		}
	} else {
		for i := 0; i < rows; i++ {
			idx := start + i
			if idx >= len(matches) {
				line("")
				continue
			}
			proj := matches[idx]
			marker := "  "
			if idx == p.cursor {
				marker = "> "
			}
			missing := ""
			if !projectExists(proj) {
				missing = "  [不存在]"
			}
			text := marker + padWidth(sanitizeDisplay(proj.Name), nameWidth) + "  " + sanitizeDisplay(proj.Path) + missing
			if idx == p.cursor && p.color {
				text = "\x1b[7m" + truncateWidth(text, width) + "\x1b[0m"
				b.WriteString(text)
				b.WriteString("\x1b[K\r\n")
			} else {
				line(text)
			}
		}
	}
	if p.message != "" {
		line(p.message)
	} else {
		line("")
	}
	line("↑↓ 選擇  Enter 跳轉  Esc 取消  輸入關鍵字篩選")
	return b.String()
}

func runPicker(projects []Project, initialQuery string, color bool) (*Project, error) {
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		return nil, fmt.Errorf("需要在互動終端機中選擇專案（或用 kitefm list 查看、kitefm <關鍵字> 直接跳）")
	}
	restore, err := enableRawMode()
	if err != nil {
		return nil, fmt.Errorf("無法切換終端機模式：%w", err)
	}
	fmt.Fprint(os.Stdout, "\x1b[?1049h\x1b[?25l\x1b[?2004h\x1b[2J")
	defer func() {
		fmt.Fprint(os.Stdout, "\x1b[?2004l\x1b[?25h\x1b[?1049l")
		_ = restore()
	}()

	rawChan := make(chan []byte, 16)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				rawChan <- chunk
			}
			if err != nil {
				rawChan <- nil
				return
			}
		}
	}()

	p := newPicker(projects, initialQuery, color)
	var parser keyParser
	draw := func() {
		w, h, err := terminalSize()
		if err != nil || w <= 0 || h <= 0 {
			w, h = 80, 24
		}
		fmt.Fprint(os.Stdout, p.render(w, h))
	}
	draw()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	lastW, lastH := 0, 0
	for {
		select {
		case chunk := <-rawChan:
			if chunk == nil {
				return nil, nil
			}
			for _, key := range parser.feed(chunk) {
				if done, selected := p.handleKey(key); done {
					return selected, nil
				}
			}
			draw()
		case <-ticker.C:
			if !parser.pendingAt.IsZero() && time.Since(parser.pendingAt) > 40*time.Millisecond {
				for _, key := range parser.flushEscape() {
					if done, selected := p.handleKey(key); done {
						return selected, nil
					}
				}
				draw()
			}
			if w, h, err := terminalSize(); err == nil && (w != lastW || h != lastH) {
				lastW, lastH = w, h
				draw()
			}
		}
	}
}
