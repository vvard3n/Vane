package gui

import "testing"

func TestClampPanelSize(t *testing.T) {
	tests := []struct {
		name      string
		height    int
		workAreaH int
		textSize  int
		wantW     int
		wantH     int
	}{
		{name: "clamps below min height", height: 100, workAreaH: 900, textSize: 100, wantW: 380, wantH: 220},
		{name: "keeps in-range height", height: 340, workAreaH: 900, textSize: 100, wantW: 380, wantH: 340},
		{name: "clamps above max height", height: 760, workAreaH: 1200, textSize: 100, wantW: 380, wantH: 580},
		{name: "respects small screen work area", height: 520, workAreaH: 420, textSize: 100, wantW: 380, wantH: 392},
		{name: "scales width and height with text size", height: 300, workAreaH: 900, textSize: 115, wantW: 437, wantH: 345},
		{name: "caps scaled height at maxH", height: 550, workAreaH: 1200, textSize: 120, wantW: 456, wantH: 580},
		{name: "defaults invalid text size to 100", height: 300, workAreaH: 900, textSize: 0, wantW: 380, wantH: 300},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotW, gotH := clampPanelSize(tc.height, tc.workAreaH, tc.textSize)
			if gotW != tc.wantW || gotH != tc.wantH {
				t.Fatalf("clampPanelSize(%d, %d, %d) = (%d, %d), want (%d, %d)",
					tc.height, tc.workAreaH, tc.textSize, gotW, gotH, tc.wantW, tc.wantH)
			}
		})
	}
}
