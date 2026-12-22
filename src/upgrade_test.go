package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.3.0", "0.2.0", 1},
		{"0.2.0", "0.3.0-dev", -1},
		{"0.3.0", "0.3.0-dev", 1},
		{"0.3.0-dev", "0.3.0", -1},
		{"v0.2.0", "0.2.0", 0},
		{"1.0.0", "0.9.9", 1},
		{"0.3.1", "0.3.0", 1},
	}
	for _, c := range cases {
		got, err := compareVersions(c.a, c.b)
		if err != nil || got != c.want {
			t.Fatalf("compareVersions(%q,%q) = %d, %v; want %d", c.a, c.b, got, err, c.want)
		}
	}
	if _, err := compareVersions("banana", "0.2.0"); err == nil {
		t.Fatal("invalid version should error")
	}
}

// fakeRelease serves a GitHub-like latest-release API plus assets.
func fakeRelease(t *testing.T, tag string, zipData []byte, sums string, hits *map[string]int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		(*hits)["latest"]++
		rel := releaseInfo{
			TagName: tag,
			Assets: []releaseAsset{
				{Name: "kitefm-" + tag + "-linux-amd64.zip", URL: srv.URL + "/asset.zip"},
				{Name: "SHA256SUMS.txt", URL: srv.URL + "/sums"},
			},
		}
		_ = json.NewEncoder(w).Encode(rel)
	})
	mux.HandleFunc("/asset.zip", func(w http.ResponseWriter, r *http.Request) {
		(*hits)["zip"]++
		_, _ = w.Write(zipData)
	})
	mux.HandleFunc("/sums", func(w http.ResponseWriter, r *http.Request) {
		(*hits)["sums"]++
		_, _ = w.Write([]byte(sums))
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func makeZip(t *testing.T, entry, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(entry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUpgradeEndToEndWithFakeRelease(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture is a Unix shell script; Windows PE replacement is rehearsed on a real Windows machine before release")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "kitefm")
	oldScript := "#!/bin/sh\necho 'kitefm 0.2.0'\n"
	if err := os.WriteFile(exe, []byte(oldScript), 0o755); err != nil {
		t.Fatal(err)
	}
	newScript := "#!/bin/sh\necho 'kitefm 0.3.0'\n"
	zipData := makeZip(t, "kitefm", newScript)
	sum := sha256.Sum256(zipData)
	sums := fmt.Sprintf("%s  kitefm-v0.3.0-linux-amd64.zip\n", hex.EncodeToString(sum[:]))
	hits := map[string]int{}
	srv := fakeRelease(t, "v0.3.0", zipData, sums, &hits)

	var out bytes.Buffer
	u := &upgrader{
		client: srv.Client(), apiURL: srv.URL + "/latest",
		currentVersion: "0.2.0", exePath: exe,
		goos: "linux", goarch: "amd64", out: &out, allowInsecure: true,
	}
	if err := u.run(false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(exe)
	if err != nil || string(got) != newScript {
		t.Fatalf("exe not replaced: err=%v content=%q", err, got)
	}
	if !strings.Contains(out.String(), "已更新到 v0.3.0") {
		t.Fatalf("output missing success message:\n%s", out.String())
	}
}

func TestUpgradeRefusesDowngradeAndChecksumMismatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture is a Unix shell script; fail-closed on-disk version check cannot execute it on Windows")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "kitefm")
	original := "#!/bin/sh\necho 'kitefm 0.3.0-dev'\n"
	if err := os.WriteFile(exe, []byte(original), 0o755); err != nil {
		t.Fatal(err)
	}

	// Dev build newer than latest release: no download at all.
	hits := map[string]int{}
	srv := fakeRelease(t, "v0.2.0", nil, "", &hits)
	var out bytes.Buffer
	u := &upgrader{
		client: srv.Client(), apiURL: srv.URL + "/latest",
		currentVersion: "0.3.0-dev", exePath: exe,
		goos: "linux", goarch: "amd64", out: &out, allowInsecure: true,
	}
	if err := u.run(false); err != nil {
		t.Fatal(err)
	}
	if hits["zip"] != 0 || !strings.Contains(out.String(), "不降版") {
		t.Fatalf("downgrade not refused: hits=%v out=%s", hits, out.String())
	}

	// Checksum mismatch: abort, exe untouched.
	zipData := makeZip(t, "kitefm", "#!/bin/sh\necho 'kitefm 0.4.0'\n")
	badSums := strings.Repeat("0", 64) + "  kitefm-v0.4.0-linux-amd64.zip\n"
	hits2 := map[string]int{}
	srv2 := fakeRelease(t, "v0.4.0", zipData, badSums, &hits2)
	u2 := &upgrader{
		client: srv2.Client(), apiURL: srv2.URL + "/latest",
		currentVersion: "0.3.0-dev", exePath: exe,
		goos: "linux", goarch: "amd64", out: &out, allowInsecure: true,
	}
	if err := u2.run(false); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("checksum mismatch should fail, err=%v", err)
	}
	got, _ := os.ReadFile(exe)
	if string(got) != original {
		t.Fatal("exe modified despite checksum failure")
	}

	// --check reports but downloads nothing.
	hits3 := map[string]int{}
	srv3 := fakeRelease(t, "v0.4.0", zipData, badSums, &hits3)
	out.Reset()
	u3 := &upgrader{
		client: srv3.Client(), apiURL: srv3.URL + "/latest",
		currentVersion: "0.3.0-dev", exePath: exe,
		goos: "linux", goarch: "amd64", out: &out, allowInsecure: true,
	}
	if err := u3.run(true); err != nil {
		t.Fatal(err)
	}
	if hits3["zip"] != 0 || !strings.Contains(out.String(), "有新版 v0.4.0") {
		t.Fatalf("check mode wrong: hits=%v out=%s", hits3, out.String())
	}
}
