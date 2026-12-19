//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
)

// A model picked for a conversation switched to another agent goes through logicalUpdatePick, which writes the
// segment and never reaches the pick book. It still ends following the defaults: the mark Switch all models left goes,
// instead of waiting to be pushed out by 512 newer ones (#30087 review).
func TestLogicalPickDropsTheFollowMark(t *testing.T) {
	s, f, d := acceptedPair(t, "codex")
	ctx := t.Context()
	f.answerNode("assistant.segment.check", func(string, json.RawMessage) (any, error) {
		return segmentTarget{Registered: true, Engine: "codex", SupervisionPolicy: true, Prepare: true}, nil
	})
	if err := d.PutSetting(ctx, models.FollowDefaultsKey, map[string]map[string]string{
		"side-chat": {"machine_id": "server", "at": "2026-12-01T00:00:00Z"},
		"other":     {"machine_id": "server", "at": "2026-12-01T00:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}
	if !s.models().FollowsDefaults(ctx, "server", "side-chat") {
		t.Fatal("fixture mark not read")
	}
	pick := func(old models.ModelPick, _ bool) (*models.ModelPick, bool) {
		old.Model = "new-model"
		return &old, true
	}
	if handled, err := s.logicalUpdatePick(ctx, "side-chat", pick); err != nil || !handled {
		t.Fatalf("pick: handled=%v err=%v", handled, err)
	}
	if s.models().FollowsDefaults(ctx, "server", "side-chat") {
		t.Fatal("still marked after a model was picked on the segment")
	}
	if !s.models().FollowsDefaults(ctx, "server", "other") {
		t.Fatal("another conversation's mark went too")
	}
}
