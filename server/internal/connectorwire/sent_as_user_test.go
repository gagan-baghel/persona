package connectorwire

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestSentOriginKindValidation(t *testing.T) {
	for _, k := range SentOriginKinds {
		if !k.Valid() {
			t.Errorf("SentOriginKind(%q).Valid() = false, want true", k)
		}
		if k.String() != string(k) {
			t.Errorf("SentOriginKind(%q).String() = %q", k, k.String())
		}
	}
	for _, bad := range []SentOriginKind{"", "unknown", "MAIN", "bot"} {
		if bad.Valid() {
			t.Errorf("SentOriginKind(%q).Valid() = true, want false", bad)
		}
	}
}

func TestVoiceTierValidation(t *testing.T) {
	for _, tier := range VoiceTiers {
		if !tier.Valid() {
			t.Errorf("VoiceTier(%q).Valid() = false, want true", tier)
		}
		if tier.String() != string(tier) {
			t.Errorf("VoiceTier(%q).String() = %q", tier, tier.String())
		}
	}
	for _, bad := range []VoiceTier{"", "a", "G", "AB"} {
		if bad.Valid() {
			t.Errorf("VoiceTier(%q).Valid() = true, want false", bad)
		}
	}
}

func TestSentAsUserVoiceGateJSONRoundTrip(t *testing.T) {
	orig := SentAsUser{
		ID:              42,
		Connector:       "lark",
		Action:          "message_send",
		Text:            "ok",
		OriginKind:      SentOriginMain,
		NodeID:          wireids.MachineID("node-1"),
		Lang:            proto.VoiceLintLangEn,
		VoiceTier:       VoiceTierB,
		PipelineVersion: SentVoicePipelineVersion,
		LintHits: &proto.VoiceLintReport{
			Lang: proto.VoiceLintLangEn,
			HardBlocks: []proto.VoiceLintHardBlock{
				{Code: proto.VoiceLintHardBlockCodePOLARITYFLIP, Msg: "negation dropped", SourceClause: "not phone", OutClause: "phone"},
			},
			SoftHints: []proto.VoiceLintSoftHint{
				{Code: proto.VoiceLintSoftHintCodeENDASH, Msg: "dash"},
			},
			AutoFixes: []proto.VoiceAutoFixCode{proto.VoiceAutoFixCodeTrailingPeriod},
		},
		EditReason: proto.VoiceLintEditReasonFactError,
	}
	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatal(err)
	}
	var got SentAsUser
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.OriginKind != orig.OriginKind || got.NodeID != orig.NodeID || got.Lang != orig.Lang ||
		got.VoiceTier != orig.VoiceTier || got.PipelineVersion != orig.PipelineVersion || got.EditReason != orig.EditReason {
		t.Fatalf("scalar fields mismatch: got %+v, want %+v", got, orig)
	}
	if got.LintHits == nil || len(got.LintHits.HardBlocks) != 1 || got.LintHits.HardBlocks[0].Code != proto.VoiceLintHardBlockCodePOLARITYFLIP ||
		len(got.LintHits.SoftHints) != 1 || len(got.LintHits.AutoFixes) != 1 {
		t.Fatalf("lint_hits mismatch: %+v", got.LintHits)
	}

	// Unknown enum values keep their raw string on JSON round-trip and report Valid() == false.
	var future SentAsUser
	if err := json.Unmarshal([]byte(`{"origin_kind":"future_origin","voice_tier":"Z"}`), &future); err != nil {
		t.Fatal(err)
	}
	if future.OriginKind != SentOriginKind("future_origin") || future.OriginKind.Valid() {
		t.Fatalf("unknown origin_kind: %q valid=%v", future.OriginKind, future.OriginKind.Valid())
	}
	if future.VoiceTier != VoiceTier("Z") || future.VoiceTier.Valid() {
		t.Fatalf("unknown voice_tier: %q valid=%v", future.VoiceTier, future.VoiceTier.Valid())
	}
}

// Who wrote a row's text and its tone card (#28305) round-trip, a newer peer's authorship keeps its string, and a row
// that names neither says nothing of them.
func TestSentAsUserAuthoredJSON(t *testing.T) {
	raw, err := json.Marshal(SentAsUser{Authored: proto.SentAuthoredModelEdited, ToneCard: "warm-brief", ToneCardVersion: 2})
	if err != nil {
		t.Fatal(err)
	}
	var got SentAsUser
	if err := json.Unmarshal(raw, &got); err != nil || got.Authored != proto.SentAuthoredModelEdited || got.ToneCard != "warm-brief" || got.ToneCardVersion != 2 || !strings.Contains(string(raw), `"tone_card_version":2`) {
		t.Fatalf("round trip: %s -> %+v (%v)", raw, got, err)
	}
	if err := json.Unmarshal([]byte(`{"authored":"someone_new"}`), &got); err != nil || got.Authored.Valid() || got.Authored != "someone_new" {
		t.Fatalf("an unknown authorship keeps its string and is not valid: %+v (%v)", got, err)
	}
	if raw, _ := json.Marshal(SentAsUser{}); strings.Contains(string(raw), "authored") || strings.Contains(string(raw), "tone_card") { // tone_card_version too
		t.Fatalf("empty fields are omitted: %s", raw)
	}
}

func TestNodeSentContextCarrier(t *testing.T) {
	if _, ok := NodeSentContextFrom(context.Background()); ok {
		t.Fatal("empty context unexpectedly carried NodeSentContext")
	}
	rep := &proto.VoiceLintReport{Lang: proto.VoiceLintLangZh}
	ctx := WithNodeSentContext(context.Background(), NodeSentContext{
		OriginKind:    SentOriginLeader,
		LintHits:      rep,
		HasCardRecord: true,
	})
	got, ok := NodeSentContextFrom(ctx)
	if !ok || got.OriginKind != SentOriginLeader || got.LintHits != rep || !got.HasCardRecord {
		t.Fatalf("NodeSentContextFrom = %+v ok=%v", got, ok)
	}
}
