package todohandoff

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/entityref"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestTwoLayerStageHandoff(t *testing.T) {
	clusterRef, err := entityref.NewInternalKey(
		"cluster_prod",
		entityref.KindCluster(),
		"501410382",
		entityref.WithDisplayName("Production Cluster"),
		entityref.WithDisplayURL("https://ops.example.com/clusters/501410382"),
		entityref.WithProvenance(entityref.SourceConnector(), "ops/prod"),
	)
	if err != nil {
		t.Fatal(err)
	}
	rawInternalTask, err := entityref.NewInternalKey(
		"task_internal",
		entityref.KindTask(),
		"918273645",
		entityref.WithProvenance(entityref.SourceTool(), "queue"),
	)
	if err != nil {
		t.Fatal(err)
	}
	prRef, err := entityref.NewHumanReference(
		"pr_release",
		entityref.KindPR(),
		"#409",
		entityref.WithDisplayName("Stabilize worker drain"),
		entityref.WithDisplayURL("https://git.example.com/org/repo/pull/409"),
		entityref.WithProvenance(entityref.SourceTool(), "repo"),
	)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("strips runtime wrappers and reasoning tags and formats human vs machine views cleanly", func(t *testing.T) {
		rawSummary := handoffStartMarker + "\nold context\n" + handoffEndMarker +
			"\n<system-reminder>internal note</system-reminder>\n" +
			"<think>private scratchpad 501410382</think>\n" +
			"<thinking>draft reasoning</thinking>\n" +
			"<reasoning>check queue 918273645</reasoning>\n" +
			"<analysis>hidden analysis</analysis>\n" +
			"Production Cluster finished draining cleanly after PR #409 merged."
		payload, err := BuildStageHandoffPayload(rawSummary, []entityref.Ref{clusterRef, rawInternalTask, prRef})
		if err != nil {
			t.Fatalf("BuildStageHandoffPayload: %v", err)
		}
		if payload.HumanSummary() != "Production Cluster finished draining cleanly after PR #409 merged." {
			t.Fatalf("unexpected cleaned summary: %q", payload.HumanSummary())
		}
		if leaked := payload.ValidateNoInternalKeyLeak(); len(leaked) != 0 {
			t.Fatalf("unexpected internal key leak: %+v", leaked)
		}

		humanText := FormatTwoLayerHandoff(payload, true)
		if !strings.Contains(humanText, "- [Production Cluster](https://ops.example.com/clusters/501410382)") ||
			!strings.Contains(humanText, "- [Stabilize worker drain](https://git.example.com/org/repo/pull/409)") {
			t.Fatalf("human handoff missing display-first references:\n%s", humanText)
		}
		if strings.Contains(humanText, "918273645") {
			t.Fatalf("human handoff leaked raw unnamed internal task key:\n%s", humanText)
		}

		machineText := FormatTwoLayerHandoff(payload, false)
		if !strings.Contains(machineText, "Entity Refs (JSON):") ||
			!strings.Contains(machineText, `"id": "501410382"`) ||
			!strings.Contains(machineText, `"id": "918273645"`) ||
			!strings.Contains(machineText, `"id": "#409"`) {
			t.Fatalf("machine handoff missing structured refs:\n%s", machineText)
		}

		// Verify wire round-trip of the stage handoff payload.
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		var decoded entityref.HandoffPayload
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		if FormatTwoLayerHandoff(decoded, true) != humanText {
			t.Fatalf("human format changed after JSON round-trip")
		}
	})

	t.Run("unnamed-only refs remain transparent in human handoff", func(t *testing.T) {
		payload, err := BuildStageHandoffPayload("Queued background verification.", []entityref.Ref{rawInternalTask})
		if err != nil {
			t.Fatal(err)
		}
		humanText := FormatTwoLayerHandoff(payload, true)
		if !strings.Contains(humanText, "- unnamed task, id 918273645") {
			t.Fatalf("expected transparent unnamed fallback:\n%s", humanText)
		}
	})

	t.Run("detects internal key leak and rejects empty summary after cleaning", func(t *testing.T) {
		payload, err := BuildStageHandoffPayload("集群501410382已重启完成。", []entityref.Ref{clusterRef})
		if err != nil {
			t.Fatal(err)
		}
		leaked := payload.ValidateNoInternalKeyLeak()
		if len(leaked) != 1 || leaked[0].Ref() != "cluster_prod" {
			t.Fatalf("expected cluster_prod leak, got %+v", leaked)
		}

		if _, err := BuildStageHandoffPayload("<system-reminder>only hidden</system-reminder>", []entityref.Ref{clusterRef}); err == nil {
			t.Fatal("expected error when cleaned summary is empty")
		}
		if _, err := BuildStageHandoffPayload("<think>only internal reasoning</think>", []entityref.Ref{clusterRef}); err == nil {
			t.Fatal("expected error when summary only had reasoning tags")
		}
	})

	t.Run("ProjectReportForHuman hides raw machine evidence while ProjectReportForMachine preserves it", func(t *testing.T) {
		evidence := []string{
			"ran kubectl drain --cluster-id=501410382",
			"queue job_id=918273645 exit=0",
		}
		human, leaks := ProjectReportForHuman(
			"<think>internal 501410382</think>\nProduction Cluster finished draining cleanly.",
			evidence,
			[]entityref.Ref{clusterRef, rawInternalTask},
		)
		if leaks != 0 {
			t.Fatalf("expected 0 internal key leaks, got %d", leaks)
		}
		if !strings.Contains(human, "Production Cluster finished draining cleanly.") ||
			!strings.Contains(human, "[Production Cluster](https://ops.example.com/clusters/501410382)") {
			t.Fatalf("human projection missing display-first summary/link:\n%s", human)
		}
		for _, rawMachine := range []string{"kubectl drain", "918273645", "job_id="} {
			if strings.Contains(human, rawMachine) {
				t.Fatalf("human projection leaked raw machine evidence/key %q:\n%s", rawMachine, human)
			}
		}

		machine := ProjectReportForMachine(
			"Production Cluster finished draining cleanly.",
			evidence,
			[]entityref.Ref{clusterRef, rawInternalTask},
		)
		for _, want := range []string{"Entity Refs (JSON):", `"id": "501410382"`, `"id": "918273645"`, "Evidence:", "kubectl drain"} {
			if !strings.Contains(machine, want) {
				t.Fatalf("machine projection missing %q:\n%s", want, machine)
			}
		}

		// Internal key leaked into summary is anonymously counted.
		_, dirtyLeaks := ProjectReportForHuman("Cluster 501410382 finished draining.", evidence, []entityref.Ref{clusterRef})
		if dirtyLeaks != 1 {
			t.Fatalf("expected leakCount=1 for raw internal key in summary, got %d", dirtyLeaks)
		}

		// ProjectBriefTextForHuman decodes JSON HandoffPayload, strips reasoning tags, and preserves plain text.
		p, err := BuildStageHandoffPayload("Cluster 501410382 drained.", []entityref.Ref{clusterRef, rawInternalTask})
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		projJSON, jsonLeaks := ProjectBriefTextForHuman(string(encoded))
		if jsonLeaks != 1 || strings.Contains(projJSON, "918273645") || !strings.Contains(projJSON, "[Production Cluster]") {
			t.Fatalf("ProjectBriefTextForHuman(JSON) = (%q, %d)", projJSON, jsonLeaks)
		}
		plain := "Shipped v2 release cleanly."
		gotPlain, plainLeaks := ProjectBriefTextForHuman(plain)
		if gotPlain != plain || plainLeaks != 0 {
			t.Fatalf("ProjectBriefTextForHuman(plain) mutated plain summary: (%q, %d)", gotPlain, plainLeaks)
		}

		// ProjectBriefWordsForHuman keeps owner prose containing literal <analysis>/<think> intact,
		// while still projecting JSON HandoffPayload or handoffStartMarker into a single line.
		ownerProse := "Please check how the parser handles <analysis> tags in XML."
		gotWords, wordsLeaks := ProjectBriefWordsForHuman(ownerProse)
		if gotWords != ownerProse || wordsLeaks != 0 {
			t.Fatalf("ProjectBriefWordsForHuman mutated owner prose: (%q, %d)", gotWords, wordsLeaks)
		}
		wordsJSON, wordsJSONLeaks := ProjectBriefWordsForHuman(string(encoded))
		if wordsJSONLeaks != 1 || strings.Contains(wordsJSON, "\n") || strings.Contains(wordsJSON, "918273645") ||
			!strings.Contains(wordsJSON, "[Production Cluster](https://ops.example.com/clusters/501410382)") {
			t.Fatalf("ProjectBriefWordsForHuman(JSON) = (%q, %d)", wordsJSON, wordsJSONLeaks)
		}

		// ProjectBriefLineForHuman renders JSON HandoffPayload and reasoning-wrapped status on a single line.
		lineJSON, lineLeaks := ProjectBriefLineForHuman(string(encoded))
		if lineLeaks != 1 || strings.Contains(lineJSON, "\n") || strings.Contains(lineJSON, "Links / References:") ||
			strings.Contains(lineJSON, "918273645") ||
			!strings.Contains(lineJSON, "[Production Cluster](https://ops.example.com/clusters/501410382)") {
			t.Fatalf("ProjectBriefLineForHuman(JSON) = (%q, %d)", lineJSON, lineLeaks)
		}
		lineWrapped, lineWrapLeaks := ProjectBriefLineForHuman("<think>scratch</think>\nDrain finished cleanly.")
		if lineWrapLeaks != 0 || lineWrapped != "Drain finished cleanly." || strings.Contains(lineWrapped, "\n") {
			t.Fatalf("ProjectBriefLineForHuman(wrapped) = (%q, %d)", lineWrapped, lineWrapLeaks)
		}
	})
}

func TestPersonalTodoRefPreservesExactIdentity(t *testing.T) {
	const id = "Imported:List/Item-A"
	scope := NewDelegationScope(db.PersonalTodoLinkKind, id, "v1:current")
	if ref, err := scope.PersonalTodoRef(id, "v1:current"); err != nil || ref != id {
		t.Fatalf("reference = %q, %v", ref, err)
	}
	for _, invalid := range []modapi.PersonalTodoID{"", " " + id, id + " ", "list\nitem"} {
		if ref, err := scope.PersonalTodoRef(invalid, "v1:current"); !errors.Is(err, modapi.ErrPersonalTodoInvalid) || ref != "" {
			t.Errorf("accepted noncanonical ID %q: %q, %v", invalid, ref, err)
		}
	}
}
