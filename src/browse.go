package main

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

func displayDir(dir string) string {
	if dir == "" {
		return "磁碟機"
	}
	return dir
}

// listDirs returns subdirectory names of dir (hidden included), sorted
// case-insensitively. dir == "" lists Windows drive roots.
func listDirs(dir string) ([]string, error) {
	if dir == "" {
		return listDrives(), nil
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, de := range des {
		if de.IsDir() {
			names = append(names, de.Name())
			continue
		}
		if de.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, de.Name())); err == nil && st.IsDir() {
				names = append(names, de.Name())
			}
		}
	}
	sort.Slice(names, func(i, j int) bool {
		return strings.ToLower(names[i]) < strings.ToLower(names[j])
	})
	return names, nil
}

func listDrives() []string {
	if runtime.GOOS != "windows" {
		return []string{"/"}
	}
	var drives []string
	for c := 'A'; c <= 'Z'; c++ {
		root := string(c) + `:\`
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			drives = append(drives, root)
		}
	}
	return drives
}

// parentDir returns the directory above dir, or "" for the Windows drive
// list when dir is a drive root. At the filesystem root it returns dir.
func parentDir(dir string) string {
	if dir == "" {
		return ""
	}
	parent := filepath.Dir(dir)
	if parent == dir {
		if runtime.GOOS == "windows" {
			return ""
		}
		return dir
	}
	return parent
}
