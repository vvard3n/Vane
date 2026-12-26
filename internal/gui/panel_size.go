package gui

import "math"

const (
	panelWidth    = 380
	panelMinH     = 220
	panelDefaultH = 380
	panelMaxH     = 580
)

// clampPanelSize computes the scaled tray panel window size clamped to the
// panel bounds and available screen work area height.
func clampPanelSize(height, workAreaH, textSize int) (int, int) {
	if height < panelMinH {
		height = panelMinH
	}
	maxH := panelMaxH
	if workAreaH > 0 {
		if avail := workAreaH - 28; avail > panelMinH && avail < maxH {
			maxH = avail
		}
	}
	if height > maxH {
		height = maxH
	}
	z := float64(textSize) / 100.0
	if z <= 0 {
		z = 1.0
	}
	w := int(math.Round(float64(panelWidth) * z))
	scaledH := int(math.Round(float64(height) * z))
	if scaledH > maxH {
		scaledH = maxH
	}
	return w, scaledH
}
