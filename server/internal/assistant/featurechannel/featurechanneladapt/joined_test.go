package featurechanneladapt

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/featurechannel"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// on is whether feature id is on for a manager on channel c with r, and the rule that decided it.
func on(t *testing.T, c string, r Record, id string) (bool, string) {
	t.Helper()
	r.FeatureChannel = c
	d := decision(t, Channels(assistantwire.UILabs{}, r, true), id)
	return d.Effective, d.Source
}

// memory_dreaming: the owner's saved choice, then manager.json's default, then the channel. Nothing changes on Stable:
// off with neither, the file's value with only the file.
func TestMemoryDreamingDecidesAsBeforeThenByTheChannel(t *testing.T) {
	yes, no := true, false
	dreaming := featurechannel.FeatureMemoryDreaming()
	for _, tc := range []struct {
		name, channel string
		r             Record
		want          bool
		source        string
	}{
		{"nothing on stable", "stable", Record{}, false, "channel"},
		{"the file on stable", "stable", Record{}.WithFileDefault(dreaming, true), true, "file_default"},
		{"a saved off over the file", "stable", Record{MemoryDreaming: &no}.WithFileDefault(dreaming, true), false, "override"},
		{"a saved on", "stable", Record{MemoryDreaming: &yes}, true, "override"},
		{"nothing on beta", "beta", Record{}, true, "channel"},
		{"the file off on beta", "beta", Record{}.WithFileDefault(dreaming, false), false, "file_default"},
	} {
		if got, source := on(t, tc.channel, tc.r, "memory_dreaming"); got != tc.want || source != tc.source {
			t.Errorf("%s: %v by %s, want %v by %s", tc.name, got, source, tc.want, tc.source)
		}
	}
}

// sota_tool_surface: manager.json locks it, then the saved mode (a setting of its own) decides, then the channel.
func TestToolSurfaceDecidesAsBeforeThenByTheChannel(t *testing.T) {
	surface := featurechannel.FeatureSotaToolSurface()
	for _, tc := range []struct {
		name, channel string
		r             Record
		want          bool
		source        string
	}{
		{"nothing on stable", "stable", Record{}, false, "channel"},
		{"nothing on beta", "beta", Record{}, true, "channel"},
		{"a saved legacy on beta", "beta", Record{}.WithChoiceElsewhere(surface, false), false, "override"},
		{"the file over a saved mode", "stable", Record{}.WithChoiceElsewhere(surface, false).WithLock(surface, true), true, "lock"},
	} {
		if got, source := on(t, tc.channel, tc.r, "sota_tool_surface"); got != tc.want || source != tc.source {
			t.Errorf("%s: %v by %s, want %v by %s", tc.name, got, source, tc.want, tc.source)
		}
	}
}

// olderRecord is the record a manager wrote before the channel decided memory_dreaming and sota_tool_surface: every
// other feature's stage, on channel c.
func olderRecord(c string) Record {
	r := SeeStages(assistantwire.UILabs{}, Record{})
	for _, id := range []string{"memory_dreaming", "sota_tool_surface"} {
		delete(r.FeatureSeenStage, id)
	}
	r.FeatureChannel = c
	return r
}

// The upgrade turns nothing on: a manager already on a channel that turns a joining feature on keeps it off, the way a
// replaced feature is kept, unless the owner chose it; on Stable, and on a first record, nothing is kept.
func TestTheUpgradeKeepsJoiningFeaturesOff(t *testing.T) {
	after := SeeStages(assistantwire.UILabs{}, olderRecord("beta"))
	if !slices.Equal(after.FeatureKeptPrevious, []string{"memory_dreaming", "sota_tool_surface"}) {
		t.Fatalf("kept %v, want both joining features", after.FeatureKeptPrevious)
	}
	for _, id := range []string{"memory_dreaming", "sota_tool_surface"} {
		if got, source := on(t, "beta", after, id); got || source != "kept_previous" {
			t.Errorf("%s on beta after the upgrade: %v by %s, want off, kept", id, got, source)
		}
	}
	if again := SeeStages(assistantwire.UILabs{}, after); !slices.Equal(again.FeatureKeptPrevious, after.FeatureKeptPrevious) {
		t.Errorf("a second start changed what is kept: %v", again.FeatureKeptPrevious)
	}
	if onStable := SeeStages(assistantwire.UILabs{}, olderRecord("stable")); len(onStable.FeatureKeptPrevious) != 0 {
		t.Errorf("kept %v on stable", onStable.FeatureKeptPrevious)
	}
	first := Record{FeatureChannel: "beta"}
	if fresh := SeeStages(assistantwire.UILabs{}, first); len(fresh.FeatureKeptPrevious) != 0 {
		t.Errorf("kept %v on a first record", fresh.FeatureKeptPrevious)
	}
	yes := true
	chose := olderRecord("dev")
	chose.MemoryDreaming = &yes
	if kept := SeeStages(assistantwire.UILabs{}, chose).FeatureKeptPrevious; !slices.Equal(kept, []string{"sota_tool_surface"}) {
		t.Errorf("with memory_dreaming chosen, kept %v", kept)
	}
}

// Moving to a channel chooses the stages it adds: a kept feature at one of them follows the channel again; a move
// that adds none of its stage keeps it.
func TestAChannelMoveEndsWhatItChooses(t *testing.T) {
	move := func(from, to string) []string {
		t.Helper()
		r := Record{FeatureChannel: from, FeatureKeptPrevious: []string{"memory_dreaming", "terminal_webgl", "future_feature"}}
		_, moved, err := Edit(assistantwire.UILabs{}, r, assistantwire.FeatureEdit{FeatureChannel: &to})
		if err != nil {
			t.Fatalf("%s → %s: %v", from, to, err)
		}
		return moved.FeatureKeptPrevious
	}
	if kept := move("stable", "beta"); !slices.Equal(kept, []string{"terminal_webgl", "future_feature"}) {
		t.Errorf("stable → beta kept %v, want memory_dreaming chosen", kept)
	}
	for _, tc := range [][2]string{{"beta", "dev"}, {"beta", "stable"}, {"dev", "stable"}} {
		if kept := move(tc[0], tc[1]); len(kept) != 3 {
			t.Errorf("%s → %s kept %v, want all three", tc[0], tc[1], kept)
		}
	}
}

// attention_decay and memrecall_snr are decided by their lock alone, on every channel: listed once the caller adds it,
// off where it says off (unset included) even on dev, so nothing changes (#35758).
func TestLockedFeaturesFollowTheirLockOnEveryChannel(t *testing.T) {
	for _, id := range []string{"attention_decay", "memrecall_snr"} {
		for _, d := range Channels(assistantwire.UILabs{}, Record{FeatureChannel: "dev"}, true).Features {
			if d.Feature == id {
				t.Errorf("%s listed without its lock", id)
			}
		}
	}
	decay, snr := featurechannel.FeatureAttentionDecay(), featurechannel.FeatureMemrecallSNR()
	for _, channel := range []string{"stable", "beta", "dev"} {
		off := Record{}.WithLock(decay, false).WithLock(snr, false)
		onBoth := Record{}.WithLock(decay, true).WithLock(snr, true)
		for _, id := range []string{"attention_decay", "memrecall_snr"} {
			if got, source := on(t, channel, off, id); got || source != "lock" {
				t.Errorf("%s on %s locked off: %v by %s", id, channel, got, source)
			}
			if got, source := on(t, channel, onBoth, id); !got || source != "lock" {
				t.Errorf("%s on %s locked on: %v by %s", id, channel, got, source)
			}
		}
	}
}
