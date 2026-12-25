package netif

import (
	"bufio"
	"bytes"
	"net"
	"os/exec"
	"runtime"
	"sort"
	"strings"
)

// InterfaceInfo describes a local physical/usable network interface.
type InterfaceInfo struct {
	Name        string   `json:"name"`         // e.g. "en0", "en7"
	DisplayName string   `json:"display_name"` // e.g. "Wi-Fi", "USB 10/100/1000 LAN"
	IPv4Addrs   []string `json:"ipv4_addrs"`
	IPv6Addrs   []string `json:"ipv6_addrs"`
	IsUp        bool     `json:"is_up"`
	IsRunning   bool     `json:"is_running"`
}

// ListInterfaces returns active non-loopback network interfaces, annotated with
// macOS Hardware Port friendly names (e.g. Wi-Fi, Ethernet) when available.
func ListInterfaces() ([]InterfaceInfo, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	hwNames := macOSHardwarePorts()

	var result []InterfaceInfo
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		// Skip internal/virtual Apple interfaces unless they are in hardware ports or have a real IPv4 address.
		hwName, isHW := hwNames[iface.Name]
		addrs, _ := iface.Addrs()
		var v4s, v6s []string
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
				continue
			}
			if ip4 := ipNet.IP.To4(); ip4 != nil {
				v4s = append(v4s, ip4.String())
			} else {
				v6s = append(v6s, ipNet.IP.String())
			}
		}

		// Filter out noisy virtual interfaces like awdl0, llw0, anpi0, bridge0, utunX unless they are hardware ports.
		if !isHW {
			if strings.HasPrefix(iface.Name, "awdl") ||
				strings.HasPrefix(iface.Name, "llw") ||
				strings.HasPrefix(iface.Name, "anpi") ||
				strings.HasPrefix(iface.Name, "ap") ||
				strings.HasPrefix(iface.Name, "gif") ||
				strings.HasPrefix(iface.Name, "stf") ||
				strings.HasPrefix(iface.Name, "XHC") ||
				strings.HasPrefix(iface.Name, "utun") ||
				strings.HasPrefix(iface.Name, "ipsec") ||
				strings.HasPrefix(iface.Name, "bridge") {
				continue
			}
			if len(v4s) == 0 {
				continue
			}
		}

		display := hwName
		if display == "" {
			display = iface.Name
		}

		result = append(result, InterfaceInfo{
			Name:        iface.Name,
			DisplayName: display,
			IPv4Addrs:   v4s,
			IPv6Addrs:   v6s,
			IsUp:        iface.Flags&net.FlagUp != 0,
			IsRunning:   iface.Flags&net.FlagRunning != 0,
		})
	}

	sort.Slice(result, func(i, j int) bool {
		// Active interfaces with IPv4 first
		iActive := result[i].IsUp && len(result[i].IPv4Addrs) > 0
		jActive := result[j].IsUp && len(result[j].IPv4Addrs) > 0
		if iActive != jActive {
			return iActive
		}
		return result[i].Name < result[j].Name
	})

	return result, nil
}

// macOSHardwarePorts parses `networksetup -listallhardwareports` into device -> Hardware Port name.
func macOSHardwarePorts() map[string]string {
	out := make(map[string]string)
	if runtime.GOOS != "darwin" {
		return out
	}
	raw, err := exec.Command("/usr/sbin/networksetup", "-listallhardwareports").Output()
	if err != nil {
		return out
	}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	var currentPort string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "Hardware Port:") {
			currentPort = strings.TrimSpace(strings.TrimPrefix(line, "Hardware Port:"))
		} else if strings.HasPrefix(line, "Device:") {
			dev := strings.TrimSpace(strings.TrimPrefix(line, "Device:"))
			if dev != "" && currentPort != "" {
				out[dev] = currentPort
			}
			currentPort = ""
		}
	}
	return out
}
