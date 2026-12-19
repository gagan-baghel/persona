package categories

import (
	"crypto/rand"
	"encoding/hex"
)

// Copies of root helpers the categories use, each with its source: the root keeps its own for its other callers.

// purposeTriage is the Inbox triage's model purpose (inbox_hub.go).
const purposeTriage = "inbox.triage"

// randomHex is n random bytes in hex (service.go).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// clipRunesTo is s cut to its first n runes (text.go).
func clipRunesTo(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
