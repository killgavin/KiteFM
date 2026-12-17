//go:build !windows

package main

import (
	"os"
	"os/exec"
	"runtime"
)

func openWithDefaultApp(path string) error {
	// Over SSH there is usually no GUI; the caller decides based on SSH env.
	if runtime.GOOS == "darwin" {
		return exec.Command("open", path).Start()
	}
	return exec.Command("xdg-open", path).Start()
}

func defaultEditor() string { return "vi" }

func shellCommand(command, dir string) *exec.Cmd {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell, "-c", command)
	cmd.Dir = dir
	return cmd
}
