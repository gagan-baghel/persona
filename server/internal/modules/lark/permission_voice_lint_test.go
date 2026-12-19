package lark

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func syntheticVoiceLintPermission(hardBlocks []proto.VoiceLintHardBlock, softHints []proto.VoiceLintSoftHint, autoFixes []proto.VoiceAutoFixCode) proto.Interaction {
	botKey := proto.SenderKey("chat:bot")
	userKey := proto.SenderKey("chat:user")
	text := "I promise we will ship Ticket 10042 by Friday."
	return proto.Interaction{
		ID:            "ix_voice_lint_1",
		MachineID:     "server",
		SessionID:     "s_main",
		Kind:          proto.IxPermission,
		ToolName:      "message_send",
		Summary:       "Send message to Project Alpha: " + text,
		EditableText:  text,
		DraftSHA256:   proto.DraftSHA256(text),
		DefaultSender: userKey,
		SenderOptions: []proto.SenderOption{
			{Key: botKey, Label: "Team Bot", Identity: proto.OutboundIdentityBot, ChatScope: proto.OutboundChatScopeGroup},
			{Key: userKey, Label: "Owner Account", Identity: proto.OutboundIdentityUser, ChatScope: proto.OutboundChatScopeGroup},
		},
		LintReport: &proto.VoiceLintReport{
			Lang:       proto.VoiceLintLangEn,
			HardBlocks: hardBlocks,
			SoftHints:  softHints,
			AutoFixes:  autoFixes,
		},
		CreatedAt: time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC),
	}
}

func TestPermissionCardVoiceLintRenderingAndNesting(t *testing.T) {
	view := assistantwire.AskView{
		Agent:     "Persona",
		Tool:      "Send message",
		OpenLabel: "Open on web",
		OpenURL:   "https://app.example.test/s/server/s_main",
	}

	ix := syntheticVoiceLintPermission(
		[]proto.VoiceLintHardBlock{
			{
				Code:         proto.VoiceLintHardBlockCodePOLARITYFLIP,
				Msg:          "Polarity reversed compared to source",
				SourceClause: "Rollout is not ready yet",
				OutClause:    "Rollout is ready now",
			},
		},
		[]proto.VoiceLintSoftHint{
			{Code: proto.VoiceLintSoftHintCodeENMSGFILLER, Msg: "Trim filler phrase"},
		},
		[]proto.VoiceAutoFixCode{proto.VoiceAutoFixCodeCjkLatinSpace, proto.VoiceAutoFixCodeTrailingPeriod},
	)

	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		js, root := parseCardMap(t, interactionCard(lang, ix, view))

		// Top red hard-block warning with source -> draft clauses must appear before summary.
		warnTitle := i18n.T(lang, "assistant-feishu_cards.voice_lint_hard_block_title", i18n.Args{"count": 1})
		warnPos := strings.Index(js, warnTitle)
		summaryPos := strings.Index(js, "Send message to Project Alpha")
		if warnPos < 0 || summaryPos < 0 || warnPos > summaryPos {
			t.Fatalf("lang=%s: hard-block warning must appear before summary (warn=%d, summary=%d)", lang, warnPos, summaryPos)
		}
		for _, want := range []string{"<font color='red'>", "Rollout is not ready yet", "Rollout is ready now"} {
			if !strings.Contains(js, want) {
				t.Errorf("lang=%s: hard-block alert missing %q", lang, want)
			}
		}

		// Collapsed secondary panel for soft_hints + auto_fixes must exist at top level (not nested in Form).
		panels := findCardElementsByTag(root, "collapsible_panel")
		if len(panels) != 1 {
			t.Fatalf("lang=%s: expected 1 top-level collapsible_panel for soft hints, got %d", lang, len(panels))
		}
		if expanded, _ := panels[0]["expanded"].(bool); expanded {
			t.Fatalf("lang=%s: soft hints collapsible_panel must default to collapsed", lang)
		}
		wantSpaceFix := botcard.EscapeMarkdown(i18n.T(lang, "assistant-feishu_cards.voice_lint_auto_fix_cjk_latin_space"))
		wantPeriodFix := botcard.EscapeMarkdown(i18n.T(lang, "assistant-feishu_cards.voice_lint_auto_fix_trailing_period"))
		if !strings.Contains(js, "Trim filler phrase") || !strings.Contains(js, wantSpaceFix) || !strings.Contains(js, wantPeriodFix) {
			t.Fatalf("lang=%s: collapsible panel missing soft hint or localized auto_fixes content (want %q and %q)", lang, wantSpaceFix, wantPeriodFix)
		}

		// Ack select and optional edit_reason select must exist inside permission form with no initial_option.
		ackSel := findFormElementByName(root, "permission", "ack_hard_blocks")
		if ackSel == nil {
			t.Fatalf("lang=%s: missing ack_hard_blocks select inside permission form", lang)
		}
		if _, hasInitial := ackSel["initial_option"]; hasInitial {
			t.Fatalf("lang=%s: ack_hard_blocks must not pre-select initial_option", lang)
		}
		reasonSel := findFormElementByName(root, "permission", "edit_reason")
		if reasonSel == nil {
			t.Fatalf("lang=%s: missing edit_reason select inside permission form", lang)
		}
		if _, hasInitial := reasonSel["initial_option"]; hasInitial {
			t.Fatalf("lang=%s: edit_reason must not pre-select initial_option", lang)
		}

		// Allow button must carry confirmation dialog; Always allow must be hidden.
		allowBtn := findFormElementByName(root, "permission", "permission_allow")
		if allowBtn == nil {
			t.Fatalf("lang=%s: missing permission_allow button", lang)
		}
		if _, hasConfirm := allowBtn["confirm"]; !hasConfirm {
			t.Fatalf("lang=%s: permission_allow must attach confirm dialog when hard blocks exist", lang)
		}
		if findFormElementByName(root, "permission", "permission_always") != nil {
			t.Fatalf("lang=%s: permission_always must be hidden when hard blocks exist", lang)
		}
	}
}

func TestPermissionCardVoiceLintActionsAndLocalizedToasts(t *testing.T) {
	userKey := proto.SenderKey("chat:user")
	ix := syntheticVoiceLintPermission(
		[]proto.VoiceLintHardBlock{
			{Code: proto.VoiceLintHardBlockCodeUNPROMPTEDCOMMITMENT, Msg: "Unprompted commitment detected"},
		},
		nil,
		nil,
	)

	t.Run("unedited_allow_without_ack_blocked_client_side", func(t *testing.T) {
		s, c := setupCardActionTest(t, i18n.En, ix)
		ev := makeCardActionEvent(t,
			map[string]any{"a": "ix", "id": ix.ID, "allow": "1", "edit_input": "1", "created_at": ix.CreatedAt.Format(time.RFC3339Nano)},
			map[string]any{"sender": string(userKey), "edited_text": ix.EditableText},
		)
		resp, err := c.FeishuAction(context.Background(), FeishuAction{Event: ev, Action: "act_no_ack"})
		if err != nil {
			t.Fatal(err)
		}
		if len(s.ch().resolved) != 0 {
			t.Fatalf("unedited allow without ack must not resolve interaction, got %+v", s.ch().resolved)
		}
		want := i18n.T(i18n.En, "assistant-feishu_cards.voice_lint_ack_required")
		if resp == nil || resp.Toast == nil || resp.Toast.Type != "warning" || resp.Toast.Content != want {
			t.Fatalf("toast = %+v, want warning %q", resp, want)
		}
	})

	t.Run("unedited_allow_with_edit_reason_blocked", func(t *testing.T) {
		s, c := setupCardActionTest(t, i18n.ZhHans, ix)
		ev := makeCardActionEvent(t,
			map[string]any{"a": "ix", "id": ix.ID, "allow": "1", "edit_input": "1", "created_at": ix.CreatedAt.Format(time.RFC3339Nano)},
			map[string]any{"sender": string(userKey), "edited_text": ix.EditableText, "ack_hard_blocks": "ack", "edit_reason": "tone"},
		)
		resp, err := c.FeishuAction(context.Background(), FeishuAction{Event: ev, Action: "act_bad_reason"})
		if err != nil {
			t.Fatal(err)
		}
		if len(s.ch().resolved) != 0 {
			t.Fatalf("unedited allow with edit_reason must not resolve, got %+v", s.ch().resolved)
		}
		want := i18n.T(i18n.ZhHans, "assistant-feishu_cards.edit_reason_requires_edit")
		if resp == nil || resp.Toast == nil || resp.Toast.Type != "warning" || resp.Toast.Content != want {
			t.Fatalf("toast = %+v, want warning %q", resp, want)
		}
	})

	t.Run("unedited_allow_with_ack_forwards_ack_and_sha", func(t *testing.T) {
		s, c := setupCardActionTest(t, i18n.En, ix)
		ev := makeCardActionEvent(t,
			map[string]any{"a": "ix", "id": ix.ID, "allow": "1", "edit_input": "1", "created_at": ix.CreatedAt.Format(time.RFC3339Nano)},
			map[string]any{"sender": string(userKey), "edited_text": ix.EditableText, "ack_hard_blocks": "ack"},
		)
		resp, err := c.FeishuAction(context.Background(), FeishuAction{Event: ev, Action: "act_ack"})
		if err != nil {
			t.Fatal(err)
		}
		if resp == nil || resp.Toast == nil || resp.Toast.Type != "success" {
			t.Fatalf("expected success toast, got %+v", resp)
		}
		if len(s.ch().resolved) != 1 {
			t.Fatalf("resolved len = %d, want 1", len(s.ch().resolved))
		}
		got := s.ch().resolved[0].r
		if !got.AckHardBlocks || got.ApprovedTextSHA256 != proto.DraftSHA256(ix.EditableText) || got.EditedText != "" || got.EditReason != "" {
			t.Fatalf("unexpected resolution: %+v", got)
		}
	})

	t.Run("edited_allow_computes_edited_sha_and_forwards_edit_reason", func(t *testing.T) {
		s, c := setupCardActionTest(t, i18n.En, ix)
		edited := "We are reviewing Ticket 10042 and will share an update once checks pass."
		ev := makeCardActionEvent(t,
			map[string]any{"a": "ix", "id": ix.ID, "allow": "1", "edit_input": "1", "created_at": ix.CreatedAt.Format(time.RFC3339Nano)},
			map[string]any{"sender": string(userKey), "edited_text": edited, "edit_reason": "overstepped"},
		)
		resp, err := c.FeishuAction(context.Background(), FeishuAction{Event: ev, Action: "act_edit"})
		if err != nil {
			t.Fatal(err)
		}
		if resp == nil || resp.Toast == nil || resp.Toast.Type != "success" {
			t.Fatalf("expected success toast, got %+v", resp)
		}
		if len(s.ch().resolved) != 1 {
			t.Fatalf("resolved len = %d, want 1", len(s.ch().resolved))
		}
		got := s.ch().resolved[0].r
		if got.EditedText != edited || got.ApprovedTextSHA256 != proto.DraftSHA256(edited) || got.EditReason != proto.VoiceLintEditReasonOverstepped {
			t.Fatalf("unexpected resolution: %+v", got)
		}
	})

	t.Run("deny_forwards_optional_edit_reason", func(t *testing.T) {
		s, c := setupCardActionTest(t, i18n.En, ix)
		ev := makeCardActionEvent(t,
			map[string]any{"a": "ix", "id": ix.ID, "allow": "0", "created_at": ix.CreatedAt.Format(time.RFC3339Nano)},
			map[string]any{"deny_reason": "Do not commit to Friday", "edit_reason": "overstepped"},
		)
		resp, err := c.FeishuAction(context.Background(), FeishuAction{Event: ev, Action: "act_deny"})
		if err != nil {
			t.Fatal(err)
		}
		if resp == nil || resp.Toast == nil || resp.Toast.Type != "success" {
			t.Fatalf("expected success toast, got %+v", resp)
		}
		got := s.ch().resolved[0].r
		if got.Allow == nil || *got.Allow || got.EditReason != proto.VoiceLintEditReasonOverstepped || got.Message != "Do not commit to Friday" {
			t.Fatalf("unexpected deny resolution: %+v", got)
		}
	})

	t.Run("backend_voice_lint_errors_localized", func(t *testing.T) {
		cases := []struct {
			name    string
			err     error
			wantKey string
		}{
			{"code_ack", errors.New("voice_lint_ack_required"), "assistant-feishu_cards.voice_lint_ack_required"},
			{"code_mismatch", errors.New("approved_text_mismatch"), "assistant-feishu_cards.approved_text_mismatch"},
			{"code_reason", errors.New("invalid_edit_reason"), "assistant-feishu_cards.edit_reason_invalid"},
			{"raw_outbound_ack", errors.New(i18n.T(i18n.En, "assistant-outbound.voice_lint_ack_required")), "assistant-feishu_cards.voice_lint_ack_required"},
			{"raw_outbound_mismatch", errors.New(i18n.T(i18n.En, "assistant-outbound.approved_text_mismatch")), "assistant-feishu_cards.approved_text_mismatch"},
			{"raw_outbound_reason", errors.New(i18n.T(i18n.En, "assistant-outbound.invalid_edit_reason")), "assistant-feishu_cards.edit_reason_invalid"},
			{"i18n_outbound_ack", i18n.Err("assistant-outbound.voice_lint_ack_required"), "assistant-feishu_cards.voice_lint_ack_required"},
			{"i18n_outbound_mismatch", i18n.Err("assistant-outbound.approved_text_mismatch"), "assistant-feishu_cards.approved_text_mismatch"},
			{"i18n_outbound_reason", i18n.Err("assistant-outbound.invalid_edit_reason"), "assistant-feishu_cards.edit_reason_invalid"},
		}
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			for _, tc := range cases {
				s, c := setupCardActionTest(t, lang, ix)
				s.ch().answer = func(string, proto.Resolution) (bool, error) {
					return false, tc.err
				}
				ev := makeCardActionEvent(t,
					map[string]any{"a": "ix", "id": ix.ID, "allow": "1", "edit_input": "1"},
					map[string]any{"sender": string(userKey), "edited_text": ix.EditableText, "ack_hard_blocks": "ack"},
				)
				resp, err := c.FeishuAction(context.Background(), FeishuAction{Event: ev, Action: "act_err"})
				if err != nil {
					t.Fatal(err)
				}
				want := i18n.T(lang, tc.wantKey)
				if resp == nil || resp.Toast == nil || resp.Toast.Type != "error" || resp.Toast.Content != want {
					t.Fatalf("lang=%s case=%s: toast=%+v, want %q", lang, tc.name, resp, want)
				}
			}
		}
	})
}
