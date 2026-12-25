package autostart

import "testing"

func TestAppTranslocationRejected(t *testing.T) {
	if !Supported() {
		t.Skip("nogui build does not support autostart")
	}
	origExec := executable
	t.Cleanup(func() { executable = origExec })
	executable = func() (string, error) {
		return "/private/var/folders/xx/AppTranslocation/ABC/d/Vane.app/Contents/MacOS/Vane", nil
	}
	err := Set(true)
	if err == nil {
		t.Fatalf("expected error for AppTranslocation path")
	}
}
