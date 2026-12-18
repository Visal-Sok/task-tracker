package config

import (
	"fmt"
	"regexp"
)

// KindTags and AreaTags are shared by every project.
var (
	KindTags = []string{"feature", "bug", "hotfix", "perf", "refactor", "chore", "docs", "test", "security", "infra", "deps", "data", "spike", "debt", "cleanup"}
	AreaTags = []string{"ui", "ux", "a11y", "api", "mobile", "reports", "integrations"}
	// GenericTags mark fixes and small improvements, the only tasks that
	// may stand alone without an epic.
	GenericTags = []string{"bug", "hotfix", "chore", "cleanup", "debt", "refactor", "perf", "deps", "docs", "test", "security"}
)

// IsGeneric reports whether any tag marks generic work.
func IsGeneric(tags []string) bool {
	for _, t := range tags {
		for _, g := range GenericTags {
			if t == g {
				return true
			}
		}
	}
	return false
}

var tagRe = regexp.MustCompile(`^[a-z0-9-]+$`)

// KnownTags is the shared vocabulary plus the project's own tags.
func (p Project) KnownTags() []string {
	out := append(append(append([]string{}, KindTags...), AreaTags...), p.Tags...)
	return out
}

// CheckTags errors on malformed tags and warns on unknown ones, naming the
// closest known tag within edit distance 2.
func CheckTags(tags []string, known []string) ([]string, error) {
	var warnings []string
	for _, t := range tags {
		if !tagRe.MatchString(t) {
			return nil, fmt.Errorf("invalid tag %q: use lowercase letters, digits and dashes", t)
		}
		if contains(known, t) {
			continue
		}
		best, bestD := "", 3
		for _, k := range known {
			if d := levenshtein(t, k); d < bestD {
				best, bestD = k, d
			}
		}
		if best != "" {
			warnings = append(warnings, fmt.Sprintf("unknown tag %q (did you mean %q?)", t, best))
		} else {
			warnings = append(warnings, fmt.Sprintf("unknown tag %q", t))
		}
	}
	return warnings, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func levenshtein(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
