package agysubagent

import (
	"maps"
	"slices"

	"github.com/nwverse/persona/server/internal/proto"
)

// Claim describes a local runtime session claiming an Antigravity CLI conversation.
type Claim struct {
	session string
	live    bool
}

// NewClaim constructs a Claim for a local runtime session owning an Antigravity conversation.
func NewClaim(session string, live bool) Claim {
	return Claim{session: session, live: live}
}

// ReparentSessions redirects Antigravity subagent links (ParentSessionID, RootSessionID,
// and AskingParentSessionID) from suppressed agy-<conversation> rows to either the live
// herdr pane running that conversation (agyRuntimeIDs: paneSessionID -> "agy-<conversation>")
// or the local runtime session claiming it (claims: conversationUUID -> Claim).
// Live runtime claims override panes when both exist; panes override offline runtime claims.
func ReparentSessions(sessions []proto.Session, claims map[string]Claim, agyRuntimeIDs map[string]string) {
	if (len(claims) == 0 && len(agyRuntimeIDs) == 0) || len(sessions) == 0 {
		return
	}
	present := make(map[string]bool, len(sessions))
	for i := range sessions {
		present[sessions[i].SessionID] = true
	}
	var reparent map[string]string
	setTarget := func(from, to string) {
		if reparent == nil {
			reparent = make(map[string]string, len(claims)+len(agyRuntimeIDs))
		}
		reparent[from] = to
	}
	if len(agyRuntimeIDs) > 0 {
		for _, paneID := range slices.Sorted(maps.Keys(agyRuntimeIDs)) {
			agyID := agyRuntimeIDs[paneID]
			if agyID == "" || present[agyID] || !present[paneID] {
				continue
			}
			if _, exists := reparent[agyID]; !exists {
				setTarget(agyID, paneID)
			}
		}
	}
	for conv, claim := range claims {
		agyID := "agy-" + conv
		_, paneClaimed := reparent[agyID]
		if present[agyID] || !present[claim.session] || (paneClaimed && !claim.live) {
			continue
		}
		setTarget(agyID, claim.session)
	}
	if len(reparent) == 0 {
		return
	}
	for i := range sessions {
		s := &sessions[i]
		if target := reparent[s.ParentSessionID]; target != "" && target != s.SessionID {
			s.ParentSessionID = target
		}
		if target := reparent[s.RootSessionID]; target != "" && target != s.SessionID {
			s.RootSessionID = target
		}
		if target := reparent[s.AskingParentSessionID()]; target != "" && target != s.SessionID {
			s.SetAskingParentSessionID(target)
		}
	}
}
