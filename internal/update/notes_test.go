package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestListReleasesBetweenBackAndShowNotes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"tag_name":"v1.3.0","body":"## Features\n- Three","html_url":"https://example.com/1.3.0"},
			{"tag_name":"v1.2.0","body":"## Bug Fixes\n- Two","html_url":"https://example.com/1.2.0"},
			{"tag_name":"v1.1.0","body":"## Features\n- One","html_url":"https://example.com/1.1.0"},
			{"tag_name":"v1.4.0-rc.1","body":"rc","prerelease":true},
			{"tag_name":"v1.5.0","body":"draft","draft":true}
		]`))
	}))
	defer srv.Close()

	origAPI := githubAPI
	githubAPI = srv.URL
	t.Cleanup(func() { githubAPI = origAPI })

	list, err := ListReleases(context.Background(), "Vane-Test", 10)
	if err != nil {
		t.Fatalf("ListReleases: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("expected 3 non-draft/non-prerelease notes, got %d", len(list))
	}
	if list[0].Version != "1.3.0" || list[2].Version != "1.1.0" {
		t.Fatalf("unexpected ordering: %+v", list)
	}

	between := Between(list, "1.1.0", "1.3.0")
	if len(between) != 2 || between[0].Version != "1.3.0" || between[1].Version != "1.2.0" {
		t.Fatalf("unexpected Between(1.1.0, 1.3.0): %+v", between)
	}
	onlyCurrent := Between(list, "", "1.2.0")
	if len(onlyCurrent) != 1 || onlyCurrent[0].Version != "1.2.0" {
		t.Fatalf("unexpected Between('', 1.2.0): %+v", onlyCurrent)
	}

	back := Back(list, "1.3.0", 1)
	if len(back) != 2 || back[0].Version != "1.3.0" || back[1].Version != "1.2.0" {
		t.Fatalf("unexpected Back(1.3.0, 1): %+v", back)
	}

	if after, show := ShowNotes("", "1.3.0", false); show || after != "" {
		t.Fatalf("fresh install should not show notes, got after=%q show=%v", after, show)
	}
	if after, show := ShowNotes("", "1.3.0", true); !show || after != "" {
		t.Fatalf("upgrade from pre-tracking install should show current notes, got after=%q show=%v", after, show)
	}
	if after, show := ShowNotes("1.1.0", "1.3.0", true); !show || after != "1.1.0" {
		t.Fatalf("upgrade 1.1.0->1.3.0 should show after=1.1.0, got after=%q show=%v", after, show)
	}
	if _, show := ShowNotes("1.3.0", "1.3.0", true); show {
		t.Fatalf("same version should not show notes")
	}
}

func TestAliveCurrentProcess(t *testing.T) {
	if !Alive(os.Getpid()) {
		t.Fatalf("expected current process Alive == true")
	}
	if Alive(-1) {
		t.Fatalf("expected negative pid Alive == false")
	}
}

func extractRepoChangelogSection(changelog, version string) string {
	lines := strings.Split(strings.ReplaceAll(changelog, "\r\n", "\n"), "\n")
	want := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(version), "v"), "V")
	inSection := false
	var collected []string
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "# ") {
			rest := strings.TrimSpace(strings.TrimPrefix(trim, "# "))
			tok := rest
			if idx := strings.IndexAny(tok, " \t("); idx >= 0 {
				tok = tok[:idx]
			}
			tok = strings.Trim(tok, "[]")
			tok = strings.TrimPrefix(strings.TrimPrefix(tok, "v"), "V")
			if parseSemver(tok) != nil {
				if inSection {
					break
				}
				if tok == want {
					inSection = true
				}
				continue
			}
		}
		if inSection {
			collected = append(collected, line)
		}
	}
	return strings.TrimSpace(strings.Join(collected, "\n"))
}

func TestRepoVersionAndChangelogConsistency(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", ".."))
	readFile := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}

	mainSrc := readFile("main.go")
	makefileSrc := readFile("Makefile")
	plistSrc := readFile(filepath.Join("build", "darwin", "Info.plist"))
	appJSSrc := readFile(filepath.Join("internal", "gui", "assets", "app.js"))
	changelogSrc := readFile("CHANGELOG.md")

	extract := func(name, src, pattern string) string {
		t.Helper()
		m := regexp.MustCompile(pattern).FindStringSubmatch(src)
		if len(m) < 2 {
			t.Fatalf("%s: failed to match version pattern %q", name, pattern)
		}
		return strings.TrimSpace(m[1])
	}

	mainVer := extract("main.go", mainSrc, `(?m)^var\s+version\s*=\s*"([^"]+)"`)
	makeVer := extract("Makefile", makefileSrc, `(?m)^VERSION\s*\?=\s*(\S+)`)
	plistVer := extract("Info.plist", plistSrc, `<key>CFBundleShortVersionString</key>\s*<string>([^<]+)</string>`)
	appJSVer := extract("app.js", appJSSrc, `meta:\s*\{\s*version:\s*'([^']+)'`)

	if mainVer != makeVer || mainVer != plistVer || mainVer != appJSVer {
		t.Fatalf("version mismatch across repo files: main.go=%q Makefile=%q Info.plist=%q app.js=%q",
			mainVer, makeVer, plistVer, appJSVer)
	}

	if !Released(mainVer) {
		return
	}

	sec := extractRepoChangelogSection(changelogSrc, mainVer)
	if sec == "" {
		t.Fatalf("CHANGELOG.md is missing '# v%s' release notes section", mainVer)
	}
	if !strings.Contains(sec, "## ") {
		t.Fatalf("CHANGELOG.md v%s section must include at least one '## <类别>' heading", mainVer)
	}
	if !strings.Contains(sec, "\n- ") && !strings.HasPrefix(sec, "- ") {
		t.Fatalf("CHANGELOG.md v%s section must include bulleted user-facing release notes", mainVer)
	}
	if strings.HasPrefix(sec, "**Full Changelog**:") {
		t.Fatalf("CHANGELOG.md v%s section must not be a bare Full Changelog compare link", mainVer)
	}
}

func TestReleaseNotesScriptExtractionAndFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh release-notes script runs on Unix CI/dev environments")
	}
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skipf("sh not found: %v", err)
	}

	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs root: %v", err)
	}
	script := filepath.Join(root, "scripts", "release-notes.sh")

	// 1. Extract real v1.2.0 and 1.1.0 sections from repository CHANGELOG.md.
	for _, tag := range []string{"v1.2.0", "1.1.0", "v1.0.0"} {
		out, err := exec.Command(shPath, script, tag).CombinedOutput()
		if err != nil {
			t.Fatalf("release-notes.sh %s failed: %v\n%s", tag, err, out)
		}
		got := strings.TrimSpace(string(out))
		if !strings.HasPrefix(got, "## ") || !strings.Contains(got, "### ") || !strings.Contains(got, "\n- ") {
			t.Fatalf("release-notes.sh %s output missing structured ## / ### / - blocks:\n%s", tag, got)
		}
		if strings.Contains(got, "# v1.") {
			t.Fatalf("release-notes.sh %s leaked another version heading:\n%s", tag, got)
		}
	}

	// 2. Exact version matching (no 1.2.0 vs 1.20.0 / 1.2.0-rc.1 collision) & ## heading normalization.
	tmpDir := t.TempDir()
	customCL := filepath.Join(tmpDir, "CHANGELOG.md")
	sample := strings.Join([]string{
		"# Changelog",
		"",
		"## [v1.20.0] - 2026-12-30",
		"### 新功能",
		"#### 路由",
		"- wrong twenty",
		"",
		"## v1.2.0-rc.1 (2026-12-25)",
		"### 新功能",
		"- wrong rc",
		"",
		"## [1.2.0] - 2026-12-26",
		"### 新功能",
		"#### 界面",
		"- shifted heading ok",
		"",
		"## v1.1.0",
		"### 错误修复",
		"- older",
	}, "\n")
	if err := os.WriteFile(customCL, []byte(sample), 0o600); err != nil {
		t.Fatalf("write sample changelog: %v", err)
	}

	out, err := exec.Command(shPath, script, "v1.2.0", customCL).CombinedOutput()
	if err != nil {
		t.Fatalf("custom changelog extract: %v\n%s", err, out)
	}
	got := strings.TrimSpace(string(out))
	if !strings.HasPrefix(got, "## 新功能") || !strings.Contains(got, "### 界面") || !strings.Contains(got, "- shifted heading ok") {
		t.Fatalf("expected shifted ## / ### headings, got:\n%s", got)
	}
	if strings.Contains(got, "wrong") || strings.Contains(got, "older") {
		t.Fatalf("unexpected version leak in:\n%s", got)
	}

	// 3. Fallback to git history when version is absent from CHANGELOG.md.
	// Use an isolated temporary git repository so this test works even in shallow CI clones (--depth=1).
	if gitPath, gerr := exec.LookPath("git"); gerr == nil {
		repoDir := filepath.Join(tmpDir, "repo")
		if err := os.MkdirAll(repoDir, 0o755); err != nil {
			t.Fatalf("mkdir temp repo: %v", err)
		}
		runGit := func(args ...string) {
			t.Helper()
			cmd := exec.Command(gitPath, args...)
			cmd.Dir = repoDir
			cmd.Env = append(os.Environ(),
				"GIT_AUTHOR_NAME=Vane Test",
				"GIT_AUTHOR_EMAIL=test@example.com",
				"GIT_COMMITTER_NAME=Vane Test",
				"GIT_COMMITTER_EMAIL=test@example.com",
				"GIT_CONFIG_NOSYSTEM=1",
				"GIT_CONFIG_GLOBAL=/dev/null",
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v failed: %v\n%s", args, err, out)
			}
		}
		runGit("init")
		runGit("commit", "--allow-empty", "-m", "feat(tunnel): initial release")
		runGit("tag", "v1.1.0")
		runGit("commit", "--allow-empty", "-m", "feat(gui): add account masking toggle")
		runGit("commit", "--allow-empty", "-m", "fix(gui): fix dark switch contrast")
		runGit("commit", "--allow-empty", "-m", "chore(release): bump version to 1.2.0")
		runGit("tag", "v1.2.0")

		emptyCL := filepath.Join(tmpDir, "EMPTY.md")
		if err := os.WriteFile(emptyCL, []byte("# v0.0.1\n## 新功能\n- old\n"), 0o600); err != nil {
			t.Fatalf("write empty changelog: %v", err)
		}
		fbCmd := exec.Command(shPath, script, "v1.2.0", emptyCL)
		fbCmd.Env = append(os.Environ(), "RELEASE_NOTES_REPO_ROOT="+repoDir)
		fbOut, err := fbCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git fallback failed: %v\n%s", err, fbOut)
		}
		fb := strings.TrimSpace(string(fbOut))
		for _, want := range []string{"## 新功能", "### 界面", "- add account masking toggle", "## 错误修复", "- fix dark switch contrast"} {
			if !strings.Contains(fb, want) {
				t.Fatalf("git fallback missing %q in:\n%s", want, fb)
			}
		}
		for _, forbidden := range []string{"bump version", "initial release"} {
			if strings.Contains(fb, forbidden) {
				t.Fatalf("git fallback should not contain %q in:\n%s", forbidden, fb)
			}
		}
	}
}
