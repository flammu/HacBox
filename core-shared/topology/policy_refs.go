package topology

import "strings"

// Policy members and rule targets have different vocabularies. In particular,
// "proxy" is a route alias, never a selector member. Use pg:PROXY for a group.
func CanonicalPolicyMembers(refs []string) []string {
	out := make([]string, 0, len(refs))
	seen := make(map[string]bool, len(refs))
	for _, raw := range refs {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			continue
		}
		switch strings.ToLower(ref) {
		case "direct":
			ref = "direct"
		case "block", "reject":
			ref = "block"
		}
		if !seen[ref] {
			seen[ref] = true
			out = append(out, ref)
		}
	}
	return out
}

func ReservedPolicyTag(tag string) bool {
	t := strings.ToLower(strings.TrimSpace(tag))
	switch t {
	case "", "direct", "block", "reject", "tailscale":
		return true
	}
	if _, ok := parseNodeRefOrTag(t); ok {
		return true
	}
	return strings.HasPrefix(t, "node:") || strings.HasPrefix(t, "pg:")
}

// Legacy bare tags must never steal a built-in route or a typed reference.
func IsPolicyRef(raw, tag string) bool {
	ref := strings.TrimSpace(raw)
	return tag != "" && (ref == "pg:"+tag ||
		(ref == tag && !strings.EqualFold(ref, "proxy") && !ReservedPolicyTag(ref)))
}

// Only built-ins are case insensitive. Keep user-defined tags byte-for-byte.
func CanonicalRuleTarget(raw string) string {
	t := strings.TrimSpace(raw)
	switch strings.ToLower(t) {
	case "direct", "proxy", "block", "tailscale":
		return strings.ToLower(t)
	case "reject":
		return "block"
	}
	if id, ok := strings.CutPrefix(t, "chain:"); ok {
		return "node:" + id
	}
	return t
}
