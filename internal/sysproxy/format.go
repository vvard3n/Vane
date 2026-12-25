package sysproxy

import (
	"net"
	"strings"
)

// formatWindowsProxyServer formats host and port for the Windows Internet Settings ProxyServer value.
func formatWindowsProxyServer(host, port string) string {
	return net.JoinHostPort(strings.TrimSpace(host), strings.TrimSpace(port))
}

// formatWindowsBypass formats bypass entries for Windows ProxyOverride (semicolon-separated).
// Intentionally omits "<local>" and RFC1918 private CIDRs so corporate short hostnames and
// internal IP addresses still flow through Vane.
func formatWindowsBypass(domains []string) string {
	out := make([]string, 0, len(domains))
	for _, d := range domains {
		item := strings.TrimSpace(d)
		if item == "" {
			continue
		}
		if item == "169.254/16" {
			item = "169.254.*"
		}
		out = append(out, item)
	}
	return strings.Join(out, ";")
}

// formatGSettingsIgnoreHosts formats bypass entries as a GVariant string array literal
// accepted by `gsettings set org.gnome.system.proxy ignore-hosts`.
func formatGSettingsIgnoreHosts(domains []string) string {
	out := make([]string, 0, len(domains))
	for _, d := range domains {
		item := strings.TrimSpace(d)
		if item == "" {
			continue
		}
		if item == "169.254/16" {
			item = "169.254.0.0/16"
		}
		item = strings.ReplaceAll(item, `\`, `\\`)
		item = strings.ReplaceAll(item, `'`, `\'`)
		out = append(out, "'"+item+"'")
	}
	return "[" + strings.Join(out, ", ") + "]"
}

// unquoteGSettingsString trims whitespace and matching surrounding single quotes from gsettings output.
func unquoteGSettingsString(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		s = s[1 : len(s)-1]
		s = strings.ReplaceAll(s, `\'`, `'`)
		s = strings.ReplaceAll(s, `\\`, `\`)
	}
	return s
}

// formatKDENoProxy formats bypass entries for KDE kioslaverc NoProxyFor (comma-separated).
func formatKDENoProxy(domains []string) string {
	out := make([]string, 0, len(domains))
	for _, d := range domains {
		item := strings.TrimSpace(d)
		if item == "" {
			continue
		}
		if item == "169.254/16" {
			item = "169.254.0.0/16"
		}
		out = append(out, item)
	}
	return strings.Join(out, ",")
}
