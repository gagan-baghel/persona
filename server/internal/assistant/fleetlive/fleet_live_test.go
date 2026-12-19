package fleetlive

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The Live Activity's content as the manager works it out (fleet_live.go), moved from the hub's tests.

func TestBuildFleet(t *testing.T) {
	t0 := time.Date(2026, 10, 29, 10, 0, 0, 0, time.UTC)
	agent := func(id, state string, mod func(*proto.Session)) Input {
		s := proto.Session{MachineID: "m", SessionID: id, Title: "agent " + id, State: state, UpdatedAt: t0, SpaceName: "web", SlotName: "2", SlotIndex: 2}
		if mod != nil {
			mod(&s)
		}
		return Input{Machine: "box", Session: &s}
	}
	agents := []Input{
		agent("w1", proto.StateWorking, nil),
		agent("w2", proto.StateWorking, nil),
		agent("p", proto.StateNeedsYou, nil),
		agent("u", proto.StateUnread, func(s *proto.Session) { s.LastText = "All tests pass.\nDetails…" }),
		agent("idle", proto.StateIdle, nil),
		agent("off", proto.StateOffline, nil),
		agent("loop", proto.StateUnread, func(s *proto.Session) { s.Loop = &proto.LoopInfo{Kind: "wakeup"} }),
		agent("asst", proto.StateWorking, func(s *proto.Session) { s.Assistant = true }),
	}
	agents[0].TurnStart = t0.Add(-5 * time.Minute) // w1 runs longer
	agents[1].TurnStart = t0.Add(-1 * time.Minute)
	muted := agent("muted", proto.StateWorking, nil)
	muted.Muted = true
	agents = append(agents, muted)
	occurrence := t0.Add(123456789 * time.Nanosecond)
	ixs := []proto.Interaction{{ID: "ix1", MachineID: "m", SessionID: "p", Kind: proto.IxPermission, Summary: "Bash: go test ./...", CreatedAt: occurrence}}

	st := buildFleet(agents, ixs)
	if st.Phase != "needsYou" || st.NeedsYou != 1 || st.Working != 2 || st.Unread != 1 {
		t.Fatalf("counts %+v", st)
	}
	if len(st.Items) != fleetMaxItems {
		t.Fatalf("items %d", len(st.Items))
	}
	first := st.Items[0]
	if first.ID != "m/p" || first.Kind != proto.IxPermission || first.Interaction != "ix1" || first.Detail != "Bash: go test ./..." {
		t.Fatalf("first %+v", first)
	}
	if first.Place != "box · web" { // slot "2" is just the index: not repeated
		t.Fatalf("place %q", first.Place)
	}
	raw, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if json.Unmarshal(raw, &wire) != nil || wire["interactionCreatedAt"] != occurrence.Format(time.RFC3339Nano) {
		t.Fatalf("Live Activity occurrence = %v, want %s (item %s)", wire["interactionCreatedAt"], occurrence.Format(time.RFC3339Nano), raw)
	}
	if st.Items[1].ID != "m/w1" || st.Items[2].ID != "m/w2" {
		t.Fatalf("working order %+v", st.Items)
	}
	if st.WorkingSince != float64(t0.Add(-5*time.Minute).Unix()) {
		t.Fatalf("working since %v", st.WorkingSince)
	}

	// Without the request and the workers: only the finished one, its first line.
	st = buildFleet([]Input{agents[3], agents[4]}, nil)
	if st.Phase != "done" || len(st.Items) != 1 || st.Items[0].Detail != "All tests pass." {
		t.Fatalf("done %+v", st)
	}
	if st := buildFleet([]Input{agents[4], agents[5], agents[6], agents[7], muted}, nil); st.Phase != "" || len(st.Items) != 0 {
		t.Fatalf("should be empty: %+v", st)
	}
	// A blocked agent with no interaction yet counts as a terminal prompt.
	st = buildFleet([]Input{agent("b", proto.StateNeedsYou, nil)}, nil)
	if st.Phase != "needsYou" || st.Items[0].Kind != proto.IxScreen {
		t.Fatalf("screen %+v", st)
	}
	// An interaction on a muted agent is left out.
	if st := buildFleet([]Input{muted}, []proto.Interaction{{ID: "x", MachineID: "m", SessionID: "muted", Kind: proto.IxPlan}}); st.Phase != "" {
		t.Fatalf("muted interaction %+v", st)
	}
}

func TestRound2(t *testing.T) {
	for in, want := range map[int64]int64{7: 7, 99: 99, 987: 990, 12345: 12000, 41614712: 42000000} {
		if got := round2(in); got != want {
			t.Errorf("round2(%d) = %d, want %d", in, got, want)
		}
	}
}

// The island's load is rounded to the tenth of a core the apps print (#12519): 1.46 per core is 150 ("1.5", as the
// card shows it), not 145.
func TestLoadPercent(t *testing.T) {
	for in, want := range map[float64]int{0: 0, 0.04: 0, 0.06: 10, 1.44: 140, 1.46: 150, 2.01: 200, 6.53: 650} {
		if got := loadPercent(in); got != want {
			t.Errorf("loadPercent(%v) = %d, want %d", in, got, want)
		}
	}
}

// A working item whose turn ended for its background work says so, and what runs (#2935).
func TestBuildFleetBackground(t *testing.T) {
	run := proto.Workflow{TaskID: "w1", Name: "parity-audit", Running: true, Status: proto.WorkflowRunning, Phase: "Verify",
		AgentsStarted: 185, AgentsDone: 169}
	agents := []Input{
		{Machine: "box", Session: &proto.Session{MachineID: "m", SessionID: "wf", State: proto.StateWorking, BackgroundWorking: true,
			Workflows: []proto.Workflow{run}}},
		{Machine: "box", Session: &proto.Session{MachineID: "m", SessionID: "sh", State: proto.StateWorking, BackgroundWorking: true,
			Background: []proto.BackgroundTask{{ID: "b1", Kind: "shell"}, {ID: "b2", Kind: "monitor"}}}},
		{Machine: "box", Session: &proto.Session{MachineID: "m", SessionID: "busy", State: proto.StateWorking}},
	}
	st := buildFleetIn("zh-Hans", agents, nil)
	got := map[string]assistantwire.FleetItem{}
	for _, it := range st.Items {
		got[string(it.ID)] = it
	}
	if it := got["m/wf"]; !it.Background || it.Detail != "parity-audit · Verify · 169/185" {
		t.Errorf("workflow: %+v", it)
	}
	// The bar under it (#3437): the same counts as the line.
	if p := got["m/wf"].Progress; p == nil || *p != (assistantwire.FleetProgress{Done: 169, Started: 185}) {
		t.Errorf("workflow progress: %+v", p)
	}
	if it := got["m/sh"]; !it.Background || it.Detail != "后台 2 个任务在跑" || it.Progress != nil {
		t.Errorf("background tasks: %+v", it)
	}
	if it := got["m/busy"]; it.Background || it.Detail != "" || it.Progress != nil {
		t.Errorf("a plain working one: %+v", it)
	}
}

// The bar is the workflow the line names (the first running one, Workflows being newest first), counted the way the
// line counts it; none before the workflow started an agent, none for a foreground turn (#3437).
func TestBuildFleetBackgroundProgress(t *testing.T) {
	newer := proto.Workflow{TaskID: "w2", Name: "review", Running: true, Phase: "Verify", AgentsStarted: 3, AgentsDone: 1}
	older := proto.Workflow{TaskID: "w1", Name: "parity-audit", Running: true, Phase: "Audit", AgentsStarted: 185, AgentsDone: 169}
	ended := proto.Workflow{TaskID: "w0", Name: "docs-sweep", AgentsStarted: 4, AgentsDone: 4}
	fresh := proto.Workflow{TaskID: "w3", Name: "fresh", Running: true}
	for _, tc := range []struct {
		name       string
		background bool
		runs       []proto.Workflow
		detail     string
		want       *assistantwire.FleetProgress
	}{
		{"the first running one", true, []proto.Workflow{ended, newer, older}, "review · Verify · 1/3", &assistantwire.FleetProgress{Done: 1, Started: 3}},
		{"no agent started yet", true, []proto.Workflow{fresh, older}, "fresh · 0/0", nil},
		{"only ended runs", true, []proto.Workflow{ended}, "后台 0 个任务在跑", nil},
		{"foreground turn", false, []proto.Workflow{older}, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := proto.Session{MachineID: "m", SessionID: "s", State: proto.StateWorking, BackgroundWorking: tc.background, Workflows: tc.runs}
			st := buildFleetIn("zh-Hans", []Input{{Session: &s}}, nil)
			if len(st.Items) != 1 {
				t.Fatalf("items: %+v", st.Items)
			}
			it := st.Items[0]
			if it.Detail != tc.detail {
				t.Errorf("detail = %q, want %q", it.Detail, tc.detail)
			}
			if (it.Progress == nil) != (tc.want == nil) || (it.Progress != nil && *it.Progress != *tc.want) {
				t.Errorf("progress = %+v, want %+v", it.Progress, tc.want)
			}
		})
	}
}

// The bar costs no push (docs/live-activity.md "Push budget"): it is worked out from the counts the detail line already
// prints, so along a workflow's life the content changes exactly as often with it as without it. That holds for a name
// or phase long enough to be clipped too, and for a workflow known only by its summary: clipping cuts them, never the
// counts (#3437 review).
func TestBuildFleetProgressAddsNoChanges(t *testing.T) {
	at := time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)
	long := strings.Repeat("cross-platform-regression-audit-", 2)                     // 64 runes: over the line by itself
	longPhase := "Verify compatibility and integration behaviour across every client" // clipped after a short name
	for _, tc := range []struct{ label, name, summary, phase string }{
		{"short name", "parity-audit", "", "Verify"},
		{"long name", long, "", "Verify"},
		{"long phase", "cross-platform-regression-audit", "", longPhase},
		{"long summary", "", strings.Repeat("Audit every page against the design system, ", 3), "Fix"},
		{"no name", "", "", ""},
	} {
		t.Run(tc.label, func(t *testing.T) {
			step := func(runs ...proto.Workflow) Input {
				return Input{Machine: "box", TurnStart: at, Session: &proto.Session{MachineID: "m", SessionID: "s", State: proto.StateWorking,
					BackgroundWorking: true, UpdatedAt: at, Workflows: runs}}
			}
			wf := func(phase bool, done, started int) proto.Workflow {
				w := proto.Workflow{TaskID: "w1", Name: tc.name, Summary: tc.summary, Running: true, StartedAt: at, AgentsDone: done, AgentsStarted: started}
				if phase {
					w.Phase = proto.WorkflowPhase(tc.phase)
				}
				return w
			}
			other := proto.Workflow{TaskID: "w0", Name: "docs-sweep", Running: true, StartedAt: at.Add(-time.Hour), AgentsDone: 1, AgentsStarted: 2}
			steps := []Input{
				step(wf(false, 0, 0)), step(wf(true, 0, 4)), step(wf(true, 0, 4)), step(wf(true, 1, 4)), step(wf(true, 2, 4)),
				step(wf(true, 2, 9)), step(wf(true, 2, 9), other), step(wf(true, 3, 9), other), step(wf(true, 9, 9), other),
				// The older run moves while the newer one, the one the line names, stands still: neither line nor bar changes.
				step(wf(true, 9, 9), proto.Workflow{TaskID: "w0", Name: "docs-sweep", Running: true, StartedAt: at.Add(-time.Hour), AgentsDone: 2, AgentsStarted: 2}),
			}
			changes := func(withBar bool) int {
				n, last := 0, ""
				for _, in := range steps {
					st := buildFleetIn("en", []Input{in}, nil)
					if !withBar {
						for i := range st.Items {
							st.Items[i].Progress = nil
						}
					}
					b, _ := json.Marshal(st)
					if string(b) != last {
						n, last = n+1, string(b)
					}
				}
				return n
			}
			if with, without := changes(true), changes(false); with != without {
				t.Fatalf("content changes with the bar %d, without %d", with, without)
			}
			// Each line, however clipped, still ends with the counts the bar draws, and stays within the usual length.
			for _, in := range steps {
				it := buildFleetIn("en", []Input{in}, nil).Items[0]
				w := in.Session.Workflows[0]
				if want := fmt.Sprintf(" · %d/%d", w.AgentsDone, w.AgentsStarted); !strings.HasSuffix(it.Detail, want) {
					t.Errorf("detail %q lost its counts %q", it.Detail, want)
				}
				if n := utf8.RuneCountInString(it.Detail); n > fleetDetailMax+1 {
					t.Errorf("detail %q is %d runes", it.Detail, n)
				}
			}
		})
	}
}

// A name too long for the line is what gets clipped: "<name>… · 169/185", as the phone prints it (#3437 review).
func TestBuildFleetBackgroundDetailKeepsCounts(t *testing.T) {
	name := strings.Repeat("n", 55)
	s := proto.Session{MachineID: "m", SessionID: "s", State: proto.StateWorking, BackgroundWorking: true,
		Workflows: []proto.Workflow{{TaskID: "w1", Name: name, Running: true, Phase: "Verify", AgentsDone: 169, AgentsStarted: 185}}}
	it := buildFleetIn("en", []Input{{Session: &s}}, nil).Items[0]
	if want := name[:50] + "… · 169/185"; it.Detail != want {
		t.Errorf("detail = %q, want %q", it.Detail, want)
	}
	if p := it.Progress; p == nil || *p != (assistantwire.FleetProgress{Done: 169, Started: 185}) {
		t.Errorf("progress = %+v", p)
	}
}

// An agent with two cards up is one agent that needs you, as in the Agents list: one item, its oldest card (#3571).
func TestBuildFleetOneItemPerAgent(t *testing.T) {
	t0 := time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)
	agents := []Input{
		{Machine: "box", Session: &proto.Session{MachineID: "m", SessionID: "a", State: proto.StateNeedsYou}},
		{Machine: "box", Session: &proto.Session{MachineID: "m", SessionID: "b", State: proto.StateNeedsYou}},
		{Machine: "box", Session: &proto.Session{MachineID: "m", SessionID: "w", State: proto.StateWorking}},
	}
	ixs := []proto.Interaction{ // oldest first, as pendingInteractions gives them
		{ID: "a1", MachineID: "m", SessionID: "a", Kind: proto.IxPermission, Summary: "first", CreatedAt: t0},
		{ID: "a2", MachineID: "m", SessionID: "a", Kind: proto.IxPermission, Summary: "second", CreatedAt: t0.Add(time.Second)},
		{ID: "b1", MachineID: "m", SessionID: "b", Kind: proto.IxQuestion, CreatedAt: t0.Add(2 * time.Second)},
		{ID: "a3", MachineID: "m", SessionID: "a", Kind: proto.IxPlan, CreatedAt: t0.Add(3 * time.Second)},
	}
	st := buildFleet(agents, ixs)
	if st.NeedsYou != 2 || st.Working != 1 {
		t.Fatalf("counts %+v", st)
	}
	if len(st.Items) != 3 || st.Items[0].ID != "m/a" || st.Items[0].Interaction != "a1" || st.Items[1].ID != "m/b" || st.Items[2].ID != "m/w" {
		t.Fatalf("items %+v", st.Items)
	}
	// An elicitation is left out before the dedup: the agent's next card still stands for it.
	st = buildFleet(agents[:1], []proto.Interaction{
		{ID: "e1", MachineID: "m", SessionID: "a", Kind: proto.IxElicitation, CreatedAt: t0},
		{ID: "a1", MachineID: "m", SessionID: "a", Kind: proto.IxPermission, Summary: "run it", CreatedAt: t0.Add(time.Second)},
	})
	if st.NeedsYou != 1 || len(st.Items) != 1 || st.Items[0].Interaction != "a1" {
		t.Fatalf("after an elicitation %+v", st.Items)
	}
}

func TestBuildFleetWorkflowSince(t *testing.T) {
	at := time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)
	turn := at.Add(-time.Hour)
	earlier, later := at.Add(-20*time.Minute), at.Add(-5*time.Minute)
	runs := []proto.Workflow{
		{Running: false, StartedAt: at.Add(-2 * time.Hour)},
		{Running: true, StartedAt: later, Name: "review", Phase: "Verify", AgentsStarted: 3, AgentsDone: 1},
		{Running: true},
		{Running: true, StartedAt: earlier},
	}
	for _, tc := range []struct {
		name       string
		background bool
		turn       time.Time
		runs       []proto.Workflow
		want       time.Time
	}{
		{"earliest running workflow", true, turn, runs, earlier},
		{"foreground turn", false, turn, runs, turn},
		{"no running workflow", true, turn, runs[:1], turn},
		{"unknown workflow start", true, turn, []proto.Workflow{{Running: true}}, turn},
		{"no workflow", true, turn, nil, turn},
		{"no turn start", true, time.Time{}, runs, earlier},
		{"fallback to updated", true, time.Time{}, nil, at},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := proto.Session{MachineID: "m", SessionID: "s", State: proto.StateWorking, UpdatedAt: at,
				BackgroundWorking: tc.background, Workflows: tc.runs}
			st := buildFleetIn("zh-Hans", []Input{{Session: &s, TurnStart: tc.turn}}, nil)
			if len(st.Items) != 1 {
				t.Fatalf("items: %+v", st.Items)
			}
			if got, want := st.Items[0].Since, unixSeconds(tc.want); got != want || st.WorkingSince != want {
				t.Errorf("since = %v, workingSince = %v, want %v", got, st.WorkingSince, want)
			}
			if tc.name == "earliest running workflow" && st.Items[0].Detail != "review · Verify · 1/3" {
				t.Errorf("detail changed: %q", st.Items[0].Detail)
			}
		})
	}
}

// A card with fields (the password card, a mail account's) is filled in in the app, and a hand-off card is approved on
// the card only: their rows on the Live Activity name no interaction, so the activity draws no Allow / Deny for them
// (FleetActionRow); the rows themselves stay.
func TestBuildFleetOffersNoAllowForACardWithFields(t *testing.T) {
	agents := []Input{{Machine: "box", Session: &proto.Session{MachineID: "m", SessionID: "p", Title: "Persona", State: proto.StateNeedsYou}},
		{Machine: "box", Session: &proto.Session{MachineID: "m", SessionID: "q", Title: "agent q", State: proto.StateNeedsYou}},
		{Machine: "box", Session: &proto.Session{MachineID: "m", SessionID: "r", Title: "agent r", State: proto.StateNeedsYou}}}
	ixs := []proto.Interaction{
		{ID: "ix_pw", MachineID: "m", SessionID: "p", Kind: proto.IxPermission, ToolName: proto.SecretRunTool, Summary: "Run on Mac mini",
			Fields: []proto.Field{{Key: "password", Secret: true}}},
		{ID: "ix_bash", MachineID: "m", SessionID: "q", Kind: proto.IxPermission, Summary: "Bash: go test ./..."},
		{ID: "ix_handoff", MachineID: "m", SessionID: "r", Kind: proto.IxPermission, ToolName: proto.SecretHandoffTool,
			Summary: "Approve on iPhone or the web"},
	}
	st := buildFleet(agents, ixs)
	if len(st.Items) != 3 || st.NeedsYou != 3 {
		t.Fatalf("items %+v", st.Items)
	}
	byID := map[string]assistantwire.FleetItem{}
	for _, it := range st.Items {
		byID[string(it.ID)] = it
	}
	for _, id := range []string{"m/p", "m/r"} {
		it := byID[id]
		if it.Kind != proto.IxPermission || it.Interaction != "" {
			t.Fatalf("%s: %+v, want its row without an interaction", id, it)
		}
		raw, _ := json.Marshal(it)
		if strings.Contains(string(raw), `"interaction"`) {
			t.Fatalf("the row as the activity gets it: %s", raw)
		}
	}
	if b := byID["m/q"]; b.Interaction != "ix_bash" {
		t.Fatalf("an ordinary permission: %+v, want its interaction for Allow / Deny", b)
	}
}

// #12982: Allow / Deny only for a card that says what approving does.
func TestFleetButtonsOnlyForDecidableCards(t *testing.T) {
	now := time.Now()
	agents := []Input{
		{Machine: "M", Session: &proto.Session{MachineID: "m", SessionID: "a", Title: "With summary", State: proto.StateNeedsYou}},
		{Machine: "M", Session: &proto.Session{MachineID: "m", SessionID: "b", Title: "Tool only", State: proto.StateNeedsYou}},
	}
	ixs := []proto.Interaction{
		{ID: "ix_a", MachineID: "m", SessionID: "a", Kind: proto.IxPermission, ToolName: "todo_complete", Summary: "Mark the to-do done", CreatedAt: now},
		{ID: "ix_b", MachineID: "m", SessionID: "b", Kind: proto.IxPermission, ToolName: "Bash", CreatedAt: now.Add(time.Second)},
	}
	st := buildFleet(agents, ixs)
	if st.NeedsYou != 2 || len(st.Items) != 2 {
		t.Fatalf("%+v", st)
	}
	if st.Items[0].Interaction != "ix_a" || st.Items[1].Interaction != "" {
		t.Fatalf("buttons: %+v", st.Items)
	}
}

// The Live Activity counts a folded side session under its parent, the parent once in the state it shows with its
// sides, as the lists do: a side's card stands for the parent, a working side makes it work, an unseen side makes it
// finished unseen. A side whose parent the fleet does not have counts on its own, and a muted side nowhere (#7944).
func TestFleetCountsASideUnderItsParent(t *testing.T) {
	t0 := time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC)
	agent := func(id, state string, mod func(*proto.Session)) Input {
		s := proto.Session{MachineID: "m", SessionID: id, Title: "agent " + id, State: state, UpdatedAt: t0}
		if mod != nil {
			mod(&s)
		}
		return Input{Machine: "box", Session: &s}
	}
	asSide := func(s *proto.Session) { s.SetParentAgentID("parent"); s.SetFold("parent", proto.FoldedAsSide, "", nil) }
	parent := agent("parent", proto.StateIdle, nil)

	// A side that needs you, by its card: the parent's item, the side's card on it.
	ixs := []proto.Interaction{{ID: "ix-side", MachineID: "m", SessionID: "side", Kind: proto.IxPermission, Summary: "npm test", CreatedAt: t0}}
	st := buildFleet([]Input{parent, agent("side", proto.StateNeedsYou, asSide)}, ixs)
	if st.NeedsYou != 1 || st.Working+st.Unread != 0 || len(st.Items) != 1 || st.Items[0].ID != "m/parent" ||
		st.Items[0].Interaction != "ix-side" || st.Items[0].Title != "agent parent" {
		t.Fatalf("a side's card: %+v", st)
	}
	// A card that reached the hub before the side's row says so stands for the parent too.
	if st := buildFleet([]Input{parent, agent("side", proto.StateWorking, asSide)}, ixs); st.NeedsYou != 1 || st.Working != 0 ||
		len(st.Items) != 1 || st.Items[0].ID != "m/parent" {
		t.Fatalf("a side's card before its row: %+v", st)
	}
	// Working, from when the side began.
	working := agent("side", proto.StateWorking, asSide)
	working.TurnStart = t0.Add(-3 * time.Minute)
	if st := buildFleet([]Input{parent, working}, nil); st.Working != 1 || len(st.Items) != 1 || st.Items[0].ID != "m/parent" ||
		st.WorkingSince != float64(t0.Add(-3*time.Minute).Unix()) {
		t.Fatalf("a working side: %+v", st)
	}
	// Finished unseen.
	unseen := agent("side", proto.StateUnread, func(s *proto.Session) { asSide(s); s.UpdatedAt = t0.Add(time.Minute) })
	if st := buildFleet([]Input{parent, unseen}, nil); st.Unread != 1 || st.Working+st.NeedsYou != 0 || st.Items[0].ID != "m/parent" ||
		st.Items[0].Since != float64(t0.Add(time.Minute).Unix()) {
		t.Fatalf("an unseen side: %+v", st)
	}
	// The parent awaiting the user's reply does not show its side working (the list's rule), and its row is not changed.
	awaiting := agent("parent", proto.StateIdle, func(s *proto.Session) { s.AwaitsReply = true })
	if st := buildFleet([]Input{awaiting, working}, nil); st.Working+st.NeedsYou+st.Unread != 0 || awaiting.Session.State != proto.StateIdle {
		t.Fatalf("a parent awaiting a reply: %+v", st)
	}
	// A side's own child that needs you counts for the parent too.
	kid := agent("kid", proto.StateNeedsYou, func(s *proto.Session) {
		s.SourceKind, s.IsSubagent, s.ParentSessionID = proto.SourceRuntime, true, "side"
		s.SetFold("parent", "", "side", nil)
	})
	if st := buildFleet([]Input{parent, agent("side", proto.StateIdle, asSide), kid}, nil); st.NeedsYou != 1 || len(st.Items) != 1 ||
		st.Items[0].ID != "m/parent" {
		t.Fatalf("a side's child: %+v", st)
	}
	// Without its parent (a quiet task's agent) the side counts on its own; muted, nowhere.
	if st := buildFleet([]Input{agent("side", proto.StateWorking, asSide)}, nil); st.Working != 1 || st.Items[0].ID != "m/side" {
		t.Fatalf("a side with no parent in the fleet: %+v", st)
	}
	muted := agent("side", proto.StateNeedsYou, asSide)
	muted.Muted = true
	if st := buildFleet([]Input{parent, muted}, ixs); st.NeedsYou+st.Working+st.Unread != 0 {
		t.Fatalf("a muted side: %+v", st)
	}
	// Nothing folds: the agents and cards are the caller's, as they were.
	plain := []Input{parent, agent("other", proto.StateWorking, nil)}
	if a, x := foldSidesIn(plain, ixs); &a[0] != &plain[0] || &x[0] != &ixs[0] {
		t.Fatal("a fleet without sides was copied")
	}
}
