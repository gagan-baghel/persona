package uiplacements

import (
	"math"
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Key is an entry or region's stable namespaced identifier. The zero Key is no identifier.
type Key struct{ key string }

const lowerLetters = "abcdefghijklmnopqrstuvwxyz"
const lowerAlphanumerics = lowerLetters + "0123456789"

func validNamespace(name string) bool {
	return name != "" && strings.ContainsRune(lowerLetters, rune(name[0])) &&
		strings.Trim(name, lowerAlphanumerics+"_-") == ""
}

// ParseKey checks the syntax. Namespace grants and uniqueness across declarations belong to the composition root.
func ParseKey(raw string) (out outcome.Of[Key, Fail]) {
	namespace, path, ok := strings.Cut(raw, "/")
	if !ok || !validNamespace(namespace) {
		return out.Err(bad("key"))
	}
	for segment := range strings.SplitSeq(path, "/") {
		if segment == "" || !strings.ContainsRune(lowerAlphanumerics, rune(segment[0])) ||
			strings.Trim(segment, lowerAlphanumerics+"._-") != "" {
			return out.Err(bad("key"))
		}
	}
	return out.Ok(Key{key: raw})
}

func (k Key) known() {
	if k == (Key{}) {
		defect.Raise("uiplacements.Key", "the zero Key")
	}
}

// Wire returns the identifier for the adapter.
func (k Key) Wire() string { return k.key }

// Owner identifies the single record a batch can examine and edit. The zero Owner is no record.
type Owner struct {
	kind    ownerKind
	hub     ownerHub
	manager ownerManager
}

type ownerKind struct{ kind string }

type ownerHub struct{ hub string }

type ownerManager struct{ manager string }

// ParseOwner identifies a Hub's public record or a Manager's private record.
func ParseOwner(kind, hub, manager string) (out outcome.Of[Owner, Fail]) {
	if (kind != "hub_public" && kind != "assistant_private") || hub == "" || manager == "" {
		return out.Err(bad("owner"))
	}
	return out.Ok(Owner{ownerKind{kind}, ownerHub{hub}, ownerManager{manager}})
}

// Revision is an opaque layout version. The zero Revision is no version.
type Revision struct{ revision string }

// ParseRevision validates a layout version without interpreting it.
func ParseRevision(raw string) (out outcome.Of[Revision, Fail]) {
	if raw == "" {
		return out.Err(bad("revision"))
	}
	return out.Ok(Revision{revision: raw})
}

// Wire returns the opaque revision for the adapter.
func (r Revision) Wire() string { return r.revision }

// Digest names the recommendation a person previewed. The zero Digest is no recommendation.
type Digest struct{ digest string }

// ParseDigest validates a recommendation digest without interpreting it.
func ParseDigest(raw string) (out outcome.Of[Digest, Fail]) {
	if raw == "" {
		return out.Err(bad("digest"))
	}
	return out.Ok(Digest{digest: raw})
}

// Scope names the shared layer, a form factor, or a client's form factor. The zero Scope is unspecified.
type Scope struct{ scope string }

// ParseScope retains a scope from a stored row, including scopes introduced by a newer writer.
func ParseScope(raw string) Scope { return Scope{scope: raw} }

func (s Scope) editable() bool { return len(s.layers()) != 0 }

// layers returns the applicable scopes in inheritance order. An unrecognized scope has no applicable layers.
func (s Scope) layers() []Scope {
	global := Scope{scope: "global"}
	switch s.scope {
	case "global":
		return []Scope{global}
	case "compact", "regular":
		return []Scope{global, s}
	}
	client, formFactor, ok := strings.Cut(s.scope, ":")
	if ok && (formFactor == "compact" || formFactor == "regular") && validNamespace(client) {
		return []Scope{global, Scope{scope: formFactor}, s}
	}
	return nil
}

// Wire returns the scope for the adapter.
func (s Scope) Wire() string { return s.scope }

// Location is a region in one scope. The zero Location is no region.
type Location struct {
	scope Scope
	key   Key
}

// NewLocation identifies a region in the given scope.
func NewLocation(scope Scope, region Key) Location {
	region.known()
	if scope == (Scope{}) {
		defect.Raise("uiplacements.NewLocation", "the zero Scope")
	}
	return Location{scope: scope, key: region}
}

// Visibility is the intent for an entry. The zero Visibility is no intent.
type Visibility struct{ visibility string }

// ParseVisibility keeps the stored spelling. Only known values may be written by an operation.
func ParseVisibility(raw string) Visibility { return Visibility{visibility: raw} }

func (v Visibility) editable() bool {
	switch v.visibility {
	case "pinned", "more", "hidden":
		return true
	}
	return false
}

// Wire returns the visibility for the adapter.
func (v Visibility) Wire() string { return v.visibility }

// Slot is an opaque position within a region. The zero Slot is no position.
type Slot struct{ slot string }

// ParseSlot reads a position without restricting the catalog's vocabulary.
func ParseSlot(raw string) (out outcome.Of[Slot, Fail]) {
	if strings.TrimSpace(raw) == "" {
		return out.Err(bad("slot"))
	}
	return out.Ok(Slot{slot: raw})
}

// Wire returns the position for the adapter.
func (value Slot) Wire() string { return value.slot }

// EntryVariant identifies one entry's presentation. The zero EntryVariant is no variant.
type EntryVariant struct{ entryVariant string }

// ParseEntryVariant reads an open identifier independent of a region's variant.
func ParseEntryVariant(raw string) (out outcome.Of[EntryVariant, Fail]) {
	if strings.TrimSpace(raw) == "" {
		return out.Err(bad("entryVariant"))
	}
	return out.Ok(EntryVariant{entryVariant: raw})
}

// Wire returns the entry variant for the adapter.
func (value EntryVariant) Wire() string { return value.entryVariant }

// Limit is a region's pinned-entry limit. The zero Limit is a limit of zero.
type Limit struct{ limit int }

// ParseLimit validates a region limit. A zero limit is an explicit choice.
func ParseLimit(raw int) (out outcome.Of[Limit, Fail]) {
	if raw < 0 || raw > math.MaxInt32 {
		return out.Err(bad("limit"))
	}
	return out.Ok(Limit{limit: raw})
}

// Wire returns the limit for the adapter.
func (l Limit) Wire() int { return l.limit }

// Label is an implementation, variant, or group name from a domain declaration. The zero Label is empty.
type Label struct{ label string }

// ParseLabel reads an open declaration label.
func ParseLabel(raw string) Label { return Label{label: raw} }

// Wire returns the declaration label for the adapter.
func (l Label) Wire() string { return l.label }
