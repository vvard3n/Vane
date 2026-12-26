package rules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxRuleSetBytes     = 10 << 20 // 10 MiB
	defaultFetchTimeout = 20 * time.Second
	maxFetchConcurrency = 4
	maxRedirects        = 10
)

// RuleSet is an immutable compiled representation of a remote RULE-SET list.
type RuleSet struct {
	domains      map[string]struct{}
	suffixes     map[string]struct{}
	keywords     []string
	cidrs        []netip.Prefix
	RuleCount    int
	SkippedCount int
}

// MatchHost checks a normalized (lowercased, no trailing dot) domain name against the rule-set.
func (rs *RuleSet) MatchHost(normalizedDomain string) (string, bool) {
	if rs == nil || normalizedDomain == "" {
		return "", false
	}
	if _, ok := rs.domains[normalizedDomain]; ok {
		return "DOMAIN:" + normalizedDomain, true
	}
	if len(rs.suffixes) > 0 {
		candidate := normalizedDomain
		for {
			if _, ok := rs.suffixes[candidate]; ok {
				return "DOMAIN-SUFFIX:" + candidate, true
			}
			idx := strings.IndexByte(candidate, '.')
			if idx < 0 || idx+1 >= len(candidate) {
				break
			}
			candidate = candidate[idx+1:]
		}
	}
	for _, kw := range rs.keywords {
		if strings.Contains(normalizedDomain, kw) {
			return "DOMAIN-KEYWORD:" + kw, true
		}
	}
	return "", false
}

// MatchIP checks an IP address (already unmapped) against the rule-set CIDRs.
func (rs *RuleSet) MatchIP(addr netip.Addr) (string, bool) {
	if rs == nil || !addr.IsValid() {
		return "", false
	}
	for _, pfx := range rs.cidrs {
		if pfx.Contains(addr) {
			return "IP-CIDR:" + pfx.String(), true
		}
	}
	return "", false
}

// ValidateRuleSetURL ensures raw is an absolute http or https URL with a non-empty host.
func ValidateRuleSetURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("rule-set URL is empty")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid rule-set URL %q: %w", trimmed, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported rule-set URL scheme %q (only http/https allowed)", u.Scheme)
	}
	if u.Host == "" {
		return "", fmt.Errorf("invalid rule-set URL %q: missing host", trimmed)
	}
	return trimmed, nil
}

// RuleSetLabel returns a concise human-readable label for a RULE-SET entry.
func RuleSetLabel(rawURL, comment string) string {
	if c := strings.TrimSpace(comment); c != "" {
		return c
	}
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil {
		base := path.Base(u.Path)
		if base != "" && base != "." && base != "/" {
			return base
		}
	}
	return strings.TrimSpace(rawURL)
}

func trimQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return strings.TrimSpace(s[1 : len(s)-1])
		}
	}
	return s
}

// stripInlineComment removes trailing #, ;, or // comments outside quoted strings.
func stripInlineComment(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '#' || ch == ';' {
			return strings.TrimSpace(line[:i])
		}
		if ch == '/' && i+1 < len(line) && line[i+1] == '/' {
			return strings.TrimSpace(line[:i])
		}
	}
	return strings.TrimSpace(line)
}

// ParseRuleSet parses Surge/Clash classical lists, Quantumult X aliases,
// Clash YAML payload lists, DOMAIN-SET lists, and bare IP/CIDR lists.
func ParseRuleSet(raw string) (*RuleSet, []string) {
	raw = strings.TrimPrefix(raw, "\uFEFF")

	rs := &RuleSet{
		domains:  make(map[string]struct{}),
		suffixes: make(map[string]struct{}),
	}
	keywordSeen := make(map[string]struct{})
	cidrSeen := make(map[netip.Prefix]struct{})
	var warnings []string

	addDomain := func(val string) {
		d := normalizeDomain(val)
		if d == "" {
			return
		}
		if _, exists := rs.domains[d]; !exists {
			rs.domains[d] = struct{}{}
			rs.RuleCount++
		}
	}
	addSuffix := func(val string) {
		s := strings.TrimPrefix(normalizeDomain(val), ".")
		if s == "" {
			return
		}
		if _, exists := rs.suffixes[s]; !exists {
			rs.suffixes[s] = struct{}{}
			rs.RuleCount++
		}
	}
	addKeyword := func(val string) {
		kw := strings.ToLower(strings.TrimSpace(val))
		if kw == "" {
			return
		}
		if _, exists := keywordSeen[kw]; !exists {
			keywordSeen[kw] = struct{}{}
			rs.keywords = append(rs.keywords, kw)
			rs.RuleCount++
		}
	}
	addPrefix := func(pfx netip.Prefix) {
		masked := pfx.Masked()
		if _, exists := cidrSeen[masked]; !exists {
			cidrSeen[masked] = struct{}{}
			rs.cidrs = append(rs.cidrs, masked)
			rs.RuleCount++
		}
	}
	addCIDR := func(typ, val string) {
		val = strings.TrimSpace(val)
		if !strings.Contains(val, "/") {
			if addr, err := netip.ParseAddr(val); err == nil {
				bits := 32
				if addr.Unmap().Is6() {
					bits = 128
				}
				addPrefix(netip.PrefixFrom(addr.Unmap(), bits))
				return
			}
		}
		pfx, err := netip.ParsePrefix(val)
		if err != nil {
			rs.SkippedCount++
			warnings = append(warnings, fmt.Sprintf("invalid %s entry %q: %v", typ, val, err))
			return
		}
		addPrefix(pfx)
	}

	lines := strings.Split(raw, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "//") {
			continue
		}
		if strings.EqualFold(line, "payload:") {
			continue
		}
		if strings.HasPrefix(line, "- ") {
			line = trimQuotes(strings.TrimSpace(line[2:]))
		}
		line = stripInlineComment(line)
		line = trimQuotes(line)
		if line == "" {
			continue
		}

		if strings.Contains(line, ",") {
			parts := strings.Split(line, ",")
			if len(parts) < 2 {
				rs.SkippedCount++
				warnings = append(warnings, fmt.Sprintf("malformed rule-set line %q", line))
				continue
			}
			typ := strings.ToUpper(trimQuotes(parts[0]))
			val := trimQuotes(parts[1])
			if val == "" {
				rs.SkippedCount++
				warnings = append(warnings, fmt.Sprintf("empty value for %s entry", typ))
				continue
			}
			switch typ {
			case "DOMAIN", "HOST":
				addDomain(val)
			case "DOMAIN-SUFFIX", "HOST-SUFFIX":
				addSuffix(val)
			case "DOMAIN-KEYWORD", "HOST-KEYWORD":
				addKeyword(val)
			case "IP-CIDR", "IP-CIDR6", "IP6-CIDR":
				addCIDR(typ, val)
			case "RULE-SET":
				rs.SkippedCount++
				warnings = append(warnings, fmt.Sprintf("nested RULE-SET %q is not supported", val))
			default:
				rs.SkippedCount++
				warnings = append(warnings, fmt.Sprintf("unsupported rule-set entry type %q for %q", typ, val))
			}
			continue
		}

		// Bare entry (Surge DOMAIN-SET / Clash domain or ipcidr list).
		switch {
		case strings.HasPrefix(line, "+."):
			addSuffix(line[2:])
		case strings.HasPrefix(line, "*."):
			addSuffix(line[2:])
		case strings.HasPrefix(line, "."):
			addSuffix(line[1:])
		default:
			if pfx, err := netip.ParsePrefix(line); err == nil {
				addPrefix(pfx)
				continue
			}
			if addr, err := netip.ParseAddr(line); err == nil {
				unmapped := addr.Unmap()
				bits := 32
				if unmapped.Is6() {
					bits = 128
				}
				addPrefix(netip.PrefixFrom(unmapped, bits))
				continue
			}
			if !strings.ContainsAny(line, " \t/:") {
				addDomain(line)
				continue
			}
			rs.SkippedCount++
			warnings = append(warnings, fmt.Sprintf("unsupported bare rule-set entry %q", line))
		}
	}

	return rs, warnings
}

// RuleSetStatus summarizes the cached/fetch state of a single RULE-SET URL.
type RuleSetStatus struct {
	URL          string `json:"url"`
	RuleCount    int    `json:"rule_count"`
	SkippedCount int    `json:"skipped_count,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
	Updating     bool   `json:"updating,omitempty"`
	LastError    string `json:"last_error,omitempty"`
	FromCache    bool   `json:"from_cache,omitempty"`
}

type ruleSetDiskEntry struct {
	URL          string `json:"url"`
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"last_modified,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
	Body         string `json:"body"`
}

type ruleSetItem struct {
	ruleSet      *RuleSet
	etag         string
	lastModified string
	updatedAt    time.Time
	updating     bool
	lastError    string
	fromCache    bool
}

// RuleSetStore manages in-memory compiled rule-sets backed by an atomic disk cache.
// No disk or network I/O is ever performed while holding mu.
type RuleSetStore struct {
	cacheDir string

	mu     sync.RWMutex
	client *http.Client
	items  map[string]*ruleSetItem
}

func defaultRuleSetHTTPClient() *http.Client {
	return &http.Client{
		Timeout: defaultFetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			scheme := strings.ToLower(req.URL.Scheme)
			if scheme != "http" && scheme != "https" {
				return fmt.Errorf("unsupported redirect scheme %q", req.URL.Scheme)
			}
			return nil
		},
	}
}

// NewRuleSetStore creates a RuleSetStore storing cache files under cacheDir.
func NewRuleSetStore(cacheDir string, client *http.Client) *RuleSetStore {
	if client == nil {
		client = defaultRuleSetHTTPClient()
	}
	return &RuleSetStore{
		cacheDir: cacheDir,
		client:   client,
		items:    make(map[string]*ruleSetItem),
	}
}

// SetHTTPClient replaces the HTTP client used to fetch remote rule-sets.
func (s *RuleSetStore) SetHTTPClient(client *http.Client) {
	if client == nil {
		client = defaultRuleSetHTTPClient()
	}
	s.mu.Lock()
	s.client = client
	s.mu.Unlock()
}

func (s *RuleSetStore) cachePath(rawURL string) string {
	sum := sha256.Sum256([]byte(rawURL))
	return filepath.Join(s.cacheDir, hex.EncodeToString(sum[:])[:32]+".json")
}

func (s *RuleSetStore) readDiskCache(rawURL string) (ruleSetDiskEntry, bool) {
	if s.cacheDir == "" {
		return ruleSetDiskEntry{}, false
	}
	data, err := os.ReadFile(s.cachePath(rawURL))
	if err != nil {
		return ruleSetDiskEntry{}, false
	}
	var entry ruleSetDiskEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return ruleSetDiskEntry{}, false
	}
	if entry.URL != "" && entry.URL != rawURL {
		return ruleSetDiskEntry{}, false
	}
	return entry, true
}

func (s *RuleSetStore) writeDiskCache(entry ruleSetDiskEntry) error {
	if s.cacheDir == "" {
		return nil
	}
	if err := os.MkdirAll(s.cacheDir, 0o700); err != nil {
		return fmt.Errorf("mkdir ruleset cache dir: %w", err)
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("marshal ruleset cache: %w", err)
	}
	target := s.cachePath(entry.URL)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp ruleset cache: %w", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace ruleset cache: %w", err)
	}
	return nil
}

// LoadFromDisk loads cached rule-sets from disk for URLs not yet present in memory.
func (s *RuleSetStore) LoadFromDisk(urls []string) {
	seen := make(map[string]struct{}, len(urls))
	for _, raw := range urls {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}

		s.mu.RLock()
		it := s.items[u]
		alreadyLoaded := it != nil && it.ruleSet != nil
		s.mu.RUnlock()
		if alreadyLoaded {
			continue
		}

		disk, ok := s.readDiskCache(u)
		if !ok {
			continue
		}
		rs, _ := ParseRuleSet(disk.Body)
		var updatedAt time.Time
		if disk.UpdatedAt != "" {
			updatedAt, _ = time.Parse(time.RFC3339, disk.UpdatedAt)
		}

		s.mu.Lock()
		cur := s.items[u]
		if cur == nil {
			s.items[u] = &ruleSetItem{
				ruleSet:      rs,
				etag:         disk.ETag,
				lastModified: disk.LastModified,
				updatedAt:    updatedAt,
				fromCache:    true,
			}
		} else if cur.ruleSet == nil {
			cur.ruleSet = rs
			cur.etag = disk.ETag
			cur.lastModified = disk.LastModified
			cur.updatedAt = updatedAt
			cur.fromCache = true
		}
		s.mu.Unlock()
	}
}

// Snapshot returns a shallow copy mapping URL -> compiled *RuleSet.
func (s *RuleSetStore) Snapshot() map[string]*RuleSet {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]*RuleSet, len(s.items))
	for u, it := range s.items {
		if it != nil && it.ruleSet != nil {
			out[u] = it.ruleSet
		}
	}
	return out
}

// Statuses returns status snapshots for the requested URLs.
func (s *RuleSetStore) Statuses(urls []string) map[string]RuleSetStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]RuleSetStatus, len(urls))
	for _, raw := range urls {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		st := RuleSetStatus{URL: u}
		if it := s.items[u]; it != nil {
			if it.ruleSet != nil {
				st.RuleCount = it.ruleSet.RuleCount
				st.SkippedCount = it.ruleSet.SkippedCount
			}
			if !it.updatedAt.IsZero() {
				st.UpdatedAt = it.updatedAt.Format(time.RFC3339)
			}
			st.Updating = it.updating
			st.LastError = it.lastError
			st.FromCache = it.fromCache
		}
		out[u] = st
	}
	return out
}

// NeedsRefresh returns deduplicated URLs that are missing in memory or older than maxAge.
func (s *RuleSetStore) NeedsRefresh(urls []string, maxAge time.Duration) []string {
	now := time.Now()
	seen := make(map[string]struct{}, len(urls))
	var need []string
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, raw := range urls {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		it := s.items[u]
		if it == nil || it.ruleSet == nil || it.updatedAt.IsZero() || (maxAge > 0 && now.Sub(it.updatedAt) >= maxAge) {
			need = append(need, u)
		}
	}
	return need
}

// Refresh downloads and compiles the given URLs concurrently (up to maxFetchConcurrency).
// On error, any previously loaded RuleSet for that URL is retained.
func (s *RuleSetStore) Refresh(ctx context.Context, urls []string, force bool) map[string]error {
	seen := make(map[string]struct{}, len(urls))
	var dedup []string
	errs := make(map[string]error)
	for _, raw := range urls {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		if _, err := ValidateRuleSetURL(u); err != nil {
			errs[u] = err
			s.setError(u, err)
			continue
		}
		dedup = append(dedup, u)
	}
	if len(dedup) == 0 {
		return errs
	}

	var (
		errMu sync.Mutex
		wg    sync.WaitGroup
		sem   = make(chan struct{}, maxFetchConcurrency)
	)
	for _, u := range dedup {
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				errMu.Lock()
				errs[target] = ctx.Err()
				errMu.Unlock()
				return
			}
			if err := s.fetchOne(ctx, target, force); err != nil {
				errMu.Lock()
				errs[target] = err
				errMu.Unlock()
			}
		}(u)
	}
	wg.Wait()
	return errs
}

func (s *RuleSetStore) setError(rawURL string, err error) {
	s.mu.Lock()
	it := s.items[rawURL]
	if it == nil {
		it = &ruleSetItem{}
		s.items[rawURL] = it
	}
	it.updating = false
	it.lastError = err.Error()
	s.mu.Unlock()
}

func (s *RuleSetStore) fetchOne(ctx context.Context, rawURL string, force bool) error {
	s.mu.Lock()
	it := s.items[rawURL]
	if it == nil {
		it = &ruleSetItem{}
		s.items[rawURL] = it
	}
	it.updating = true
	oldETag := it.etag
	oldLastMod := it.lastModified
	hasRS := it.ruleSet != nil
	client := s.client
	s.mu.Unlock()

	fail := func(err error) error {
		s.mu.Lock()
		if cur := s.items[rawURL]; cur != nil {
			cur.updating = false
			cur.lastError = err.Error()
		}
		s.mu.Unlock()
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fail(fmt.Errorf("build request: %w", err))
	}
	req.Header.Set("User-Agent", "Vane-RuleSet/1.0")
	if !force && hasRS {
		if oldETag != "" {
			req.Header.Set("If-None-Match", oldETag)
		}
		if oldLastMod != "" {
			req.Header.Set("If-Modified-Since", oldLastMod)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified && hasRS {
		now := time.Now().UTC()
		if disk, ok := s.readDiskCache(rawURL); ok {
			disk.UpdatedAt = now.Format(time.RFC3339)
			if et := resp.Header.Get("ETag"); et != "" {
				disk.ETag = et
			}
			if lm := resp.Header.Get("Last-Modified"); lm != "" {
				disk.LastModified = lm
			}
			_ = s.writeDiskCache(disk)
		}
		s.mu.Lock()
		if cur := s.items[rawURL]; cur != nil {
			cur.updating = false
			cur.lastError = ""
			cur.fromCache = false
			cur.updatedAt = now
			if et := resp.Header.Get("ETag"); et != "" {
				cur.etag = et
			}
			if lm := resp.Header.Get("Last-Modified"); lm != "" {
				cur.lastModified = lm
			}
		}
		s.mu.Unlock()
		return nil
	}

	if resp.StatusCode != http.StatusOK {
		return fail(fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode)))
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRuleSetBytes+1))
	if err != nil {
		return fail(fmt.Errorf("read response: %w", err))
	}
	if len(data) > maxRuleSetBytes {
		return fail(fmt.Errorf("rule-set exceeds maximum size of %d bytes", maxRuleSetBytes))
	}

	body := string(data)
	rs, _ := ParseRuleSet(body)
	now := time.Now().UTC()
	etag := resp.Header.Get("ETag")
	lastMod := resp.Header.Get("Last-Modified")

	diskErr := s.writeDiskCache(ruleSetDiskEntry{
		URL:          rawURL,
		ETag:         etag,
		LastModified: lastMod,
		UpdatedAt:    now.Format(time.RFC3339),
		Body:         body,
	})

	s.mu.Lock()
	cur := s.items[rawURL]
	if cur == nil {
		cur = &ruleSetItem{}
		s.items[rawURL] = cur
	}
	cur.ruleSet = rs
	cur.etag = etag
	cur.lastModified = lastMod
	cur.updatedAt = now
	cur.updating = false
	cur.fromCache = false
	if diskErr != nil {
		cur.lastError = diskErr.Error()
	} else {
		cur.lastError = ""
	}
	s.mu.Unlock()

	return nil
}
