//go:build !darwin && !windows

package autostart

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func record() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "autostart", "vane.desktop")
}

func enabled() bool {
	b, err := os.ReadFile(record())
	if err != nil {
		return false
	}
	inEntry := false
	var execLine string
	hidden := false
	enabledFlag := true
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inEntry = line == "[Desktop Entry]"
			continue
		}
		if !inEntry || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "Exec":
			execLine = v
		case "Hidden":
			hidden = v == "true" || v == "1"
		case "X-GNOME-Autostart-enabled":
			enabledFlag = !(v == "false" || v == "0")
		}
	}
	return execLine != "" && !hidden && enabledFlag
}

func heldBack() bool { return false }

func enable(exe string) error {
	escaped := strings.ReplaceAll(exe, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	body := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Vane
Exec="%s" %s
Terminal=false
X-GNOME-Autostart-enabled=true
`, escaped, Arg)
	return writeAtomic(record(), []byte(body), 0o644)
}

func disable() error {
	if err := os.Remove(record()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func refresh() error { return nil }
