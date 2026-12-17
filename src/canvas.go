package main

import (
	"fmt"
	"strings"
)

type Style struct {
	Fg      int // 256-color foreground, -1 = default
	Bg      int
	Bold    bool
	Dim     bool
	Reverse bool
}

var (
	styleDefault  = Style{Fg: -1, Bg: -1}
	styleHeader   = Style{Fg: 15, Bg: 24, Bold: true}
	styleStatus   = Style{Fg: 15, Bg: 238}
	styleSelected = Style{Fg: 15, Bg: 31, Bold: true}
	styleDir      = Style{Fg: 81, Bg: -1, Bold: true}
	styleLink     = Style{Fg: 213, Bg: -1}
	styleHidden   = Style{Fg: 244, Bg: -1, Dim: true}
	styleSection  = Style{Fg: 220, Bg: -1, Bold: true}
	styleMarked   = Style{Fg: 46, Bg: -1, Bold: true}
	styleError    = Style{Fg: 203, Bg: -1, Bold: true}
	styleBorder   = Style{Fg: 242, Bg: -1}
	stylePrompt   = Style{Fg: 15, Bg: 58, Bold: true}
)

type cell struct {
	text  string
	style Style
	cont  bool // continuation of a wide rune
}

type Canvas struct {
	W, H  int
	cells [][]cell
	color bool
}

func NewCanvas(w, h int, color bool) *Canvas {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	cells := make([][]cell, h)
	for y := range cells {
		cells[y] = make([]cell, w)
		for x := range cells[y] {
			cells[y][x] = cell{text: " ", style: styleDefault}
		}
	}
	return &Canvas{W: w, H: h, cells: cells, color: color}
}

func (c *Canvas) Set(x, y int, r rune, style Style) {
	if x < 0 || y < 0 || x >= c.W || y >= c.H {
		return
	}
	w := runeWidth(r)
	if w == 0 {
		return
	}
	c.cells[y][x] = cell{text: string(r), style: style}
	if w == 2 && x+1 < c.W {
		c.cells[y][x+1] = cell{text: "", style: style, cont: true}
	}
}

func (c *Canvas) Text(x, y, maxW int, s string, style Style) int {
	if maxW <= 0 {
		return x
	}
	s = truncateWidth(sanitizeDisplay(s), maxW)
	cx := x
	for _, r := range s {
		w := runeWidth(r)
		if w == 0 {
			continue
		}
		if cx+w > x+maxW {
			break
		}
		c.Set(cx, y, r, style)
		cx += w
	}
	return cx
}

func (c *Canvas) Fill(x, y, w, h int, style Style) {
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx++ {
			if xx >= 0 && yy >= 0 && xx < c.W && yy < c.H {
				c.cells[yy][xx] = cell{text: " ", style: style}
			}
		}
	}
}

func (c *Canvas) HLine(x, y, w int, style Style) {
	for xx := x; xx < x+w; xx++ {
		c.Set(xx, y, '─', style)
	}
}

func (c *Canvas) VLine(x, y, h int, style Style) {
	for yy := y; yy < y+h; yy++ {
		c.Set(x, yy, '│', style)
	}
}

func (c *Canvas) Box(x, y, w, h int, style Style) {
	if w < 2 || h < 2 {
		return
	}
	c.Set(x, y, '┌', style)
	c.Set(x+w-1, y, '┐', style)
	c.Set(x, y+h-1, '└', style)
	c.Set(x+w-1, y+h-1, '┘', style)
	c.HLine(x+1, y, w-2, style)
	c.HLine(x+1, y+h-1, w-2, style)
	c.VLine(x, y+1, h-2, style)
	c.VLine(x+w-1, y+1, h-2, style)
}

func (s Style) ansi(color bool) string {
	if !color {
		if s.Reverse {
			return "\x1b[7m"
		}
		return "\x1b[0m"
	}
	var codes []string
	codes = append(codes, "0")
	if s.Bold {
		codes = append(codes, "1")
	}
	if s.Dim {
		codes = append(codes, "2")
	}
	if s.Reverse {
		codes = append(codes, "7")
	}
	if s.Fg >= 0 {
		codes = append(codes, fmt.Sprintf("38;5;%d", s.Fg))
	}
	if s.Bg >= 0 {
		codes = append(codes, fmt.Sprintf("48;5;%d", s.Bg))
	}
	return "\x1b[" + strings.Join(codes, ";") + "m"
}

func (c *Canvas) Render() string {
	var b strings.Builder
	b.WriteString("\x1b[H")
	for y := 0; y < c.H; y++ {
		var cur *Style
		for x := 0; x < c.W; x++ {
			cl := c.cells[y][x]
			if cl.cont {
				continue
			}
			if cur == nil || *cur != cl.style {
				b.WriteString(cl.style.ansi(c.color))
				s := cl.style
				cur = &s
			}
			b.WriteString(cl.text)
		}
		b.WriteString("\x1b[0m")
		if y < c.H-1 {
			b.WriteString("\r\n")
		}
	}
	return b.String()
}
