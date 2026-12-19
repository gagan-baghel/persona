package feishutier_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/feishutier"
)

func TestClassifyTierTable(t *testing.T) {
	cases := []struct {
		name string
		opts []feishutier.Option
		want feishutier.Decision
	}{
		// The shipped default is ON: a routine task result with no options at all coalesces.
		{"default routine coalesces", nil, feishutier.Digest},
		{"explicit enabled routine coalesces", []feishutier.Option{feishutier.WithEnabled(true), feishutier.WithRoutine(true)}, feishutier.Digest},
		{"unnamed routine task coalesces", []feishutier.Option{feishutier.WithRoutine(true)}, feishutier.Digest},
		{"explicit P1 routine coalesces", []feishutier.Option{feishutier.WithLevel(feishutier.LevelP1), feishutier.WithRoutine(true)}, feishutier.Digest},
		{"empty level with routine flag coalesces", []feishutier.Option{feishutier.WithLevel(""), feishutier.WithRoutine(true)}, feishutier.Digest},

		// The kill switch is an immediate opt-out: every turn is the old per-run card.
		{"kill switch off restores immediate", []feishutier.Option{feishutier.WithEnabled(false), feishutier.WithRoutine(true)}, feishutier.Immediate},
		{"kill switch off beats P0", []feishutier.Option{feishutier.WithEnabled(false), feishutier.WithLevel(feishutier.LevelP0)}, feishutier.Immediate},
		{"kill switch off beats failure", []feishutier.Option{feishutier.WithEnabled(false), feishutier.WithFailed(true)}, feishutier.Immediate},

		// P0 / owner-action / error cards stay immediate.
		{"explicit P0 is immediate", []feishutier.Option{feishutier.WithLevel(feishutier.LevelP0), feishutier.WithRoutine(true)}, feishutier.Immediate},
		{"structured P0 is immediate", []feishutier.Option{feishutier.WithP0(true), feishutier.WithRoutine(true)}, feishutier.Immediate},
		{"ask decision is immediate", []feishutier.Option{feishutier.WithAsk(true), feishutier.WithRoutine(true)}, feishutier.Immediate},
		{"awaits reply is immediate", []feishutier.Option{feishutier.WithAwaitingReply(true), feishutier.WithRoutine(true)}, feishutier.Immediate},
		{"failure is immediate", []feishutier.Option{feishutier.WithFailed(true), feishutier.WithRoutine(true)}, feishutier.Immediate},
		{"failure without routine flag is immediate", []feishutier.Option{feishutier.WithFailed(true)}, feishutier.Immediate},
		{"blocked is immediate", []feishutier.Option{feishutier.WithBlocked(true), feishutier.WithRoutine(true)}, feishutier.Immediate},
		{"error beats an explicit P2 label", []feishutier.Option{feishutier.WithLevel(feishutier.LevelP2), feishutier.WithFailed(true)}, feishutier.Immediate},
		{"ask beats an explicit P1 label", []feishutier.Option{feishutier.WithLevel(feishutier.LevelP1), feishutier.WithAsk(true)}, feishutier.Immediate},

		// P2 aligns with the grading silent class; PR1 root keeps the old mirror as the fallback.
		{"explicit P2 routine is silent", []feishutier.Option{feishutier.WithLevel(feishutier.LevelP2), feishutier.WithRoutine(true)}, feishutier.Silent},
		{"explicit P2 without flags is silent", []feishutier.Option{feishutier.WithLevel(feishutier.LevelP2)}, feishutier.Silent},

		// Unknown/non-routine input defaults to the safe historical path.
		{"non-routine without urgent signal is immediate", []feishutier.Option{feishutier.WithRoutine(false)}, feishutier.Immediate},
		{"unknown level with routine coalesces", []feishutier.Option{feishutier.WithLevel("P9"), feishutier.WithRoutine(true)}, feishutier.Digest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := feishutier.Classify(tc.opts...)
			if got != tc.want {
				t.Fatalf("Classify() = %q, want %q", got.String(), tc.want.String())
			}
			if got.Coalesce() != (tc.want == feishutier.Digest) {
				t.Fatalf("Coalesce() = %v for decision %q, want %v", got.Coalesce(), got.String(), tc.want == feishutier.Digest)
			}
			if got.Silent() != (tc.want == feishutier.Silent) {
				t.Fatalf("Silent() = %v for decision %q, want %v", got.Silent(), got.String(), tc.want == feishutier.Silent)
			}
		})
	}
}

// TestSettingKeyPinned pins the kill-switch key the root wiring and the implementation report name.
func TestSettingKeyPinned(t *testing.T) {
	if feishutier.SettingKey != "feishu.task_digest.enabled" {
		t.Fatalf("SettingKey = %q", feishutier.SettingKey)
	}
}

func TestDecisionString(t *testing.T) {
	for _, tc := range []struct {
		d    feishutier.Decision
		want string
	}{
		{feishutier.Immediate, "immediate"},
		{feishutier.Digest, "digest"},
		{feishutier.Silent, "silent"},
		{feishutier.Decision{}, "immediate"}, // zero value is the safe immediate route
	} {
		if got := tc.d.String(); got != tc.want {
			t.Fatalf("%v.String() = %q, want %q", tc.d, got, tc.want)
		}
	}
}

// fakeSettings is a SettingReader with raw JSON values keyed like the manager store.
type fakeSettings struct {
	raw map[string]json.RawMessage
	err error
}

func (f fakeSettings) Setting(_ context.Context, key string, out any) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	raw, ok := f.raw[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func TestEnabledKillSwitch(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		st   fakeSettings
		want bool
	}{
		{"unset defaults on", fakeSettings{}, true},
		{"explicit true on", fakeSettings{raw: map[string]json.RawMessage{feishutier.SettingKey: json.RawMessage("true")}}, true},
		{"explicit false off", fakeSettings{raw: map[string]json.RawMessage{feishutier.SettingKey: json.RawMessage("false")}}, false},
		{"corrupt value fails open to on", fakeSettings{raw: map[string]json.RawMessage{feishutier.SettingKey: json.RawMessage(`"yes"`)}}, true},
		{"read error fails open to on", fakeSettings{err: errors.New("store down")}, true},
		{"other key does not switch", fakeSettings{raw: map[string]json.RawMessage{"other.key": json.RawMessage("false")}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := feishutier.Enabled(ctx, tc.st); got != tc.want {
				t.Fatalf("Enabled() = %v, want %v", got, tc.want)
			}
		})
	}
	if got := feishutier.Enabled(ctx, nil); !got {
		t.Fatal("Enabled(nil reader) = false, want the shipped default on")
	}
}

// TestClassifyWithKillSwitchSetting wires Enabled into Classify the way the root does: an explicit
// stored false makes every routine turn immediate.
func TestClassifyHonorsEnabledSetting(t *testing.T) {
	off := fakeSettings{raw: map[string]json.RawMessage{feishutier.SettingKey: json.RawMessage("false")}}
	on := fakeSettings{}
	if feishutier.Classify(feishutier.WithEnabled(feishutier.Enabled(context.Background(), off)), feishutier.WithRoutine(true)) != feishutier.Immediate {
		t.Fatal("stored kill switch false did not force Immediate")
	}
	if feishutier.Classify(feishutier.WithEnabled(feishutier.Enabled(context.Background(), on)), feishutier.WithRoutine(true)) != feishutier.Digest {
		t.Fatal("unset kill switch did not keep the routine turn on Digest")
	}
}
