package update

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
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
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"vane/internal/appdir"
)

const (
	// Repo is the GitHub repository hosting Vane releases.
	Repo = "vvard3n/Vane"

	StepDownload = "download"
	StepVerify   = "verify"
	StepUnpack   = "unpack"

	maxSmallBytes = 1 << 20 // 1 MiB limit for checksums.txt
	maxAPIBytes   = 8 << 20 // 8 MiB limit for GitHub API response
	maxUnpackSize = 512 << 20
)

// ErrNoRelease indicates the repository has no published release yet.
var ErrNoRelease = errors.New("no release")

var (
	githubAPI = "https://api.github.com"
	githubWeb = "https://github.com"

	// apiClient bounds small metadata calls (API & checksums).
	apiClient = &http.Client{
		Timeout:   15 * time.Second,
		Transport: defaultTransport(),
	}

	// downloadClient has no total Timeout so slow connections keep progressing;
	// stalled transfers are aborted by stallTimeout instead.
	downloadClient = &http.Client{
		Timeout:   0,
		Transport: defaultTransport(),
	}

	stallTimeout = 45 * time.Second

	describeRe = regexp.MustCompile(`^\d+-g[0-9a-f]+`)
)

func defaultTransport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = http.ProxyFromEnvironment
	return t
}

// Release describes a single published GitHub Release.
type Release struct {
	Version string           `json:"version"` // semver without leading "v"
	Tag     string           `json:"tag"`     // raw tag, e.g. "v0.3.0"
	Notes   string           `json:"notes"`   // markdown release notes
	URL     string           `json:"url"`     // release page HTML URL
	Assets  map[string]Asset `json:"assets"`  // keyed by file name
}

// Asset describes a downloadable file attached to a Release.
type Asset struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	APIURL string `json:"api_url,omitempty"`
	Size   int64  `json:"size,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

// Progress reports download, verification, and unpack progress.
type Progress struct {
	Done  int64
	Total int64
	Step  string
}

// Target describes whether the currently running Vane installation can replace itself.
type Target struct {
	CanReplace bool   `json:"can_replace"`
	Stuck      string `json:"stuck,omitempty"` // "" | "dmg" | "translocated" | "not-writable" | "dev"
	StuckDir   string `json:"stuck_dir,omitempty"`
	BundlePath string `json:"bundle_path,omitempty"`
	ExePath    string `json:"exe_path,omitempty"`
}

// ReleasesURL returns the GitHub releases index page for Vane.
func ReleasesURL() string {
	return githubWeb + "/" + Repo + "/releases"
}

// IsNoGUI reports whether this binary was built with the nogui build tag.
func IsNoGUI() bool { return isNoGUI }

// AssetFor picks the release asset matching the platform and build variant.
func AssetFor(rel *Release, goos, goarch string, nogui bool) (Asset, bool) {
	if rel == nil || len(rel.Assets) == 0 {
		return Asset{}, false
	}
	name := expectedAssetName(rel.Tag, goos, goarch, nogui)
	if name == "" {
		return Asset{}, false
	}
	a, ok := rel.Assets[name]
	return a, ok
}

func expectedAssetName(tag, goos, goarch string, nogui bool) string {
	switch goos {
	case "darwin":
		return fmt.Sprintf("Vane-%s-darwin-%s.dmg", tag, goarch)
	case "windows":
		return fmt.Sprintf("Vane-%s-windows-%s.zip", tag, goarch)
	case "linux":
		if nogui {
			return fmt.Sprintf("Vane-%s-nogui-linux-%s.tar.gz", tag, goarch)
		}
		return fmt.Sprintf("Vane-%s-linux-%s.tar.gz", tag, goarch)
	default:
		return ""
	}
}

type semver struct {
	n   [3]int
	pre string
}

func parseSemver(v string) *semver {
	s := strings.TrimSpace(v)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if s == "" {
		return nil
	}
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var pre string
	if i := strings.IndexByte(s, '-'); i >= 0 {
		pre = s[i+1:]
		s = s[:i]
		if pre == "" {
			return nil
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return nil
	}
	var out semver
	for i, p := range parts {
		if p == "" {
			return nil
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil
		}
		out.n[i] = n
	}
	out.pre = pre
	return &out
}

// Released reports whether v is a real release version rather than a dev/dirty build.
func Released(v string) bool {
	s := parseSemver(v)
	if s == nil {
		return false
	}
	if describeRe.MatchString(s.pre) || strings.Contains(s.pre, "dirty") {
		return false
	}
	return true
}

// Newer reports whether version a is strictly newer than version b under semver rules.
func Newer(a, b string) bool {
	x, y := parseSemver(a), parseSemver(b)
	if x == nil || y == nil {
		return false
	}
	for i := range 3 {
		if x.n[i] != y.n[i] {
			return x.n[i] > y.n[i]
		}
	}
	return comparePre(x.pre, y.pre) > 0
}

func comparePre(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	ap := strings.Split(a, ".")
	bp := strings.Split(b, ".")
	n := min(len(ap), len(bp))
	for i := range n {
		if ap[i] == bp[i] {
			continue
		}
		an, aerr := strconv.Atoi(ap[i])
		bn, berr := strconv.Atoi(bp[i])
		switch {
		case aerr == nil && berr == nil:
			if an < bn {
				return -1
			}
			return 1
		case aerr == nil:
			return -1
		case berr == nil:
			return 1
		default:
			if ap[i] < bp[i] {
				return -1
			}
			return 1
		}
	}
	if len(ap) < len(bp) {
		return -1
	}
	if len(ap) > len(bp) {
		return 1
	}
	return 0
}

// Latest fetches the latest release from GitHub API, falling back to the
// web /releases/latest 302 redirect when the API is rate-limited or unreachable.
// It also fetches and parses checksums.txt so assets carry verified SHA256 hashes.
func Latest(ctx context.Context, userAgent string) (*Release, error) {
	if userAgent == "" {
		userAgent = "Vane"
	}
	rel, apiErr := latestFromAPI(ctx, userAgent)
	if errors.Is(apiErr, ErrNoRelease) {
		return nil, ErrNoRelease
	}
	if apiErr != nil {
		if ctx.Err() != nil {
			return nil, apiErr
		}
		webRel, webErr := latestFromWebRedirect(ctx, userAgent)
		if webErr != nil {
			return nil, fmt.Errorf("%w (fallback: %v)", apiErr, webErr)
		}
		rel = webRel
	}
	if rel.Tag == "" {
		return nil, ErrNoRelease
	}
	if rel.URL == "" {
		rel.URL = fmt.Sprintf("%s/%s/releases/tag/%s", githubWeb, Repo, url.PathEscape(rel.Tag))
	}
	if rel.Assets == nil {
		rel.Assets = make(map[string]Asset)
	}

	// Best-effort checksums.txt fetch; DownloadAndStage enforces SHA256 presence.
	if sums, err := fetchChecksums(ctx, rel, userAgent); err == nil {
		applyChecksums(rel, sums)
	}
	return rel, nil
}

func latestFromAPI(ctx context.Context, userAgent string) (*Release, error) {
	apiURL := fmt.Sprintf("%s/repos/%s/releases/latest", strings.TrimRight(githubAPI, "/"), Repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := apiClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNoRelease
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GitHub API returned HTTP %d", resp.StatusCode)
	}

	var gh struct {
		TagName string `json:"tag_name"`
		Body    string `json:"body"`
		HTMLURL string `json:"html_url"`
		Assets  []struct {
			Name               string `json:"name"`
			URL                string `json:"url"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Size               int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAPIBytes)).Decode(&gh); err != nil {
		return nil, fmt.Errorf("decode release metadata: %w", err)
	}
	tag := strings.TrimSpace(gh.TagName)
	if tag == "" {
		return nil, ErrNoRelease
	}
	ver := strings.TrimPrefix(strings.TrimPrefix(tag, "v"), "V")
	rel := &Release{
		Version: ver,
		Tag:     tag,
		Notes:   strings.TrimSpace(gh.Body),
		URL:     strings.TrimSpace(gh.HTMLURL),
		Assets:  make(map[string]Asset, len(gh.Assets)),
	}
	for _, a := range gh.Assets {
		name := strings.TrimSpace(a.Name)
		if name == "" {
			continue
		}
		rel.Assets[name] = Asset{
			Name:   name,
			URL:    strings.TrimSpace(a.BrowserDownloadURL),
			APIURL: strings.TrimSpace(a.URL),
			Size:   a.Size,
		}
	}
	return rel, nil
}

func latestFromWebRedirect(ctx context.Context, userAgent string) (*Release, error) {
	c := *apiClient
	c.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	webURL := fmt.Sprintf("%s/%s/releases/latest", strings.TrimRight(githubWeb, "/"), Repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, webURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNoRelease
	}
	locStr := resp.Header.Get("Location")
	loc, err := url.Parse(locStr)
	if err != nil || loc == nil {
		return nil, fmt.Errorf("release redirect returned HTTP %d without valid Location", resp.StatusCode)
	}
	const marker = "/releases/tag/"
	idx := strings.LastIndex(loc.Path, marker)
	if idx < 0 {
		return nil, fmt.Errorf("release redirect %q did not point to a tag", locStr)
	}
	tag := strings.Trim(loc.Path[idx+len(marker):], "/")
	if tag == "" || strings.Contains(tag, "/") {
		return nil, fmt.Errorf("invalid release tag in redirect %q", locStr)
	}
	ver := strings.TrimPrefix(strings.TrimPrefix(tag, "v"), "V")
	if parseSemver(ver) == nil {
		return nil, fmt.Errorf("release tag %q is not semver", tag)
	}
	return &Release{
		Version: ver,
		Tag:     tag,
		URL:     fmt.Sprintf("%s/%s/releases/tag/%s", strings.TrimRight(githubWeb, "/"), Repo, url.PathEscape(tag)),
		Assets:  make(map[string]Asset),
	}, nil
}

func fetchChecksums(ctx context.Context, rel *Release, userAgent string) (string, error) {
	type attempt struct {
		u      string
		accept string
	}
	var tries []attempt
	if a, ok := rel.Assets["checksums.txt"]; ok {
		if a.URL != "" {
			tries = append(tries, attempt{u: a.URL})
		}
		if a.APIURL != "" {
			tries = append(tries, attempt{u: a.APIURL, accept: "application/octet-stream"})
		}
	} else {
		rawURL := fmt.Sprintf("%s/%s/releases/download/%s/checksums.txt",
			strings.TrimRight(githubWeb, "/"), Repo, url.PathEscape(rel.Tag))
		tries = append(tries, attempt{u: rawURL})
	}

	var errs []error
	for _, tr := range tries {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, tr.u, nil)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		req.Header.Set("User-Agent", userAgent)
		if tr.accept != "" {
			req.Header.Set("Accept", tr.accept)
		}
		resp, err := apiClient.Do(req)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		b, rerr := io.ReadAll(io.LimitReader(resp.Body, maxSmallBytes+1))
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			errs = append(errs, fmt.Errorf("checksums HTTP %d", resp.StatusCode))
			continue
		}
		if rerr != nil {
			errs = append(errs, rerr)
			continue
		}
		if len(b) > maxSmallBytes {
			errs = append(errs, errors.New("checksums.txt exceeds size limit"))
			continue
		}
		return string(b), nil
	}
	if len(errs) == 0 {
		return "", errors.New("checksums.txt not available")
	}
	return "", errors.Join(errs...)
}

func applyChecksums(rel *Release, body string) {
	base := fmt.Sprintf("%s/%s/releases/download/%s/",
		strings.TrimRight(githubWeb, "/"), Repo, url.PathEscape(rel.Tag))
	for _, line := range strings.Split(body, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		sum := strings.ToLower(strings.TrimSpace(fields[0]))
		name := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		if len(sum) != 64 || !isHex(sum) {
			continue
		}
		if name == "" || strings.ContainsAny(name, `/\`) || name == "checksums.txt" {
			continue
		}
		a := rel.Assets[name]
		a.Name = name
		a.SHA256 = sum
		if a.URL == "" {
			a.URL = base + url.PathEscape(name)
		}
		rel.Assets[name] = a
	}
}

func isHex(s string) bool {
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// DownloadAndStage downloads asset, verifies its SHA256 checksum, and stages it
// for replacement (or returns the verified .dmg path when target cannot self-replace on macOS).
func DownloadAndStage(ctx context.Context, asset Asset, target Target, userAgent string, onProgress func(Progress)) (string, error) {
	wantSum := strings.ToLower(strings.TrimSpace(asset.SHA256))
	if len(wantSum) != 64 || !isHex(wantSum) {
		return "", errors.New("missing SHA256 checksum for release asset")
	}
	dlURL := strings.TrimSpace(asset.URL)
	if dlURL == "" {
		return "", errors.New("release asset has no download URL")
	}
	if userAgent == "" {
		userAgent = "Vane"
	}

	cacheBase, err := appdir.CacheDir()
	if err != nil || cacheBase == "" {
		if uc, uerr := os.UserCacheDir(); uerr == nil && uc != "" {
			cacheBase = filepath.Join(uc, "vane")
		} else {
			cacheBase = filepath.Join(os.TempDir(), "vane")
		}
	}
	workDir := filepath.Join(cacheBase, "update")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return "", fmt.Errorf("create update cache dir: %w", err)
	}
	stageDir, err := os.MkdirTemp(workDir, "stage-*")
	if err != nil {
		return "", fmt.Errorf("create staging dir: %w", err)
	}
	keepStage := false
	defer func() {
		if !keepStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	cleanName := filepath.Base(asset.Name)
	if cleanName == "" || cleanName == "." || cleanName == string(filepath.Separator) {
		cleanName = "vane-update.bin"
	}
	archivePath := filepath.Join(stageDir, cleanName)

	gotSum, err := downloadWithVerify(ctx, dlURL, archivePath, asset.Size, userAgent, onProgress)
	if err != nil {
		return "", err
	}

	if onProgress != nil {
		onProgress(Progress{Done: asset.Size, Total: asset.Size, Step: StepVerify})
	}
	if gotSum != wantSum {
		_ = os.Remove(archivePath)
		return "", fmt.Errorf("SHA256 mismatch: got %s, want %s", gotSum, wantSum)
	}

	if onProgress != nil {
		onProgress(Progress{Done: asset.Size, Total: asset.Size, Step: StepUnpack})
	}

	lower := strings.ToLower(cleanName)
	switch {
	case strings.HasSuffix(lower, ".dmg"):
		if !target.CanReplace {
			keepStage = true
			return archivePath, nil
		}
		stagedApp, err := stageDarwinDMG(ctx, archivePath, stageDir)
		if err != nil {
			return "", err
		}
		_ = os.Remove(archivePath)
		keepStage = true
		return stagedApp, nil
	case strings.HasSuffix(lower, ".zip"):
		if !target.CanReplace {
			keepStage = true
			return archivePath, nil
		}
		binPath, err := extractFromZip(archivePath, stageDir, "Vane.exe")
		if err != nil {
			return "", err
		}
		_ = os.Remove(archivePath)
		keepStage = true
		return binPath, nil
	case strings.HasSuffix(lower, ".tar.gz"):
		if !target.CanReplace {
			keepStage = true
			return archivePath, nil
		}
		wantName := "Vane"
		if strings.Contains(lower, "nogui") {
			wantName = "vane-nogui"
		}
		binPath, err := extractFromTarGz(archivePath, stageDir, wantName)
		if err != nil {
			return "", err
		}
		_ = os.Remove(archivePath)
		keepStage = true
		return binPath, nil
	default:
		keepStage = true
		return archivePath, nil
	}
}

func downloadWithVerify(ctx context.Context, rawURL, dst string, expectedSize int64, userAgent string, onProgress func(Progress)) (string, error) {
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := downloadClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("download returned HTTP %d", resp.StatusCode)
	}

	total := expectedSize
	if resp.ContentLength > 0 {
		total = resp.ContentLength
	}

	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()

	// Stall timer resets whenever bytes are read.
	var timer *time.Timer
	if stallTimeout > 0 {
		timer = time.AfterFunc(stallTimeout, func() {
			cancel()
		})
		defer timer.Stop()
	}

	h := sha256.New()
	buf := make([]byte, 32*1024)
	var done int64
	var lastReport time.Time

	if onProgress != nil {
		onProgress(Progress{Done: 0, Total: total, Step: StepDownload})
		lastReport = time.Now()
	}

	for {
		nr, rerr := resp.Body.Read(buf)
		if nr > 0 {
			if timer != nil {
				timer.Reset(stallTimeout)
			}
			nw, werr := f.Write(buf[:nr])
			if werr != nil {
				return "", werr
			}
			if nw != nr {
				return "", io.ErrShortWrite
			}
			_, _ = h.Write(buf[:nr])
			done += int64(nw)
			if onProgress != nil && (time.Since(lastReport) >= 120*time.Millisecond || rerr == io.EOF) {
				onProgress(Progress{Done: done, Total: total, Step: StepDownload})
				lastReport = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if errors.Is(reqCtx.Err(), context.Canceled) && ctx.Err() == nil {
				return "", errors.New("download stalled and timed out")
			}
			return "", rerr
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if onProgress != nil {
		onProgress(Progress{Done: done, Total: total, Step: StepDownload})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func extractFromZip(zipPath, dstDir, wantBase string) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()

	cleanDstDir := filepath.Clean(dstDir)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := filepath.Base(filepath.FromSlash(f.Name))
		if !strings.EqualFold(base, wantBase) {
			continue
		}
		outPath := filepath.Join(cleanDstDir, base)
		if !strings.HasPrefix(outPath, cleanDstDir+string(filepath.Separator)) {
			return "", fmt.Errorf("unsafe zip entry path %q", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		err = writeExtractedFile(outPath, rc, 0o755)
		rc.Close()
		if err != nil {
			return "", err
		}
		return outPath, nil
	}
	return "", fmt.Errorf("%s not found in zip archive", wantBase)
}

func extractFromTarGz(tgzPath, dstDir, wantBase string) (string, error) {
	f, err := os.Open(tgzPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("open gzip: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	cleanDstDir := filepath.Clean(dstDir)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("read tar: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if strings.Contains(hdr.Name, "..") {
			return "", fmt.Errorf("unsafe tar entry path %q", hdr.Name)
		}
		base := filepath.Base(filepath.FromSlash(hdr.Name))
		if base != wantBase {
			continue
		}
		outPath := filepath.Join(cleanDstDir, base)
		if !strings.HasPrefix(outPath, cleanDstDir+string(filepath.Separator)) {
			return "", fmt.Errorf("unsafe tar entry target %q", hdr.Name)
		}
		if err := writeExtractedFile(outPath, tr, 0o755); err != nil {
			return "", err
		}
		return outPath, nil
	}
	return "", fmt.Errorf("%s not found in tar.gz archive", wantBase)
}

func writeExtractedFile(dst string, r io.Reader, mode os.FileMode) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, io.LimitReader(r, maxUnpackSize+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	if fi, err := os.Stat(dst); err == nil && fi.Size() > maxUnpackSize {
		_ = os.Remove(dst)
		return errors.New("extracted binary exceeds size limit")
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(dst, mode)
	}
	return nil
}

// IsDirWritable reports whether the current user can create a temporary file in dir.
func IsDirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".vane-write-check-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// CopyFile copies src to dst with mode.
func CopyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}
