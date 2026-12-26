package gui

import (
	"net/url"
	"os"
	"strings"
	"time"

	"vane/internal/config"
)

// Lightweight mode releases a hidden window's WebView after it stays closed
// for a while and recreates the window on demand. The tunnel and local proxy
// always keep running.
var lightEvery = 30 * time.Second

const (
	lightTicks         = 2
	windowsLoadTimeout = 4 * time.Second
)

// lightStep advances the idle tick counter for a single window.
// When lightweight mode is off or the window is still up, the counter resets.
func lightStep(on, shown bool, ticks int) (int, bool) {
	if !on || shown {
		return 0, false
	}
	ticks++
	return ticks, ticks >= lightTicks
}

// panelOnFirstOpen reports whether the tray panel is created lazily on first
// click rather than at startup, avoiding an idle renderer process (~60–80 MB)
// for users who never open it.
func panelOnFirstOpen(goos string) bool {
	return goos == "darwin" || goos == "windows" || goos == "linux"
}

// mainOnFirstOpen reports whether the main window is created lazily when
// starting without showing the main window (e.g. tray-only startup).
func mainOnFirstOpen(goos string, showMain bool) bool {
	return (goos == "darwin" || goos == "windows" || goos == "linux") && !showMain
}

// mainClosingHides reports whether a main window's WindowClosing hook should
// cancel the close and hide it instead of letting Wails destroy it.
func mainClosingHides(gone bool, isMain func() bool) bool {
	if gone {
		return false
	}
	return isMain()
}

// pendingMain merges re-entrant openMain calls that arrive while makeMain is
// still running (e.g. inside WebView2's nested Win32 message pump on Windows).
type pendingMain struct {
	making bool
	view   string
}

func (p *pendingMain) begin(view string) bool {
	if p.making {
		if view != "" {
			p.view = view
		}
		return false
	}
	p.making = true
	p.view = ""
	return true
}

func (p *pendingMain) finish() string {
	view := p.view
	*p = pendingMain{}
	return view
}

func (p *pendingMain) cancel() { *p = pendingMain{} }

func mainWindowURL(view string) string {
	if view == "" {
		return "/?mode=window"
	}
	return "/?mode=window&view=" + url.QueryEscape(view)
}

func shouldShowInDockFor(goos, dockPref string, mainOpen, fullscreen bool) bool {
	if goos != "darwin" {
		return false
	}
	if fullscreen {
		return true
	}
	switch dockPref {
	case config.DockAlways:
		return true
	case config.DockNever:
		return false
	default:
		return mainOpen
	}
}

func shouldShowMainOnStart(startInTray bool, sub string, cfg config.Config) bool {
	return !startInTray && sub != "tray" && cfg.IsShowWindowOnStart()
}

func effectiveLang(pref string) string {
	return effectiveLangWith(pref, os.Getenv, detectSystemLocale)
}

func effectiveLangWith(pref string, getenv func(string) string, sysLocale func() string) string {
	switch pref {
	case config.LangZH:
		return config.LangZH
	case config.LangEN:
		return config.LangEN
	default:
		if getenv != nil {
			for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
				v := strings.ToLower(strings.TrimSpace(getenv(k)))
				if strings.HasPrefix(v, "zh") {
					return config.LangZH
				}
				if v != "" {
					return config.LangEN
				}
			}
		}
		if sysLocale != nil {
			v := strings.ToLower(strings.TrimSpace(sysLocale()))
			if strings.HasPrefix(v, "zh") {
				return config.LangZH
			}
			if v != "" {
				return config.LangEN
			}
		}
		return config.LangZH
	}
}
