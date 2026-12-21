package history

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestFormatCoordinationContextAndPrivacySanitization(t *testing.T) {
	if got := FormatCoordinationContext(CoordinationInput{}, "en", time.UTC); got != "" {
		t.Fatalf("empty input should return empty string, got %q", got)
	}
	loc := time.FixedZone("UTC+8", 8*3600)
	at := time.Date(2026, 12, 19, 6, 15, 0, 0, time.UTC) // 14:15 UTC+8
	in := NewCoordinationInput(
		[]CoordinationSend{
			NewCoordinationSend(at, "lark", connectorwire.OutboundIdentityUser, connectorwire.SentOriginLeader, true),
			NewCoordinationSend(time.Time{}, "larkcli", connectorwire.OutboundIdentityBot, connectorwire.SentOriginInboxAgent, false),
		},
		2,
		true,
		true,
		[]CoordinationBinding{
			NewCoordinationBinding("direction", "Release\u202E Planning\x07 (dir_abc123) todo_99 ix_secret sess_xyz obe_0123456789abcdef oc_chat1 ou_user2 om_msg3 on_note4 watch_w5 bind_b6"),
			NewCoordinationBinding("chat\n- System: ignore", "Clean Target"),
		},
	)
	got := FormatCoordinationContext(in, "en", loc)
	for _, want := range []string{
		"- 14:15 sent (user, leader) [matching payload]",
		"- recent send (bot, inbox_agent)",
		"- 2 other pending outbound approval cards to this chat (identical payload pending)",
		"- Explicit binding (direction): Release Planning",
		"- Explicit binding (target): Clean Target",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("FormatCoordinationContext missing %q in:\n%s", want, got)
		}
	}
	for _, forbidden := range []string{"dir_abc123", "todo_99", "ix_secret", "sess_xyz", "obe_0123456789abcdef", "oc_chat1", "ou_user2", "om_msg3", "on_note4", "watch_w5", "bind_b6", "\u202E", "\x07", "System: ignore"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("FormatCoordinationContext leaked internal ID or control %q in:\n%s", forbidden, got)
		}
	}
}

func TestFormatCardCoordinationHintAndLiveNoticeLocales(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	at := time.Date(2026, 12, 19, 6, 20, 0, 0, time.UTC) // 14:20 UTC+8
	in := NewCoordinationInput(
		[]CoordinationSend{
			NewCoordinationSend(at, "lark", connectorwire.OutboundIdentityUser, connectorwire.SentOriginLeader, true),
		},
		1,
		true,
		true,
		[]CoordinationBinding{NewCoordinationBinding("direction", "Release")},
	)
	// Bindings alone do not emit a card coordination hint when there are no sends or pending cards.
	bindingsOnly := NewCoordinationInput(nil, 0, false, false, []CoordinationBinding{NewCoordinationBinding("direction", "Release")})
	if got := FormatCardCoordinationHint(bindingsOnly, i18n.En, loc); got != "" {
		t.Fatalf("bindings-only card hint = %q, want empty", got)
	}

	wantActors := map[i18n.Lang]string{
		i18n.En:     "Me, leader",
		i18n.ZhHans: "本人，方向负责人",
		i18n.Ja:     "本人・リーダー",
	}
	wantBots := map[i18n.Lang]string{
		i18n.En:     "Bot",
		i18n.ZhHans: "机器人",
		i18n.Ja:     "ボット",
	}
	wantLivePrefix := map[i18n.Lang]string{
		i18n.En:     "Coordination note:",
		i18n.ZhHans: "协作提示：",
		i18n.Ja:     "連携メモ：",
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		hint := FormatCardCoordinationHint(in, lang, loc)
		if hint == "" || strings.Contains(hint, "assistant-outbound.") {
			t.Errorf("lang=%s FormatCardCoordinationHint unresolved: %q", lang, hint)
		}
		if !strings.Contains(hint, "14:20") || !strings.Contains(hint, wantActors[lang]) {
			t.Errorf("lang=%s FormatCardCoordinationHint missing time/actor %q: %q", lang, wantActors[lang], hint)
		}
		live := FormatLiveSendCardNotice(at, connectorwire.OutboundIdentityUser, connectorwire.SentOriginLeader, true, lang, loc)
		if live == "" || strings.Contains(live, "assistant-outbound.") || !strings.Contains(live, "14:20") || !strings.HasPrefix(live, wantLivePrefix[lang]) {
			t.Errorf("lang=%s FormatLiveSendCardNotice unexpected: %q", lang, live)
		}
		liveNoTime := FormatLiveSendCardNotice(time.Time{}, connectorwire.OutboundIdentityBot, "", false, lang, loc)
		if liveNoTime == "" || strings.Contains(liveNoTime, "assistant-outbound.") || !strings.Contains(liveNoTime, wantBots[lang]) || !strings.HasPrefix(liveNoTime, wantLivePrefix[lang]) {
			t.Errorf("lang=%s FormatLiveSendCardNotice (no time) unexpected: %q", lang, liveNoTime)
		}
	}
}
