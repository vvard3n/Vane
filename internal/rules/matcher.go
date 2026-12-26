package rules

import (
	"fmt"
	"net/netip"
	"strings"

	"vane/internal/config"
)

type ruleKind uint8

const (
	kindDomain ruleKind = iota + 1
	kindSuffix
	kindKeyword
	kindCIDR
	kindRuleSet
)

type entry struct {
	index   int
	kind    ruleKind
	value   string
	label   string
	prefix  netip.Prefix
	ruleSet *RuleSet
	policy  string
}

// Result describes a matched rule and its configured target policy (profile ID, or "" for default).
type Result struct {
	Rule      string
	Policy    string
	RuleIndex int
}

// Matcher evaluates whether a target host (domain or IP) matches the VPN split rules
// in configuration order (first match wins).
type Matcher struct {
	entries []entry
}

// Compile compiles enabled rules into an immutable ordered Matcher.
// Invalid rules are returned as warnings rather than fatal errors so one typo doesn't break everything.
func Compile(list []config.Rule) (*Matcher, []string) {
	return CompileWithSets(list, nil)
}

// CompileWithSets compiles enabled rules using the provided pre-loaded rule-sets for RULE-SET entries.
func CompileWithSets(list []config.Rule, sets map[string]*RuleSet) (*Matcher, []string) {
	m := &Matcher{}
	var warnings []string

	for i, r := range list {
		if !r.Enabled {
			continue
		}
		typ := strings.ToUpper(strings.TrimSpace(r.Type))
		val := strings.TrimSpace(r.Value)
		if val == "" {
			continue
		}
		policy := strings.TrimSpace(r.Policy)

		switch typ {
		case "DOMAIN":
			d := normalizeDomain(val)
			if d != "" {
				m.entries = append(m.entries, entry{index: i, kind: kindDomain, value: d, policy: policy})
			}
		case "DOMAIN-SUFFIX":
			s := strings.TrimPrefix(normalizeDomain(val), ".")
			if s != "" {
				m.entries = append(m.entries, entry{index: i, kind: kindSuffix, value: s, policy: policy})
			}
		case "DOMAIN-KEYWORD":
			kw := strings.ToLower(val)
			if kw != "" {
				m.entries = append(m.entries, entry{index: i, kind: kindKeyword, value: kw, policy: policy})
			}
		case "IP-CIDR", "IP-CIDR6":
			if !strings.Contains(val, "/") {
				if addr, err := netip.ParseAddr(val); err == nil {
					bits := 32
					if addr.Is6() {
						bits = 128
					}
					m.entries = append(m.entries, entry{
						index:  i,
						kind:   kindCIDR,
						prefix: netip.PrefixFrom(addr.Unmap(), bits),
						policy: policy,
					})
					continue
				}
			}
			pfx, err := netip.ParsePrefix(val)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("invalid %s rule %q: %v", typ, val, err))
				continue
			}
			m.entries = append(m.entries, entry{
				index:  i,
				kind:   kindCIDR,
				prefix: pfx.Masked(),
				policy: policy,
			})
		case "RULE-SET":
			validated, err := ValidateRuleSetURL(val)
			if err != nil {
				warnings = append(warnings, err.Error())
				continue
			}
			rs := sets[validated]
			if rs == nil {
				warnings = append(warnings, fmt.Sprintf("rule-set %q not loaded yet", validated))
				continue
			}
			if rs.RuleCount == 0 {
				continue
			}
			m.entries = append(m.entries, entry{
				index:   i,
				kind:    kindRuleSet,
				value:   validated,
				label:   RuleSetLabel(validated, r.Comment),
				ruleSet: rs,
				policy:  policy,
			})
		default:
			warnings = append(warnings, fmt.Sprintf("unknown rule type %q for value %q", typ, val))
		}
	}
	return m, warnings
}

// Match returns the first matching rule result and true if host should route through VPN.
func (m *Matcher) Match(host string) (Result, bool) {
	if m == nil {
		return Result{RuleIndex: -1}, false
	}
	h := strings.TrimSpace(host)
	if h == "" {
		return Result{RuleIndex: -1}, false
	}

	// Check IP literal against CIDR and RULE-SET entries only, preserving rule order.
	if addr, err := netip.ParseAddr(h); err == nil {
		addr = addr.Unmap()
		for _, e := range m.entries {
			switch e.kind {
			case kindCIDR:
				if e.prefix.Contains(addr) {
					return Result{Rule: "IP-CIDR:" + e.prefix.String(), Policy: e.policy, RuleIndex: e.index}, true
				}
			case kindRuleSet:
				if sub, ok := e.ruleSet.MatchIP(addr); ok {
					return Result{Rule: fmt.Sprintf("RULE-SET:%s (%s)", e.label, sub), Policy: e.policy, RuleIndex: e.index}, true
				}
			}
		}
		return Result{RuleIndex: -1}, false
	}

	d := normalizeDomain(h)
	for _, e := range m.entries {
		switch e.kind {
		case kindDomain:
			if d == e.value {
				return Result{Rule: "DOMAIN:" + e.value, Policy: e.policy, RuleIndex: e.index}, true
			}
		case kindSuffix:
			if d == e.value || strings.HasSuffix(d, "."+e.value) {
				return Result{Rule: "DOMAIN-SUFFIX:" + e.value, Policy: e.policy, RuleIndex: e.index}, true
			}
		case kindKeyword:
			if strings.Contains(d, e.value) {
				return Result{Rule: "DOMAIN-KEYWORD:" + e.value, Policy: e.policy, RuleIndex: e.index}, true
			}
		case kindRuleSet:
			if sub, ok := e.ruleSet.MatchHost(d); ok {
				return Result{Rule: fmt.Sprintf("RULE-SET:%s (%s)", e.label, sub), Policy: e.policy, RuleIndex: e.index}, true
			}
		}
	}
	return Result{RuleIndex: -1}, false
}

func normalizeDomain(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
}
