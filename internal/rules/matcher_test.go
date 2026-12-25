package rules

import (
	"testing"

	"vane/internal/config"
)

func TestMatcher(t *testing.T) {
	m, warns := Compile([]config.Rule{
		{Type: "DOMAIN", Value: "vpn.exact.test", Enabled: true},
		{Type: "DOMAIN-SUFFIX", Value: ".corp.internal", Enabled: true},
		{Type: "DOMAIN-KEYWORD", Value: "intranet", Enabled: true},
		{Type: "IP-CIDR", Value: "10.20.0.0/16", Enabled: true},
		{Type: "IP-CIDR", Value: "192.168.55.10", Enabled: true},
		{Type: "DOMAIN-SUFFIX", Value: "disabled.com", Enabled: false},
	})
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings: %v", warns)
	}

	cases := []struct {
		host string
		want bool
	}{
		{"vpn.exact.test", true},
		{"sub.vpn.exact.test", false},
		{"corp.internal", true},
		{"git.corp.internal", true},
		{"notcorp.internal", false},
		{"my-intranet-app.example.com", true},
		{"10.20.1.5", true},
		{"10.21.1.5", false},
		{"192.168.55.10", true},
		{"192.168.55.11", false},
		{"foo.disabled.com", false},
		{"google.com", false},
	}

	for _, tc := range cases {
		_, got := m.Match(tc.host)
		if got != tc.want {
			t.Errorf("Match(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

func TestMatcherFirstMatchWinsAndPolicy(t *testing.T) {
	m, warns := Compile([]config.Rule{
		{Type: "DOMAIN-SUFFIX", Value: "corp.internal", Policy: "prof-a", Enabled: true},
		{Type: "DOMAIN", Value: "git.corp.internal", Policy: "prof-b", Enabled: true},
		{Type: "DOMAIN-KEYWORD", Value: "special", Policy: "prof-b", Enabled: true},
		{Type: "DOMAIN-SUFFIX", Value: "special.example.com", Policy: "prof-a", Enabled: true},
		{Type: "IP-CIDR", Value: "10.0.0.0/8", Policy: "prof-a", Enabled: true},
		{Type: "IP-CIDR", Value: "10.1.0.0/16", Policy: "prof-b", Enabled: true},
	})
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings: %v", warns)
	}

	// Suffix appears before exact domain -> first match (prof-a) wins.
	res, ok := m.Match("git.corp.internal")
	if !ok || res.Policy != "prof-a" || res.Rule != "DOMAIN-SUFFIX:corp.internal" {
		t.Fatalf("expected prof-a suffix rule to win, got ok=%v res=%+v", ok, res)
	}

	// Keyword appears before suffix -> first match (prof-b) wins.
	res, ok = m.Match("api.special.example.com")
	if !ok || res.Policy != "prof-b" || res.Rule != "DOMAIN-KEYWORD:special" {
		t.Fatalf("expected prof-b keyword rule to win, got ok=%v res=%+v", ok, res)
	}

	// Broad CIDR appears before narrow CIDR -> first match (prof-a) wins.
	res, ok = m.Match("10.1.2.3")
	if !ok || res.Policy != "prof-a" || res.Rule != "IP-CIDR:10.0.0.0/8" {
		t.Fatalf("expected prof-a cidr rule to win, got ok=%v res=%+v", ok, res)
	}

	// Nil matcher returns false.
	var nilMatcher *Matcher
	if _, ok := nilMatcher.Match("example.com"); ok {
		t.Fatalf("expected nil matcher to return false")
	}
}
