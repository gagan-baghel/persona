package convswitch

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// A live switch or a resume keeps the epoch it ran on; a handoff, and an item saved before levels, begins the next one:
// the limit fallback's return and its ownership check read the epoch a switch left this way.
func TestEpochAfterFollowsTheLevel(t *testing.T) {
	for level, want := range map[proto.SwitchLevel]int64{models.SwitchLive: 4, models.SwitchResume: 4, models.SwitchHandoff: 5, "": 5} {
		if got := (ConversationSwitchItem{ExpectedEpoch: 4, Level: level}).EpochAfter(); got != want {
			t.Errorf("level %q: epochAfter = %d, want %d", level, got, want)
		}
	}
}

func TestAutomaticReturnRequiresTheForwardChoice(t *testing.T) {
	for _, level := range []proto.SwitchLevel{models.SwitchLive, models.SwitchResume, models.SwitchHandoff} {
		t.Run(string(level), func(t *testing.T) {
			f := ConversationSwitchItem{Machine: "server", ConversationID: "chat", OperationID: "forward", ExpectedEpoch: 4, Level: level, Phase: "accepted", Outcome: Switched, Target: models.ConversationExecution{Machine: "server", Launcher: "claude", Model: "b"}}
			src := SwitchSnapshot{logical: f.operation().ref, epoch: f.EpochAfter(), segment: "second", execution: f.Target,
				pick: db.PickVersion{Revision: 7, OperationID: f.OperationID, Level: level, Epoch: f.EpochAfter(), SegmentID: "second"}}
			owns := func(item ConversationSwitchItem, s SwitchSnapshot, revision int64) bool {
				st := &ConversationSwitchState{Batches: []ConversationSwitchBatch{{ID: "f", Fallback: &ConversationSwitchFallback{PickRevision: revision},
					Items: []ConversationSwitchItem{item}}}}
				return s.ownsFallback(t.Context(), chatModels{}, st, "f")
			}
			src.execution.PermissionMode = "default"
			if !owns(f, src, 7) || owns(f, src, 0) || owns(f, src, 6) {
				t.Fatal("return requires the exact revision and normalized target")
			}
			for name, change := range map[string]func(*ConversationSwitchItem, *SwitchSnapshot){
				"session":    func(f *ConversationSwitchItem, _ *SwitchSnapshot) { f.ConversationID = "another" },
				"outcome":    func(f *ConversationSwitchItem, _ *SwitchSnapshot) { f.Outcome = Switching },
				"phase":      func(f *ConversationSwitchItem, _ *SwitchSnapshot) { f.Phase = "rejected" },
				"operation":  func(f *ConversationSwitchItem, _ *SwitchSnapshot) { f.OperationID = "other" },
				"segment":    func(_ *ConversationSwitchItem, s *SwitchSnapshot) { s.segment = "other" },
				"epoch":      func(_ *ConversationSwitchItem, s *SwitchSnapshot) { s.epoch++ },
				"model":      func(_ *ConversationSwitchItem, s *SwitchSnapshot) { s.execution.Model = "c" },
				"permission": func(_ *ConversationSwitchItem, s *SwitchSnapshot) { s.execution.PermissionMode = "plan" },
				"legacy":     func(_ *ConversationSwitchItem, s *SwitchSnapshot) { s.pick = db.PickVersion{} },
			} {
				item, now := f, src
				change(&item, &now)
				if owns(item, now, 7) {
					t.Errorf("accepted mismatched %s", name)
				}
			}
		})
	}
}
