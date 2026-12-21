package briefingadapt

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/entityref"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestBriefingHumanProjectionFiltersMachineEvidenceAndCountsLeaks(t *testing.T) {
	clusterRef, err := entityref.NewInternalKey(
		"cluster_prod",
		entityref.KindCluster(),
		"501410382",
		entityref.WithDisplayName("Production Cluster"),
		entityref.WithDisplayURL("https://ops.example.com/clusters/501410382"),
	)
	if err != nil {
		t.Fatal(err)
	}
	rawTaskRef, err := entityref.NewInternalKey(
		"task_internal",
		entityref.KindTask(),
		"918273645",
	)
	if err != nil {
		t.Fatal(err)
	}

	var logs []string
	h := newFakeHost(t)
	r := newRunner(h)
	r.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}

	// Direct human projection helper keeps raw machine evidence out and logs only anonymous leak counts.
	cleanHuman, cleanLeaks := r.ProjectHandoffForHuman(
		"Production Cluster drain completed.",
		[]string{"raw_cmd --job=918273645"},
		[]entityref.Ref{clusterRef, rawTaskRef},
	)
	if cleanLeaks != 0 || strings.Contains(cleanHuman, "918273645") || !strings.Contains(cleanHuman, "[Production Cluster]") {
		t.Fatalf("clean ProjectHandoffForHuman = (%q, %d)", cleanHuman, cleanLeaks)
	}
	if len(logs) != 0 {
		t.Fatalf("clean handoff should emit no leak log, got %v", logs)
	}

	// ModelText projects JSON-encoded HandoffPayload in BriefTask.Words cleanly without mutating the input snapshot.
	payload, err := entityref.NewHandoff("Cluster 501410382 finished.", []entityref.Ref{clusterRef, rawTaskRef})
	if err != nil {
		t.Fatal(err)
	}
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	snap := &modapi.BriefSnapshot{
		Lang: "en",
		Briefs: []modapi.BriefTask{
			{Goal: "Cluster drain", Words: "Inspect <analysis> tag handling in XML", Now: string(rawPayload)},
			{Goal: "Plain update", Words: "Release notes published.", Now: "Done cleanly."},
		},
	}
	_ = r.ModelText(snap)
	if snap.Briefs[0].Now != string(rawPayload) {
		t.Fatal("ModelText mutated caller BriefSnapshot.Briefs slice")
	}
	gotBriefs := h.prompts.lastBrief.Briefs
	if len(gotBriefs) != 2 {
		t.Fatalf("got %d projected briefs, want 2", len(gotBriefs))
	}
	// Owner words containing literal <analysis> tag text stay untouched.
	if gotBriefs[0].Words != "Inspect <analysis> tag handling in XML" {
		t.Fatalf("owner Words was unexpectedly altered: %q", gotBriefs[0].Words)
	}
	// Single-line Now slot stays single-line (no multiline Links / References block), keeps inline link, omits unnamed raw key.
	if strings.Contains(gotBriefs[0].Now, "\n") ||
		strings.Contains(gotBriefs[0].Now, "Links / References:") ||
		!strings.Contains(gotBriefs[0].Now, "[Production Cluster](https://ops.example.com/clusters/501410382)") ||
		strings.Contains(gotBriefs[0].Now, "918273645") {
		t.Fatalf("projected brief[0].Now must be single-line with inline display ref, got %q", gotBriefs[0].Now)
	}
	if gotBriefs[1].Words != "Release notes published." || gotBriefs[1].Now != "Done cleanly." {
		t.Fatalf("plain brief[1] was unexpectedly altered: %+v", gotBriefs[1])
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "internal_key_leaks=1") {
		t.Fatalf("expected 1 anonymous leak log, got %v", logs)
	}
	for _, forbidden := range []string{"501410382", "918273645", "Cluster"} {
		if strings.Contains(logs[0], forbidden) {
			t.Fatalf("briefing leak log leaked raw prose/ID %q: %s", forbidden, logs[0])
		}
	}
}
