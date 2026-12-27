package patcher

import (
	"strconv"
	"strings"
)

// CompareVersion compares two dotted version strings.
// Semantics match RevokeMsgPatcher: empty version is treated as greater than
// any non-empty version so an empty EndVersion represents an unbounded upper limit.
// Returns 1 if v1 > v2, -1 if v1 < v2, 0 if equal.
func CompareVersion(v1, v2 string) int {
	v1 = strings.TrimSpace(v1)
	v2 = strings.TrimSpace(v2)
	if v1 == "" && v2 == "" {
		return 0
	}
	if v1 == "" {
		return 1
	}
	if v2 == "" {
		return -1
	}
	p1 := splitVersionParts(v1)
	p2 := splitVersionParts(v2)
	maxLen := len(p1)
	if len(p2) > maxLen {
		maxLen = len(p2)
	}
	for i := 0; i < maxLen; i++ {
		var n1, n2 int
		if i < len(p1) {
			n1 = p1[i]
		}
		if i < len(p2) {
			n2 = p2[i]
		}
		if n1 > n2 {
			return 1
		}
		if n1 < n2 {
			return -1
		}
	}
	return 0
}

func splitVersionParts(v string) []int {
	norm := strings.ReplaceAll(v, "-", ".")
	norm = strings.ReplaceAll(norm, "_", ".")
	raw := strings.Split(norm, ".")
	parts := make([]int, 0, len(raw))
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		// Parse leading numeric prefix if any suffix exists.
		end := 0
		for end < len(s) && s[end] >= '0' && s[end] <= '9' {
			end++
		}
		if end == 0 {
			parts = append(parts, 0)
			continue
		}
		n, err := strconv.Atoi(s[:end])
		if err != nil {
			parts = append(parts, 0)
			continue
		}
		parts = append(parts, n)
	}
	return parts
}

// IsInVersionRange returns true when start < ver <= end.
// Empty end means no upper bound; empty start means no lower bound.
func IsInVersionRange(ver, start, end string) bool {
	ver = strings.TrimSpace(ver)
	if ver == "" {
		return false
	}
	startOK := strings.TrimSpace(start) == "" || CompareVersion(ver, start) > 0
	endOK := strings.TrimSpace(end) == "" || CompareVersion(ver, end) <= 0
	return startOK && endOK
}
