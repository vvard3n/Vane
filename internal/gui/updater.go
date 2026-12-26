package gui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"vane/internal/config"
	"vane/internal/sysinfo"
	"vane/internal/update"
)

const (
	updateInitialDelay = 8 * time.Second
	updateTickEvery    = 1 * time.Minute
	updateFetchEvery   = 24 * time.Hour
	updateRetryAfter   = 30 * time.Minute
	updateFreshAfter   = 5 * time.Minute
	updateSkipDuration = 72 * time.Hour
	speedWindow        = 3 * time.Second
)

var (
	idleSettle = 10 * time.Second
	waitMost   = time.Hour
	waitTick   = time.Second
	usingFor   = 2 * time.Minute
	openFor    = 15 * time.Minute
)

type speedSample struct {
	at   time.Time
	done int64
}

// updateStatus is the JSON payload returned by /api/ui/update and /api/ui/check-update.
type updateStatus struct {
	State       string `json:"state"`
	Current     string `json:"current"`
	Latest      string `json:"latest,omitempty"`
	Notes       string `json:"notes,omitempty"`
	URL         string `json:"url,omitempty"`
	Size        int64  `json:"size,omitempty"`
	Done        int64  `json:"done,omitempty"`
	Total       int64  `json:"total,omitempty"`
	Speed       int64  `json:"speed,omitempty"`
	Step        string `json:"step,omitempty"`
	CanReplace  bool   `json:"can_replace"`
	CanOpenPkg  bool   `json:"can_open_pkg,omitempty"`
	Stuck       string `json:"stuck,omitempty"`
	StuckDir    string `json:"stuck_dir,omitempty"`
	Error       string `json:"error,omitempty"`
	Retry       bool   `json:"retry,omitempty"`
	RunID       string `json:"run_id"`
	HasUpdate   bool   `json:"has_update"`
	Status      string `json:"status"` // legacy compatibility: up_to_date | update_available | no_release | ""
	Quiet       bool   `json:"quiet,omitempty"`
	Waiting     bool   `json:"waiting,omitempty"`
	Using       bool   `json:"using,omitempty"`
	ActiveConns int64  `json:"active_conns,omitempty"`
	GaveUp      bool   `json:"gave_up,omitempty"`
	AutoOff     bool   `json:"auto_off,omitempty"`
}

// appUpdater coordinates background release checks, downloads, SHA256 verification,
// and platform-specific replacement without ever holding its mutex during I/O.
type appUpdater struct {
	version       string
	target        update.Target
	runID         string
	cfgDir        string
	cfgFn         func() config.Config
	defaultCfg    bool
	busyFn        func() (int64, time.Time)
	autoRestartFn func() bool

	mu          sync.Mutex
	state       string // idle | checking | latest | found | downloading | ready | available | no_release | error
	rel         *update.Release
	asset       update.Asset
	hasAsset    bool
	stagedPath  string
	done        int64
	total       int64
	step        string
	samples     []speedSample
	errMsg      string
	retry       bool
	checking    bool
	downloading bool
	dlCancel    context.CancelFunc
	lastAsked   time.Time
	lastFetched time.Time

	waiting   bool
	waitFrom  time.Time
	waitGen   int
	waitAsked bool
	waitNow   bool
	gaveUp    bool
	autoSkip  string
	whenIdle  func() bool

	usedAt   atomic.Int64
	usedOpen atomic.Bool

	loopOnce sync.Once
	stopCh   chan struct{}
}

func newAppUpdater(version string) *appUpdater {
	return newAppUpdaterWith(version, nil, nil, nil)
}

func newAppUpdaterWith(
	version string,
	cfgFn func() config.Config,
	busyFn func() (int64, time.Time),
	autoRestartFn func() bool,
) *appUpdater {
	defaultCfg := false
	if cfgFn == nil {
		cfgFn = config.DefaultConfig
		defaultCfg = true
	}
	return &appUpdater{
		version:       version,
		target:        update.DetectTarget(),
		runID:         strconv.FormatInt(time.Now().UnixNano(), 36),
		cfgFn:         cfgFn,
		defaultCfg:    defaultCfg,
		busyFn:        busyFn,
		autoRestartFn: autoRestartFn,
		state:         "idle",
		stopCh:        make(chan struct{}),
	}
}

func (u *appUpdater) bindConfigIfDefault(fn func() config.Config) {
	if fn == nil {
		return
	}
	u.mu.Lock()
	if u.defaultCfg {
		u.cfgFn = fn
		u.defaultCfg = false
	}
	u.mu.Unlock()
}

func (u *appUpdater) SetConfigDir(dir string) {
	u.mu.Lock()
	u.cfgDir = dir
	u.mu.Unlock()
}

// NoteUse records user pointer/keyboard activity in a non-panel window so
// automatic restarts do not interrupt active form editing.
func (u *appUpdater) NoteUse(open bool) {
	u.usedOpen.Store(open)
	u.usedAt.Store(time.Now().UnixNano())
}

func (u *appUpdater) inUseAt(now time.Time) bool {
	at := u.usedAt.Load()
	if at == 0 {
		return false
	}
	limit := usingFor
	if u.usedOpen.Load() {
		limit = openFor
	}
	return now.Sub(time.Unix(0, at)) < limit
}

// Start begins periodic background update checks (initial delay 8s, then every 6h).
// Callers in desktop/web entrypoints invoke Start explicitly so unit tests never hit GitHub.
func (u *appUpdater) Start() {
	u.loopOnce.Do(func() {
		go u.loop()
	})
}

// Stop terminates background checks and cancels any in-flight download.
func (u *appUpdater) Stop() {
	select {
	case <-u.stopCh:
	default:
		close(u.stopCh)
	}
	u.mu.Lock()
	cancel := u.dlCancel
	u.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (u *appUpdater) loop() {
	timer := time.NewTimer(updateInitialDelay)
	defer timer.Stop()

	select {
	case <-u.stopCh:
		return
	case <-timer.C:
	}

	u.tick(time.Now())

	ticker := time.NewTicker(updateTickEvery)
	defer ticker.Stop()
	for {
		select {
		case <-u.stopCh:
			return
		case now := <-ticker.C:
			u.tick(now)
		}
	}
}

func (u *appUpdater) tick(now time.Time) {
	cfg := u.cfgFn()
	if !cfg.IsUpdateAuto() {
		return
	}

	interval := time.Duration(cfg.EffectiveUpdateInterval()) * time.Minute
	u.mu.Lock()
	lastAsked := u.lastAsked
	lastFetched := u.lastFetched
	st := u.state
	retry := u.retry
	checking := u.checking
	downloading := u.downloading
	canAutoDL := cfg.IsUpdateAutoDownload() && u.target.CanReplace && u.hasAsset && u.asset.SHA256 != ""
	u.mu.Unlock()

	if !checking && !downloading && (lastAsked.IsZero() || now.Sub(lastAsked) >= interval) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, _ = u.Check(ctx, false)
		cancel()
	}

	u.mu.Lock()
	st = u.state
	retry = u.retry
	lastAsked = u.lastAsked
	lastFetched = u.lastFetched
	downloading = u.downloading
	canAutoDL = cfg.IsUpdateAutoDownload() && u.target.CanReplace && u.hasAsset && u.asset.SHA256 != ""
	latestTag := ""
	if u.rel != nil {
		latestTag = u.rel.Tag
	}
	waiting := u.waiting
	skip := u.autoSkip
	autoRestartFn := u.autoRestartFn
	u.mu.Unlock()

	if !downloading && canAutoDL {
		switch {
		case st == "found" && (lastFetched.IsZero() || now.Sub(lastFetched) >= updateFetchEvery):
			_, _ = u.StartDownload()
		case st == "error" && retry && now.Sub(lastAsked) >= updateRetryAfter:
			_, _ = u.StartDownload()
		}
	}

	if st == "ready" && cfg.UpdateAutoRestart && u.target.CanReplace && autoRestartFn != nil && !waiting && latestTag != "" && latestTag != skip {
		u.waitIdle(autoRestartFn, false)
	}
}

// RefreshIfStale triggers a background refresh when the cached "latest" status
// is older than updateFreshAfter and automatic updates are enabled.
func (u *appUpdater) RefreshIfStale() {
	cfg := u.cfgFn()
	if !cfg.IsUpdateAuto() {
		return
	}
	u.mu.Lock()
	stale := u.state == "latest" && !u.lastAsked.IsZero() && time.Since(u.lastAsked) >= updateFreshAfter
	checking := u.checking
	downloading := u.downloading
	u.mu.Unlock()
	if stale && !checking && !downloading {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, _ = u.Check(ctx, false)
		}()
	}
}

// Snapshot returns a thread-safe view of the current updater state.
func (u *appUpdater) Snapshot() updateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.snapshotLocked()
}

func (u *appUpdater) snapshotLocked() updateStatus {
	cfg := u.cfgFn()
	var activeConns int64
	if u.busyFn != nil {
		activeConns, _ = u.busyFn()
	}
	out := updateStatus{
		State:       u.state,
		Current:     u.version,
		CanReplace:  u.target.CanReplace,
		Stuck:       u.target.Stuck,
		StuckDir:    u.target.StuckDir,
		Error:       u.errMsg,
		Retry:       u.retry,
		RunID:       u.runID,
		Done:        u.done,
		Total:       u.total,
		Step:        u.step,
		Speed:       u.calcSpeedLocked(),
		Waiting:     u.waiting,
		Using:       u.waiting && !u.waitAsked && u.inUseAt(time.Now()),
		ActiveConns: activeConns,
		GaveUp:      u.gaveUp && !u.waiting,
		AutoOff:     !cfg.IsUpdateAuto(),
	}
	if u.rel != nil {
		out.Latest = u.rel.Tag
		out.Notes = u.rel.Notes
		out.URL = u.rel.URL
		if u.hasAsset {
			out.Size = u.asset.Size
		}
	}
	if out.URL == "" {
		out.URL = vaneReleasesURL
	}
	if u.hasAsset && canOpenPkgFor(runtime.GOOS, u.asset.Name, u.target.CanReplace, update.IsNoGUI()) {
		out.CanOpenPkg = true
	}

	switch u.state {
	case "found", "available", "downloading", "ready":
		out.HasUpdate = true
		out.Status = "update_available"
	case "no_release":
		out.Status = "no_release"
	case "latest":
		out.Status = "up_to_date"
	case "error":
		if u.rel != nil && isNewerRelease(u.rel.Tag, u.version) {
			out.HasUpdate = true
			out.Status = "update_available"
		}
	}
	if out.HasUpdate && out.Latest != "" && (!cfg.IsUpdateShowPill() || isSkipActive(cfg, out.Latest)) {
		out.Quiet = true
	}
	return out
}

func canOpenPkgFor(goos, assetName string, canReplace, nogui bool) bool {
	if canReplace || nogui || assetName == "" {
		return false
	}
	lower := strings.ToLower(assetName)
	switch goos {
	case "darwin":
		return strings.HasSuffix(lower, ".dmg")
	case "windows":
		return strings.HasSuffix(lower, ".zip")
	case "linux":
		return strings.HasSuffix(lower, ".tar.gz")
	default:
		return false
	}
}

func isSkipActive(cfg config.Config, ver string) bool {
	if ver == "" || cfg.UpdateSkipUntil == "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339, cfg.UpdateSkipUntil)
	return err == nil && time.Now().Before(exp)
}

func (u *appUpdater) calcSpeedLocked() int64 {
	if u.state != "downloading" || u.step != update.StepDownload || len(u.samples) < 2 {
		return 0
	}
	first := u.samples[0]
	last := u.samples[len(u.samples)-1]
	dt := last.at.Sub(first.at).Seconds()
	if dt <= 0.1 {
		return 0
	}
	dd := last.done - first.done
	if dd <= 0 {
		return 0
	}
	return int64(float64(dd) / dt)
}

func isNewerRelease(latest, current string) bool {
	if update.Newer(latest, current) {
		return true
	}
	return isNewerVersion(latest, current)
}

// Check queries GitHub Releases (or the mocked releaseCheckURL when overridden in tests).
func (u *appUpdater) Check(ctx context.Context, manual bool) (updateStatus, error) {
	u.mu.Lock()
	if u.downloading || u.state == "ready" {
		snap := u.snapshotLocked()
		u.mu.Unlock()
		return snap, nil
	}
	if u.checking {
		snap := u.snapshotLocked()
		u.mu.Unlock()
		return snap, nil
	}
	u.checking = true
	prevState := u.state
	if manual {
		u.state = "checking"
		u.errMsg = ""
		u.retry = false
	}
	u.mu.Unlock()

	var (
		rel *update.Release
		err error
	)
	if releaseCheckURL != defaultReleaseCheckURL {
		rel, err = fetchMockRelease(ctx, releaseCheckURL, u.version)
	} else {
		rel, err = update.Latest(ctx, "Vane/"+u.version)
	}

	u.mu.Lock()
	u.checking = false
	u.lastAsked = time.Now()

	if err != nil {
		if errors.Is(err, update.ErrNoRelease) {
			u.rel = nil
			u.hasAsset = false
			u.asset = update.Asset{}
			u.state = "no_release"
			u.errMsg = ""
			u.retry = false
			snap := u.snapshotLocked()
			u.mu.Unlock()
			return snap, nil
		}
		if manual {
			u.state = "error"
			u.errMsg = err.Error()
			u.retry = false
		} else {
			u.state = prevState
		}
		snap := u.snapshotLocked()
		u.mu.Unlock()
		return snap, err
	}

	u.rel = rel
	u.errMsg = ""
	u.retry = false
	asset, ok := update.AssetFor(rel, runtime.GOOS, runtime.GOARCH, update.IsNoGUI())
	u.asset = asset
	u.hasAsset = ok

	shouldAutoDL := false
	if isNewerRelease(rel.Tag, u.version) {
		if u.target.CanReplace && ok && asset.SHA256 != "" {
			u.state = "found"
			shouldAutoDL = manual && u.cfgFn().IsUpdateAutoDownload()
		} else {
			u.state = "available"
		}
	} else {
		u.state = "latest"
	}
	snap := u.snapshotLocked()
	u.mu.Unlock()

	if shouldAutoDL {
		if dlSnap, dlErr := u.StartDownload(); dlErr == nil {
			return dlSnap, nil
		}
	}
	return snap, nil
}

// StartDownload launches an asynchronous download + checksum verification + staging job.
func (u *appUpdater) StartDownload() (updateStatus, error) {
	u.mu.Lock()
	if u.downloading {
		snap := u.snapshotLocked()
		u.mu.Unlock()
		return snap, nil
	}
	if u.state == "ready" && u.stagedPath != "" {
		snap := u.snapshotLocked()
		u.mu.Unlock()
		return snap, nil
	}
	if u.rel == nil || !u.hasAsset {
		u.mu.Unlock()
		return u.Snapshot(), errors.New("no downloadable release asset available for this platform")
	}
	if strings.TrimSpace(u.asset.SHA256) == "" {
		u.mu.Unlock()
		return u.Snapshot(), errors.New("release is missing SHA256 checksums")
	}
	asset := u.asset
	target := u.target
	ctx, cancel := context.WithCancel(context.Background())
	u.downloading = true
	u.dlCancel = cancel
	u.state = "downloading"
	u.done = 0
	u.total = asset.Size
	u.step = update.StepDownload
	u.samples = nil
	u.errMsg = ""
	u.retry = false
	snap := u.snapshotLocked()
	u.mu.Unlock()

	go func() {
		defer cancel()
		staged, err := update.DownloadAndStage(ctx, asset, target, "Vane/"+u.version, func(p update.Progress) {
			now := time.Now()
			u.mu.Lock()
			u.done = p.Done
			if p.Total > 0 {
				u.total = p.Total
			}
			u.step = p.Step
			if p.Step == update.StepDownload {
				u.samples = append(u.samples, speedSample{at: now, done: p.Done})
				cutoff := now.Add(-speedWindow)
				trim := 0
				for trim < len(u.samples)-1 && u.samples[trim].at.Before(cutoff) {
					trim++
				}
				if trim > 0 {
					u.samples = append([]speedSample(nil), u.samples[trim:]...)
				}
			}
			u.mu.Unlock()
		})

		u.mu.Lock()
		defer u.mu.Unlock()
		u.downloading = false
		u.dlCancel = nil
		if err != nil {
			u.state = "error"
			u.errMsg = err.Error()
			u.retry = true
			u.step = ""
			u.samples = nil
			return
		}
		if u.stagedPath != "" && u.stagedPath != staged {
			_ = os.RemoveAll(u.stagedPath)
		}
		u.stagedPath = staged
		u.state = "ready"
		u.lastFetched = time.Now()
		u.done = u.total
		u.step = ""
		u.samples = nil
		u.errMsg = ""
		u.retry = false
	}()

	return snap, nil
}

// Install applies a staged update and requests immediate exit/relaunch, or opens
// the verified installer package on macOS when in-place replacement is unavailable.
func (u *appUpdater) Install(host Host, showWindow bool) error {
	return u.InstallWhen(host, showWindow, "")
}

// InstallWhen handles "cancel" (aborts a pending idle wait), "now" (applies
// immediately), or default installation.
func (u *appUpdater) InstallWhen(host Host, showWindow bool, when string) error {
	if when == "cancel" {
		u.callOff()
		return nil
	}
	u.cancelWait()

	u.mu.Lock()
	if u.state != "ready" || u.stagedPath == "" {
		u.mu.Unlock()
		return errors.New("no downloaded update is ready to install")
	}
	staged := u.stagedPath
	target := u.target
	cfgDir := u.cfgDir
	latestVer := ""
	if u.rel != nil {
		latestVer = u.rel.Version
	}
	u.mu.Unlock()

	if !target.CanReplace {
		return sysinfo.OpenPath(staged)
	}
	markUpdatedInApp(cfgDir, latestVer)
	if err := update.ApplyAndRelaunch(staged, target, showWindow); err != nil {
		if cfgDir != "" {
			_ = os.Remove(cfgDir + "/" + updatedInAppFile)
		}
		u.mu.Lock()
		u.errMsg = err.Error()
		u.retry = false
		u.mu.Unlock()
		return fmt.Errorf("apply update: %w", err)
	}
	host.QuitImmediate()
	return nil
}

func (u *appUpdater) waitIdle(restart func() bool, asked bool) {
	u.mu.Lock()
	u.whenIdle = restart
	u.gaveUp = false
	u.waitAsked = asked
	u.waitNow = false
	if u.waiting {
		u.mu.Unlock()
		return
	}
	u.waiting = true
	u.waitFrom = time.Now()
	u.waitGen++
	gen := u.waitGen
	u.mu.Unlock()

	go u.waitFor(gen)
}

func (u *appUpdater) cancelWait() {
	u.mu.Lock()
	u.waiting = false
	u.whenIdle = nil
	u.waitGen++
	u.mu.Unlock()
}

func (u *appUpdater) callOff() {
	u.mu.Lock()
	if u.waiting && u.rel != nil {
		u.autoSkip = u.rel.Tag
	}
	u.mu.Unlock()
	u.cancelWait()
}

func (u *appUpdater) waitFor(gen int) {
	ticker := time.NewTicker(waitTick)
	defer ticker.Stop()

	for {
		select {
		case <-u.stopCh:
			return
		case now := <-ticker.C:
			u.mu.Lock()
			if !u.waiting || u.waitGen != gen {
				u.mu.Unlock()
				return
			}
			if now.Sub(u.waitFrom) >= waitMost {
				u.waiting = false
				u.gaveUp = true
				u.whenIdle = nil
				u.mu.Unlock()
				return
			}
			asked := u.waitAsked
			forceNow := u.waitNow
			st := u.state
			fn := u.whenIdle
			u.mu.Unlock()

			if st != "ready" {
				u.cancelWait()
				return
			}
			if !forceNow {
				if u.busyFn != nil {
					conns, lastActive := u.busyFn()
					if conns > 0 || (!lastActive.IsZero() && now.Sub(lastActive) < idleSettle) {
						continue
					}
				}
				if !asked && u.inUseAt(now) {
					continue
				}
			}

			u.mu.Lock()
			if !u.waiting || u.waitGen != gen {
				u.mu.Unlock()
				return
			}
			fn = u.whenIdle
			u.waiting = false
			u.whenIdle = nil
			u.mu.Unlock()

			if fn != nil {
				fn()
			}
			return
		}
	}
}

func fetchMockRelease(ctx context.Context, rawURL, version string) (*update.Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Vane/"+version)
	resp, err := updateHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, update.ErrNoRelease
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("release check returned HTTP %d", resp.StatusCode)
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
	if err := json.NewDecoder(resp.Body).Decode(&gh); err != nil {
		return nil, errors.New("invalid release metadata")
	}
	tag := strings.TrimSpace(gh.TagName)
	if tag == "" {
		return nil, update.ErrNoRelease
	}
	rel := &update.Release{
		Version: strings.TrimPrefix(strings.TrimPrefix(tag, "v"), "V"),
		Tag:     tag,
		Notes:   strings.TrimSpace(gh.Body),
		URL:     strings.TrimSpace(gh.HTMLURL),
		Assets:  make(map[string]update.Asset, len(gh.Assets)),
	}
	for _, a := range gh.Assets {
		rel.Assets[a.Name] = update.Asset{
			Name:   a.Name,
			URL:    a.BrowserDownloadURL,
			APIURL: a.URL,
			Size:   a.Size,
		}
	}
	return rel, nil
}
