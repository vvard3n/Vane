// Package applog writes Vane's desktop and web runtime logs to disk as well as stderr.
//
// On macOS, the file is ~/Library/Logs/vane/app.log; on Windows,
// %LOCALAPPDATA%\vane\logs\app.log; on Linux, $XDG_STATE_HOME/vane/app.log.
// At 5 MiB app.log rotates to app.old.log so at most two files are kept.
// Crash traces are directed to the active log file via debug.SetCrashOutput
// (or stderr handle redirection on stderrless Windows GUI processes), and
// sensitive credentials/tokens are scrubbed before hitting disk.
package applog

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"vane/internal/appdir"
)

const (
	// Name is the active log file name in appdir.LogsDir().
	Name = "app.log"
	// OldName is the rotated backup log file kept beside Name.
	OldName = "app.old.log"
	// Limit is the byte threshold at which app.log rotates to app.old.log.
	Limit = 5 << 20

	maxEntry = 256 << 10
)

// Path returns the target path for Vane's log file.
func Path() (string, error) {
	dir, err := appdir.LogsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, Name), nil
}

var (
	current atomic.Pointer[string]
	active  atomic.Pointer[file]
)

// Current returns the path of the log file currently written by this process,
// or "" if file logging has not been started.
func Current() string {
	if p := current.Load(); p != nil {
		return *p
	}
	return ""
}

// Output returns a writer that routes log lines to both stderr and the active
// log file (when started), scrubbing control characters and secrets.
func Output() io.Writer {
	return scrubbed{dynamicWriter{}}
}

type dynamicWriter struct{}

func (dynamicWriter) Write(p []byte) (int, error) {
	_, _ = os.Stderr.Write(p)
	if w := active.Load(); w != nil {
		_, _ = w.Write(p)
	}
	return len(p), nil
}

// Start opens app.log for appending, redirects Go's standard logger and crash
// output to it, logs startup metadata, and checks for any prior unended run.
func Start(version, how string) (string, error) {
	path, err := Path()
	if err != nil {
		return "", err
	}
	w, err := open(path, Limit)
	if err != nil {
		return "", err
	}
	if was := active.Swap(w); was != nil {
		_ = was.Close()
	}
	current.Store(&path)
	log.SetOutput(Output())
	log.Printf("vane %s started (%s, pid %d, %s/%s); this log: %s",
		version, how, os.Getpid(), runtime.GOOS, runtime.GOARCH, path)

	dir, self := filepath.Dir(path), os.Getpid()
	mineMu.Lock()
	next = runMark{PID: self, Version: version, How: how, Started: time.Now(), dir: dir}
	mineMu.Unlock()
	unendedRuns(dir, path, self)
	return path, nil
}

// Stop marks the current run as cleanly ended, restores standard logger output
// to stderr, detaches crash output, and closes the active log file.
func Stop() {
	Ended("stopped")
	log.SetOutput(Stderr())
	crashTo(nil)
	current.Store(nil)
	if w := active.Swap(nil); w != nil {
		_ = w.Close()
	}
}

// Stderr returns a scrubbed, non-failing writer to os.Stderr.
func Stderr() io.Writer { return scrubbed{quiet{os.Stderr}} }

type quiet struct{ w io.Writer }

func (q quiet) Write(p []byte) (int, error) {
	_, _ = q.w.Write(p)
	return len(p), nil
}

type file struct {
	mu    sync.Mutex
	path  string
	old   string
	limit int64
	f     *os.File
	size  int64
}

func open(path string, limit int64) (*file, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	w := &file{
		path:  path,
		old:   filepath.Join(filepath.Dir(path), OldName),
		limit: limit,
	}
	if err := w.reopen(false); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *file) reopen(truncate bool) error {
	flag := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if truncate {
		flag |= os.O_TRUNC
	}
	f, err := os.OpenFile(w.path, flag, 0o600)
	if err != nil {
		return err
	}
	w.f, w.size = f, 0
	if fi, err := f.Stat(); err == nil {
		w.size = fi.Size()
	}
	crashTo(f)
	return nil
}

func (w *file) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return 0, errors.New("applog: log file is closed")
	}
	if w.limit > 0 && w.size > 0 && w.size+int64(len(p)) > w.limit {
		w.rotate()
	}
	if w.f == nil {
		return 0, errors.New("applog: log file unavailable after rotate")
	}
	m, err := w.f.Write(p)
	w.size += int64(m)
	return m, err
}

func (w *file) rotate() {
	if at, err := os.Stat(w.path); err == nil {
		if mine, err := w.f.Stat(); err == nil && !os.SameFile(at, mine) {
			_ = w.f.Close()
			if w.reopen(false) == nil {
				return
			}
		}
	}
	crashTo(nil)
	_ = w.f.Close()
	moved := os.Rename(w.path, w.old)
	if err := w.reopen(moved != nil); err != nil {
		w.f = nil
		return
	}
	if moved != nil {
		n, _ := fmt.Fprintf(w.f, "applog: %s couldn't be kept as %s (%v): emptied instead\n", Name, OldName, moved)
		w.size += int64(n)
	}
}

func (w *file) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}

var secrets = []struct {
	re   *regexp.Regexp
	keep string
}{
	{regexp.MustCompile(`(?i)\b((?:bearer|basic)\s+)[A-Za-z0-9._~+/=-]{8,}`), "${1}…"},
	{regexp.MustCompile(`(?i)([?&\s](?:password|passwd|psk|cookie|key|api[_-]?key|apikey|access_token|refresh_token|id_token|token|auth|sig|signature|code)=)[^\s"'<>]+`), "${1}…"},
	{regexp.MustCompile(`\b(sk-(?:ant-|proj-)?)[A-Za-z0-9_-]{12,}`), "${1}…"},
	{regexp.MustCompile(`\b(AIza)[0-9A-Za-z_-]{20,}`), "${1}…"},
	{regexp.MustCompile(`\b(gh[opsur]_)[A-Za-z0-9]{20,}`), "${1}…"},
	{regexp.MustCompile(`\b(eyJ)[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), "${1}…"},
}

func scrub(p []byte) []byte {
	if n := len(p); n > maxEntry {
		p = fmt.Appendf(bytes.ToValidUTF8(p[:maxEntry:maxEntry], nil), "… (%d more bytes)\n", n-maxEntry)
	}
	p = []byte(stripControlChars(string(p)))
	for _, s := range secrets {
		p = s.re.ReplaceAll(p, []byte(s.keep))
	}
	return p
}

// stripControlChars removes terminal control characters (keeping \n and \t).
func stripControlChars(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f
	}) {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if (r >= 0x20 && r != 0x7f) || r == '\n' || r == '\t' {
			sb.WriteRune(r)
		}
		i += size
	}
	return sb.String()
}

type scrubbed struct{ w io.Writer }

func (s scrubbed) Write(p []byte) (int, error) {
	if _, err := s.w.Write(scrub(p)); err != nil {
		return 0, err
	}
	return len(p), nil
}
