package spaceprofile

import (
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// ListKind says how a listing tool selects spaces: the caller's own space by default, the main space, an explicit
// named space, or all accessible spaces. The zero ListKind is invalid; only its constructors make one, and every
// method raises a defect on it.
type ListKind struct{ listKind uint8 }

// ListKindOwnSpace selects only the caller's own space (the SpaceProfile default).
func ListKindOwnSpace() ListKind { return ListKind{listKind: 1} }

// ListKindMainSpace selects only the main space ("").
func ListKindMainSpace() ListKind { return ListKind{listKind: 2} }

// ListKindExplicitSpace selects one explicitly named space.
func ListKindExplicitSpace() ListKind { return ListKind{listKind: 3} }

// ListKindAll selects conversations or tasks across every accessible space.
func ListKindAll() ListKind { return ListKind{listKind: 4} }

// ListKindVisitor is told which listing mode was chosen.
type ListKindVisitor interface {
	VisitOwnSpace()
	VisitMainSpace()
	VisitExplicitSpace()
	VisitAll()
}

// Accept tells v which listing mode x represents; the zero ListKind is a defect.
func (x ListKind) Accept(v ListKindVisitor) {
	switch x.listKind {
	case 1:
		v.VisitOwnSpace()
	case 2:
		v.VisitMainSpace()
	case 3:
		v.VisitExplicitSpace()
	case 4:
		v.VisitAll()
	default:
		defect.Raise("spaceprofile.ListKind.Accept", "the zero ListKind")
	}
}

// IsAll reports whether x spans every accessible space.
func (x ListKind) IsAll() bool {
	x.known("spaceprofile.ListKind.IsAll")
	return x == ListKindAll()
}

func (x ListKind) known(where string) {
	var zero ListKind
	if x == zero {
		defect.Raise(where, "the zero ListKind")
	}
}

// ScopeRequest is the parsed scope and optional explicit space requested by a list tool call. The zero ScopeRequest is
// invalid; ParseScopeRequest never makes one, and ResolveListScope raises a defect on it.
type ScopeRequest struct {
	kind   ListKind
	target Slug
}

// ParseScopeRequest parses rawScope ("", "own", "space", "main", "all") and an optional explicit space filter into a
// ScopeRequest. When hasExplicitSpace is true, rawSpace overrides rawScope ("" means the main space).
func ParseScopeRequest(rawScope string, hasExplicitSpace bool, rawSpace string) (out outcome.Of[ScopeRequest, Fail]) {
	if hasExplicitSpace {
		slug, sf := outcome.Unpack(ParseSlug(rawSpace))
		if sf != nil {
			return out.Err(sf)
		}
		if slug.IsMain() {
			return out.Ok(ScopeRequest{kind: ListKindMainSpace(), target: SlugMain()})
		}
		return out.Ok(ScopeRequest{kind: ListKindExplicitSpace(), target: slug})
	}
	switch strings.ToLower(strings.TrimSpace(rawScope)) {
	case "", "own", "space":
		return out.Ok(ScopeRequest{kind: ListKindOwnSpace(), target: SlugMain()})
	case "main":
		return out.Ok(ScopeRequest{kind: ListKindMainSpace(), target: SlugMain()})
	case "all":
		return out.Ok(ScopeRequest{kind: ListKindAll(), target: SlugMain()})
	default:
		var parts []fail.Invalid
		parts = wrong(parts, false, "spaceprofile.scope.invalid", "scope")
		return out.Err(invalidParts(parts))
	}
}

// ScopeRequestVisitor is told the requested list kind and target space.
type ScopeRequestVisitor interface {
	VisitScopeRequest(ListKind, Slug)
}

// Accept tells v the request's kind and target space; the zero ScopeRequest is a defect.
func (r ScopeRequest) Accept(v ScopeRequestVisitor) {
	r.known("spaceprofile.ScopeRequest.Accept")
	v.VisitScopeRequest(r.kind, r.target)
}

func (r ScopeRequest) known(where string) {
	var zero ScopeRequest
	if r == zero {
		defect.Raise(where, "the zero ScopeRequest")
	}
}

// ListScope is the resolved space filter for a list tool. The zero ListScope is invalid; DefaultListScope,
// NewListScope, and ResolveListScope never make one, and every method raises a defect on it.
type ListScope struct {
	kind  ListKind
	space Slug
}

// NewListScope constructs a ListScope for kind and space. A zero kind is a defect.
func NewListScope(kind ListKind, space Slug) ListScope {
	kind.known("spaceprofile.NewListScope")
	return ListScope{kind: kind, space: space}
}

// DefaultListScope returns the default list scope for caller: caller's own space only.
func DefaultListScope(caller Slug) ListScope {
	return ListScope{kind: ListKindOwnSpace(), space: caller}
}

// ResolveListScope resolves req for a caller in space caller. When req asks for the default (own space), the result
// scopes to caller's own space; explicit "main", explicit space, and "all" widen or redirect the listing.
func ResolveListScope(caller Slug, req ScopeRequest) ListScope {
	req.known("spaceprofile.ResolveListScope")
	switch req.kind {
	case ListKindOwnSpace():
		return ListScope{kind: ListKindOwnSpace(), space: caller}
	case ListKindMainSpace():
		return ListScope{kind: ListKindMainSpace(), space: SlugMain()}
	case ListKindExplicitSpace():
		return ListScope{kind: ListKindExplicitSpace(), space: req.target}
	case ListKindAll():
		return ListScope{kind: ListKindAll(), space: SlugMain()}
	default:
		defect.Raise("spaceprofile.ResolveListScope", "the zero ListKind")
		return ListScope{}
	}
}

// ListScopeVisitor is told the resolved list kind and space.
type ListScopeVisitor interface {
	VisitListScope(ListKind, Slug)
}

// Accept tells v the scope's kind and space; the zero ListScope is a defect.
func (s ListScope) Accept(v ListScopeVisitor) {
	s.known("spaceprofile.ListScope.Accept")
	v.VisitListScope(s.kind, s.space)
}

// Includes reports whether a conversation or task in target belongs to this scope.
func (s ListScope) Includes(target Slug) bool {
	s.known("spaceprofile.ListScope.Includes")
	switch s.kind {
	case ListKindAll():
		return true
	case ListKindMainSpace():
		return target.IsMain()
	default:
		return s.space.IsSame(target)
	}
}

// IsAll reports whether s lists across all accessible spaces.
func (s ListScope) IsAll() bool {
	s.known("spaceprofile.ListScope.IsAll")
	return s.kind == ListKindAll()
}

// IsMainOnly reports whether s selects only the main space.
func (s ListScope) IsMainOnly() bool {
	s.known("spaceprofile.ListScope.IsMainOnly")
	return s.kind != ListKindAll() && s.space.IsMain()
}

func (s ListScope) known(where string) {
	var zero ListScope
	if s == zero {
		defect.Raise(where, "the zero ListScope")
	}
}
