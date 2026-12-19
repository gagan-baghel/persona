package proto

import (
	"encoding/json"
	"testing"
)

// The owner source metadata is additive: each flag is written only when set, and a transcript or client that predates
// the fields reads them as false. Nothing else about the source changes.
func TestMessageSourceOwnerFlags(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source MessageSource
		want   string
	}{
		{"neither flag is written", MessageSource{Kind: SourcePatrol, Title: "Morning"},
			`{"kind":"patrol","title":"Morning"}`},
		{"owner-subscribed routine", MessageSource{Kind: SourcePatrol, Title: "Morning", OwnerSubscribed: true},
			`{"kind":"patrol","title":"Morning","owner_subscribed":true}`},
		{"quoted relay", MessageSource{Kind: SourceConversation, ConversationID: "s1", OwnerQuoted: true},
			`{"kind":"conversation","conversation_id":"s1","owner_quoted":true}`},
		{"both flags", MessageSource{Kind: SourceFollowup, OwnerSubscribed: true, OwnerQuoted: true},
			`{"kind":"followup","owner_subscribed":true,"owner_quoted":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(tc.source)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("marshal = %s, want %s", got, tc.want)
			}
			var back MessageSource
			if err := json.Unmarshal(got, &back); err != nil {
				t.Fatal(err)
			}
			if back != tc.source {
				t.Fatalf("round trip = %+v, want %+v", back, tc.source)
			}
		})
	}
}

// A message written before the flags existed carries neither key and still reads as a complete source.
func TestMessageSourceOwnerFlagsBackwardCompatible(t *testing.T) {
	const legacy = `{"kind":"patrol","conversation_id":"conv-1","title":"Morning digest","push":"asked","schedule_run_id":"run-7"}`
	var source MessageSource
	if err := json.Unmarshal([]byte(legacy), &source); err != nil {
		t.Fatal(err)
	}
	if source.OwnerSubscribed || source.OwnerQuoted {
		t.Fatalf("legacy source read flags %v/%v, want both false", source.OwnerSubscribed, source.OwnerQuoted)
	}
	if source.Kind != SourcePatrol || source.Title != "Morning digest" || source.ConversationID != "conv-1" ||
		source.Push != "asked" || source.ScheduleRunID != "run-7" {
		t.Fatalf("legacy source lost fields: %+v", source)
	}
	// Re-encoding a read legacy source reproduces it: the absent flags are not introduced.
	back, err := json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	if string(back) != legacy {
		t.Fatalf("re-encode = %s, want %s", back, legacy)
	}
}
