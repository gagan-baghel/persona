//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/availability"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// A task_review is recorded with who reviewed and what that conversation ran on: the model and effort its node lists
// for it, else what its purpose is set to. A round's event carries the model, the effort and the output count too.
func TestTaskReviewIsRecordedByTheSupervisorsModel(t *testing.T) {
	s, f, todo := newBackgroundService(t)
	setSettings(t, s, func(v *Settings) { v.BackgroundSupervisor, v.BackgroundSupervisorMachineID = "bg1", "server" })
	f.known["bg1"] = true
	f.setSessions("server", proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
		proto.Session{SessionID: "bg1", MachineID: "server", Assistant: true, Status: proto.StatusIdle})
	agentTurn(s, f, proto.StatusWorking, "", 0)
	agentTurn(s, f, proto.StatusDone, "做完了", 0)
	bg := "bg1"
	waitFor(t, "main's supervision message", func() bool { return len(f.noticesTo("conv1")) == 1 })
	reviews := func() []map[string]any {
		var out []map[string]any
		for _, e := range testEvents(s) {
			if e.Kind == availability.TaskReviewedEvent {
				out = append(out, e.Detail)
			}
		}
		return out
	}
	review := func(self, verdict string) {
		t.Helper()
		args := map[string]any{"todo_id": todo.ID, "verdict": verdict, "note": "补测试"}
		if verdict == reviewAccepted {
			args["checks"] = completeReviewChecks(todoNow(s, todo.ID))
		}
		if _, err := runJSON(t, s, self, "task_review", args); err != nil {
			t.Fatal(err)
		}
	}
	tellLegacyBackground(t, s, f, todo.ID, bg)
	review(bg, reviewRework)
	review("conv1", reviewRework)
	review(bg, reviewAccepted)
	got := reviews()
	if len(got) != 3 {
		t.Fatalf("%d reviews recorded: %v", len(got), got)
	}
	for i, want := range []map[string]any{
		{"todo": todo.ID, "verdict": reviewRework, "round": 1, "rework_rounds": 1, "conversation": bg, "role": availability.SupervisorBackground},
		{"todo": todo.ID, "verdict": reviewRework, "round": 2, "rework_rounds": 2, "conversation": "conv1", "role": availability.SupervisorMain},
		{"todo": todo.ID, "verdict": reviewAccepted, "round": 2, "rework_rounds": 2, "conversation": bg, "role": availability.SupervisorBackground},
	} {
		for k, v := range want {
			if got[i][k] != v {
				t.Errorf("review %d: %s = %v, want %v (%v)", i+1, k, got[i][k], v, got[i])
			}
		}
	}
	// A second acceptance of the closed task is no acceptance of its own.
	review("conv1", reviewAccepted)
	if n := len(reviews()); n != 3 {
		t.Fatalf("accepting a closed task was recorded: %d", n)
	}
	stats := availability.SummarizeSupervision(time.Now().Add(-time.Hour), time.Now(), testEvents(s), time.UTC)
	if len(stats.ByModel) != 1 || stats.ByModel[0].Accepted != 1 || stats.ByModel[0].ReworkRounds != 2 || stats.ByModel[0].Settled != 0 || stats.ByModel[0].Reopened != 0 {
		t.Fatalf("read back: %+v", stats)
	}
	// An acceptance that closes nothing is none: only its report closes a concern (made one in memory here: recording
	// one takes the hub's database).
	if _, err := runJSON(t, s, "conv1", "todo_create", map[string]any{"title": "发版会不会拖"}); err != nil {
		t.Fatal(err)
	}
	var concern Todo
	s.todos.mu.Lock()
	for _, c := range s.todos.todos {
		if c.ID != todo.ID {
			c.Kind, c.Origin = db.KindConcern, "conv1"
			concern = copyTodoLocked(c)
		}
	}
	s.todos.mu.Unlock()
	if concern.ID == "" {
		t.Fatal("no concern recorded")
	}
	if _, err := runJSON(t, s, "conv1", "task_review", map[string]any{"todo_id": concern.ID, "verdict": reviewAccepted}); err != nil {
		t.Fatal(err)
	}
	if c := todoNow(s, concern.ID); c.DoneAt != nil {
		t.Fatalf("a review closed a concern: %+v", c)
	}
	if n := len(reviews()); n != 3 {
		t.Fatalf("an acceptance that closed nothing was recorded: %d", n)
	}
}

// What an acceptance took is the rounds since the task was last accepted, not the ledger's running count: a task
// accepted, reopened and accepted again is not charged its earlier rounds twice.
func TestReworkedSinceAccepted(t *testing.T) {
	r := func(verdicts ...string) Supervision {
		var v Supervision
		for _, verdict := range verdicts {
			v.Reviews = append(v.Reviews, TaskReview{Verdict: verdict})
		}
		return v
	}
	for _, c := range []struct {
		v    Supervision
		want int
	}{
		{r(), 0},
		{r(reviewAccepted), 0},
		{r(reviewRework), 1},
		{r(reviewRework, reviewRework, reviewAccepted), 2},
		{r(reviewRework, reviewRework, reviewAccepted, reviewRework, reviewAccepted), 1},
		{r(reviewRework, reviewAccepted, reviewRework), 1},
		{r(reviewRework, reviewNeedsUser, reviewParked, reviewRework, reviewAccepted), 2},
	} {
		if got := c.v.reworkedSinceAccepted(); got != c.want {
			t.Errorf("%v: %d rounds, want %d", c.v.Reviews, got, c.want)
		}
	}
}

// A task leader's agent reviewing its workers is recorded too, by what its node lists it running on.
func TestTaskLeadersReviewIsRecorded(t *testing.T) {
	s, f := newQuietService(t)
	ctx := context.Background()
	startTaskLeader(t, s, f)
	w := planWorker(t, s, f, nil)
	call := func(verdict string) {
		t.Helper()
		args := map[string]any{"todo_id": w.ID, "verdict": verdict, "note": "补测试"}
		if verdict == reviewAccepted {
			args["checks"] = completeReviewChecks(todoNow(s, w.ID))
		}
		raw, _ := json.Marshal(args)
		if res := s.mcpCall(ctx, "box", "s1", "task_review", raw, false); res.IsError {
			t.Fatalf("%s: %+v", verdict, res)
		}
	}
	call(reviewRework)
	call(reviewAccepted)
	call(reviewAccepted) // closed already: no acceptance of its own
	var got []map[string]any
	for _, e := range testEvents(s) {
		if e.Kind == availability.TaskReviewedEvent {
			got = append(got, e.Detail)
		}
	}
	if len(got) != 2 {
		t.Fatalf("%d reviews recorded: %v", len(got), got)
	}
	for i, want := range []map[string]any{
		{"todo": w.ID, "verdict": reviewRework, "rework_rounds": 1, "conversation": "s1", "role": availability.SupervisorTaskLeader},
		{"todo": w.ID, "verdict": reviewAccepted, "rework_rounds": 1, "conversation": "s1", "role": availability.SupervisorTaskLeader},
	} {
		for k, v := range want {
			if got[i][k] != v {
				t.Errorf("review %d: %s = %v, want %v (%v)", i+1, k, got[i][k], v, got[i])
			}
		}
	}
	stats := availability.SummarizeSupervision(time.Now().Add(-time.Hour), time.Now(), testEvents(s), time.UTC)
	if len(stats.ByModel) != 1 || stats.ByModel[0].Accepted != 1 || stats.ByModel[0].ReworkRounds != 1 || len(stats.Days) != 0 {
		t.Fatalf("read back: %+v", stats)
	}
}

// What a reviewer ran on: its node's own word first, the purpose's binding for what the node does not say.
func TestSupervisorRuns(t *testing.T) {
	ft := newFleetTest(t)
	s := ft.s
	ctx := context.Background()
	m, _ := s.fleetMachine("mac")
	ft.f.hello.Assistant.MachineID = "mac"
	reviewer := proto.Session{SessionID: "bg", Agent: "claude", Cwd: m.assistantCwd(), Status: proto.StatusIdle, Model: "listed-model", Effort: "high"}
	reviewer.SetOutputTokens(1234)
	ft.sessions("mac", reviewer)
	waitUntil(t, func() bool { _, ok := s.nodeSession("mac", "bg"); return ok })
	if model, effort := s.availability().SupervisorRuns(ctx, "bg", availability.SupervisorOther); model != "listed-model" || effort != "high" {
		t.Fatalf("as its node lists it: %q %q", model, effort)
	}
	if model, effort := s.availability().SupervisorRuns(ctx, "gone", availability.SupervisorOther); model != "" || effort != "" {
		t.Fatalf("a conversation nothing is known of: %q %q", model, effort)
	}
	d := s.availability().RoundRan("mac", "bg", map[string]any{"source": availability.RoundOwner})
	if d["model"] != "listed-model" || d["effort"] != "high" || d["output_tokens"] != 1234 || d["source"] != availability.RoundOwner {
		t.Fatalf("a round's detail: %v", d)
	}
	if d := s.availability().RoundRan("mac", "gone", map[string]any{"source": availability.RoundOwner}); len(d) != 1 {
		t.Fatalf("a round of a conversation its node does not list: %v", d)
	}
}

// superviseRun is main's task flow plus one legacy background supervisor's work on a fresh manager, with patch saved
// for that background purpose first ("" for none). No background conversation is started for the new task (#5732).
// models are the model, effort and launcher each legacy background message carried, including model_fingerprint.
func superviseRun(t *testing.T, patch string) (run map[string]any, modelList []map[string]any) {
	t.Helper()
	s, f, todo := newSupervisedServiceOn(t, planUpdateStore{&planMemStore{memStore: &memStore{}, plans: map[string]db.TaskPlanRow{}}})
	s.noBackground = false
	f.mu.Lock()
	f.made = 100
	f.mu.Unlock()
	ctx := context.Background()
	if patch != "" {
		if r := modelRequest(s, "PATCH", models.PurposeSupervise, patch); r.Code != 200 {
			t.Fatalf("saving %s: %d %s", patch, r.Code, r.Body.String())
		}
	}
	setSettings(t, s, func(v *Settings) { v.BackgroundSupervisor, v.BackgroundSupervisorMachineID = "bg1", "server" })
	f.known["bg1"] = true
	f.setSessions("server", proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Launcher: "claude", Status: proto.StatusIdle},
		proto.Session{SessionID: "bg1", MachineID: "server", Assistant: true, Launcher: "claude", Status: proto.StatusIdle})
	agentTurn(s, f, proto.StatusWorking, "", 0)
	agentTurn(s, f, proto.StatusDone, "做完了，PR https://github.com/o/r/pull/7 已合并", 0)
	bg := "bg1"
	waitFor(t, "main's supervision message", func() bool { return len(f.noticesTo("conv1")) == 1 })
	// A legacy background conversation may still finish work assigned to it; no new one is started (#5732).
	tellLegacyBackground(t, s, f, todo.ID, bg)
	// The relay id is made from the message and its time, each run's own (relay_once.go): the once_id below and, since
	// #15564, the message-source block of the text carry it.
	relayID := regexp.MustCompile(`relay-[0-9a-f]+`)
	// A turn on the purpose's own model names that model in its source and in that block too (#40377): the model's, not the words'.
	turnModel := regexp.MustCompile(`,\\?"turn_model\\?":\\?"another-model\\?"|\\?"turn_model\\?":\\?"another-model\\?",`)
	plain := func(v string) string {
		v = strings.ReplaceAll(strings.ReplaceAll(turnModel.ReplaceAllString(v, ""), todo.ID, "<todo>"), bg, "<bg>")
		return relayID.ReplaceAllString(v, "<relay id>")
	}
	run = map[string]any{}
	review := func(verdict, note string) {
		t.Helper()
		args := map[string]any{"todo_id": todo.ID, "verdict": verdict, "note": note}
		if verdict == reviewAccepted {
			args["checks"] = completeReviewChecks(todoNow(s, todo.ID))
		}
		res, err := runJSON(t, s, bg, "task_review", args)
		if err != nil {
			t.Fatal(err)
		}
		run["review "+verdict] = plain(res)
	}
	review(reviewRework, "补测试")
	review(reviewAccepted, "已合并，测试补了")
	settleService(t, s)

	f.mu.Lock()
	var sent []map[string]any
	for _, a := range f.sends {
		if id, _ := a["session_id"].(string); id == bg { // messages to the legacy background supervisor
			sent = append(sent, maps.Clone(a))
		}
	}
	f.mu.Unlock()
	for i, a := range sent {
		m := map[string]any{"turn_model": a["message_source"].(map[string]any)["turn_model"]}
		for _, k := range []string{"model", "effort", "launcher", "model_fingerprint"} {
			if v, ok := a[k]; ok {
				m[k] = v
				delete(a, k)
			}
		}
		modelList = append(modelList, m)
		raw, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		run["sent "+string(rune('a'+i))] = plain(string(raw))
	}
	run["to the agent"] = sentToAgent(f)
	var mainNotices []string
	for _, n := range f.noticesTo("conv1") {
		mainNotices = append(mainNotices, plain(n))
	}
	run["to the main conversation"] = mainNotices
	cfg := s.settings(ctx)
	run["routing"] = []any{s.ownSupervisor(cfg) == bg, s.isLeader(ctx, bg), slices.Contains(cfg.Leaders, bg), s.supervising(bg)}
	done := todoNow(s, todo.ID)
	run["task"] = []any{done.DoneAt != nil, done.Origin, done.Supervision.Supervisor, done.Supervision.State, done.Supervision.Round, len(done.Supervision.Reviews)}
	items, _, err := s.feed(ctx, "conv1", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var feed []string
	for _, it := range items {
		var body reviewFeedBody
		if it.Kind == feedReview && json.Unmarshal(it.Body, &body) == nil {
			feed = append(feed, body.Verdict+" by "+body.By+": "+body.Note)
		}
	}
	run["feed"] = feed
	var reviewed []string
	for _, e := range testEvents(s) {
		if e.Kind == availability.TaskReviewedEvent {
			reviewed = append(reviewed, e.Detail["verdict"].(string)+" by "+e.Detail["role"].(string))
		}
	}
	run["events"] = reviewed
	return run, modelList
}

// PRINCIPLES 5: giving the background supervisor another model changes the model it runs on and nothing else: it is
// started and sent the same words in the same way, routes, reviews and reports the same, and its tasks end the same.
func TestSwitchingTheSuperviseModelChangesOnlyTheModel(t *testing.T) {
	inherit, base := superviseRun(t, "")
	own, picked := superviseRun(t, `{"revision":0,"model":"another-model","effort":"low"}`)
	if len(inherit["sent a"].(string)) == 0 || len(base) == 0 {
		t.Fatalf("the run sent nothing to compare: %v", inherit)
	}
	// The relay id is each run's own and compared as <relay id>: both runs must still carry it in a message-source block.
	for name, run := range map[string]map[string]any{"inherited": inherit, "its own": own} {
		notices, _ := run["to the main conversation"].([]string)
		if !slices.ContainsFunc(notices, func(n string) bool {
			return strings.Contains(n, `<persona-context kind="message-source"`) && strings.Contains(n, `"relay_id":"<relay id>"`)
		}) {
			t.Fatalf("%s: no message-source block with a relay id in the main conversation: %q", name, notices)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(own)) {
		if !reflect.DeepEqual(inherit[k], own[k]) {
			t.Errorf("%s changed with the model:\n inherited: %s\n its own:   %s", k, clip(fmt.Sprint(inherit[k]), 400), clip(fmt.Sprint(own[k]), 400))
		}
	}
	if len(inherit) != len(own) || len(base) != len(picked) {
		t.Fatalf("the runs differ in what they did: %d and %d things, %d and %d sends", len(inherit), len(own), len(base), len(picked))
	}
	for i := range picked {
		if picked[i]["model"] != "another-model" || picked[i]["turn_model"] != "another-model" || picked[i]["effort"] != "low" {
			t.Errorf("send %d ran on %v, not the purpose's own model", i+1, picked[i])
		}
		if base[i]["model"] == "another-model" || base[i]["turn_model"] != nil || base[i]["effort"] == "low" {
			t.Errorf("send %d of the inheriting run ran on %v", i+1, base[i])
		}
		if picked[i]["model_fingerprint"] == base[i]["model_fingerprint"] {
			t.Errorf("send %d: the binding's fingerprint did not move with the model", i+1)
		}
		if picked[i]["launcher"] != base[i]["launcher"] {
			t.Errorf("send %d: the launcher moved with the model: %v, %v", i+1, picked[i], base[i])
		}
	}
}

// Every built-in purpose says what it is for in each language, and the sentence names no model.
func TestModelPurposesDescribeThemselves(t *testing.T) {
	s, _, _ := modelService(t)
	for _, c := range []struct{ lang, supervise string }{
		{"", "跟进并验收"}, {"en", "Follows up and reviews"}, {"ja", "フォローして検収"},
	} {
		for _, p := range models.ModelPurposes {
			h := map[string][]string{}
			if c.lang != "" {
				h["Accept-Language"] = []string{c.lang}
			}
			res, err := serveHTTP(context.Background(), s, assistantwire.HTTPRequest{Method: "GET", Path: "/api/v1/model-config/purposes/" + p.ID, Header: h}, s.lang)
			if err != nil || res.Status != 200 {
				t.Fatalf("%s %q: %d %v", p.ID, c.lang, res.Status, err)
			}
			var out struct {
				Purpose models.ModelPurpose `json:"purpose"`
			}
			if err := json.Unmarshal(res.Body, &out); err != nil {
				t.Fatal(err)
			}
			d := out.Purpose.Description
			if d == "" || strings.HasPrefix(d, "assistant-models.") {
				t.Errorf("%s %q has no description: %q", p.ID, c.lang, d)
			}
			if p.ID == models.PurposeSupervise && !strings.Contains(d, c.supervise) {
				t.Errorf("%q: the background supervisor's: %q", c.lang, d)
			}
			// Claude Code is a launcher, not a model: the In-meeting conversation says it runs only there (#7980).
			lower := strings.ReplaceAll(strings.ToLower(d), "claude code", "")
			for _, name := range []string{"claude", "opus", "sonnet", "haiku", "fable", "gpt"} {
				if strings.Contains(lower, name) {
					t.Errorf("%s %q names a model: %q", p.ID, c.lang, d)
				}
			}
		}
	}
	// The catalog carries it too, and the sentence is wording only: no binding moved.
	r := modelRequest(s, "GET", "", "")
	var out struct {
		Purposes []models.ModelPurpose `json:"purposes"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || len(out.Purposes) != len(models.ModelConfigIDs) {
		t.Fatalf("catalog: %v %s", err, r.Body.String())
	}
	for _, p := range out.Purposes {
		if p.Description == "" || p.Override != (ModelBinding{}) {
			t.Errorf("%s in the catalog: %q %+v", p.ID, p.Description, p.Override)
		}
	}
}
