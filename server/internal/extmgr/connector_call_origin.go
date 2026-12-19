package extmgr

import (
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/connector"
)

// connectorCallOrigin is the calling conversation's connector context as callConnector saw it before an approval
// card waits: the authenticated connector.CallContext (track, track kind, categories, conversation id, origin
// device) and the owner-caller mark. actions.describe ran under it; actions.do must run under the same one.
//
// The owner's later answer runs Apply under the resolution's context (server/internal/assistant/approval_resolve.go
// after a 75s detach, or ExecuteDurableApproval after a restart), which carries neither. Without restoring them the
// extension sees an empty origin_device_id on actions.do and takes the approved write for an unattended background
// call. The mcp_tools write path snapshots the same context for the same reason (assistant_tools_write.go).
type connectorCallOrigin struct {
	cc    connector.CallContext
	hasCC bool
	owner bool
}

// snapshotConnectorCallOrigin copies ctx's connector context; Categories is cloned so a later change to the caller's
// slice cannot alter what the write is sent with, and nil (not known) stays distinct from empty (general).
func snapshotConnectorCallOrigin(ctx context.Context) connectorCallOrigin {
	cc, ok := connector.CallContextOf(ctx)
	if ok && cc.Categories != nil {
		cc.Categories = slices.Clone(cc.Categories)
	}
	return connectorCallOrigin{cc: cc, hasCC: ok, owner: connector.OwnerCallerOf(ctx)}
}

// restore puts the original call's context on applyCtx, replacing whatever the resolution context carried. A call
// that had no CallContext gets an empty one: on the wire that is the same as none (serve.CallFromContext sends no
// fields, Categories absent means not known), and it masks any context the resolution request may carry, so a
// background call is never upgraded to an attended one. The owner mark is set either way, never inherited.
func (o connectorCallOrigin) restore(applyCtx context.Context) context.Context {
	cc := connector.CallContext{}
	if o.hasCC {
		cc = o.cc
	}
	applyCtx = connector.WithCallContext(applyCtx, cc)
	if o.owner {
		return connector.WithOwnerCaller(applyCtx)
	}
	return connector.WithoutOwnerCaller(applyCtx)
}

// connectorCallOriginMeta is connectorCallOrigin as persisted in a durable connector approval (prepared_durable.go).
// Categories is a pointer so nil (not known, taken for sensitive) and [] (general) survive a round trip, as in
// serve.CallFrom. Descriptors written before these fields existed decode to the zero value: no CallContext and no
// owner mark, so a replay never invents an origin device or an owner caller.
type connectorCallOriginMeta struct {
	CallContext        bool      `json:"call_context,omitempty"`
	CallTrack          string    `json:"call_track,omitempty"`
	CallTrackKind      string    `json:"call_track_kind,omitempty"`
	CallCategories     *[]string `json:"call_categories,omitempty"`
	CallConversationID string    `json:"call_conversation_id,omitempty"`
	CallOriginDeviceID string    `json:"call_origin_device_id,omitempty"`
	OwnerCaller        bool      `json:"owner_caller,omitempty"`
}

func (o connectorCallOrigin) meta() connectorCallOriginMeta {
	m := connectorCallOriginMeta{OwnerCaller: o.owner}
	if !o.hasCC {
		return m
	}
	m.CallContext = true
	m.CallTrack, m.CallTrackKind = o.cc.Track, o.cc.TrackKind
	m.CallConversationID, m.CallOriginDeviceID = o.cc.ConversationID, o.cc.OriginDeviceID
	if o.cc.Categories != nil {
		cats := slices.Clone(o.cc.Categories)
		m.CallCategories = &cats
	}
	return m
}

func (m connectorCallOriginMeta) origin() connectorCallOrigin {
	o := connectorCallOrigin{owner: m.OwnerCaller}
	if !m.CallContext {
		return o
	}
	o.hasCC = true
	o.cc = connector.CallContext{
		Track: m.CallTrack, TrackKind: m.CallTrackKind,
		ConversationID: m.CallConversationID, OriginDeviceID: m.CallOriginDeviceID,
	}
	if m.CallCategories != nil {
		o.cc.Categories = append([]string{}, *m.CallCategories...)
	}
	return o
}
