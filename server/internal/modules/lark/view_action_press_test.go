package lark

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
)

// pvactPressAction builds a signed pvact CardAction for a card bound to target.
func pvactPressAction(t *testing.T, target botTarget, mid string) *botcard.CardAction {
	t.Helper()
	scope := botcard.NewPVactScope(testPVactKey, target)
	val, err := botcard.EncodeViewAction(scope, "scenario-3m", "用 300 万情景详细讲解")
	if err != nil {
		t.Fatal(err)
	}
	var a botcard.CardAction
	a.Context.MessageID = mid
	a.Context.ChatID = "oc_owner_dm"
	a.Action.Value = val
	return &a
}

func pvactProofCtx() context.Context {
	return botcard.WithVerifiedOwnerProof(context.Background())
}

// setPVactFeatures overrides the feishu status feature switches for the fake hub.
func setPVactFeatures(f *fakeHub, features assistantwire.FeishuFeatures) {
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_a", PairedAt: time.Unix(100, 0), Features: features}, nil
	})
}

// TestPVactCardActionRoutesReplyThroughExactBinding exercises the secure pvact path end to end through lark dispatch:
// the signed envelope is verified against the exact card-bound target and the reply is delivered once.
func TestPVactCardActionRoutesReplyThroughExactBinding(t *testing.T) {
	f, _ := feishuHub("ou_a", time.Unix(100, 0))
	setPVactFeatures(f, assistantwire.FeishuFeatures{Main: true, Agents: true, Cards: true})
	s := newTestService(t, f)
	s.lang = string(i18n.En)

	const mid = "om_pvact_card"
	target := botTarget{Kind: targetAgent, MachineID: "m1", SessionID: "s1"}
	s.chat().rememberBotThread(mid, target, "scenario card")
	// A different current target must not be used: the card is bound exactly.
	s.chat().setBotCurrent(botTarget{Kind: targetMain})

	a := pvactPressAction(t, target, mid)
	resp := s.chat().botCardAction(pvactProofCtx(), a, "")
	if resp == nil || resp.Toast == nil || resp.Toast.Type != "success" {
		t.Fatalf("response = %+v, want success toast", resp)
	}
	if err := s.layer.Wait(context.Background()); err != nil {
		t.Fatalf("layer wait: %v", err)
	}

	runs := s.ch().started
	if len(runs) != 1 {
		t.Fatalf("StartRun calls = %d, want 1: %+v", len(runs), runs)
	}
	r := runs[0]
	if r.text != "用 300 万情景详细讲解" {
		t.Fatalf("delivered text = %q", r.text)
	}
	if r.t.Kind != assistantwire.ChatAgent || r.t.MachineID != "m1" || r.t.SessionID != "s1" {
		t.Fatalf("routed target = %+v, want m1/s1 agent", r.t)
	}
	if r.replyTo != mid {
		t.Fatalf("replyTo = %q, want real card %q", r.replyTo, mid)
	}
	if !strings.HasPrefix(r.messageID, botcard.PVactKind+"-") {
		t.Fatalf("client identity = %q, want stable pvact id", r.messageID)
	}
}

// TestPVactReplaySecondPressDoesNotRunTwice proves the durable one-shot claim blocks Feishu retries/double-clicks.
func TestPVactReplaySecondPressDoesNotRunTwice(t *testing.T) {
	f, _ := feishuHub("ou_a", time.Unix(100, 0))
	setPVactFeatures(f, assistantwire.FeishuFeatures{Main: true, Agents: true})
	s := newTestService(t, f)
	s.lang = string(i18n.En)

	const mid = "om_pvact_replay"
	target := botTarget{Kind: targetPersona, SessionID: "s1"}
	s.chat().rememberBotThread(mid, target, "card")
	a := pvactPressAction(t, target, mid)
	ctx := pvactProofCtx()

	first := s.chat().botCardAction(ctx, a, "")
	if first == nil || first.Toast == nil || first.Toast.Type != "success" {
		t.Fatalf("first press = %+v, want success", first)
	}
	second := s.chat().botCardAction(ctx, a, "")
	if second == nil || second.Toast == nil || second.Toast.Type != "info" {
		t.Fatalf("replay = %+v, want info/already-handled", second)
	}
	if err := s.layer.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if runs := s.ch().started; len(runs) != 1 {
		t.Fatalf("replay started %d runs, want exactly 1: %+v", len(runs), runs)
	}
}

// TestPVactUnboundOrEvictedCardRejectedWithoutCurrentFallback ensures an unbound/evicted/empty-mid card never routes to
// the chat's silent Current target.
func TestPVactUnboundOrEvictedCardRejectedWithoutCurrentFallback(t *testing.T) {
	f, _ := feishuHub("ou_a", time.Unix(100, 0))
	setPVactFeatures(f, assistantwire.FeishuFeatures{Main: true, Agents: true})
	s := newTestService(t, f)
	s.lang = string(i18n.En)

	// The current target is an unrelated agent: a fallback would inject into it.
	s.chat().setBotCurrent(botTarget{Kind: targetAgent, MachineID: "m9", SessionID: "s9"})

	target := botTarget{Kind: targetPersona, SessionID: "s1"}
	scope := botcard.NewPVactScope(testPVactKey, target)

	cases := []struct {
		name string
		mid  string
		bind bool
	}{
		{"empty message id", "", false},
		{"never bound", "om_never_bound", false},
		{"evicted binding", "om_evicted", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.bind {
				s.chat().rememberBotThread(tc.mid, target, "card")
				// Evict the binding exactly like the 500-entry/30-day prune would.
				b := s.chat().fbot()
				b.mu.Lock()
				delete(b.st.Threads, tc.mid)
				b.mu.Unlock()
			}
			val, err := botcard.EncodeViewAction(scope, "act", "reply")
			if err != nil {
				t.Fatal(err)
			}
			a := &botcard.CardAction{}
			a.Context.MessageID = tc.mid
			a.Action.Value = val
			resp := s.chat().botCardAction(pvactProofCtx(), a, "")
			if resp == nil || resp.Toast == nil || resp.Toast.Type != "info" {
				t.Fatalf("response = %+v, want info card_expired", resp)
			}
		})
	}
	if err := s.layer.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if runs := s.ch().started; len(runs) != 0 {
		t.Fatalf("unbound/evicted presses started runs: %+v", runs)
	}

	// The exact resolver itself must report ok=false and not return Current.
	if got, _, ok := s.chat().ResolvePVactBinding(context.Background(), "om_never_bound"); ok {
		t.Fatalf("unbound resolver = %+v ok=true, want ok=false", got)
	}
}

// TestPVactFeatureGateRejectsDisabledSwitches covers Main/Agents off.
func TestPVactFeatureGateRejectsDisabledSwitches(t *testing.T) {
	for _, tc := range []struct {
		name     string
		features assistantwire.FeishuFeatures
		target   botTarget
	}{
		{"main off persona", assistantwire.FeishuFeatures{Main: false, Agents: true}, botTarget{Kind: targetPersona, SessionID: "s1"}},
		{"agents off agent", assistantwire.FeishuFeatures{Main: true, Agents: false}, botTarget{Kind: targetAgent, MachineID: "m1", SessionID: "s1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := feishuHub("ou_a", time.Unix(100, 0))
			setPVactFeatures(f, tc.features)
			s := newTestService(t, f)
			s.lang = string(i18n.En)
			s.chat().rememberBotThread("om_off", tc.target, "card")
			a := pvactPressAction(t, tc.target, "om_off")
			resp := s.chat().botCardAction(pvactProofCtx(), a, "")
			if resp == nil || resp.Toast == nil || resp.Toast.Type != "error" {
				t.Fatalf("response = %+v, want error toast", resp)
			}
			if err := s.layer.Wait(context.Background()); err != nil {
				t.Fatal(err)
			}
			if runs := s.ch().started; len(runs) != 0 {
				t.Fatalf("disabled-feature press started runs: %+v", runs)
			}
		})
	}
}

// TestPVactRejectsMissingOwnerProof ensures a press without the verified official-owner proof is refused.
func TestPVactRejectsMissingOwnerProof(t *testing.T) {
	f, _ := feishuHub("ou_a", time.Unix(100, 0))
	setPVactFeatures(f, assistantwire.FeishuFeatures{Main: true})
	s := newTestService(t, f)
	s.lang = string(i18n.En)
	target := botTarget{Kind: targetPersona, SessionID: "s1"}
	s.chat().rememberBotThread("om_noproof", target, "card")
	a := pvactPressAction(t, target, "om_noproof")
	resp := s.chat().botCardAction(context.Background(), a, "") // no proof marker
	if resp == nil || resp.Toast == nil || resp.Toast.Type != "info" {
		t.Fatalf("response = %+v, want info(expired)", resp)
	}
	if err := s.layer.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if runs := s.ch().started; len(runs) != 0 {
		t.Fatalf("proof-less press started runs: %+v", runs)
	}
}

// TestPVactCardActionRejectsBadEnvelope ensures a tampered/unsigned envelope starts no run.
func TestPVactCardActionRejectsBadEnvelope(t *testing.T) {
	f, _ := feishuHub("ou_a", time.Unix(100, 0))
	setPVactFeatures(f, assistantwire.FeishuFeatures{Main: true})
	s := newTestService(t, f)
	s.lang = string(i18n.En)

	var a botcard.CardAction
	a.Context.MessageID = "om_pvact_bad"
	a.Action.Value = map[string]any{"a": "pvact", "id": "x", "r": "inject"} // no signature
	resp := s.chat().botCardAction(pvactProofCtx(), &a, "")
	if resp == nil || resp.Toast == nil || resp.Toast.Type != "info" {
		t.Fatalf("response = %+v, want info toast", resp)
	}
	if len(s.ch().started) != 0 {
		t.Fatalf("bad envelope started runs: %+v", s.ch().started)
	}
}

// TestPVactInFlightKeyReadsActionValue pins the dedup key source.
func TestPVactInFlightKeyReadsActionValue(t *testing.T) {
	var a botcard.CardAction
	a.Context.MessageID = "om_1"
	a.Action.Value = map[string]any{"a": "pvact", "id": "btn"}
	if got := botcard.PVactInFlightKey(&a); got != "pvact:om_1:btn" {
		t.Fatalf("key = %q", got)
	}
	if got := botcard.PVactInFlightKey(nil); got != "" {
		t.Fatalf("nil key = %q", got)
	}
}
