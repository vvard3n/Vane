package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleasedAndNewer(t *testing.T) {
	tests := []struct {
		v    string
		want bool
	}{
		{"0.2.0", true},
		{"v1.2.3", true},
		{"1.0.0-beta.1", true},
		{"", false},
		{"dev", false},
		{"0.2.0-dirty", false},
		{"v0.1.0-3-g0bcb2cc", false},
	}
	for _, tc := range tests {
		if got := Released(tc.v); got != tc.want {
			t.Errorf("Released(%q) = %v, want %v", tc.v, got, tc.want)
		}
	}

	newerTests := []struct {
		a, b string
		want bool
	}{
		{"v0.3.0", "0.2.0", true},
		{"0.2.0", "v0.3.0", false},
		{"0.2.0", "0.2.0", false},
		{"0.2.0", "0.2.0-rc.1", true},
		{"0.2.0-rc.1", "0.2.0", false},
		{"0.2.0-beta.10", "0.2.0-beta.9", true},
		{"0.2.0-beta.9", "0.2.0-beta.10", false},
		{"invalid", "0.2.0", false},
	}
	for _, tc := range newerTests {
		if got := Newer(tc.a, tc.b); got != tc.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestAssetFor(t *testing.T) {
	rel := &Release{
		Tag: "v0.3.0",
		Assets: map[string]Asset{
			"Vane-v0.3.0-darwin-arm64.dmg":         {Name: "Vane-v0.3.0-darwin-arm64.dmg"},
			"Vane-v0.3.0-windows-amd64.zip":        {Name: "Vane-v0.3.0-windows-amd64.zip"},
			"Vane-v0.3.0-linux-amd64.tar.gz":       {Name: "Vane-v0.3.0-linux-amd64.tar.gz"},
			"Vane-v0.3.0-nogui-linux-arm64.tar.gz": {Name: "Vane-v0.3.0-nogui-linux-arm64.tar.gz"},
		},
	}
	cases := []struct {
		goos, goarch string
		nogui        bool
		want         string
		ok           bool
	}{
		{"darwin", "arm64", false, "Vane-v0.3.0-darwin-arm64.dmg", true},
		{"windows", "amd64", false, "Vane-v0.3.0-windows-amd64.zip", true},
		{"linux", "amd64", false, "Vane-v0.3.0-linux-amd64.tar.gz", true},
		{"linux", "arm64", true, "Vane-v0.3.0-nogui-linux-arm64.tar.gz", true},
		{"freebsd", "amd64", false, "", false},
	}
	for _, tc := range cases {
		a, ok := AssetFor(rel, tc.goos, tc.goarch, tc.nogui)
		if ok != tc.ok || a.Name != tc.want {
			t.Errorf("AssetFor(%s,%s,%v) = (%q,%v), want (%q,%v)", tc.goos, tc.goarch, tc.nogui, a.Name, ok, tc.want, tc.ok)
		}
	}
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestLatestAPIAndFallback(t *testing.T) {
	origAPI := githubAPI
	origWeb := githubWeb
	origClient := apiClient
	t.Cleanup(func() {
		githubAPI = origAPI
		githubWeb = origWeb
		apiClient = origClient
	})

	assetName := "Vane-v0.3.0-linux-amd64.tar.gz"
	sum := sha256Hex([]byte("fake-archive"))
	sumsBody := fmt.Sprintf("%s  %s\n", sum, assetName)

	var mode string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/repos/" + Repo + "/releases/latest":
			switch mode {
			case "ok":
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{
					"tag_name": "v0.3.0",
					"body": "Release notes here",
					"html_url": "%s/%s/releases/tag/v0.3.0",
					"assets": [
						{"name": "%s", "browser_download_url": "%s/dl/%s", "size": 12},
						{"name": "checksums.txt", "browser_download_url": "%s/dl/checksums.txt", "size": %d}
					]
				}`, srv.URL, Repo, assetName, srv.URL, assetName, srv.URL, len(sumsBody))
			case "404":
				w.WriteHeader(http.StatusNotFound)
			case "ratelimit":
				w.WriteHeader(http.StatusForbidden)
			}
		case "/" + Repo + "/releases/latest":
			w.Header().Set("Location", srv.URL+"/"+Repo+"/releases/tag/v0.3.0")
			w.WriteHeader(http.StatusFound)
		case "/dl/checksums.txt", "/" + Repo + "/releases/download/v0.3.0/checksums.txt":
			_, _ = w.Write([]byte(sumsBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	githubAPI = srv.URL + "/api"
	githubWeb = srv.URL
	apiClient = srv.Client()

	// Normal API path
	mode = "ok"
	rel, err := Latest(context.Background(), "Vane/0.2.0")
	if err != nil {
		t.Fatalf("Latest ok error: %v", err)
	}
	if rel.Tag != "v0.3.0" || rel.Version != "0.3.0" || rel.Notes != "Release notes here" {
		t.Fatalf("unexpected release: %+v", rel)
	}
	if got := rel.Assets[assetName].SHA256; got != sum {
		t.Fatalf("asset SHA256 = %q, want %q", got, sum)
	}

	// 404 returns ErrNoRelease
	mode = "404"
	if _, err := Latest(context.Background(), "Vane/0.2.0"); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("expected ErrNoRelease, got %v", err)
	}

	// 403 rate-limit falls back to 302 redirect + checksums.txt
	mode = "ratelimit"
	rel, err = Latest(context.Background(), "Vane/0.2.0")
	if err != nil {
		t.Fatalf("Latest fallback error: %v", err)
	}
	if rel.Tag != "v0.3.0" || rel.Assets[assetName].SHA256 != sum {
		t.Fatalf("fallback release missing expected tag/checksum: %+v", rel)
	}
}

func makeTestZip(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeTestTarGz(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	hdr := &tar.Header{
		Name: name,
		Mode: 0o755,
		Size: int64(len(content)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDownloadAndStageVerifyAndUnpack(t *testing.T) {
	origClient := downloadClient
	t.Cleanup(func() { downloadClient = origClient })

	zipBytes := makeTestZip(t, "Vane.exe", []byte("win-bin-payload"))
	tgzBytes := makeTestTarGz(t, "vane-nogui", []byte("linux-nogui-payload"))
	badTarBytes := makeTestTarGz(t, "../evil/vane-nogui", []byte("evil"))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/win.zip":
			_, _ = w.Write(zipBytes)
		case "/nogui.tar.gz":
			_, _ = w.Write(tgzBytes)
		case "/bad.tar.gz":
			_, _ = w.Write(badTarBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	downloadClient = srv.Client()

	// Missing checksum is rejected.
	_, err := DownloadAndStage(context.Background(), Asset{
		Name: "Vane-v0.3.0-windows-amd64.zip",
		URL:  srv.URL + "/win.zip",
	}, Target{CanReplace: true}, "Vane/test", nil)
	if err == nil || !strings.Contains(err.Error(), "missing SHA256") {
		t.Fatalf("expected missing checksum error, got %v", err)
	}

	// Wrong checksum is rejected.
	_, err = DownloadAndStage(context.Background(), Asset{
		Name:   "Vane-v0.3.0-windows-amd64.zip",
		URL:    srv.URL + "/win.zip",
		SHA256: strings.Repeat("0", 64),
	}, Target{CanReplace: true}, "Vane/test", nil)
	if err == nil || !strings.Contains(err.Error(), "SHA256 mismatch") {
		t.Fatalf("expected SHA256 mismatch error, got %v", err)
	}

	// Valid zip extracts Vane.exe and reports progress steps.
	var sawDownload, sawVerify, sawUnpack bool
	stagedWin, err := DownloadAndStage(context.Background(), Asset{
		Name:   "Vane-v0.3.0-windows-amd64.zip",
		URL:    srv.URL + "/win.zip",
		Size:   int64(len(zipBytes)),
		SHA256: sha256Hex(zipBytes),
	}, Target{CanReplace: true}, "Vane/test", func(p Progress) {
		switch p.Step {
		case StepDownload:
			sawDownload = true
		case StepVerify:
			sawVerify = true
		case StepUnpack:
			sawUnpack = true
		}
	})
	if err != nil {
		t.Fatalf("DownloadAndStage zip failed: %v", err)
	}
	defer os.RemoveAll(filepath.Dir(stagedWin))
	if !sawDownload || !sawVerify || !sawUnpack {
		t.Fatalf("missing progress steps: dl=%v verify=%v unpack=%v", sawDownload, sawVerify, sawUnpack)
	}
	got, err := os.ReadFile(stagedWin)
	if err != nil || string(got) != "win-bin-payload" {
		t.Fatalf("extracted zip content = %q, err=%v", got, err)
	}

	// Valid tar.gz extracts vane-nogui.
	stagedLinux, err := DownloadAndStage(context.Background(), Asset{
		Name:   "Vane-v0.3.0-nogui-linux-arm64.tar.gz",
		URL:    srv.URL + "/nogui.tar.gz",
		Size:   int64(len(tgzBytes)),
		SHA256: sha256Hex(tgzBytes),
	}, Target{CanReplace: true}, "Vane/test", nil)
	if err != nil {
		t.Fatalf("DownloadAndStage tar.gz failed: %v", err)
	}
	defer os.RemoveAll(filepath.Dir(stagedLinux))
	got, err = os.ReadFile(stagedLinux)
	if err != nil || string(got) != "linux-nogui-payload" {
		t.Fatalf("extracted tar.gz content = %q, err=%v", got, err)
	}

	// Tar slip is rejected.
	_, err = DownloadAndStage(context.Background(), Asset{
		Name:   "Vane-v0.3.0-nogui-linux-arm64.tar.gz",
		URL:    srv.URL + "/bad.tar.gz",
		Size:   int64(len(badTarBytes)),
		SHA256: sha256Hex(badTarBytes),
	}, Target{CanReplace: true}, "Vane/test", nil)
	if err == nil || !strings.Contains(err.Error(), "unsafe tar entry") {
		t.Fatalf("expected unsafe tar entry error, got %v", err)
	}
}

func TestDownloadAndStageKeepsArchiveWhenCannotReplace(t *testing.T) {
	origClient := downloadClient
	t.Cleanup(func() { downloadClient = origClient })

	zipBytes := makeTestZip(t, "Vane.exe", []byte("win-bin-payload"))
	tgzBytes := makeTestTarGz(t, "Vane", []byte("linux-bin-payload"))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/win.zip":
			_, _ = w.Write(zipBytes)
		case "/linux.tar.gz":
			_, _ = w.Write(tgzBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	downloadClient = srv.Client()

	winPath, err := DownloadAndStage(context.Background(), Asset{
		Name:   "Vane-v0.3.0-windows-amd64.zip",
		URL:    srv.URL + "/win.zip",
		Size:   int64(len(zipBytes)),
		SHA256: sha256Hex(zipBytes),
	}, Target{CanReplace: false}, "Vane/test", nil)
	if err != nil {
		t.Fatalf("DownloadAndStage zip CanReplace=false failed: %v", err)
	}
	defer os.RemoveAll(filepath.Dir(winPath))
	if !strings.HasSuffix(winPath, ".zip") {
		t.Fatalf("expected kept .zip archive path, got %q", winPath)
	}
	if got, err := os.ReadFile(winPath); err != nil || !bytes.Equal(got, zipBytes) {
		t.Fatalf("kept zip bytes mismatch: len=%d err=%v", len(got), err)
	}

	linuxPath, err := DownloadAndStage(context.Background(), Asset{
		Name:   "Vane-v0.3.0-linux-amd64.tar.gz",
		URL:    srv.URL + "/linux.tar.gz",
		Size:   int64(len(tgzBytes)),
		SHA256: sha256Hex(tgzBytes),
	}, Target{CanReplace: false}, "Vane/test", nil)
	if err != nil {
		t.Fatalf("DownloadAndStage tar.gz CanReplace=false failed: %v", err)
	}
	defer os.RemoveAll(filepath.Dir(linuxPath))
	if !strings.HasSuffix(linuxPath, ".tar.gz") {
		t.Fatalf("expected kept .tar.gz archive path, got %q", linuxPath)
	}
	if got, err := os.ReadFile(linuxPath); err != nil || !bytes.Equal(got, tgzBytes) {
		t.Fatalf("kept tar.gz bytes mismatch: len=%d err=%v", len(got), err)
	}
}

func TestRelaunchArgs(t *testing.T) {
	cases := []struct {
		name       string
		orig       []string
		showWindow bool
		want       []string
	}{
		{"web mode untouched", []string{"web", "--addr", ":9000"}, false, []string{"web", "--addr", ":9000"}},
		{"show window strips tray sub", []string{"tray", "--config", "/tmp/c.json"}, true, []string{"--config", "/tmp/c.json"}},
		{"show window strips tray flags", []string{"-tray", "--tray=true", "--connect"}, true, []string{"--connect"}},
		{"hide window prepends tray once", []string{"app", "-tray=false", "--config", "a b.json"}, false, []string{"tray", "--config", "a b.json"}},
		{"hide window keeps empty", nil, false, []string{"tray"}},
		{"show window keeps empty", nil, true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := relaunchArgs(tc.orig, tc.showWindow)
			if len(got) != len(tc.want) {
				t.Fatalf("relaunchArgs(%v, %v) = %v, want %v", tc.orig, tc.showWindow, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("relaunchArgs(%v, %v)[%d] = %q, want %q", tc.orig, tc.showWindow, i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestLinuxRelaunchScript(t *testing.T) {
	s := linuxRelaunchScript(4242, "/opt/my'app/Vane", []string{"tray", "--config", "/tmp/a'b.json"})
	for _, want := range []string{
		"pid=4242;",
		"i -lt 150",
		"kill -0 $pid",
		`exec '/opt/my'\''app/Vane' 'tray' '--config' '/tmp/a'\''b.json'`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("linuxRelaunchScript missing %q in:\n%s", want, s)
		}
	}
}

func TestWindowsPowerShellRelaunchScript(t *testing.T) {
	s := windowsPowerShellRelaunchScript(1234, `C:\Users\O'Brien\Vane.exe`, []string{"tray", "--config", `C:\cfg\vane.json`})
	for _, want := range []string{
		"Wait-Process -Id 1234 -Timeout 30",
		"Start-Process -FilePath 'C:\\Users\\O''Brien\\Vane.exe'",
		"-ArgumentList 'tray', '",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("windowsPowerShellRelaunchScript missing %q in:\n%s", want, s)
		}
	}
	noArgs := windowsPowerShellRelaunchScript(99, `C:\Vane.exe`, nil)
	if strings.Contains(noArgs, "-ArgumentList") {
		t.Errorf("unexpected -ArgumentList when args empty: %s", noArgs)
	}
}
