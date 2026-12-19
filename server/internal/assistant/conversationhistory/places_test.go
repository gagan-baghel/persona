package conversationhistory

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// assistant.conversations reports the authoritative space/project geometry:
// main and direction leaders have no space, a space conversation carries its
// slug, and a leader carries its bound KB project slug. Resolution is one
// batch for the whole page, and the new fields are omitted when empty.
func TestRunAddsConversationSpaceAndProject(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	list := []proto.Session{
		{SessionID: "conv-main", UpdatedAt: now, Space: "stale-main-space"},
		{SessionID: "conv-space", UpdatedAt: now, Space: "stale-space"},
		{SessionID: "conv-leader", UpdatedAt: now, Space: "should-be-blank"},
		{SessionID: "conv-plain", UpdatedAt: now},
		{SessionID: "conv-page-1", UpdatedAt: now.Add(-30 * time.Minute)},
		{SessionID: "conv-page-2", UpdatedAt: now.Add(-31 * time.Minute)},
		{SessionID: "conv-before-since", UpdatedAt: now.Add(-2 * time.Hour)},
	}
	o := pageOptions(now.Add(-time.Hour), time.Time{}, 4, 0)
	o.main = "conv-main"
	var asked []string
	o = o.Places(func(_ context.Context, ids []string) (map[string]string, map[string]string) {
		asked = append([]string(nil), ids...)
		spaces := map[string]string{
			"conv-main":   "",
			"conv-space":  "qa-space",
			"conv-leader": "",
			"conv-plain":  "",
		}
		leaders := map[string]string{"conv-leader": "proj-alpha"}
		return spaces, leaders
	})

	res := Run(t.Context(), o, list)
	if res.Total != 6 || len(res.Items) != 4 {
		t.Fatalf("items = %d total %d, want first page of 4 from 6 in-window conversations", len(res.Items), res.Total)
	}
	wantFirst := map[string]bool{"conv-main": true, "conv-space": true, "conv-leader": true, "conv-plain": true}
	if len(asked) != 4 {
		t.Fatalf("place facts asked for %v, want only the four returned ids", asked)
	}
	for _, id := range asked {
		if !wantFirst[id] {
			t.Errorf("place facts asked for %q, which was filtered out or paged out: %v", id, asked)
		}
	}
	byID := map[string]int{}
	for i, item := range res.Items {
		byID[item.ID] = i
	}
	cases := map[string][2]string{
		"conv-main":   {"", ""},
		"conv-space":  {"qa-space", ""},
		"conv-leader": {"", "proj-alpha"},
		"conv-plain":  {"", ""},
	}
	for id, want := range cases {
		item := res.Items[byID[id]]
		if item.Space != want[0] || item.Project != want[1] {
			t.Errorf("%s space/project = %q/%q, want %q/%q", id, item.Space, item.Project, want[0], want[1])
		}
	}

	raw, err := json.Marshal(res.Items[byID["conv-main"]])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["space"]; ok {
		t.Errorf("empty space must be omitted for main: %s", raw)
	}
	if _, ok := fields["project"]; ok {
		t.Errorf("empty project must be omitted for main: %s", raw)
	}
	leaderRaw, err := json.Marshal(res.Items[byID["conv-leader"]])
	if err != nil {
		t.Fatal(err)
	}
	var leaderFields map[string]json.RawMessage
	if err := json.Unmarshal(leaderRaw, &leaderFields); err != nil {
		t.Fatal(err)
	}
	if _, ok := leaderFields["space"]; ok {
		t.Errorf("leader space must be omitted: %s", leaderRaw)
	}
	if string(leaderFields["project"]) != `"proj-alpha"` {
		t.Errorf("leader project missing: %s", leaderRaw)
	}

	// The offset page asks only for its own two ids, never the first page or
	// the conversation excluded by since.
	asked = nil
	o.offset = 4
	second := Run(t.Context(), o, list)
	if second.Total != 6 || len(second.Items) != 2 {
		t.Fatalf("second page items = %d total %d, want 2 of 6", len(second.Items), second.Total)
	}
	if len(asked) != 2 {
		t.Fatalf("offset page place facts asked for %v, want exactly its two items", asked)
	}
	for _, id := range asked {
		if id != "conv-page-1" && id != "conv-page-2" {
			t.Errorf("offset page asked for non-returned id %q: %v", id, asked)
		}
	}
}
