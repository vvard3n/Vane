//go:build darwin

package update

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDarwinTargetAndBundleSwap(t *testing.T) {
	// Verify detectDarwinTarget classifies bundle locations accurately.
	dmg := detectDarwinTarget("/Volumes/Vane/Vane.app/Contents/MacOS/Vane")
	if dmg.CanReplace || dmg.Stuck != "dmg" {
		t.Fatalf("expected dmg stuck, got %+v", dmg)
	}
	tr := detectDarwinTarget("/private/var/folders/x/AppTranslocation/abc/d/Vane.app/Contents/MacOS/Vane")
	if tr.CanReplace || tr.Stuck != "translocated" {
		t.Fatalf("expected translocated stuck, got %+v", tr)
	}
	dev := detectDarwinTarget("/tmp/build/Vane")
	if dev.CanReplace || dev.Stuck != "dev" {
		t.Fatalf("expected dev stuck, got %+v", dev)
	}

	// Simulate bundle swap in a temp directory.
	dir := t.TempDir()
	oldApp := filepath.Join(dir, "Vane.app")
	stageDir := filepath.Join(dir, "stage")
	newApp := filepath.Join(stageDir, "Vane.app")
	if err := os.MkdirAll(filepath.Join(oldApp, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(newApp, "Contents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldApp, "Contents", "ver"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(newApp, "Contents", "ver"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := replaceBundle(newApp, oldApp); err != nil {
		t.Fatalf("replaceBundle failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(oldApp, "Contents", "ver"))
	if err != nil || string(got) != "new" {
		t.Fatalf("expected swapped bundle to have 'new', got %q (err=%v)", got, err)
	}
}
