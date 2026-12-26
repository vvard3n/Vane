package gui

import (
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"vane/internal/api"
	"vane/internal/applog"
	"vane/internal/autostart"
	"vane/internal/config"
	"vane/internal/fonts"
	"vane/internal/sysinfo"
	"vane/internal/tunnel"
	"vane/internal/update"
)

const (
	vaneRepoURL            = "https://github.com/vvard3n/Vane"
	vaneIssuesURL          = "https://github.com/vvard3n/Vane/issues"
	vaneReleasesURL        = "https://github.com/vvard3n/Vane/releases"
	defaultReleaseCheckURL = "https://api.github.com/repos/vvard3n/Vane/releases/latest"
)

var (
	releaseCheckURL = defaultReleaseCheckURL
	updateHTTP      = &http.Client{Timeout: 8 * time.Second}
)

//go:embed all:assets
var embeddedAssets embed.FS

// Host abstracts desktop shell capabilities so the same HTTP handler serves
// the Wails v3 desktop windows, the tray quick panel, and headless `web` mode.
type Host interface {
	Mode() string
	ShowMain(view string)
	HidePanel()
	FitPanel(height int)
	Copy(text string) bool
	Paste() (string, bool)
	PickCertFile() (string, error)
	AlwaysOnTop() bool
	SetAlwaysOnTop(on bool) bool
	SyncPrefs(cfg config.Config)
	WindowAction(action string)
	Quit()
	QuitImmediate()
	Restart()
	OpenConfigDir() error
	OpenLogDir() error
	OpenURL(target string) error
}

// NewHandler combines the embedded HTML/CSS/JS frontend, desktop host UI endpoints,
// and the core Vane JSON API on a single http.Handler.
func NewHandler(mgr *tunnel.Manager, host Host, version string) http.Handler {
	return NewHandlerWithUpdater(mgr, host, version, nil)
}

// NewHandlerWithUpdater behaves like NewHandler using a caller-owned appUpdater so
// desktop/web entrypoints can manage background checks and clean shutdown.
func NewHandlerWithUpdater(mgr *tunnel.Manager, host Host, version string, updater *appUpdater) http.Handler {
	cfgDir := ""
	if mgr != nil {
		cfgDir = filepath.Dir(mgr.ConfigPath())
	}
	if updater == nil {
		if mgr != nil {
			updater = newAppUpdaterWith(
				version,
				mgr.Config,
				func() (int64, time.Time) {
					st := mgr.Status()
					return st.Proxy.ActiveConns, time.Time{}
				},
				nil,
			)
			updater.SetConfigDir(cfgDir)
		} else {
			updater = newAppUpdater(version)
		}
	} else {
		if mgr != nil {
			updater.bindConfigIfDefault(mgr.Config)
		}
		if cfgDir != "" {
			updater.SetConfigDir(cfgDir)
		}
	}
	wn := newWhatsNew(cfgDir, version)
	apiSrv := api.NewServer(mgr, "")
	sub, err := fs.Sub(embeddedAssets, "assets")
	if err != nil {
		panic("embedded assets missing: " + err.Error())
	}
	fileSrv := http.FileServer(http.FS(sub))

	mux := http.NewServeMux()
	mux.HandleFunc("/api/ui/meta", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]any{
			"version": version,
			"os":      runtime.GOOS,
			"mode":    host.Mode(),
			"on_top":  host.AlwaysOnTop(),
		})
	})

	mux.HandleFunc("/api/ui/open-main", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			View string `json:"view"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		host.ShowMain(strings.TrimSpace(req.View))
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/ui/hide-panel", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		host.HidePanel()
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/ui/fit-panel", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Height int `json:"height"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeUIError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if req.Height > 0 {
			host.FitPanel(req.Height)
		}
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/ui/copy", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeUIError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		ok := host.Copy(req.Text)
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": ok})
	})

	mux.HandleFunc("/api/ui/paste", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost && r.Method != http.MethodGet {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		text, ok := host.Paste()
		writeUIJSON(w, http.StatusOK, map[string]any{"text": text, "ok": ok})
	})

	mux.HandleFunc("/api/ui/pick-cert", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		path, err := host.PickCertFile()
		if err != nil {
			writeUIError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]string{"path": path})
	})

	mux.HandleFunc("/api/ui/pin", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			On bool `json:"on"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeUIError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		on := host.SetAlwaysOnTop(req.On)
		writeUIJSON(w, http.StatusOK, map[string]bool{"on": on})
	})

	mux.HandleFunc("/api/ui/window-action", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Action string `json:"action"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeUIError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		host.WindowAction(req.Action)
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/ui/quit", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Force bool `json:"force"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
		if req.Force {
			go host.QuitImmediate()
		} else {
			go host.Quit()
		}
	})

	mux.HandleFunc("/api/ui/restart", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if host.Mode() != "desktop" {
			writeUIError(w, http.StatusBadRequest, "restart is only supported in desktop mode")
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
		go host.Restart()
	})

	mux.HandleFunc("/api/ui/fonts", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if host.Mode() != "desktop" || !fonts.Available {
			writeUIJSON(w, http.StatusOK, map[string]any{
				"available": false,
				"families":  []fonts.Family{},
			})
			return
		}
		fams, err := fonts.List()
		if err != nil {
			writeUIError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]any{
			"available": true,
			"families":  fams,
		})
	})

	mux.HandleFunc("/api/ui/autostart", func(w http.ResponseWriter, r *http.Request) {
		supported := host.Mode() == "desktop" && autostart.Supported()
		switch r.Method {
		case http.MethodGet:
			st := string(autostart.Off)
			if supported {
				st = string(autostart.Enabled())
			}
			writeUIJSON(w, http.StatusOK, map[string]any{
				"supported": supported,
				"state":     st,
			})
		case http.MethodPost:
			if !supported {
				writeUIError(w, http.StatusBadRequest, "autostart is only supported in desktop mode")
				return
			}
			var req struct {
				Enabled bool `json:"enabled"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeUIError(w, http.StatusBadRequest, "invalid JSON")
				return
			}
			if err := autostart.Set(req.Enabled); err != nil {
				writeUIError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeUIJSON(w, http.StatusOK, map[string]any{
				"supported": true,
				"state":     string(autostart.Enabled()),
			})
		default:
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	})

	mux.HandleFunc("/api/ui/memory", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]any{
			"memory_bytes": sysinfo.ProcessTreeRSS(),
		})
	})

	mux.HandleFunc("/api/ui/about", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		cfgPath := mgr.ConfigPath()
		cfgDir := filepath.Dir(cfgPath)
		logPath := applog.Current()
		logActive := logPath != ""
		if logPath == "" {
			if lp, err := applog.Path(); err == nil {
				logPath = lp
			}
		}
		listenAddr := mgr.Status().Proxy.ListenAddr
		if listenAddr == "" {
			listenAddr = mgr.Config().ListenAddr
		}
		writeUIJSON(w, http.StatusOK, map[string]any{
			"version":            version,
			"os":                 runtime.GOOS,
			"arch":               runtime.GOARCH,
			"go_version":         runtime.Version(),
			"config_dir":         cfgDir,
			"config_dir_display": abbreviateHome(cfgDir),
			"config_path":        cfgPath,
			"log_path":           logPath,
			"log_path_display":   abbreviateHome(logPath),
			"log_active":         logActive,
			"listen_addr":        listenAddr,
			"memory_bytes":       sysinfo.ProcessTreeRSS(),
			"log_count":          len(mgr.LogBuffer().Entries(0)),
			"repo_url":           vaneRepoURL,
			"issues_url":         vaneIssuesURL,
			"releases_url":       vaneReleasesURL,
			"license":            "MIT",
		})
	})

	mux.HandleFunc("/api/ui/open-path", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Target string `json:"target"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeUIError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		var err error
		switch req.Target {
		case "config_dir":
			err = host.OpenConfigDir()
		case "log_dir":
			err = host.OpenLogDir()
		default:
			writeUIError(w, http.StatusBadRequest, "unsupported path target")
			return
		}
		if err != nil {
			writeUIError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/ui/open-url", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Target string `json:"target"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeUIError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		u, err := resolveAllowedURL(req.Target)
		if err != nil {
			writeUIError(w, http.StatusBadRequest, err.Error())
			return
		}
		target := req.Target
		if strings.HasPrefix(target, vaneReleasesURL) {
			target = u
		}
		if err := host.OpenURL(target); err != nil {
			writeUIError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/ui/update", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if r.URL.Query().Get("fresh") == "1" {
			updater.RefreshIfStale()
		}
		writeUIJSON(w, http.StatusOK, updater.Snapshot())
	})

	mux.HandleFunc("/api/ui/update/using", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Open bool `json:"open"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		updater.NoteUse(req.Open)
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/ui/update/notes", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		snap := updater.Snapshot()
		ahead, total := wn.waitingNotes(r.Context(), snap)
		if ahead == nil {
			ahead = []update.Note{}
		}
		writeUIJSON(w, http.StatusOK, map[string]any{
			"latest":   snap.Latest,
			"releases": ahead,
			"total":    total,
		})
	})

	mux.HandleFunc("/api/ui/whatsnew", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		all := r.URL.Query().Get("all") != ""
		if c := backCountFromRequest(r); all && c > 0 {
			writeUIJSON(w, http.StatusOK, wn.before(r.Context(), c))
			return
		}
		if all && update.Released(version) {
			snap := updater.Snapshot()
			if ahead, total := wn.waitingNotes(r.Context(), snap); len(ahead) > 0 {
				writeUIJSON(w, http.StatusOK, whatsNewJSON{
					Current:  version,
					Releases: ahead,
					Total:    total,
					URL:      update.ReleasePage(version),
				})
				return
			}
		}
		when := config.WhatsNewBefore
		if mgr != nil {
			when = mgr.Config().EffectiveWhatsNewWhen()
		}
		writeUIJSON(w, http.StatusOK, wn.get(r.Context(), all, when))
	})

	mux.HandleFunc("/api/ui/whatsnew/seen", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		wn.seen()
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/ui/whatsnew/today", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			On bool `json:"on"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeUIError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if err := wn.setQuietToday(req.On); err != nil {
			writeUIError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	registerUninstallRoutes(mux, mgr, host)

	mux.HandleFunc("/api/ui/check-update", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		snap, err := updater.Check(r.Context(), true)
		if err != nil {
			writeUIError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeUIJSON(w, http.StatusOK, snap)
	})

	mux.HandleFunc("/api/ui/update/download", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		snap, err := updater.StartDownload()
		if err != nil {
			writeUIError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeUIJSON(w, http.StatusOK, snap)
	})

	mux.HandleFunc("/api/ui/update/install", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			When string `json:"when"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}
		showWindow := mgr.Config().IsShowWindowOnStart()
		if err := updater.InstallWhen(host, showWindow, strings.TrimSpace(req.When)); err != nil {
			writeUIError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("/api/ui/update/skip", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Version string `json:"version"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeUIError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		cfg := mgr.Config()
		v := strings.TrimSpace(req.Version)
		if v == "" {
			cfg.UpdateSkipVersion = ""
			cfg.UpdateSkipUntil = ""
		} else {
			cfg.UpdateSkipVersion = v
			cfg.UpdateSkipUntil = time.Now().Add(updateSkipDuration).UTC().Format(time.RFC3339)
		}
		if err := mgr.UpdateConfig(cfg); err != nil {
			writeUIError(w, http.StatusInternalServerError, err.Error())
			return
		}
		host.SyncPrefs(mgr.Config())
		writeUIJSON(w, http.StatusOK, map[string]any{
			"ok":                  true,
			"update_skip_version": cfg.UpdateSkipVersion,
			"update_skip_until":   cfg.UpdateSkipUntil,
		})
	})

	mux.HandleFunc("/api/ui/mask-accounts", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeUIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			On bool `json:"on"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeUIError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if err := mgr.SetMaskAccounts(req.On); err != nil {
			writeUIError(w, http.StatusInternalServerError, err.Error())
			return
		}
		host.SyncPrefs(mgr.Config())
		writeUIJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"mask_accounts": req.On,
		})
	})

	// Core JSON API: sync desktop preferences whenever /api/config is saved.
	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		apiSrv.ServeHTTP(rec, r)
		if (r.Method == http.MethodPut || r.Method == http.MethodPost) && rec.status >= 200 && rec.status < 300 {
			host.SyncPrefs(mgr.Config())
		}
	})

	mux.Handle("/api/", apiSrv)

	// Fallback for headless web mode; Wails v3 middleware intercepts this path on desktop.
	mux.HandleFunc("/wails/runtime.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write([]byte("export {};\n"))
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		fileSrv.ServeHTTP(w, r)
	})

	return mux
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func writeUIJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeUIError(w http.ResponseWriter, code int, msg string) {
	writeUIJSON(w, code, map[string]string{"error": msg})
}

func resolveAllowedURL(target string) (string, error) {
	return resolveAllowedURLFor(target, runtime.GOOS)
}

func resolveAllowedURLFor(target, goos string) (string, error) {
	switch target {
	case "repo":
		return vaneRepoURL, nil
	case "issues":
		return vaneIssuesURL, nil
	case "releases":
		return vaneReleasesURL, nil
	case "login_items":
		switch goos {
		case "darwin":
			return autostart.LoginItemsURL, nil
		case "windows":
			return autostart.WindowsStartupAppsURL, nil
		default:
			return "", errors.New("login items link is only available on macOS and Windows")
		}
	default:
		if !strings.ContainsAny(target, " \t\r\n?#") {
			for _, prefix := range []string{
				vaneRepoURL + "/releases/",
				vaneRepoURL + "/issues/",
				vaneRepoURL + "/pull/",
				vaneRepoURL + "/commit/",
				vaneRepoURL + "/compare/",
			} {
				if strings.HasPrefix(target, prefix) {
					return target, nil
				}
			}
		}
		if target == vaneReleasesURL {
			return vaneReleasesURL, nil
		}
		return "", errors.New("unsupported URL target")
	}
}

func abbreviateHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	sep := string(filepath.Separator)
	if strings.HasPrefix(path, home+sep) {
		return "~" + path[len(home):]
	}
	return path
}

func parseSemver(v string) ([3]int, bool) {
	s := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(v), "v"), "V")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

func isNewerVersion(latest, current string) bool {
	lv, lok := parseSemver(latest)
	cv, cok := parseSemver(current)
	if !lok || !cok {
		return strings.TrimSpace(latest) != strings.TrimSpace(current)
	}
	for i := 0; i < 3; i++ {
		if lv[i] != cv[i] {
			return lv[i] > cv[i]
		}
	}
	return false
}
