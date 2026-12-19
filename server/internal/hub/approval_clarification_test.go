package hub

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/prompts"
)

func TestClarificationProofIsBoundAndOneShot(t *testing.T) {
	h := &Hub{}
	question := assistantwire.ClarificationProof{InteractionID: "ix1", MachineID: "mac", SessionID: "s1",
		Text: "  Why this change?\n", ClientMsgID: "question-1"}
	token := h.clarificationProofs.issue("assistant", question)
	if _, ok := h.clarificationProofs.take(token, "another-manager"); ok {
		t.Fatal("another manager consumed the proof")
	}
	// A rejected wrong-manager attempt must not evict the owning manager's valid proof.
	proof, err := h.takeClarificationProof(context.Background(), "assistant", token)
	if err != nil || proof != question {
		t.Fatalf("take proof after wrong-manager attempt = %+v, %v", proof, err)
	}
	if _, err := h.takeClarificationProof(context.Background(), "assistant", token); err == nil {
		t.Fatal("a consumed proof was accepted again")
	}

	// Concurrent wrong-manager probes must never race with or destroy the owning manager's one-shot claim.
	raceToken := h.clarificationProofs.issue("assistant", question)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := h.clarificationProofs.take(raceToken, "another-manager"); ok {
				t.Errorf("wrong manager consumed proof concurrently")
			}
		}()
	}
	wg.Wait()
	if got, ok := h.clarificationProofs.take(raceToken, "assistant"); !ok || got != question {
		t.Fatalf("owning manager take after concurrent wrong-manager probes = (%+v, %v), want (%+v, true)", got, ok, question)
	}

	// Expired entries are evicted on take.
	expToken := h.clarificationProofs.issue("assistant", question)
	h.clarificationProofs.mu.Lock()
	entry := h.clarificationProofs.entries[expToken]
	entry.expires = time.Now().Add(-time.Minute)
	h.clarificationProofs.entries[expToken] = entry
	h.clarificationProofs.mu.Unlock()
	if _, ok := h.clarificationProofs.take(expToken, "assistant"); ok {
		t.Fatal("expired proof was accepted")
	}
	h.clarificationProofs.mu.Lock()
	_, stillPresent := h.clarificationProofs.entries[expToken]
	h.clarificationProofs.mu.Unlock()
	if stillPresent {
		t.Fatal("expired proof was not evicted on take")
	}

	protected := prompts.ProtectUserMessage(question.Text)
	for _, tc := range []struct {
		name string
		ok   bool
		edit func(*assistantwire.ClarificationProof)
	}{
		{name: "exact", ok: true, edit: func(*assistantwire.ClarificationProof) {}},
		{name: "card", edit: func(p *assistantwire.ClarificationProof) { p.InteractionID = "other" }},
		{name: "machine", edit: func(p *assistantwire.ClarificationProof) { p.MachineID = "other" }},
		{name: "session", edit: func(p *assistantwire.ClarificationProof) { p.SessionID = "other" }},
		{name: "client", edit: func(p *assistantwire.ClarificationProof) { p.ClientMsgID = "other" }},
		{name: "text", edit: func(p *assistantwire.ClarificationProof) { p.Text = "different" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := question
			tc.edit(&candidate)
			if got := clarificationProofMatches(candidate, question.InteractionID, question.MachineID, question.SessionID,
				question.ClientMsgID, protected); got != tc.ok {
				t.Errorf("proof match = %v, want %v", got, tc.ok)
			}
		})
	}
}

func TestVerifiedClarificationAttachesOnlyHubSubmission(t *testing.T) {
	ctx := withCaller(context.Background(), "assistant")
	ctx = withVerifiedClarification(ctx, "Why?")
	var call devicewire.NodeCall
	attachNodeCaller(ctx, &call)
	if call.Caller == nil || call.Caller.Kind != "system" || call.Submission == nil ||
		call.Submission.Kind != devicewire.SubmissionApprovalClarification || call.Submission.ID == "" || call.Submission.OriginalText != "Why?" {
		t.Fatalf("verified clarification node call = %+v", call)
	}
}
