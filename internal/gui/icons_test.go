package gui

import (
	"bytes"
	"image/png"
	"testing"

	"vane/internal/config"
)

func TestRoutingModeBadge(t *testing.T) {
	cases := []struct {
		mode string
		want string
	}{
		{config.RoutingModeVPNOnly, "E"},
		{config.RoutingModeSplitRules, "R"},
		{config.RoutingModeGlobal, "G"},
		{"", "E"},
		{"unknown", "E"},
	}
	for _, tc := range cases {
		if got := routingModeBadge(tc.mode); got != tc.want {
			t.Errorf("routingModeBadge(%q) = %q, want %q", tc.mode, got, tc.want)
		}
	}
}

func TestRoutingModeLabel(t *testing.T) {
	cases := []struct {
		mode string
		lang string
		want string
	}{
		{config.RoutingModeVPNOnly, config.LangZH, "外部分流 (E)"},
		{config.RoutingModeSplitRules, config.LangZH, "内置规则 (R)"},
		{config.RoutingModeGlobal, config.LangZH, "全局接管 (G)"},
		{config.RoutingModeVPNOnly, config.LangEN, "External Router (E)"},
		{config.RoutingModeSplitRules, config.LangEN, "Split Rules (R)"},
		{config.RoutingModeGlobal, config.LangEN, "Global (G)"},
	}
	for _, tc := range cases {
		if got := routingModeLabel(tc.mode, tc.lang); got != tc.want {
			t.Errorf("routingModeLabel(%q, %q) = %q, want %q", tc.mode, tc.lang, got, tc.want)
		}
	}
}

func TestShouldShowTrayRate(t *testing.T) {
	cases := []struct {
		mode  string
		state string
		want  bool
	}{
		{config.TrayRateOff, "connected", false},
		{config.TrayRateOff, "disconnected", false},
		{config.TrayRateConnected, "connected", true},
		{config.TrayRateConnected, "connecting", false},
		{config.TrayRateConnected, "disconnected", false},
		{config.TrayRateAlways, "disconnected", true},
		{config.TrayRateAlways, "connected", true},
		{"", "connected", true},
		{"", "disconnected", false},
	}
	for _, tc := range cases {
		if got := shouldShowTrayRate(tc.mode, tc.state); got != tc.want {
			t.Errorf("shouldShowTrayRate(%q, %q) = %v, want %v", tc.mode, tc.state, got, tc.want)
		}
	}
}

func TestFormatTrayRate(t *testing.T) {
	cases := []struct {
		bps  float64
		want string
	}{
		{0, "0 KB/s"},
		{-10, "0 KB/s"},
		{512, "1 KB/s"},
		{1024, "1 KB/s"},
		{47 * 1024, "47 KB/s"},
		{1023.9 * 1024, "1.0 MB/s"},
		{2.5 * 1024 * 1024, "2.5 MB/s"},
		{128 * 1024 * 1024, "128 MB/s"},
		{1.5 * 1024 * 1024 * 1024, "1.5 GB/s"},
	}
	for _, tc := range cases {
		if got := formatTrayRate(tc.bps); got != tc.want {
			t.Errorf("formatTrayRate(%v) = %q, want %q", tc.bps, got, tc.want)
		}
	}
}

func TestTrayIconPNGValid(t *testing.T) {
	for _, st := range []string{"disconnected", "connecting", "connected", "error"} {
		for _, badge := range []string{"", "E", "R", "G"} {
			for _, tpl := range []bool{true, false} {
				data := trayIconPNG(st, badge, tpl)
				decoded, err := png.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatalf("trayIconPNG(%q, %q, %v) invalid PNG: %v", st, badge, tpl, err)
				}
				b := decoded.Bounds()
				if b.Dx() != 44 || b.Dy() != 44 {
					t.Fatalf("trayIconPNG(%q, %q, %v) size = %dx%d, want 44x44", st, badge, tpl, b.Dx(), b.Dy())
				}
				// Ensure the image contains visible pixels.
				nonZero := false
				for y := b.Min.Y; y < b.Max.Y && !nonZero; y++ {
					for x := b.Min.X; x < b.Max.X; x++ {
						if _, _, _, a := decoded.At(x, y).RGBA(); a > 0 {
							nonZero = true
							break
						}
					}
				}
				if !nonZero {
					t.Fatalf("trayIconPNG(%q, %q, %v) produced fully transparent image", st, badge, tpl)
				}
			}
		}
	}
}
