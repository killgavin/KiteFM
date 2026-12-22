package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Manual self-update from GitHub Releases. KiteFM never checks for updates
// on its own; the network is touched only when the user runs
// `kitefm upgrade` (or `kitefm upgrade --check`).
const upgradeAPIURL = "https://api.github.com/repos/killgavin/KiteFM/releases/latest"

type releaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

type releaseInfo struct {
	TagName string         `json:"tag_name"`
	Assets  []releaseAsset `json:"assets"`
}

type upgrader struct {
	client         *http.Client
	apiURL         string
	currentVersion string
	exePath        string
	goos           string
	goarch         string
	out            io.Writer
	allowInsecure  bool // tests only: local fake release server
}

func runUpgrade(args []string, out io.Writer) error {
	checkOnly := false
	for _, a := range args {
		if a == "--check" {
			checkOnly = true
		} else {
			return errors.New("用法：kitefm upgrade [--check]")
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	u := &upgrader{
		client:         &http.Client{Timeout: 2 * time.Minute},
		apiURL:         upgradeAPIURL,
		currentVersion: version,
		exePath:        exe,
		goos:           runtime.GOOS,
		goarch:         runtime.GOARCH,
		out:            out,
	}
	return u.run(checkOnly)
}

func (u *upgrader) run(checkOnly bool) error {
	if !checkOnly {
		// One upgrade at a time per executable: a second process waits,
		// then re-checks versions below instead of overwriting a newer
		// binary with the one it downloaded earlier.
		release, err := acquireFileLock(u.exePath+".upgrade.lock", 3*time.Minute)
		if err != nil {
			return err
		}
		defer release()
		// Fail closed: if the on-disk version cannot be confirmed, do
		// not risk overwriting a newer binary with an older download.
		onDisk, err := binaryVersion(u.exePath)
		if err != nil {
			return fmt.Errorf("無法確認目前執行檔版本，已中止更新、現有執行檔未動：%w", err)
		}
		cmp, err := compareVersions(onDisk, u.currentVersion)
		if err != nil {
			return fmt.Errorf("無法解析目前執行檔版本 %q，已中止更新、現有執行檔未動", onDisk)
		}
		if cmp > 0 {
			fmt.Fprintf(u.out, "已由另一個程序更新到 v%s，不重複更新。\n", onDisk)
			return nil
		}
	}
	rel, err := u.fetchLatest()
	if err != nil {
		return err
	}
	latest := strings.TrimPrefix(rel.TagName, "v")
	cmp, err := compareVersions(latest, u.currentVersion)
	if err != nil {
		return fmt.Errorf("無法解析版本（最新 %q、目前 %q）：%w", rel.TagName, u.currentVersion, err)
	}
	if cmp <= 0 {
		if strings.Contains(u.currentVersion, "-") && cmp < 0 {
			fmt.Fprintf(u.out, "目前版本 %s（開發版）比最新正式版 v%s 新，不降版。\n", u.currentVersion, latest)
		} else {
			fmt.Fprintf(u.out, "已是最新版（v%s）。\n", u.currentVersion)
		}
		return nil
	}
	if checkOnly {
		fmt.Fprintf(u.out, "有新版 v%s（目前 %s），執行 kitefm upgrade 更新。\n", latest, u.currentVersion)
		return nil
	}

	zipName := fmt.Sprintf("kitefm-v%s-%s-%s.zip", latest, u.goos, u.goarch)
	zipAsset := findAsset(rel, zipName)
	sumsAsset := findAsset(rel, "SHA256SUMS.txt")
	if zipAsset == nil {
		return fmt.Errorf("Release v%s 沒有這個平台的檔案：%s", latest, zipName)
	}
	if sumsAsset == nil {
		return fmt.Errorf("Release v%s 缺少 SHA256SUMS.txt，拒絕更新", latest)
	}
	fmt.Fprintf(u.out, "下載 v%s（%s）…\n", latest, zipName)
	zipData, err := u.download(zipAsset.URL, 64<<20)
	if err != nil {
		return err
	}
	sumsData, err := u.download(sumsAsset.URL, 1<<20)
	if err != nil {
		return err
	}
	want, err := checksumFor(string(sumsData), zipName)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(zipData)
	if hex.EncodeToString(sum[:]) != want {
		return errors.New("SHA-256 驗證失敗，已中止更新，現有執行檔未動")
	}

	entryName := "kitefm"
	if u.goos == "windows" {
		entryName = "kitefm-bin.exe"
	}
	binData, err := extractZipEntry(zipData, entryName)
	if err != nil {
		return err
	}
	return u.install(binData, latest)
}

// install writes the new binary beside the current one, smoke-tests it,
// then swaps it into place, rolling back on any failure.
func (u *upgrader) install(binData []byte, latest string) error {
	dir := filepath.Dir(u.exePath)
	pattern := ".kitefm-new-*"
	if u.goos == "windows" {
		pattern = ".kitefm-new-*.exe"
	}
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return fmt.Errorf("無法在執行檔目錄建立暫存檔（權限不足？）：%w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(binData); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		return err
	}
	if err := verifyBinaryVersion(tmpName, latest); err != nil {
		return fmt.Errorf("新版執行檔驗證失敗，已中止更新，現有執行檔未動：%w", err)
	}

	backup := fmt.Sprintf("%s.old-%d-%d", u.exePath, os.Getpid(), time.Now().UnixNano())
	if err := os.Rename(u.exePath, backup); err != nil {
		return fmt.Errorf("無法備份現有執行檔：%w", err)
	}
	if err := os.Rename(tmpName, u.exePath); err != nil {
		if rerr := os.Rename(backup, u.exePath); rerr != nil {
			return fmt.Errorf("替換執行檔失敗（%v），且退回舊版也失敗（%v）。舊版執行檔在 %s，請手動改名回 %s", err, rerr, backup, u.exePath)
		}
		return fmt.Errorf("替換執行檔失敗，已退回舊版：%w", err)
	}
	// On Windows the renamed old binary may still be locked by this
	// process; leaving it behind is harmless.
	if err := os.Remove(backup); err != nil {
		fmt.Fprintf(u.out, "舊版備份暫時無法刪除，可手動移除：%s\n", backup)
	}
	fmt.Fprintf(u.out, "已更新到 v%s（原版本 %s）。wrapper（kitefm.cmd／PowerShell 函式）未變更，如新版有 wrapper 變更請看 Release 說明手動處理。\n", latest, u.currentVersion)
	return nil
}

func binaryVersion(path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(out))
	if len(fields) != 2 || fields[0] != "kitefm" {
		return "", fmt.Errorf("--version 輸出不符：%q", strings.TrimSpace(string(out)))
	}
	return strings.TrimPrefix(fields[1], "v"), nil
}

func verifyBinaryVersion(path, want string) error {
	got, err := binaryVersion(path)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("--version 版本不符：得到 %s，想要 %s", got, want)
	}
	return nil
}

func (u *upgrader) fetchLatest() (releaseInfo, error) {
	var rel releaseInfo
	data, err := u.download(u.apiURL, 1<<20)
	if err != nil {
		return rel, err
	}
	if err := json.Unmarshal(data, &rel); err != nil {
		return rel, fmt.Errorf("解析 Release 資訊失敗：%w", err)
	}
	if rel.TagName == "" {
		return rel, errors.New("Release 資訊缺少版本標籤")
	}
	return rel, nil
}

func (u *upgrader) download(rawURL string, limit int64) ([]byte, error) {
	if err := u.validateURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "kitefm/"+u.currentVersion)
	if req.URL.Host == "api.github.com" {
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	client := *u.client
	if client.CheckRedirect == nil && !u.allowInsecure {
		client.CheckRedirect = checkUpgradeRedirect
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("連線 GitHub 失敗：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub 回應 %s：%s", resp.Status, rawURL)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("下載內容超過上限（%d bytes）：%s", limit, rawURL)
	}
	return data, nil
}

func (u *upgrader) validateURL(rawURL string) error {
	if u.allowInsecure {
		return nil
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return err
	}
	if parsed.Scheme != "https" || (parsed.Host != "api.github.com" && parsed.Host != "github.com") {
		return fmt.Errorf("拒絕非 GitHub 的下載來源：%s", rawURL)
	}
	return nil
}

// checkUpgradeRedirect enforces the download trust boundary on every hop:
// HTTPS only, and only GitHub's API/download hosts plus its official
// release-asset CDNs (browser_download_url redirects there).
func checkUpgradeRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("下載重導向次數過多")
	}
	switch req.URL.Host {
	case "api.github.com", "github.com",
		"release-assets.githubusercontent.com",
		"objects.githubusercontent.com":
	default:
		return fmt.Errorf("拒絕重導向到非 GitHub 來源：%s", req.URL)
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("拒絕非 HTTPS 重導向：%s", req.URL)
	}
	return nil
}

func findAsset(rel releaseInfo, name string) *releaseAsset {
	for i := range rel.Assets {
		if rel.Assets[i].Name == name {
			return &rel.Assets[i]
		}
	}
	return nil
}

func checksumFor(sums, name string) (string, error) {
	for _, line := range strings.Split(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("SHA256SUMS.txt 裡找不到 %s 的校驗碼，拒絕更新", name)
}

func extractZipEntry(zipData []byte, entryName string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		return nil, fmt.Errorf("解開下載的 zip 失敗：%w", err)
	}
	for _, f := range zr.File {
		if f.Name != entryName {
			continue
		}
		if f.UncompressedSize64 > 128<<20 {
			return nil, errors.New("zip 內的執行檔異常過大，拒絕更新")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		data, err := io.ReadAll(io.LimitReader(rc, (128<<20)+1))
		if err != nil {
			return nil, err
		}
		if len(data) > 128<<20 {
			return nil, errors.New("zip 內的執行檔異常過大，拒絕更新")
		}
		return data, nil
	}
	return nil, fmt.Errorf("zip 裡找不到執行檔 %s，拒絕更新", entryName)
}

// compareVersions compares dotted numeric versions with an optional
// prerelease suffix: 0.3.0 > 0.3.0-dev > 0.2.0. Returns -1, 0 or 1.
func compareVersions(a, b string) (int, error) {
	parse := func(v string) ([3]int, string, error) {
		var nums [3]int
		v = strings.TrimPrefix(strings.TrimSpace(v), "v")
		core, pre, _ := strings.Cut(v, "-")
		parts := strings.Split(core, ".")
		if len(parts) > 3 {
			return nums, "", fmt.Errorf("版本格式不符：%q", v)
		}
		for i, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 {
				return nums, "", fmt.Errorf("版本格式不符：%q", v)
			}
			nums[i] = n
		}
		return nums, pre, nil
	}
	an, apre, err := parse(a)
	if err != nil {
		return 0, err
	}
	bn, bpre, err := parse(b)
	if err != nil {
		return 0, err
	}
	for i := 0; i < 3; i++ {
		if an[i] != bn[i] {
			if an[i] > bn[i] {
				return 1, nil
			}
			return -1, nil
		}
	}
	switch {
	case apre == bpre:
		return 0, nil
	case apre == "":
		return 1, nil // release > prerelease
	case bpre == "":
		return -1, nil
	case apre > bpre:
		return 1, nil
	default:
		return -1, nil
	}
}
