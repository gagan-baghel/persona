package autonomy

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/autonomy/taint"
	"github.com/nwverse/persona/server/internal/proto"
)

// The external-data taint engine lives in package taint. An Engine keeps a Tracker, whose methods it forwards below,
// and these forward the package's functions for callers outside autonomy.

// WithExternalDataTurnContext marks ctx as executing inside an untrusted external-data turn.
func WithExternalDataTurnContext(ctx context.Context) context.Context {
	return taint.WithExternalDataTurnContext(ctx)
}

// IsExternalDataTurnContext reports whether ctx was tagged as an untrusted external-data turn.
func IsExternalDataTurnContext(ctx context.Context) bool { return taint.IsExternalDataTurnContext(ctx) }

// MarkIndirectCtx returns ctx tagged as an indirect external-data turn when indirect is true.
func MarkIndirectCtx(ctx context.Context, indirect bool) context.Context {
	return taint.MarkIndirectCtx(ctx, indirect)
}

// DetectExternalDataTurn is the reason a dispatched turn's text, MessageSource and meeting flag show untrusted
// third-party content, or "" (taint.DetectExternalDataTurn).
func DetectExternalDataTurn(text string, source *proto.MessageSource, isMeeting bool) string {
	return taint.DetectExternalDataTurn(text, source, isMeeting)
}

// tracker is e's taint tracking: nil for a nil Engine, whose taint methods do nothing and report no taint, as a nil
// Tracker's.
func (e *Engine) tracker() *taint.Tracker {
	if e == nil {
		return nil
	}
	return &e.extData
}

// TrackTurnSource is taint.Tracker.TrackTurnSource.
func (e *Engine) TrackTurnSource(machine string, p map[string]any, source *proto.MessageSource, isMeeting bool, now time.Time) {
	e.tracker().TrackTurnSource(machine, p, source, isMeeting, now)
}

// TrackSendAnswer is taint.Tracker.TrackSendAnswer.
func (e *Engine) TrackSendAnswer(machine string, p map[string]any, res json.RawMessage, answered, refused bool, now time.Time) {
	e.tracker().TrackSendAnswer(machine, p, res, answered, refused, now)
}

// RestoreRelayMark is taint.Tracker.RestoreRelayMark.
func (e *Engine) RestoreRelayMark(session, id, text string, source *proto.MessageSource, queued bool, tried ...time.Time) {
	e.tracker().RestoreRelayMark(session, id, text, source, queued, tried...)
}

// MarkExternalDataTurn is taint.Tracker.MarkExternalDataTurn.
func (e *Engine) MarkExternalDataTurn(machine, session, reason string, now time.Time) {
	e.tracker().MarkExternalDataTurn(machine, session, reason, now)
}

// MarkExternalDataTurnForMessage is taint.Tracker.MarkExternalDataTurnForMessage.
func (e *Engine) MarkExternalDataTurnForMessage(machine, session, clientMsgID, reason string, now time.Time) {
	e.tracker().MarkExternalDataTurnForMessage(machine, session, clientMsgID, reason, now)
}

// NoteExternalDataEchoJSON is taint.Tracker.NoteExternalDataEchoJSON.
func (e *Engine) NoteExternalDataEchoJSON(machine, method string, params json.RawMessage) {
	e.tracker().NoteExternalDataEchoJSON(machine, method, params)
}

// NoteNodeTurnJSON is taint.Tracker.NoteNodeTurnJSON.
func (e *Engine) NoteNodeTurnJSON(machine string, p json.RawMessage) {
	e.tracker().NoteNodeTurnJSON(machine, p)
}

// TrackInputQueued is taint.Tracker.TrackInputQueued.
func (e *Engine) TrackInputQueued(machine string, p map[string]any, res json.RawMessage, now time.Time) {
	e.tracker().TrackInputQueued(machine, p, res, now)
}

// NoteExternalDataQueue is taint.Tracker.NoteExternalDataQueue.
func (e *Engine) NoteExternalDataQueue(machine, session, status string, queued int) {
	e.tracker().NoteExternalDataQueue(machine, session, status, queued)
}

// NoteExternalDataTurnStarted is taint.Tracker.NoteExternalDataTurnStarted.
func (e *Engine) NoteExternalDataTurnStarted(machine, session string) {
	e.tracker().NoteExternalDataTurnStarted(machine, session)
}

// NoteExternalDataTurnListed is taint.Tracker.NoteExternalDataTurnListed.
func (e *Engine) NoteExternalDataTurnListed(machine, session string, newTurn bool) {
	e.tracker().NoteExternalDataTurnListed(machine, session, newTurn)
}

// ClearExternalDataTurnOnTurnEnded is taint.Tracker.ClearExternalDataTurnOnTurnEnded.
func (e *Engine) ClearExternalDataTurnOnTurnEnded(machine, session string) {
	e.tracker().ClearExternalDataTurnOnTurnEnded(machine, session)
}

// ClearExternalDataTurn is taint.Tracker.ClearExternalDataTurn.
func (e *Engine) ClearExternalDataTurn(machine, session string) {
	e.tracker().ClearExternalDataTurn(machine, session)
}

// ClearExternalDataTurnForHumanSend is taint.Tracker.ClearExternalDataTurnForHumanSend.
func (e *Engine) ClearExternalDataTurnForHumanSend(machine, session, clientMsgID, text string, now time.Time) {
	e.tracker().ClearExternalDataTurnForHumanSend(machine, session, clientMsgID, text, now)
}

// ClearExternalDataTurnForMessage is taint.Tracker.ClearExternalDataTurnForMessage.
func (e *Engine) ClearExternalDataTurnForMessage(ctx context.Context, machine, session, clientMsgID string) {
	e.tracker().ClearExternalDataTurnForMessage(ctx, machine, session, clientMsgID)
}

// ClearExternalDataTurnForUserSpoke is taint.Tracker.ClearExternalDataTurnForUserSpoke.
func (e *Engine) ClearExternalDataTurnForUserSpoke(ctx context.Context, machine, session, clientMsgID, text string) {
	e.tracker().ClearExternalDataTurnForUserSpoke(ctx, machine, session, clientMsgID, text)
}

// HasExternalDataTurn is taint.Tracker.HasExternalDataTurn.
func (e *Engine) HasExternalDataTurn(machine, session string, now time.Time) bool {
	return e.tracker().HasExternalDataTurn(machine, session, now)
}

// NoteSendTurn is taint.Tracker.NoteSendTurn.
func (e *Engine) NoteSendTurn(machine, session, clientMsgID, text string, viaMarked bool, now time.Time) {
	e.tracker().NoteSendTurn(machine, session, clientMsgID, text, viaMarked, now)
}

// NoteFirstTurn is taint.Tracker.NoteFirstTurn.
func (e *Engine) NoteFirstTurn(machine, session, clientMsgID, text string, viaMarked bool, now time.Time) {
	e.tracker().NoteFirstTurn(machine, session, clientMsgID, text, viaMarked, now)
}
