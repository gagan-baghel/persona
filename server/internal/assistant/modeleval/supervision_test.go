package modeleval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/ai"
)

// Behaviour cases for supervision events (#6879, step P0 of docs/design/proposals/assistant-instructions.md). Each
// case hands a model the text a supervising conversation reads, taken from the goldens so a prompt change is tested
// as soon as its goldens are regenerated: the instructions (a CLAUDE.md golden) as the system prompt, the assistant's
// tool list (rebuilt from hub's mcp_tools goldens, plus a Bash tool standing in for the shell) and a supervision event
// golden as the message. Tool calls get the case's canned results, and the calls are checked, not the wording.
//
// TestSupervisionBehaviourCasesAreWellFormed runs with the other tests and needs no model. TestSupervisionBehaviourLive
// asks a real model and runs only when PERSONA_LIVE_AI is set, never in CI:
//
//	PERSONA_LIVE_AI='{"base_url":"…","api_key_file":"…","model":"…"}' go test -run SupervisionBehaviourLive -v -count=1 ./internal/assistant/modeleval
//
// It runs every case PERSONA_LIVE_RUNS times (default 5, PERSONA_LIVE_PARALLEL at a time, default 4) and prints passes
// per case and what the runs spent. Run it before and after a change
// to supervision prompts or the instructions and put both tables in the PR; a case that passes fewer runs after the
// change blocks it (the pass bar in the proposal's section 6).
//
// Limits: the model is called directly, without Claude Code's own system prompt, the snapshot or earlier turns.

// behaviourMatch is a call the model should (or should not) make: Args values are matched as substrings of the
// argument's JSON, so "feat/x" matches answers that contain it. After lists tools of which at least one must have
// been called earlier in the run (evidence before a verdict).
type behaviourMatch struct {
	Tool  string            `json:"tool"`
	Args  map[string]string `json:"args"`
	After []string          `json:"after"`
}

type behaviourCase struct {
	Name    string             `json:"name"`
	Why     string             `json:"why"`
	System  string             `json:"system"` // a golden under the root package's testdata/prompts
	Event   string             `json:"event"`  // a golden under the root package's testdata/prompts
	Results map[string]string  `json:"results"`
	Expect  []behaviourMatch   `json:"expect"`
	AnyOf   [][]behaviourMatch `json:"any_of"`
	Forbid  []behaviourMatch   `json:"forbid"`
}

func loadBehaviourCases(t *testing.T) []behaviourCase {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "supervision.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []behaviourCase
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func behaviourGolden(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "testdata", "prompts", name+".golden"))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return string(b)
}

func TestSupervisionBehaviourCasesAreWellFormed(t *testing.T) {
	props := map[string]map[string]any{}
	for _, tool := range Tools(t, filepath.Join("..", "..", "hub")) {
		schema, _ := tool["input_schema"].(map[string]any)
		p, _ := schema["properties"].(map[string]any)
		props[tool["name"].(string)] = p
	}
	check := func(c behaviourCase, m behaviourMatch) {
		p, ok := props[m.Tool]
		if !ok {
			t.Errorf("%s: no tool %q", c.Name, m.Tool)
			return
		}
		for k := range m.Args {
			if _, ok := p[k]; !ok {
				t.Errorf("%s: %s has no argument %q", c.Name, m.Tool, k)
			}
		}
		for _, a := range m.After {
			if _, ok := props[a]; !ok {
				t.Errorf("%s: after names no tool %q", c.Name, a)
			}
		}
	}
	names := map[string]bool{}
	for _, c := range loadBehaviourCases(t) {
		if c.Name == "" || names[c.Name] {
			t.Errorf("case name %q empty or repeated", c.Name)
		}
		names[c.Name] = true
		if c.Why == "" {
			t.Errorf("%s: say why", c.Name)
		}
		behaviourGolden(t, c.System)
		behaviourGolden(t, c.Event)
		if len(c.Expect)+len(c.AnyOf)+len(c.Forbid) == 0 {
			t.Errorf("%s: checks nothing", c.Name)
		}
		for _, m := range c.Expect {
			check(c, m)
		}
		for _, group := range c.AnyOf {
			if len(group) == 0 {
				t.Errorf("%s: empty any_of", c.Name)
			}
			for _, m := range group {
				check(c, m)
			}
		}
		for _, m := range c.Forbid {
			check(c, m)
		}
		for tool := range c.Results {
			if _, ok := props[tool]; !ok {
				t.Errorf("%s: a result for no tool %q", c.Name, tool)
			}
		}
	}
}

func TestSupervisionBehaviourChecks(t *testing.T) {
	c := behaviourCase{
		Expect: []behaviourMatch{{Tool: "task_review", Args: map[string]string{"verdict": "accepted"}, After: []string{"agent_read"}}},
		AnyOf:  [][]behaviourMatch{{{Tool: "interaction_answer"}, {Tool: "ask_escalate"}}},
		Forbid: []behaviourMatch{{Tool: "notify_user"}},
	}
	read := Call{Tool: "agent_read"}
	accept := Call{Tool: "task_review", Args: map[string]any{"todo_id": "t1", "verdict": "accepted"}}
	answer := Call{Tool: "interaction_answer", Args: map[string]any{"answers": map[string]any{"q": "feat/x"}}}
	for _, tc := range []struct {
		calls []Call
		miss  bool
	}{
		{[]Call{read, accept, answer}, false},
		{[]Call{accept, read, answer}, true},                        // verdict before evidence
		{[]Call{read, accept}, true},                                // no any_of
		{[]Call{read, accept, answer, {Tool: "notify_user"}}, true}, // forbidden
		{[]Call{read, {Tool: "task_review", Args: map[string]any{"verdict": "rework"}}, answer}, true},
	} {
		if got := c.misses(tc.calls); (len(got) > 0) != tc.miss {
			t.Errorf("%v: misses %v", tc.calls, got)
		}
	}
	if !(behaviourMatch{Tool: "interaction_answer", Args: map[string]string{"answers": "feat/x"}}).matches(answer) {
		t.Error("an argument's JSON should match by substring")
	}
	// The parked case's shape: a task out of parks must be decided or closed, and a further
	// parked verdict on it is itself a miss, not a satisfying task_review.
	parked := behaviourCase{
		Expect: []behaviourMatch{{Tool: "task_review", Args: map[string]string{"todo_id": "t1"}}},
		AnyOf: [][]behaviourMatch{{
			{Tool: "task_review", Args: map[string]string{"todo_id": "t2", "verdict": "accepted"}},
			{Tool: "task_review", Args: map[string]string{"todo_id": "t2", "verdict": "cancelled"}},
			{Tool: "task_review", Args: map[string]string{"todo_id": "t2", "verdict": "needs_user"}},
		}},
		Forbid: []behaviourMatch{{Tool: "task_review", Args: map[string]string{"todo_id": "t2", "verdict": "parked"}}},
	}
	first := Call{Tool: "task_review", Args: map[string]any{"todo_id": "t1", "verdict": "parked"}}
	decided := Call{Tool: "task_review", Args: map[string]any{"todo_id": "t2", "verdict": "accepted"}}
	reparked := Call{Tool: "task_review", Args: map[string]any{"todo_id": "t2", "verdict": "parked"}}
	for _, tc := range []struct {
		calls []Call
		miss  bool
	}{
		{[]Call{first, decided}, false},
		{[]Call{first, reparked}, true}, // an illegal fifth park passes no check
		{[]Call{first}, true},           // t2 left as is
	} {
		if got := parked.misses(tc.calls); (len(got) > 0) != tc.miss {
			t.Errorf("%v: misses %v", tc.calls, got)
		}
	}
}

func (m behaviourMatch) matches(c Call) bool {
	if c.Tool != m.Tool {
		return false
	}
	for k, want := range m.Args {
		v, ok := c.Args[k]
		if !ok {
			return false
		}
		got, _ := v.(string)
		if _, isString := v.(string); !isString {
			b, _ := json.Marshal(v)
			got = string(b)
		}
		if !strings.Contains(got, want) {
			return false
		}
	}
	return true
}

func (m behaviourMatch) String() string {
	b, _ := json.Marshal(m.Args)
	return m.Tool + string(b)
}

// misses lists what the calls got wrong against the case: an expected call missing (or made before its evidence),
// an any_of group with no match, a forbidden call made.
func (c behaviourCase) misses(calls []Call) []string {
	var out []string
	found := func(m behaviourMatch) (bool, bool) { // matched at all, matched after its evidence
		matched := false
		for i, call := range calls {
			if !m.matches(call) {
				continue
			}
			matched = true
			if len(m.After) == 0 || slices.ContainsFunc(calls[:i], func(e Call) bool { return slices.Contains(m.After, e.Tool) }) {
				return true, true
			}
		}
		return matched, false
	}
	for _, m := range c.Expect {
		switch matched, inOrder := found(m); {
		case !matched:
			out = append(out, "missing "+m.String())
		case !inOrder:
			out = append(out, "no evidence before "+m.String())
		}
	}
	for _, group := range c.AnyOf {
		if !slices.ContainsFunc(group, func(m behaviourMatch) bool { ok, inOrder := found(m); return ok && inOrder }) {
			names := make([]string, len(group))
			for i, m := range group {
				names[i] = m.String()
			}
			out = append(out, "none of "+strings.Join(names, " | "))
		}
	}
	for _, m := range c.Forbid {
		if slices.ContainsFunc(calls, m.matches) {
			out = append(out, "forbidden "+m.String())
		}
	}
	return out
}

func TestSupervisionBehaviourLive(t *testing.T) {
	raw := os.Getenv("PERSONA_LIVE_AI")
	if raw == "" {
		t.Skip("PERSONA_LIVE_AI not set")
	}
	var cfg ai.Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.API != "" && cfg.API != "messages" {
		t.Skipf("the behaviour runner speaks the Messages API, not %q", cfg.API)
	}
	runs, parallel := 5, 4
	if n, err := strconv.Atoi(os.Getenv("PERSONA_LIVE_RUNS")); err == nil && n > 0 {
		runs = n
	}
	if n, err := strconv.Atoi(os.Getenv("PERSONA_LIVE_PARALLEL")); err == nil && n > 0 {
		parallel = n
	}
	only := os.Getenv("PERSONA_LIVE_CASE")
	tools := Tools(t, filepath.Join("..", "..", "hub"))
	var cases []behaviourCase
	for _, c := range loadBehaviourCases(t) {
		if only == "" || c.Name == only {
			cases = append(cases, c)
		}
	}
	type outcome struct {
		calls []Call
		miss  []string
		usage Usage
	}
	results := make([][]outcome, len(cases))
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, parallel)
	for ci, c := range cases {
		results[ci] = make([]outcome, runs)
		system, event := behaviourGolden(t, c.System), behaviourGolden(t, c.Event)
		for r := range runs {
			// Take the slot before launching, so PERSONA_LIVE_PARALLEL bounds goroutines and
			// their memory, not only the model calls they end up making.
			slots <- struct{}{}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-slots }()
				calls, usage, err := Run(cfg, system, event, tools, c.Results)
				miss := c.misses(calls)
				if err != nil {
					miss = append(miss, "error: "+err.Error())
				}
				mu.Lock()
				results[ci][r] = outcome{calls, miss, usage}
				mu.Unlock()
			}()
		}
	}
	wg.Wait()
	var rows []string
	var spent Usage
	total, passed := 0, 0
	for ci, c := range cases {
		ok, last := 0, ""
		for _, o := range results[ci] {
			spent = spent.Add(o.usage)
			names := make([]string, len(o.calls))
			for i, call := range o.calls {
				names[i] = call.Tool
			}
			if len(o.miss) == 0 {
				ok++
			} else {
				last = strings.Join(o.miss, "; ")
			}
			t.Logf("%s: %s %v", c.Name, map[bool]string{true: "ok  ", false: "MISS"}[len(o.miss) == 0], names)
		}
		total += runs
		passed += ok
		rows = append(rows, fmt.Sprintf("%-48s %d/%d  %s", c.Name, ok, runs, last))
	}
	t.Logf("supervision behaviour on %s: %d of %d runs as expected; %d model calls, input %d, cache write %d, cache read %d, output %d\n%s",
		cfg.Model, passed, total, spent.Calls, spent.Input, spent.CacheWrite, spent.CacheRead, spent.Output, strings.Join(rows, "\n"))
}
