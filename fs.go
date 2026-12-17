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
		if samePath(src, dst) {
			errs = append(errs, fmt.Errorf("%s：來源與目標相同", src))
			continue
		}
		if st, err := os.Lstat(src); err == nil && st.IsDir() && isDescendant(src, dst) {
			errs = append(errs, fmt.Errorf("%s：不能複製或移動到自己的子目錄", src))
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

func copyPath(src, dst string, policy ConflictPolicy, done *int64, report func(string), cancel func() bool) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(dst); err == nil {
			if err := os.RemoveAll(dst); err != nil {
				return err
			}
		}
		return os.Symlink(target, dst)
	}
	if info.IsDir() {
		if st, err := os.Lstat(dst); err == nil && !st.IsDir() {
			if err := os.RemoveAll(dst); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
			return err
		}
		des, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, de := range des {
			if cancel != nil && cancel() {
				return errCancelled
			}
			childSrc := filepath.Join(src, de.Name())
			childDst := filepath.Join(dst, de.Name())
			finalDst, skip, err := resolveConflict(childDst, policy)
			if err != nil {
				return err
			}
			if skip {
				continue
			}
			if err := copyPath(childSrc, finalDst, policy, done, report, cancel); err != nil {
				return err
			}
		}
		_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
		return nil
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
	if st, err := os.Lstat(dst); err == nil && st.IsDir() {
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	buf := make([]byte, 256*1024)
	for {
		if cancel != nil && cancel() {
			out.Close()
			return errCancelled
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				out.Close()
				return werr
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
			out.Close()
			return rerr
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	_ = os.Chmod(dst, info.Mode().Perm())
	_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
	return nil
}

func movePath(src, dst string, policy ConflictPolicy, done *int64, report func(string), cancel func() bool) error {
	if _, err := os.Lstat(dst); err == nil && policy == PolicyOverwrite {
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
	}
	if err := os.Rename(src, dst); err == nil {
		if st, err := os.Stat(dst); err == nil && !st.IsDir() {
			*done += st.Size()
		}
		if report != nil {
			report(src)
		}
		return nil
	}
	// Cross-device or other rename failure: copy, then remove the source only
	// after the copy succeeds.
	if err := copyPath(src, dst, policy, done, report, cancel); err != nil {
		return err
	}
	return os.RemoveAll(src)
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
			continue
		}
		records = append(records, trashRecord{Original: src, Stored: dst})
	}
	return records, errs
}

func restoreTrash(records []trashRecord) []error {
	var errs []error
	var done int64
	for _, rec := range records {
		dst := rec.Original
		if _, err := os.Lstat(dst); err == nil {
			dst = uniquePath(dst)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := movePath(rec.Stored, dst, PolicyRename, &done, nil, nil); err != nil {
			errs = append(errs, fmt.Errorf("%s：%w", rec.Original, err))
		}
	}
	return errs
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
