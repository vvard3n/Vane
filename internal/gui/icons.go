package gui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"

	"vane/internal/config"
)

var (
	iconCacheMu sync.Mutex
	trayCache   = map[string][]byte{}
	appIconOnce sync.Once
	appIconPNG  []byte
)

// trayIconPNG generates a crisp retina 44x44 PNG minimalist capsule-V glyph with an optional
// bottom-right mode badge ("E" / "R" / "G") for the system tray.
// When template is true (macOS fallback), pixels are pure black with alpha so macOS
// automatically tints it for light/dark menu bars. When template is false (Windows/Linux),
// it uses crisp semantic colors for tunnel status and a high-contrast white badge pill.
func trayIconPNG(state, badge string, template bool) []byte {
	key := state + ":" + badge
	if template {
		key += ":tpl"
	}
	iconCacheMu.Lock()
	if b, ok := trayCache[key]; ok {
		iconCacheMu.Unlock()
		return b
	}
	iconCacheMu.Unlock()

	const size = 44
	img := image.NewNRGBA(image.Rect(0, 0, size, size))

	var fg color.NRGBA
	if template {
		fg = color.NRGBA{R: 0, G: 0, B: 0, A: 255}
	} else {
		switch state {
		case "connected":
			fg = color.NRGBA{R: 0x18, G: 0x9a, B: 0x58, A: 255}
		case "connecting":
			fg = color.NRGBA{R: 0xd9, G: 0x77, B: 0x06, A: 255}
		case "error":
			fg = color.NRGBA{R: 0xc1, G: 0x32, B: 0x32, A: 255}
		default:
			fg = color.NRGBA{R: 0x4f, G: 0x46, B: 0xe5, A: 255}
		}
	}

	// Symmetric capsule V with shared bottom center, matching the App.icon silhouette.
	tlX, tlY := 10.6, 12.2
	trX, trY := 33.4, 12.2
	bX, bY := 22.0, 32.0
	capR := 4.1
	strokeW := 2.3
	if badge != "" {
		// Shift slightly up-left to leave room for the bottom-right mode badge.
		tlX, tlY = 9.0, 9.5
		trX, trY = 28.5, 9.5
		bX, bY = 18.75, 27.5
		capR = 3.5
		strokeW = 2.0
	}
	halfS := strokeW * 0.5

	// Badge geometry (bottom-right rounded pill).
	const (
		badgeCX = 32.5
		badgeCY = 32.5
		badgeHW = 9.0
		badgeHH = 9.0
		badgeCR = 4.5
	)
	badgeDark := color.NRGBA{R: 0x1c, G: 0x1c, B: 0x21, A: 255}
	badgeBorder := color.NRGBA{R: 0x1c, G: 0x1c, B: 0x21, A: 72}
	badgeWhite := color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 255}

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			px := float64(x) + 0.5
			py := float64(y) + 0.5

			dL := segDist(px, py, tlX, tlY, bX, bY) - capR
			dR := segDist(px, py, trX, trY, bX, bY) - capR
			dUnion := math.Min(dL, dR)

			alpha := 0.0
			switch state {
			case "connected":
				alpha = clamp01(0.5 - dUnion)
			case "connecting":
				fillL := clamp01(0.5 - dL)
				outlineR := clamp01(0.5 - (math.Abs(dR+halfS) - halfS))
				alpha = math.Max(fillL, outlineR)
			case "error":
				outline := clamp01(0.5 - (math.Abs(dUnion+halfS) - halfS))
				dotY := tlY + 2.0
				dot := clamp01(0.5 - (math.Hypot(px-bX, py-dotY) - 2.3))
				alpha = math.Max(outline, dot)
			default:
				alpha = clamp01(0.5 - (math.Abs(dUnion+halfS) - halfS))
			}

			outR, outG, outB, outA := float64(fg.R), float64(fg.G), float64(fg.B), alpha

			if badge != "" {
				bd := roundedBoxSDF(px-badgeCX, py-badgeCY, badgeHW, badgeHH, badgeCR)
				if template {
					// Clear a subtle transparent halo around the template badge.
					haloCov := clamp01(0.5 - (bd - 1.6))
					if haloCov > 0 {
						outA *= 1.0 - haloCov
					}
					badgeCov := clamp01(0.5 - bd)
					if badgeCov > 0 {
						glyphCov := clamp01(0.5 - badgeGlyphSDF(badge, px, py))
						eff := badgeCov * (1.0 - glyphCov)
						outR = 0
						outG = 0
						outB = 0
						outA = outA*(1.0-badgeCov) + eff
					}
				} else {
					// High-contrast white badge pill with subtle dark hairline and dark letter.
					badgeCov := clamp01(0.5 - bd)
					if badgeCov > 0 {
						borderCov := clamp01(0.5 - (math.Abs(bd+0.6) - 0.6))
						glyphCov := clamp01(0.5 - badgeGlyphSDF(badge, px, py))

						br := float64(badgeWhite.R)
						bg := float64(badgeWhite.G)
						bb := float64(badgeWhite.B)
						ba := 1.0

						// Subtle outer border tint.
						bTint := borderCov * float64(badgeBorder.A) / 255.0
						br = br*(1-bTint) + float64(badgeBorder.R)*bTint
						bg = bg*(1-bTint) + float64(badgeBorder.G)*bTint
						bb = bb*(1-bTint) + float64(badgeBorder.B)*bTint

						// Dark letter on top.
						br = br*(1-glyphCov) + float64(badgeDark.R)*glyphCov
						bg = bg*(1-glyphCov) + float64(badgeDark.G)*glyphCov
						bb = bb*(1-glyphCov) + float64(badgeDark.B)*glyphCov

						// Source-over onto the V glyph pixel.
						combA := badgeCov*ba + outA*(1.0-badgeCov*ba)
						if combA > 0 {
							outR = (br*badgeCov*ba + outR*outA*(1.0-badgeCov*ba)) / combA
							outG = (bg*badgeCov*ba + outG*outA*(1.0-badgeCov*ba)) / combA
							outB = (bb*badgeCov*ba + outB*outA*(1.0-badgeCov*ba)) / combA
						}
						outA = combA
					}
				}
			}

			if outA > 0.004 {
				img.SetNRGBA(x, y, color.NRGBA{
					R: uint8(math.Round(clamp255(outR))),
					G: uint8(math.Round(clamp255(outG))),
					B: uint8(math.Round(clamp255(outB))),
					A: uint8(math.Round(clamp01(outA) * 255.0)),
				})
			}
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	out := buf.Bytes()

	iconCacheMu.Lock()
	trayCache[key] = out
	iconCacheMu.Unlock()
	return out
}

// badgeGlyphSDF returns the signed distance (<=0 inside) for crisp vector letters E, R, or G
// centered inside the 44x44 tray icon badge pill at (32.5, 32.5).
func badgeGlyphSDF(badge string, px, py float64) float64 {
	const strokeR = 1.05
	switch badge {
	case "E":
		d := segDist(px, py, 29.0, 27.8, 29.0, 37.2)
		d = math.Min(d, segDist(px, py, 29.0, 27.8, 36.0, 27.8))
		d = math.Min(d, segDist(px, py, 29.0, 32.5, 34.8, 32.5))
		d = math.Min(d, segDist(px, py, 29.0, 37.2, 36.0, 37.2))
		return d - strokeR
	case "R":
		d := segDist(px, py, 28.8, 27.8, 28.8, 37.2)
		d = math.Min(d, segDist(px, py, 28.8, 27.8, 33.4, 27.8))
		d = math.Min(d, segDist(px, py, 28.8, 32.6, 33.4, 32.6))
		d = math.Min(d, arcDist(px, py, 33.4, 30.2, 2.4, -math.Pi/2, math.Pi/2))
		d = math.Min(d, segDist(px, py, 32.6, 32.6, 36.2, 37.2))
		return d - strokeR
	case "G":
		d := arcDist(px, py, 32.7, 32.5, 4.5, 0.02*math.Pi, 1.72*math.Pi)
		d = math.Min(d, segDist(px, py, 32.9, 32.6, 36.9, 32.6))
		d = math.Min(d, segDist(px, py, 36.9, 32.6, 36.9, 35.8))
		return d - strokeR
	default:
		return 100.0
	}
}

// arcDist returns the Euclidean distance from (px, py) to the circular arc centered at (cx, cy)
// with radius r spanning angle [startRad, endRad] (screen coords, y downward, CCW/positive sweep).
func arcDist(px, py, cx, cy, r, startRad, endRad float64) float64 {
	dx, dy := px-cx, py-cy
	ang := math.Atan2(dy, dx)
	// Normalize ang into [startRad, startRad + 2*pi).
	for ang < startRad {
		ang += 2 * math.Pi
	}
	for ang >= startRad+2*math.Pi {
		ang -= 2 * math.Pi
	}
	if ang <= endRad {
		return math.Abs(math.Hypot(dx, dy) - r)
	}
	sx, sy := cx+r*math.Cos(startRad), cy+r*math.Sin(startRad)
	ex, ey := cx+r*math.Cos(endRad), cy+r*math.Sin(endRad)
	return math.Min(math.Hypot(px-sx, py-sy), math.Hypot(px-ex, py-ey))
}

// fallbackAppIconPNG generates a 256x256 Vane app icon matching App.icon (white squircle +
// opaque overlapping indigo/cyan capsule V with shared bottom center) for Windows/Linux/fallback.
func fallbackAppIconPNG() []byte {
	appIconOnce.Do(func() {
		const size = 256
		img := image.NewNRGBA(image.Rect(0, 0, size, size))

		// Coordinates scaled 0.25x from the 1024x1024 App.icon SVGs.
		const (
			tlX, tlY = 69.71, 78.37
			trX, trY = 186.29, 78.37
			bX, bY   = 128.0, 177.5
			capR     = 19.0
		)

		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				px := float64(x) + 0.5
				py := float64(y) + 0.5

				// White rounded-square squircle backdrop
				bx := (px - 128.0) / 106.0
				by := (py - 128.0) / 106.0
				boxD := roundedBoxSDF(bx, by, 0.96, 0.96, 0.44)
				bgAlpha := clamp01(0.5 - boxD*106.0)
				if bgAlpha <= 0.004 {
					continue
				}

				// Soft cool-white vertical gradient matching App.icon fill
				bgT := clamp01((py - 26.0) / 204.0)
				r := lerp(255.0, 243.0, bgT)
				g := lerp(255.0, 245.0, bgT)
				b := lerp(255.0, 251.0, bgT)

				// Subtle hairline border
				borderA := clamp01(0.5-(math.Abs(boxD*106.0+0.6)-0.6)) * 0.08
				r = r*(1-borderA) + 180.0*borderA
				g = g*(1-borderA) + 190.0*borderA
				b = b*(1-borderA) + 210.0*borderA

				// Back capsule (left, indigo-violet) shadow & opaque fill
				dL := segDist(px, py, tlX, tlY, bX, bY) - capR
				dLShadow := segDist(px, py-4.0, tlX, tlY, bX, bY) - capR
				if dLShadow > -6.0 && dLShadow < 18.0 {
					sh := clamp01(1.0-math.Max(dLShadow, 0)/18.0) * 0.16
					r = r*(1-sh) + 0x48*sh
					g = g*(1-sh) + 0x40*sh
					b = b*(1-sh) + 0xe0*sh
				}

				aL := clamp01(0.5 - dL)
				if aL > 0 {
					tL := projT(px, py, tlX, tlY, bX, bY)
					lr, lg, lb := grad3(
						tL,
						0x48, 0x40, 0xe0,
						0x5e, 0x55, 0xee, 0.55,
						0x7e, 0x6f, 0xff,
					)
					r = r*(1-aL) + lr*aL
					g = g*(1-aL) + lg*aL
					b = b*(1-aL) + lb*aL
				}

				// Front capsule (right, sky-cyan) shadow & opaque fill
				dR := segDist(px, py, trX, trY, bX, bY) - capR
				dRShadow := segDist(px, py-4.5, trX, trY, bX, bY) - capR
				if dRShadow > -6.0 && dRShadow < 16.0 {
					sh := clamp01(1.0-math.Max(dRShadow, 0)/16.0) * 0.22
					r = r*(1-sh) + 0x17*sh
					g = g*(1-sh) + 0x6b*sh
					b = b*(1-sh) + 0xb8*sh
				}

				aR := clamp01(0.5 - dR)
				if aR > 0 {
					// Bottom -> top-right gradient matching vane-right.svg
					tR := 1.0 - projT(px, py, trX, trY, bX, bY)
					rr, rg, rb := grad3(
						tR,
						0x17, 0x9b, 0xe3,
						0x30, 0xb7, 0xf5, 0.55,
						0x65, 0xda, 0xff,
					)
					r = r*(1-aR) + rr*aR
					g = g*(1-aR) + rg*aR
					b = b*(1-aR) + rb*aR
				}

				img.SetNRGBA(x, y, color.NRGBA{
					R: uint8(math.Round(clamp255(r))),
					G: uint8(math.Round(clamp255(g))),
					B: uint8(math.Round(clamp255(b))),
					A: uint8(math.Round(bgAlpha * 255.0)),
				})
			}
		}
		var buf bytes.Buffer
		_ = png.Encode(&buf, img)
		appIconPNG = buf.Bytes()
	})
	return appIconPNG
}

func roundedBoxSDF(x, y, bx, by, r float64) float64 {
	qx := math.Abs(x) - bx + r
	qy := math.Abs(y) - by + r
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
}

func segDist(px, py, ax, ay, bx, by float64) float64 {
	pax, pay := px-ax, py-ay
	bax, bay := bx-ax, by-ay
	den := bax*bax + bay*bay
	h := 0.0
	if den > 0 {
		h = clamp01((pax*bax + pay*bay) / den)
	}
	return math.Hypot(pax-bax*h, pay-bay*h)
}

func projT(px, py, ax, ay, bx, by float64) float64 {
	bax, bay := bx-ax, by-ay
	den := bax*bax + bay*bay
	if den == 0 {
		return 0
	}
	return clamp01(((px-ax)*bax + (py-ay)*bay) / den)
}

func grad3(t, r0, g0, b0, r1, g1, b1, mid, r2, g2, b2 float64) (float64, float64, float64) {
	if t <= mid {
		u := t / mid
		return lerp(r0, r1, u), lerp(g0, g1, u), lerp(b0, b1, u)
	}
	u := (t - mid) / (1.0 - mid)
	return lerp(r1, r2, u), lerp(g1, g2, u), lerp(b1, b2, u)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clamp255(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

// routingModeBadge returns the compact single-letter menu bar badge for the active routing mode.
func routingModeBadge(mode string) string {
	switch mode {
	case config.RoutingModeSplitRules:
		return "R"
	case config.RoutingModeGlobal:
		return "G"
	default:
		return "E"
	}
}

func routingModeLabel(mode, lang string) string {
	if lang == config.LangEN {
		switch mode {
		case config.RoutingModeSplitRules:
			return "Split Rules (R)"
		case config.RoutingModeGlobal:
			return "Global (G)"
		default:
			return "External Router (E)"
		}
	}
	switch mode {
	case config.RoutingModeSplitRules:
		return "内置规则 (R)"
	case config.RoutingModeGlobal:
		return "全局接管 (G)"
	default:
		return "外部分流 (E)"
	}
}

// shouldShowTrayRate reports whether dual-line upload/download speeds should be shown in the menu bar.
func shouldShowTrayRate(rateMode, tunnelState string) bool {
	switch rateMode {
	case config.TrayRateAlways:
		return true
	case config.TrayRateOff:
		return false
	default:
		return tunnelState == "connected"
	}
}

// formatTrayRate formats a byte-per-second rate concisely in KB/s, MB/s, or GB/s
// so both menu bar lines stay aligned with consistent units (compact menu bar layout).
func formatTrayRate(bytesPerSec float64) string {
	if bytesPerSec <= 0 || math.IsNaN(bytesPerSec) || math.IsInf(bytesPerSec, 0) {
		return "0 KB/s"
	}
	kb := bytesPerSec / 1024.0
	if kb < 1024 {
		rounded := math.Round(kb)
		if rounded < 1 {
			rounded = 1
		}
		if rounded >= 1024 {
			return "1.0 MB/s"
		}
		return fmt.Sprintf("%.0f KB/s", rounded)
	}
	mb := kb / 1024.0
	if mb < 100 {
		return fmt.Sprintf("%.1f MB/s", mb)
	}
	if mb < 1024 {
		return fmt.Sprintf("%.0f MB/s", math.Round(mb))
	}
	gb := mb / 1024.0
	return fmt.Sprintf("%.1f GB/s", gb)
}
