package sources

import (
	"strings"
)

// productToken is the name cactusTrade's crawler answers to in robots.txt (the User-Agent's
// product, "cactusTrade/<version>").
const productToken = "cactustrade"

// robotsRules are the allow and disallow paths of the group that applies to cactusTrade
// (RFC 9309): the longest matching path wins, allow on a tie; no rule = allowed.
type robotsRules struct {
	allow, disallow []string
}

// parseRobots reads a robots.txt for the product token: the groups naming it (case
// insensitive, also as a prefix of a longer token) if there are any, else the "*" groups.
// Unknown lines, comments and Sitemap lines are ignored.
func parseRobots(text, token string) robotsRules {
	type group struct {
		agents []string
		rules  robotsRules
	}
	var groups []group
	var cur *group
	inAgents := false
	for line := range strings.SplitSeq(text, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, val = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(val)
		switch key {
		case "user-agent":
			if !inAgents || cur == nil {
				groups = append(groups, group{})
				cur = &groups[len(groups)-1]
			}
			cur.agents = append(cur.agents, strings.ToLower(val))
			inAgents = true
		case "allow", "disallow":
			inAgents = false
			if cur == nil || val == "" {
				continue // an empty disallow allows everything
			}
			if key == "allow" {
				cur.rules.allow = append(cur.rules.allow, val)
			} else {
				cur.rules.disallow = append(cur.rules.disallow, val)
			}
		default:
			inAgents = false
		}
	}
	var mine, star robotsRules
	found := false
	for _, g := range groups {
		for _, a := range g.agents {
			switch {
			case a == "*":
				star.allow = append(star.allow, g.rules.allow...)
				star.disallow = append(star.disallow, g.rules.disallow...)
			case a != "" && strings.HasPrefix(token, a), a != "" && strings.HasPrefix(a, token):
				found = true
				mine.allow = append(mine.allow, g.rules.allow...)
				mine.disallow = append(mine.disallow, g.rules.disallow...)
			}
		}
	}
	if found {
		return mine
	}
	return star
}

// allowed reports whether path may be fetched: the longest matching rule wins, an allow on
// a tie, and a path no rule matches is allowed.
func (r robotsRules) allowed(path string) bool {
	if path == "" {
		path = "/"
	}
	best, allow := -1, true
	for _, p := range r.allow {
		if n := matchLen(p, path); n > best {
			best, allow = n, true
		}
	}
	for _, p := range r.disallow {
		if n := matchLen(p, path); n > best {
			best, allow = n, false
		}
	}
	return allow
}

// matchLen is the length of pattern p when it matches path (RFC 9309 §2.2.3: "*" any run
// of characters, "$" the end), else -1.
func matchLen(p, path string) int {
	anchored := strings.HasSuffix(p, "$")
	pat := strings.TrimSuffix(p, "$")
	if !wildMatch(pat, path, anchored) {
		return -1
	}
	return len(p)
}

// wildMatch matches pat (with "*") against the start of s (all of s when anchored).
func wildMatch(pat, s string, anchored bool) bool {
	parts := strings.Split(pat, "*")
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	if len(parts) == 1 {
		return !anchored || s == ""
	}
	for i, part := range parts[1:] {
		last := i == len(parts)-2
		if last && anchored {
			return strings.HasSuffix(s, part)
		}
		j := strings.Index(s, part)
		if j < 0 {
			return false
		}
		s = s[j+len(part):]
	}
	return true
}
