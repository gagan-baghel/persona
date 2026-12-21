package integration_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxread"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
)

// realGraphItem builds a fully populated InboxItem whose reference fields all point
// at distinct backing storage. It exercises the reflection kernel against the real
// root type graph (the subpackage test imports the root only from its external test
// package, so the production direction stays root -> inboxread).
func realGraphItem() assistant.InboxItem {
	at := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	return assistant.InboxItem{
		ID:           "item-1",
		Source:       "lark",
		Title:        "Title",
		Meta:         json.RawMessage(`{"n":1}`),
		ExternalPath: []assistantwire.ExternalRef{{}},
		MergedFrom:   []assistant.InboxMergeRef{{ID: "m1"}},
		Follow:       &assistant.InboxFollow{Who: "w", Next: "n", CheckAt: &at},
		Agent: &assistant.InboxAgent{
			State:          assistant.AgentDrafted,
			Lost:           []string{"sid"},
			StartedAt:      &at,
			SpawnedTodoIDs: []string{"todo-1"},
		},
		OwnerResponse:       &connectorwire.OwnerResponse{Kind: "reply", Position: "p"},
		ReplyContentSources: []string{"src-1"},
		Translations:        map[string]*assistant.InboxTranslation{"en": {Subject: "s", Text: "body"}},
		Chain:               []assistant.InboxChainEntry{{Kind: "received", Link: &assistant.InboxChainLink{SessionID: "s1"}}},
		SuggestionAttempts:  []*assistant.InboxSuggestionAttempt{{Mentions: []assistant.InboxMention{{Name: "m"}}, Proposal: &assistant.InboxSuggestion{Text: "z", Mentions: []assistant.InboxMention{{Name: "x"}}}}},
		ReplyPolicy:         &assistant.InboxReplyPolicySnapshot{Category: "c"},
	}
}

func TestCloneRealItemGraphIsIndependent(t *testing.T) {
	src := realGraphItem()
	cp := inboxread.Clone(src)

	cp.Meta[0] = '['
	if string(src.Meta) != `{"n":1}` {
		t.Fatalf("Meta shared: %s", src.Meta)
	}
	cp.Agent.Lost[0] = "changed"
	if src.Agent.Lost[0] != "sid" {
		t.Fatal("Agent.Lost shared")
	}
	cp.Agent.SpawnedTodoIDs[0] = "changed"
	if src.Agent.SpawnedTodoIDs[0] != "todo-1" {
		t.Fatal("Agent.SpawnedTodoIDs shared")
	}
	cp.Agent.StartedAt = nil
	if src.Agent.StartedAt == nil {
		t.Fatal("Agent.StartedAt pointer shared")
	}
	cp.OwnerResponse.Position = "changed"
	if src.OwnerResponse.Position != "p" {
		t.Fatal("OwnerResponse shared")
	}
	cp.ReplyContentSources[0] = "changed"
	if src.ReplyContentSources[0] != "src-1" {
		t.Fatal("ReplyContentSources shared")
	}
	cp.Translations["en"].Subject = "changed"
	if src.Translations["en"].Subject != "s" {
		t.Fatal("Translations shared")
	}
	cp.Chain[0].Link.SessionID = "changed"
	if src.Chain[0].Link.SessionID != "s1" {
		t.Fatal("Chain link shared")
	}
	cp.SuggestionAttempts[0].Proposal.Mentions[0].Name = "changed"
	if src.SuggestionAttempts[0].Proposal.Mentions[0].Name != "x" {
		t.Fatal("nested suggestion mentions shared")
	}
	cp.MergedFrom[0].ID = "changed"
	if src.MergedFrom[0].ID != "m1" {
		t.Fatal("MergedFrom shared")
	}
	cp.ExternalPath[0] = assistantwire.ExternalRef{}
	cp.Follow.CheckAt = nil
	if src.Follow.CheckAt.IsZero() {
		t.Fatal("Follow.CheckAt shared")
	}
}

func TestCloneRealItemGraphConcurrent(t *testing.T) {
	src := realGraphItem()
	const goroutines = 16
	const iterations = 200
	done := make(chan struct{}, goroutines)
	for g := 0; g < goroutines; g++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for i := 0; i < iterations; i++ {
				cp := inboxread.Clone(src)
				cp.Chain[0].Link.SessionID = "write"
				cp.Translations["en"].Subject = "write"
				cp.SuggestionAttempts[0].Proposal.Text = "write"
				_ = cp.ID
			}
		}()
	}
	for g := 0; g < goroutines; g++ {
		<-done
	}
	// The source must be untouched after all concurrent clones and mutations.
	if src.Chain[0].Link.SessionID != "s1" ||
		src.Translations["en"].Subject != "s" || src.SuggestionAttempts[0].Proposal.Text != "z" {
		t.Fatal("concurrent clones mutated the source")
	}
}
