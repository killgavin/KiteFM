//go:build linux

package main

import (
	"os"
	"syscall"
	"unsafe"
)

type termios struct {
	Iflag  uint32
	Oflag  uint32
	Cflag  uint32
	Lflag  uint32
	Line   byte
	Cc     [32]byte
	Ispeed uint32
	Ospeed uint32
}

type winsize struct {
	Rows uint16
	Cols uint16
	X    uint16
	Y    uint16
}

const (
	tcgets     = 0x5401
	tcsets     = 0x5402
	tiocgwinsz = 0x5413
)

func ioctl(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}

func isTerminal(f *os.File) bool {
	var t termios
	return ioctl(f.Fd(), tcgets, unsafe.Pointer(&t)) == nil
}

func enableRawMode() (func() error, error) {
	fd := os.Stdin.Fd()
	var old termios
	if err := ioctl(fd, tcgets, unsafe.Pointer(&old)); err != nil {
		return nil, err
	}
	raw := old
	// cfmakeraw
	// Linux termios flag values (converted from the octal constants in
	// asm-generic/termbits.h), following cfmakeraw.
	raw.Iflag &^= 0x0001 | 0x0002 | 0x0008 | 0x0020 | 0x0040 | 0x0080 | 0x0100 | 0x0400 // IGNBRK BRKINT PARMRK ISTRIP INLCR IGNCR ICRNL IXON
	raw.Oflag &^= 0x0001                                                                // OPOST
	raw.Lflag &^= 0x0008 | 0x0040 | 0x0002 | 0x0001 | 0x8000                            // ECHO ECHONL ICANON ISIG IEXTEN
	raw.Cflag &^= 0x0100 | 0x0030                                                       // PARENB CSIZE
	raw.Cflag |= 0x0030                                                                 // CS8
	raw.Cc[6] = 1                                                                       // VMIN
	raw.Cc[5] = 0                                                                       // VTIME
	if err := ioctl(fd, tcsets, unsafe.Pointer(&raw)); err != nil {
		return nil, err
	}
	return func() error {
		return ioctl(fd, tcsets, unsafe.Pointer(&old))
	}, nil
}

func terminalSize() (int, int, error) {
	var ws winsize
	if err := ioctl(os.Stdout.Fd(), tiocgwinsz, unsafe.Pointer(&ws)); err != nil {
		if err2 := ioctl(os.Stdin.Fd(), tiocgwinsz, unsafe.Pointer(&ws)); err2 != nil {
			return 80, 24, err
		}
	}
	if ws.Cols == 0 || ws.Rows == 0 {
		return 80, 24, nil
	}
	return int(ws.Cols), int(ws.Rows), nil
}

func isHiddenPath(path string) bool { return false }
