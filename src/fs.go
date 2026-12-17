package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
)

type Entry struct {
	Name       string
	Path       string
	IsDir      bool
	IsLink     bool
	LinkTarget string
	Size       int64
	ModTime    time.Time
	Mode       os.FileMode
	Hidden     bool
}

func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func expandPath(p, base string) (string, error) {
	p = strings.TrimSpace(p)
	if len(p) >= 2 && ((p[0] == '"' && p[len(p)-1] == '"') || (p[0] == '\'' && p[len(p)-1] == '\'')) {
		p = p[1 : len(p)-1]
	}
	p = expandHome(p)
	if p == "" {
		return "", errors.New("路徑是空的")
	}
	p = os.ExpandEnv(p)
	if runtime.GOOS == "windows" {
		p = expandWindowsEnv(p)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p), nil
}

func expandWindowsEnv(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		if p[i] != '%' {
			b.WriteByte(p[i])
			continue
		}
		end := strings.IndexByte(p[i+1:], '%')
		if end < 0 {
			b.WriteString(p[i:])
			break
		}
		name := p[i+1 : i+1+end]
		if value, ok := os.LookupEnv(name); ok {
			b.WriteString(value)
		} else {
			b.WriteString(p[i : i+end+2])
		}
		i += end + 1
	}
	return b.String()
}

func pathKey(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}

func samePath(a, b string) bool { return pathKey(a) == pathKey(b) }

func isDescendant(parent, child string) bool {
	parent = filepath.Clean(parent)
	child = filepath.Clean(child)
	if samePath(parent, child) {
		return true
	}
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// sameFilePath reports whether a and b are the same filesystem object,
// following symlinks as well as comparing the links themselves. String
// comparison alone misses hard links and symlinked aliases.
func sameFilePath(a, b string) bool {
	if samePath(a, b) {
		return true
	}
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	if errA == nil && errB == nil && os.SameFile(ia, ib) {
		return true
	}
	la, errA := os.Lstat(a)
	lb, errB := os.Lstat(b)
	return errA == nil && errB == nil && os.SameFile(la, lb)
}

// resolveExisting resolves symlinks in the longest existing prefix of p and
// rejoins the remainder, so descendant checks see through linked parents
// even when the final target does not exist yet.
func resolveExisting(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			if rest == "" {
				return resolved
			}
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return p
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

// isSameOrDescendantReal is isDescendant after resolving symlinks on both
// sides, so copying a directory into itself through a linked parent is
// still rejected.
func isSameOrDescendantReal(parent, child string) bool {
	return isDescendant(resolveExisting(parent), resolveExisting(child))
}

func listEntries(dir string, showHidden bool, filter, sortBy string, desc bool) ([]Entry, error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	filter = strings.ToLower(strings.TrimSpace(filter))
	entries := make([]Entry, 0, len(des))
	for _, de := range des {
		name := de.Name()
		hidden := isHiddenName(name) || isHiddenPath(filepath.Join(dir, name))
		if hidden && !showHidden {
			continue
		}
		if filter != "" && !strings.Contains(strings.ToLower(name), filter) {
			continue
		}
		entries = append(entries, entryFromDirEntry(dir, de, hidden))
	}
	sortEntries(entries, sortBy, desc)
	return entries, nil
}

func entryFromDirEntry(dir string, de os.DirEntry, hidden bool) Entry {
	path := filepath.Join(dir, de.Name())
	e := Entry{Name: de.Name(), Path: path, IsDir: de.IsDir(), Hidden: hidden}
	if info, err := de.Info(); err == nil {
		e.Size = info.Size()
		e.ModTime = info.ModTime()
		e.Mode = info.Mode()
		e.IsLink = info.Mode()&os.ModeSymlink != 0
	}
	if e.IsLink {
		if target, err := os.Readlink(path); err == nil {
			e.LinkTarget = target
		}
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			e.IsDir = true
		}
	}
	return e
}

func entryFromPath(path string) (Entry, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return Entry{}, err
	}
	e := Entry{
		Name:    filepath.Base(path),
		Path:    path,
		IsDir:   info.IsDir(),
		IsLink:  info.Mode()&os.ModeSymlink != 0,
		Size:    info.Size(),
		ModTime: info.ModTime(),
		Mode:    info.Mode(),
		Hidden:  isHiddenName(filepath.Base(path)) || isHiddenPath(path),
	}
	if e.IsLink {
		e.LinkTarget, _ = os.Readlink(path)
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			e.IsDir = true
		}
	}
	return e, nil
}

func sortEntries(entries []Entry, sortBy string, desc bool) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		less := false
		switch sortBy {
		case "size":
			if a.Size != b.Size {
				less = a.Size < b.Size
			} else {
				less = strings.ToLower(a.Name) < strings.ToLower(b.Name)
			}
		case "date":
			if !a.ModTime.Equal(b.ModTime) {
				less = a.ModTime.Before(b.ModTime)
			} else {
				less = strings.ToLower(a.Name) < strings.ToLower(b.Name)
			}
		case "ext":
			ea := strings.ToLower(filepath.Ext(a.Name))
			eb := strings.ToLower(filepath.Ext(b.Name))
			if ea != eb {
				less = ea < eb
			} else {
				less = strings.ToLower(a.Name) < strings.ToLower(b.Name)
			}
		default:
			less = strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
		if desc {
			return !less
		}
		return less
	})
}

func searchEntries(root, query string, showHidden bool, limit int, cancel func() bool) ([]Entry, bool, error) {
	query = strings.ToLower(strings.TrimSpace(query))
	var out []Entry
	truncated := false
	err := filepath.WalkDir(root, func(path string, de os.DirEntry, err error) error {
		if cancel != nil && cancel() {
			return errCancelled
		}
		if err != nil {
			if de != nil && de.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if path == root {
			return nil
		}
		name := de.Name()
		hidden := isHiddenName(name) || isHiddenPath(path)
		if hidden && !showHidden {
			if de.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if de.Type()&os.ModeSymlink != 0 && de.IsDir() {
			// WalkDir does not follow symlinked dirs; keep it that way.
		}
		if strings.Contains(strings.ToLower(name), query) {
			out = append(out, entryFromDirEntry(filepath.Dir(path), de, hidden))
			if len(out) >= limit {
				truncated = true
				return errStopWalk
			}
		}
		return nil
	})
	if errors.Is(err, errStopWalk) {
		err = nil
	}
	sortEntries(out, "name", false)
	return out, truncated, err
}

var (
	errCancelled = errors.New("已取消")
	errStopWalk  = errors.New("stop walk")
)

type ConflictPolicy int

const (
	PolicyAsk ConflictPolicy = iota
	PolicyOverwrite
	PolicySkip
	PolicyRename
)

type Progress struct {
	Label   string
	Current string
	Done    int64
	Total   int64
	Items   int
}

type progressFunc func(Progress)

func totalSize(paths []string) int64 {
	var total int64
	for _, p := range paths {
		_ = filepath.WalkDir(p, func(path string, de os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if de.Type().IsRegular() {
				if info, err := de.Info(); err == nil {
					total += info.Size()
				}
			}
			return nil
		})
	}
	return total
}

func copyOrMove(paths []string, destDir string, move bool, policy ConflictPolicy, progress progressFunc, cancel func() bool) []error {
	var errs []error
	total := totalSize(paths)
	var done int64
	report := func(current string) {
		if progress != nil {
			progress(Progress{Label: map[bool]string{true: "移動", false: "複製"}[move], Current: current, Done: done, Total: total})
		}
	}
	for _, src := range paths {
		if cancel != nil && cancel() {
			errs = append(errs, errCancelled)
			break
		}
		dst := filepath.Join(destDir, filepath.Base(src))
		if err := guardCopyMove(src, dst); err != nil {
			errs = append(errs, fmt.Errorf("%s：%w", src, err))
			continue
		}
		finalDst, skip, err := resolveConflict(dst, policy)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if skip {
			continue
		}
		report(src)
		if move {
			err = movePath(src, finalDst, policy, &done, report, cancel)
		} else {
			err = copyPath(src, finalDst, policy, &done, report, cancel)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s：%w", src, err))
			if errors.Is(err, errCancelled) {
				break
			}
		}
	}
	report("")
	return errs
}

func resolveConflict(dst string, policy ConflictPolicy) (string, bool, error) {
	if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
		return dst, false, nil
	} else if err != nil {
		return dst, false, err
	}
	switch policy {
	case PolicySkip:
		return dst, true, nil
	case PolicyRename:
		return uniquePath(dst), false, nil
	case PolicyOverwrite:
		return dst, false, nil
	default:
		return dst, false, fmt.Errorf("目標已存在：%s", dst)
	}
}

func uniquePath(path string) string {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return path
	}
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 2; ; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate
		}
	}
}

// tempSiblingPath returns an unused path next to dst for staging files.
// The placeholder file is removed; callers create what they need there.
func tempSiblingPath(dst, pattern string) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(dst), pattern)
	if err != nil {
		return "", err
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Remove(name); err != nil {
		return "", err
	}
	return name, nil
}

// warningError marks a problem that happened after the operation itself
// succeeded (for example the old-target backup could not be deleted).
// Callers present it as a warning, not as a failed operation.
type warningError struct{ msg string }

func (e *warningError) Error() string { return e.msg }

func isWarningError(err error) bool {
	var w *warningError
	return errors.As(err, &w)
}

// joinWarnings combines post-success warnings into a single warningError,
// or returns nil when there are none.
func joinWarnings(warnings []error) error {
	if len(warnings) == 0 {
		return nil
	}
	msgs := make([]string, len(warnings))
	for i, w := range warnings {
		msgs[i] = w.Error()
	}
	return &warningError{msg: strings.Join(msgs, "；")}
}

var errTargetExists = errors.New("目標已存在")

// errRollbackFailed marks a placeNoReplace directory placement whose
// rollback could not put every placed child back, leaving content split
// between the source and destination. Callers must not fall back to
// copy-based paths after this: the partial state needs manual recovery,
// and continuing could treat a split tree as a clean source.
var errRollbackFailed = errors.New("回滾失敗，內容可能分散在來源與目標")

// wrapRollbackFailed builds the residual-state error for a failed
// rollback. The original error is wrapped for errors.Is, except when it
// is (or wraps) errTargetExists: a rollback failure must never be
// mistaken for a plain name conflict, or callers might rename, skip,
// clean up staging, or fall back to copying a split tree. In that case
// the original message is kept as text only. Callers that check
// errTargetExists must still check errRollbackFailed first, as a second
// line of defence.
func wrapRollbackFailed(err error, residual []string, tmp, dst string) error {
	if errors.Is(err, errTargetExists) {
		return fmt.Errorf("%w：%s；殘留路徑：%s（來源 %s、目標 %s，請手動確認）",
			errRollbackFailed, err.Error(), strings.Join(residual, "、"), tmp, dst)
	}
	return fmt.Errorf("%w：%w；殘留路徑：%s（來源 %s、目標 %s，請手動確認）",
		errRollbackFailed, err, strings.Join(residual, "、"), tmp, dst)
}

// removeStagingUnlessRollback deletes a staging path after a failed
// placement, except on rollback failure: then the staging tree holds
// part of the only copy and must be kept for manual recovery.
func removeStagingUnlessRollback(path string, err error) {
	if errors.Is(err, errRollbackFailed) {
		return
	}
	_ = removeAllWritable(path)
}

// isLinkUnsupported reports whether an os.Link failure means the
// filesystem cannot create hard links (FAT/exFAT, cross-device), as
// opposed to a real error that must be reported. Windows reports these
// as Win32 error codes rather than the POSIX errnos, so they are
// matched numerically there: ERROR_INVALID_FUNCTION (1, FAT),
// ERROR_NOT_SAME_DEVICE (17), ERROR_NOT_SUPPORTED (50, exFAT).
func isLinkUnsupported(err error) bool {
	if errors.Is(err, syscall.EXDEV) || errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS) {
		return true
	}
	if runtime.GOOS == "windows" {
		var errno syscall.Errno
		if errors.As(err, &errno) {
			switch uintptr(errno) {
			case 1, 17, 50:
				return true
			}
		}
	}
	return false
}

// placeNoReplace moves tmp onto dst only if dst does not exist, using an
// atomic create-or-fail operation where the filesystem allows it, so a
// target created by another process after our existence check is never
// overwritten:
//   - regular file: os.Link fails if dst exists; the staging name is
//     removed afterwards. On filesystems without hard links (FAT/exFAT)
//     it falls back to a recheck plus rename, which narrows but does not
//     fully close the race; that residual window is accepted there.
//   - symlink: os.Symlink creates the link exclusively, failing if dst
//     exists. Link timestamps are not preserved on this path.
//   - directory: an exclusive os.Mkdir claims the name, then each child
//     is placed with this same no-overwrite rule; on failure the placed
//     children are moved back. (Renaming a directory onto an existing
//     empty directory is not portable: it fails on Windows.)
//
// It returns errTargetExists when dst is occupied. A warningError means
// the content landed but the staging name could not be removed.
func placeNoReplace(tmp, dst string) error {
	info, err := os.Lstat(tmp)
	if err != nil {
		return err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(tmp)
		if err != nil {
			return err
		}
		if err := os.Symlink(target, dst); err != nil {
			if errors.Is(err, os.ErrExist) {
				return errTargetExists
			}
			return err
		}
		if err := os.Remove(tmp); err != nil {
			return &warningError{msg: fmt.Sprintf("已就位，但暫存連結刪除失敗：%s：%v", tmp, err)}
		}
		return nil
	case info.IsDir():
		if err := os.Mkdir(dst, 0o755); err != nil {
			if errors.Is(err, os.ErrExist) {
				return errTargetExists
			}
			return err
		}
		des, err := os.ReadDir(tmp)
		if err != nil {
			if rerr := os.Remove(dst); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
				return wrapRollbackFailed(err, []string{dst}, tmp, dst)
			}
			return err
		}
		var placed []string
		var warnings []error
		rollback := func(err error) error {
			return rollbackPlaced(tmp, dst, placed, err)
		}
		for _, de := range des {
			err := placeNoReplace(filepath.Join(tmp, de.Name()), filepath.Join(dst, de.Name()))
			if err != nil && !isWarningError(err) {
				return rollback(err)
			}
			placed = append(placed, de.Name())
			if isWarningError(err) {
				warnings = append(warnings, err)
			}
		}
		_ = os.Chmod(dst, info.Mode().Perm())
		_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
		if err := os.Remove(tmp); err != nil {
			warnings = append(warnings, &warningError{msg: fmt.Sprintf("已就位，但暫存目錄刪除失敗：%s：%v", tmp, err)})
		}
		return joinWarnings(warnings)
	case info.Mode().IsRegular():
		if err := os.Link(tmp, dst); err != nil {
			if errors.Is(err, os.ErrExist) {
				return errTargetExists
			}
			if !isLinkUnsupported(err) {
				return err
			}
			// No hard-link support (or cross-device): recheck, then
			// rename. A recheck error other than "not there" is
			// reported, not treated as absence.
			if _, lerr := os.Lstat(dst); lerr == nil {
				return errTargetExists
			} else if !errors.Is(lerr, os.ErrNotExist) {
				return lerr
			}
			if rerr := os.Rename(tmp, dst); rerr != nil {
				return rerr
			}
			return nil
		}
		if err := os.Remove(tmp); err != nil {
			return &warningError{msg: fmt.Sprintf("已就位，但暫存檔刪除失敗：%s：%v", tmp, err)}
		}
		return nil
	default:
		if _, err := os.Lstat(dst); err == nil {
			return errTargetExists
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return os.Rename(tmp, dst)
	}
}

// rollbackPlaced moves already-placed children of a directory placement
// back from dst to tmp and removes the dst directory it created. Any
// child that cannot be moved back (including a warning, where the
// child landed back but its dst name remains) is reported as residual
// state wrapping errRollbackFailed, naming the paths left behind.
func rollbackPlaced(tmp, dst string, placed []string, err error) error {
	var residual []string
	for i := len(placed) - 1; i >= 0; i-- {
		name := placed[i]
		if rerr := placeNoReplace(filepath.Join(dst, name), filepath.Join(tmp, name)); rerr != nil {
			residual = append(residual, fmt.Sprintf("%s（%v）", filepath.Join(dst, name), rerr))
		}
	}
	if rerr := os.Remove(dst); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
		residual = append(residual, fmt.Sprintf("%s（%v）", dst, rerr))
	}
	if len(residual) > 0 {
		return wrapRollbackFailed(err, residual, tmp, dst)
	}
	return err
}

// restoreBackup puts a set-aside backup back at dst without ever deleting
// or overwriting whatever is at dst now: at restore time we have placed
// nothing there ourselves, so an occupied dst belongs to another process.
// If dst is occupied the backup is kept and an error naming it is
// returned so the original can be recovered by hand.
func restoreBackup(backup, dst string) error {
	if err := placeNoReplace(backup, dst); err != nil {
		if errors.Is(err, errRollbackFailed) {
			return fmt.Errorf("還原原目標時回滾失敗（%v），原目標保留在備份：%s", err, backup)
		}
		if errors.Is(err, errTargetExists) {
			return fmt.Errorf("目標已被其他程序建立，原目標保留在備份：%s", backup)
		}
		return fmt.Errorf("還原原目標失敗（%v），原目標保留在備份：%s", err, backup)
	}
	return nil
}

// removeAllWritable removes path even when it contains read-only files,
// which on Windows cannot be deleted until the read-only bit is cleared.
//
// Permission changes are kept to the minimum needed for deletion:
//   - Symlinks are removed as links, never chmod'ed: os.Chmod follows
//     symlinks and would change the permissions of files outside the
//     tree being deleted.
//   - On Unix, deleting a file needs write access to its directory, not
//     to the file itself, so regular files are never chmod'ed. That
//     also keeps hard links safe: chmod would change the shared inode
//     seen through every other link. Directories only gain the owner
//     bits they are missing so their contents can be listed and removed.
//   - On Windows the read-only attribute is per-file and blocks
//     deletion, so it is cleared only on files that actually have it.
//     For a hard-linked file that attribute is shared with the other
//     links; clearing it is unavoidable if the file must be deleted,
//     and it is the only permission change made.
func removeAllWritable(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		if err := os.Remove(path); err != nil {
			clearReadOnlyForDelete(path, info)
			return os.Remove(path)
		}
		return nil
	}
	_ = filepath.WalkDir(path, func(p string, de os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if de.Type()&os.ModeSymlink != 0 {
			return nil // remove the link itself; never touch its target
		}
		if de.IsDir() {
			if info, err := de.Info(); err == nil && info.Mode().Perm()&0o700 != 0o700 {
				_ = os.Chmod(p, info.Mode().Perm()|0o700)
			}
			return nil
		}
		if info, err := de.Info(); err == nil {
			clearReadOnlyForDelete(p, info)
		}
		return nil
	})
	return os.RemoveAll(path)
}

// clearReadOnlyForDelete clears the read-only bit that blocks deletion on
// Windows. It is a no-op on Unix and for symlinks.
func clearReadOnlyForDelete(path string, info os.FileInfo) {
	if runtime.GOOS != "windows" {
		return
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return
	}
	if info.Mode().Perm()&0o200 == 0 {
		_ = os.Chmod(path, info.Mode().Perm()|0o200)
	}
}

// replacePath moves the fully written staging path tmp onto dst without
// ever destroying the old dst first, honoring the conflict policy for a
// target that appeared while the operation was running: skip leaves it
// untouched, rename lands next to it, and only overwrite replaces it.
// It returns the final path and whether the target was skipped.
//
// Overwrite renames the old target aside as a backup first, renames tmp
// into place, and only then removes the backup. Go's Windows os.Rename
// uses MoveFileEx with MOVEFILE_REPLACE_EXISTING, so it can replace a
// file but not a directory, and replacement is not atomic; the backup
// dance covers directories and lets any failure before tmp lands restore
// the original. Backup names use the recognizable .kitefm-backup-*
// pattern so leftovers after a crash can be identified and recovered by
// hand; there is no automatic startup recovery.
func replacePath(tmp, dst string, policy ConflictPolicy) (string, bool, error) {
	if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
		if policy == PolicyOverwrite {
			// Overwrite was explicitly chosen; a target that appears
			// in the race window may be replaced.
			return dst, false, os.Rename(tmp, dst)
		}
		// Non-overwrite policies place atomically so a target created
		// by another process after the check above is not clobbered.
		err := placeNoReplace(tmp, dst)
		if err == nil || isWarningError(err) {
			return dst, false, err
		}
		if errors.Is(err, errRollbackFailed) {
			// Split state: never apply skip/rename policy or clean
			// up tmp, which holds part of the only copy.
			return dst, false, err
		}
		if !errors.Is(err, errTargetExists) {
			return dst, false, err
		}
		// dst appeared meanwhile; apply the conflict policy below.
	} else if err != nil {
		return dst, false, err
	}
	switch policy {
	case PolicySkip:
		_ = removeAllWritable(tmp)
		return dst, true, nil
	case PolicyRename:
		// Try each candidate with the atomic no-overwrite placement
		// instead of picking a name first and renaming onto it, so a
		// name taken in the race window is skipped, not overwritten.
		for i := 1; ; i++ {
			final := dst
			if i > 1 {
				dir := filepath.Dir(dst)
				base := filepath.Base(dst)
				ext := filepath.Ext(base)
				final = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(base, ext), i, ext))
			}
			err := placeNoReplace(tmp, final)
			if err == nil || isWarningError(err) {
				return final, false, err
			}
			if errors.Is(err, errRollbackFailed) {
				// Split state: do not try the next candidate name.
				return dst, false, err
			}
			if !errors.Is(err, errTargetExists) {
				return dst, false, err
			}
		}
	case PolicyOverwrite:
		// fall through to the backup dance below
	default:
		return dst, false, fmt.Errorf("目標已存在：%s", dst)
	}
	backup, err := tempSiblingPath(dst, ".kitefm-backup-*")
	if err != nil {
		return dst, false, err
	}
	if err := os.Rename(dst, backup); err != nil {
		return dst, false, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		if rerr := restoreBackup(backup, dst); rerr != nil {
			return dst, false, fmt.Errorf("%w（%v）", err, rerr)
		}
		return dst, false, err
	}
	if err := removeAllWritable(backup); err != nil {
		return dst, false, &warningError{msg: fmt.Sprintf("已覆寫，但舊目標備份刪除失敗：%s：%v", backup, err)}
	}
	return dst, false, nil
}

// guardCopyMove rejects copying or moving a path onto itself (including
// through symlinks or hard links), a directory into its own descendant,
// or any path onto one of its own ancestors (overwriting the parent
// directory would delete the source along with it).
func guardCopyMove(src, dst string) error {
	if sameFilePath(src, dst) {
		return errors.New("來源與目標是同一個檔案")
	}
	if isSameOrDescendantReal(dst, src) {
		return errors.New("目標是來源的父目錄，不能覆寫")
	}
	if st, err := os.Lstat(src); err == nil && st.IsDir() && isSameOrDescendantReal(src, dst) {
		return errors.New("不能複製或移動到自己的子目錄")
	}
	return nil
}

// copiedNode is one filesystem node a copy created, with the identity
// (device/inode via os.SameFile) it had right after landing.
type copiedNode struct {
	path string
	info os.FileInfo
}

// copiedChild is a destination child a copy created, with a snapshot of
// every node under it, so rollback can verify ownership before deleting
// and never remove a same-name file another process created meanwhile,
// or extra files another process added inside a copied directory.
type copiedChild struct {
	path  string
	nodes []copiedNode
	// unverified marks a child whose ownership cannot be confirmed
	// for every node (for example another process added a file
	// inside a copied directory while the copy was running).
	// Rollback keeps the whole tree and reports it as residual
	// instead of deleting anything under it.
	unverified bool
}

// snapshotCopiedChild records the identity of path and everything under
// it. Symlinks are recorded as links and never followed.
func snapshotCopiedChild(path string) (copiedChild, error) {
	child := copiedChild{path: path}
	err := filepath.WalkDir(path, func(p string, de os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := de.Info()
		if err != nil {
			return err
		}
		child.nodes = append(child.nodes, copiedNode{path: p, info: info})
		return nil
	})
	if err != nil {
		return copiedChild{}, err
	}
	return child, nil
}

// removeCopiedChildren deletes only nodes whose current identity still
// matches the snapshot taken when they landed. Anything that cannot be
// verified as ours is left in place and returned as residual paths for
// the caller to report, instead of being deleted on a name match alone.
func removeCopiedChildren(copied []copiedChild) []string {
	var residual []string
	for i := len(copied) - 1; i >= 0; i-- {
		if copied[i].unverified {
			if _, err := os.Lstat(copied[i].path); err == nil {
				residual = append(residual, copied[i].path)
			}
			continue
		}
		nodes := copied[i].nodes
		// WalkDir records parents before children, so reverse order
		// removes contents before their directories.
		for j := len(nodes) - 1; j >= 0; j-- {
			node := nodes[j]
			cur, err := os.Lstat(node.path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil || !os.SameFile(node.info, cur) {
				residual = append(residual, node.path)
				continue
			}
			if cur.IsDir() {
				err = os.Remove(node.path)
			} else {
				err = removeAllWritable(node.path)
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				residual = append(residual, node.path)
			}
		}
	}
	return residual
}

// expectedRelPaths lists the relative paths under root (including "."
// for root itself) before a copy starts. Rollback ownership is judged
// against this pre-copy expectation: a destination node that was not
// expected cannot be confirmed as ours, because an identity snapshot
// taken after the copy would just as happily record a file another
// process added during the copy.
func expectedRelPaths(root string) (map[string]bool, error) {
	expected := map[string]bool{}
	err := filepath.WalkDir(root, func(p string, de os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		expected[rel] = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	return expected, nil
}

// copyDirChildren copies every entry of src into dst. A child that
// succeeds with a warning (for example its old-target backup could not
// be deleted) does not stop the remaining children: warnings are
// collected and returned separately so a partial copy is never reported
// as a clean success, and a real error still aborts. copied lists only
// children this call verifiably created (absent before, landed after),
// with identity snapshots for rollback; a child whose copy failed is
// never registered, so rollback cannot delete a same-name file another
// process created in the meantime.
func copyDirChildren(src, dst string, policy ConflictPolicy, done *int64, report func(string), cancel func() bool,
	copyFn func(string, string, ConflictPolicy, *int64, func(string), func() bool) error) (copied []copiedChild, warnings []error, err error) {
	des, err := os.ReadDir(src)
	if err != nil {
		return nil, nil, err
	}
	for _, de := range des {
		if cancel != nil && cancel() {
			return copied, warnings, errCancelled
		}
		childSrc := filepath.Join(src, de.Name())
		childDst := filepath.Join(dst, de.Name())
		finalDst, skip, err := resolveConflict(childDst, policy)
		if err != nil {
			return copied, warnings, err
		}
		if skip {
			continue
		}
		// Only a destination that did not exist before the copy can
		// be ours to roll back. Any Lstat outcome other than a clean
		// "not there" is treated as pre-existing.
		_, lerr := os.Lstat(finalDst)
		preExisting := !errors.Is(lerr, os.ErrNotExist)
		// Record what the source tree contains before copying, so
		// ownership can be judged against a pre-copy expectation
		// instead of a post-copy snapshot alone.
		var expected map[string]bool
		var expectedErr error
		if !preExisting {
			expected, expectedErr = expectedRelPaths(childSrc)
		}
		copyErr := copyFn(childSrc, finalDst, policy, done, report, cancel)
		if copyErr != nil && !isWarningError(copyErr) {
			return copied, warnings, copyErr
		}
		if isWarningError(copyErr) {
			warnings = append(warnings, fmt.Errorf("%s：%w", de.Name(), copyErr))
		}
		if !preExisting {
			child, serr := snapshotCopiedChild(finalDst)
			if serr != nil || expectedErr != nil {
				// Ownership cannot be confirmed; rollback keeps
				// the tree and names it as residual.
				copied = append(copied, copiedChild{path: finalDst, unverified: true})
				continue
			}
			// Any landed node that was not in the pre-copy source
			// tree may belong to another process that added it
			// during the copy. Rather than guess which nodes are
			// ours, keep the whole child tree on rollback.
			for _, node := range child.nodes {
				rel, rerr := filepath.Rel(finalDst, node.path)
				if rerr != nil || !expected[rel] {
					child = copiedChild{path: finalDst, unverified: true}
					break
				}
			}
			copied = append(copied, child)
		}
	}
	return copied, warnings, nil
}

func copyPath(src, dst string, policy ConflictPolicy, done *int64, report func(string), cancel func() bool) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if err := guardCopyMove(src, dst); err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		// Stage the new link next to dst, then swap it in; the old target
		// is never deleted before the replacement exists.
		tmp, err := tempSiblingPath(dst, ".kitefm-link-*")
		if err != nil {
			return err
		}
		if err := os.Symlink(target, tmp); err != nil {
			return err
		}
		if _, _, err := replacePath(tmp, dst, policy); err != nil {
			removeStagingUnlessRollback(tmp, err)
			return err
		}
		return nil
	}
	if info.IsDir() {
		// If dst exists as a non-directory, set it aside as a backup and
		// restore it if the copy fails, instead of deleting it up front.
		// A non-directory that appeared during the operation is only
		// replaced under the overwrite policy.
		var backup string
		mergeExisting := false
		if st, err := os.Lstat(dst); err == nil && st.IsDir() {
			// A directory already at dst: only the overwrite policy
			// merges into it. Under skip/rename/ask it either was
			// resolved by the caller or appeared during the
			// operation, and must not be merged into.
			switch policy {
			case PolicySkip:
				return &warningError{msg: fmt.Sprintf("目標目錄已存在，略過：%s", dst)}
			case PolicyRename:
				dst = uniquePath(dst)
			case PolicyOverwrite:
				mergeExisting = true
			default:
				return fmt.Errorf("目標已存在：%s", dst)
			}
		} else if err == nil && !st.IsDir() {
			switch policy {
			case PolicySkip:
				return nil
			case PolicyRename:
				dst = uniquePath(dst)
			case PolicyOverwrite:
				backup, err = tempSiblingPath(dst, ".kitefm-backup-*")
				if err != nil {
					return err
				}
				if err := os.Rename(dst, backup); err != nil {
					return err
				}
			default:
				return fmt.Errorf("目標已存在：%s", dst)
			}
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		var copied []copiedChild
		createdDst := false
		fail := func(err error) error {
			if backup != "" {
				// dst is the directory we created after setting the
				// original aside. Remove only the children we copied
				// and can still verify as ours, then the directory
				// itself only if it is empty, so files another
				// process added meanwhile are not deleted; unverified
				// leftovers are named in the error, and if they keep
				// dst occupied, the backup is kept and named instead
				// of overwriting.
				residual := removeCopiedChildren(copied)
				if createdDst {
					_ = os.Remove(dst)
				}
				if len(residual) > 0 {
					err = fmt.Errorf("%w（無法確認所有權而保留的殘留路徑：%s）",
						err, strings.Join(residual, "、"))
				}
				if rerr := restoreBackup(backup, dst); rerr != nil {
					return fmt.Errorf("%w（%v）", err, rerr)
				}
			}
			return err
		}
		if !mergeExisting {
			// Claim dst with an exclusive Mkdir instead of MkdirAll,
			// so a same-name directory another process creates during
			// the operation is handled by policy instead of silently
			// merged into.
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return fail(err)
			}
			for {
				err := os.Mkdir(dst, 0o755)
				if err == nil {
					createdDst = true
					break
				}
				if !errors.Is(err, os.ErrExist) {
					return fail(err)
				}
				// dst appeared meanwhile.
				if backup != "" {
					// The original target is set aside; merging into
					// the racer would mix two trees and break restore.
					return fail(fmt.Errorf("目標已存在：%s", dst))
				}
				switch policy {
				case PolicySkip:
					return &warningError{msg: fmt.Sprintf("目標目錄已存在，略過：%s", dst)}
				case PolicyRename:
					dst = uniquePath(dst)
				case PolicyOverwrite:
					if st, lerr := os.Lstat(dst); lerr == nil && st.IsDir() {
						mergeExisting = true
					} else if lerr != nil && !errors.Is(lerr, os.ErrNotExist) {
						return fail(lerr)
					} else {
						return fail(fmt.Errorf("目標已存在：%s", dst))
					}
				default:
					return fail(fmt.Errorf("目標已存在：%s", dst))
				}
				if mergeExisting {
					break
				}
			}
		}
		var warnings []error
		copied, warnings, err = copyDirChildren(src, dst, policy, done, report, cancel, copyPath)
		if err != nil {
			if len(warnings) > 0 {
				err = fmt.Errorf("%w（另有警告：%v）", err, joinWarnings(warnings))
			}
			return fail(err)
		}
		if createdDst {
			_ = os.Chmod(dst, info.Mode().Perm())
		}
		_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
		if backup != "" {
			if err := removeAllWritable(backup); err != nil {
				warnings = append(warnings, &warningError{msg: fmt.Sprintf("已覆寫，但舊目標備份刪除失敗：%s：%v", backup, err)})
			}
		}
		return joinWarnings(warnings)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("不支援的檔案類型：%s", src)
	}
	if report != nil {
		report(src)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	// Write to a staging file in the same directory; dst is only replaced
	// after the copy fully succeeds, so cancel or write errors leave the
	// original target untouched.
	out, err := os.CreateTemp(filepath.Dir(dst), ".kitefm-copy-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	fail := func(err error) error {
		out.Close()
		_ = removeAllWritable(tmp)
		return err
	}
	buf := make([]byte, 256*1024)
	for {
		if cancel != nil && cancel() {
			return fail(errCancelled)
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return fail(werr)
			}
			*done += int64(n)
			if report != nil {
				report(src)
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return fail(rerr)
		}
	}
	if err := out.Close(); err != nil {
		_ = removeAllWritable(tmp)
		return err
	}
	finalDst, skipped, err := replacePath(tmp, dst, policy)
	if err != nil {
		removeStagingUnlessRollback(tmp, err)
		if isWarningError(err) {
			// The copy landed; only backup cleanup failed. Still apply
			// permissions below before reporting the warning.
			_ = os.Chmod(finalDst, info.Mode().Perm())
			_ = os.Chtimes(finalDst, info.ModTime(), info.ModTime())
		}
		return err
	}
	if skipped {
		return nil
	}
	// Permissions are applied after the file is in place: chmod'ing the
	// staging file first could make it read-only and block cleanup of
	// the staging path on Windows when replacement fails.
	_ = os.Chmod(finalDst, info.Mode().Perm())
	_ = os.Chtimes(finalDst, info.ModTime(), info.ModTime())
	return nil
}

// retryMovedSourceCleanup retries removing the source name after a
// move landed with a warning (the content is at dst, but the source
// name could not be removed). It deliberately does less than a
// recursive delete: a directory source is only removed when empty,
// because anything still inside it either failed to move or was added
// by another process after the move, and recursively deleting the
// source tree would destroy files that were never moved. A non-empty
// or identity-mismatched source is kept and reported as a warning
// naming the residual path.
func retryMovedSourceCleanup(src string, srcInfo os.FileInfo) error {
	cur, err := os.Lstat(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return &warningError{msg: fmt.Sprintf("已移動，但來源殘留未刪除：%s：%v", src, err)}
	}
	if srcInfo != nil && !os.SameFile(srcInfo, cur) {
		return &warningError{msg: fmt.Sprintf("已移動，但來源路徑已被其他程序取代，保留未刪除：%s", src)}
	}
	if cur.IsDir() {
		if err := os.Remove(src); err != nil {
			return &warningError{msg: fmt.Sprintf(
				"已移動，但來源目錄非空或無法刪除，保留未刪除（內含未搬移或他人新增的檔案）：%s：%v", src, err)}
		}
		return nil
	}
	// Single node (file or symlink): the read-only-aware removal is
	// safe here, it cannot recurse into anyone else's files.
	if err := removeAllWritable(src); err != nil {
		return &warningError{msg: fmt.Sprintf("已移動，但來源殘留未刪除：%s：%v", src, err)}
	}
	return nil
}

// sourceNode is one node of the source tree recorded before a
// copy-based move starts.
type sourceNode struct {
	path string
	info os.FileInfo
}

// snapshotSourceTree records every node under src (without following
// symlinks) before copying begins, so post-copy cleanup can tell the
// nodes that were actually copied apart from anything another process
// adds to the source tree while the copy runs.
func snapshotSourceTree(src string) ([]sourceNode, error) {
	var nodes []sourceNode
	err := filepath.WalkDir(src, func(p string, de os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := de.Info()
		if err != nil {
			return err
		}
		nodes = append(nodes, sourceNode{path: p, info: info})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return nodes, nil
}

// cleanupCopiedSource removes the source of a copy-based move after the
// copy has landed at dst. It never recursively deletes the source
// tree: only nodes recorded in the pre-copy snapshot are removed, and
// only when they are still the same file with unchanged size and
// modification time. Directories are removed only once empty, so a
// file another process added during the copy keeps its whole parent
// chain alive. Anything that cannot be confirmed as copied is kept
// and reported as a warning naming the residual source path.
func cleanupCopiedSource(src string, nodes []sourceNode) error {
	// Deleting children needs write access to their directories;
	// grant the owner bits a read-only source tree may be missing,
	// as the old recursive delete did.
	for _, n := range nodes {
		if n.info.IsDir() && n.info.Mode().Perm()&0o700 != 0o700 {
			if cur, err := os.Lstat(n.path); err == nil && os.SameFile(n.info, cur) {
				_ = os.Chmod(n.path, n.info.Mode().Perm()|0o700)
			}
		}
	}
	var residual []string
	// Snapshot order is parent-first; delete children before parents.
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		cur, err := os.Lstat(n.path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !os.SameFile(n.info, cur) {
			residual = append(residual, n.path)
			continue
		}
		if cur.IsDir() {
			// Only an empty directory goes; a non-empty one holds
			// files that were never copied (added during the copy
			// or kept below) and stays, with its parents.
			if err := os.Remove(n.path); err != nil {
				residual = append(residual, n.path)
			}
			continue
		}
		if cur.Mode().IsRegular() &&
			(cur.Size() != n.info.Size() || !cur.ModTime().Equal(n.info.ModTime())) {
			// Changed while copying: the copy at dst may not hold
			// the current content, so the source is the only
			// complete one. Keep it.
			residual = append(residual, n.path)
			continue
		}
		if err := os.Remove(n.path); err != nil {
			clearReadOnlyForDelete(n.path, cur)
			if err := os.Remove(n.path); err != nil {
				residual = append(residual, n.path)
			}
		}
	}
	if len(residual) > 0 {
		return &warningError{msg: fmt.Sprintf(
			"已移動，但來源未完全刪除，保留未刪除（內含複製期間新增、變更或無法確認已搬移的檔案）：%s", src)}
	}
	return nil
}

func movePath(src, dst string, policy ConflictPolicy, done *int64, report func(string), cancel func() bool) error {
	// Confirm the source exists before touching an existing target, so a
	// missing source can never cost the user the target as well.
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if err := guardCopyMove(src, dst); err != nil {
		return err
	}
	_, dstErr := os.Lstat(dst)
	if dstErr != nil && !errors.Is(dstErr, os.ErrNotExist) {
		return dstErr
	}
	dstExists := dstErr == nil
	if dstExists && policy != PolicyOverwrite {
		return fmt.Errorf("目標已存在：%s", dst)
	}
	if !dstExists {
		// Direct move. Under a non-overwrite policy use the atomic
		// no-overwrite placement so a target another process creates
		// after our check is refused, not clobbered; overwrite was
		// explicitly chosen, so a plain rename is fine there.
		var moveErr error
		if policy == PolicyOverwrite {
			moveErr = os.Rename(src, dst)
		} else {
			moveErr = placeNoReplace(src, dst)
			if errors.Is(moveErr, errRollbackFailed) {
				// Content is split between src and dst; a copy-based
				// fallback would treat the partial source as whole.
				// Checked before errTargetExists so the residual
				// paths in the error are never masked as a plain
				// name conflict.
				return moveErr
			}
			if errors.Is(moveErr, errTargetExists) {
				return fmt.Errorf("目標已存在：%s", dst)
			}
		}
		if isWarningError(moveErr) {
			// Landed, but the source name could not be removed (for
			// example a read-only file on Windows, or a file added
			// to a moved directory meanwhile). Retry cleanup
			// without ever recursively deleting the source tree:
			// whatever remains is kept and named in the warning.
			moveErr = retryMovedSourceCleanup(src, srcInfo)
		}
		if moveErr == nil || isWarningError(moveErr) {
			if st, err := os.Stat(dst); err == nil && !st.IsDir() {
				*done += st.Size()
			}
			if report != nil {
				report(src)
			}
			return moveErr
		}
		// Cross-device or other failure: copy to a staging path next
		// to dst and only move it into place once the copy fully
		// succeeds. A failed copy removes only our own staging path,
		// never dst, which another process may have created meanwhile;
		// replacePath applies the conflict policy if dst appeared.
		staging, err := tempSiblingPath(dst, ".kitefm-move-*")
		if err != nil {
			return err
		}
		// Record the source tree before copying so cleanup afterwards
		// removes only nodes confirmed copied, never files another
		// process adds to the source during the copy.
		srcNodes, err := snapshotSourceTree(src)
		if err != nil {
			return err
		}
		var warnings []error
		if err := copyPath(src, staging, PolicyOverwrite, done, report, cancel); err != nil {
			if !isWarningError(err) {
				removeStagingUnlessRollback(staging, err)
				return err
			}
			// The staged copy landed; only cleanup inside it failed.
			warnings = append(warnings, err)
		}
		_, skipped, err := replacePath(staging, dst, policy)
		if err != nil && !isWarningError(err) {
			if !errors.Is(err, errRollbackFailed) {
				// On rollback failure the staging tree holds part of
				// the only copy; keep it for manual recovery.
				_ = removeAllWritable(staging)
			}
			return err
		}
		if isWarningError(err) {
			// dst landed (for example the old-target backup could not
			// be deleted after a concurrent overwrite); the move is
			// not done until src is removed, so continue instead of
			// returning early and leaving both copies behind.
			warnings = append(warnings, err)
		}
		if skipped {
			return fmt.Errorf("目標已存在：%s", dst)
		}
		if err := cleanupCopiedSource(src, srcNodes); err != nil {
			warnings = append(warnings, err)
		}
		return joinWarnings(warnings)
	}
	// Overwrite: never delete dst before the move is known to succeed.
	// Set dst aside as a backup, move src into place (rename, or staged
	// copy for cross-device), and only then drop the backup. On failure
	// the backup is restored so the original target survives. Backup
	// names use the recognizable .kitefm-backup-* pattern for manual
	// recovery after a crash; there is no automatic startup recovery.
	backup, err := tempSiblingPath(dst, ".kitefm-backup-*")
	if err != nil {
		return err
	}
	if err := os.Rename(dst, backup); err != nil {
		return err
	}
	// restore is only reached before anything of ours has landed at
	// dst, so dst is either absent or was created by another process
	// meanwhile. It must never be deleted here: restoreBackup places
	// the backup back only if the name is still free, and otherwise
	// keeps the backup and names it in the error.
	restore := func(err error) error {
		if rerr := restoreBackup(backup, dst); rerr != nil {
			return fmt.Errorf("%w（%v）", err, rerr)
		}
		return err
	}
	var warnings []error
	if err := os.Rename(src, dst); err != nil {
		staging, serr := tempSiblingPath(dst, ".kitefm-move-*")
		if serr != nil {
			return restore(serr)
		}
		srcNodes, serr := snapshotSourceTree(src)
		if serr != nil {
			return restore(serr)
		}
		if cerr := copyPath(src, staging, PolicyOverwrite, done, report, cancel); cerr != nil {
			if !isWarningError(cerr) {
				removeStagingUnlessRollback(staging, cerr)
				return restore(cerr)
			}
			warnings = append(warnings, cerr)
		}
		if rerr := os.Rename(staging, dst); rerr != nil {
			_ = removeAllWritable(staging)
			return restore(rerr)
		}
		// dst has landed; a source that cannot be confirmed fully
		// copied is kept and warned about, not recursively deleted.
		// The overwrite itself is complete, so the old-target backup
		// is still dropped below.
		if cerr := cleanupCopiedSource(src, srcNodes); cerr != nil {
			warnings = append(warnings, cerr)
		}
	} else {
		if st, err := os.Stat(dst); err == nil && !st.IsDir() {
			*done += st.Size()
		}
		if report != nil {
			report(src)
		}
	}
	if err := removeAllWritable(backup); err != nil {
		warnings = append(warnings, &warningError{msg: fmt.Sprintf("已覆寫，但舊目標備份刪除失敗：%s：%v", backup, err)})
	}
	return joinWarnings(warnings)
}

func validateName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return errors.New("名稱不能是空的、. 或 ..")
	}
	if strings.ContainsAny(name, `/\`) {
		return errors.New("名稱不能包含路徑分隔符號")
	}
	if strings.ContainsRune(name, 0) {
		return errors.New("名稱不能包含 NUL")
	}
	if runtime.GOOS == "windows" {
		if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
			return errors.New("Windows 名稱不能以句點或空格結尾")
		}
		if strings.ContainsAny(name, `<>:"|?*`) {
			return errors.New(`Windows 名稱不能包含 < > : " | ? *`)
		}
		stem := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
		switch stem {
		case "CON", "PRN", "AUX", "NUL",
			"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
			"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
			return fmt.Errorf("%s 是 Windows 保留名稱", stem)
		}
	}
	return nil
}

func isProtectedPath(path, configPath string) bool {
	clean := filepath.Clean(path)
	if clean == filepath.VolumeName(clean)+string(filepath.Separator) || clean == string(filepath.Separator) {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil && samePath(clean, home) {
		return true
	}
	if configPath != "" {
		if samePath(clean, filepath.Dir(configPath)) || samePath(clean, configPath) {
			return true
		}
	}
	return false
}

type trashRecord struct {
	Original string
	Stored   string
}

func moveToTrash(paths []string, configPath string, progress progressFunc, cancel func() bool) ([]trashRecord, []error) {
	dir := trashDir(configPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, []error{err}
	}
	stamp := time.Now().Format("20060102-150405")
	batch := filepath.Join(dir, stamp)
	for i := 2; ; i++ {
		if _, err := os.Lstat(batch); errors.Is(err, os.ErrNotExist) {
			break
		}
		batch = filepath.Join(dir, fmt.Sprintf("%s-%d", stamp, i))
	}
	if err := os.MkdirAll(batch, 0o700); err != nil {
		return nil, []error{err}
	}
	var records []trashRecord
	var errs []error
	var done int64
	report := func(current string) {
		if progress != nil {
			progress(Progress{Label: "移到回收區", Current: current, Done: done})
		}
	}
	for _, src := range paths {
		if isProtectedPath(src, configPath) {
			errs = append(errs, fmt.Errorf("%s：受保護路徑，拒絕刪除", src))
			continue
		}
		dst := uniquePath(filepath.Join(batch, filepath.Base(src)))
		if err := movePath(src, dst, PolicyRename, &done, report, cancel); err != nil {
			errs = append(errs, fmt.Errorf("%s：%w", src, err))
			if !isWarningError(err) {
				continue
			}
			// Warning means the item landed in the trash and only
			// cleanup failed; record it so undo can still find it.
		}
		records = append(records, trashRecord{Original: src, Stored: dst})
	}
	return records, errs
}

// restoreTrash moves records back to their original locations and returns
// the records that could not be restored, so callers can keep them for a
// later retry instead of losing track of them. A warningError means the
// item landed back and only cleanup failed: the record is dropped as
// restored and the warning is reported, never kept for a retry that
// would look for a stored path that no longer exists.
func restoreTrash(records []trashRecord) ([]trashRecord, []error) {
	return restoreTrashWith(records, movePath)
}

func restoreTrashWith(records []trashRecord,
	moveFn func(string, string, ConflictPolicy, *int64, func(string), func() bool) error) ([]trashRecord, []error) {
	var remaining []trashRecord
	var errs []error
	var done int64
	for _, rec := range records {
		dst := rec.Original
		if _, err := os.Lstat(dst); err == nil {
			dst = uniquePath(dst)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			errs = append(errs, err)
			remaining = append(remaining, rec)
			continue
		}
		if err := moveFn(rec.Stored, dst, PolicyRename, &done, nil, nil); err != nil {
			errs = append(errs, fmt.Errorf("%s：%w", rec.Original, err))
			if !isWarningError(err) {
				remaining = append(remaining, rec)
			}
		}
	}
	return remaining, errs
}

func rootItems() []Favorite {
	if runtime.GOOS == "windows" {
		var out []Favorite
		for c := 'A'; c <= 'Z'; c++ {
			p := string(c) + `:\`
			if _, err := os.Stat(p); err == nil {
				out = append(out, Favorite{Name: string(c) + ":", Path: p})
			}
		}
		return out
	}
	out := []Favorite{{Name: "/", Path: "/"}}
	for _, base := range []string{"/mnt", "/media", "/Volumes"} {
		des, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, de := range des {
			if de.IsDir() {
				out = append(out, Favorite{Name: de.Name(), Path: filepath.Join(base, de.Name())})
			}
		}
	}
	return out
}

func isBinaryFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 8192)
	n, _ := f.Read(buf)
	for _, b := range buf[:n] {
		if b == 0 {
			return true
		}
	}
	return false
}

func readPreview(path string, maxBytes int64) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		des, err := os.ReadDir(path)
		if err != nil {
			return "", err
		}
		var lines []string
		for i, de := range des {
			if i >= 100 {
				lines = append(lines, fmt.Sprintf("… 還有 %d 個項目", len(des)-100))
				break
			}
			name := de.Name()
			if de.IsDir() {
				name += "/"
			}
			lines = append(lines, sanitizeDisplay(name))
		}
		if len(lines) == 0 {
			return "（空資料夾）", nil
		}
		return strings.Join(lines, "\n"), nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return "", err
	}
	for _, b := range data {
		if b == 0 {
			return fmt.Sprintf("（二進位檔，%s）", formatSize(info.Size())), nil
		}
	}
	text := strings.ToValidUTF8(string(data), "�")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if info.Size() > maxBytes {
		text += "\n…（只顯示前段）"
	}
	return text, nil
}
