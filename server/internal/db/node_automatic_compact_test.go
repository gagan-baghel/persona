package db

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

// Exercise the real state.put JSON boundary, SQL storage, and state.load JSON boundary.
// A node-only marshal/unmarshal misses fields dropped by the database adapter.
func TestNodeAutomaticCompactProvenanceSurvivesReload(t *testing.T) {
	d, ctx := open(t), context.Background()
	const records = `[{"after_seq":12,"history":"native-history","boundary":"automatic#0","future":{"keep":true}},{"after_seq":20,"history":"native-history"}]`
	for _, tc := range []struct{ name, incoming, want string }{
		{"recorded", records, records},
		{"older_node_omits_field", "", records},
		{"completed_pending_removed", `[{"after_seq":12,"history":"native-history","boundary":"automatic#0","future":{"keep":true}}]`, `[{"after_seq":12,"history":"native-history","boundary":"automatic#0","future":{"keep":true}}]`},
		{"explicit_empty", `[]`, `[]`},
		{"recorded_again", records, records},
		{"explicit_null_clears", `null`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire := map[string]any{"launcher": "claude", "cwd": "/example/main"}
			if tc.incoming != "" {
				wire["automatic_compacts"] = json.RawMessage(tc.incoming)
			}
			raw, err := json.Marshal(wire)
			if err != nil {
				t.Fatal(err)
			}
			var put NodeSession
			if err = json.Unmarshal(raw, &put); err != nil {
				t.Fatal(err)
			}
			if err = d.PutNodeSession(ctx, "example-machine", "example-main", put); err != nil {
				t.Fatal(err)
			}
			loaded, err := d.NodeSessions(ctx, "example-machine")
			if err != nil {
				t.Fatal(err)
			}
			raw, err = json.Marshal(loaded["example-main"])
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err = json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			var got, want any
			if len(fields["automatic_compacts"]) > 0 {
				if err = json.Unmarshal(fields["automatic_compacts"], &got); err != nil {
					t.Fatal(err)
				}
			}
			if tc.want != "" {
				if err = json.Unmarshal([]byte(tc.want), &want); err != nil {
					t.Fatal(err)
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("reloaded automatic provenance = %s, want %s", fields["automatic_compacts"], tc.want)
			}
		})
	}
}
