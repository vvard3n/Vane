package gui

import (
	"os"
	"strings"
	"testing"

	"vane/internal/config"
)

func TestLightStep(t *testing.T) {
	type look struct{ on, shown, release bool }
	for name, looks := range map[string][]look{
		"closed":         {{true, false, false}, {true, false, true}},
		"off":            {{false, false, false}, {false, false, false}, {false, false, false}},
		"shown":          {{true, true, false}, {true, true, false}, {true, true, false}},
		"shown between":  {{true, false, false}, {true, true, false}, {true, false, false}, {true, false, true}},
		"turned off":     {{true, false, false}, {false, false, false}, {true, false, false}, {true, false, true}},
		"again after it": {{true, false, false}, {true, false, true}, {true, false, false}, {true, false, true}},
	} {
		ticks := 0
		for i, l := range looks {
			var release bool
			ticks, release = lightStep(l.on, l.shown, ticks)
			if release != l.release {
				t.Fatalf("%s: look %d released=%v, want %v", name, i, release, l.release)
			}
			if release {
				ticks = 0
			}
		}
	}
}

func TestPanelOnFirstOpen(t *testing.T) {
	for goos, want := range map[string]bool{
		"darwin":  true,
		"windows": true,
		"linux":   false,
	} {
		if got := panelOnFirstOpen(goos); got != want {
			t.Errorf("panelOnFirstOpen(%q) = %v, want %v", goos, got, want)
		}
	}
}

func TestMainOnFirstOpen(t *testing.T) {
	for _, tc := range []struct {
		goos     string
		showMain bool
		want     bool
	}{
		{"darwin", false, true},
		{"darwin", true, false},
		{"windows", false, false},
		{"linux", false, false},
	} {
		if got := mainOnFirstOpen(tc.goos, tc.showMain); got != tc.want {
			t.Errorf("mainOnFirstOpen(%q, %v) = %v, want %v", tc.goos, tc.showMain, got, tc.want)
		}
	}
}

func TestPendingMainCoalescesReentrantOpens(t *testing.T) {
	var p pendingMain
	if !p.begin("") {
		t.Fatal("first begin rejected")
	}
	if p.begin("settings") {
		t.Fatal("re-entrant begin should be coalesced")
	}
	if p.begin("") {
		t.Fatal("empty re-entrant begin should be coalesced")
	}
	if got := p.finish(); got != "settings" {
		t.Fatalf("finish() = %q, want %q", got, "settings")
	}
	if !p.begin("rules") {
		t.Fatal("begin after finish rejected")
	}
	p.cancel()
	if !p.begin("") {
		t.Fatal("begin after cancel rejected")
	}
	if got := p.finish(); got != "" {
		t.Fatalf("finish after cancel = %q, want empty", got)
	}
}

func TestMainClosingHidesOnlyCurrentMain(t *testing.T) {
	called := false
	if mainClosingHides(true, func() bool { called = true; return true }) {
		t.Fatal("gone window should not be hidden")
	}
	if called {
		t.Fatal("isMain should not be called when gone is true")
	}
	if mainClosingHides(false, func() bool { return false }) {
		t.Fatal("superseded window should not be hidden")
	}
	if !mainClosingHides(false, func() bool { return true }) {
		t.Fatal("current main window should be hidden")
	}
}

func TestMainWindowURL(t *testing.T) {
	if got := mainWindowURL(""); got != "/?mode=window" {
		t.Fatalf("mainWindowURL(\"\") = %q", got)
	}
	if got := mainWindowURL("settings"); got != "/?mode=window&view=settings" {
		t.Fatalf("mainWindowURL(\"settings\") = %q", got)
	}
	if got := mainWindowURL("a&b=c"); got != "/?mode=window&view=a%26b%3Dc" {
		t.Fatalf("mainWindowURL(\"a&b=c\") = %q", got)
	}
}

func TestShouldShowInDockFor(t *testing.T) {
	cases := []struct {
		goos       string
		pref       string
		mainOpen   bool
		fullscreen bool
		want       bool
	}{
		{"linux", config.DockAlways, true, true, false},
		{"windows", config.DockAlways, true, true, false},
		{"darwin", config.DockAlways, false, false, true},
		{"darwin", config.DockNever, true, false, false},
		{"darwin", config.DockNever, false, true, true},
		{"darwin", config.DockWhenOpen, false, false, false},
		{"darwin", config.DockWhenOpen, true, false, true},
		{"darwin", config.DockWhenOpen, false, true, true},
	}
	for _, tc := range cases {
		if got := shouldShowInDockFor(tc.goos, tc.pref, tc.mainOpen, tc.fullscreen); got != tc.want {
			t.Errorf("shouldShowInDockFor(%q, %q, %v, %v) = %v, want %v",
				tc.goos, tc.pref, tc.mainOpen, tc.fullscreen, got, tc.want)
		}
	}
}

func TestLightweightGuardsWired(t *testing.T) {
	data, err := os.ReadFile("lightweight.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	for _, want := range []string{
		"mainClosingHides(h.gone.Load() == w,",
		"dropWebView(w)",
		"if h.makingPanel {",
		"if !h.mainMake.begin(view) {",
		"h.tray.AttachWindow(nil)",
		"windowsLoadTimeout",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("lightweight.go missing guard %q", want)
		}
	}
}

func TestShouldShowMainOnStart(t *testing.T) {
	b := func(v bool) *bool { return &v }
	cases := []struct {
		startInTray bool
		sub         string
		showPref    *bool
		want        bool
	}{
		{false, "", nil, true},
		{false, "", b(true), true},
		{false, "", b(false), false},
		{true, "", b(true), false},
		{false, "tray", b(true), false},
		{true, "tray", b(false), false},
	}
	for _, tc := range cases {
		cfg := config.Config{ShowWindowOnStart: tc.showPref}
		if got := shouldShowMainOnStart(tc.startInTray, tc.sub, cfg); got != tc.want {
			t.Errorf("shouldShowMainOnStart(%v, %q, %v) = %v, want %v", tc.startInTray, tc.sub, tc.showPref, got, tc.want)
		}
	}
}
