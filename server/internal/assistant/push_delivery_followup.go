package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/notifylog"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/larkhost"
	"github.com/nwverse/persona/server/internal/prompts"
)

const (
	// pushDeliveryFailedTool marks the manager's follow-up note sent to wake a conversation after a notify_user
	// push finishes with zero accepted devices. Refused in turn, it leaves delivery without emitting another push.
	pushDeliveryFailedTool = "push_delivery_failed"

	// deliveryFollowupTurnTTL bounds how long a follow-up wake mark stays active if a turn-end status is missed.
	deliveryFollowupTurnTTL = 30 * time.Minute
	// feishuCopiedMaxAge bounds how long per-notification Feishu copy delivery marks are retained in memory.
	feishuCopiedMaxAge = 15 * time.Minute
	// p0FallbackClaimMaxAge bounds how long in-memory P0 Feishu fallback claims are retained.
	p0FallbackClaimMaxAge = 24 * time.Hour
	// maxFeishuFallbackBodyRunes bounds the body summary included in a P0 Feishu bot fallback DM.
	maxFeishuFallbackBodyRunes = 400
	// maxFollowupBodyExcerptRunes bounds the notification excerpt included in a conversation follow-up note.
	maxFollowupBodyExcerptRunes = 160
)

type deliveryFollowupTurn struct {
	sentAt  time.Time
	started bool
	endedAt time.Time
}

// deliveryFollowupTurnSent marks session as entering a turn woken by a push-delivery-failure follow-up.
// The returned rollback function clears this exact mark if the send fails before delivery.
func (s *Service) deliveryFollowupTurnSent(session string) func() {
	if session == "" {
		return func() {}
	}
	now := time.Now().UTC()
	mark := &deliveryFollowupTurn{sentAt: now}
	s.notifs.mu.Lock()
	if s.notifs.followupTurns == nil {
		s.notifs.followupTurns = map[string]*deliveryFollowupTurn{}
	}
	prev := s.notifs.followupTurns[session]
	s.notifs.followupTurns[session] = mark
	s.pruneFollowupTurnsLocked(now)
	s.notifs.mu.Unlock()
	return func() {
		s.notifs.mu.Lock()
		defer s.notifs.mu.Unlock()
		if s.notifs.followupTurns[session] != mark || mark.started {
			return
		}
		if prev != nil {
			s.notifs.followupTurns[session] = prev
		} else {
			delete(s.notifs.followupTurns, session)
		}
	}
}

func (s *Service) deliveryFollowupTurnStarted(session string, newTurn bool) {
	if session == "" {
		return
	}
	s.notifs.mu.Lock()
	defer s.notifs.mu.Unlock()
	t := s.notifs.followupTurns[session]
	if t == nil {
		return
	}
	switch {
	case !t.started && t.endedAt.IsZero():
		t.started = true
	case !t.endedAt.IsZero() && newTurn:
		delete(s.notifs.followupTurns, session)
	}
}

func (s *Service) clearDeliveryFollowupTurn(session string) {
	if session == "" {
		return
	}
	s.notifs.mu.Lock()
	delete(s.notifs.followupTurns, session)
	s.notifs.mu.Unlock()
}

func (s *Service) inDeliveryFollowupTurn(session string) bool {
	if session == "" {
		return false
	}
	now := time.Now().UTC()
	s.notifs.mu.Lock()
	defer s.notifs.mu.Unlock()
	t := s.notifs.followupTurns[session]
	if t == nil || !t.endedAt.IsZero() {
		return false
	}
	if now.Sub(t.sentAt) > deliveryFollowupTurnTTL {
		delete(s.notifs.followupTurns, session)
		return false
	}
	return true
}

func (s *Service) pruneFollowupTurnsLocked(now time.Time) {
	cutoff := now.Add(-deliveryFollowupTurnTTL)
	for sid, t := range s.notifs.followupTurns {
		if t == nil || t.sentAt.Before(cutoff) {
			delete(s.notifs.followupTurns, sid)
		}
	}
}

// markNotificationFeishuCopied records that notify_user's own Feishu copy already landed for notifID so a subsequent
// P0 push.delivery_failed event does not post a duplicate Feishu DM.
func (s *Service) markNotificationFeishuCopied(notifID string) {
	if notifID == "" {
		return
	}
	now := time.Now().UTC()
	s.notifs.mu.Lock()
	if s.notifs.feishuCopied == nil {
		s.notifs.feishuCopied = map[string]time.Time{}
	}
	s.notifs.feishuCopied[notifID] = now
	cutoff := now.Add(-feishuCopiedMaxAge)
	for id, at := range s.notifs.feishuCopied {
		if at.Before(cutoff) {
			delete(s.notifs.feishuCopied, id)
		}
	}
	s.notifs.mu.Unlock()
}

func (s *Service) notificationFeishuCopied(notifID string) bool {
	if notifID == "" {
		return false
	}
	now := time.Now().UTC()
	s.notifs.mu.Lock()
	defer s.notifs.mu.Unlock()
	at, ok := s.notifs.feishuCopied[notifID]
	if !ok {
		return false
	}
	if now.Sub(at) > feishuCopiedMaxAge {
		delete(s.notifs.feishuCopied, notifID)
		return false
	}
	return true
}

func (s *Service) pushDeliveryFailedAsync(ctx context.Context, ev PushDeliveryFailed) {
	s.notifs.deliveryWG.Add(1)
	go func() {
		defer s.notifs.deliveryWG.Done()
		s.notifyLog().PushDeliveryFailed(ctx, ev)
	}()
}

func (s *Service) dispatchDeliveryFailureFollowupAsync(ctx context.Context, id assistantwire.NotificationID) {
	if id == "" {
		return
	}
	s.notifs.deliveryWG.Add(1)
	go func() {
		defer s.notifs.deliveryWG.Done()
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		s.processNotificationDeliveryFailure(wctx, id)
	}()
}

// waitPushDeliveryFailed waits for any in-flight asynchronous push.delivery_failed handlers (tests).
func (s *Service) waitPushDeliveryFailed() {
	s.notifs.deliveryWG.Wait()
}

func p0FallbackKey(id assistantwire.NotificationID, pushID assistantwire.PushID) string {
	raw := string(id)
	if raw == "" {
		raw = string(pushID)
	}
	sum := sha256.Sum256([]byte("p0fb\x00" + raw))
	return "p0fb_" + hex.EncodeToString(sum[:16])
}

func (s *Service) claimP0FallbackLocked(key string, now time.Time) bool {
	if key == "" {
		return false
	}
	if s.notifs.p0FallbackClaimed == nil {
		s.notifs.p0FallbackClaimed = map[string]time.Time{}
	}
	cutoff := now.Add(-p0FallbackClaimMaxAge)
	for k, at := range s.notifs.p0FallbackClaimed {
		if at.Before(cutoff) {
			delete(s.notifs.p0FallbackClaimed, k)
		}
	}
	if _, exists := s.notifs.p0FallbackClaimed[key]; exists {
		return false
	}
	s.notifs.p0FallbackClaimed[key] = now
	return true
}

// processNotificationDeliveryFailure executes the owner-decided post-failure actions for notification id:
//  1. For P0 pushes, attempt one Feishu bot private DM via the already-configured Feishu bot (no duplicate sends)
//     and record the fallback result on the durable notification record.
//  2. For notify_user notifications originating in a conversation, unless P0 Feishu fallback already reached the owner
//     or this notification was sent in a follow-up-woken turn, post a localized follow-up note and wake the
//     conversation at most once.
func (s *Service) processNotificationDeliveryFailure(ctx context.Context, id assistantwire.NotificationID) {
	if id == "" {
		return
	}
	now := time.Now().UTC()

	// Step 1: P0 Feishu bot DM fallback (at most once per notification).
	var (
		doFallback bool
		fbRec      assistantwire.NotificationRecord
		fbKey      string
	)
	s.notifs.mu.Lock()
	if err := s.notifyLog().LoadLocked(ctx); err != nil {
		s.notifs.mu.Unlock()
		s.logf("assistant: load notifications for delivery follow-up: %v", err)
		return
	}
	idx := slices.IndexFunc(s.notifs.items, func(x assistantwire.NotificationRecord) bool { return x.ID == id })
	if idx < 0 {
		s.notifs.mu.Unlock()
		return
	}
	rec := s.notifs.items[idx]
	if rec.DeliveryFailed && rec.PushLevel == assistantwire.LevelP0 && rec.FallbackStatus == "" {
		key := p0FallbackKey(rec.ID, rec.PushID)
		if s.claimP0FallbackLocked(key, now) {
			doFallback = true
			fbRec = rec
			fbKey = key
		}
	}
	s.notifs.mu.Unlock()

	if doFallback {
		status, fbReason := s.runP0FeishuFallback(ctx, fbRec, fbKey)
		s.notifs.mu.Lock()
		if err := s.notifyLog().LoadLocked(ctx); err == nil {
			if i := slices.IndexFunc(s.notifs.items, func(x assistantwire.NotificationRecord) bool { return x.ID == id }); i >= 0 {
				s.notifs.items[i].FallbackChannel = channel.Feishu
				s.notifs.items[i].FallbackStatus = status
				s.notifs.items[i].FallbackReason = fbReason
				if err := s.notifyLog().SaveLocked(ctx, time.Now().UTC()); err != nil {
					s.logf("assistant: save notifications after P0 Feishu fallback: %v", err)
				}
			}
		}
		s.notifs.mu.Unlock()
		s.broadcastEvent(ctx, assistantwire.NotificationsChangedEvent{Type: assistantwire.EventNotificationsChanged})
	}

	// Step 2: Originating conversation follow-up note & wake once (with loop prevention).
	var (
		doFollowup bool
		wakeRec    assistantwire.NotificationRecord
	)
	s.notifs.mu.Lock()
	if err := s.notifyLog().LoadLocked(ctx); err != nil {
		s.notifs.mu.Unlock()
		return
	}
	idx = slices.IndexFunc(s.notifs.items, func(x assistantwire.NotificationRecord) bool { return x.ID == id })
	if idx >= 0 {
		r := &s.notifs.items[idx]
		eligible := r.DeliveryFailed &&
			r.Kind == assistantwire.NotificationKindNotifyUser &&
			r.SessionID != "" &&
			!r.DeliveryFollowupSent &&
			!r.DeliverySuppressWake &&
			r.FallbackStatus != assistantwire.PushFallbackSent
		if eligible {
			r.DeliveryFollowupSent = true
			wakeRec = *r
			doFollowup = true
			if err := s.notifyLog().SaveLocked(ctx, time.Now().UTC()); err != nil {
				s.logf("assistant: save notifications before delivery follow-up: %v", err)
			}
		}
	}
	s.notifs.mu.Unlock()

	if !doFollowup {
		return
	}
	s.broadcastEvent(ctx, assistantwire.NotificationsChangedEvent{Type: assistantwire.EventNotificationsChanged})

	text := prompts.RenderPushDeliveryFailed(prompts.PushDeliveryFailed{
		Language:       answerLanguage(s.hello(ctx).Locale),
		NotificationID: string(wakeRec.ID),
		Title:          strings.TrimSpace(wakeRec.Title),
		BodyExcerpt:    clip(oneLine(wakeRec.Body), maxFollowupBodyExcerptRunes),
		Outcome:        string(wakeRec.DeliveryOutcome),
		Reason:         strings.TrimSpace(wakeRec.DeliveryReason),
		FallbackFailed: wakeRec.FallbackStatus == assistantwire.PushFallbackFailed,
		FallbackReason: strings.TrimSpace(wakeRec.FallbackReason),
	})
	s.relayOrQueueOn(ctx, string(wakeRec.MachineID), string(wakeRec.SessionID), relayMsg{
		From:      string(wakeRec.ID),
		FromTitle: "Persona",
		Tool:      pushDeliveryFailedTool,
		Text:      text,
		OnceID:    "pushfail:" + string(wakeRec.ID),
		At:        time.Now().UTC(),
	})
}

func (s *Service) runP0FeishuFallback(ctx context.Context, rec assistantwire.NotificationRecord, key string) (assistantwire.PushFallbackStatus, string) {
	if s.notificationFeishuCopied(string(rec.ID)) {
		s.logf("assistant: P0 Feishu fallback skipped duplicate send for %s (already copied to Feishu)", rec.ID)
		return assistantwire.PushFallbackSent, ""
	}
	if s.larkAbsent() {
		return assistantwire.PushFallbackNotConfigured, ""
	}
	st, err := s.chat().Status(ctx)
	if err != nil {
		if errors.Is(err, larkhost.ErrNoChannel) || answered(err) {
			return assistantwire.PushFallbackNotConfigured, ""
		}
		reason := clip(oneLine(err.Error()), notifylog.MaxBodyRunes)
		s.logf("assistant: P0 Feishu fallback status failed (%s): %v", rec.ID, err)
		return assistantwire.PushFallbackFailed, reason
	}
	if !st.Ready || strings.TrimSpace(st.Owner) == "" {
		return assistantwire.PushFallbackNotConfigured, ""
	}
	card, fallback := s.p0FeishuFallbackCard(ctx, rec)
	postCtx := feishuSendAs(ctx, "push_fallback", string(rec.MachineID), string(rec.SessionID))
	if _, err := s.chat().Post(postCtx, larkhost.Target{}, "", card, fallback, key); err != nil {
		reason := clip(oneLine(err.Error()), notifylog.MaxBodyRunes)
		s.logf("assistant: P0 Feishu fallback post failed (%s): %v", rec.ID, err)
		return assistantwire.PushFallbackFailed, reason
	}
	return assistantwire.PushFallbackSent, ""
}

func (s *Service) p0FeishuFallbackCard(ctx context.Context, rec assistantwire.NotificationRecord) (*botcard.Card, string) {
	l := s.botLang(ctx)
	title := clip(strings.TrimSpace(rec.Title), notifylog.MaxTitleRunes)
	if title == "" {
		title = i18n.T(l, "assistant-notify.feishu_fallback_tag")
	}
	bodySummary := clip(strings.TrimSpace(rec.Body), maxFeishuFallbackBodyRunes)
	note := i18n.T(l, "assistant-notify.feishu_fallback_note")
	if reason := strings.TrimSpace(rec.DeliveryReason); reason != "" {
		note = i18n.T(l, "assistant-notify.feishu_fallback_note_reason", i18n.Args{"reason": reason})
	}
	card := botcard.NewCard(title, botcard.Red, title).
		Tag(i18n.T(l, "assistant-notify.feishu_fallback_tag"), botcard.Red)
	if bodySummary != "" {
		card.Markdown(botcard.CardMarkdown(bodySummary))
	}
	card.Meta(botcard.EscapeMarkdown(note))
	if rec.SessionID != "" {
		if btn := s.openButton(ctx, string(rec.MachineID), string(rec.SessionID)); btn != nil {
			card.Buttons(btn)
		}
	}
	parts := []string{title}
	if bodySummary != "" {
		parts = append(parts, bodySummary)
	}
	parts = append(parts, note)
	return card, strings.Join(parts, "\n\n")
}
