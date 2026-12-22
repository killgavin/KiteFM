package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var version = "0.3.0-dev"

func main() {
	var (
		configFlag  = flag.String("config", "", "設定檔路徑（projects.json 放在同目錄）")
		portable    = flag.Bool("portable", false, "設定與 projects.json 放在執行檔旁")
		noColor     = flag.Bool("no-color", false, "停用顏色")
		cwdFile     = flag.String("cwd-file", "", "跳轉時把目標目錄寫到此檔案（供 shell wrapper 使用）")
		filesMode   = flag.Bool("files", false, "舊版檔案總管（試用期保留）")
		listPath    = flag.String("list", "", "舊版非互動模式：列出指定目錄後離開")
		showVersion = flag.Bool("version", false, "顯示版本")
	)
	flag.Usage = func() {
		fmt.Fprint(os.Stderr, projectUsage)
	}
	flag.Parse()

	if *showVersion {
		fmt.Println("kitefm", version)
		return
	}

	configPath, err := resolveConfigPath(*configFlag, *portable)
	if err != nil {
		fatal(err)
	}
	args := flag.Args()

	// 舊版檔案總管：試用期保留在 --files 後面，預設體驗已改為專案跳轉。
	if *filesMode || *listPath != "" {
		runLegacy(configPath, *listPath, args, *noColor, *cwdFile)
		return
	}

	storePath := projectsPath(configPath)
	cwd := mustGetwd()

	if len(args) > 0 && strings.EqualFold(args[0], "upgrade") {
		if err := runUpgrade(args[1:], os.Stdout); err != nil {
			fatal(err)
		}
		return
	}

	if len(args) > 0 && isProjectSubcommand(args[0]) {
		if err := runProjectCommand(args, storePath, cwd, os.Stdout); err != nil {
			fatal(err)
		}
		return
	}

	// 專案跳轉：無關鍵字開清單；唯一符合直接跳；多個符合開清單篩選。
	startBrowse := len(args) > 0 && strings.EqualFold(args[0], "browse")
	if startBrowse {
		if len(args) > 1 {
			fatal(fmt.Errorf("kitefm browse 不接受額外引數：%s", strings.Join(args[1:], " ")))
		}
		args = args[1:]
	}
	keyword := strings.Join(args, " ")
	store, err := loadProjects(storePath)
	if err != nil {
		fatal(err)
	}
	var selected *Project
	if keyword != "" {
		if proj, _ := resolveKeyword(store.Projects, keyword); proj != nil {
			selected = proj
		}
	}
	if selected == nil {
		if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
			if startBrowse {
				fatal(fmt.Errorf("資料夾瀏覽需要在互動終端機中執行"))
			}
			matches := matchProjects(store.Projects, keyword)
			if len(matches) == 0 {
				fatal(fmt.Errorf("沒有符合「%s」的專案；用 kitefm list 查看已登記專案", keyword))
			}
			var names []string
			for _, p := range matches {
				names = append(names, p.Name)
			}
			fatal(fmt.Errorf("「%s」符合多個專案：%s", keyword, strings.Join(names, "、")))
		}
		browseStart := cwd
		if st, err := os.Stat(browseStart); err != nil || !st.IsDir() || !filepath.IsAbs(browseStart) {
			home, err := os.UserHomeDir()
			if err != nil || !filepath.IsAbs(home) {
				fatal(fmt.Errorf("目前目錄無法使用，且找不到家目錄"))
			}
			browseStart = home
		}
		register := func(name, path string) ([]Project, error) {
			var refreshed []Project
			err := withProjectsLock(storePath, func() error {
				latest, err := loadProjects(storePath)
				if err != nil {
					return err
				}
				if _, err := addProject(&latest, name, path); err != nil {
					return err
				}
				if err := saveProjects(storePath, latest); err != nil {
					return err
				}
				refreshed = latest.Projects
				return nil
			})
			return refreshed, err
		}
		result, err := runPicker(store.Projects, keyword, startBrowse, browseStart, register, colorEnabled(*noColor))
		if err != nil {
			fatal(err)
		}
		if result.jumpPath != "" {
			if err := validateJumpPath(result.jumpPath); err != nil {
				fatal(err)
			}
			// 從資料夾瀏覽直接跳轉（未登記也可以）。
			if *cwdFile != "" {
				if err := os.WriteFile(*cwdFile, []byte(result.jumpPath+"\n"), 0o600); err != nil {
					fatal(err)
				}
				return
			}
			fmt.Printf("Set-Location -LiteralPath '%s'\n", strings.ReplaceAll(result.jumpPath, "'", "''"))
			return
		}
		selected = result.project
	}
	if selected == nil {
		return // 使用者取消，留在原目錄
	}
	if err := validateJumpPath(selected.Path); err != nil {
		fatal(fmt.Errorf("專案「%s」%v（搬家後用 kitefm update %s 更新）", selected.Name, err, selected.Name))
	}
	if warnErr, err := confirmAndTouch(storePath, *selected, time.Now()); err != nil {
		fatal(err)
	} else if warnErr != nil {
		fmt.Fprintf(os.Stderr, "kitefm: 記錄最近使用時間失敗：%v\n", warnErr)
	}
	if *cwdFile != "" {
		if err := os.WriteFile(*cwdFile, []byte(selected.Path+"\n"), 0o600); err != nil {
			fatal(err)
		}
		return
	}
	// 沒有 wrapper 時子程式無法改變父 shell 目錄，印出指令供貼上執行。
	fmt.Printf("Set-Location -LiteralPath '%s'\n", strings.ReplaceAll(selected.Path, "'", "''"))
}

func runLegacy(configPath, listPath string, args []string, noColor bool, cwdFile string) {
	cfg, err := loadConfig(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "設定檔讀取失敗，使用預設值：%v\n", err)
		cfg = defaultConfig()
	}
	if listPath != "" {
		if err := runList(listPath, cfg); err != nil {
			fatal(err)
		}
		return
	}
	start := ""
	if len(args) > 0 {
		start = args[0]
	} else if cfg.RestoreLast && cfg.LastPath != "" {
		if st, err := os.Stat(cfg.LastPath); err == nil && st.IsDir() {
			start = cfg.LastPath
		}
	}
	if start == "" {
		start, _ = os.Getwd()
	}
	abs, err := expandPath(start, mustGetwd())
	if err != nil {
		fatal(err)
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		if err == nil && !st.IsDir() {
			abs = filepath.Dir(abs)
		} else {
			fatal(fmt.Errorf("起始目錄不存在：%s", abs))
		}
	}
	app := NewApp(cfg, configPath, abs, colorEnabled(noColor), cwdFile)
	if err := app.Run(); err != nil {
		fatal(err)
	}
	if app.exitDir != "" && cwdFile == "" {
		fmt.Printf("Set-Location '%s'\n", strings.ReplaceAll(app.exitDir, "'", "''"))
	}
}

func mustGetwd() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

func runList(path string, cfg Config) error {
	abs, err := expandPath(path, mustGetwd())
	if err != nil {
		return err
	}
	entries, err := listEntries(abs, cfg.ShowHidden, "", cfg.Sort, cfg.SortDesc)
	if err != nil {
		return err
	}
	for _, e := range entries {
		kind := "file"
		if e.IsDir {
			kind = "dir"
		}
		if e.IsLink {
			kind = "link"
		}
		fmt.Printf("%s\t%s\t%s\t%s\n", kind, formatSize(e.Size), formatTime(e.ModTime), sanitizeDisplay(e.Name))
	}
	return nil
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "kitefm:", err)
	os.Exit(1)
}
