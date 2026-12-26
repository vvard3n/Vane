//go:build darwin

package update

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// DetectTarget inspects the running macOS executable to determine whether it can
// replace its own .app bundle in place.
func DetectTarget() Target {
	exe, err := os.Executable()
	if err != nil {
		return Target{CanReplace: false, Stuck: "dev"}
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return detectDarwinTarget(exe)
}

func detectDarwinTarget(exe string) Target {
	macOSDir := filepath.Dir(exe)
	contentsDir := filepath.Dir(macOSDir)
	bundleDir := filepath.Dir(contentsDir)
	inBundle := filepath.Base(macOSDir) == "MacOS" &&
		filepath.Base(contentsDir) == "Contents" &&
		strings.EqualFold(filepath.Ext(bundleDir), ".app")
	if !inBundle {
		return Target{
			CanReplace: false,
			Stuck:      "dev",
			StuckDir:   filepath.Dir(exe),
			ExePath:    exe,
		}
	}
	if strings.Contains(bundleDir, "/AppTranslocation/") {
		return Target{
			CanReplace: false,
			Stuck:      "translocated",
			StuckDir:   filepath.Dir(bundleDir),
			BundlePath: bundleDir,
			ExePath:    exe,
		}
	}
	if strings.HasPrefix(bundleDir, "/Volumes/") {
		return Target{
			CanReplace: false,
			Stuck:      "dmg",
			StuckDir:   filepath.Dir(bundleDir),
			BundlePath: bundleDir,
			ExePath:    exe,
		}
	}
	parent := filepath.Dir(bundleDir)
	if !IsDirWritable(parent) {
		return Target{
			CanReplace: false,
			Stuck:      "not-writable",
			StuckDir:   parent,
			BundlePath: bundleDir,
			ExePath:    exe,
		}
	}
	return Target{
		CanReplace: true,
		BundlePath: bundleDir,
		ExePath:    exe,
	}
}

func stageDarwinDMG(ctx context.Context, dmgPath, stageDir string) (string, error) {
	attachCmd := exec.CommandContext(ctx, "/usr/bin/hdiutil", "attach", "-nobrowse", "-readonly", "-plist", dmgPath)
	out, err := attachCmd.Output()
	if err != nil {
		return "", fmt.Errorf("mount dmg: %w", err)
	}
	mountPoint, err := parseMountPointPlist(out)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = exec.Command("/usr/bin/hdiutil", "detach", mountPoint, "-force").Run()
	}()

	srcApp := filepath.Join(mountPoint, "Vane.app")
	if _, err := os.Stat(srcApp); err != nil {
		// Fallback: locate the first .app at the DMG root.
		entries, rerr := os.ReadDir(mountPoint)
		if rerr != nil {
			return "", fmt.Errorf("read mounted dmg: %w", rerr)
		}
		found := ""
		for _, e := range entries {
			if e.IsDir() && strings.HasSuffix(e.Name(), ".app") {
				found = filepath.Join(mountPoint, e.Name())
				break
			}
		}
		if found == "" {
			return "", errors.New("no .app bundle found inside dmg")
		}
		srcApp = found
	}

	dstApp := filepath.Join(stageDir, "Vane.app")
	if err := exec.CommandContext(ctx, "/usr/bin/ditto", srcApp, dstApp).Run(); err != nil {
		return "", fmt.Errorf("copy app bundle: %w", err)
	}
	return dstApp, nil
}

// parseMountPointPlist extracts the first /Volumes/... mount point from hdiutil -plist output.
func parseMountPointPlist(data []byte) (string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var lastKey string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if el.Name.Local == "key" {
			var k string
			if err := dec.DecodeElement(&k, &el); err == nil {
				lastKey = k
			}
		} else if el.Name.Local == "string" && lastKey == "mount-point" {
			var s string
			if err := dec.DecodeElement(&s, &el); err == nil && s != "" {
				return s, nil
			}
		}
	}
	return "", errors.New("could not find mount point in hdiutil plist output")
}

// ApplyAndRelaunch replaces the installed .app bundle atomically with rollback on
// failure, strips quarantine attributes best-effort, and schedules relaunch after
// the current process exits.
func ApplyAndRelaunch(stagedPath string, target Target, showWindow bool) error {
	if !target.CanReplace || target.BundlePath == "" {
		return errors.New("current installation cannot be replaced automatically")
	}
	if err := replaceBundle(stagedPath, target.BundlePath); err != nil {
		return err
	}
	_ = exec.Command("/usr/bin/xattr", "-dr", "com.apple.quarantine", target.BundlePath).Run()
	return scheduleRelaunch(target.BundlePath, os.Getpid(), showWindow)
}

func replaceBundle(stagedApp, bundlePath string) error {
	parent := filepath.Dir(bundlePath)
	oldBackup := filepath.Join(parent, "."+filepath.Base(bundlePath)+".old")
	_ = os.RemoveAll(oldBackup)

	// If stagedApp is on another volume, copy it next to bundlePath so os.Rename stays atomic.
	swapSrc := stagedApp
	tempSibling := ""
	if sameErr := os.Rename(stagedApp, oldBackup+".probe"); sameErr == nil {
		_ = os.Rename(oldBackup+".probe", stagedApp)
	} else {
		tempSibling = filepath.Join(parent, "."+filepath.Base(bundlePath)+".new")
		_ = os.RemoveAll(tempSibling)
		if err := exec.Command("/usr/bin/ditto", stagedApp, tempSibling).Run(); err != nil {
			_ = os.RemoveAll(tempSibling)
			return fmt.Errorf("stage app bundle into %s: %w", parent, err)
		}
		swapSrc = tempSibling
	}

	if err := os.Rename(bundlePath, oldBackup); err != nil {
		if tempSibling != "" {
			_ = os.RemoveAll(tempSibling)
		}
		return fmt.Errorf("backup existing app: %w", err)
	}
	if err := os.Rename(swapSrc, bundlePath); err != nil {
		_ = os.Rename(oldBackup, bundlePath)
		if tempSibling != "" {
			_ = os.RemoveAll(tempSibling)
		}
		return fmt.Errorf("move updated app into place: %w", err)
	}
	_ = os.RemoveAll(oldBackup)
	_ = os.RemoveAll(filepath.Dir(stagedApp))
	return nil
}

func scheduleRelaunch(bundlePath string, pid int, showWindow bool) error {
	openCmd := "/usr/bin/open -n " + shellQuote(bundlePath)
	if !showWindow {
		openCmd += " --args tray"
	}
	script := "pid=" + strconv.Itoa(pid) + "; " +
		"while kill -0 $pid 2>/dev/null; do sleep 0.2; done; " +
		"for w in 0.5 1 1 2 2 3 4; do " +
		"if " + openCmd + " >/dev/null 2>&1; then exit 0; fi; " +
		"sleep $w; done"
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// CleanupOld removes leftover backup bundles created by prior updates.
func CleanupOld() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	t := detectDarwinTarget(exe)
	if t.BundlePath == "" {
		return
	}
	parent := filepath.Dir(t.BundlePath)
	_ = os.RemoveAll(filepath.Join(parent, "."+filepath.Base(t.BundlePath)+".old"))
	_ = os.RemoveAll(filepath.Join(parent, "."+filepath.Base(t.BundlePath)+".new"))
}
