package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// Note describes the release notes of a single published version.
type Note struct {
	Version string `json:"version"`
	Tag     string `json:"tag,omitempty"`
	Notes   string `json:"notes"`
	URL     string `json:"url,omitempty"`
	Pending bool   `json:"pending,omitempty"`
}

// BackCounts are the supported historical release note window sizes in Settings.
var BackCounts = []int{10, 20, 50, 100}

// ReleasePage returns the GitHub release page URL for a given version string.
func ReleasePage(version string) string {
	v := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(version), "v"), "V")
	if v == "" {
		return ReleasesURL()
	}
	return fmt.Sprintf("%s/%s/releases/tag/v%s", strings.TrimRight(githubWeb, "/"), Repo, url.PathEscape(v))
}

// ListReleases fetches up to limit recent published releases from GitHub Releases API,
// ordered newest-first by semver. Drafts and non-semver tags are skipped.
func ListReleases(ctx context.Context, userAgent string, limit int) ([]Note, error) {
	if userAgent == "" {
		userAgent = "Vane"
	}
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	apiURL := fmt.Sprintf("%s/repos/%s/releases?per_page=%d", strings.TrimRight(githubAPI, "/"), Repo, limit)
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

	var gh []struct {
		TagName    string `json:"tag_name"`
		Body       string `json:"body"`
		HTMLURL    string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAPIBytes)).Decode(&gh); err != nil {
		return nil, fmt.Errorf("decode releases list: %w", err)
	}

	out := make([]Note, 0, len(gh))
	for _, r := range gh {
		if r.Draft || r.Prerelease {
			continue
		}
		tag := strings.TrimSpace(r.TagName)
		ver := strings.TrimPrefix(strings.TrimPrefix(tag, "v"), "V")
		if parseSemver(ver) == nil {
			continue
		}
		u := strings.TrimSpace(r.HTMLURL)
		if u == "" {
			u = ReleasePage(ver)
		}
		out = append(out, Note{
			Version: ver,
			Tag:     tag,
			Notes:   strings.TrimSpace(r.Body),
			URL:     u,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return Newer(out[i].Version, out[j].Version)
	})
	return out, nil
}

// Between returns the releases in list with after < version <= upto, ordered newest-first.
// When after is empty, only the upto version itself is returned (if present).
func Between(list []Note, after, upto string) []Note {
	uptoNorm := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(upto), "v"), "V")
	afterNorm := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(after), "v"), "V")
	if parseSemver(uptoNorm) == nil {
		return nil
	}
	var out []Note
	for _, n := range list {
		if Newer(n.Version, uptoNorm) {
			continue
		}
		if afterNorm == "" {
			if n.Version == uptoNorm {
				out = append(out, n)
			}
			continue
		}
		if Newer(n.Version, afterNorm) {
			out = append(out, n)
		}
	}
	return out
}

// Back returns up to count+1 releases in list with version <= upto, ordered newest-first.
func Back(list []Note, upto string, count int) []Note {
	uptoNorm := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(upto), "v"), "V")
	if parseSemver(uptoNorm) == nil || count <= 0 {
		return nil
	}
	var out []Note
	for _, n := range list {
		if Newer(n.Version, uptoNorm) {
			continue
		}
		out = append(out, n)
		if len(out) >= count+1 {
			break
		}
	}
	return out
}

// ShowNotes determines the lower-bound version (after) and whether a what's-new
// dialog should be shown on startup when upgrading from last to current.
func ShowNotes(last, current string, usedBefore bool) (after string, show bool) {
	if !Released(current) {
		return "", false
	}
	curNorm := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(current), "v"), "V")
	lastNorm := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(last), "v"), "V")
	switch {
	case lastNorm == "":
		if usedBefore {
			return "", true
		}
		return "", false
	case !Released(lastNorm):
		return "", false
	case Newer(curNorm, lastNorm):
		return lastNorm, true
	default:
		return "", false
	}
}
