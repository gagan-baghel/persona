package reportadapt_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress/report/reportadapt"
	"github.com/nwverse/persona/server/internal/modapi"
)

// A write that holds comes back as rows, the stored words for kinds and states, in the model's order.
func TestCheckKeepsAWriteThatHolds(t *testing.T) {
	got, err := reportadapt.Check([]modapi.OwnerUtteranceID{"7", "9"}, modapi.OwnerWordsProgressWrite{
		Task: "todo_login",
		Responses: []modapi.OwnerWordsResponse{
			{Utterance: "9", Summary: "Fixed and pushed.", Kind: modapi.OwnerWordsResponseAnswered},
			{Utterance: " 7 ", Summary: "No reply yet.", Kind: modapi.OwnerWordsResponseNoAnswer},
		},
		Progress:  &modapi.OwnerWordsTaskProgress{Summary: "Waits for CI.", State: modapi.OwnerWordsTaskStuck, On: "CI is red"},
		Decisions: []modapi.OwnerWordsDecision{{Question: "Merge now?", Options: []string{"Merge", "Wait"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := modapi.OwnerWordsProgressWrite{
		Task: "todo_login",
		Responses: []modapi.OwnerWordsResponse{{Utterance: "9", Summary: "Fixed and pushed.", Kind: "answered"},
			{Utterance: "7", Summary: "No reply yet.", Kind: "no_answer"}},
		Progress:  &modapi.OwnerWordsTaskProgress{Summary: "Waits for CI.", State: "stuck", On: "CI is red"},
		Decisions: []modapi.OwnerWordsDecision{{Question: "Merge now?", Options: []string{"Merge", "Wait"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if got, err := reportadapt.Check(nil, modapi.OwnerWordsProgressWrite{Progress: &modapi.OwnerWordsTaskProgress{Summary: "Done.",
		State: modapi.OwnerWordsTaskDoneForReview}}); err != nil || got.Progress.On != "" || got.Responses != nil {
		t.Errorf("progress alone, for a task listed only for its sessions: %+v %v", got, err)
	}
}

// A write that does not hold is refused whole, and the error names every part, where it is in the write.
func TestCheckNamesEveryPartThatDoesNotHold(t *testing.T) {
	for name, tc := range map[string]struct {
		w    modapi.OwnerWordsProgressWrite
		want []string
	}{
		"nothing written": {modapi.OwnerWordsProgressWrite{}, []string{"write: write report.empty"}},
		"a line not listed, twice, not a number": {modapi.OwnerWordsProgressWrite{Responses: []modapi.OwnerWordsResponse{
			{Utterance: "8", Summary: "x", Kind: "answered"}, {Utterance: "7", Summary: "x", Kind: "answered"},
			{Utterance: "7", Summary: "y", Kind: "settled"}}},
			[]string{"responses report.response.not_listed", "responses report.response.line_twice"}},
		"no number": {modapi.OwnerWordsProgressWrite{Responses: []modapi.OwnerWordsResponse{{Utterance: "m7", Summary: "x", Kind: "answered"}}},
			[]string{"responses[0].utterance: line report.line.not_positive"}},
		"a blank summary, an unknown kind": {modapi.OwnerWordsProgressWrite{Responses: []modapi.OwnerWordsResponse{{Utterance: "7", Summary: " ", Kind: "done"}}},
			[]string{"responses[0].summary: summary report.summary.empty", "responses[0].kind: not one of"}},
		"a summary too long": {modapi.OwnerWordsProgressWrite{Responses: []modapi.OwnerWordsResponse{{Utterance: "7", Summary: strings.Repeat("é", 601), Kind: "answered"}}},
			[]string{"responses[0].summary: summary report.summary.too_long"}},
		"stuck on nothing, an unknown state": {modapi.OwnerWordsProgressWrite{Progress: &modapi.OwnerWordsTaskProgress{Summary: "s", State: "stuck"}},
			[]string{"progress: blocker report.progress.stuck_on_nothing"}},
		"an unknown state, a blank blocker": {modapi.OwnerWordsProgressWrite{Progress: &modapi.OwnerWordsTaskProgress{Summary: "s", State: "done", On: " "}},
			[]string{"progress.state: not one of", "progress.on: blocker report.blocker.empty"}},
		"one option, a line break, twice": {modapi.OwnerWordsProgressWrite{Decisions: []modapi.OwnerWordsDecision{
			{Question: "Q?", Options: []string{"A"}}, {Question: "R?", Options: []string{"A\nB", "C"}}, {Question: "S?", Options: []string{"D", "D"}}}},
			[]string{"decisions[0]: options report.decision.too_few_options", "decisions[1].options[0]: option report.option.line_break"}},
		"too many decisions": {modapi.OwnerWordsProgressWrite{Decisions: []modapi.OwnerWordsDecision{
			{Question: "1?", Options: []string{"a", "b"}}, {Question: "2?", Options: []string{"a", "b"}},
			{Question: "3?", Options: []string{"a", "b"}}, {Question: "4?", Options: []string{"a", "b"}}}},
			[]string{"write: decisions report.decisions.too_many"}},
		"five options, one twice": {modapi.OwnerWordsProgressWrite{Decisions: []modapi.OwnerWordsDecision{
			{Question: "Q?", Options: []string{"a", "b", "c", "d", "e"}}, {Question: "R?", Options: []string{"a", "a"}}}},
			[]string{"decisions[0]: options report.decision.too_many_options"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := reportadapt.Check([]modapi.OwnerUtteranceID{"7"}, tc.w)
			if err == nil || !strings.HasPrefix(err.Error(), "the write does not hold: ") || !reflect.DeepEqual(got, modapi.OwnerWordsProgressWrite{}) {
				t.Fatalf("got %+v, %v; want an error and nothing", got, err)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("%v\ndoes not say %q", err, w)
				}
			}
		})
	}
}

// A listing that is no listing refuses every write.
func TestCheckRefusesABrokenListing(t *testing.T) {
	w := modapi.OwnerWordsProgressWrite{Progress: &modapi.OwnerWordsTaskProgress{Summary: "s", State: "working"}}
	for name, listed := range map[string][]modapi.OwnerUtteranceID{"a line twice": {"7", "7"}, "a line that is no id": {"x"}} {
		if _, err := reportadapt.Check(listed, w); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// Every kind and every state comes back as the word it went in as.
func TestEveryKindAndStateKeepsItsWord(t *testing.T) {
	kinds := []modapi.OwnerWordsResponseKind{"waiting_on_you", "working", "answered", "no_answer", "settled"}
	states := []modapi.OwnerWordsTaskState{"working", "waiting_on_you", "done_for_review", "stuck"}
	for i, kind := range kinds {
		w := modapi.OwnerWordsProgressWrite{Responses: []modapi.OwnerWordsResponse{{Utterance: "7", Summary: "s", Kind: kind}}}
		if i < len(states) {
			w.Progress = &modapi.OwnerWordsTaskProgress{Summary: "p", State: states[i], On: "x"}
		}
		got, err := reportadapt.Check([]modapi.OwnerUtteranceID{"7"}, w)
		if err != nil || got.Responses[0].Kind != kind || i < len(states) && got.Progress.State != states[i] {
			t.Errorf("%s: %+v %v", kind, got, err)
		}
	}
}

// A decision that offers one answer twice does not hold.
func TestADecisionOffersEachAnswerOnce(t *testing.T) {
	_, err := reportadapt.Check(nil, modapi.OwnerWordsProgressWrite{Decisions: []modapi.OwnerWordsDecision{{Question: "Q?", Options: []string{"a", "b", "a"}}}})
	if err == nil || !strings.Contains(err.Error(), "decisions[0]: options report.decision.option_twice") {
		t.Fatalf("an option twice: %v", err)
	}
}
