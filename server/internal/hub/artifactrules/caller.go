package artifactrules

import (
	"github.com/nwverse/persona/server/internal/db"
)

// Caller modes for a platform request: the page's owner (a live owner session for the page's owner), a visitor,
// or the owner previewing a draft (only the preview's temporary data).
const (
	ModeOwner   = "owner"
	ModeVisitor = "visitor"
	ModePreview = "preview"
)

// Caller is who a platform request speaks for. Its fields stay unexported so a new library package introduces no
// exported-field record; NewCaller builds it and the accessors read it inside and outside the package.
type Caller struct {
	mode        string
	art         db.PublishedArtifact // published pages
	previewHash string               // previews
}

// NewCaller builds a published-page caller (visitor or owner) for the resolved page.
func NewCaller(mode string, art db.PublishedArtifact) Caller {
	return Caller{mode: mode, art: art}
}

// NewPreviewCaller builds a caller acting on one preview's temporary state.
func NewPreviewCaller(previewHash string) Caller {
	return Caller{mode: ModePreview, previewHash: previewHash}
}

// Mode reports owner, visitor or preview.
func (c Caller) Mode() string { return c.mode }

// Art reports the resolved published page (zero for a preview).
func (c Caller) Art() db.PublishedArtifact { return c.art }

// PreviewHash reports the preview token hash (empty for a published page).
func (c Caller) PreviewHash() string { return c.previewHash }

// AsOwner returns the same caller acting as the verified owner.
func (c Caller) AsOwner() Caller {
	c.mode = ModeOwner
	return c
}

// CanWriteMine reports whether the caller may write the page's own state.
func (c Caller) CanWriteMine() bool {
	return c.mode == ModePreview || (c.mode == ModeOwner && !c.art.OwnerStateLocked)
}

// CanWritePublic reports whether the caller may write the public-read scope.
func (c Caller) CanWritePublic() bool { return c.CanWriteMine() }

// CanAppend reports whether the caller may add a guest-append entry: anyone on a published page whose owner
// turned the scope on and did not make its data read-only, and the owner in a preview (its temporary data).
func (c Caller) CanAppend() bool {
	return c.mode == ModePreview || (c.art.GuestAppendEnabled && !c.art.OwnerStateLocked)
}

// CanRead reports whether the caller may read the given scope.
func (c Caller) CanRead(scope string) bool {
	return scope != db.ArtifactStateMine || c.mode != ModeVisitor
}
