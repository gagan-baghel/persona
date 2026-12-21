package assistant

import (
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/notifygate"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The decision-rights gate's side of the root package (internal/assistant/notifygate): the gate and its Host, the
// root's names for what tools.go and fleet_tools.go call, and the owner quotes' bookkeeping. A one-time owner_quote
// authorizes one notification; the quotes used up are kept on the notifications book (notificationBook,
// notifylog_wire.go) under its lock, and saved in the store.

// notifyGate is the Service's decision-rights gate for notify_user and phone_notify (internal/assistant/notifygate),
// with the low-distraction switch's override and a track's push_cap. It holds no state, so each use makes it on the
// Service, a Service a test builds as a literal too; the switch's override is the Service's pushQuiet.
func (s *Service) notifyGate() *notifygate.Component {
	return notifygate.New(notifyGateHost{s, s}, &s.pushQuiet, cardNotifyScheduled, cardNotifyOwnerAsked, reportLead)
}

// notifyGateHost is the gate's Host: the Service it forwards to, held in a field (platform_host.go says why).
type notifyGateHost struct {
	platform.Base
	s *Service
}

var _ notifygate.Host = notifyGateHost{}

func (h notifyGateHost) AttentionNow(ctx context.Context) assistantwire.Attention {
	return h.s.attentionNow(ctx)
}

func (h notifyGateHost) ConversationSpace(ctx context.Context, id string) (space string, known bool) {
	return h.s.conversationSpace(ctx, id)
}

func (h notifyGateHost) InboxOrigin(ctx context.Context, machine, id string) (inbox, known bool) {
	return h.s.inboxOrigin(ctx, machine, id)
}

func (h notifyGateHost) IsMain(ctx context.Context, id string) bool { return h.s.isMain(ctx, id) }

func (h notifyGateHost) MainAndSupervisor(ctx context.Context) (main, supervisor string) {
	cfg := h.s.settings(ctx)
	return cfg.Main, cfg.BackgroundSupervisor
}

func (h notifyGateHost) OwnerSubscribedExternalWatch(ctx context.Context, machine, session string, now time.Time) bool {
	return h.s.ownerSubscribedExternalWatch(ctx, machine, session, now)
}

func (h notifyGateHost) QuoteConsumed(ctx context.Context, token string, now time.Time) bool {
	return h.s.isOwnerQuoteConsumed(ctx, token, now)
}

func (h notifyGateHost) Schedule() *schedule.Component { return h.s.schedule() }

// TaskOrigin reads the conversations' origins: session's, when it is OriginTask and its machine matches.
func (h notifyGateHost) TaskOrigin(machine, session string) string {
	origins, ok := h.s.conversationOrigins()
	if !ok {
		return ""
	}
	if o, found := origins[session]; found && o.origin == OriginTask && (machine == "" || o.machine == "" || o.machine == machine) {
		return o.ref
	}
	return ""
}

// Tracks are the registry's tracks as the gate reads them (trackRow, tracks_api.go).
func (h notifyGateHost) Tracks(ctx context.Context) []notifygate.Track {
	list := h.s.tracks(ctx)
	out := make([]notifygate.Track, len(list))
	for i := range list {
		out[i] = &trackRow{list[i]}
	}
	return out
}

// notifyGateDecision is the gate's verdict, under the name tools.go and fleet_tools.go read it.
type notifyGateDecision = notifygate.Decision

// classifyNotifyAlert is the gate's class for a notify_user call (notifygate.Component.Classify), as tools.go calls it.
func (s *Service) classifyNotifyAlert(ctx context.Context, machine, session, rawLevel, ownerQuote, defaultSource string, now time.Time) notifyGateDecision {
	return s.notifyGate().Classify(ctx, machine, session, rawLevel, ownerQuote, defaultSource, now)
}

// evaluatePhoneNotifyGate is the gate's verdict on a phone_notify call (notifygate.Component.EvaluatePhoneNotify), as
// fleet_tools.go calls it.
func (s *Service) evaluatePhoneNotifyGate(ctx context.Context, machine, session, space, rawLevel, ownerQuote string, now time.Time) (allow bool, heldReason string, decision notifyGateDecision) {
	return s.notifyGate().EvaluatePhoneNotify(ctx, machine, session, space, rawLevel, ownerQuote, now)
}

// phoneNotifyHeldText is a held phone_notify's answer (notifygate.HeldText), as fleet_tools.go calls it.
var phoneNotifyHeldText = notifygate.HeldText

// augmentPhoneNotifyTools adds the gate's arguments to phone_notify's schema (notifygate.AugmentPhoneNotifyTools), as
// fleet_tools.go calls it.
var augmentPhoneNotifyTools = notifygate.AugmentPhoneNotifyTools

const (
	notifyOwnerQuotesKey   = "assistant.notify_owner_quotes"
	maxNotifyOwnerQuotes   = 200
	notifyOwnerQuoteMaxAge = 14 * 24 * time.Hour
)

type consumedOwnerQuote struct {
	Key string    `json:"key"`
	At  time.Time `json:"at"`
}

func (s *Service) loadOwnerQuotesLocked(ctx context.Context) {
	if s.notifs.quotesLoaded {
		return
	}
	if st := s.store(); st != nil {
		var saved []consumedOwnerQuote
		if found, err := st.Setting(ctx, notifyOwnerQuotesKey, &saved); err == nil && found {
			s.notifs.ownerQuotes = saved
		} else if err != nil {
			s.logf("assistant: load consumed owner quotes: %v", err)
			return
		}
	}
	s.notifs.quotesLoaded = true
}

func (s *Service) isOwnerQuoteConsumed(ctx context.Context, token string, now time.Time) bool {
	if token == "" {
		return false
	}
	cutoff := now.Add(-notifyOwnerQuoteMaxAge)
	s.notifs.mu.Lock()
	defer s.notifs.mu.Unlock()
	s.loadOwnerQuotesLocked(ctx)
	for _, q := range s.notifs.ownerQuotes {
		if q.Key == token && (q.At.IsZero() || q.At.After(cutoff)) {
			return true
		}
	}
	return false
}

func (s *Service) consumeOwnerNotifyQuote(ctx context.Context, token string, now time.Time) {
	if token == "" {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	cutoff := now.Add(-notifyOwnerQuoteMaxAge)
	s.notifs.mu.Lock()
	defer s.notifs.mu.Unlock()
	s.loadOwnerQuotesLocked(ctx)
	s.notifs.ownerQuotes = slices.DeleteFunc(s.notifs.ownerQuotes, func(q consumedOwnerQuote) bool {
		return q.Key == token || (!q.At.IsZero() && q.At.Before(cutoff))
	})
	s.notifs.ownerQuotes = append(s.notifs.ownerQuotes, consumedOwnerQuote{Key: token, At: now.UTC()})
	if len(s.notifs.ownerQuotes) > maxNotifyOwnerQuotes {
		s.notifs.ownerQuotes = slices.Clone(s.notifs.ownerQuotes[len(s.notifs.ownerQuotes)-maxNotifyOwnerQuotes:])
	}
	if st := s.store(); st != nil && s.notifs.quotesLoaded {
		if err := st.PutSetting(ctx, notifyOwnerQuotesKey, s.notifs.ownerQuotes); err != nil {
			s.logf("assistant: save consumed owner quotes: %v", err)
		}
	}
}
