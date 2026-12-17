//go:build darwin

package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

type winsize struct {
	Rows uint16
	Cols uint16
	X    uint16
	Y    uint16
}

const tiocgwinsz = 0x40087468

func isTerminal(f *os.File) bool {
	var ws winsize
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), tiocgwinsz, uintptr(unsafe.Pointer(&ws)))
	return errno == 0
}

func stty(args ...string) error {
	cmd := exec.Command("stty", args...)
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func enableRawMode() (func() error, error) {
	if err := stty("-echo", "-icanon", "-isig", "-ixon", "min", "1", "time", "0"); err != nil {
		return nil, err
	}
	return func() error { return stty("sane") }, nil
}

func terminalSize() (int, int, error) {
	var ws winsize
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, os.Stdout.Fd(), tiocgwinsz, uintptr(unsafe.Pointer(&ws)))
	if errno == 0 && ws.Cols > 0 && ws.Rows > 0 {
		return int(ws.Cols), int(ws.Rows), nil
	}
	cmd := exec.Command("stty", "size")
	cmd.Stdin = os.Stdin
	out, err := cmd.Output()
	if err != nil {
		return 80, 24, err
	}
	fields := strings.Fields(string(out))
	if len(fields) == 2 {
		rows, _ := strconv.Atoi(fields[0])
		cols, _ := strconv.Atoi(fields[1])
		if cols > 0 && rows > 0 {
			return cols, rows, nil
		}
	}
	return 80, 24, nil
}

func isHiddenPath(path string) bool { return false }
