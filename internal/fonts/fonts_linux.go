//go:build linux && !nogui

package fonts

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

const Available = true

func installed() ([]Face, error) {
	out, err := exec.Command("fc-list", "--format=%{family}\t%{style}\t%{weight}\t%{slant}\t%{width}\n").Output()
	if err != nil {
		return nil, fmt.Errorf("fc-list unavailable: %w", err)
	}
	var faces []Face
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 5 {
			continue
		}
		family := strings.TrimSpace(strings.Split(parts[0], ",")[0])
		styleName := strings.TrimSpace(strings.Split(parts[1], ",")[0])
		if family == "" || styleName == "" {
			continue
		}
		fcWeight, err := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64)
		if err != nil {
			continue
		}
		fcSlant, _ := strconv.Atoi(strings.TrimSpace(parts[3]))
		fcWidth, err := strconv.ParseFloat(strings.TrimSpace(parts[4]), 64)
		if err != nil || fcWidth <= 0 {
			fcWidth = 100
		}
		slope := "normal"
		switch fcSlant {
		case 100:
			slope = "italic"
		case 110:
			slope = "oblique"
		}
		faces = append(faces, Face{
			Family:  family,
			Name:    styleName,
			Weight:  fcWeightToOpenType(fcWeight),
			Style:   slope,
			Stretch: fcWidth,
		})
	}
	return faces, nil
}

// fcWeightToOpenType maps standard fontconfig weight numbers to CSS/OpenType weights.
func fcWeightToOpenType(w float64) float64 {
	type pt struct{ fc, ot float64 }
	table := []pt{
		{0, 100}, {40, 200}, {50, 300}, {55, 350},
		{75, 380}, {80, 400}, {100, 500}, {180, 600},
		{200, 700}, {205, 800}, {210, 900}, {215, 950},
	}
	if w <= table[0].fc {
		return table[0].ot
	}
	if w >= table[len(table)-1].fc {
		return table[len(table)-1].ot
	}
	for i := 0; i < len(table)-1; i++ {
		a, b := table[i], table[i+1]
		if w >= a.fc && w <= b.fc {
			t := (w - a.fc) / (b.fc - a.fc)
			return a.ot + t*(b.ot-a.ot)
		}
	}
	return 400
}
