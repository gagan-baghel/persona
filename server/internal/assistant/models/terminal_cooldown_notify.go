package models

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// notifyTerminalCooldown sends the owner the one reminder owed for a newly opened (provider, model) cooldown
// period. The book's Trip return value guarantees this runs at most once per period; notify=false skips it.
func (s *Component) notifyTerminalCooldown(ctx context.Context, key terminalCooldownKey, d time.Duration, err error) {
	if s.host == nil {
		return
	}
	if ctx == nil || ctx.Err() != nil {
		ctx = context.Background()
	}
	lang := s.host.Lang(ctx)
	reason := terminalCooldownReason(err)
	model := key.Model
	if model == "" {
		model = key.Provider
	}
	args := i18n.Args{
		"model":    i18n.Verbatim(model),
		"reason":   i18n.Verbatim(reason),
		"duration": i18n.Verbatim(formatTerminalCooldownDuration(lang, d)),
	}
	n := assistantwire.Notification{
		// The period's opened-at second makes the id unique across distinct outages while the Trip transition keeps
		// it stable within one period, so outbox retries never create a second reminder.
		ID:    fmt.Sprintf("terminal_cooldown:%s:%s:%d", key.Provider, key.Model, s.terminalCooldown.openedAtUnix(key)),
		Kind:  assistantwire.NotifyPush,
		Title: i18n.T(lang, "assistant-models.terminal_cooldown_notify_title"),
		Body:  i18n.T(lang, "assistant-models.terminal_cooldown_notify_body", args),
		// P0 + urgent gate: a model-wide pause changes what background work can run, and the owner must actually see
		// it rather than have push grading hold a P1 into the briefing list (observed ln_p1_held on this hub). One
		// alert per (provider, model) period keeps it non-spammy; the spending-cap owner alert uses the same pair.
		Level:      assistantwire.LevelP0,
		GateClass:  assistantwire.PushGateUrgent,
		RelatedKey: "terminal_cooldown:" + key.Provider + ":" + key.Model,
	}
	s.host.Push(withCard(ctx, platform.CardSourceTerminalCooldown), n)
}

// openedAtUnix reads the current entry's opened time for the notification id; zero when absent.
func (b *terminalCooldownBook) openedAtUnix(key terminalCooldownKey) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := b.entries[key]; e != nil {
		return e.openedAt.Unix()
	}
	return 0
}

// terminalCooldownReason is the sanitized original-error summary shown to the owner: the structured gateway
// message when present (redacted and clipped by ai), otherwise the one-line error text. Raw provider bodies are
// never sent through ai.GatewayErrorMessage for non-envelope answers. A trailing sentence punctuation is trimmed
// because the localized body supplies its own separator.
func terminalCooldownReason(err error) string {
	if err == nil {
		return ""
	}
	var reason string
	if msg := ai.GatewayErrorMessage(err); msg != "" {
		reason = msg
	} else {
		reason = textfmt.Clip(textfmt.OneLine(err.Error()), 200)
	}
	return strings.TrimRightFunc(reason, func(r rune) bool {
		return r == '.' || r == '。' || r == '!' || r == '！' || r == '?' || r == '？' || r == ';' || r == '；'
	})
}

// formatTerminalCooldownDuration renders the bounded term (1m–2h, possibly a fractional minute) in the owner's
// language without pulling another package's catalog into this component.
func formatTerminalCooldownDuration(lang i18n.Lang, d time.Duration) string {
	totalSeconds := int(d.Round(time.Second).Seconds())
	if totalSeconds < 60 {
		return i18n.T(lang, "assistant-models.terminal_cooldown_duration_seconds", i18n.Args{"count": totalSeconds})
	}
	totalMinutes := totalSeconds / 60
	if totalMinutes < 60 && totalSeconds%60 == 0 {
		return i18n.T(lang, "assistant-models.terminal_cooldown_duration_minutes", i18n.Args{"count": totalMinutes})
	}
	if totalMinutes < 60 {
		return i18n.T(lang, "assistant-models.terminal_cooldown_duration_minutes_seconds",
			i18n.Args{"minutes": totalMinutes, "seconds": totalSeconds % 60})
	}
	hours, minutes := totalMinutes/60, totalMinutes%60
	if minutes == 0 {
		return i18n.T(lang, "assistant-models.terminal_cooldown_duration_hours", i18n.Args{"count": hours})
	}
	return i18n.T(lang, "assistant-models.terminal_cooldown_duration_hours_minutes",
		i18n.Args{"hours": hours, "minutes": minutes})
}
