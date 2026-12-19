package utteranceadapt_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/utterance/utteranceadapt"
	"github.com/nwverse/persona/server/internal/modapi"
)

var at = time.Date(2026, 12, 4, 9, 30, 0, 0, time.UTC)

// A writer's line becomes a pending row once the core takes it, with its evidence as a JSON object; a line missing a
// part, or of a channel or source this version does not know, is refused.
func TestArrivalIsAPendingRow(t *testing.T) {
	in := utteranceadapt.Record{At: at.In(time.FixedZone("CST", 8*3600)), Channel: "persona", Source: "owner_app",
		Machine: "mbp", Session: "a-1", Item: "c-1", TabTitle: "fix-login", Directory: "/work/app", ConversationTitle: "Login",
		Text: "Make the sign-in button obvious.", ID: 9, State: "sorted", Triage: "unsure"}
	got, err := utteranceadapt.Arrival(in, modapi.OwnerUtteranceEvidence{Rule: modapi.OwnerUtteranceRuleOwnerInput, Route: "app",
		Principal: "full_device", ClientMsgID: "c-1"})
	if err != nil {
		t.Fatal(err)
	}
	if !got.At.Equal(at) || got.At.Location() != time.UTC || got.Channel != "persona" || got.Source != "owner_app" ||
		got.Machine != "mbp" || got.Session != "a-1" || got.Item != "c-1" || got.Text != in.Text || got.TabTitle != "fix-login" ||
		got.Directory != "/work/app" || got.ConversationTitle != "Login" || got.State != "pending" || got.ID != 0 || got.Triage != "" {
		t.Fatalf("the row: %+v", got)
	}
	if string(got.Evidence) != `{"rule":"owner_input","route":"app","principal":"full_device","client_msg_id":"c-1"}` {
		t.Fatalf("the evidence: %s", got.Evidence)
	}

	for name, change := range map[string]func(*utteranceadapt.Record){
		"no machine":      func(r *utteranceadapt.Record) { r.Machine = "" },
		"no item":         func(r *utteranceadapt.Record) { r.Item = "" },
		"no time":         func(r *utteranceadapt.Record) { r.At = time.Time{} },
		"blank words":     func(r *utteranceadapt.Record) { r.Text = "  " },
		"too many words":  func(r *utteranceadapt.Record) { r.Text = strings.Repeat("字", 8001) },
		"another channel": func(r *utteranceadapt.Record) { r.Channel = "lark" },
		"another source":  func(r *utteranceadapt.Record) { r.Source = "agent" },
	} {
		r := in
		change(&r)
		if _, err := utteranceadapt.Arrival(r, modapi.OwnerUtteranceEvidence{}); !errors.Is(err, modapi.ErrOwnerUtteranceInvalid) {
			t.Errorf("a line with %s: %v", name, err)
		}
	}
}

// A query names both ends of its window in order, a page size of at most 500 (100 when none), and only sources and
// states this version knows.
func TestQueryChecksItsWindowAndFilters(t *testing.T) {
	q := modapi.OwnerUtteranceQuery{Since: at.Add(-time.Hour), Until: at, Sources: []modapi.OwnerUtteranceSource{"owner_app"},
		States: []modapi.OwnerUtteranceState{"pending"}, After: "1.2"}
	got, err := utteranceadapt.Query(q)
	if err != nil || got.Limit != 100 || !got.Since.Equal(q.Since) || got.After != "1.2" || len(got.Sources) != 1 || len(got.States) != 1 {
		t.Fatalf("the query: %+v, %v", got, err)
	}
	for name, change := range map[string]func(*modapi.OwnerUtteranceQuery){
		"no start":        func(q *modapi.OwnerUtteranceQuery) { q.Since = time.Time{} },
		"no end":          func(q *modapi.OwnerUtteranceQuery) { q.Until = time.Time{} },
		"an empty window": func(q *modapi.OwnerUtteranceQuery) { q.Until = q.Since },
		"a page of 501":   func(q *modapi.OwnerUtteranceQuery) { q.Limit = 501 },
		"another source":  func(q *modapi.OwnerUtteranceQuery) { q.Sources = []modapi.OwnerUtteranceSource{"agent"} },
		"another state":   func(q *modapi.OwnerUtteranceQuery) { q.States = []modapi.OwnerUtteranceState{"done"} },
	} {
		c := q
		change(&c)
		if _, err := utteranceadapt.Query(c); !errors.Is(err, modapi.ErrOwnerUtteranceInvalid) {
			t.Errorf("a query with %s: %v", name, err)
		}
	}
}

// A triage is stored in the table's form (task:<id>, new:<id>, not_task, unsure; not_owner as a state of its own), and
// read back as the port's verdicts, the owner's correction beside it.
func TestTriageRoundTrip(t *testing.T) {
	for _, c := range []struct {
		sort         modapi.OwnerUtteranceSort
		state, store string
	}{
		{modapi.OwnerUtteranceSort{Verdict: "task", Task: "t1"}, "sorted", "task:t1"},
		{modapi.OwnerUtteranceSort{Verdict: "new_task", Task: "t2"}, "sorted", "new:t2"},
		{modapi.OwnerUtteranceSort{Verdict: "not_task"}, "sorted", "not_task"},
		{modapi.OwnerUtteranceSort{Verdict: "unsure"}, "sorted", "unsure"},
		{modapi.OwnerUtteranceSort{Verdict: "not_owner"}, "not_owner", ""},
	} {
		s := c.sort
		s.ID, s.Reason, s.Model, s.PromptVersion = "42", "why", "triage-model", 3
		r, err := utteranceadapt.Triage(s)
		if err != nil || r.ID != 42 || r.State != c.state || r.Triage != c.store || r.Reason != "why" || r.Model != "triage-model" || r.PromptVersion != 3 {
			t.Fatalf("%s stored as %+v, %v", s.Verdict, r, err)
		}
		r.At, r.Channel, r.Source, r.Machine, r.Session, r.Item, r.Text = at, "persona", "owner_app", "mbp", "a-1", "c-1", "x"
		r.Corrected = "new:t9"
		u := utteranceadapt.Utterance(r)
		if u.ID != "42" || u.Verdict != s.Verdict || u.Task != s.Task || u.State != modapi.OwnerUtteranceState(c.state) ||
			u.Correction != "new_task" || u.CorrectionTask != "t9" {
			t.Fatalf("%s read back as %+v", s.Verdict, u)
		}
	}
	for name, s := range map[string]modapi.OwnerUtteranceSort{
		"no id":          {Verdict: "unsure", Reason: "why", Model: "m", PromptVersion: 1},
		"a task without": {ID: "1", Verdict: "task", Reason: "why", Model: "m", PromptVersion: 1},
		"an unknown one": {ID: "1", Verdict: "done", Reason: "why", Model: "m", PromptVersion: 1},
		"no reason":      {ID: "1", Verdict: "unsure", Model: "m", PromptVersion: 1},
		"no model":       {ID: "1", Verdict: "unsure", Reason: "why", PromptVersion: 1},
		"no version":     {ID: "1", Verdict: "unsure", Reason: "why", Model: "m"},
	} {
		if _, err := utteranceadapt.Triage(s); !errors.Is(err, modapi.ErrOwnerUtteranceInvalid) {
			t.Errorf("a triage with %s: %v", name, err)
		}
	}
}

// The evidence reads back typed; a pending row has no verdict.
func TestUtteranceReadsEvidence(t *testing.T) {
	u := utteranceadapt.Utterance(utteranceadapt.Record{ID: 7, At: at, Channel: "persona", Source: "owner_app", State: "pending",
		Evidence: []byte(`{"rule":"chat_search_index","client_msg_id":"c-7","backfill":true}`)})
	if u.Evidence.Rule != modapi.OwnerUtteranceRuleChatSearch || u.Evidence.ClientMsgID != "c-7" || !u.Evidence.Backfill ||
		u.Verdict != "" || u.State != modapi.OwnerUtteranceStatePending {
		t.Fatalf("read back %+v", u)
	}
}
