package fonts

import (
	"math"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	if err := Validate(nil); err != nil {
		t.Fatalf("nil face should be valid: %v", err)
	}
	good := &Face{Family: "Inter", Name: "Regular", Weight: 400, Style: "normal", Stretch: 100}
	if err := Validate(good); err != nil {
		t.Fatalf("valid face rejected: %v", err)
	}
	cases := []Face{
		{Family: "", Name: "Regular", Weight: 400, Style: "normal", Stretch: 100},
		{Family: "Inter", Name: "   ", Weight: 400, Style: "normal", Stretch: 100},
		{Family: "Bad\nName", Name: "Regular", Weight: 400, Style: "normal", Stretch: 100},
		{Family: strings.Repeat("a", 513), Name: "Regular", Weight: 400, Style: "normal", Stretch: 100},
		{Family: "Inter", Name: "Regular", Weight: 0, Style: "normal", Stretch: 100},
		{Family: "Inter", Name: "Regular", Weight: 1001, Style: "normal", Stretch: 100},
		{Family: "Inter", Name: "Regular", Weight: math.NaN(), Style: "normal", Stretch: 100},
		{Family: "Inter", Name: "Regular", Weight: 400, Style: "slant", Stretch: 100},
		{Family: "Inter", Name: "Regular", Weight: 400, Style: "normal", Stretch: -1},
		{Family: "Inter", Name: "Regular", Weight: 400, Style: "normal", Stretch: math.Inf(1)},
	}
	for i, c := range cases {
		if err := Validate(&c); err == nil {
			t.Errorf("case %d (%+v): expected error", i, c)
		}
	}
}

func TestGroupDedupAndSort(t *testing.T) {
	faces := []Face{
		{Family: "beta", Name: "Bold", Weight: 700, Style: "normal", Stretch: 100},
		{Family: "Alpha", Name: "Italic", Weight: 400, Style: "italic", Stretch: 100},
		{Family: "Alpha", Name: "Regular", Weight: 400, Style: "normal", Stretch: 100},
		{Family: " Alpha ", Name: " Regular ", Weight: 400, Style: "normal", Stretch: 100}, // duplicate after trim
		{Family: "Alpha", Name: "Oblique", Weight: 400, Style: "oblique", Stretch: 100},
		{Family: "Alpha", Name: "Light", Weight: 300, Style: "normal", Stretch: 100},
		{Family: "", Name: "Bad", Weight: 400, Style: "normal", Stretch: 100}, // invalid
	}
	got := group(faces)
	if len(got) != 2 {
		t.Fatalf("expected 2 families, got %d", len(got))
	}
	if got[0].Name != "Alpha" || got[1].Name != "beta" {
		t.Fatalf("unexpected family order: %q, %q", got[0].Name, got[1].Name)
	}
	wantStyles := []string{"Light", "Regular", "Italic", "Oblique"}
	if len(got[0].Styles) != len(wantStyles) {
		t.Fatalf("expected %d Alpha styles, got %d: %+v", len(wantStyles), len(got[0].Styles), got[0].Styles)
	}
	for i, want := range wantStyles {
		if got[0].Styles[i].Name != want {
			t.Errorf("style[%d]: want %q, got %q", i, want, got[0].Styles[i].Name)
		}
	}
}

func TestWidthMapping(t *testing.T) {
	if width(1) != 50 || width(5) != 100 || width(9) != 200 || width(0) != 100 || width(99) != 100 {
		t.Fatalf("unexpected width mapping")
	}
}

func TestListOnAvailablePlatform(t *testing.T) {
	if !Available {
		t.Skip("font listing not available on this build")
	}
	fams, err := List()
	if err != nil {
		t.Fatalf("List() failed: %v", err)
	}
	if len(fams) == 0 {
		t.Fatalf("expected at least one installed font family")
	}
	for _, fam := range fams {
		for _, face := range fam.Styles {
			if err := Validate(&face); err != nil {
				t.Fatalf("invalid face returned by List(): %+v: %v", face, err)
			}
		}
	}
}
