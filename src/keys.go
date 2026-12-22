package main

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type KeyType int

const (
	KeyRune KeyType = iota
	KeyEnter
	KeyTab
	KeyBackspace
	KeyEscape
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyInsert
	KeyDelete
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
	KeyPaste
)

type Key struct {
	Type  KeyType
	Rune  rune
	Alt   bool
	Ctrl  bool
	Shift bool
	Text  string
}

// keyParser turns a byte stream into keys. Escape sequences may arrive split
// across reads, so incomplete sequences are buffered; a lone ESC is flushed
// by flushEscape after a short timeout in the event loop.
type keyParser struct {
	buf       []byte
	pendingAt time.Time
	pasting   bool
	paste     []byte
	pasteAt   time.Time
}

func (p *keyParser) feed(data []byte) []Key {
	if p.pasting {
		p.pasteAt = time.Now()
	}
	p.buf = append(p.buf, data...)
	if len(p.buf) > 0 && p.pendingAt.IsZero() {
		p.pendingAt = time.Now()
	}
	var keys []Key
	for len(p.buf) > 0 {
		key, n, ok := p.parseOne()
		if !ok {
			break
		}
		p.buf = p.buf[n:]
		if key != nil {
			keys = append(keys, *key)
		}
	}
	if len(p.buf) == 0 && !p.pasting {
		p.pendingAt = time.Time{}
	} else if p.pendingAt.IsZero() {
		p.pendingAt = time.Now()
	}
	return keys
}

func (p *keyParser) flushEscape() []Key {
	if p.pasting {
		// An unterminated bracketed paste must not swallow every later
		// key (including Ctrl+C) forever, but the ordinary ESC/500ms
		// flush must not fire first either: it would drop the buffered
		// bytes and clear pendingAt so this timeout never runs. While
		// pasting, only the 2s inactivity timeout applies; it delivers
		// what arrived as a paste and returns to normal parsing.
		if p.pasteAt.IsZero() || time.Since(p.pasteAt) <= 2*time.Second {
			return nil
		}
		text := string(p.paste) + string(p.buf)
		p.pasting = false
		p.paste = nil
		p.pasteAt = time.Time{}
		p.buf = nil
		p.pendingAt = time.Time{}
		if text != "" {
			return []Key{{Type: KeyPaste, Text: text}}
		}
		return nil
	}
	if len(p.buf) == 1 && p.buf[0] == 0x1b {
		p.buf = nil
		p.pendingAt = time.Time{}
		return []Key{{Type: KeyEscape}}
	}
	// Incomplete sequence older than the timeout: drop it rather than wedge.
	if len(p.buf) > 0 && !p.pendingAt.IsZero() && time.Since(p.pendingAt) > 500*time.Millisecond {
		p.buf = nil
		p.pendingAt = time.Time{}
	}
	return nil
}

func (p *keyParser) parseOne() (*Key, int, bool) {
	b := p.buf
	if p.pasting {
		end := []byte("\x1b[201~")
		if idx := indexBytes(b, end); idx >= 0 {
			p.paste = append(p.paste, b[:idx]...)
			text := string(p.paste)
			p.paste = nil
			p.pasting = false
			p.pasteAt = time.Time{}
			return &Key{Type: KeyPaste, Text: text}, idx + len(end), true
		}
		// Keep a tail that might be the start of the end marker.
		keep := len(end) - 1
		if len(b) > keep {
			p.paste = append(p.paste, b[:len(b)-keep]...)
			return nil, len(b) - keep, true
		}
		return nil, 0, false
	}

	c := b[0]
	switch {
	case c == 0x1b:
		return p.parseEscape()
	case c == '\r' || c == '\n':
		// Collapse CRLF into one Enter.
		if c == '\r' && len(b) > 1 && b[1] == '\n' {
			return &Key{Type: KeyEnter}, 2, true
		}
		return &Key{Type: KeyEnter}, 1, true
	case c == '\t':
		return &Key{Type: KeyTab}, 1, true
	case c == 0x7f || c == 0x08:
		return &Key{Type: KeyBackspace}, 1, true
	case c == 0:
		return &Key{Type: KeyRune, Rune: ' ', Ctrl: true}, 1, true
	case c < 0x20:
		return &Key{Type: KeyRune, Rune: rune('a' + c - 1), Ctrl: true}, 1, true
	default:
		r, size := utf8.DecodeRune(b)
		if r == utf8.RuneError && size <= 1 && !utf8.FullRune(b) {
			return nil, 0, false
		}
		return &Key{Type: KeyRune, Rune: r}, size, true
	}
}

func indexBytes(b, sub []byte) int {
	for i := 0; i+len(sub) <= len(b); i++ {
		match := true
		for j := range sub {
			if b[i+j] != sub[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func (p *keyParser) parseEscape() (*Key, int, bool) {
	b := p.buf
	if len(b) == 1 {
		return nil, 0, false // wait for more bytes or flushEscape
	}
	switch b[1] {
	case '[':
		return p.parseCSI()
	case 'O':
		if len(b) < 3 {
			return nil, 0, false
		}
		switch b[2] {
		case 'P':
			return &Key{Type: KeyF1}, 3, true
		case 'Q':
			return &Key{Type: KeyF2}, 3, true
		case 'R':
			return &Key{Type: KeyF3}, 3, true
		case 'S':
			return &Key{Type: KeyF4}, 3, true
		case 'H':
			return &Key{Type: KeyHome}, 3, true
		case 'F':
			return &Key{Type: KeyEnd}, 3, true
		case 'A':
			return &Key{Type: KeyUp}, 3, true
		case 'B':
			return &Key{Type: KeyDown}, 3, true
		case 'C':
			return &Key{Type: KeyRight}, 3, true
		case 'D':
			return &Key{Type: KeyLeft}, 3, true
		}
		return nil, 3, true
	case 0x7f, 0x08:
		return &Key{Type: KeyBackspace, Alt: true}, 2, true
	case '\r', '\n':
		return &Key{Type: KeyEnter, Alt: true}, 2, true
	default:
		r, size := utf8.DecodeRune(b[1:])
		if r == utf8.RuneError && size <= 1 && !utf8.FullRune(b[1:]) {
			return nil, 0, false
		}
		return &Key{Type: KeyRune, Rune: r, Alt: true}, 1 + size, true
	}
}

func (p *keyParser) parseCSI() (*Key, int, bool) {
	b := p.buf
	// Find the final byte (0x40-0x7e).
	i := 2
	for i < len(b) && !(b[i] >= 0x40 && b[i] <= 0x7e) {
		i++
	}
	if i >= len(b) {
		if len(b) > 32 {
			return nil, len(b), true // give up on garbage
		}
		return nil, 0, false
	}
	final := b[i]
	params := string(b[2:i])
	consumed := i + 1

	if strings.HasPrefix(params, "<") {
		return nil, consumed, true // mouse event: ignored by design
	}
	parts := strings.Split(params, ";")
	code, _ := strconv.Atoi(parts[0])
	mod := 1
	if len(parts) > 1 {
		mod, _ = strconv.Atoi(parts[1])
	}
	shift := mod == 2 || mod == 4 || mod == 6 || mod == 8
	alt := mod == 3 || mod == 4 || mod == 7 || mod == 8
	ctrl := mod >= 5
	mk := func(t KeyType) *Key {
		return &Key{Type: t, Shift: shift, Alt: alt, Ctrl: ctrl}
	}

	switch final {
	case 'A':
		return mk(KeyUp), consumed, true
	case 'B':
		return mk(KeyDown), consumed, true
	case 'C':
		return mk(KeyRight), consumed, true
	case 'D':
		return mk(KeyLeft), consumed, true
	case 'H':
		return mk(KeyHome), consumed, true
	case 'F':
		return mk(KeyEnd), consumed, true
	case 'Z':
		return &Key{Type: KeyTab, Shift: true}, consumed, true
	case 'P', 'Q', 'R', 'S':
		// F1-F4, possibly with modifiers (1;5P etc.). Plain CSI R is also
		// cursor position report; those have two numeric params and no
		// leading 1, but distinguishing perfectly is unnecessary here.
		if code == 1 || params == "" {
			return mk(KeyF1 + KeyType(final-'P')), consumed, true
		}
		return nil, consumed, true
	case '~':
		switch code {
		case 1, 7:
			return mk(KeyHome), consumed, true
		case 2:
			return mk(KeyInsert), consumed, true
		case 3:
			return mk(KeyDelete), consumed, true
		case 4, 8:
			return mk(KeyEnd), consumed, true
		case 5:
			return mk(KeyPageUp), consumed, true
		case 6:
			return mk(KeyPageDown), consumed, true
		case 11:
			return mk(KeyF1), consumed, true
		case 12:
			return mk(KeyF2), consumed, true
		case 13:
			return mk(KeyF3), consumed, true
		case 14:
			return mk(KeyF4), consumed, true
		case 15:
			return mk(KeyF5), consumed, true
		case 17:
			return mk(KeyF6), consumed, true
		case 18:
			return mk(KeyF7), consumed, true
		case 19:
			return mk(KeyF8), consumed, true
		case 20:
			return mk(KeyF9), consumed, true
		case 21:
			return mk(KeyF10), consumed, true
		case 23:
			return mk(KeyF11), consumed, true
		case 24:
			return mk(KeyF12), consumed, true
		case 200:
			p.pasting = true
			p.paste = nil
			p.pasteAt = time.Now()
			return nil, consumed, true
		case 201:
			return nil, consumed, true
		}
		return nil, consumed, true
	case 'u':
		// Kitty keyboard protocol: codepoint;modifier u
		if code > 0 && code < 0x110000 {
			return &Key{Type: KeyRune, Rune: rune(code), Shift: shift, Alt: alt, Ctrl: ctrl}, consumed, true
		}
		return nil, consumed, true
	}
	return nil, consumed, true
}
