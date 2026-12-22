package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// acquireFileLock takes a cross-process lock by creating lockPath
// exclusively. It retries until timeout; a lock file older than staleAfter
// is treated as abandoned (holder crashed) and taken over. The returned
// release function removes the lock file. This is a best-effort guard for
// short read-modify-write sections, not a distributed lock.
func acquireFileLock(lockPath string, timeout, staleAfter time.Duration) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
			return func() { _ = os.Remove(lockPath) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if st, serr := os.Stat(lockPath); serr == nil && time.Since(st.ModTime()) > staleAfter {
			_ = os.Remove(lockPath)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("等待鎖逾時（%s），可能有另一個 kitefm 正在操作", lockPath)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
