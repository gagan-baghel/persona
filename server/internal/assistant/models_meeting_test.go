//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

// Meeting minutes (meeting.minutes) and the In-meeting conversation (meeting.room), each set apart from its category
// like Lark /agent (#7980, docs/assistant/model-config.md "Meeting minutes and the in-meeting conversation (#7980)").
// Names, addresses and models are placeholders.

// apiProvider is a keyed direct API connection speaking api.
func apiProvider(t *testing.T, s *Service, name, api string) models.StoredLauncher {
	t.Helper()
	key, err := s.models().SealKey("private-test-key")
	if err != nil {
		t.Fatal(err)
	}
	return models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: name, Kind: "api", API: api,
		BaseURL: "https://" + name + ".example.invalid", Model: name + "-model"}, KeySealed: key}
}

// errorOf is the error a refused request answered.
func errorOf(t *testing.T, body []byte) string {
	t.Helper()
	var out struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return out.Error
}

// A room starts on the In-meeting conversation's launcher, model and effort, and on the main chat's while it follows
// it; the main chat itself does not move.
func TestMeetingRoomStartsOnItsModel(t *testing.T) {
	ctx := context.Background()
	mainChat := ModelBinding{Provider: "launcher.claude", Model: "main-model", Effort: "high"}
	for _, c := range []struct {
		name string
		room *ModelBinding
		want ModelBinding
	}{
		{"follows the main chat", nil, ModelBinding{Provider: mainChat.Provider, Model: mainChat.Model, Effort: "low"}},
		{"set apart", &ModelBinding{Provider: "launcher.room-cc", Model: "room-model", Effort: "medium"}, ModelBinding{Provider: "launcher.room-cc", Model: "room-model", Effort: "medium"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRoomFixture(t)
			putLaunchers(t, r.s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "room-cc"}})
			if err := r.s.models().SaveModelRecord(ctx, "assistant", 0, mainChat); err != nil {
				t.Fatal(err)
			}
			if c.room != nil {
				if err := r.s.models().SaveModelRecord(ctx, purposeMeetingRoom, 0, *c.room); err != nil {
					t.Fatal(err)
				}
			}
			r.roomUp(meetingRec, "participant")
			sends := r.sends()
			if len(sends) != 1 {
				t.Fatalf("sends %v", sends)
			}
			start := sends[0]
			if start["launcher"] != c.want.Provider[len("launcher."):] || start["model"] != c.want.Model || start["effort"] != c.want.Effort ||
				start["runtime"] != nil || start["launch"] != "headless" || start["model_fingerprint"] == "" {
				t.Fatalf("room start %v; want %+v", start, c.want)
			}
			main := map[string]any{}
			if err := r.s.models().ApplyModel(ctx, "assistant", main); err != nil || main["model"] != "main-model" || main["effort"] != "high" {
				t.Fatalf("the main chat: %v %v", main, err)
			}
		})
	}
}
