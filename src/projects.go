package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Project is one registered project directory. The slimmed-down KiteFM
// records only what jumping needs: a name, where it lives, and when it was
// last jumped to (for ordering the picker).
type Project struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	LastUsed time.Time `json:"last_used,omitempty"`
}

type projectStore struct {
	Projects []Project `json:"projects"`
}

// reservedNames cannot be project names because they are subcommands.
var reservedNames = map[string]bool{
	"add": true, "list": true, "update": true, "remove": true,
	"check": true, "help": true, "files": true, "upgrade": true, "browse": true,
}

func projectsPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "projects.json")
}

const maxProjectsBytes = 1 << 20

func loadProjects(path string) (projectStore, error) {
	var store projectStore
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return store, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxProjectsBytes+1))
	if err != nil {
		return store, err
	}
	if len(data) > maxProjectsBytes {
		return store, errors.New("projects.json 超過 1 MiB，拒絕讀取")
	}
	if err := json.Unmarshal(data, &store); err != nil {
		return store, fmt.Errorf("projects.json 解析失敗：%w", err)
	}
	store.Projects = cleanProjects(store.Projects)
	for _, p := range store.Projects {
		if !filepath.IsAbs(p.Path) || strings.ContainsAny(p.Path, "\r\n") {
			return store, fmt.Errorf("projects.json 裡專案「%s」的路徑不是絕對路徑或含換行：%q，請修正或移除該筆登記", p.Name, p.Path)
		}
	}
	return store, nil
}

// withProjectsLock serializes read-modify-write of projects.json across
// processes so concurrent terminals cannot overwrite each other's changes
// with a stale snapshot.
func withProjectsLock(storePath string, fn func() error) error {
	release, err := acquireFileLock(storePath+".lock", 5*time.Second)
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

// confirmAndTouch reloads the store under lock after the user picks a
// project, verifies the registration still points at the same path, and
// updates only that entry's last-used time. Other terminals' changes made
// while the picker was open are preserved. A failure to record the
// timestamp is returned as warnErr and must not block the jump; only lock,
// load, and registration-changed failures are fatal.
func confirmAndTouch(storePath string, selected Project, now time.Time) (warnErr error, err error) {
	err = withProjectsLock(storePath, func() error {
		store, err := loadProjects(storePath)
		if err != nil {
			return err
		}
		i := findProject(store.Projects, selected.Name)
		if i < 0 || !samePath(store.Projects[i].Path, selected.Path) {
			return fmt.Errorf("專案「%s」的登記已異動，請重新選擇", selected.Name)
		}
		store.Projects[i].LastUsed = now
		warnErr = saveProjects(storePath, store)
		return nil
	})
	return warnErr, err
}

// resolveProjectPath turns a user-supplied project path into an absolute
// one without rewriting it: the shell already removed quotes, so no
// trimming or unquoting here (a trailing space can be part of the real
// directory name). Only ~ expansion and relative-to-cwd joining apply.
func resolveProjectPath(p, cwd string) (string, error) {
	if p == "" {
		return "", errors.New("路徑是空的")
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[1:])
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	return filepath.Clean(p), nil
}

func saveProjects(path string, store projectStore) error {
	store.Projects = cleanProjects(store.Projects)
	if store.Projects == nil {
		store.Projects = []Project{}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > maxProjectsBytes {
		return errors.New("projects.json 超過 1 MiB，拒絕寫入（舊檔未動）")
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".projects-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func cleanProjects(in []Project) []Project {
	seenName := map[string]bool{}
	seenPath := map[string]bool{}
	out := make([]Project, 0, len(in))
	for _, p := range in {
		p.Name = strings.TrimSpace(p.Name)
		// Path is kept verbatim: a trailing space can be part of a real
		// directory name, and trimming would silently point elsewhere.
		if p.Name == "" || p.Path == "" {
			continue
		}
		nk := strings.ToLower(p.Name)
		pk := pathKey(p.Path)
		if seenName[nk] || seenPath[pk] {
			continue
		}
		seenName[nk] = true
		seenPath[pk] = true
		out = append(out, p)
	}
	return out
}

// sortProjects orders by most recently used, then by name.
func sortProjects(in []Project) []Project {
	out := append([]Project(nil), in...)
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].LastUsed.Equal(out[j].LastUsed) {
			return out[i].LastUsed.After(out[j].LastUsed)
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func projectExists(p Project) bool {
	st, err := os.Stat(p.Path)
	return err == nil && st.IsDir()
}

func findProject(projects []Project, name string) int {
	for i, p := range projects {
		if strings.EqualFold(p.Name, name) {
			return i
		}
	}
	return -1
}

func validateProjectName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("專案名稱是空的")
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("專案名稱不能以 - 開頭：%s", name)
	}
	if reservedNames[strings.ToLower(name)] {
		return fmt.Errorf("「%s」是保留字，不能當專案名稱", name)
	}
	return nil
}

func validateProjectDir(path string) error {
	if !filepath.IsAbs(path) {
		// e.g. cwd was deleted and Getwd fell back to ".": registering a
		// relative path would write a store loadProjects then refuses.
		return fmt.Errorf("路徑不是絕對路徑，無法登記：%s", path)
	}
	if strings.ContainsAny(path, "\r\n") {
		return fmt.Errorf("路徑含換行，無法登記：%q", path)
	}
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("路徑不存在：%s", path)
	}
	if !st.IsDir() {
		return fmt.Errorf("路徑不是資料夾：%s", path)
	}
	return nil
}

func addProject(store *projectStore, name, path string) (Project, error) {
	name = strings.TrimSpace(name)
	if err := validateProjectName(name); err != nil {
		return Project{}, err
	}
	if err := validateProjectDir(path); err != nil {
		return Project{}, err
	}
	if i := findProject(store.Projects, name); i >= 0 {
		return Project{}, fmt.Errorf("專案「%s」已登記（%s）；搬家請用 kitefm update %s", store.Projects[i].Name, store.Projects[i].Path, store.Projects[i].Name)
	}
	for _, p := range store.Projects {
		if samePath(p.Path, path) {
			return Project{}, fmt.Errorf("這個路徑已登記為專案「%s」", p.Name)
		}
	}
	proj := Project{Name: name, Path: path}
	store.Projects = append(store.Projects, proj)
	return proj, nil
}

func updateProject(store *projectStore, name, path string) (Project, error) {
	i := findProject(store.Projects, name)
	if i < 0 {
		return Project{}, fmt.Errorf("找不到專案「%s」；先用 kitefm list 看已登記的專案", name)
	}
	if err := validateProjectDir(path); err != nil {
		return Project{}, err
	}
	for j, p := range store.Projects {
		if j != i && samePath(p.Path, path) {
			return Project{}, fmt.Errorf("這個路徑已登記為專案「%s」", p.Name)
		}
	}
	store.Projects[i].Path = path
	return store.Projects[i], nil
}

func removeProject(store *projectStore, name string) (Project, error) {
	i := findProject(store.Projects, name)
	if i < 0 {
		return Project{}, fmt.Errorf("找不到專案「%s」；先用 kitefm list 看已登記的專案", name)
	}
	proj := store.Projects[i]
	store.Projects = append(store.Projects[:i], store.Projects[i+1:]...)
	return proj, nil
}

func missingProjects(projects []Project) []Project {
	var out []Project
	for _, p := range projects {
		if !projectExists(p) {
			out = append(out, p)
		}
	}
	return out
}

// matchProjects ranks matches for a keyword: exact name, name prefix, name
// contains, then path contains. Within a rank, recently used comes first.
func matchProjects(projects []Project, keyword string) []Project {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	if kw == "" {
		return sortProjects(projects)
	}
	rank := func(p Project) int {
		name := strings.ToLower(p.Name)
		switch {
		case name == kw:
			return 0
		case strings.HasPrefix(name, kw):
			return 1
		case strings.Contains(name, kw):
			return 2
		case strings.Contains(strings.ToLower(p.Path), kw):
			return 3
		}
		return -1
	}
	var out []Project
	for _, p := range sortProjects(projects) {
		if rank(p) >= 0 {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i]) < rank(out[j]) })
	return out
}

// resolveKeyword returns the single project a keyword unambiguously means,
// or nil plus the candidate matches when the user has to choose.
func resolveKeyword(projects []Project, keyword string) (*Project, []Project) {
	matches := matchProjects(projects, keyword)
	if len(matches) == 1 {
		return &matches[0], matches
	}
	return nil, matches
}

func isProjectSubcommand(s string) bool {
	switch strings.ToLower(s) {
	case "add", "list", "update", "remove", "check", "help":
		return true
	}
	return false
}

func looksLikePath(s string) bool {
	return s == "." || s == ".." || strings.ContainsAny(s, `/\`) || strings.HasPrefix(s, "~")
}

// runProjectCommand handles add/list/update/remove/check. It never changes
// the shell directory; jumping is handled by the caller.
func runProjectCommand(args []string, storePath, cwd string, out io.Writer) error {
	cmd := strings.ToLower(args[0])
	rest := args[1:]

	if cmd == "help" {
		fmt.Fprint(out, projectUsage)
		return nil
	}

	if cmd == "add" || cmd == "update" || cmd == "remove" {
		return withProjectsLock(storePath, func() error {
			return runProjectCommandLocked(cmd, rest, storePath, cwd, out)
		})
	}
	return runProjectCommandLocked(cmd, rest, storePath, cwd, out)
}

func runProjectCommandLocked(cmd string, rest []string, storePath, cwd string, out io.Writer) error {
	store, err := loadProjects(storePath)
	if err != nil {
		return err
	}

	switch cmd {
	case "add":
		name, path := "", cwd
		switch len(rest) {
		case 0:
			name = filepath.Base(cwd)
		case 1:
			if looksLikePath(rest[0]) {
				abs, err := resolveProjectPath(rest[0], cwd)
				if err != nil {
					return err
				}
				path, name = abs, filepath.Base(abs)
			} else {
				name = rest[0]
			}
		case 2:
			abs, err := resolveProjectPath(rest[1], cwd)
			if err != nil {
				return err
			}
			name, path = rest[0], abs
		default:
			return errors.New("用法：kitefm add [名稱] [路徑]")
		}
		proj, err := addProject(&store, name, path)
		if err != nil {
			return err
		}
		if err := saveProjects(storePath, store); err != nil {
			return err
		}
		fmt.Fprintf(out, "已登記專案「%s」→ %s\n", proj.Name, proj.Path)
		return nil

	case "list":
		if len(rest) > 0 {
			return errors.New("用法：kitefm list")
		}
		if len(store.Projects) == 0 {
			fmt.Fprintln(out, "尚無登記專案。在專案資料夾執行 kitefm add 即可登記。")
			return nil
		}
		for _, p := range sortProjects(store.Projects) {
			mark := ""
			if !projectExists(p) {
				mark = "  [不存在]"
			}
			fmt.Fprintf(out, "%s\t%s%s\n", p.Name, p.Path, mark)
		}
		return nil

	case "update":
		if len(rest) < 1 || len(rest) > 2 {
			return errors.New("用法：kitefm update <名稱> [新路徑]（省略路徑用目前資料夾）")
		}
		path := cwd
		if len(rest) == 2 {
			abs, err := resolveProjectPath(rest[1], cwd)
			if err != nil {
				return err
			}
			path = abs
		}
		proj, err := updateProject(&store, rest[0], path)
		if err != nil {
			return err
		}
		if err := saveProjects(storePath, store); err != nil {
			return err
		}
		fmt.Fprintf(out, "已更新專案「%s」→ %s\n", proj.Name, proj.Path)
		return nil

	case "remove":
		if len(rest) < 1 {
			return errors.New("用法：kitefm remove <名稱>")
		}
		proj, err := removeProject(&store, strings.Join(rest, " "))
		if err != nil {
			return err
		}
		if err := saveProjects(storePath, store); err != nil {
			return err
		}
		fmt.Fprintf(out, "已移除專案「%s」的登記（%s），檔案未動。\n", proj.Name, proj.Path)
		return nil

	case "check":
		if len(rest) > 0 {
			return errors.New("用法：kitefm check")
		}
		missing := missingProjects(store.Projects)
		if len(missing) == 0 {
			fmt.Fprintf(out, "全部專案路徑都存在（共 %d 個）。\n", len(store.Projects))
			return nil
		}
		for _, p := range missing {
			fmt.Fprintf(out, "不存在\t%s\t%s\n", p.Name, p.Path)
		}
		fmt.Fprintln(out, "搬家後可用 kitefm update <名稱> 更新路徑，或 kitefm remove <名稱> 移除登記。")
		return nil
	}
	return fmt.Errorf("未知命令：%s", cmd)
}

const projectUsage = `KiteFM — 專案目錄跳轉

用法：
  kitefm                    開三欄畫面（左登記/中樹/右目錄預覽），打字篩選，Enter 跳轉，Tab 切左/中欄，Esc 取消
  kitefm browse             同三欄畫面，樹游標停在目前資料夾；Enter/g 跳轉，a 登記，右欄僅預覽
  kitefm <關鍵字>           唯一符合直接跳；多個符合開清單選
  kitefm add [名稱] [路徑]  登記專案（省略名稱用資料夾名，省略路徑用目前資料夾）
  kitefm list               列出已登記專案
  kitefm update <名稱> [路徑]  更新專案路徑（省略路徑用目前資料夾）
  kitefm remove <名稱>      移除登記（不刪檔案）
  kitefm check              檢查哪些登記路徑已不存在
  kitefm upgrade            從 GitHub Release 更新到最新版（手動觸發才連網）
  kitefm upgrade --check    只檢查有沒有新版，不下載
  kitefm --files [目錄]     舊版檔案總管（試用期保留）

選項：
  --config <path>   指定設定檔（projects.json 放在同目錄）
  --portable        設定與 projects.json 放在執行檔旁
  --version         顯示版本
`
