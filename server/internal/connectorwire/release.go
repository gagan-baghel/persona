package connectorwire

import (
	"encoding/json"
	"strings"
	"unicode"
)

// ReleaseEntity identifies one verified release across connectors. Scope is a namespace, workspace or service;
// IDs stay strings, including leading zeros and IDs larger than a JavaScript integer. A zero value is unusable.
// ReleaseID is the original provider release identifier, never a numeric value.
type ReleaseID string

type ReleaseEntity struct {
	Platform string    `json:"platform"`
	Site     string    `json:"site"`
	Scope    string    `json:"scope"`
	ID       ReleaseID `json:"id"`
}

// Key returns a collision-free identity, or empty for an invalid reference. No normalization aliases identities.
func (e *ReleaseEntity) Key() string {
	if e == nil {
		return ""
	}
	for _, s := range []string{e.Platform, e.Site, e.Scope, string(e.ID)} {
		if s == "" || len(s) > 256 || strings.TrimSpace(s) != s || strings.ContainsAny(s, "/\\?#") {
			return ""
		}
		for _, c := range s {
			if unicode.IsControl(c) || unicode.IsSpace(c) {
				return ""
			}
		}
	}
	raw, _ := json.Marshal([4]string{e.Platform, e.Site, e.Scope, string(e.ID)})
	return string(raw)
}
