package prompts

import (
	"os"
	"testing"
)

func TestCollabTurnGolden(t *testing.T) {
	got := RenderCollabTurn(CollabTurn{
		GroupName: "Release room", Topic: "Ship 1.0", SpeakerName: "Verifier", Role: "reviewer",
		RunID: "run_000003", Round: 1, TurnID: "turn_000004",
		Messages: []CollabTurnLine{
			{ID: "msg_000002", Revision: 1, RunID: "run_000003", Sender: "Owner", Text: "@codex implement, then @verifier test"},
			{ID: "msg_000005", Revision: 2, RunID: "run_000003", Sender: "Codex", Text: "Patch ready. @verifier",
				Notes: []CollabTurnNote{{ID: "ann_000006", Kind: "critique", By: "Owner", Text: "Keep the rollback."}}},
		},
		Evidence: []string{"pr#12"},
		Members:  []string{"codex"},
	})
	want, err := os.ReadFile("testdata/collab_turn.golden")
	if os.Getenv("PERSONA_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile("testdata/collab_turn.golden", []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("prompt differs from testdata/collab_turn.golden:\n%s", got)
	}
}

// The chair's summary prompt (#24839), once per owner language the caller passes.
func TestCollabChairSummaryGolden(t *testing.T) {
	for _, c := range []struct{ file, lang string }{
		{"collab_chair_summary.en.golden", "English"},
		{"collab_chair_summary.zh-Hans.golden", "简体中文"},
		{"collab_chair_summary.ja.golden", "日本語"},
	} {
		got := RenderCollabChairSummary(CollabChairSummary{
			GroupName: "Feishu · Release cadence", Topic: "Release cadence", ChairName: "Host",
			RunID: "run_000003", TurnID: "summary_run_000003_2", Agenda: []string{"Pick a cadence"},
			Messages: []CollabTurnLine{
				{ID: "msg_000004", Revision: 1, RunID: "run_000003", Sender: "Claude", Text: "Ship every two weeks."},
				{ID: "msg_000005", Revision: 1, RunID: "run_000003", Sender: "Codex", Text: "Monthly, the QA pass takes a week.",
					Notes: []CollabTurnNote{{ID: "ann_000006", Kind: "objection", By: "Owner", Text: "QA can be parallel."}}},
			},
			Language: c.lang,
		})
		path := "testdata/" + c.file
		if os.Getenv("PERSONA_UPDATE_GOLDEN") == "1" {
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Fatalf("prompt differs from %s:\n%s", path, got)
		}
	}
}
