package main

import (
	"fmt"
	"os"
	"time"
)

// pickerResult is what a picker/browse session ended with: a registered
// project to jump to, a raw folder path to jump to, or neither (cancel).
type pickerResult struct {
	project  *Project
	jumpPath string
}

// registerFunc registers name/path and returns the refreshed project list.
type registerFunc func(name, path string) ([]Project, error)

// runPicker runs the project list, with Tab switching to the folder
// browser and back. startBrowse opens directly in the browser.
func runPicker(projects []Project, initialQuery string, startBrowse bool, browseStart string, register registerFunc, color bool) (pickerResult, error) {
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		return pickerResult{}, fmt.Errorf("需要在互動終端機中選擇專案（或用 kitefm list 查看、kitefm <關鍵字> 直接跳）")
	}
	restore, err := enableRawMode()
	if err != nil {
		return pickerResult{}, fmt.Errorf("無法切換終端機模式：%w", err)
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

	w := newWorkspace(projects, initialQuery, startBrowse, browseStart, color)
	var parser keyParser
	draw := func() {
		wd, h, err := terminalSize()
		if err != nil || wd <= 0 || h <= 0 {
			wd, h = 80, 24
		}
		fmt.Fprint(os.Stdout, w.render(wd, h))
	}
	// handle returns (result, finished).
	handle := func(key Key) (pickerResult, bool) {
		action, project, jumpPath := w.handleKey(key)
		switch action {
		case wsCancel:
			return pickerResult{}, true
		case wsJumpProject:
			return pickerResult{project: project}, true
		case wsJumpPath:
			return pickerResult{jumpPath: jumpPath}, true
		case wsRegister:
			refreshed, err := register(string(w.name), w.namePath)
			if err != nil {
				w.message = err.Error()
			} else {
				w.refreshProjects(refreshed)
				w.message = "已登記：" + string(w.name)
			}
		}
		return pickerResult{}, false
	}
	draw()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	lastW, lastH := 0, 0
	for {
		select {
		case chunk := <-rawChan:
			if chunk == nil {
				return pickerResult{}, nil
			}
			for _, key := range parser.feed(chunk) {
				if result, finished := handle(key); finished {
					return result, nil
				}
			}
			draw()
		case <-ticker.C:
			if !parser.pendingAt.IsZero() && time.Since(parser.pendingAt) > 40*time.Millisecond {
				for _, key := range parser.flushEscape() {
					if result, finished := handle(key); finished {
						return result, nil
					}
				}
				draw()
			}
			if wd, h, err := terminalSize(); err == nil && (wd != lastW || h != lastH) {
				lastW, lastH = wd, h
				draw()
			}
		}
	}
}
