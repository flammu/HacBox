package config

import (
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"github.com/hacrubin/hacbox/core-daemon/internal/model"
	"github.com/hacrubin/hacbox/core-shared/topology"
)

// DNS queries lack the future socket's port, protocol and process identity.
// Only project rules whose constraints are also true for that DNS query.
func scopedRoute(r model.RoutingRule) bool {
	return r.Invert || r.Protocols != "" || r.SourceIpCidrs != "" || r.Ports != "" || r.Network != "" ||
		r.ProcessNames != "" || r.ProcessPaths != "" || r.ProcessPathRegexes != "" || r.Packages != ""
}

// NormalizeRule runs on old stored rules as well as before accepting a new edit.
func NormalizeRule(r model.RoutingRule) model.RoutingRule {
	r.Outbound = topology.CanonicalRuleTarget(r.Outbound)
	r.Domains = strings.ToLower(r.Domains)
	r.DomainSuffixes = strings.ToLower(r.DomainSuffixes)
	r.Ports = strings.TrimSpace(r.Ports)
	r.Network = strings.ToLower(strings.TrimSpace(r.Network))
	// Older subscription imports persisted fmt.Sprint of a native list.
	if inner, ok := strings.CutPrefix(r.Network, "["); ok && strings.HasSuffix(inner, "]") {
		if values := strings.Fields(strings.TrimSuffix(inner, "]")); len(values) > 0 {
			r.Network = strings.Join(values, ",")
		}
	}
	return r
}

func ValidateRule(r model.RoutingRule) error {
	if r.Outbound == "" {
		return fmt.Errorf("routing rule requires an outbound")
	}
	if len(SplitTokens(strings.Join([]string{r.Domains, r.DomainSuffixes, r.DomainKeywords, r.DomainRegexes, r.IpCidrs, r.SourceIpCidrs, r.Protocols, r.Ports, r.Network, r.Packages, r.ProcessNames, r.ProcessPaths, r.ProcessPathRegexes, r.RuleSets}, "\n"))) == 0 {
		return fmt.Errorf("routing rule requires at least one condition")
	}
	if !validRuleFilters(r) {
		return fmt.Errorf("invalid rule port or network (use 443,8080 or 8000:8100)")
	}
	for _, raw := range SplitTokens(r.IpCidrs + "," + r.SourceIpCidrs) {
		if _, err := netip.ParsePrefix(raw); err != nil {
			if _, err := netip.ParseAddr(raw); err != nil {
				return fmt.Errorf("invalid rule CIDR")
			}
		}
	}
	for _, raw := range append(RuleExpressions(r.DomainRegexes), RuleExpressions(r.ProcessPathRegexes)...) {
		if _, err := regexp.Compile(raw); err != nil {
			return fmt.Errorf("invalid routing regular expression: %w", err)
		}
	}
	return nil
}

func validRuleFilters(r model.RoutingRule) bool {
	if strings.TrimSpace(r.Ports) != "" {
		ports, ranges := ParseRulePorts(r.Ports)
		if len(ports)+len(ranges) == 0 || len(ports)+len(ranges) != len(SplitTokens(r.Ports)) {
			return false
		}
	}
	for _, n := range SplitTokens(r.Network) {
		switch strings.ToLower(n) {
		case "tcp", "udp", "icmp":
		default:
			return false
		}
	}
	return r.Network == "" || len(SplitTokens(r.Network)) > 0
}

// Older lists are comma-separated. Preserve escaped delimiters, quantifiers,
// character classes and groups. New imports use one expression per line.
func RuleExpressions(raw string) []string {
	var out []string
	start, depth := 0, 0
	escaped := false
	for i, c := range raw {
		if escaped {
			escaped = false
			continue
		}
		switch c {
		case '\\':
			escaped = true
		case '[', '{', '(':
			depth++
		case ']', '}', ')':
			if depth > 0 {
				depth--
			}
		case ',', ';', '\n', '\r':
			if depth == 0 {
				if t := strings.TrimSpace(raw[start:i]); t != "" {
					out = append(out, t)
				}
				start = i + 1
			}
		}
	}
	if t := strings.TrimSpace(raw[start:]); t != "" {
		out = append(out, t)
	}
	return out
}
