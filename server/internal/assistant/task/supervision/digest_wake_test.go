package supervision

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/answerlang"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
)

// cannedModel is a Model that answers every call with the same JSON (or error) and keeps what it was asked.
type cannedModel struct {
	answer       string
	err          error
	calls        int
	system, user string
}

func (m *cannedModel) JSON(_ context.Context, system, user string, out any) error {
	m.calls++
	m.system, m.user = system, user
	if m.err != nil {
		return m.err
	}
	return json.Unmarshal([]byte(m.answer), out)
}

// fakeHost is the digest policy's Host in its tests: the platform's fake, the to-dos by id with their title and
// priority, and the small model.
type fakeHost struct {
	*platformtest.FakeBase
	todos map[string][2]string
	model *cannedModel
	reads []string
}

func (h *fakeHost) TodoNow(id string) (title, priority string, ok bool) {
	h.reads = append(h.reads, id)
	t, ok := h.todos[id]
	return t[0], t[1], ok
}

func (h *fakeHost) UrgencyModel() Model { return h.model }

func newFakeHost(t *testing.T, model *cannedModel) *fakeHost {
	return &fakeHost{FakeBase: platformtest.NewBase(t), model: model, todos: map[string][2]string{
		"todo-p0":     {"Fix the outage", "high"},
		"todo-normal": {"Tidy the notes", "normal"},
	}}
}

// notice is a Notice in the tests: the fields it answers, and the urgency the policy recorded on it.
type notice struct {
	todo, kind, report, detail, ask string
	minutes                         int
	immediate, atOnce, routine      bool
	urgency                         string
	gatherFrom                      time.Time
	notBefore, batchUntil           time.Time
}

func (n *notice) Todo() string                       { return n.todo }
func (n *notice) Kind() string                       { return n.kind }
func (n *notice) Report() string                     { return n.report }
func (n *notice) Detail() string                     { return n.detail }
func (n *notice) Ask() string                        { return n.ask }
func (n *notice) Minutes() int                       { return n.minutes }
func (n *notice) Immediate() bool                    { return n.immediate }
func (n *notice) AtOnce() bool                       { return n.atOnce }
func (n *notice) KnownRoutine() bool                 { return n.routine }
func (n *notice) Urgency() string                    { return n.urgency }
func (n *notice) SetUrgency(urgency string)          { n.urgency = urgency }
func (n *notice) GatherAt(g time.Duration) time.Time { return n.gatherFrom.Add(g) }
func (n *notice) NotBefore() time.Time               { return n.notBefore }
func (n *notice) BatchUntil() time.Time              { return n.batchUntil }

func notices(list ...*notice) []Notice {
	out := make([]Notice, len(list))
	for i, n := range list {
		out[i] = n
	}
	return out
}

const bothDefer = `{"verdicts":[{"number":1,"decision":"defer","reason":"No action."},{"number":2,"decision":"defer","reason":"Still waiting."}]}`

func TestDigestUrgencyFailsOpen(t *testing.T) {
	ctx := context.Background()
	items := []supervisionTriageItem{{Number: 1, Signal: "stalled"}, {Number: 2, Signal: "no_progress"}}
	for _, tc := range []struct {
		name  string
		model *cannedModel
		want  []bool
	}{
		{name: "clear routine", model: &cannedModel{answer: bothDefer}, want: []bool{true, true}},
		{name: "one wake", model: &cannedModel{answer: strings.Replace(bothDefer, `"decision":"defer"`, `"decision":"wake"`, 1)}, want: []bool{false, true}},
		{name: "model error", model: &cannedModel{err: errors.New("model unavailable")}, want: []bool{false, false}},
		{name: "timeout", model: &cannedModel{err: context.DeadlineExceeded}, want: []bool{false, false}},
		{name: "invalid json", model: &cannedModel{answer: `not json`}, want: []bool{false, false}},
		{name: "missing verdict", model: &cannedModel{answer: `{"verdicts":[{"number":1,"decision":"defer","reason":"ok"}]}`}, want: []bool{false, false}},
		{name: "duplicate verdict", model: &cannedModel{answer: `{"verdicts":[{"number":1,"decision":"defer","reason":"a"},{"number":1,"decision":"defer","reason":"b"},{"number":2,"decision":"defer","reason":"c"}]}`}, want: []bool{false, false}},
		{name: "unknown decision", model: &cannedModel{answer: `{"verdicts":[{"number":1,"decision":"later","reason":"a"},{"number":2,"decision":"defer","reason":"b"}]}`}, want: []bool{false, false}},
		{name: "missing reason", model: &cannedModel{answer: `{"verdicts":[{"number":1,"decision":"defer"},{"number":2,"decision":"defer","reason":"b"}]}`}, want: []bool{false, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := digestUrgencyWith(ctx, tc.model, i18n.Lang("en"), items)
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v (a failed/uncertain verdict must wake now)", got, tc.want)
				}
			}
		})
	}
}

func TestMustWakeWakesOnImmediateAndP0WithoutTheModel(t *testing.T) {
	for _, tc := range []struct {
		name string
		n    *notice
	}{
		{name: "an immediate signal", n: &notice{kind: "decide", immediate: true}},
		{name: "a P0 to-do", n: &notice{kind: "stalled", todo: "todo-p0"}},
		{name: "an earlier immediate verdict", n: &notice{kind: "stalled", urgency: UrgencyImmediate}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &cannedModel{answer: bothDefer}
			c := New(newFakeHost(t, model))
			if !c.MustWake(context.Background(), notices(&notice{kind: "no_progress", routine: true}, tc.n)) {
				t.Fatal("MustWake = false, want true")
			}
			if model.calls != 0 {
				t.Fatalf("the model was asked %d times, want none", model.calls)
			}
		})
	}
}

func TestMustWakeKnownRoutineNeedsNoModel(t *testing.T) {
	model := &cannedModel{err: errors.New("no model configured")}
	c := New(newFakeHost(t, model))
	a := &notice{kind: "no_progress", todo: "todo-normal", routine: true}
	b := &notice{kind: "loop_noop", routine: true, urgency: UrgencyRoutine}
	if c.MustWake(context.Background(), notices(a, b)) {
		t.Fatal("known routine notices woke the recipient")
	}
	if a.urgency != UrgencyRoutine || b.urgency != UrgencyRoutine {
		t.Fatalf("urgencies = %q, %q, want both routine", a.urgency, b.urgency)
	}
	if model.calls != 0 {
		t.Fatalf("the model was asked %d times for known routine notices", model.calls)
	}
}

func TestMustWakeAsksTheModelForTheRest(t *testing.T) {
	longTitle := strings.Repeat("t", 200)
	for _, tc := range []struct {
		name  string
		model *cannedModel
		wake  bool
		want  [2]string
	}{
		{name: "both can wait", model: &cannedModel{answer: bothDefer}, want: [2]string{UrgencyRoutine, UrgencyRoutine}},
		{name: "one wakes", model: &cannedModel{answer: strings.Replace(bothDefer, `"decision":"defer"`, `"decision":"wake"`, 1)},
			wake: true, want: [2]string{UrgencyImmediate, UrgencyRoutine}},
		{name: "the model fails", model: &cannedModel{err: errors.New("model unavailable")},
			wake: true, want: [2]string{UrgencyImmediate, UrgencyImmediate}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFakeHost(t, tc.model)
			h.todos["todo-long"] = [2]string{longTitle + "\nsecond line", "normal"}
			a := &notice{kind: "check", report: "deploy", todo: "todo-long", detail: "line one\nline two " + strings.Repeat("d", 300),
				minutes: 12}
			b := &notice{kind: "stalled", todo: "todo-normal", ask: "Waiting for\nthe build " + strings.Repeat("w", 300)}
			known := &notice{kind: "no_progress", routine: true}
			if got := New(h).MustWake(context.Background(), notices(a, known, b)); got != tc.wake {
				t.Fatalf("MustWake = %v, want %v", got, tc.wake)
			}
			if a.urgency != tc.want[0] || b.urgency != tc.want[1] || known.urgency != UrgencyRoutine {
				t.Fatalf("urgencies = %q, %q (known %q), want %q (known routine)", a.urgency, b.urgency, known.urgency, tc.want)
			}
			if tc.model.calls != 1 {
				t.Fatalf("the model was asked %d times, want once", tc.model.calls)
			}
			var items []supervisionTriageItem
			if err := json.Unmarshal([]byte(tc.model.user), &items); err != nil {
				t.Fatalf("the model's input is not the items: %v", err)
			}
			// The title is clipped at 120 runes, the detail (or the ask when there is none) at 240, each on one line.
			want := []supervisionTriageItem{
				{Number: 1, Signal: "check:deploy", Title: strings.Repeat("t", 120) + "…",
					Detail: "line one line two " + strings.Repeat("d", 240-18) + "…", Minutes: 12},
				{Number: 2, Signal: "stalled", Title: "Tidy the notes", Detail: "Waiting for the build " + strings.Repeat("w", 240-22) + "…"},
			}
			if len(items) != len(want) {
				t.Fatalf("items = %+v, want %+v", items, want)
			}
			for i := range want {
				if items[i] != want[i] {
					t.Fatalf("item %d = %+v, want %+v", i, items[i], want[i])
				}
			}
		})
	}
}

func TestMustWakeAsksInTheOwnersLanguage(t *testing.T) {
	model := &cannedModel{answer: bothDefer}
	h := newFakeHost(t, model)
	h.SetHello(assistantwire.Hello{Locale: "ja"})
	New(h).MustWake(context.Background(), notices(&notice{kind: "stalled"}))
	want := prompts.RenderSupervisionDigestUrgency(answerlang.Of(string(i18n.Resolve("ja"))))
	if model.system != want {
		t.Fatalf("system prompt = %q, want the Japanese one %q", model.system, want)
	}
	if want == prompts.RenderSupervisionDigestUrgency(answerlang.Of("en")) {
		t.Fatal("the Japanese and English prompts are the same, so this test cannot tell them apart")
	}
}

func TestMarkPriorityPromotesOnlyPendingP0Todos(t *testing.T) {
	h := newFakeHost(t, nil)
	p0 := &notice{kind: "stalled", todo: "todo-p0", urgency: UrgencyRoutine}
	normal := &notice{kind: "stalled", todo: "todo-normal", urgency: UrgencyRoutine}
	none := &notice{kind: "stalled"}
	immediate := &notice{kind: "decide", todo: "todo-p0", immediate: true}
	already := &notice{kind: "stalled", todo: "todo-p0", urgency: UrgencyImmediate}
	missing := &notice{kind: "stalled", todo: "todo-gone"}
	New(h).MarkPriority(notices(p0, normal, none, immediate, already, missing))
	if p0.urgency != UrgencyImmediate {
		t.Fatalf("a P0 to-do's routine notice stayed %q", p0.urgency)
	}
	if normal.urgency != UrgencyRoutine || none.urgency != "" || immediate.urgency != "" ||
		already.urgency != UrgencyImmediate || missing.urgency != "" {
		t.Fatalf("other urgencies changed: normal %q, none %q, immediate %q, already immediate %q, missing %q",
			normal.urgency, none.urgency, immediate.urgency, already.urgency, missing.urgency)
	}
	if strings.Join(h.reads, ",") != "todo-p0,todo-normal,todo-gone" {
		t.Fatalf("to-do reads = %v, want only the notices that could still be promoted", h.reads)
	}
}

func TestWaitForPolicyTakesTheEarliestDue(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	gather := 2 * time.Minute
	at := func(d time.Duration) time.Time { return now.Add(d) }
	for _, tc := range []struct {
		name    string
		pending []*notice
		want    time.Duration
		ok      bool
	}{
		{name: "nothing pending"},
		{name: "the gather", pending: []*notice{{gatherFrom: now}}, want: gather, ok: true},
		{name: "a later NotBefore", pending: []*notice{{gatherFrom: now, notBefore: at(5 * time.Minute)}}, want: 5 * time.Minute, ok: true},
		{name: "a later merge deadline", pending: []*notice{{gatherFrom: now, batchUntil: at(7 * time.Minute)}}, want: 7 * time.Minute, ok: true},
		{name: "at once skips the merge deadline", pending: []*notice{{gatherFrom: now, atOnce: true, batchUntil: at(7 * time.Minute)}}, want: gather, ok: true},
		{name: "the earliest of two", pending: []*notice{
			{gatherFrom: now, batchUntil: at(9 * time.Minute)},
			{gatherFrom: now, notBefore: at(4 * time.Minute)},
		}, want: 4 * time.Minute, ok: true},
		{name: "already due", pending: []*notice{{gatherFrom: at(-time.Hour)}}, want: 0, ok: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := WaitForPolicy(now, notices(tc.pending...), gather)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("WaitForPolicy = %v, %v, want %v, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestSupervisionTriageUnusableVerdictsDefer(t *testing.T) {
	for _, model := range []*cannedModel{
		{err: errors.New("model timeout")},
		{answer: `{"verdicts":[{"number":1,"decision":"drop","reason":"discarded"}]}`},
		{answer: `{"verdicts":[{"number":1,"decision":"wake"}]}`},
		{answer: `{"verdicts":[{"number":1,"decision":"wake","reason":"first"},{"number":1,"decision":"defer","reason":"second"}]}`},
	} {
		items := TriageBatch{{Number: 1, Signal: "stalled"}}
		got := items.Decide(t.Context(), model, i18n.Lang("en"))
		if len(got) != 1 || got[0].Decision != supervisionDefer || got[0].Reason == "" {
			t.Errorf("unusable response %+v produced %+v", model, got)
		}
	}
}
