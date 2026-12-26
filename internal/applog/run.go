package applog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type runMark struct {
	PID      int       `json:"pid"`
	Version  string    `json:"version"`
	How      string    `json:"how"`
	Started  time.Time `json:"started"`
	Quitting time.Time `json:"quitting,omitzero"`

	dir string
}

const (
	markPrefix = "app."
	markSuffix = ".run"
	tailRead   = 2 << 20
	crashMax   = 64 << 10
)

func markPath(dir string, pid int) string {
	return filepath.Join(dir, markPrefix+strconv.Itoa(pid)+markSuffix)
}

var (
	mineMu sync.Mutex
	next   runMark
	mine   *runMark
	ended  bool
)

// Running persists the current process's run marker once the app has started.
func Running() {
	mineMu.Lock()
	m := next
	mineMu.Unlock()
	if m.PID == 0 {
		return
	}
	markRun(m.dir, m)
}

func markRun(dir string, m runMark) {
	m.dir = dir
	b, _ := json.Marshal(m)
	if err := writeAtomic(markPath(dir, m.PID), b); err != nil {
		log.Println("applog: write run marker:", err)
		return
	}
	mineMu.Lock()
	mine, ended = &m, false
	mineMu.Unlock()
}

// Quitting records that the process has begun shutting down.
func Quitting() {
	mineMu.Lock()
	m := mine
	if m == nil || ended || !m.Quitting.IsZero() {
		mineMu.Unlock()
		return
	}
	m.Quitting = time.Now()
	c := *m
	mineMu.Unlock()
	log.Printf("vane %s (pid %d) quitting", c.Version, c.PID)
	b, _ := json.Marshal(c)
	_ = writeAtomic(markPath(c.dir, c.PID), b)
}

// Ended logs that the run has ended and removes its run marker.
func Ended(why string) {
	mineMu.Lock()
	m := mine
	if m == nil || ended {
		mineMu.Unlock()
		return
	}
	ended = true
	c := *m
	mineMu.Unlock()
	log.Printf("vane %s (pid %d) ended: %s, after %s", c.Version, c.PID, why, time.Since(c.Started).Round(time.Second))
	_ = os.Remove(markPath(c.dir, c.PID))
}

func unendedRuns(dir, logPath string, self int) {
	names, err := filepath.Glob(filepath.Join(dir, markPrefix+"*"+markSuffix))
	if err != nil {
		return
	}
	var tail []byte
	for _, name := range names {
		pid, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(name), markPrefix), markSuffix))
		if err != nil || pid == self {
			continue
		}
		var m runMark
		b, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		if json.Unmarshal(b, &m) != nil || m.PID != pid {
			m = runMark{PID: pid}
		}
		if procState(m.PID) != procGone {
			continue
		}
		if tail == nil {
			tail = logTail(logPath, tailRead)
		}
		crash := crashIn(tail, pid)
		log.Print(unendedLine(m, crash))
		_ = os.Remove(name)
	}
}

const (
	procRuns = iota
	procGone
	procUnknown
)

var procState = pidState

func logTail(path string, n int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return []byte{}
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > n {
		_, _ = f.Seek(fi.Size()-n, io.SeekStart)
	}
	b, _ := io.ReadAll(f)
	return b
}

var (
	crashFirst = regexp.MustCompile(`(?m)^(panic: .*|fatal error: .*|runtime: out of memory.*|Exception 0x[0-9a-fA-F]+ .*|unexpected signal .*|SIG[A-Z]+: .*)$`)
	traceFirst = regexp.MustCompile(`(?m)^(runtime stack:|goroutine \d+ .*\[running\]:\n[^\n]*)$`)
)

func crashIn(b []byte, pid int) string {
	i := bytes.LastIndex(b, []byte(fmt.Sprintf(", pid %d, ", pid)))
	if i < 0 {
		return ""
	}
	after := b[i:]
	if loc := crashFirst.FindIndex(after); loc != nil {
		return strings.TrimSpace(string(after[loc[0]:loc[1]]))
	}
	for _, m := range traceFirst.FindAll(after, -1) {
		if !bytes.Contains(m, []byte("runtime/debug.Stack(")) {
			return "a fatal error, whose reason went to stderr"
		}
	}
	return ""
}

func unendedLine(m runMark, crash string) string {
	var who strings.Builder
	who.WriteString("vane")
	if m.Version != "" {
		who.WriteString(" " + m.Version)
	}
	who.WriteString(" (")
	if m.How != "" {
		who.WriteString(m.How + ", ")
	}
	fmt.Fprintf(&who, "pid %d", m.PID)
	if !m.Started.IsZero() {
		fmt.Fprintf(&who, ", started %s", m.Started.Local().Format("2006-01-02 15:04:05"))
	}
	who.WriteString(")")
	switch {
	case crash != "":
		return who.String() + " ended without quitting: it crashed: " + crash
	case !m.Quitting.IsZero():
		return fmt.Sprintf("%s ended without quitting: it began to quit at %s and never finished", who.String(), m.Quitting.Local().Format("15:04:05"))
	default:
		return who.String() + " ended without quitting"
	}
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
