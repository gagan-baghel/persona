package assistantwire

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/wireids"
)

func TestConversationTopicRoutes(t *testing.T) {
	for _, route := range []string{
		"GET /api/v1/assistant/conversations/{id}/topics",
		"POST /api/v1/assistant/conversations/{id}/topics/refresh",
		"POST /api/v1/assistant/conversations/{id}/topics/items",
		"PATCH /api/v1/assistant/conversations/{id}/topics/items/{item_id}",
	} {
		if !slices.Contains(Routes, route) {
			t.Errorf("Routes does not include %q", route)
		}
	}
}

func TestConversationTopicsEventWire(t *testing.T) {
	raw, err := json.Marshal(ConversationTopicsEvent{Conversation: wireids.ConversationID("conversation-a"), Type: ConversationTopicsChanged, Version: 3})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"conversation":"conversation-a","type":"conversation_topics","version":3}`; string(raw) != want {
		t.Fatalf("event = %s, want %s", raw, want)
	}
}

func TestConversationTopicsReadKeepsUnknownDistinctFromZero(t *testing.T) {
	read := ConversationTopicsRead{Capability: ConversationTopicsUnavailable, Labels: ConversationTopicLabels{NeedsAction: "Needs action"}}
	raw, err := json.Marshal(read)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if _, exists := got["counts"]; exists {
		t.Fatal("an unavailable projection must not serialize a zero count")
	}
	if got["capability"] != "unavailable" {
		t.Fatalf("capability = %v", got["capability"])
	}
}

func TestConversationTopicPatchDeletionKeepsBooleanWireShape(t *testing.T) {
	for _, test := range []struct {
		name    string
		raw     string
		encoded string
		deleted ConversationTopicDeletion
	}{
		{name: "omitted", raw: `{"expected_version":1}`, encoded: `{"expected_version":1}`, deleted: ConversationTopicDeletionUnchanged},
		{name: "null", raw: `{"expected_version":1,"deleted":null}`, encoded: `{"expected_version":1}`, deleted: ConversationTopicDeletionUnchanged},
		{name: "restore", raw: `{"expected_version":1,"deleted":false}`, encoded: `{"expected_version":1,"deleted":false}`, deleted: ConversationTopicDeletionRestore},
		{name: "delete", raw: `{"expected_version":1,"deleted":true}`, encoded: `{"expected_version":1,"deleted":true}`, deleted: ConversationTopicDeletionDelete},
	} {
		t.Run(test.name, func(t *testing.T) {
			var in ConversationTopicPatchInput
			if err := json.Unmarshal([]byte(test.raw), &in); err != nil {
				t.Fatal(err)
			}
			if in.Deleted != test.deleted {
				t.Fatalf("deleted = %q, want %q", in.Deleted, test.deleted)
			}
			raw, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) != test.encoded {
				t.Fatalf("patch = %s, want %s", raw, test.encoded)
			}
		})
	}
}

func TestConversationTopicFailureCodesValid(t *testing.T) {
	for _, code := range []ConversationTopicFailure{
		ConversationTopicOrganizationFailed,
		ConversationTopicReadHistoryFailed,
		ConversationTopicModelTruncated,
		ConversationTopicModelError,
		ConversationTopicInvalidSource,
		ConversationTopicReconcileFailed,
		ConversationTopicBoardInvalid,
	} {
		if !code.Valid() {
			t.Errorf("failure code %q reported invalid", code)
		}
	}
	for _, bad := range []ConversationTopicFailure{"", "unknown_failure"} {
		if bad.Valid() {
			t.Errorf("unexpected failure code %q reported valid", bad)
		}
	}
}
