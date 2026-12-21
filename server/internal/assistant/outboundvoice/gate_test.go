package outboundvoice

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/voicelint"
)

func boolPtr(b bool) *bool { return &b }

func TestScrubIngressClearsLintReportAndDraftSHA(t *testing.T) {
	ix := proto.Interaction{
		ID:          "ix_1",
		DraftSHA256: "deadbeef",
		LintReport: &proto.VoiceLintReport{
			Lang: proto.VoiceLintLangEn,
			HardBlocks: []proto.VoiceLintHardBlock{
				{Code: proto.VoiceLintHardBlockCodePOLARITYFLIP, Msg: "forged"},
			},
		},
	}
	ScrubIngress(&ix)
	if ix.LintReport != nil || ix.DraftSHA256 != "" {
		t.Fatalf("ScrubIngress did not clear lint fields: report=%+v sha=%q", ix.LintReport, ix.DraftSHA256)
	}
	ScrubIngress(nil) // safe no-op
}

func TestShouldApplyStyleAndAutoFixMixedPolicy(t *testing.T) {
	botOnly := []proto.SenderOption{
		{Key: "c:bot", Identity: proto.OutboundIdentityBot},
	}
	mixed := []proto.SenderOption{
		{Key: "c:bot", Identity: proto.OutboundIdentityBot},
		{Key: "c:user", Identity: proto.OutboundIdentityUser},
	}
	disabledUser := []proto.SenderOption{
		{Key: "c:bot", Identity: proto.OutboundIdentityBot},
		{Key: "c:user", Identity: proto.OutboundIdentityUser, Disabled: true},
	}

	if ShouldApplyStyleAndAutoFix("bot", botOnly, false) {
		t.Fatal("bot-only message_send must not enable user style/auto-fix")
	}
	if ShouldApplyStyleAndAutoFix("bot", disabledUser, false) {
		t.Fatal("bot default with disabled user option must not enable user style/auto-fix")
	}
	if !ShouldApplyStyleAndAutoFix("user", botOnly, false) {
		t.Fatal("user default identity must enable style/auto-fix")
	}
	if !ShouldApplyStyleAndAutoFix("bot", mixed, false) {
		t.Fatal("mixed bot/user options with enabled user identity must enable style/auto-fix")
	}
	if !ShouldApplyStyleAndAutoFix("bot", botOnly, true) {
		t.Fatal("trusted node larkgate outward write must enable style/auto-fix")
	}
}

func TestAutoFixAndLintMessageSendPolicySeparation(t *testing.T) {
	// i18n-ignore: Chinese linguistic test fixture
	raw := "这个 API 已经就绪。"

	// User identity applies mechanical auto-fixes before freezing the card in strict and advisory modes.
	fixed, fixes := AutoFixMessageSendRaw(proto.OutboundVoiceGateModeStrict, raw, "user", nil)
	if fixed == raw || len(fixes) != 2 || fixes[0] != proto.VoiceAutoFixCodeCjkLatinSpace || fixes[1] != proto.VoiceAutoFixCodeTrailingPeriod {
		t.Fatalf("expected canonical user auto-fixes [cjk_latin_space trailing_period]; got %q fixes=%v", fixed, fixes)
	}
	rep, rawRep, sha := LintMessageSend(proto.OutboundVoiceGateModeStrict, fixed, "", "user", nil, fixes)
	if rep == nil || rawRep == nil || len(rep.AutoFixes) != len(fixes) || rep.AutoFixes[0] != proto.VoiceAutoFixCodeCjkLatinSpace {
		t.Fatalf("expected canonical AutoFixes carried in report, got wire=%+v raw=%+v", rep, rawRep)
	}
	if sha != voicelint.DraftSHA256(fixed) {
		t.Fatalf("sha = %q, want %q", sha, voicelint.DraftSHA256(fixed))
	}
	if !HasHardBlocks(proto.OutboundVoiceGateModeStrict, "我直接帮你把配置改掉") || HasHardBlocks(proto.OutboundVoiceGateModeStrict, "今天先看下日志") { // i18n-ignore: Chinese linguistic test fixture
		t.Fatal("HasHardBlocks did not distinguish commitment from benign draft in strict mode")
	}
	if HasHardBlocks(proto.OutboundVoiceGateModeOff, "我直接帮你把配置改掉") || HasHardBlocks(proto.OutboundVoiceGateModeAdvisory, "我直接帮你把配置改掉") { // i18n-ignore: Chinese linguistic test fixture
		t.Fatal("HasHardBlocks must be false in off and advisory modes")
	}

	// Bot-only identity skips auto-fix and soft hints, but still enforces hard blocks in strict mode.
	botFixed, botFixes := AutoFixMessageSendRaw(proto.OutboundVoiceGateModeStrict, raw, "bot", []proto.SenderOption{{Key: "c:bot", Identity: proto.OutboundIdentityBot}})
	if botFixed != raw || len(botFixes) != 0 {
		t.Fatalf("bot-only auto-fix must be no-op, got %q fixes=%v", botFixed, botFixes)
	}
	// i18n-ignore: Chinese linguistic test fixture
	botCommitment := "我直接帮你把这个问题改掉。"
	botRep, _, _ := LintMessageSend(proto.OutboundVoiceGateModeStrict, botCommitment, "", "bot", []proto.SenderOption{{Key: "c:bot", Identity: proto.OutboundIdentityBot}}, nil)
	if botRep == nil || len(botRep.HardBlocks) == 0 {
		t.Fatalf("bot-only card must still surface hard blocks in strict mode, got %+v", botRep)
	}
	if len(botRep.SoftHints) != 0 {
		t.Fatalf("bot-only card must omit soft hints, got %+v", botRep.SoftHints)
	}
}

func TestPrepareNodeInteractionIsLintOnlyAndNeverMutatesEditableText(t *testing.T) {
	// i18n-ignore: Chinese linguistic test fixture
	original := "这个 API 已经就绪，我直接帮你把配置改掉。"
	ix := proto.Interaction{
		ID:           "ix_node_1",
		Kind:         proto.IxPermission,
		OutwardWrite: true,
		Summary:      "Run outbound message tool",
		EditableText: original,
		// Forged ingress metadata must be scrubbed and recomputed by manager.
		DraftSHA256: "0000000000000000",
		LintReport: &proto.VoiceLintReport{
			Lang: proto.VoiceLintLangEn,
			HardBlocks: []proto.VoiceLintHardBlock{
				{Code: proto.VoiceLintHardBlockCodeMISSINGURL, Msg: "forged"},
			},
		},
	}

	PrepareNodeInteraction(proto.OutboundVoiceGateModeStrict, &ix, i18n.En)

	if ix.EditableText != original {
		t.Fatalf("PrepareNodeInteraction MUST NEVER mutate EditableText: got %q, want %q", ix.EditableText, original)
	}
	if ix.DraftSHA256 != voicelint.DraftSHA256(original) {
		t.Fatalf("DraftSHA256 = %q, want %q", ix.DraftSHA256, voicelint.DraftSHA256(original))
	}
	if ix.LintReport == nil || len(ix.LintReport.HardBlocks) == 0 {
		t.Fatalf("expected UNPROMPTED_COMMITMENT hard block, got %+v", ix.LintReport)
	}
	for _, hb := range ix.LintReport.HardBlocks {
		if hb.Code == proto.VoiceLintHardBlockCodeMISSINGURL && hb.Msg == "forged" {
			t.Fatal("forged ingress hard block survived PrepareNodeInteraction")
		}
	}
	if len(ix.LintReport.AutoFixes) != 0 {
		t.Fatalf("nodeInteraction must never apply auto-fixes, got %v", ix.LintReport.AutoFixes)
	}
	if !strings.Contains(ix.Summary, HardBlockSummaryLine(i18n.En, ix.LintReport)) {
		t.Fatalf("expected N-1 hard-block warning prepended to Summary, got %q", ix.Summary)
	}
}

func TestPrepareNodeInteractionIgnoresNonOutwardCards(t *testing.T) {
	ix := proto.Interaction{
		ID:           "ix_local",
		Kind:         proto.IxPermission,
		OutwardWrite: false,
		EditableText: "Hello world",
		DraftSHA256:  "forged",
		LintReport:   &proto.VoiceLintReport{Lang: proto.VoiceLintLangEn},
	}
	PrepareNodeInteraction(proto.OutboundVoiceGateModeStrict, &ix, i18n.En)
	if ix.LintReport != nil || ix.DraftSHA256 != "" {
		t.Fatalf("non-outward card should stay scrubbed, got report=%+v sha=%q", ix.LintReport, ix.DraftSHA256)
	}
}

func TestLintInboxReplySourceOnlyFactsAvoidsFalseMissingURL(t *testing.T) {
	itemCtx := "Alice: Please see https://example.com/tickets/10042 for the rollout notes. Status is blocked."
	// Short benign reply should NOT raise MISSING_URL from historical thread context.
	rep := LintInboxReply(proto.OutboundVoiceGateModeStrict, "Got it, checking now.", itemCtx, "")
	if rep != nil && len(rep.HardBlocks) > 0 {
		t.Fatalf("benign inbox reply triggered false hard blocks: %+v", rep.HardBlocks)
	}
	// Answering another person's incoming question with a new time/status or a polite decline must NOT trigger false hard blocks.
	incomingQ := "今天下午方便约个会吗？" // i18n-ignore: Chinese linguistic test fixture
	for _, benignReply := range []string{
		"没问题，15点聊",     // i18n-ignore: Chinese linguistic test fixture
		"今天下午不方便，改明天吧", // i18n-ignore: Chinese linguistic test fixture
	} {
		if r := LintInboxReply(proto.OutboundVoiceGateModeStrict, benignReply, incomingQ, ""); r != nil && len(r.HardBlocks) > 0 {
			t.Fatalf("benign reply %q to incoming question triggered false hard blocks: %+v", benignReply, r.HardBlocks)
		}
	}
	// Unprompted commitment MUST still trigger hard block in strict mode even without owner instruction.
	for _, commitReply := range []string{
		"I'll go ahead and update your rollout config now.",
		"我直接帮你把配置改掉", // i18n-ignore: Chinese linguistic test fixture
	} {
		badRep := LintInboxReply(proto.OutboundVoiceGateModeStrict, commitReply, incomingQ, "")
		if badRep == nil || len(badRep.HardBlocks) == 0 || badRep.HardBlocks[0].Code != proto.VoiceLintHardBlockCodeUNPROMPTEDCOMMITMENT {
			t.Fatalf("expected UNPROMPTED_COMMITMENT on %q, got %+v", commitReply, badRep)
		}
	}
	// Contradicting an explicit owner instruction MUST still trigger POLARITY_FLIP in strict mode.
	flipRep := LintInboxReply(proto.OutboundVoiceGateModeStrict, "The rollout is ready now.", incomingQ, "Tell them the rollout is not ready yet.")
	if flipRep == nil || len(flipRep.HardBlocks) == 0 || flipRep.HardBlocks[0].Code != proto.VoiceLintHardBlockCodePOLARITYFLIP {
		t.Fatalf("expected POLARITY_FLIP against owner instruction, got %+v", flipRep)
	}
}

func TestValidateVoiceGateResolutionAllPaths(t *testing.T) {
	// i18n-ignore: Chinese linguistic test fixture
	draftWithCommit := "我直接帮你把配置改掉"
	cleanEdit := "今天先排查原因，有进展再同步" // i18n-ignore: Chinese linguistic test fixture
	stillBadEdit := "要不我先帮你把分支合了" // i18n-ignore: Chinese linguistic test fixture

	rep, _, sha := LintMessageSend(proto.OutboundVoiceGateModeStrict, draftWithCommit, "", "user", nil, nil)
	if rep == nil || len(rep.HardBlocks) == 0 {
		t.Fatalf("test fixture must trigger hard block, got %+v", rep)
	}
	ix := proto.Interaction{
		ID:           "ix_gate_1",
		Kind:         proto.IxPermission,
		ToolName:     "message_send",
		EditableText: draftWithCommit,
		DraftSHA256:  sha,
		LintReport:   rep,
	}

	t.Run("invalid_edit_reason_rejected", func(t *testing.T) {
		err := ValidateVoiceGateResolution(ix, proto.Resolution{
			Allow:      boolPtr(false),
			EditReason: proto.VoiceLintEditReason("made_up"),
		}, "")
		if !errors.Is(err, ErrInvalidEditReason) {
			t.Fatalf("err = %v, want ErrInvalidEditReason", err)
		}
	})

	t.Run("edit_reason_on_unedited_allow_rejected", func(t *testing.T) {
		err := ValidateVoiceGateResolution(ix, proto.Resolution{
			Allow:         boolPtr(true),
			AckHardBlocks: true,
			EditReason:    proto.VoiceLintEditReasonTone,
		}, "")
		if !errors.Is(err, ErrInvalidEditReason) {
			t.Fatalf("err = %v, want ErrInvalidEditReason", err)
		}
	})

	t.Run("edit_reason_on_dismiss_rejected", func(t *testing.T) {
		err := ValidateVoiceGateResolution(ix, proto.Resolution{
			Dismiss:    true,
			EditReason: proto.VoiceLintEditReasonTooLong,
		}, "")
		if !errors.Is(err, ErrInvalidEditReason) {
			t.Fatalf("err = %v, want ErrInvalidEditReason", err)
		}
	})

	t.Run("edit_reason_on_deny_allowed", func(t *testing.T) {
		err := ValidateVoiceGateResolution(ix, proto.Resolution{
			Allow:      boolPtr(false),
			EditReason: proto.VoiceLintEditReasonOverstepped,
		}, "")
		if err != nil {
			t.Fatalf("valid edit_reason on Deny should pass, got %v", err)
		}
	})

	t.Run("approved_text_sha_mismatch_returns_conflict_err", func(t *testing.T) {
		err := ValidateVoiceGateResolution(ix, proto.Resolution{
			Allow:              boolPtr(true),
			AckHardBlocks:      true,
			ApprovedTextSHA256: strings.Repeat("a", 64),
		}, "")
		if !errors.Is(err, ErrApprovedTextMismatch) {
			t.Fatalf("err = %v, want ErrApprovedTextMismatch", err)
		}
	})

	t.Run("unedited_allow_on_hard_block_requires_ack", func(t *testing.T) {
		err := ValidateVoiceGateResolution(ix, proto.Resolution{
			Allow:              boolPtr(true),
			ApprovedTextSHA256: sha,
		}, "")
		if !errors.Is(err, ErrAckRequired) {
			t.Fatalf("err = %v, want ErrAckRequired", err)
		}
	})

	t.Run("unedited_allow_with_ack_and_matching_sha_passes", func(t *testing.T) {
		err := ValidateVoiceGateResolution(ix, proto.Resolution{
			Allow:              boolPtr(true),
			AckHardBlocks:      true,
			ApprovedTextSHA256: strings.ToUpper(sha),
		}, "")
		if err != nil {
			t.Fatalf("expected acked unedited Allow to pass, got %v", err)
		}
	})

	t.Run("edited_allow_that_fixes_hard_block_passes_without_ack", func(t *testing.T) {
		err := ValidateVoiceGateResolution(ix, proto.Resolution{
			Allow:              boolPtr(true),
			EditedText:         cleanEdit,
			ApprovedTextSHA256: voicelint.DraftSHA256(cleanEdit),
			EditReason:         proto.VoiceLintEditReasonOverstepped,
		}, "")
		if err != nil {
			t.Fatalf("expected clean edited Allow to pass without ack, got %v", err)
		}
	})

	t.Run("edited_allow_with_crlf_matches_canonical_sha", func(t *testing.T) {
		editedCRLF := cleanEdit + "\r\nLine 2"
		err := ValidateVoiceGateResolution(ix, proto.Resolution{
			Allow:              boolPtr(true),
			EditedText:         editedCRLF,
			ApprovedTextSHA256: voicelint.DraftSHA256(cleanEdit + "\nLine 2"),
		}, "")
		if err != nil {
			t.Fatalf("expected canonical LF SHA match for CRLF edited text, got %v", err)
		}
	})

	t.Run("edited_allow_still_triggering_hard_block_requires_ack", func(t *testing.T) {
		err := ValidateVoiceGateResolution(ix, proto.Resolution{
			Allow:              boolPtr(true),
			EditedText:         stillBadEdit,
			ApprovedTextSHA256: voicelint.DraftSHA256(stillBadEdit),
		}, "")
		if !errors.Is(err, ErrAckRequired) {
			t.Fatalf("err = %v, want ErrAckRequired when edited text still triggers hard block", err)
		}
		err = ValidateVoiceGateResolution(ix, proto.Resolution{
			Allow:              boolPtr(true),
			EditedText:         stillBadEdit,
			AckHardBlocks:      true,
			ApprovedTextSHA256: voicelint.DraftSHA256(stillBadEdit),
		}, "")
		if err != nil {
			t.Fatalf("expected acked edited Allow to pass, got %v", err)
		}
	})

	t.Run("edited_allow_rechecks_against_durable_source_facts", func(t *testing.T) {
		// Source says "not ready"; edited text flips polarity to "ready" without ack.
		src := "The release is not ready yet."
		srcRep, _, srcSHA := LintMessageSend(proto.OutboundVoiceGateModeStrict, "The release is ready now.", src, "user", nil, nil)
		srcIx := proto.Interaction{
			ID:           "ix_src_1",
			Kind:         proto.IxPermission,
			ToolName:     "message_send",
			EditableText: "The release is ready now.",
			DraftSHA256:  srcSHA,
			LintReport:   srcRep,
		}
		meta, _ := json.Marshal(map[string]any{"source_facts": src})
		if got := DurableSourceFacts(meta); got != src {
			t.Fatalf("DurableSourceFacts = %q, want %q", got, src)
		}
		stillFlipped := "Yes, the release is ready today."
		err := ValidateVoiceGateResolution(srcIx, proto.Resolution{
			Allow:              boolPtr(true),
			EditedText:         stillFlipped,
			ApprovedTextSHA256: voicelint.DraftSHA256(stillFlipped),
		}, src)
		if !errors.Is(err, ErrAckRequired) {
			t.Fatalf("expected ErrAckRequired when edited text still flips source polarity, got %v", err)
		}
		fixedText := "The release is not ready yet; we will update once checks pass."
		err = ValidateVoiceGateResolution(srcIx, proto.Resolution{
			Allow:              boolPtr(true),
			EditedText:         fixedText,
			ApprovedTextSHA256: voicelint.DraftSHA256(fixedText),
			EditReason:         proto.VoiceLintEditReasonFactError,
		}, src)
		if err != nil {
			t.Fatalf("expected fixed text aligned with source facts to pass, got %v", err)
		}
	})
}

func TestPrependHardBlockSummaryIdempotent(t *testing.T) {
	rep := &proto.VoiceLintReport{
		Lang: proto.VoiceLintLangEn,
		HardBlocks: []proto.VoiceLintHardBlock{
			{Code: proto.VoiceLintHardBlockCodePOLARITYFLIP, Msg: "Polarity reversed"},
		},
	}
	once := PrependHardBlockSummary(i18n.En, "Original summary", rep)
	twice := PrependHardBlockSummary(i18n.En, once, rep)
	if once != twice {
		t.Fatalf("PrependHardBlockSummary not idempotent:\nonce=%q\ntwice=%q", once, twice)
	}
	if !strings.Contains(once, "Polarity reversed") || !strings.Contains(once, "Original summary") {
		t.Fatalf("unexpected summary: %q", once)
	}
}

func TestOutboundVoiceGateThreeModes(t *testing.T) {
	// Mode resolution and wire helpers.
	if got := NormalizeGateMode(""); got != proto.OutboundVoiceGateModeOff {
		t.Fatalf("NormalizeGateMode('') = %q, want off", got)
	}
	if got := NormalizeGateMode("unknown"); got != proto.OutboundVoiceGateModeOff {
		t.Fatalf("NormalizeGateMode('unknown') = %q, want off", got)
	}
	if _, ok := ParseGateMode("invalid"); ok {
		t.Fatal("ParseGateMode('invalid') unexpectedly succeeded")
	}
	if m, ok := ParseGateMode(" advisory "); !ok || m != proto.OutboundVoiceGateModeAdvisory {
		t.Fatalf("ParseGateMode(' advisory ') = (%q, %v)", m, ok)
	}
	advisory := proto.OutboundVoiceGateModeAdvisory
	strict := proto.OutboundVoiceGateModeStrict
	if got := ResolveGateMode(nil, ""); got != proto.OutboundVoiceGateModeOff {
		t.Fatalf("ResolveGateMode(nil, '') = %q, want off", got)
	}
	if got := ResolveGateMode(nil, strict); got != strict {
		t.Fatalf("ResolveGateMode(nil, strict) = %q, want strict", got)
	}
	if got := ResolveGateMode(&advisory, strict); got != advisory {
		t.Fatalf("ResolveGateMode(&advisory, strict) = %q, want advisory", got)
	}
	if WireGateMode(proto.OutboundVoiceGateModeOff) != "" || WireGateMode("") != "" {
		t.Fatal("WireGateMode must omit off/empty")
	}
	if WireGateMode(advisory) != advisory || WireGateMode(strict) != strict {
		t.Fatal("WireGateMode must preserve advisory/strict")
	}

	// i18n-ignore: Chinese linguistic test fixture
	rawZH := "这个 API 已经就绪，我直接帮你把配置改掉。"
	srcFlip := "The rollout is not ready yet."
	draftFlip := "The rollout is ready now."

	t.Run("off_mode_zero_mutation_no_report_preserves_sha", func(t *testing.T) {
		fixed, fixes := AutoFixMessageSendRaw(proto.OutboundVoiceGateModeOff, rawZH, "user", nil)
		if fixed != rawZH || len(fixes) != 0 {
			t.Fatalf("off mode mutated raw text: got %q fixes=%v", fixed, fixes)
		}
		wireRep, rawRep, sha := LintMessageSendBrief(proto.OutboundVoiceGateModeOff, draftFlip, srcFlip, "reply", false, "user", nil, nil)
		if wireRep != nil || rawRep != nil || sha != voicelint.DraftSHA256(draftFlip) {
			t.Fatalf("off mode LintMessageSendBrief = (wire=%+v, raw=%+v, sha=%q)", wireRep, rawRep, sha)
		}
		if HasHardBlocksWithSource(proto.OutboundVoiceGateModeOff, draftFlip, srcFlip) {
			t.Fatal("off mode HasHardBlocksWithSource must be false")
		}
		if r := LintInboxReply(proto.OutboundVoiceGateModeOff, rawZH, "", srcFlip); r != nil {
			t.Fatalf("off mode LintInboxReply = %+v, want nil", r)
		}
		ix := proto.Interaction{
			ID:           "ix_off",
			Kind:         proto.IxPermission,
			OutwardWrite: true,
			Summary:      "Original node summary",
			EditableText: rawZH,
			DraftSHA256:  "forged",
			LintReport:   &proto.VoiceLintReport{Lang: proto.VoiceLintLangEn, HardBlocks: []proto.VoiceLintHardBlock{{Code: proto.VoiceLintHardBlockCodePOLARITYFLIP, Msg: "forged"}}},
		}
		PrepareNodeInteraction(proto.OutboundVoiceGateModeOff, &ix, i18n.En)
		if ix.LintReport != nil || ix.Summary != "Original node summary" || ix.DraftSHA256 != voicelint.DraftSHA256(rawZH) {
			t.Fatalf("off mode PrepareNodeInteraction = report:%+v summary:%q sha:%q", ix.LintReport, ix.Summary, ix.DraftSHA256)
		}
		// Tamper-binding SHA validation still works while ErrAckRequired never triggers.
		if err := ValidateVoiceGateResolution(ix, proto.Resolution{Allow: boolPtr(true), ApprovedTextSHA256: ix.DraftSHA256}, srcFlip); err != nil {
			t.Fatalf("off mode matching SHA should pass without ack: %v", err)
		}
		if err := ValidateVoiceGateResolution(ix, proto.Resolution{Allow: boolPtr(true), ApprovedTextSHA256: strings.Repeat("b", 64)}, srcFlip); !errors.Is(err, ErrApprovedTextMismatch) {
			t.Fatalf("off mode mismatched SHA err = %v, want ErrApprovedTextMismatch", err)
		}
	})

	t.Run("advisory_mode_downgrades_wire_preserves_raw_telemetry", func(t *testing.T) {
		fixed, fixes := AutoFixMessageSendRaw(proto.OutboundVoiceGateModeAdvisory, rawZH, "user", nil)
		if fixed == rawZH || len(fixes) != 2 {
			t.Fatalf("advisory mode should apply mechanical auto-fixes for user sends: got %q fixes=%v", fixed, fixes)
		}
		wireRep, rawRep, sha := LintMessageSendBrief(proto.OutboundVoiceGateModeAdvisory, draftFlip, srcFlip, "reply", false, "user", nil, nil)
		if sha != voicelint.DraftSHA256(draftFlip) {
			t.Fatalf("sha = %q", sha)
		}
		if rawRep == nil || len(rawRep.HardBlocks) == 0 || rawRep.HardBlocks[0].Code != proto.VoiceLintHardBlockCodePOLARITYFLIP {
			t.Fatalf("advisory raw telemetry must preserve POLARITY_FLIP HardBlock, got %+v", rawRep)
		}
		if wireRep == nil || len(wireRep.HardBlocks) != 0 || len(wireRep.SoftHints) == 0 || wireRep.SoftHints[0].Code != proto.VoiceLintSoftHintCodePOLARITYFLIP {
			t.Fatalf("advisory wire report must downgrade HardBlocks to SoftHints, got %+v", wireRep)
		}
		if !strings.Contains(wireRep.SoftHints[0].Msg, "->") {
			t.Fatalf("expected source -> out context in downgraded soft hint msg, got %q", wireRep.SoftHints[0].Msg)
		}
		if HasHardBlocksWithSource(proto.OutboundVoiceGateModeAdvisory, draftFlip, srcFlip) {
			t.Fatal("advisory mode HasHardBlocksWithSource must be false")
		}
		// Advisory card allows immediately without AckHardBlocks.
		ix := proto.Interaction{
			ID:           "ix_adv",
			Kind:         proto.IxPermission,
			ToolName:     "message_send",
			EditableText: draftFlip,
			DraftSHA256:  sha,
			LintReport:   wireRep,
		}
		if err := ValidateVoiceGateResolution(ix, proto.Resolution{Allow: boolPtr(true), ApprovedTextSHA256: sha}, srcFlip); err != nil {
			t.Fatalf("advisory mode must never require AckHardBlocks: %v", err)
		}
		// Advisory node card: no HardBlocks, no PrependHardBlockSummary, raw telemetry recovered by RawNodeLintReport.
		nodeIx := proto.Interaction{
			ID:           "ix_node_adv",
			Kind:         proto.IxPermission,
			OutwardWrite: true,
			Summary:      "Run node send",
			EditableText: rawZH,
		}
		PrepareNodeInteraction(proto.OutboundVoiceGateModeAdvisory, &nodeIx, i18n.En)
		if nodeIx.LintReport == nil || len(nodeIx.LintReport.HardBlocks) != 0 || len(nodeIx.LintReport.SoftHints) == 0 {
			t.Fatalf("advisory node LintReport = %+v", nodeIx.LintReport)
		}
		if nodeIx.Summary != "Run node send" {
			t.Fatalf("advisory node Summary mutated: %q", nodeIx.Summary)
		}
		nodeRaw := RawNodeLintReport(proto.OutboundVoiceGateModeAdvisory, nodeIx)
		if nodeRaw == nil || len(nodeRaw.HardBlocks) == 0 || nodeRaw.HardBlocks[0].Code != proto.VoiceLintHardBlockCodeUNPROMPTEDCOMMITMENT {
			t.Fatalf("RawNodeLintReport did not preserve raw HardBlocks in advisory mode: %+v", nodeRaw)
		}
		// Advisory inbox reply downgrades wire hard blocks to soft hints while preserving raw telemetry.
		inboxWire, inboxRaw := LintInboxReplyReports(proto.OutboundVoiceGateModeAdvisory, draftFlip, "", srcFlip)
		if inboxWire == nil || len(inboxWire.HardBlocks) != 0 || len(inboxWire.SoftHints) == 0 || inboxWire.SoftHints[0].Code != proto.VoiceLintSoftHintCodePOLARITYFLIP {
			t.Fatalf("advisory LintInboxReplyReports wire = %+v", inboxWire)
		}
		if inboxRaw == nil || len(inboxRaw.HardBlocks) == 0 || inboxRaw.HardBlocks[0].Code != proto.VoiceLintHardBlockCodePOLARITYFLIP {
			t.Fatalf("advisory LintInboxReplyReports raw = %+v", inboxRaw)
		}
		if offW, offR := LintInboxReplyReports(proto.OutboundVoiceGateModeOff, draftFlip, "", srcFlip); offW != nil || offR != nil {
			t.Fatalf("off LintInboxReplyReports = (%+v, %+v), want (nil, nil)", offW, offR)
		}
		strictW, strictR := LintInboxReplyReports(proto.OutboundVoiceGateModeStrict, draftFlip, "", srcFlip)
		if strictW == nil || len(strictW.HardBlocks) == 0 || strictR == nil || len(strictR.HardBlocks) == 0 {
			t.Fatalf("strict LintInboxReplyReports = (%+v, %+v), want hard blocks", strictW, strictR)
		}
		if inboxRep := LintInboxReply(proto.OutboundVoiceGateModeAdvisory, draftFlip, "", srcFlip); inboxRep == nil || len(inboxRep.HardBlocks) != 0 || len(inboxRep.SoftHints) == 0 {
			t.Fatalf("advisory LintInboxReply = %+v", inboxRep)
		}
	})
}

func TestApplyModeToWireReportAlwaysStripsObservations(t *testing.T) {
	obsOnly := &proto.VoiceLintReport{
		Lang: proto.VoiceLintLangZh,
		Observations: []proto.VoiceLintObservation{
			{Code: proto.VoiceLintObservationCodeREDUNDANTURLID, Count: 1},
			{Code: proto.VoiceLintObservationCodeBARENUMERICID, Count: 2},
		},
	}
	for _, mode := range []proto.OutboundVoiceGateMode{
		proto.OutboundVoiceGateModeOff,
		proto.OutboundVoiceGateModeAdvisory,
		proto.OutboundVoiceGateModeStrict,
	} {
		if got := ApplyModeToWireReport(mode, obsOnly); got != nil {
			t.Fatalf("mode %q: observation-only report leaked to wire: %+v", mode, got)
		}
	}

	mixed := &proto.VoiceLintReport{
		Lang: proto.VoiceLintLangZh,
		HardBlocks: []proto.VoiceLintHardBlock{
			{Code: proto.VoiceLintHardBlockCodeUNPROMPTEDCOMMITMENT, Msg: "offer"},
		},
		Observations: []proto.VoiceLintObservation{
			{Code: proto.VoiceLintObservationCodeBARELABELEDENTITYID, Count: 1},
		},
	}
	strictWire := ApplyModeToWireReport(proto.OutboundVoiceGateModeStrict, mixed)
	if strictWire == nil || len(strictWire.HardBlocks) != 1 || len(strictWire.Observations) != 0 {
		t.Fatalf("strict wire must keep HardBlocks and strip Observations: %+v", strictWire)
	}
	advWire := ApplyModeToWireReport(proto.OutboundVoiceGateModeAdvisory, mixed)
	if advWire == nil || len(advWire.HardBlocks) != 0 || len(advWire.SoftHints) != 1 || len(advWire.Observations) != 0 {
		t.Fatalf("advisory wire must downgrade HardBlocks and strip Observations: %+v", advWire)
	}
	if offWire := ApplyModeToWireReport(proto.OutboundVoiceGateModeOff, mixed); offWire != nil {
		t.Fatalf("off wire must be nil: %+v", offWire)
	}

	// Off-mode approval-card preparation stays nil even when text contains bare entity IDs.
	// i18n-ignore: Chinese entity presentation test fixture
	bareIDText := "见 https://ops.example.com/deploy/15528421，单号 15528421，任务 305132802"
	if w, r, _ := LintMessageSendBrief(proto.OutboundVoiceGateModeOff, bareIDText, "", "", false, "user", nil, nil); w != nil || r != nil {
		t.Fatalf("off mode LintMessageSendBrief leaked report: wire=%+v raw=%+v", w, r)
	}
	if w, r := LintInboxReplyReports(proto.OutboundVoiceGateModeOff, bareIDText, "", ""); w != nil || r != nil {
		t.Fatalf("off mode LintInboxReplyReports leaked report: wire=%+v raw=%+v", w, r)
	}
	ix := proto.Interaction{
		ID:           "ix_off_obs",
		Kind:         proto.IxPermission,
		OutwardWrite: true,
		Summary:      "Send message",
		EditableText: bareIDText,
	}
	PrepareNodeInteraction(proto.OutboundVoiceGateModeOff, &ix, i18n.En)
	if ix.LintReport != nil {
		t.Fatalf("off mode PrepareNodeInteraction leaked LintReport: %+v", ix.LintReport)
	}
}
