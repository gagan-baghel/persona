package autonomy

import (
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

type externalDataTurnContextKey struct{}

// WithExternalDataTurnContext marks ctx as executing inside an untrusted external-data turn.
func WithExternalDataTurnContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, externalDataTurnContextKey{}, true)
}

// IsExternalDataTurnContext reports whether ctx was tagged as an untrusted external-data turn.
func IsExternalDataTurnContext(ctx context.Context) bool {
	v, _ := ctx.Value(externalDataTurnContextKey{}).(bool)
	return v
}

type externalDataKey struct {
	machine string
	session string
}

type externalDataMark struct {
	reason string
	at     time.Time
}

// MarkExternalDataTurn taints session on machine as currently processing untrusted external content
// until a verified owner turn starts, TurnEnded fires, or ExternalDataTurnTTL elapses.
func (e *Engine) MarkExternalDataTurn(machine, session, reason string, now time.Time) {
	if e == nil {
		return
	}
	session = strings.TrimSpace(session)
	if session == "" {
		return
	}
	if now.IsZero() {
		now = e.nowUTC()
	} else {
		now = now.UTC()
	}
	key := externalDataKey{machine: strings.TrimSpace(machine), session: session}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.extDataTurns == nil {
		e.extDataTurns = map[externalDataKey]externalDataMark{}
	}
	if _, exists := e.extDataTurns[key]; !exists && len(e.extDataTurns) >= maxExternalDataMarks {
		e.pruneExternalDataTurnsLocked(now)
	}
	e.extDataTurns[key] = externalDataMark{
		reason: strings.TrimSpace(reason),
		at:     now,
	}
}

// ClearExternalDataTurn clears any active external-data-turn taint mark on session.
func (e *Engine) ClearExternalDataTurn(machine, session string) {
	if e == nil {
		return
	}
	session = strings.TrimSpace(session)
	if session == "" {
		return
	}
	machine = strings.TrimSpace(machine)
	e.mu.Lock()
	if machine == "" {
		for k := range e.extDataTurns {
			if k.session == session {
				delete(e.extDataTurns, k)
			}
		}
	} else {
		delete(e.extDataTurns, externalDataKey{machine: machine, session: session})
		delete(e.extDataTurns, externalDataKey{machine: "", session: session})
	}
	e.mu.Unlock()
}

func (e *Engine) hasActiveExternalDataMarkLocked(key externalDataKey, now time.Time) bool {
	m, ok := e.extDataTurns[key]
	if !ok {
		return false
	}
	if now.Sub(m.at) > ExternalDataTurnTTL {
		delete(e.extDataTurns, key)
		return false
	}
	return true
}

// HasExternalDataTurn reports whether (machine, session) has an active external-data-turn taint mark.
func (e *Engine) HasExternalDataTurn(machine, session string, now time.Time) bool {
	if e == nil {
		return false
	}
	session = strings.TrimSpace(session)
	if session == "" {
		return false
	}
	if now.IsZero() {
		now = e.nowUTC()
	} else {
		now = now.UTC()
	}
	machine = strings.TrimSpace(machine)
	e.mu.Lock()
	defer e.mu.Unlock()
	if machine != "" {
		if e.hasActiveExternalDataMarkLocked(externalDataKey{machine: machine, session: session}, now) {
			return true
		}
		return e.hasActiveExternalDataMarkLocked(externalDataKey{machine: "", session: session}, now)
	}
	if e.hasActiveExternalDataMarkLocked(externalDataKey{machine: "", session: session}, now) {
		return true
	}
	for k, m := range e.extDataTurns {
		if k.session != session {
			continue
		}
		if now.Sub(m.at) > ExternalDataTurnTTL {
			delete(e.extDataTurns, k)
			continue
		}
		return true
	}
	return false
}

func (e *Engine) pruneExternalDataTurnsLocked(now time.Time) {
	for k, m := range e.extDataTurns {
		if now.Sub(m.at) > ExternalDataTurnTTL {
			delete(e.extDataTurns, k)
		}
	}
	for len(e.extDataTurns) >= maxExternalDataMarks {
		var oldestKey externalDataKey
		var oldestAt time.Time
		hasOldest := false
		for k, m := range e.extDataTurns {
			if !hasOldest || m.at.Before(oldestAt) ||
				(m.at.Equal(oldestAt) && (k.session < oldestKey.session || (k.session == oldestKey.session && k.machine < oldestKey.machine))) {
				oldestKey, oldestAt, hasOldest = k, m.at, true
			}
		}
		if !hasOldest {
			break
		}
		delete(e.extDataTurns, oldestKey)
	}
}

// DetectExternalDataTurn inspects a dispatched turn's text, MessageSource, and meeting flag to detect
// untrusted external or stranger-originated content injected into a conversation or Agent session.
func DetectExternalDataTurn(text string, source *proto.MessageSource, isMeeting bool) string {
	if isMeeting {
		return "meeting_turn"
	}
	if source != nil {
		if source.Kind == proto.SourceExtension {
			return "extension_event"
		}
		if source.Kind == proto.SourceNotice && strings.EqualFold(strings.TrimSpace(source.Title), "Inbox") {
			return "inbox_notice"
		}
	}
	if strings.Contains(text, "<persona-untrusted-inbox-event>") {
		return "inbox_forward_event"
	}
	if strings.Contains(text, "<persona_inbox_event>") {
		return "external_inbox_event"
	}
	return ""
}

// DetectExternalDataSend inspects a SendParams message for untrusted external-share or inbox-event payloads.
func DetectExternalDataSend(text string, viaMarked bool) string {
	if viaMarked {
		return "external_share_via"
	}
	return DetectExternalDataTurn(text, nil, false)
}
