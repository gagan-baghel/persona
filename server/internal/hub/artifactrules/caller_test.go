package artifactrules

import (
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

func TestCallerPermissions(t *testing.T) {
	locked := db.PublishedArtifact{OwnerStateLocked: true}
	guestOn := db.PublishedArtifact{GuestAppendEnabled: true}
	guestOnLocked := db.PublishedArtifact{GuestAppendEnabled: true, OwnerStateLocked: true}

	preview := NewPreviewCaller("p")
	owner := NewCaller(ModeOwner, db.PublishedArtifact{})
	ownerLocked := NewCaller(ModeOwner, locked)
	visitor := NewCaller(ModeVisitor, db.PublishedArtifact{})
	visitorGuest := NewCaller(ModeVisitor, guestOn)
	visitorGuestLocked := NewCaller(ModeVisitor, guestOnLocked)

	if preview.Mode() != ModePreview || preview.PreviewHash() != "p" {
		t.Fatalf("preview accessors = %q %q", preview.Mode(), preview.PreviewHash())
	}
	if got := visitor.AsOwner(); got.Mode() != ModeOwner || !got.CanWriteMine() {
		t.Fatalf("AsOwner did not promote the caller: %q", got.Mode())
	}

	// Write mine/public: preview and unlocked owner yes; locked owner and visitors no.
	for name, c := range map[string]Caller{
		"preview":      preview,
		"owner":        owner,
		"owner-locked": ownerLocked,
		"visitor":      visitor,
	} {
		wantWrite := name == "preview" || name == "owner"
		if c.CanWriteMine() != wantWrite || c.CanWritePublic() != wantWrite {
			t.Errorf("%s write mine/public = %v/%v, want %v", name, c.CanWriteMine(), c.CanWritePublic(), wantWrite)
		}
	}

	// Append: preview always; visitors only when the owner enabled guest append and the page is unlocked.
	if !preview.CanAppend() {
		t.Error("preview can always append")
	}
	if !visitorGuest.CanAppend() {
		t.Error("visitor can append when guest append is on and unlocked")
	}
	if visitor.CanAppend() {
		t.Error("visitor cannot append when the scope is off")
	}
	if visitorGuestLocked.CanAppend() {
		t.Error("visitor cannot append to a locked page")
	}
	if (NewCaller(ModeOwner, guestOnLocked)).CanAppend() {
		t.Error("owner append on a locked page must be false")
	}
	if !(NewCaller(ModeOwner, guestOn)).CanAppend() {
		t.Error("owner can append when guest scope is on and unlocked")
	}

	// Read: visitors cannot read the mine scope; everyone can read other scopes.
	if !owner.CanRead(db.ArtifactStateMine) || !preview.CanRead(db.ArtifactStateMine) {
		t.Error("owner/preview can read mine")
	}
	if visitor.CanRead(db.ArtifactStateMine) {
		t.Error("visitor cannot read mine")
	}
	if !visitor.CanRead(db.ArtifactStatePublicRead) {
		t.Error("visitor can read public-read")
	}
}
