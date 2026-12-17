package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var version = "0.2.0"

func main() {
	var (
		configFlag  = flag.String("config", "", "設定檔路徑")
		portable    = flag.Bool("portable", false, "設定放在執行檔旁")
		noColor     = flag.Bool("no-color", false, "停用顏色")
		cwdFile     = flag.String("cwd-file", "", "離開時把最後目錄寫到此檔案（供 shell wrapper 使用）")
		listPath    = flag.String("list", "", "非互動模式：列出指定目錄後離開")
		showVersion = flag.Bool("version", false, "顯示版本")
	)
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "KiteFM %s — command line 檔案總管\n\n", version)
		fmt.Fprintf(os.Stderr, "用法：kitefm [選項] [起始目錄]\n\n選項：\n")
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\n操作：方向鍵移動、Enter 開啟、Tab 切換、? 說明、q 離開、Q 離開並切到游標目錄\n")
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
	cfg, err := loadConfig(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "設定檔讀取失敗，使用預設值：%v\n", err)
		cfg = defaultConfig()
	}

	if *listPath != "" {
		if err := runList(*listPath, cfg); err != nil {
			fatal(err)
		}
		return
	}

	start := ""
	if flag.NArg() > 0 {
		start = flag.Arg(0)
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
		// If a file was passed, start in its directory.
		if err == nil && !st.IsDir() {
			abs = filepath.Dir(abs)
		} else {
			fatal(fmt.Errorf("起始目錄不存在：%s", abs))
		}
	}

	app := NewApp(cfg, configPath, abs, colorEnabled(*noColor), *cwdFile)
	if err := app.Run(); err != nil {
		fatal(err)
	}
	if app.exitDir != "" && *cwdFile == "" {
		// 沒有 wrapper 時子程式無法改變父 shell 目錄，印出指令供貼上執行。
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
