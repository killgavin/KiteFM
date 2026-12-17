package main

import (
	"os"
	"strings"
)

// Platform terminal functions implemented in term_linux.go, term_darwin.go and
// term_windows.go:
//   enableRawMode() (restore func() error, err error)
//   terminalSize() (width, height int, err error)
//   isTerminal(f *os.File) bool
//   isHiddenPath(path string) bool

func isHiddenName(name string) bool {
	return strings.HasPrefix(name, ".") && name != "." && name != ".."
}

func colorEnabled(noColorFlag bool) bool {
	if noColorFlag {
		return false
	}
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	return true
}
