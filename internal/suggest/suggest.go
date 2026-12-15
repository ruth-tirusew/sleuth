// Package suggest finds what a user probably meant to type: a command, a field name.
package suggest

import "strings"

// Closest returns the option that typed is most likely a typo of: one that starts with it (at
// least two characters typed), else the nearest within two edits. "" when nothing is close.
func Closest(typed string, options []string) string {
	best, bestD := "", 3
	for _, o := range options {
		if len(typed) >= 2 && strings.HasPrefix(o, typed) {
			return o
		}
		if d := distance(typed, o); d < bestD {
			best, bestD = o, d
		}
	}
	return best
}

// distance is the Levenshtein edit distance between a and b.
func distance(a, b string) int {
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
