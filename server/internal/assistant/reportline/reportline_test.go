package reportline

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/reportline/reportlinetest"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/i18n"
)

// countingModel is the line's model in these tests: it counts its calls, keeps what each was asked (the report and the
// system prompt) and answers each with the same line.
type countingModel struct {
	mu      sync.Mutex
	reports []string
	systems []string
}

func (m *countingModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		System   string `json:"system"`
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	report := ""
	if len(in.Messages) > 0 {
		report = in.Messages[0].Content
	}
	m.mu.Lock()
	m.reports = append(m.reports, report)
	m.systems = append(m.systems, in.System)
	m.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]any{"content": []any{map[string]any{"type": "text", "text": "「Line.」"}}})
}

func (m *countingModel) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.reports)
}

// asked is what the model was asked, call by call.
func (m *countingModel) asked() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.reports...)
}

// paced is Lines on a fake clock, with what each task's reports got: the report each line was written for, by task.
type paced struct {
	lines Lines
	clk   *reportlinetest.Clock
	store *platformtest.MemStore
	wrote map[string][]string
}

func newPaced(t *testing.T) *paced {
	p := &paced{clk: reportlinetest.New(time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)), store: &platformtest.MemStore{},
		wrote: map[string][]string{}}
	p.lines.SetClock(p.clk)
	t.Cleanup(p.lines.Stop)
	return p
}

// report is a report of task: its line is written (here: noted) when Lines lets it.
func (p *paced) report(t *testing.T, task, text string) {
	p.lines.Report(t.Context(), p.store, task, func() { p.wrote[task] = append(p.wrote[task], text) })
}

func (p *paced) set(t *testing.T, doc string) {
	t.Helper()
	if err := p.store.PutSetting(t.Context(), Key, json.RawMessage(doc)); err != nil {
		t.Fatal(err)
	}
}

// By default a task's first report gets its line at once; the reports in the next 60 seconds get one line, the
// newest's, when the window ends; another task's window is its own.
func TestLinesPacePerTask(t *testing.T) {
	p := newPaced(t)
	p.report(t, "task-a", "a1")
	p.report(t, "task-b", "b1")
	p.clk.Advance(10 * time.Second)
	p.report(t, "task-a", "a2")
	p.clk.Advance(10 * time.Second)
	p.report(t, "task-a", "a3")
	if got := strings.Join(p.wrote["task-a"], ","); got != "a1" || len(p.wrote["task-b"]) != 1 {
		t.Fatalf("inside the window: a %q, b %q", got, p.wrote["task-b"])
	}
	p.clk.Advance(40 * time.Second)
	if got := strings.Join(p.wrote["task-a"], ","); got != "a1,a3" {
		t.Fatalf("the window's end wrote %q, want a1 then the newest, a3", got)
	}
	p.clk.Advance(time.Hour)
	p.report(t, "task-a", "a4")
	if got := strings.Join(p.wrote["task-a"], ","); got != "a1,a3,a4" {
		t.Fatalf("a report after a quiet window: %q", got)
	}
}

// debounce_seconds 0 writes every report's line at once; enabled false writes none, and turning it back on writes again.
func TestLinesSwitchAndZeroWindow(t *testing.T) {
	p := newPaced(t)
	p.set(t, `{"debounce_seconds":0}`)
	for _, r := range []string{"r1", "r2", "r3"} {
		p.report(t, "task", r)
	}
	if got := strings.Join(p.wrote["task"], ","); got != "r1,r2,r3" {
		t.Fatalf("with no window: %q", got)
	}
	p.set(t, `{"enabled":false}`)
	p.report(t, "task", "r4")
	p.clk.Advance(time.Hour)
	if len(p.wrote["task"]) != 3 {
		t.Fatalf("report lines off still wrote: %q", p.wrote["task"])
	}
	p.set(t, `{"enabled":true}`)
	p.report(t, "task", "r5")
	if got := p.wrote["task"]; got[len(got)-1] != "r5" {
		t.Fatalf("turned back on: %q", got)
	}
}

// Paraphrase calls the model once for a report and cleans its answer; a report Lines holds back asks it nothing.
func TestParaphraseCallsTheModelOncePerLine(t *testing.T) {
	model := &countingModel{}
	srv := httptest.NewServer(model)
	t.Cleanup(srv.Close)
	m := ai.New(ai.Config{BaseURL: srv.URL, APIKey: "fixture-key", Model: "qa-triage"})
	p := newPaced(t)
	var lines []string
	write := func(text string) func() {
		return func() { lines = append(lines, Paraphrase(t.Context(), m, "en", "Migrate", "progress", text, t.Logf)) }
	}
	for _, text := range []string{"copied 10 tables", "copied 20 tables", "copied 30 tables"} {
		p.lines.Report(t.Context(), p.store, "task", write(text))
	}
	if model.calls() != 1 || len(lines) != 1 || lines[0] != "Line" {
		t.Fatalf("three reports in a window: %d calls, lines %q", model.calls(), lines)
	}
	p.clk.Advance(time.Minute)
	if model.calls() != 2 || !strings.Contains(model.reports[1], "copied 30 tables") {
		t.Fatalf("the window's end: %d calls, asked %q", model.calls(), model.reports)
	}
	if Max("en") != 60 || Max("zh-Hans") != 30 || Max("ja") != 30 {
		t.Fatal("line lengths by language changed")
	}
}

// The line is in the user's language: Chinese without saying so, another language by name, with its own length.
func TestParaphraseFollowsTheLocale(t *testing.T) {
	model := &countingModel{}
	srv := httptest.NewServer(model)
	t.Cleanup(srv.Close)
	m := ai.New(ai.Config{BaseURL: srv.URL, APIKey: "fixture-key", Model: "qa-triage"})
	for i, tc := range []struct {
		locale, has, hasNot string
	}{
		{"zh-Hans", "不超过 30 个字，只写一句", "个字符"},
		{"en", "Write in English, at most 60 characters", "不超过 30"},
	} {
		if line := Paraphrase(t.Context(), m, tc.locale, "Migrate", "progress", "在跑迁移", t.Logf); line != "Line" {
			t.Fatalf("%s: line %q", tc.locale, line)
		}
		model.mu.Lock()
		sys := model.systems[i]
		model.mu.Unlock()
		if !strings.Contains(sys, tc.has) || strings.Contains(sys, tc.hasNot) {
			t.Fatalf("system for %s:\n%s", tc.locale, sys)
		}
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"迁移完成，在补测试。":                 "迁移完成，在补测试",
		"\n  \"Tables copied.\"  \n": "Tables copied",
		"**Waiting on CI**":          "Waiting on CI",
		"「」":                         "",
		strings.Repeat("长", 70):      strings.Repeat("长", 60) + "…",
	} {
		if got := Clean(in, 30); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

// The setting: its defaults, a sparse change merged over them, the range and shape checks, and an unchanged value.
func TestSetting(t *testing.T) {
	p := newPaced(t)
	ctx := t.Context()
	if doc, err := Document(ctx, p.store); err != nil || doc != `{"enabled":true,"debounce_seconds":60}` {
		t.Fatalf("defaults: %s %v", doc, err)
	}
	if doc, _ := Document(ctx, nil); doc != `{"enabled":true,"debounce_seconds":60}` {
		t.Fatalf("defaults with no database: %s", doc)
	}
	summary, card, apply, err := Set(ctx, p.store, json.RawMessage(`{"enabled":false}`))
	if err != nil || summary != "" || card == nil || apply == nil {
		t.Fatalf("a change: %q %v", summary, err)
	}
	if _, err := apply(ctx); err != nil {
		t.Fatal(err)
	}
	if doc, _ := Document(ctx, p.store); doc != `{"enabled":false,"debounce_seconds":60}` {
		t.Fatalf("after the change: %s", doc)
	}
	if summary, card, _, err := Set(ctx, p.store, json.RawMessage(`{"enabled":false}`)); err != nil || card != nil || !strings.Contains(summary, "unchanged") {
		t.Fatalf("an unchanged value: %q %v", summary, err)
	}
	for _, bad := range []string{`{"debounce_seconds":-1}`, `{"debounce_seconds":3601}`, `{"debounce_seconds":36028797018963968}`,
		`{"other":true}`, `"on"`, `null`, `[]`, `{"enabled":true} {}`} {
		if _, _, _, err := Set(ctx, p.store, json.RawMessage(bad)); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

// The report lines on the manager's own store (Postgres): the setting as the owner saves it, and the lines it paces.
// These tests are skipped without the test database.

// openStore is an own migrated manager database for one test; the test is skipped without the test database.
func openStore(t *testing.T) *db.DB {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip("set " + dbtest.Env + " to run the report lines on Postgres")
	}
	own, drop, err := dbtest.Own(t.Context(), base)
	if err != nil {
		t.Fatalf("own database: %v", err)
	}
	t.Cleanup(drop)
	pg, err := db.Open(t.Context(), own, db.ManagerSet)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(pg.Close)
	return pg
}

// pacedOn is Lines on a fake clock writing lines with m's model.
func pacedOn(t *testing.T, srv *httptest.Server) (*Lines, *reportlinetest.Clock, *ai.Client) {
	t.Cleanup(srv.Close)
	clk := reportlinetest.New(time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC))
	l := &Lines{}
	l.SetClock(clk)
	t.Cleanup(l.Stop)
	return l, clk, ai.New(ai.Config{BaseURL: srv.URL, APIKey: "fixture-key", Model: "qa-triage"})
}

// Numbers whose duration would overflow are refused, not wrapped into range.
func TestSetRejectsOverflowingNumbers(t *testing.T) {
	pg := openStore(t)
	for _, raw := range []string{`{"debounce_seconds":36028797018963968}`, `{"debounce_seconds":36028797018963969}`,
		`{"debounce_seconds":-36028797018963968}`} {
		if _, _, _, err := Set(t.Context(), pg, json.RawMessage(raw)); err == nil {
			t.Errorf("%s was accepted", raw)
		}
	}
}

// Report lines turned off while a line waits for its window: the line is not written when the window ends.
func TestTurningLinesOffDropsTheWaitingLine(t *testing.T) {
	pg := openStore(t)
	model := &countingModel{}
	lines, clk, m := pacedOn(t, httptest.NewServer(model))
	report := func(text string) {
		lines.Report(t.Context(), pg, "todo-1", func() { _ = Paraphrase(t.Context(), m, "en", "Migrate DB", "progress", text, t.Logf) })
	}
	report("step 1 done")
	clk.Advance(10 * time.Second)
	report("step 2 done")
	if model.calls() != 1 {
		t.Fatalf("before the window's end: %d calls, want 1", model.calls())
	}
	clk.Advance(10 * time.Second)
	_, _, apply, err := Set(t.Context(), pg, json.RawMessage(`{"enabled":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	clk.Advance(40 * time.Second)
	if model.calls() != 1 {
		t.Fatalf("a line waiting when report lines were turned off was written: %d calls", model.calls())
	}
}

// Reports inside one window come down to one line, the newest report's; a change of the window applies from the next
// report; and the change's card reads well in every language.
func TestLinesCoalesceToTheNewestReport(t *testing.T) {
	pg := openStore(t)
	var mu sync.Mutex
	var asked []string
	lines, clk, m := pacedOn(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		if len(in.Messages) > 0 {
			asked = append(asked, in.Messages[0].Content)
		}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"content": []any{map[string]any{"type": "text", "text": "Summary ok."}}})
	})))
	count := func() (int, []string) {
		mu.Lock()
		defer mu.Unlock()
		return len(asked), append([]string(nil), asked...)
	}
	report := func(text string) {
		lines.Report(t.Context(), pg, "task-1", func() { _ = Paraphrase(t.Context(), m, "en", "Release", "progress", text, t.Logf) })
	}
	report("report-1")
	for _, text := range []string{"report-2", "report-3", "report-4", "report-5", "report-6-newest"} {
		clk.Advance(5 * time.Second)
		report(text)
	}
	if n, _ := count(); n != 1 {
		t.Fatalf("inside the window: %d calls, want 1", n)
	}
	clk.Advance(35 * time.Second)
	if n, got := count(); n != 2 || !strings.Contains(got[1], "report-6-newest") {
		t.Fatalf("the window's end: %d calls, asked %q; want the newest report", n, got)
	}

	_, card, apply, err := Set(t.Context(), pg, json.RawMessage(`{"debounce_seconds":0}`))
	if err != nil || card == nil || apply == nil {
		t.Fatalf("a change: %v", err)
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		if text := card(lang); text == "" || strings.Contains(text, "change_report_lines") || strings.Contains(text, "{before}") || strings.Contains(text, "{after}") {
			t.Errorf("the %s card: %q", lang, text)
		}
	}
	if _, err := apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	report("report-7")
	report("report-8")
	if n, _ := count(); n != 4 {
		t.Fatalf("with no window: %d calls, want every report's", n)
	}
}

// The owner shortens the window while a line waits for a long one: the line is written when the shorter window ends,
// not held until the long one does, so a task's final report gets its line in time.
func TestAShorterWindowBringsTheWaitingLineForward(t *testing.T) {
	pg := openStore(t)
	set := func(doc string) {
		t.Helper()
		_, _, apply, err := Set(t.Context(), pg, json.RawMessage(doc))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := apply(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	set(`{"debounce_seconds":3600}`)
	model := &countingModel{}
	lines, clk, m := pacedOn(t, httptest.NewServer(model))
	report := func(kind, text string) {
		lines.Report(t.Context(), pg, "todo-1", func() { _ = Paraphrase(t.Context(), m, "en", "Deploy", kind, text, t.Logf) })
	}
	report("progress", "step 1")
	clk.Advance(10 * time.Second)
	report("progress", "step 2") // waits for the hour's window
	clk.Advance(10 * time.Second)
	set(`{"debounce_seconds":30}`)
	clk.Advance(5 * time.Second)
	report("done", "All checks passed.") // 25 s after the first line: due 5 s from now
	clk.Advance(20 * time.Second)
	if asked := model.asked(); len(asked) != 2 || !strings.Contains(asked[1], "All checks passed.") {
		t.Fatalf("45 s after the first line, with a 30 s window: %d calls, want the final report's line", model.calls())
	}
}

// A report while report lines are off drops the line still waiting for an older report: turned back on before that
// line's window would have ended, nothing is written for the older report, and the next report gets its line at once.
func TestAReportWhileOffDropsTheWaitingLine(t *testing.T) {
	p := newPaced(t)
	p.report(t, "task", "r1")
	p.clk.Advance(10 * time.Second)
	p.report(t, "task", "r2") // waits for the window to end, at 60s
	p.set(t, `{"enabled":false}`)
	p.clk.Advance(20 * time.Second)
	p.report(t, "task", "r3")
	p.set(t, `{"enabled":true}`)
	p.clk.Advance(35 * time.Second) // past where r2's window ended
	p.report(t, "task", "r4")
	if got := strings.Join(p.wrote["task"], ","); got != "r1,r4" || p.clk.Pending() != 0 {
		t.Fatalf("wrote %q with %d timers set, want r1, then r4 at once", got, p.clk.Pending())
	}
}

// countedStore is a MemStore that counts the reads of the setting and, while hang is set, holds each until it is given
// up, as a database that does not answer.
type countedStore struct {
	*platformtest.MemStore
	reading chan struct{}
	mu      sync.Mutex
	reads   int
	hang    bool
}

func (s *countedStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	s.mu.Lock()
	s.reads++
	hang := s.hang
	s.mu.Unlock()
	if hang {
		s.reading <- struct{}{}
		<-ctx.Done()
		return false, ctx.Err()
	}
	return s.MemStore.Setting(ctx, key, out)
}

func (s *countedStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

// A report waits for the setting's read no longer than SettingTimeout on the lines' clock: one the store does not
// answer gets its line under the defaults. A line written at once reads the setting once; a line that waited for its
// window reads it again when the window ends.
func TestTheSettingIsReadOnceAndNoLongerThanItsTimeout(t *testing.T) {
	p := newPaced(t)
	st := &countedStore{MemStore: p.store, reading: make(chan struct{}), hang: true}
	report := func(text string) {
		p.lines.Report(t.Context(), st, "task", func() { p.wrote["task"] = append(p.wrote["task"], text) })
	}
	returned := make(chan struct{})
	go func() { defer close(returned); report("r1") }()
	<-st.reading
	st.mu.Lock()
	st.hang = false // the reads after this one answer
	st.mu.Unlock()
	p.clk.Advance(SettingTimeout)
	<-returned
	if got := p.wrote["task"]; len(got) != 1 || st.count() != 1 || p.clk.Pending() != 0 {
		t.Fatalf("behind a read that hung: wrote %q after %d reads, %d timers set", got, st.count(), p.clk.Pending())
	}
	p.clk.Advance(time.Hour)
	report("r2")
	if st.count() != 2 {
		t.Fatalf("a line written at once read the setting %d times, want once", st.count()-1)
	}
	p.clk.Advance(10 * time.Second)
	report("r3")
	p.clk.Advance(50 * time.Second)
	if got := strings.Join(p.wrote["task"], ","); got != "r1,r2,r3" || st.count() != 4 {
		t.Fatalf("wrote %q with %d reads, want r3 at the window's end after a read at the report and one then", got, st.count())
	}
}

// A setting the store fails to read is an error for the owner's get and set, never taken for the defaults to change
// from; a report still gets its line under the defaults. A stored document that is not one is the defaults, and a set
// replaces it.
func TestASettingThatCannotBeRead(t *testing.T) {
	p := newPaced(t)
	ctx := t.Context()
	p.store.FailKey(Key, errors.New("database down"))
	if doc, err := Document(ctx, p.store); err == nil {
		t.Fatalf("read through a failing store: %s", doc)
	}
	if _, _, _, err := Set(ctx, p.store, json.RawMessage(`{"debounce_seconds":30}`)); err == nil || !strings.Contains(err.Error(), "database down") {
		t.Fatalf("a set over a setting it could not read: %v", err)
	}
	p.report(t, "task", "r1")
	if len(p.wrote["task"]) != 1 {
		t.Fatalf("no line under the defaults: %q", p.wrote["task"])
	}
	p.store.FailKey(Key, nil)
	p.set(t, `"corrupt"`)
	if doc, err := Document(ctx, p.store); err != nil || doc != `{"enabled":true,"debounce_seconds":60}` {
		t.Fatalf("a corrupt document: %s %v", doc, err)
	}
	_, _, apply, err := Set(ctx, p.store, json.RawMessage(`{"enabled":false}`))
	if err != nil || apply == nil {
		t.Fatalf("a set over a corrupt document: %v", err)
	}
	if _, err := apply(ctx); err != nil {
		t.Fatal(err)
	}
	if doc, _ := Document(ctx, p.store); doc != `{"enabled":false,"debounce_seconds":60}` {
		t.Fatalf("after the set: %s", doc)
	}
}
