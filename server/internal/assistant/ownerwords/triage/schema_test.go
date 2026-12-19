package triage_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/ownerwordstest"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
)

// schemaBatch is a batch of two lines, one open task, one suggested task, a project and a lane.
var schemaBatch = prompts.OwnerWordsTriageInput{
	Lines:    []prompts.OwnerWordsTriageLine{{ID: "m7"}, {ID: "m9"}},
	Tasks:    []prompts.OwnerWordsTriageTask{{ID: "t1"}, {ID: "t2", Suggested: true}},
	Projects: []string{"web"},
	Lanes:    []prompts.OwnerWordsTriageLane{{ID: "s1"}},
}

// node is a schema read loosely, for the checks.
type node = map[string]any

// The answer's schema says what the prompt's "Answer" section says, so the upstream holds the model to it: every line
// of the batch once under its own id and no other, in the batch's order; each answer one of four outcomes, given in
// its "decision", with exactly its parts; an attach's task only an offered task's id or "new:" and another line of the
// batch (no room for words, the v6 runs' "answer did not hold", nor for the line's own id), a new task's project and
// lane only offered ones or "".
func TestTheAnswerSchemaTakesOnlyWhatTheBatchOffers(t *testing.T) {
	raw := triage.AnswerSchema(schemaBatch)
	var root node
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	defs := root["$defs"].(node)
	resolve := func(n node) node {
		if r, ok := n["$ref"].(string); ok {
			return defs[strings.TrimPrefix(r, "#/$defs/")].(node)
		}
		return n
	}
	lines := root["properties"].(node)["lines"].(node)
	if got := lines["required"]; !reflect.DeepEqual(got, []any{"m7", "m9"}) || len(lines["properties"].(node)) != 2 {
		t.Errorf("lines: %v", lines)
	}
	if strings.Index(string(raw), `"m7":`) > strings.Index(string(raw), `"m9":`) {
		t.Errorf("the lines are not in the batch's order: %s", raw)
	}
	for line, join := range map[string]string{"m7": "new:m9", "m9": "new:m7"} {
		want := map[string]map[string][]any{
			"attach":   {"task": {"t1", "t2", join}},
			"new":      {"title": nil, "project": {"", "web"}, "lane": {"", "s1"}},
			"not_task": {},
			"unsure":   {},
		}
		branches := lines["properties"].(node)[line].(node)["anyOf"].([]any)
		if len(branches) != len(want) {
			t.Fatalf("%s: %d outcomes, want %d", line, len(branches), len(want))
		}
		for _, b := range branches {
			props := resolve(b.(node))["properties"].(node)
			outcome := props["decision"].(node)["enum"].([]any)[0].(string)
			parts, ok := want[outcome]
			if !ok || len(props) != len(parts)+2 || props["reason"].(node)["type"] != "string" {
				t.Errorf("%s, outcome %q: %v", line, outcome, props)
				continue
			}
			for part, enum := range parts {
				var got []any // every value the part may take, its alternatives resolved
				alternatives := []any{props[part]}
				if list, ok := props[part].(node)["anyOf"].([]any); ok {
					alternatives = list
				}
				for _, a := range alternatives {
					values, _ := resolve(a.(node))["enum"].([]any)
					got = append(got, values...)
				}
				if !reflect.DeepEqual(got, enum) {
					t.Errorf("%s, outcome %q, %s: %v, want %v", line, outcome, part, got, enum)
				}
			}
			delete(want, outcome)
		}
	}
	decisionFirst(t, raw, 5) // two lines' attach and the three outcomes every line shares
	strictSubset(t, root, "$")
}

// decisionFirst fails unless each of the want outcomes in raw lists "decision" first and has no part that sorts before
// it: a gateway measured wrote each object's parts in alphabetical order, and a model whose first word must be a part
// of one outcome only (a new task's "lane" before an "outcome") can no longer choose that outcome once it has written
// another's.
func decisionFirst(t *testing.T, raw json.RawMessage, want int) {
	t.Helper()
	if n := strings.Count(string(raw), `"properties":{"decision":`); n != want {
		t.Errorf("%d outcomes list their decision first, want %d: %s", n, want, raw)
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if props, ok := v["properties"].(map[string]any); ok && props["decision"] != nil {
				for key := range props {
					if key < "decision" {
						t.Errorf("part %q sorts before the decision: %v", key, props)
					}
				}
			}
			for _, sub := range v {
				walk(sub)
			}
		case []any:
			for _, sub := range v {
				walk(sub)
			}
		}
	}
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	walk(root)
}

// A batch with no task to offer and one line has nothing to attach to: its answer is new, not a task or not sure.
func TestAnAnswerSchemaWithNothingToAttachTo(t *testing.T) {
	var root node
	if err := json.Unmarshal(triage.AnswerSchema(prompts.OwnerWordsTriageInput{Lines: []prompts.OwnerWordsTriageLine{{ID: "m1"}}}), &root); err != nil {
		t.Fatal(err)
	}
	got := root["properties"].(node)["lines"].(node)["properties"].(node)["m1"].(node)["anyOf"]
	want := []any{node{"$ref": "#/$defs/new"}, node{"$ref": "#/$defs/not_task"}, node{"$ref": "#/$defs/unsure"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("m1 may answer %v, want %v", got, want)
	}
	strictSubset(t, root, "$")
	decisionFirst(t, triage.AnswerSchema(prompts.OwnerWordsTriageInput{Lines: []prompts.OwnerWordsTriageLine{{ID: "m1"}}}), 3)
}

// strictSubset fails on anything in schema that strict structured outputs refuse, which would make the upstream refuse
// the whole schema: an object that leaves a property optional or takes others, a keyword outside the subset the
// triage uses (string lengths and other bounds among them), an empty enum.
func strictSubset(t *testing.T, schema node, at string) {
	t.Helper()
	allowed := []string{"type", "properties", "required", "additionalProperties", "enum", "anyOf", "$ref", "$defs"}
	for k, v := range schema {
		if !slices.Contains(allowed, k) {
			t.Errorf("%s: keyword %q is outside the strict subset", at, k)
		}
		switch k {
		case "properties", "$defs":
			for name, sub := range v.(node) {
				strictSubset(t, sub.(node), at+"."+name)
			}
		case "anyOf":
			for i, sub := range v.([]any) {
				strictSubset(t, sub.(node), fmt.Sprintf("%s.anyOf[%d]", at, i))
			}
		case "enum":
			if len(v.([]any)) == 0 {
				t.Errorf("%s: an empty enum", at)
			}
		}
	}
	if schema["type"] != "object" {
		return
	}
	var keys []any
	for name := range schema["properties"].(node) {
		keys = append(keys, name)
	}
	required, _ := schema["required"].([]any)
	if schema["additionalProperties"] != false || !sameSet(keys, required) {
		t.Errorf("%s: an object must require every property and take no other: %v", at, schema)
	}
}

func sameSet(a, b []any) bool {
	order := func(x, y any) int { return strings.Compare(fmt.Sprint(x), fmt.Sprint(y)) }
	sa, sb := slices.Clone(a), slices.Clone(b)
	slices.SortFunc(sa, order)
	slices.SortFunc(sb, order)
	return reflect.DeepEqual(sa, sb)
}

// responsesModel is the triage model as a Responses API: it keeps each call's text.format and answers with what
// answer makes of the batch.
type responsesModel struct {
	mu      sync.Mutex
	formats []node
}

func newResponsesModel(t *testing.T, answer func(prompts.OwnerWordsTriageInput) string) (*responsesModel, *ai.Client) {
	t.Helper()
	m := &responsesModel{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Input []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"input"`
			Text struct {
				Format node `json:"format"`
			} `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Input) != 2 {
			t.Errorf("a call the fake cannot read: %v", err)
			http.Error(w, "unreadable", http.StatusBadRequest)
			return
		}
		var in prompts.OwnerWordsTriageInput
		if err := json.Unmarshal([]byte(req.Input[1].Content), &in); err != nil {
			t.Errorf("the batch is not JSON: %v", err)
		}
		m.mu.Lock()
		m.formats = append(m.formats, req.Text.Format)
		m.mu.Unlock()
		delta, _ := json.Marshal(map[string]string{"type": "response.output_text.delta", "delta": answer(in)})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\ndata: {\"type\":\"response.completed\",\"response\":{\"model\":\"fake-model\"}}\n\n", delta)
	}))
	t.Cleanup(srv.Close)
	return m, ai.New(ai.Config{API: "responses", BaseURL: srv.URL + "/v1", APIKey: "example-key", Model: "fake-model"})
}

// A round sends a Responses model the batch's answer schema as its strict structured output (text.format), the one
// AnswerSchema makes of the batch it shows, and sorts the lines by the answer written to it.
func TestARoundSendsTheModelItsAnswerSchema(t *testing.T) {
	model, client := newResponsesModel(t, func(in prompts.OwnerWordsTriageInput) string {
		return `{"lines":{"` + in.Lines[0].ID + `":{"decision":"attach","reason":"The login fix again.","task":"` +
			taskShown(in, "Fix the login page") + `"},"` + in.Lines[1].ID + `":{"decision":"not_task","reason":"Thanks only."}}}`
	})
	st := &ownerwordstest.Store{}
	host := &ownerwordstest.TriageHost{FakeBase: platformtest.NewBase(t), Database: st, Model: client}
	host.SetHello(assistantwire.Hello{Locale: string(i18n.En)})
	host.SetTriageSetting("true")
	w := &world{st: st, host: host, t: triage.New(host, host)}
	w.st.Tasks = []db.TriageTask{{ID: "todo_login", Title: "Fix the login page", UpdatedAt: time.Now()}}
	w.run(t)
	a := w.put(2*time.Minute, "chat-1", "Is the login page fixed yet?", chat)
	b := w.put(time.Minute, "chat-1", "Thanks!", chat)
	if report, err := w.t.Now(t.Context()); err != nil || report.Attached != 1 || report.NotTask != 1 {
		t.Fatalf("report %+v, err %v", report, err)
	}
	if w.row(a).Triage != "task:todo_login" || w.row(b).Triage != "not_task" {
		t.Errorf("lines: %q, %q", w.row(a).Triage, w.row(b).Triage)
	}
	model.mu.Lock()
	defer model.mu.Unlock()
	if len(model.formats) != 1 {
		t.Fatalf("%d calls", len(model.formats))
	}
	f := model.formats[0]
	if f["type"] != "json_schema" || f["name"] != "owner_words_triage" || f["strict"] != true {
		t.Errorf("text.format = %v", f)
	}
	lines := f["schema"].(node)["properties"].(node)["lines"].(node)
	want := []any{fmt.Sprintf("m%d", a), fmt.Sprintf("m%d", b)}
	if !reflect.DeepEqual(lines["required"], want) {
		t.Errorf("the schema's lines are %v, want %v", lines["required"], want)
	}
}
