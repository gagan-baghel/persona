package inboxcontext

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestDeploymentSkipRetainsIdentityAcrossRetries(t *testing.T) {
	now := time.Now()
	const url = "https://github.com/example/app/pull/42"
	f := assistantwire.DeploymentFailure{
		Batch: "candidate-1", Log: "/tmp/candidate-1.log",
		Skip: &assistantwire.DeploymentSkip{CanonicalURL: url, Head: strings.Repeat("a", 40),
			Reason: assistantwire.DeploymentStackDependency, Blockers: []string{"#41"},
			Files: []string{"main.go"}, ObservedAt: now.Format(time.RFC3339Nano)},
	}
	key, event, err := DeploymentSkip(f, now, "en")
	if err != nil {
		t.Fatal(err)
	}
	if event.URL != url || string(event.HeadOID) != f.Skip.Head || event.Kind != DeploymentSkipKind {
		t.Fatalf("unexpected routing facts: %+v", event)
	}
	for _, evidence := range []string{"#41", "main.go", f.Log, f.Batch} {
		if !strings.Contains(event.Context, evidence) {
			t.Errorf("context lacks %q: %s", evidence, event.Context)
		}
	}
	f.Batch, f.Log = "candidate-2", "/tmp/candidate-2.log"
	again, retry, err := DeploymentSkip(f, now, "en")
	if err != nil || again != key || retry.Last != event.Last || retry.Thread != event.Thread {
		t.Fatalf("retry changed identity: %q %+v %v", again, retry, err)
	}
	f.Skip.Reason = assistantwire.DeploymentCombinedBuild
	different, _, err := DeploymentSkip(f, now, "en")
	if err != nil || different == key {
		t.Fatalf("a different reason reused the identity: %q %v", different, err)
	}
	f.Skip.Head = "bad"
	if _, _, err := DeploymentSkip(f, now, "en"); err == nil {
		t.Fatal("short head accepted")
	}
}

func TestDeploymentWaitMatchesExactHeadAndCurrentPark(t *testing.T) {
	now := time.Now()
	if !DeploymentWaitMatches("pr", "pr", "abcd", "ABCD", now, now) ||
		DeploymentWaitMatches("pr", "older-pr", "abcd", "abcd", now, now) ||
		DeploymentWaitMatches("pr", "pr", "abcd", "bbbb", now, now) ||
		DeploymentWaitMatches("pr", "pr", "abcd", "abcd", now.Add(-time.Second), now) {
		t.Fatal("deployment skip did not match exact current wait")
	}
}
