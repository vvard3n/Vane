//go:build darwin

package sysproxy

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"os/exec"
	"strings"
)

const networksetupBin = "/usr/sbin/networksetup"

type serviceEntry struct {
	Service string
	Device  string
}

type darwinBackend struct{}

func newPlatformBackend() Backend {
	return &darwinBackend{}
}

func (b *darwinBackend) Apply(target Target) (Snapshot, error) {
	services, err := listTargetServices()
	if err != nil {
		return Snapshot{}, err
	}
	if len(services) == 0 {
		return Snapshot{}, fmt.Errorf("no active network service found for system proxy")
	}

	snap := Snapshot{Services: make([]ServiceSnapshot, 0, len(services))}
	for _, svc := range services {
		cur, err := readServiceSnapshot(svc)
		if err != nil {
			_ = b.Restore(snap)
			return Snapshot{}, fmt.Errorf("read proxy snapshot for %q: %w", svc, err)
		}
		if err := applyServiceTarget(svc, target); err != nil {
			// Restore current service too in case it was partially modified.
			snap.Services = append(snap.Services, cur)
			_ = b.Restore(snap)
			return Snapshot{}, fmt.Errorf("apply system proxy to %q: %w", svc, err)
		}
		snap.Services = append(snap.Services, cur)
	}
	return snap, nil
}

func (b *darwinBackend) Update(services []string, target Target) error {
	var firstErr error
	for _, svc := range services {
		if err := applyServiceTarget(svc, target); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("update system proxy on %q: %w", svc, err)
		}
	}
	return firstErr
}

func (b *darwinBackend) Restore(snap Snapshot) error {
	var firstErr error
	for _, svc := range snap.Services {
		if err := restoreServiceSnapshot(svc); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("restore system proxy on %q: %w", svc.Service, err)
		}
	}
	return firstErr
}

func listTargetServices() ([]string, error) {
	raw, err := exec.Command(networksetupBin, "-listnetworkserviceorder").Output()
	if err != nil {
		return nil, fmt.Errorf("list network services: %w", err)
	}
	entries := parseNetworkServiceOrder(raw)
	activeDevs := activeIPv4Devices()

	var primary, fallback []string
	for _, e := range entries {
		if e.Device == "" || isIgnoredDevice(e.Device) {
			continue
		}
		if activeDevs[e.Device] {
			primary = append(primary, e.Service)
		} else if strings.HasPrefix(e.Device, "en") {
			fallback = append(fallback, e.Service)
		}
	}
	if len(primary) > 0 {
		return primary, nil
	}
	return fallback, nil
}

func isIgnoredDevice(dev string) bool {
	return strings.HasPrefix(dev, "lo") ||
		strings.HasPrefix(dev, "bridge") ||
		strings.HasPrefix(dev, "utun") ||
		strings.HasPrefix(dev, "ipsec") ||
		strings.HasPrefix(dev, "awdl") ||
		strings.HasPrefix(dev, "llw") ||
		strings.HasPrefix(dev, "anpi") ||
		strings.HasPrefix(dev, "gif") ||
		strings.HasPrefix(dev, "stf")
}

func activeIPv4Devices() map[string]bool {
	out := make(map[string]bool)
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
				continue
			}
			if ipNet.IP.To4() != nil {
				out[iface.Name] = true
				break
			}
		}
	}
	return out
}

func parseNetworkServiceOrder(raw []byte) []serviceEntry {
	var out []serviceEntry
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	var currentName string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "An asterisk") {
			continue
		}
		if strings.HasPrefix(line, "(") && strings.Contains(line, ")") && !strings.HasPrefix(line, "(Hardware Port:") {
			idx := strings.IndexByte(line, ')')
			tag := strings.TrimSpace(line[1:idx])
			name := strings.TrimSpace(line[idx+1:])
			if tag == "*" || name == "" {
				currentName = ""
				continue
			}
			currentName = name
			continue
		}
		if currentName != "" && strings.HasPrefix(line, "(Hardware Port:") {
			dev := ""
			if di := strings.Index(line, "Device:"); di >= 0 {
				rest := strings.TrimSpace(line[di+len("Device:"):])
				dev = strings.TrimSpace(strings.TrimSuffix(rest, ")"))
			}
			out = append(out, serviceEntry{
				Service: currentName,
				Device:  dev,
			})
			currentName = ""
		}
	}
	return out
}

func parseProxyState(raw []byte) ProxyEndpoint {
	var ep ProxyEndpoint
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "Enabled:"):
			val := strings.TrimSpace(strings.TrimPrefix(line, "Enabled:"))
			ep.Enabled = strings.EqualFold(val, "Yes")
		case strings.HasPrefix(line, "Server:"):
			ep.Server = strings.TrimSpace(strings.TrimPrefix(line, "Server:"))
		case strings.HasPrefix(line, "Port:"):
			ep.Port = strings.TrimSpace(strings.TrimPrefix(line, "Port:"))
		}
	}
	return ep
}

func parseBypassDomains(raw []byte) []string {
	var domains []string
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "There aren't any Bypass Domains") {
			return nil
		}
		domains = append(domains, line)
	}
	return domains
}

func runNetworksetup(args ...string) ([]byte, error) {
	cmd := exec.Command(networksetupBin, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return nil, fmt.Errorf("networksetup %s: %w (%s)", args[0], err, msg)
		}
		return nil, fmt.Errorf("networksetup %s: %w", args[0], err)
	}
	return out, nil
}

func readServiceSnapshot(service string) (ServiceSnapshot, error) {
	snap := ServiceSnapshot{Service: service}
	webRaw, err := runNetworksetup("-getwebproxy", service)
	if err != nil {
		return snap, err
	}
	snap.Web = parseProxyState(webRaw)

	secRaw, err := runNetworksetup("-getsecurewebproxy", service)
	if err != nil {
		return snap, err
	}
	snap.SecureWeb = parseProxyState(secRaw)

	socksRaw, err := runNetworksetup("-getsocksfirewallproxy", service)
	if err != nil {
		return snap, err
	}
	snap.Socks = parseProxyState(socksRaw)

	bypassRaw, err := runNetworksetup("-getproxybypassdomains", service)
	if err != nil {
		return snap, err
	}
	snap.Bypass = parseBypassDomains(bypassRaw)
	return snap, nil
}

func applyServiceTarget(service string, target Target) error {
	if _, err := runNetworksetup("-setwebproxy", service, target.Host, target.Port); err != nil {
		return err
	}
	if _, err := runNetworksetup("-setwebproxystate", service, "on"); err != nil {
		return err
	}
	if _, err := runNetworksetup("-setsecurewebproxy", service, target.Host, target.Port); err != nil {
		return err
	}
	if _, err := runNetworksetup("-setsecurewebproxystate", service, "on"); err != nil {
		return err
	}
	if _, err := runNetworksetup("-setsocksfirewallproxy", service, target.Host, target.Port); err != nil {
		return err
	}
	if _, err := runNetworksetup("-setsocksfirewallproxystate", service, "on"); err != nil {
		return err
	}
	return setBypassDomains(service, target.Bypass)
}

func restoreServiceSnapshot(snap ServiceSnapshot) error {
	var firstErr error
	capture := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	capture(restoreEndpoint(snap.Service, "-setwebproxy", "-setwebproxystate", snap.Web))
	capture(restoreEndpoint(snap.Service, "-setsecurewebproxy", "-setsecurewebproxystate", snap.SecureWeb))
	capture(restoreEndpoint(snap.Service, "-setsocksfirewallproxy", "-setsocksfirewallproxystate", snap.Socks))
	capture(setBypassDomains(snap.Service, snap.Bypass))
	return firstErr
}

func restoreEndpoint(service, setCmd, stateCmd string, ep ProxyEndpoint) error {
	if ep.Enabled && ep.Server != "" && ep.Port != "" && ep.Port != "0" {
		if _, err := runNetworksetup(setCmd, service, ep.Server, ep.Port); err != nil {
			return err
		}
		_, err := runNetworksetup(stateCmd, service, "on")
		return err
	}
	_, err := runNetworksetup(stateCmd, service, "off")
	return err
}

func setBypassDomains(service string, domains []string) error {
	args := []string{"-setproxybypassdomains", service}
	if len(domains) == 0 {
		args = append(args, "Empty")
	} else {
		args = append(args, domains...)
	}
	_, err := runNetworksetup(args...)
	return err
}
