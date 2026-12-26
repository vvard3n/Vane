package rules

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"vane/internal/config"
)

func TestParseRuleSetFormats(t *testing.T) {
	raw := "\uFEFF" + `# Surge / Clash classical + QX + Clash YAML + bare DOMAIN-SET
; comment line
// slash comment
payload:
  - 'DOMAIN,exact.example.com,REJECT'
  - "DOMAIN-SUFFIX,.corp.example.com,no-resolve"
  - DOMAIN-KEYWORD,internal-app # inline comment
HOST,qx.example.org,PROXY
HOST-SUFFIX,qx-suffix.org,PROXY
HOST-KEYWORD,qxkw,PROXY
IP-CIDR,10.20.0.0/16,no-resolve
IP-CIDR,10.20.0.0/16,no-resolve
IP-CIDR6,2001:db8::/32,no-resolve
IP6-CIDR,2001:db8:1::5,no-resolve
+.plus-suffix.test
*.star-suffix.test
.dot-suffix.test
bare.domain.test
192.168.77.0/24
172.16.5.9
RULE-SET,https://nested.example.com/list,PROXY
PROCESS-NAME,curl,DIRECT
GEOIP,CN,DIRECT
USER-AGENT,*foo*,DIRECT
URL-REGEX,^https://bad,DIRECT
bad entry with spaces
`
	rs, warns := ParseRuleSet(raw)
	// Expected unique valid entries:
	// domains: exact.example.com, qx.example.org, bare.domain.test (3)
	// suffixes: corp.example.com, qx-suffix.org, plus-suffix.test, star-suffix.test, dot-suffix.test (5)
	// keywords: internal-app, qxkw (2)
	// cidrs: 10.20.0.0/16, 2001:db8::/32, 2001:db8:1::5/128, 192.168.77.0/24, 172.16.5.9/32 (5)
	// total = 15
	if rs.RuleCount != 15 {
		t.Fatalf("RuleCount = %d, want 15 (warns=%v)", rs.RuleCount, warns)
	}
	// Skipped: RULE-SET, PROCESS-NAME, GEOIP, USER-AGENT, URL-REGEX, bad entry (6)
	if rs.SkippedCount != 6 {
		t.Fatalf("SkippedCount = %d, want 6 (warns=%v)", rs.SkippedCount, warns)
	}
	if len(warns) != 6 {
		t.Fatalf("len(warns) = %d, want 6 (%v)", len(warns), warns)
	}

	hostCases := []struct {
		host string
		want bool
	}{
		{"exact.example.com", true},
		{"sub.exact.example.com", false},
		{"corp.example.com", true},
		{"api.corp.example.com", true},
		{"notcorp.example.com", false},
		{"my-internal-app.dev", true},
		{"qx.example.org", true},
		{"a.qx-suffix.org", true},
		{"foo-qxkw-bar.net", true},
		{"a.plus-suffix.test", true},
		{"star-suffix.test", true},
		{"sub.dot-suffix.test", true},
		{"bare.domain.test", true},
		{"unmatched.test", false},
	}
	for _, tc := range hostCases {
		if _, got := rs.MatchHost(normalizeDomain(tc.host)); got != tc.want {
			t.Errorf("MatchHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}

	ipCases := []struct {
		ip   string
		want bool
	}{
		{"10.20.99.1", true},
		{"10.21.0.1", false},
		{"2001:db8::abcd", true},
		{"2001:db8:1::5", true},
		{"192.168.77.42", true},
		{"172.16.5.9", true},
		{"172.16.5.10", false},
	}
	for _, tc := range ipCases {
		addr := netip.MustParseAddr(tc.ip).Unmap()
		if _, got := rs.MatchIP(addr); got != tc.want {
			t.Errorf("MatchIP(%q) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}

func TestValidateRuleSetURLAndLabel(t *testing.T) {
	if _, err := ValidateRuleSetURL("file:///etc/passwd"); err == nil {
		t.Fatalf("expected file:// rejected")
	}
	if _, err := ValidateRuleSetURL("ftp://example.com/a.list"); err == nil {
		t.Fatalf("expected ftp:// rejected")
	}
	if _, err := ValidateRuleSetURL("https://"); err == nil {
		t.Fatalf("expected empty host rejected")
	}
	got, err := ValidateRuleSetURL("  https://example.com/rules/tiger.list  ")
	if err != nil || got != "https://example.com/rules/tiger.list" {
		t.Fatalf("unexpected ValidateRuleSetURL result: %q, err=%v", got, err)
	}

	if lbl := RuleSetLabel("https://example.com/rules/tiger.list", "set name"); lbl != "set name" {
		t.Fatalf("expected comment label, got %q", lbl)
	}
	if lbl := RuleSetLabel("https://example.com/rules/tiger.list", ""); lbl != "tiger.list" {
		t.Fatalf("expected filename label, got %q", lbl)
	}
}

func TestCompileWithSetsOrderAndPolicy(t *testing.T) {
	rsA, _ := ParseRuleSet("DOMAIN-SUFFIX,shared.test\nIP-CIDR,10.50.0.0/16\n")
	rsB, _ := ParseRuleSet("DOMAIN,api.shared.test\nDOMAIN-SUFFIX,only-b.test\n")

	urlA := "https://example.com/a.list"
	urlB := "https://example.com/b.list"
	urlDisabled := "https://example.com/disabled.list"
	urlMissing := "https://example.com/missing.list"

	sets := map[string]*RuleSet{
		urlA:        rsA,
		urlB:        rsB,
		urlDisabled: rsB,
	}

	m, warns := CompileWithSets([]config.Rule{
		{Type: "RULE-SET", Value: urlMissing, Policy: "prof-x", Enabled: true},
		{Type: "RULE-SET", Value: urlDisabled, Policy: "prof-disabled", Enabled: false},
		{Type: "RULE-SET", Value: urlA, Policy: "prof-a", Comment: "Set A", Enabled: true},
		{Type: "RULE-SET", Value: urlB, Policy: "prof-b", Comment: "Set B", Enabled: true},
	}, sets)

	if len(warns) != 1 || !strings.Contains(warns[0], "not loaded") {
		t.Fatalf("expected 1 missing rule-set warning, got %v", warns)
	}

	// First match wins: rsA suffix beats rsB exact domain.
	res, ok := m.Match("api.shared.test")
	if !ok || res.Policy != "prof-a" || !strings.Contains(res.Rule, "RULE-SET:Set A") {
		t.Fatalf("expected Set A (prof-a) to win, got ok=%v res=%+v", ok, res)
	}
	res, ok = m.Match("sub.only-b.test")
	if !ok || res.Policy != "prof-b" || !strings.Contains(res.Rule, "RULE-SET:Set B") {
		t.Fatalf("expected Set B (prof-b), got ok=%v res=%+v", ok, res)
	}
	res, ok = m.Match("10.50.1.2")
	if !ok || res.Policy != "prof-a" || !strings.Contains(res.Rule, "IP-CIDR:10.50.0.0/16") {
		t.Fatalf("expected Set A CIDR match, got ok=%v res=%+v", ok, res)
	}
}

func TestRuleSetStoreFetchCacheETagAndErrorRetention(t *testing.T) {
	var (
		mu       sync.Mutex
		mode     = "v1"
		etag     = `"etag-v1"`
		reqCount atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		mu.Lock()
		m := mode
		et := etag
		mu.Unlock()

		switch m {
		case "v1":
			if r.Header.Get("If-None-Match") == et {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", et)
			_, _ = w.Write([]byte("DOMAIN-SUFFIX,tiger.test\n"))
		case "v2":
			w.Header().Set("ETag", `"etag-v2"`)
			_, _ = w.Write([]byte("DOMAIN-SUFFIX,tiger.test\nDOMAIN,new.tiger.test\n"))
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
		case "too-big":
			buf := make([]byte, maxRuleSetBytes+16)
			for i := range buf {
				buf[i] = 'a'
			}
			_, _ = w.Write(buf)
		}
	}))
	defer srv.Close()

	cacheDir := filepath.Join(t.TempDir(), "rulesets")
	store := NewRuleSetStore(cacheDir, srv.Client())
	u := srv.URL + "/tiger.list"

	// 1. Initial fetch succeeds and writes 0600 disk cache.
	if errs := store.Refresh(context.Background(), []string{u}, true); len(errs) != 0 {
		t.Fatalf("initial Refresh failed: %v", errs)
	}
	st := store.Statuses([]string{u})[u]
	if st.RuleCount != 1 || st.UpdatedAt == "" || st.LastError != "" || st.FromCache {
		t.Fatalf("unexpected initial status: %+v", st)
	}
	info, err := os.Stat(store.cachePath(u))
	if err != nil {
		t.Fatalf("expected cache file on disk: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("cache file perm = %o, want 0600", perm)
	}

	// 2. Non-force refresh gets 304 Not Modified and keeps existing rules.
	if errs := store.Refresh(context.Background(), []string{u}, false); len(errs) != 0 {
		t.Fatalf("304 Refresh failed: %v", errs)
	}
	if rs := store.Snapshot()[u]; rs == nil || rs.RuleCount != 1 {
		t.Fatalf("expected cached rule-set preserved after 304, got %+v", rs)
	}

	// 3. Server 500 retains old RuleSet and surfaces LastError.
	mu.Lock()
	mode = "500"
	mu.Unlock()
	if errs := store.Refresh(context.Background(), []string{u}, true); len(errs) != 1 {
		t.Fatalf("expected 1 error on HTTP 500, got %v", errs)
	}
	st = store.Statuses([]string{u})[u]
	if st.RuleCount != 1 || !strings.Contains(st.LastError, "500") {
		t.Fatalf("expected old rules retained with 500 error, got %+v", st)
	}

	// 4. Oversized body is rejected without dropping existing cache.
	mu.Lock()
	mode = "too-big"
	mu.Unlock()
	if errs := store.Refresh(context.Background(), []string{u}, true); len(errs) != 1 {
		t.Fatalf("expected error on oversized response, got %v", errs)
	}
	st = store.Statuses([]string{u})[u]
	if st.RuleCount != 1 || !strings.Contains(st.LastError, "exceeds maximum size") {
		t.Fatalf("expected size limit error, got %+v", st)
	}

	// 5. Invalid scheme is rejected immediately.
	if errs := store.Refresh(context.Background(), []string{"file:///etc/passwd"}, true); len(errs) != 1 {
		t.Fatalf("expected error on file:// scheme, got %v", errs)
	}

	// 6. New store instance loads from disk offline without network call.
	beforeReqs := reqCount.Load()
	offlineStore := NewRuleSetStore(cacheDir, srv.Client())
	offlineStore.LoadFromDisk([]string{u})
	if reqCount.Load() != beforeReqs {
		t.Fatalf("LoadFromDisk must not make HTTP requests")
	}
	offSt := offlineStore.Statuses([]string{u})[u]
	if !offSt.FromCache || offSt.RuleCount != 1 {
		t.Fatalf("unexpected offline status: %+v", offSt)
	}
	if _, ok := offlineStore.Snapshot()[u].MatchHost("sub.tiger.test"); !ok {
		t.Fatalf("expected offline loaded rule-set to match sub.tiger.test")
	}

	// 7. NeedsRefresh detects missing and stale URLs.
	if need := offlineStore.NeedsRefresh([]string{u, srv.URL + "/missing.list"}, 24*time.Hour); len(need) != 1 || !strings.HasSuffix(need[0], "/missing.list") {
		t.Fatalf("unexpected NeedsRefresh result: %v", need)
	}
}

func TestRuleSetStoreConcurrentRefresh(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("DOMAIN-SUFFIX," + strings.TrimPrefix(r.URL.Path, "/") + ".test\n"))
	}))
	defer srv.Close()

	store := NewRuleSetStore(filepath.Join(t.TempDir(), "rulesets"), srv.Client())
	urls := []string{
		srv.URL + "/a",
		srv.URL + "/b",
		srv.URL + "/c",
		srv.URL + "/d",
		srv.URL + "/e",
		srv.URL + "/f",
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if errs := store.Refresh(context.Background(), urls, true); len(errs) != 0 {
				t.Errorf("concurrent Refresh error: %v", errs)
			}
			_ = store.Snapshot()
			_ = store.Statuses(urls)
		}()
	}
	wg.Wait()

	for _, u := range urls {
		if st := store.Statuses([]string{u})[u]; st.RuleCount != 1 {
			t.Fatalf("expected rule_count=1 for %s, got %+v", u, st)
		}
	}
}
