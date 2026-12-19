package hub

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/apns"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// pushErrorSummaryMax bounds the sanitized error summary stored in hub_push_sent.last_error and forwarded to managers.
const (
	pushErrorSummaryMax = 160
	pushTitleSummaryMax = 160
	pushBodySummaryMax  = 400
)

var (
	pushErrorURLPattern    = lazyre.New(`https?://\S+`)
	pushErrorBearerPattern = lazyre.New(`(?i)\bBearer\s+\S+`)
	pushErrorTokenPattern  = lazyre.New(`\b[0-9a-fA-F]{32,}\b`)
)

// pushTrackMeta binds one alert push's logical hub_push_sent.push_id to its transport outcome aggregation and optional
// zero-acceptance failure callback to the originating manager.
type pushTrackMeta struct {
	pushID         string
	notificationID string
	manager        string
	relatedKey     string
	level          string
	title          string
	body           string
	// waitLive is true when the caller will invoke setLiveDelivered after notifyWSFrom finishes, so the
	// zero-acceptance manager event does not fire before live WebSocket / Web Push reach is known.
	waitLive       bool
	onZeroAccepted func(manager string, ev assistantwire.PushDeliveryFailed)
}

// pushDeliveryTracker aggregates per-device APNs/relay pushResult outcomes for one logical alert push, writes the
// final counts and outcome back to hub_push_sent once all targeted devices finish, and reports zero-acceptance
// failures to the originating manager when no live WebSocket or Web Push delivery took the push.
type pushDeliveryTracker struct {
	mu             sync.Mutex
	pusher         *Pusher
	meta           pushTrackMeta
	total          int
	done           int
	accepted       int
	refused        int
	unknown        int
	lastErr        string
	liveReady      bool
	liveDelivered  bool
	outcomeWritten bool
	finalOutcome   db.PushSentOutcome
	failureSent    bool
}

func (p *Pusher) newDeliveryTracker(meta pushTrackMeta, total int) *pushDeliveryTracker {
	if p == nil || meta.pushID == "" || total <= 0 {
		return nil
	}
	return &pushDeliveryTracker{
		pusher: p,
		meta:   meta,
		total:  total,
	}
}

func (t *pushDeliveryTracker) record(result pushResult, err error) {
	if t == nil {
		return
	}
	var (
		writeOutcome bool
		out          db.PushSentOutcome
		notifyFail   bool
	)
	t.mu.Lock()
	switch result {
	case pushAccepted:
		t.accepted++
	case pushRefused:
		t.refused++
	default:
		t.unknown++
	}
	if result != pushAccepted && err != nil {
		if summary := sanitizePushError(err); summary != "" {
			t.lastErr = summary
		}
	}
	t.done++
	if t.done == t.total && !t.outcomeWritten {
		t.outcomeWritten = true
		out = t.buildOutcomeLocked()
		t.finalOutcome = out
		writeOutcome = true
		if out.AcceptedCount == 0 && (!t.meta.waitLive || t.liveReady) && !t.liveDelivered && !t.failureSent {
			t.failureSent = true
			notifyFail = true
		}
	}
	t.mu.Unlock()
	if writeOutcome {
		t.pusher.recordPushOutcome(out)
	}
	if notifyFail {
		t.emitZeroAccepted(out)
	}
}

// setLiveDelivered records whether a live WebSocket client or Web Push subscription took the push, releasing any
// pending zero-acceptance manager notification if all targeted APNs/relay devices already finished with zero accepted.
func (t *pushDeliveryTracker) setLiveDelivered(live bool) {
	if t == nil {
		return
	}
	var (
		notifyFail bool
		out        db.PushSentOutcome
	)
	t.mu.Lock()
	t.liveReady = true
	t.liveDelivered = live
	if t.outcomeWritten && t.finalOutcome.AcceptedCount == 0 && !t.liveDelivered && !t.failureSent {
		t.failureSent = true
		out = t.finalOutcome
		notifyFail = true
	}
	t.mu.Unlock()
	if notifyFail {
		t.emitZeroAccepted(out)
	}
}

func (t *pushDeliveryTracker) buildOutcomeLocked() db.PushSentOutcome {
	outcome := db.PushOutcomeRefused
	switch {
	case t.accepted > 0:
		outcome = db.PushOutcomeAccepted
	case t.unknown > 0:
		outcome = db.PushOutcomeUnknown
	}
	lastErr := t.lastErr
	if t.refused == 0 && t.unknown == 0 {
		lastErr = ""
	}
	return db.PushSentOutcome{
		PushID:           t.meta.pushID,
		Outcome:          outcome,
		AcceptedCount:    t.accepted,
		RefusedCount:     t.refused,
		UnknownCount:     t.unknown,
		LastErrorSummary: lastErr,
	}
}

func (t *pushDeliveryTracker) emitZeroAccepted(out db.PushSentOutcome) {
	if t.meta.manager == "" {
		return
	}
	cb := t.meta.onZeroAccepted
	if cb == nil {
		cb = t.pusher.onZeroAccepted
	}
	if cb == nil {
		return
	}
	ev := assistantwire.PushDeliveryFailed{
		PushID:         assistantwire.PushID(t.meta.pushID),
		NotificationID: assistantwire.NotificationID(t.meta.notificationID),
		RelatedKey:     t.meta.relatedKey,
		Level:          t.meta.level,
		Title:          t.meta.title,
		Body:           t.meta.body,
		Outcome:        assistantwire.PushDeliveryOutcome(out.Outcome),
		Reason:         out.LastErrorSummary,
		RefusedCount:   out.RefusedCount,
		UnknownCount:   out.UnknownCount,
	}
	t.pusher.sends.Add(1)
	go func() {
		defer t.pusher.sends.Done()
		cb(t.meta.manager, ev)
	}()
}

func (h *Hub) pushZeroAccepted(manager string, ev assistantwire.PushDeliveryFailed) {
	if h == nil || manager == "" {
		return
	}
	h.asstOf(manager).notify(assistantwire.EventPushDeliveryFailed, ev)
}

func apnsStatusError(res apns.Result) error {
	if reason := strings.TrimSpace(res.Reason); reason != "" {
		return fmt.Errorf("APNs %d %s", res.Status, reason)
	}
	return fmt.Errorf("APNs %d", res.Status)
}

// sanitizePushError turns a push transport or preparation error into a short, single-line summary safe to persist in
// hub_push_sent.last_error and forward to managers. It strips request URLs (which carry APNs device tokens or relay
// URLs), bearer credentials, remote IP:port endpoints, and raw hex tokens.
func sanitizePushError(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, errRelayOff):
		return "relay disabled in private network mode"
	case errors.Is(err, errRegistrationChanged):
		return "push registration changed before dispatch"
	case errors.Is(err, apns.ErrInvalidDeviceToken):
		return "invalid device token"
	case errors.Is(err, context.DeadlineExceeded):
		return "request timeout"
	case errors.Is(err, context.Canceled):
		return "request canceled"
	}
	var refusal *relayRefusal
	if errors.As(err, &refusal) {
		parts := []string{fmt.Sprintf("relay %d", refusal.status)}
		if reason := strings.TrimSpace(refusal.reason); reason != "" {
			parts = append(parts, reason)
		} else if msg := strings.TrimSpace(refusal.msg); msg != "" {
			parts = append(parts, msg)
		}
		return clipPushError(scrubPushErrorText(strings.Join(parts, " ")))
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return "request timeout"
		}
		if ue.Err != nil {
			err = ue.Err
		}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "network timeout"
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		if opErr.Err != nil {
			return clipPushError(scrubPushErrorText(fmt.Sprintf("%s: %v", opErr.Op, opErr.Err)))
		}
		return clipPushError(scrubPushErrorText(opErr.Op + " failed"))
	}
	return clipPushError(scrubPushErrorText(err.Error()))
}

func scrubPushErrorText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = pushErrorURLPattern.ReplaceAllString(s, "<url>")
	s = pushErrorBearerPattern.ReplaceAllString(s, "Bearer <redacted>")
	s = pushErrorTokenPattern.ReplaceAllString(s, "<token>")
	return strings.TrimSpace(s)
}

func clipPushError(s string) string {
	return clipPushText(s, pushErrorSummaryMax)
}

func clipPushText(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
