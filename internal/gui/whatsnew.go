package gui

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"vane/internal/config"
	"vane/internal/update"
)

const (
	lastRunFile      = "last-version"
	lastUpdateFile   = "whatsnew-last-update.json"
	updatedInAppFile = "updated-in-app"
	quietDayFile     = "whatsnew-quiet-day"
)

type notesRange struct {
	Version string `json:"version"`
	After   string `json:"after"`
}

type whatsNewJSON struct {
	Show     bool          `json:"show"`
	Current  string        `json:"current"`
	Releases []update.Note `json:"releases"`
	Total    int           `json:"total,omitempty"`
	Error    string        `json:"error,omitempty"`
	URL      string        `json:"url,omitempty"`
}

type whatsNew struct {
	mu       sync.Mutex
	cfgDir   string
	version  string
	after    string
	pending  bool
	quiet    bool
	shown    bool
	releases []update.Note
	back     map[int][]update.Note
	started  time.Time
}

var (
	whatsNewToday        = func() string { return time.Now().Format("2006-01-02") }
	whatsNewListReleases = func(ctx context.Context, version string, limit int) ([]update.Note, error) {
		return update.ListReleases(ctx, "Vane/"+version, limit)
	}
)

func newWhatsNew(cfgDir, version string) *whatsNew {
	w := &whatsNew{
		cfgDir:  cfgDir,
		version: version,
		started: time.Now(),
		back:    make(map[int][]update.Note),
	}
	w.init()
	return w
}

func (w *whatsNew) init() {
	if w.cfgDir == "" || !update.Released(w.version) {
		return
	}
	b, _ := os.ReadFile(filepath.Join(w.cfgDir, lastRunFile))
	last := strings.TrimSpace(string(b))
	used := w.usedBefore()
	after, show := update.ShowNotes(last, w.version, last == "" && used)

	if last == w.version {
		var kept notesRange
		if kb, err := os.ReadFile(filepath.Join(w.cfgDir, lastUpdateFile)); err == nil {
			if json.Unmarshal(kb, &kept) == nil && kept.Version == w.version && update.Released(kept.After) && update.Newer(w.version, kept.After) {
				after = kept.After
			}
		}
	}

	mark := filepath.Join(w.cfgDir, updatedInAppFile)
	m, merr := os.ReadFile(mark)
	inApp := merr == nil && strings.TrimSpace(string(m)) == w.version
	if merr == nil {
		_ = os.Remove(mark)
	}

	w.mu.Lock()
	w.after = after
	w.pending = show
	w.quiet = inApp
	w.mu.Unlock()

	if last == w.version {
		return
	}
	if err := os.MkdirAll(w.cfgDir, 0o700); err == nil {
		rb, _ := json.Marshal(notesRange{Version: w.version, After: after})
		_ = os.WriteFile(filepath.Join(w.cfgDir, lastUpdateFile), append(rb, '\n'), 0o600)
		_ = os.WriteFile(filepath.Join(w.cfgDir, lastRunFile), []byte(w.version+"\n"), 0o600)
	}
}

func (w *whatsNew) usedBefore() bool {
	if fi, err := os.Stat(filepath.Join(w.cfgDir, "config.json")); err == nil && fi.ModTime().Before(w.started) {
		return true
	}
	return false
}

func markUpdatedInApp(cfgDir, version string) {
	if cfgDir == "" || version == "" {
		return
	}
	v := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(version), "v"), "V")
	if v == "" {
		return
	}
	if err := os.MkdirAll(cfgDir, 0o700); err == nil {
		if err := os.WriteFile(filepath.Join(cfgDir, updatedInAppFile), []byte(v+"\n"), 0o600); err != nil {
			log.Println("whatsnew: write updated-in-app:", err)
		}
	}
}

func (w *whatsNew) quietToday() bool {
	if w.cfgDir == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(w.cfgDir, quietDayFile))
	return err == nil && strings.TrimSpace(string(b)) == whatsNewToday()
}

func (w *whatsNew) setQuietToday(on bool) error {
	if w.cfgDir == "" {
		return nil
	}
	f := filepath.Join(w.cfgDir, quietDayFile)
	if !on {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(w.cfgDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(f, []byte(whatsNewToday()+"\n"), 0o600)
}

func (w *whatsNew) seen() {
	w.mu.Lock()
	w.shown = true
	w.mu.Unlock()
}

func (w *whatsNew) fetchAll(ctx context.Context, limit int) ([]update.Note, error) {
	w.mu.Lock()
	cached := w.releases
	w.mu.Unlock()
	if len(cached) >= limit && limit <= 30 {
		return cached, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	list, err := whatsNewListReleases(cctx, w.version, limit)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	if len(list) >= len(w.releases) {
		w.releases = list
	}
	w.mu.Unlock()
	return list, nil
}

func (w *whatsNew) get(ctx context.Context, all bool, when string) whatsNewJSON {
	w.mu.Lock()
	after, pending, quiet, shown := w.after, w.pending, w.quiet, w.shown
	w.mu.Unlock()

	popup := pending && !shown && when != config.WhatsNewOff && (!quiet || when == config.WhatsNewAfter) && !w.quietToday()
	out := whatsNewJSON{
		Current:  w.version,
		Releases: []update.Note{},
	}
	if (!popup && !all) || !update.Released(w.version) {
		return out
	}
	out.URL = update.ReleasePage(w.version)

	list, err := w.fetchAll(ctx, 40)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	notes := update.Between(list, after, w.version)
	if len(notes) > 0 {
		out.Releases = notes
	}
	out.Show = popup && len(out.Releases) > 0
	return out
}

func (w *whatsNew) before(ctx context.Context, count int) whatsNewJSON {
	out := whatsNewJSON{
		Current:  w.version,
		Releases: []update.Note{},
	}
	if !update.Released(w.version) {
		return out
	}
	out.URL = update.ReleasePage(w.version)

	w.mu.Lock()
	cached := w.back[count]
	w.mu.Unlock()
	if cached != nil {
		out.Releases = cached
		return out
	}

	limit := count + 5
	if limit > 100 {
		limit = 100
	}
	list, err := w.fetchAll(ctx, limit)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	notes := update.Back(list, w.version, count)
	if notes == nil {
		notes = []update.Note{}
	}
	w.mu.Lock()
	w.back[count] = notes
	w.mu.Unlock()
	out.Releases = notes
	return out
}

func (w *whatsNew) waitingNotes(ctx context.Context, u updateStatus) ([]update.Note, int) {
	switch u.State {
	case "ready", "available", "downloading", "found":
	default:
		return nil, 0
	}
	if !update.Released(w.version) || u.Latest == "" || !isNewerRelease(u.Latest, w.version) {
		return nil, 0
	}
	list, err := w.fetchAll(ctx, 40)
	var ahead []update.Note
	if err == nil {
		ahead = update.Between(list, w.version, u.Latest)
	}
	if len(ahead) == 0 && strings.TrimSpace(u.Notes) != "" {
		ahead = []update.Note{{
			Version: strings.TrimPrefix(strings.TrimPrefix(u.Latest, "v"), "V"),
			Tag:     u.Latest,
			Notes:   u.Notes,
			URL:     u.URL,
		}}
	}
	if len(ahead) == 0 {
		return nil, 0
	}
	for i := range ahead {
		ahead[i].Pending = true
	}
	return ahead, len(ahead)
}

func backCountFromRequest(r *http.Request) int {
	raw := r.URL.Query().Get("last")
	for _, c := range update.BackCounts {
		if raw == strconv.Itoa(c) {
			return c
		}
	}
	return 0
}
