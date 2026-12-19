package entitylinks

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/entityref"
	"github.com/nwverse/persona/server/internal/proto"
)

// ToEntityRef adapts a peer entity-graph proto.ResourceEntity into a validated dual-channel
// entityref.Ref without conflating it with the graph's "<kind>:<slug>" proto.EntityRef.
//
// When refAlias is empty, human_reference entities default to their canonical graph slug
// ("resource:<id>") while internal_key entities derive an opaque hash handle so raw internal
// keys never leak into outward context lines. Benign non-HTTP(S) URIs (such as local file://,
// git://, ssh://, mailto:, or relative paths) are omitted from display.url, whereas dangerous
// schemes (javascript:, data:, vbscript:) and control characters fail closed.
func ToEntityRef(e proto.ResourceEntity, refAlias string, role entityref.IDRole) (entityref.Ref, error) {
	rawID := string(e.ID)
	if containsControlRune(rawID) {
		return entityref.Ref{}, errors.New("entitylinks: resource id contains control characters")
	}
	if containsControlRune(refAlias) {
		return entityref.Ref{}, errors.New("entitylinks: ref alias contains control characters")
	}
	if containsControlRune(e.URI) {
		return entityref.Ref{}, errors.New("entitylinks: resource uri contains control characters")
	}

	resKind, err := parseResourceEntityKind(e.Kind)
	if err != nil {
		return entityref.Ref{}, err
	}
	kind, ok := mapResourceEntityKind(resKind)
	if !ok {
		return entityref.Ref{}, fmt.Errorf("entitylinks: unsupported resource kind %q", e.Kind)
	}

	machineKey := strings.TrimSpace(rawID)
	alias := strings.TrimSpace(refAlias)
	if alias == "" && machineKey != "" {
		if role.IsInternalKey() {
			alias = kind.String() + ":" + opaqueResourceHandle(machineKey)
		} else {
			alias = string(proto.ResourceEntityRef(proto.ResourceEntityID(machineKey)))
		}
	}

	opts := []entityref.RefOption{
		entityref.WithProvenance(entityref.SourceTool(), "entitylinks"),
	}
	if strings.TrimSpace(e.Title) != "" {
		opts = append(opts, entityref.WithDisplayName(e.Title))
	}
	displayURL, err := selectResourceDisplayURL(e.URI)
	if err != nil {
		return entityref.Ref{}, err
	}
	if displayURL != "" {
		opts = append(opts, entityref.WithDisplayURL(displayURL))
	}
	return entityref.NewRef(alias, kind, rawID, role, opts...)
}

func mapResourceEntityKind(k proto.ResourceEntityKind) (entityref.EntityKind, bool) {
	switch k {
	case proto.ResourceEntityPR:
		return entityref.KindPR(), true
	case proto.ResourceEntityIssue:
		return entityref.KindIssue(), true
	case proto.ResourceEntityDoc, proto.ResourceEntityNote, proto.ResourceEntityLink:
		return entityref.KindDoc(), true
	case proto.ResourceEntityBranch, proto.ResourceEntityCommit:
		return entityref.KindRepo(), true
	default:
		return entityref.EntityKind{}, false
	}
}

func opaqueResourceHandle(rawKey string) string {
	sum := sha256.Sum256([]byte(rawKey))
	return hex.EncodeToString(sum[:4])
}

func selectResourceDisplayURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	switch scheme := extractResourceURIScheme(trimmed); scheme {
	case "javascript", "data", "vbscript":
		return "", fmt.Errorf("entitylinks: resource uri uses unsafe scheme %q", scheme)
	case "http", "https":
		return trimmed, nil
	default:
		// Benign non-HTTP(S) URIs (file://, git://, ssh://, mailto:, relative paths) degrade
		// cleanly to no display.url so local paths never leak while preserving entity metadata.
		return "", nil
	}
}

func extractResourceURIScheme(s string) string {
	colon := strings.IndexByte(s, ':')
	if colon <= 0 {
		return ""
	}
	cand := s[:colon]
	for i := 0; i < len(cand); i++ {
		c := cand[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if i == 0 {
			if !isAlpha {
				return ""
			}
		} else if !isAlpha && !isDigit && c != '+' && c != '-' && c != '.' {
			return ""
		}
	}
	return strings.ToLower(cand)
}

func containsControlRune(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}
