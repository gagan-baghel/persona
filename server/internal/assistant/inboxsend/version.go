package inboxsend

// DraftVersion is the immutable slice of the live reply card a version check needs.
// The root builds it under the book lock from the current suggestion; the package
// never sees the mutable item. Fields are unexported so the new library starts at the
// domain ratchet's zero record count; NewDraftVersion is the only constructor.
type DraftVersion struct {
	present           bool
	suggestionVersion int
	kind              string
	handback          bool
	allowHandback     bool

	expectedVersion int
	strict          bool

	workbenchZero       bool
	verifiedUnversioned bool
}

// NewDraftVersion captures the live card and the caller's version request.
func NewDraftVersion(present bool, suggestionVersion int, kind string, handback bool, expectedVersion int, strict bool) DraftVersion {
	return DraftVersion{
		present: present, suggestionVersion: suggestionVersion, kind: kind, handback: handback,
		expectedVersion: expectedVersion, strict: strict,
	}
}

// WithHandbackAllowed permits a matching Handback reply card to pass. The draft
// generation fence historically only checked presence/kind/version and therefore
// accepted Handback cards; send confirmation separately rejects Handback.
func (d DraftVersion) WithHandbackAllowed() DraftVersion {
	d.allowHandback = true
	return d
}

// WithWorkbenchZero marks the legacy unversioned Workbench retry and records whether
// the root proved its durable attempt matches and is not a known failure.
func (d DraftVersion) WithWorkbenchZero(verified bool) DraftVersion {
	d.workbenchZero = true
	d.verifiedUnversioned = verified
	return d
}

// VersionVerdict is the typed result of a draft/card version verification.
type VersionVerdict struct {
	stale         bool
	unversionedOK bool
}

// Stale reports the request does not match the live card.
func (v VersionVerdict) Stale() bool { return v.stale }

// UnversionedOK reports an allowed legacy unversioned Workbench retry.
func (v VersionVerdict) UnversionedOK() bool { return v.unversionedOK }

// CheckDraftVersion encodes the version fences shared by draft generation and send
// preparation:
//
//   - a positive expected version must name the current reply card; Handback cards
//     are rejected unless the caller explicitly allows them (the draft-generation
//     fence historically accepted them; send confirmation rejects Handback itself);
//   - a strict policy-scoped draft must name a positive version;
//   - the legacy Workbench unversioned retry (expected 0) proceeds only after the
//     root proves the durable attempt matches and is not a known failure.
func CheckDraftVersion(d DraftVersion) VersionVerdict {
	if d.expectedVersion > 0 {
		if !d.present || d.kind != "reply" || d.suggestionVersion != d.expectedVersion ||
			d.handback && !d.allowHandback {
			return VersionVerdict{stale: true}
		}
		return VersionVerdict{}
	}
	if d.strict {
		return VersionVerdict{stale: true}
	}
	if d.workbenchZero {
		if !d.verifiedUnversioned {
			return VersionVerdict{stale: true}
		}
		return VersionVerdict{unversionedOK: true}
	}
	return VersionVerdict{}
}

// MailTarget is the mail target the live reply card answered.
type MailTarget struct {
	uid     *uint32
	version *string
}

// NewMailTarget captures the card's explicit mail references.
func NewMailTarget(uid *uint32, version *string) MailTarget {
	return MailTarget{uid: uid, version: version}
}

// CheckMailTarget reports whether the request's explicit mail refs still match the
// card's target. A supplied UID or version must equal the card's.
func (m MailTarget) Matches(reqUID *uint32, reqVersion *string) bool {
	if reqUID != nil && (m.uid == nil || *reqUID != *m.uid) {
		return false
	}
	if reqVersion != nil && (m.version == nil || *reqVersion != *m.version) {
		return false
	}
	return true
}

// MailRefsPresent reports whether the request carried either mail reference.
func MailRefsPresent(uid *uint32, version *string) bool {
	return uid != nil || version != nil
}
