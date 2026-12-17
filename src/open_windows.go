//go:build windows

package main

import "os/exec"

func openWithDefaultApp(path string) error {
	// rundll32 avoids a shell, so file names are never interpreted as commands.
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	return cmd.Start()
}

func defaultEditor() string { return "notepad" }

func shellCommand(command, dir string) *exec.Cmd {
	cmd := exec.Command("cmd", "/c", command)
	cmd.Dir = dir
	return cmd
}
