package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// acquireFileLock takes a cross-process lock by creating lockPath
// exclusively, retrying until timeout. There is deliberately no stale
// takeover: checking mtime and then removing the path races with other
// waiters and can break mutual exclusion. If a holder crashed and left the
// lock behind, the timeout error names the lock file so the user can
// remove it manually after confirming no other kitefm is running.
func acquireFileLock(lockPath string, timeout time.Duration) (func(), error) {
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
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("等待鎖逾時：%s。若確認沒有其他 kitefm 正在操作，可手動刪除這個鎖檔後重試", lockPath)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
