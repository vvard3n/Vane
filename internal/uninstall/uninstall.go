// Package uninstall removes Vane's OS integrations and data directories:
// `vane uninstall` and Settings › About › Uninstall Vane.
package uninstall

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"vane/internal/appdir"
	"vane/internal/autostart"
	"vane/internal/update"
)

// Done records a single uninstall action or its failure.
type Done struct {
	What string `json:"what"`
	Err  string `json:"error,omitempty"`
}

// Report summarizes what uninstall performed.
type Report struct {
	System []Done `json:"system"`
	Data   []Done `json:"data"`
	Exe    string `json:"exe"`
}

// Failed reports whether any recorded step failed.
func (r *Report) Failed() bool {
	for _, list := range [][]Done{r.System, r.Data} {
		for _, d := range list {
			if d.Err != "" {
				return true
			}
		}
	}
	return false
}

// Says formats the report as human-readable lines.
func (r *Report) Says() []string {
	var out []string
	appendLines := func(verb string, items []Done) {
		for _, d := range items {
			if d.Err != "" {
				out = append(out, fmt.Sprintf("! %s %s: %s", verb, d.What, d.Err))
			} else {
				out = append(out, fmt.Sprintf("✓ %s %s", verb, d.What))
			}
		}
	}
	appendLines("removed", r.System)
	appendLines("deleted", r.Data)
	return out
}

// Overridable hooks for isolated unit testing.
var (
	autostartOff      = func() error { return autostart.Set(false) }
	executable        = os.Executable
	userHomeDirFn     = os.UserHomeDir
	configDirFn       = appdir.ConfigDir
	legacyConfigDirFn = appdir.LegacyConfigDir
	logsDirFn         = appdir.LogsDir
	cacheDirFn        = appdir.CacheDir
	systemCacheDirsFn = appdir.SystemCacheDirs
	isAlive           = update.Alive
	startAfter        = func(cmd *exec.Cmd) error {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
		detach(cmd)
		return cmd.Start()
	}
)

// System removes OS-level registrations made by Vane (such as launch-at-login).
func System(r *Report) {
	d := Done{What: "open at login"}
	if err := autostartOff(); err != nil {
		d.Err = err.Error()
	}
	r.System = append(r.System, d)
}

// Folders returns Vane's own directories to delete during uninstallation,
// filtered by safety guards and deduplicated against parent/child overlap.
func Folders() []string {
	home, _ := userHomeDirFn()
	var remove []string
	add := func(p string) {
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if removable(clean, home) && !slices.Contains(remove, clean) {
			remove = append(remove, clean)
		}
	}

	if d, err := configDirFn(); err == nil {
		add(d)
	}
	if d, err := legacyConfigDirFn(); err == nil {
		if fi, statErr := os.Stat(d); statErr == nil && fi.IsDir() {
			add(d)
		}
	}
	if d, err := logsDirFn(); err == nil {
		add(d)
	}
	if d, err := cacheDirFn(); err == nil {
		add(d)
	}
	for _, d := range systemCacheDirsFn() {
		add(d)
	}

	var out []string
	for _, p := range remove {
		if !slices.ContainsFunc(remove, func(q string) bool { return q != p && within(p, q) }) {
			out = append(out, p)
		}
	}
	return out
}

// Data deletes Vane's configuration, log, and cache directories.
func Data(r *Report) {
	for _, p := range Folders() {
		d := Done{What: p}
		if err := os.RemoveAll(p); err != nil {
			d.Err = err.Error()
		}
		r.Data = append(r.Data, d)
	}
}

// Run performs an immediate uninstall from the CLI. When keepData is true,
// configuration, logs, and caches are preserved.
func Run(keepData bool) *Report {
	r := &Report{}
	System(r)
	if !keepData {
		Data(r)
	}
	r.Exe, _ = executable()
	return r
}

// AfterExit waits for pid to exit (up to wait) before removing Vane's data directories.
// If any directory fails to delete (e.g. a WebView2 subprocess briefly holding a file
// lock on Windows), it retries the remaining directories for up to 3 seconds.
func AfterExit(pid int, wait time.Duration) *Report {
	until := time.Now().Add(wait)
	for isAlive(pid) && time.Now().Before(until) {
		time.Sleep(200 * time.Millisecond)
	}
	return removeDataWithRetry(3*time.Second, 300*time.Millisecond)
}

var removeAllFn = os.RemoveAll

func removeDataWithRetry(maxWait, interval time.Duration) *Report {
	targets := Folders()
	deadline := time.Now().Add(maxWait)
	for {
		r := &Report{}
		var remaining []string
		for _, p := range targets {
			d := Done{What: p}
			if err := removeAllFn(p); err != nil {
				d.Err = err.Error()
				remaining = append(remaining, p)
			}
			r.Data = append(r.Data, d)
		}
		if len(remaining) == 0 || !time.Now().Before(deadline) {
			return r
		}
		targets = remaining
		time.Sleep(interval)
	}
}

// DataAfterExit spawns a detached helper process (`vane uninstall --data-after <pid>`)
// that deletes Vane's data directories once the GUI process has exited.
func DataAfterExit() error {
	exe, err := executable()
	if err != nil {
		return err
	}
	if exe == "" {
		return errors.New("empty executable path")
	}
	cmd := exec.Command(exe, "uninstall", "--data-after", strconv.Itoa(os.Getpid()))
	return startAfter(cmd)
}

func removable(p, home string) bool {
	if p == "" || !filepath.IsAbs(p) || filepath.Dir(p) == p {
		return false
	}
	if home != "" && within(home, p) {
		return false
	}
	return true
}

func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
