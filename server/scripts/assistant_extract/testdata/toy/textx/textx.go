// Package textx is the toy's text library.
package textx

import "strings"

// OneLine joins s's lines.
func OneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// Clip cuts s to n runes.
func Clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
