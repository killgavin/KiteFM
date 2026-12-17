//go:build windows

package main

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleMode       = kernel32.NewProc("GetConsoleMode")
	procSetConsoleMode       = kernel32.NewProc("SetConsoleMode")
	procGetConsoleScreenInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
	procGetFileAttributes    = kernel32.NewProc("GetFileAttributesW")
)

const (
	enableProcessedInput        = 0x0001
	enableLineInput             = 0x0002
	enableEchoInput             = 0x0004
	enableWindowInput           = 0x0008
	enableVirtualTerminalInput  = 0x0200
	enableProcessedOutput       = 0x0001
	enableWrapAtEolOutput       = 0x0002
	enableVirtualTerminalOutput = 0x0004
	disableNewlineAutoReturn    = 0x0008
	fileAttributeHidden         = 0x0002
	invalidFileAttributes       = 0xffffffff
)

func getConsoleMode(handle uintptr) (uint32, error) {
	var mode uint32
	r, _, err := procGetConsoleMode.Call(handle, uintptr(unsafe.Pointer(&mode)))
	if r == 0 {
		return 0, err
	}
	return mode, nil
}

func setConsoleMode(handle uintptr, mode uint32) error {
	r, _, err := procSetConsoleMode.Call(handle, uintptr(mode))
	if r == 0 {
		return err
	}
	return nil
}

func isTerminal(f *os.File) bool {
	_, err := getConsoleMode(f.Fd())
	return err == nil
}

func enableRawMode() (func() error, error) {
	in := os.Stdin.Fd()
	out := os.Stdout.Fd()
	oldIn, err := getConsoleMode(in)
	if err != nil {
		return nil, err
	}
	oldOut, err := getConsoleMode(out)
	if err != nil {
		// stdout may be redirected while stdin is a console; try stderr size later.
		oldOut = 0
	}
	newIn := oldIn
	newIn &^= enableLineInput | enableEchoInput | enableProcessedInput
	newIn |= enableVirtualTerminalInput | enableWindowInput
	if err := setConsoleMode(in, newIn); err != nil {
		return nil, err
	}
	if oldOut != 0 {
		newOut := oldOut | enableProcessedOutput | enableVirtualTerminalOutput | disableNewlineAutoReturn
		newOut &^= enableWrapAtEolOutput
		_ = setConsoleMode(out, newOut)
	}
	return func() error {
		err1 := setConsoleMode(in, oldIn)
		if oldOut != 0 {
			_ = setConsoleMode(out, oldOut)
		}
		return err1
	}, nil
}

type coord struct{ X, Y int16 }
type smallRect struct{ Left, Top, Right, Bottom int16 }
type consoleScreenBufferInfo struct {
	Size              coord
	CursorPosition    coord
	Attributes        uint16
	Window            smallRect
	MaximumWindowSize coord
}

func terminalSize() (int, int, error) {
	for _, f := range []*os.File{os.Stdout, os.Stderr, os.Stdin} {
		var info consoleScreenBufferInfo
		r, _, _ := procGetConsoleScreenInfo.Call(f.Fd(), uintptr(unsafe.Pointer(&info)))
		if r != 0 {
			w := int(info.Window.Right-info.Window.Left) + 1
			h := int(info.Window.Bottom-info.Window.Top) + 1
			if w > 0 && h > 0 {
				return w, h, nil
			}
		}
	}
	return 80, 24, nil
}

func isHiddenPath(path string) bool {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	r, _, _ := procGetFileAttributes.Call(uintptr(unsafe.Pointer(p)))
	if uint32(r) == invalidFileAttributes {
		return false
	}
	return uint32(r)&fileAttributeHidden != 0
}
