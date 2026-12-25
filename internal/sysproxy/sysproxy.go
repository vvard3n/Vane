package sysproxy

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
)

// Target describes the local proxy endpoint and bypass list to apply to OS proxy settings.
type Target struct {
	Host   string
	Port   string
	Bypass []string
}

func (t Target) equal(o Target) bool {
	return t.Host == o.Host && t.Port == o.Port && slices.Equal(t.Bypass, o.Bypass)
}

// ProxyEndpoint represents a single HTTP / HTTPS / SOCKS system proxy entry.
type ProxyEndpoint struct {
	Enabled bool
	Server  string
	Port    string
}

// ServiceSnapshot stores the original system proxy settings for one OS network service.
type ServiceSnapshot struct {
	Service   string
	Web       ProxyEndpoint
	SecureWeb ProxyEndpoint
	Socks     ProxyEndpoint
	Bypass    []string
	Extra     map[string]string
}

// Snapshot stores the original system proxy settings across all modified network services.
type Snapshot struct {
	Services []ServiceSnapshot
}

func (s Snapshot) serviceNames() []string {
	out := make([]string, 0, len(s.Services))
	for _, svc := range s.Services {
		out = append(out, svc.Service)
	}
	return out
}

// Backend abstracts OS-specific system proxy manipulation.
type Backend interface {
	Apply(target Target) (Snapshot, error)
	Update(services []string, target Target) error
	Restore(snap Snapshot) error
}

// Controller manages idempotent system proxy takeover and clean snapshot restoration.
type Controller struct {
	backend Backend
	log     *slog.Logger

	mu       sync.Mutex
	active   bool
	applied  Target
	snapshot Snapshot
	lastErr  string
}

// NewController constructs a Controller using the provided Backend.
func NewController(backend Backend, logger *slog.Logger) *Controller {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Controller{
		backend: backend,
		log:     logger,
	}
}

// NewDefaultController constructs a Controller backed by the current OS implementation.
func NewDefaultController(logger *slog.Logger) *Controller {
	return NewController(newPlatformBackend(), logger)
}

// Enable turns on system proxy takeover pointing at target, capturing the original
// snapshot on first activation and preserving it across subsequent target updates.
func (c *Controller) Enable(target Target) error {
	c.mu.Lock()
	if c.active && c.applied.equal(target) {
		c.lastErr = ""
		c.mu.Unlock()
		return nil
	}
	wasActive := c.active
	var existingServices []string
	if wasActive {
		existingServices = c.snapshot.serviceNames()
	}
	backend := c.backend
	c.mu.Unlock()

	if backend == nil {
		return nil
	}

	if wasActive {
		if err := backend.Update(existingServices, target); err != nil {
			c.mu.Lock()
			c.lastErr = err.Error()
			c.mu.Unlock()
			return err
		}
		c.mu.Lock()
		c.applied = cloneTarget(target)
		c.lastErr = ""
		c.mu.Unlock()
		c.log.Info("system proxy updated", "host", target.Host, "port", target.Port, "services", strings.Join(existingServices, ","))
		return nil
	}

	snap, err := backend.Apply(target)
	if err != nil {
		c.mu.Lock()
		c.lastErr = err.Error()
		c.mu.Unlock()
		return err
	}

	c.mu.Lock()
	c.active = true
	c.applied = cloneTarget(target)
	c.snapshot = snap
	c.lastErr = ""
	c.mu.Unlock()
	c.log.Info("system proxy enabled", "host", target.Host, "port", target.Port, "services", strings.Join(snap.serviceNames(), ","))
	return nil
}

// Disable restores the original system proxy snapshot if currently active.
func (c *Controller) Disable() error {
	c.mu.Lock()
	if !c.active {
		c.lastErr = ""
		c.mu.Unlock()
		return nil
	}
	snap := c.snapshot
	backend := c.backend
	c.mu.Unlock()

	if backend != nil {
		if err := backend.Restore(snap); err != nil {
			c.mu.Lock()
			c.lastErr = err.Error()
			c.mu.Unlock()
			return err
		}
	}

	c.mu.Lock()
	c.active = false
	c.applied = Target{}
	c.snapshot = Snapshot{}
	c.lastErr = ""
	c.mu.Unlock()
	c.log.Info("system proxy restored", "services", strings.Join(snap.serviceNames(), ","))
	return nil
}

// State reports whether system proxy takeover is currently active and the last error if any.
func (c *Controller) State() (active bool, lastErr string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active, c.lastErr
}

// BuildTarget parses listenAddr and builds a Target with a safe bypass list that excludes
// loopback, local link, and the VPN server host itself — while intentionally NOT bypassing
// RFC1918 private subnets (10/8, 172.16/12, 192.168/16) so internal corporate IPs traverse the VPN.
func BuildTarget(listenAddr, vpnServer string) (Target, error) {
	addr := strings.TrimSpace(listenAddr)
	if addr == "" {
		return Target{}, fmt.Errorf("empty proxy listen address")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return Target{}, fmt.Errorf("invalid proxy listen address %q: %w", listenAddr, err)
	}
	host = strings.TrimSpace(host)
	port = strings.TrimSpace(port)
	if port == "" || port == "0" {
		return Target{}, fmt.Errorf("invalid proxy listen port %q", port)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return Target{
		Host:   host,
		Port:   port,
		Bypass: BuildBypassList(vpnServer),
	}, nil
}

// BuildBypassList returns the system proxy bypass domains/hosts.
// Private corporate CIDRs (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16) are deliberately excluded
// so requests to internal enterprise IP addresses flow through Vane into the VPN tunnel.
func BuildBypassList(vpnServer string) []string {
	list := []string{
		"127.0.0.1",
		"localhost",
		"::1",
		"*.local",
		"169.254/16",
		"timestamp.apple.com",
	}
	if h := extractHost(vpnServer); h != "" {
		dup := false
		for _, item := range list {
			if strings.EqualFold(item, h) {
				dup = true
				break
			}
		}
		if !dup {
			list = append(list, h)
		}
	}
	return list
}

func extractHost(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		return strings.Trim(strings.TrimSpace(h), "[]")
	}
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	return strings.Trim(strings.TrimSpace(s), "[]")
}

func cloneTarget(t Target) Target {
	return Target{
		Host:   t.Host,
		Port:   t.Port,
		Bypass: append([]string(nil), t.Bypass...),
	}
}
