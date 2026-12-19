package outboundvoice

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestValidateAndNormalizeBrief(t *testing.T) {
	t.Run("valid values are normalized", func(t *testing.T) {
		mt, ask, facts, prior, err := ValidateAndNormalizeBrief(
			" notify ",
			"  confirm rollout window  ",
			[]string{"  Cluster A has 2 nodes ", "   ", "Cluster B has 8 nodes"},
			"  om_thread_1  ",
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if mt != "notify" || ask != "confirm rollout window" || prior != "om_thread_1" {
			t.Fatalf("normalized = (%q, %q, %q)", mt, ask, prior)
		}
		if len(facts) != 2 || facts[0] != "Cluster A has 2 nodes" || facts[1] != "Cluster B has 8 nodes" {
			t.Fatalf("facts = %#v", facts)
		}
		src := BuildLintSource(facts)
		want := "Cluster A has 2 nodes\nCluster B has 8 nodes"
		if src != want {
			t.Fatalf("BuildLintSource = %q, want %q", src, want)
		}
		if got := BuildLintSource(nil); got != "" {
			t.Fatalf("BuildLintSource(nil) = %q, want empty", got)
		}
	})

	t.Run("all closed msg_type values accepted", func(t *testing.T) {
		for _, mt := range []string{"", "notify", "ask", "reply", "handoff", "announce"} {
			if !ValidBriefMsgType(mt) {
				t.Fatalf("ValidBriefMsgType(%q) = false, want true", mt)
			}
			if _, _, _, _, err := ValidateAndNormalizeBrief(mt, "", nil, ""); err != nil {
				t.Fatalf("msg_type %q failed: %v", mt, err)
			}
		}
	})

	t.Run("invalid msg_type and oversized bounds rejected", func(t *testing.T) {
		cases := []struct {
			name   string
			mt     string
			ask    string
			facts  []string
			prior  string
			expect string
		}{
			{"unknown_msg_type", "broadcast", "", nil, "", "invalid msg_type"},
			{"uppercase_msg_type", "NOTIFY", "", nil, "", "invalid msg_type"},
			{"invalid_utf8_msg_type", "\xff", "", nil, "", "msg_type"},
			{"oversized_single_ask", "ask", strings.Repeat("a", MaxBriefSingleAskBytes+1), nil, "", "single_ask"},
			{"nul_single_ask", "ask", "ok\x00bad", nil, "", "single_ask"},
			{"oversized_prior_ref", "reply", "", nil, strings.Repeat("p", MaxBriefPriorThreadBytes+1), "prior_thread_ref"},
			{"too_many_facts", "reply", "", make([]string, MaxBriefSourceFacts+1), "", "at most 20"},
			{"oversized_facts_bytes", "reply", "", []string{strings.Repeat("f", MaxBriefSourceFactsBytes+1)}, "", "8000 bytes"},
			{"nul_in_fact", "reply", "", []string{"valid", "bad\x00fact"}, "", "source_facts"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, _, _, _, err := ValidateAndNormalizeBrief(tc.mt, tc.ask, tc.facts, tc.prior)
				if err == nil || !strings.Contains(err.Error(), tc.expect) {
					t.Fatalf("err = %v, want substring %q", err, tc.expect)
				}
			})
		}
	})
}

func TestHasHardBlocksWithSourceAndLintMessageSendBrief(t *testing.T) {
	polaritySrc := BuildLintSource([]string{"deviceModel 存的是设备型号，不是电话号码"}) // i18n-ignore: Chinese polarity fixture
	inverted := "deviceModel 存的是设备型号和电话号码"                                 // i18n-ignore: Chinese polarity inversion fixture
	if HasHardBlocks(proto.OutboundVoiceGateModeStrict, inverted) {
		t.Fatal("standalone HasHardBlocks without source should not flag polarity flip")
	}
	if !HasHardBlocksWithSource(proto.OutboundVoiceGateModeStrict, inverted, polaritySrc) {
		t.Fatal("HasHardBlocksWithSource must catch polarity inversion against source_facts in strict mode")
	}
	if HasHardBlocksWithSource(proto.OutboundVoiceGateModeOff, inverted, polaritySrc) || HasHardBlocksWithSource(proto.OutboundVoiceGateModeAdvisory, inverted, polaritySrc) {
		t.Fatal("HasHardBlocksWithSource must return false in off and advisory modes")
	}

	// Calibrated ENTITY_NUM_SWAP is downgraded to a soft hint even in strict mode (never blocks fast paths).
	swapSrc := BuildLintSource([]string{"ClusterA 影响 2 台，ClusterB 影响 8 台"}) // i18n-ignore: Chinese entity-number fixture
	swapped := "ClusterA 影响 8 台，ClusterB 影响 2 台"                            // i18n-ignore: Chinese entity-number swap fixture
	if HasHardBlocksWithSource(proto.OutboundVoiceGateModeStrict, swapped, swapSrc) {
		t.Fatal("downgraded ENTITY_NUM_SWAP must not be a hard block")
	}
	swapRep, _, _ := LintMessageSendBrief(proto.OutboundVoiceGateModeStrict, swapped, swapSrc, "reply", false, "user", nil, nil)
	if swapRep == nil || len(swapRep.HardBlocks) != 0 || len(swapRep.SoftHints) == 0 || swapRep.SoftHints[0].Code != proto.VoiceLintSoftHintCodeENTITYNUMSWAP {
		t.Fatalf("expected downgraded ENTITY_NUM_SWAP soft hint on named clusters, got %+v", swapRep)
	}

	// Regression P1-1a: single_ask without source_facts must NOT create a lint source or cause false NEW_NUMBER/NEW_STATUS blocks.
	_, _, normFactsEmpty, _, err := ValidateAndNormalizeBrief("ask", "确认一下发布窗口是否可以提前", nil, "") // i18n-ignore: test fixture
	if err != nil {
		t.Fatalf("ValidateAndNormalizeBrief: %v", err)
	}
	emptySrc := BuildLintSource(normFactsEmpty)
	if emptySrc != "" {
		t.Fatalf("empty source_facts must produce empty lint source, got %q", emptySrc)
	}
	askDraft := "P99 已从 800ms 降到 120ms，已修复，今天能提前发吗？" // i18n-ignore: test fixture
	if HasHardBlocksWithSource(proto.OutboundVoiceGateModeStrict, askDraft, emptySrc) {
		t.Fatal("empty source_facts with numbers/status must not trigger false hard blocks")
	}
	askRep, _, _ := LintMessageSendBrief(proto.OutboundVoiceGateModeStrict, askDraft, emptySrc, "ask", false, "user", nil, nil)
	if askRep != nil && len(askRep.HardBlocks) > 0 {
		t.Fatalf("unexpected false hard blocks on normal ask draft: %+v", askRep.HardBlocks)
	}

	// Regression P1-1b: putting an unprompted commitment inside single_ask
	// cannot pollute BuildLintSource or bypass UNPROMPTED_COMMITMENT.
	_, _, commitFacts, _, err := ValidateAndNormalizeBrief("ask", "要不我先帮你改一下配置", nil, "") // i18n-ignore: test fixture
	if err != nil {
		t.Fatal(err)
	}
	if !HasHardBlocksWithSource(proto.OutboundVoiceGateModeStrict, "要不我先帮你改一下配置", BuildLintSource(commitFacts)) { // i18n-ignore: test fixture
		t.Fatal("single_ask containing commitment text must never bypass UNPROMPTED_COMMITMENT")
	}
	_, _, swapFacts, _, err := ValidateAndNormalizeBrief("reply", swapped, []string{"ClusterA 影响 2 台，ClusterB 影响 8 台"}, "") // i18n-ignore: test fixture
	if err != nil {
		t.Fatal(err)
	}
	swapRep2, _, _ := LintMessageSendBrief(proto.OutboundVoiceGateModeStrict, swapped, BuildLintSource(swapFacts), "reply", false, "user", nil, nil)
	if swapRep2 == nil || len(swapRep2.SoftHints) == 0 || swapRep2.SoftHints[0].Code != proto.VoiceLintSoftHintCodeENTITYNUMSWAP {
		t.Fatalf("single_ask repeating swapped entity numbers must not suppress ENTITY_NUM_SWAP soft hint: %+v", swapRep2)
	}

	// LintMessageSendBrief passes source_facts, msg_type, and allow_long cleanly in strict mode.
	rep, _, sha := LintMessageSendBrief(proto.OutboundVoiceGateModeStrict, inverted, polaritySrc, "reply", true, "user", nil, nil)
	if rep == nil || len(rep.HardBlocks) == 0 || len(sha) != 64 {
		t.Fatalf("expected polarity hard block even with allow_long=true, got rep=%+v sha=%q", rep, sha)
	}
	// Bot-only identity still runs source-anchored hard blocks (POLARITY_FLIP) in strict mode while skipping soft hints.
	botOpts := []proto.SenderOption{{Key: "larkcli:bot", Identity: proto.OutboundIdentityBot}}
	botRep, _, _ := LintMessageSendBrief(proto.OutboundVoiceGateModeStrict, inverted, polaritySrc, "notify", false, "bot", botOpts, nil)
	if botRep == nil || len(botRep.HardBlocks) == 0 || len(botRep.SoftHints) != 0 {
		t.Fatalf("bot identity must still enforce source_facts hard blocks without soft hints, got %+v", botRep)
	}

	// msg_type=notify triggers NOTIFY_ASK_TAIL on user sends.
	notifyRep, _, _ := LintMessageSendBrief(proto.OutboundVoiceGateModeStrict, "发布已经完成了，你看下行吗？", "", "notify", false, "user", nil, nil) // i18n-ignore: Chinese notify ask-tail fixture
	foundAskTail := false
	if notifyRep != nil {
		for _, h := range notifyRep.SoftHints {
			if h.Code == proto.VoiceLintSoftHintCodeNOTIFYASKTAIL {
				foundAskTail = true
			}
		}
	}
	if !foundAskTail {
		t.Fatalf("expected NOTIFY_ASK_TAIL soft hint for msg_type=notify, got %+v", notifyRep)
	}

	// allow_long=true suppresses length soft hints while keeping non-length soft hints.
	longText := strings.Repeat("rollout status update item detail ", 40) + "hope this helps"
	longRep, _, _ := LintMessageSendBrief(proto.OutboundVoiceGateModeStrict, longText, "", "reply", false, "user", nil, nil)
	allowLongRep, _, _ := LintMessageSendBrief(proto.OutboundVoiceGateModeStrict, longText, "", "reply", true, "user", nil, nil)
	hasLength := func(r *proto.VoiceLintReport) bool {
		if r == nil {
			return false
		}
		for _, h := range r.SoftHints {
			if h.Code == proto.VoiceLintSoftHintCodeENMSGLONG || h.Code == proto.VoiceLintSoftHintCodeENMSGTOOLONG {
				return true
			}
		}
		return false
	}
	if !hasLength(longRep) {
		t.Fatalf("expected EN length hint when allow_long=false, got %+v", longRep)
	}
	if hasLength(allowLongRep) {
		t.Fatalf("allow_long=true must suppress EN length hint, got %+v", allowLongRep)
	}
	if allowLongRep == nil || len(allowLongRep.SoftHints) == 0 {
		t.Fatalf("allow_long=true must preserve filler soft hint, got %+v", allowLongRep)
	}
}
