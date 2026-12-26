package sysinfo

import "testing"

func TestProcessTreeRSS(t *testing.T) {
	rss := ProcessTreeRSS()
	if rss == 0 {
		t.Fatalf("expected non-zero RSS")
	}
}

func TestOpenURLRejectsDisallowedSchemes(t *testing.T) {
	for _, raw := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "ftp://example.com"} {
		if err := OpenURL(raw); err == nil {
			t.Errorf("expected error for URL %q", raw)
		}
	}
	if !allowedURLScheme("https", "linux") || !allowedURLScheme("http", "windows") {
		t.Errorf("http/https should be allowed on all platforms")
	}
	if !allowedURLScheme("x-apple.systempreferences", "darwin") {
		t.Errorf("systempreferences should be allowed on darwin")
	}
	if allowedURLScheme("x-apple.systempreferences", "linux") {
		t.Errorf("systempreferences must be rejected on non-darwin")
	}
	if !allowedURLScheme("ms-settings", "windows") {
		t.Errorf("ms-settings should be allowed on windows")
	}
	if allowedURLScheme("ms-settings", "darwin") || allowedURLScheme("ms-settings", "linux") {
		t.Errorf("ms-settings must be rejected on non-windows")
	}
}
