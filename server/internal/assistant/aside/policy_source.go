// Side-chat source authority for the aside component: decides whether a conversation that claims to be a side chat
// may act as its source conversation. It reads only what the manager recorded; a parent the model names is never an
// input.
package aside

import "errors"

// policySource is what the manager's books say about the caller. The zero value is an unreadable book.
type policySource struct {
	session, parent, startParent string
	aside, known, recorded       bool // the book's answer for the caller
	parentAside, parentReadable  bool // the book's answer for its source
	startKnown                   bool // the manager's own in-flight side-chat start names one source
}

// NewPolicySource is what the manager's books say: the caller's session, its recorded source (when aside), whether the
// book could be read and has an entry, the recorded source's own state, and the source an in-flight side-chat start
// names.
func NewPolicySource(session, parent string, aside, known, recorded, parentAside, parentReadable bool, startParent string, startKnown bool) policySource {
	return policySource{session: session, parent: parent, aside: aside, known: known, recorded: recorded,
		parentAside: parentAside, parentReadable: parentReadable, startParent: startParent, startKnown: startKnown}
}

// Resolve answers the source a claimed side chat acts as, and whether it is a side at all. An id the book has not
// recorded may still be the side the manager itself is starting: its runtime picks the id, so the node's first tool
// discovery arrives while assistant.send is still running, before the book can hold it. Only that in-flight start,
// never the caller's claim, may name the source; an unreadable book, a recorded non-side id, or concurrent starts that
// disagree fail closed with unverified.
func (src policySource) Resolve(claimed bool, unverified error, available func(string) error) (string, bool, error) {
	parent, aside := src.parent, src.aside
	if !aside && claimed && src.session != "" && !src.recorded && src.startKnown {
		parent, aside = src.startParent, true
	}
	if !src.known || !aside && claimed {
		if unverified == nil {
			unverified = errors.New("side chat source unverified")
		}
		return "", false, unverified
	}
	if !aside {
		return src.session, false, nil
	}
	if parent == "" || parent == src.session {
		return "", false, errors.New("the side chat has no valid source conversation")
	}
	if !src.parentReadable || src.parentAside {
		return "", false, errors.New("the side chat's source is unavailable")
	}
	if available == nil {
		return parent, true, nil
	}
	return parent, true, available(parent)
}
