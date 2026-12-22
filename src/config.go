package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type Favorite struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type Config struct {
	Favorites  []Favorite `json:"favorites"`
	Recent     []string   `json:"recent"`
	LastPath   string     `json:"last_path"`
	ShowHidden bool       `json:"show_hidden"`
	// ShowHiddenSet marks that show_hidden was written under the
	// default-on behavior (2026-12-22). Configs written before that have
	// show_hidden=false as the old default, not as a user choice, so they
	// are migrated to true once on load; after that the user's toggle
	// choice persists as-is.
	ShowHiddenSet bool   `json:"show_hidden_set,omitempty"`
	Sort          string `json:"sort"`
	SortDesc      bool   `json:"sort_desc"`
	Preview       bool   `json:"preview"`
	RestoreLast   bool   `json:"restore_last"`
}

func defaultConfig() Config {
	cfg := Config{Sort: "name", RestoreLast: true, ShowHidden: true, ShowHiddenSet: true}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return cfg
	}
	cfg.Favorites = append(cfg.Favorites, Favorite{Name: "家目錄", Path: home})
	for _, item := range []struct{ name, dir string }{
		{"桌面", "Desktop"},
		{"文件", "Documents"},
		{"下載", "Downloads"},
		{"圖片", "Pictures"},
	} {
		p := filepath.Join(home, item.dir)
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			cfg.Favorites = append(cfg.Favorites, Favorite{Name: item.name, Path: p})
		}
	}
	return cfg
}

func resolveConfigPath(explicit string, portable bool) (string, error) {
	if explicit != "" {
		return filepath.Abs(expandHome(explicit))
	}
	if env := os.Getenv("KITEFM_CONFIG"); env != "" {
		return filepath.Abs(expandHome(env))
	}
	if portable {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		return filepath.Join(filepath.Dir(exe), "kitefm-config.json"), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "kitefm", "config.json"), nil
}

func loadConfig(path string) (Config, error) {
	cfg := defaultConfig()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if len(data) > 1<<20 {
		return cfg, errors.New("設定檔超過 1 MiB，拒絕讀取")
	}
	var loaded Config
	if err := json.Unmarshal(data, &loaded); err != nil {
		return cfg, err
	}
	if loaded.Sort == "" {
		loaded.Sort = "name"
	}
	if !loaded.ShowHiddenSet {
		loaded.ShowHidden = true
		loaded.ShowHiddenSet = true
	}
	loaded.Favorites = cleanFavorites(loaded.Favorites)
	loaded.Recent = cleanPaths(loaded.Recent, 20)
	return loaded, nil
}

func saveConfig(path string, cfg Config) error {
	cfg.Favorites = cleanFavorites(cfg.Favorites)
	cfg.Recent = cleanPaths(cfg.Recent, 20)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.tmp")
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

func cleanFavorites(in []Favorite) []Favorite {
	seen := map[string]bool{}
	out := make([]Favorite, 0, len(in))
	for _, f := range in {
		f.Name = strings.TrimSpace(f.Name)
		f.Path = strings.TrimSpace(f.Path)
		if f.Path == "" {
			continue
		}
		key := pathKey(f.Path)
		if seen[key] {
			continue
		}
		seen[key] = true
		if f.Name == "" {
			f.Name = filepath.Base(f.Path)
		}
		out = append(out, f)
	}
	return out
}

func cleanPaths(in []string, limit int) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		key := pathKey(p)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (c *Config) addRecent(path string) {
	recent := []string{path}
	for _, p := range c.Recent {
		if pathKey(p) != pathKey(path) {
			recent = append(recent, p)
		}
	}
	c.Recent = cleanPaths(recent, 20)
	c.LastPath = path
}

func trashDir(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "trash")
}
