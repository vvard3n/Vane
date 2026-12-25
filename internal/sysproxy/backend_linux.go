//go:build linux

package sysproxy

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

const (
	gnomeProxySchema = "org.gnome.system.proxy"
	kdeConfigFile    = "kioslaverc"
	kdeConfigGroup   = "Proxy Settings"
)

type linuxBackend struct{}

func newPlatformBackend() Backend {
	return &linuxBackend{}
}

func (b *linuxBackend) Apply(target Target) (Snapshot, error) {
	hasGnome := gnomeAvailable()
	kdeRead, kdeWrite, hasKDE := kdeTools()
	if !hasGnome && !hasKDE {
		return Snapshot{}, errors.New("no supported Linux desktop proxy manager (gsettings/kwriteconfig) detected")
	}

	var snap Snapshot
	if hasGnome {
		cur, err := readGnomeSnapshot()
		if err != nil {
			return Snapshot{}, err
		}
		if err := applyGnomeTarget(target); err != nil {
			_ = restoreGnomeSnapshot(cur)
			return Snapshot{}, err
		}
		snap.Services = append(snap.Services, cur)
	}
	if hasKDE {
		cur, err := readKDESnapshot(kdeRead, kdeWrite)
		if err != nil {
			_ = b.Restore(snap)
			return Snapshot{}, err
		}
		if err := applyKDETarget(kdeWrite, target); err != nil {
			snap.Services = append(snap.Services, cur)
			_ = b.Restore(snap)
			return Snapshot{}, err
		}
		snap.Services = append(snap.Services, cur)
	}
	return snap, nil
}

func (b *linuxBackend) Update(services []string, target Target) error {
	var firstErr error
	capture := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, svc := range services {
		switch svc {
		case "gnome":
			capture(applyGnomeTarget(target))
		case "kde":
			if _, kdeWrite, ok := kdeTools(); ok {
				capture(applyKDETarget(kdeWrite, target))
			}
		}
	}
	return firstErr
}

func (b *linuxBackend) Restore(snap Snapshot) error {
	var firstErr error
	capture := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, svc := range snap.Services {
		switch svc.Service {
		case "gnome":
			capture(restoreGnomeSnapshot(svc))
		case "kde":
			capture(restoreKDESnapshot(svc))
		}
	}
	return firstErr
}

func gnomeAvailable() bool {
	if _, err := exec.LookPath("gsettings"); err != nil {
		return false
	}
	return exec.Command("gsettings", "get", gnomeProxySchema, "mode").Run() == nil
}

func runGSettings(args ...string) (string, error) {
	out, err := exec.Command("gsettings", args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return "", fmt.Errorf("gsettings %s: %w (%s)", args[0], err, msg)
		}
		return "", fmt.Errorf("gsettings %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

func readGnomeSnapshot() (ServiceSnapshot, error) {
	mode, err := runGSettings("get", gnomeProxySchema, "mode")
	if err != nil {
		return ServiceSnapshot{}, err
	}
	ignoreHosts, err := runGSettings("get", gnomeProxySchema, "ignore-hosts")
	if err != nil {
		return ServiceSnapshot{}, err
	}
	httpHost, _ := runGSettings("get", gnomeProxySchema+".http", "host")
	httpPort, _ := runGSettings("get", gnomeProxySchema+".http", "port")
	httpsHost, _ := runGSettings("get", gnomeProxySchema+".https", "host")
	httpsPort, _ := runGSettings("get", gnomeProxySchema+".https", "port")
	socksHost, _ := runGSettings("get", gnomeProxySchema+".socks", "host")
	socksPort, _ := runGSettings("get", gnomeProxySchema+".socks", "port")

	return ServiceSnapshot{
		Service:   "gnome",
		Web:       ProxyEndpoint{Server: unquoteGSettingsString(httpHost), Port: httpPort},
		SecureWeb: ProxyEndpoint{Server: unquoteGSettingsString(httpsHost), Port: httpsPort},
		Socks:     ProxyEndpoint{Server: unquoteGSettingsString(socksHost), Port: socksPort},
		Extra: map[string]string{
			"mode":         unquoteGSettingsString(mode),
			"ignore_hosts": ignoreHosts,
		},
	}, nil
}

func applyGnomeTarget(target Target) error {
	for _, sub := range []string{"http", "https", "socks"} {
		schema := gnomeProxySchema + "." + sub
		if _, err := runGSettings("set", schema, "host", target.Host); err != nil {
			return err
		}
		if _, err := runGSettings("set", schema, "port", target.Port); err != nil {
			return err
		}
	}
	if _, err := runGSettings("set", gnomeProxySchema, "ignore-hosts", formatGSettingsIgnoreHosts(target.Bypass)); err != nil {
		return err
	}
	_, err := runGSettings("set", gnomeProxySchema, "mode", "manual")
	return err
}

func restoreGnomeSnapshot(svc ServiceSnapshot) error {
	var firstErr error
	capture := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	restoreSub := func(sub string, ep ProxyEndpoint) {
		schema := gnomeProxySchema + "." + sub
		if _, err := runGSettings("set", schema, "host", ep.Server); err != nil {
			capture(err)
		}
		if ep.Port != "" {
			if _, err := runGSettings("set", schema, "port", ep.Port); err != nil {
				capture(err)
			}
		}
	}
	restoreSub("http", svc.Web)
	restoreSub("https", svc.SecureWeb)
	restoreSub("socks", svc.Socks)
	if raw := svc.Extra["ignore_hosts"]; raw != "" {
		if _, err := runGSettings("set", gnomeProxySchema, "ignore-hosts", raw); err != nil {
			capture(err)
		}
	}
	mode := svc.Extra["mode"]
	if mode == "" {
		mode = "none"
	}
	if _, err := runGSettings("set", gnomeProxySchema, "mode", mode); err != nil {
		capture(err)
	}
	return firstErr
}

func kdeTools() (readBin, writeBin string, ok bool) {
	if r, err := exec.LookPath("kreadconfig6"); err == nil {
		if w, err := exec.LookPath("kwriteconfig6"); err == nil {
			return r, w, true
		}
	}
	if r, err := exec.LookPath("kreadconfig5"); err == nil {
		if w, err := exec.LookPath("kwriteconfig5"); err == nil {
			return r, w, true
		}
	}
	return "", "", false
}

func kread(readBin, key string) string {
	out, err := exec.Command(readBin, "--file", kdeConfigFile, "--group", kdeConfigGroup, "--key", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func kwrite(writeBin, key, val string) error {
	args := []string{"--file", kdeConfigFile, "--group", kdeConfigGroup, "--key", key}
	if val == "" {
		args = append(args, "--delete")
	} else {
		args = append(args, val)
	}
	out, err := exec.Command(writeBin, args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%s %s: %w (%s)", writeBin, key, err, msg)
		}
		return fmt.Errorf("%s %s: %w", writeBin, key, err)
	}
	return nil
}

func notifyKDE() {
	if _, err := exec.LookPath("dbus-send"); err != nil {
		return
	}
	_ = exec.Command("dbus-send", "--type=signal", "/KIO/Scheduler", "org.kde.KIO.Scheduler.reparseSlaveConfiguration", "string:").Run()
}

func readKDESnapshot(readBin, writeBin string) (ServiceSnapshot, error) {
	return ServiceSnapshot{
		Service: "kde",
		Extra: map[string]string{
			"kwrite":     writeBin,
			"proxy_type": kread(readBin, "ProxyType"),
			"http_proxy": kread(readBin, "httpProxy"),
			"https":      kread(readBin, "httpsProxy"),
			"socks":      kread(readBin, "socksProxy"),
			"no_proxy":   kread(readBin, "NoProxyFor"),
		},
	}, nil
}

func applyKDETarget(writeBin string, target Target) error {
	httpVal := fmt.Sprintf("http://%s %s", target.Host, target.Port)
	socksVal := fmt.Sprintf("socks://%s %s", target.Host, target.Port)
	if err := kwrite(writeBin, "httpProxy", httpVal); err != nil {
		return err
	}
	if err := kwrite(writeBin, "httpsProxy", httpVal); err != nil {
		return err
	}
	if err := kwrite(writeBin, "socksProxy", socksVal); err != nil {
		return err
	}
	if err := kwrite(writeBin, "NoProxyFor", formatKDENoProxy(target.Bypass)); err != nil {
		return err
	}
	if err := kwrite(writeBin, "ProxyType", "1"); err != nil {
		return err
	}
	notifyKDE()
	return nil
}

func restoreKDESnapshot(svc ServiceSnapshot) error {
	writeBin := svc.Extra["kwrite"]
	if writeBin == "" {
		var ok bool
		_, writeBin, ok = kdeTools()
		if !ok {
			return nil
		}
	}
	var firstErr error
	capture := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	capture(kwrite(writeBin, "httpProxy", svc.Extra["http_proxy"]))
	capture(kwrite(writeBin, "httpsProxy", svc.Extra["https"]))
	capture(kwrite(writeBin, "socksProxy", svc.Extra["socks"]))
	capture(kwrite(writeBin, "NoProxyFor", svc.Extra["no_proxy"]))
	pt := svc.Extra["proxy_type"]
	if pt == "" {
		pt = "0"
	}
	capture(kwrite(writeBin, "ProxyType", pt))
	notifyKDE()
	return firstErr
}
