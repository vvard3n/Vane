package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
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
