//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/agentnaming"
	"github.com/nwverse/persona/server/internal/assistant/agentprefs"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgentNameLedgerPersists(t *testing.T) {
	database := todoTestDB(t)
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, database)
	key := agentnaming.Key("server", "s1")
	rec := agentnaming.Record{Machine: "server", Session: "s1", Title: "Fix export", RawTitle: "Claude Code", Changes: 1, NamedAt: time.Now(), NamedOutput: 100, NextAttempt: time.Now().Add(time.Minute)}
	putAgentNameRecord(t, s, rec)
	restarted := newServiceOn(t, f, database)
	if !restarted.agentNaming().ReadLedger(context.Background()) {
		t.Fatal("restarted ledger failed to read")
	}
	got := restarted.agentNaming().LedgerRecord(key)
	if got.Title != rec.Title || got.Changes != 1 || got.NamedOutput != 100 || got.NextAttempt.IsZero() {
		t.Fatalf("lost durable state: %+v", got)
	}
	if agentnaming.Due(namingPrefs(Settings{}), got, proto.Session{SessionID: "s1", Title: "Claude Code", TitleSource: proto.TitleSourcePrompt}, time.Now()) {
		t.Fatal("restart repeated one-shot call")
	}
}

func TestAgentNameManualAndSettingsRace(t *testing.T) {
	for _, manual := range []bool{true, false} {
		t.Run(map[bool]string{true: "manual", false: "disabled"}[manual], func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			s, f, _ := namingFixture(t, func(w http.ResponseWriter, r *http.Request) {
				close(started)
				<-release
				namingReply(w, "修复 PDF 导出图片")
			})
			c := f.sessions["server"][0]
			done := make(chan struct{})
			go func() { defer close(done); s.agentNaming().TryName(context.Background(), "server", c, time.Now()) }()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("model never started")
			}
			if manual {
				if _, err := s.Rename(context.Background(), RenameParams{MachineID: "server", SessionID: "s1", Params: map[string]any{"title": "我选的名字"}}); err != nil {
					t.Fatal(err)
				}
			} else {
				setSettings(t, s, func(v *Settings) { off := false; v.AgentAutoNaming = &off })
			}
			close(release)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("model never ended")
			}
			if manual {
				if got := s.agentNaming().DisplayName("server", c); got != "我选的名字" {
					t.Fatalf("manual rename overwritten: %q", got)
				}
			} else if got := s.agentNaming().DisplayName("server", c); got != "" {
				t.Fatalf("disabled save admitted: %q", got)
			}
		})
	}
}

func TestAgentNamePeriodicRefreshUsesNewOutputAndTotalLimit(t *testing.T) {
	s, f, calls := namingFixture(t, func(w http.ResponseWriter, r *http.Request) { namingReply(w, "修复 PDF 导出图片") })
	maximum, hours := 2, 24
	setSettings(t, s, func(v *Settings) { v.AgentAutoNamingMax = &maximum; v.AgentAutoNamingIntervalHours = &hours })
	c := f.sessions["server"][0]
	rec := agentnaming.Record{Machine: "server", Session: c.SessionID, Title: "整理导出文档", RawTitle: c.Title, Changes: 1, NamedAt: time.Now().Add(-25 * time.Hour), NamedOutput: int(c.OutputTokensValue())}
	putAgentNameRecord(t, s, rec)
	if s.agentNaming().TryName(context.Background(), "server", c, time.Now()) || calls.Load() != 0 {
		t.Fatal("periodic refresh without new output")
	}
	c.SetOutputTokens(int(c.OutputTokensValue()) + 1)
	f.setSessions("server", c)
	if !s.agentNaming().TryName(context.Background(), "server", c, time.Now()) || calls.Load() != 1 {
		t.Fatal("new output did not trigger refresh")
	}
	if got := s.agentNaming().DisplayName("server", c); got != "修复 PDF 导出图片" {
		t.Fatalf("refresh result: %q", got)
	}
	if s.agentNaming().TryName(context.Background(), "server", c, time.Now().Add(25*time.Hour)) || calls.Load() != 1 {
		t.Fatal("periodic refresh exceeded total limit")
	}
}

func TestAgentNameUnchangedResultKeepsConfiguredInterval(t *testing.T) {
	s, f, calls := namingFixture(t, func(w http.ResponseWriter, r *http.Request) { namingReply(w, "修复 PDF 导出图片") })
	maximum, hours := 5, 24
	setSettings(t, s, func(v *Settings) { v.AgentAutoNamingMax = &maximum; v.AgentAutoNamingIntervalHours = &hours })
	c := f.sessions["server"][0]
	key := agentnaming.Key("server", c.SessionID)
	rec := agentnaming.Record{Machine: "server", Session: c.SessionID, Title: "修复 PDF 导出图片", RawTitle: c.Title, Changes: 1, NamedAt: time.Now().Add(-25 * time.Hour), NamedOutput: int(c.OutputTokensValue()) - 1}
	putAgentNameRecord(t, s, rec)
	now := time.Now()
	if !s.agentNaming().TryName(context.Background(), "server", c, now) || calls.Load() != 1 {
		t.Fatal("periodic check missing")
	}
	got := s.agentNaming().LedgerRecord(key)
	if got.Changes != 1 || got.NamedOutput != int(c.OutputTokensValue()) || !got.NamedAt.Equal(now) {
		t.Fatalf("unchanged name did not advance its cost baseline: %+v", got)
	}
	c.SetOutputTokens(int(c.OutputTokensValue()) + 1)
	c.UpdatedAt = now.Add(2 * time.Hour)
	v := s.settings(context.Background())
	if agentnaming.Due(namingPrefs(v), got, c, now.Add(2*time.Hour)) {
		t.Fatal("daily setting retried an unchanged name after only two hours")
	}
	c.UpdatedAt = now.Add(25 * time.Hour)
	if !agentnaming.Due(namingPrefs(v), got, c, now.Add(25*time.Hour)) {
		t.Fatal("daily refresh never became due again")
	}
}

func TestAgentNamesDrainAnIdleInventoryWithoutAnotherEvent(t *testing.T) {
	s, f, calls := namingFixture(t, func(w http.ResponseWriter, r *http.Request) { namingReply(w, "修复导出") })
	ctx, cancel := context.WithCancel(context.Background())
	s.running.Store(&ctx)
	t.Cleanup(cancel)
	s.agentNaming().SetPassDelay(5 * time.Millisecond)
	list, keys := []proto.Session{}, []string{}
	for _, id := range []string{"s1", "s2", "s3"} {
		list = append(list, proto.Session{SessionID: id, Title: "Claude Code", TitleSource: proto.TitleSourcePrompt, Status: proto.StatusIdle})
		keys = append(keys, agentnaming.Key("server", id))
	}
	f.setSessions("server", list...)
	s.agentNaming().SessionsChanged(DeviceSessions{MachineID: "server", Sessions: list})
	deadline := time.NewTimer(5 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer deadline.Stop()
	defer tick.Stop()
	for {
		select {
		case <-deadline.C:
			t.Fatal("one initial list did not drain all eligible idle names")
		case <-tick.C:
			complete, records := s.agentNaming().PassesIdle(keys...)
			for _, r := range records {
				complete = complete && r.Changes == 1
			}
			if complete {
				if calls.Load() != 3 {
					t.Fatalf("one-shot inventory calls=%d", calls.Load())
				}
				return
			}
		}
	}
}

func TestAgentNameContextBoundsAndGolden(t *testing.T) {
	s, f, _ := namingFixture(t, func(w http.ResponseWriter, r *http.Request) { namingReply(w, "修复导出") })
	f.items[0].Text = strings.Repeat("首条请求", 3000)
	for seq := 4; seq <= 7; seq++ {
		f.items = append(f.items, proto.Item{Seq: seq, Role: "assistant", Kind: proto.KindText, Text: strings.Repeat("最近回复", 3000)})
	}
	first, recent, err := s.agentNaming().Dialogue(context.Background(), "server", "s1")
	if err != nil || !utf8.ValidString(first) || !utf8.ValidString(recent) || utf8.RuneCountInString(first) > agentnaming.FirstRunes || utf8.RuneCountInString(recent) > agentnaming.RecentRunes {
		t.Fatalf("bounds: %v first=%d recent=%d", err, utf8.RuneCountInString(first), utf8.RuneCountInString(recent))
	}
	golden(t, "agent_session_name.system", prompts.RenderAgentSessionName())
	golden(t, "agent_session_name.input", prompts.RenderAgentSessionNameInput(prompts.AgentSessionNameInput{First: "Fix image export.", Recent: "user: Keep the image in the exported file.\nassistant: Checking the export path."}))
}

// Regression test (#22224): background auto-naming skips Agent-introduced and subagent sessions.
func TestAgentNameSkipsAgentIntroducedAndSubagent(t *testing.T) {
	now := time.Now()
	base := proto.Session{SessionID: "s1", Title: "Claude Code", TitleSource: proto.TitleSourcePrompt, Status: proto.StatusWorking, UpdatedAt: now}
	if !agentnaming.Due(namingPrefs(Settings{}), agentnaming.Record{}, base, now) {
		t.Fatal("baseline user session should be eligible")
	}

	sub := base
	sub.IsSubagent = true
	if agentnaming.Due(namingPrefs(Settings{}), agentnaming.Record{}, sub, now) {
		t.Fatal("subagent session must not be due for auto-naming")
	}

	intro := base
	intro.SetAgentIntroduced(true)
	if agentnaming.Due(namingPrefs(Settings{}), agentnaming.Record{}, intro, now) {
		t.Fatal("agent_introduced session must not be due for auto-naming")
	}

	s, f, calls := namingFixture(t, func(w http.ResponseWriter, r *http.Request) { namingReply(w, "Fix export") })
	f.setSessions("server", sub, intro)
	if s.agentNaming().TryName(context.Background(), "server", sub, now) || s.agentNaming().TryName(context.Background(), "server", intro, now) {
		t.Fatal("TryName must skip subagent and agent_introduced sessions")
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 model calls, got %d", calls.Load())
	}
}

// autoname is the app's POST …/autoname as the hub relays it (role "" is a test's own full request).
func autoname(t *testing.T, s *Service, role, machine, sid string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+machine+"/"+sid+"/autoname", nil)
	req.Header.Set("Accept-Language", "en")
	if role != "" {
		req.Header.Set(RoleHeader, role)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("answer is not JSON: %d %s", rec.Code, rec.Body.String())
	}
	return rec.Code, body
}

func putAgentNameRecord(t *testing.T, s *Service, rec agentnaming.Record) {
	t.Helper()
	if err := s.agentNaming().PutLedgerRecord(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
}

func TestAgentNameRenameAfterClear(t *testing.T) {
	for _, agent := range []string{"codex", "claude", "agy"} {
		t.Run(agent, func(t *testing.T) {
			ft := newFleetTest(t)
			ft.f.setSessions("mac") // the fake hub relays the native rename while the fleet keeps the raw row
			row := proto.Session{SessionID: "cleared", Agent: agent, Title: "Inherited title", TitleManual: true, TitleSource: proto.TitleSourceManual}
			ft.d.setSessions("mac", []proto.Session{row})
			checkTitle := func(want string) {
				t.Helper()
				got, ok := ft.s.session(t.Context(), "mac", row.SessionID)
				if !ok || got.Title != want || !got.TitleManual || got.TitleSource != proto.TitleSourceManual {
					t.Fatalf("title = %q (%v, manual=%v), want manual title %q", got.Title, got.TitleSource, got.TitleManual, want)
				}
			}
			checkTitle("Inherited title")
			for _, title := range []string{"New title", "Latest title"} {
				p := RenameParams{MachineID: "mac", SessionID: row.SessionID, Params: map[string]any{"title": title}}
				if _, err := ft.s.Rename(t.Context(), p); err != nil {
					t.Fatal(err)
				}
				if rec := agentNameRecordOf(ft.s, "mac", row.SessionID); rec.Title != title || !rec.Manual {
					t.Fatalf("rename not recorded: %+v", rec)
				}
				checkTitle(title) // the node still publishes the inherited title
				if list := ft.lastList("mac"); len(list) != 1 || list[0].Title != title || list[0].TitleSource != proto.TitleSourceManual {
					t.Fatalf("published sessions = %+v, want manual title %q", list, title)
				}
			}
			row.Title = "Latest title"
			ft.d.setSessions("mac", []proto.Session{row})
			checkTitle(row.Title)
			row.Title = "Later native manual title"
			ft.d.setSessions("mac", []proto.Session{row})
			checkTitle(row.Title)
		})
	}
}

// The request is the background naming's own call: the Sorting model, the same prompt, input and output bound. It is
// not held back by the background's guards: the switch is off and the one background change is spent.
func TestRequestedAgentNameIgnoresBackgroundLimits(t *testing.T) {
	s, f, calls := namingFixture(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model     string `json:"model"`
			MaxTokens int    `json:"max_tokens"`
			System    any    `json:"system"`
			Messages  []struct {
				Content any `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		system, _ := json.Marshal(body.System)
		input, _ := json.Marshal(body.Messages)
		var wantSystem, wantFirst string
		quoted, _ := json.Marshal(strings.TrimSpace(prompts.RenderAgentSessionName()))
		wantSystem = strings.Trim(string(quoted), `"`)
		quoted, _ = json.Marshal("修复 PDF 导出时丢失图片的问题")
		wantFirst = strings.Trim(string(quoted), `"`)
		if body.Model != "sorting" || body.MaxTokens != 256 || !strings.Contains(string(system), wantSystem) || !strings.Contains(string(input), wantFirst) {
			t.Errorf("not the background naming's call: model=%q max=%d system=%s input=%s", body.Model, body.MaxTokens, system, input)
		}
		namingReply(w, "修复 PDF 导出图片")
	})
	setSettings(t, s, func(v *Settings) { off := false; v.AgentAutoNaming = &off })
	c := f.sessions["server"][0]
	putAgentNameRecord(t, s, agentnaming.Record{Machine: "server", Session: "s1", Title: "整理导出文档", RawTitle: c.Title, Changes: 1, NamedAt: time.Now().Add(-time.Hour), Failures: 2, LastFailure: "invalid_name", NextAttempt: time.Now().Add(time.Hour)})
	if s.agentNaming().TryName(context.Background(), "server", c, time.Now()) || calls.Load() != 0 {
		t.Fatal("the fixture's background naming is not exhausted")
	}
	status, body := autoname(t, s, roleFull, "server", "s1")
	if status != http.StatusOK || body["ok"] != true || body["title"] != "修复 PDF 导出图片" || body["title_source"] != "auto" || body["changed"] != true {
		t.Fatalf("answer: %d %v", status, body)
	}
	if got := s.agentNaming().DisplayName("server", c); got != "修复 PDF 导出图片" || calls.Load() != 1 {
		t.Fatalf("shared title %q after %d calls", got, calls.Load())
	}
	rec := agentNameRecordOf(s, "server", "s1")
	if !rec.Requested || rec.Manual || rec.Changes != 1 || rec.Failures != 0 || rec.LastFailure != "" || !rec.NextAttempt.IsZero() || rec.NamedOutput != int(c.OutputTokensValue()) {
		t.Fatalf("ledger: %+v", rec)
	}
	// The same answer again is no change, and the background still does not spend another call on it.
	if status, body = autoname(t, s, roleFull, "server", "s1"); status != http.StatusOK || body["changed"] != false || calls.Load() != 2 {
		t.Fatalf("second request: %d %v after %d calls", status, body, calls.Load())
	}
	if s.agentNaming().TryName(context.Background(), "server", c, time.Now()) || calls.Load() != 2 {
		t.Fatal("the background renamed a session the user just named")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, call := range f.calls {
		if call.Method == DeviceSessionRename || call.Method == DeviceSessionSend {
			t.Fatalf("a requested name touched the Agent's input: %+v", call)
		}
	}
}

// A hand-written name is replaced because the user asked, and the result is an automatic name: the background leaves
// it alone while the custom title stands, a later native rename wins, and so does a later rename in the app.
func TestRequestedAgentNameReplacesAManualName(t *testing.T) {
	s, f, calls := namingFixture(t, func(w http.ResponseWriter, r *http.Request) { namingReply(w, "修复 PDF 导出图片") })
	if _, err := s.Rename(context.Background(), RenameParams{MachineID: "server", SessionID: "s1", Params: map[string]any{"title": "我选的名字"}}); err != nil {
		t.Fatal(err)
	}
	manual := f.sessions["server"][0]
	manual.Title, manual.TitleSource, manual.TitleManual = "我选的名字", proto.TitleSourceManual, true
	f.setSessions("server", manual) // the node applied /rename
	if got := s.agentNaming().DisplayName("server", manual); got != "" {
		t.Fatalf("a native custom title was decorated before the request: %q", got)
	}
	if status, body := autoname(t, s, roleFull, "server", "s1"); status != http.StatusOK || body["title"] != "修复 PDF 导出图片" || body["changed"] != true {
		t.Fatalf("answer: %d %v", status, body)
	}
	row := manual
	s.agentNaming().NameRow("server", &row)
	if row.Title != "修复 PDF 导出图片" || row.TitleSource != proto.TitleSourceAuto || row.TitleManual {
		t.Fatalf("row: title=%q source=%q manual=%v", row.Title, row.TitleSource, row.TitleManual)
	}
	if rec := agentNameRecordOf(s, "server", "s1"); rec.Manual || !rec.Requested || rec.RawTitle != "我选的名字" {
		t.Fatalf("ledger: %+v", rec)
	}
	// The background sees a custom title: it neither calls the model nor takes the requested name away.
	if s.agentNaming().TryName(context.Background(), "server", manual, time.Now()) || calls.Load() != 1 || s.agentNaming().DisplayName("server", manual) != "修复 PDF 导出图片" {
		t.Fatal("the background pass dropped or replaced the requested name")
	}
	// A native rename after it wins at once, and the next pass records it as the user's.
	renamed := manual
	renamed.Title = "终端里改的名字"
	f.setSessions("server", renamed)
	if got := s.agentNaming().DisplayName("server", renamed); got != "" {
		t.Fatalf("a later native rename did not win: %q", got)
	}
	if s.agentNaming().TryName(context.Background(), "server", renamed, time.Now()) || calls.Load() != 1 {
		t.Fatal("the background named a session with a custom title")
	}
	if rec := agentNameRecordOf(s, "server", "s1"); !rec.Manual || rec.Requested || rec.Title != "" {
		t.Fatalf("native rename not recorded as the user's: %+v", rec)
	}
	// Asked again, then renamed in the app: the hand-written name is the user's again.
	if status, _ := autoname(t, s, roleFull, "server", "s1"); status != http.StatusOK || s.agentNaming().DisplayName("server", renamed) != "修复 PDF 导出图片" {
		t.Fatalf("second request: %d", status)
	}
	if _, err := s.Rename(context.Background(), RenameParams{MachineID: "server", SessionID: "s1", Params: map[string]any{"title": "又改回手写"}}); err != nil {
		t.Fatal(err)
	}
	plain := renamed
	plain.TitleSource, plain.TitleManual = proto.TitleSourcePrompt, false // before the node applies it
	if rec := agentNameRecordOf(s, "server", "s1"); !rec.Manual || rec.Requested || s.agentNaming().DisplayName("server", plain) != "又改回手写" {
		t.Fatalf("app rename after a requested name: %+v", rec)
	}
}

// A name written by hand while the model is asked is the later wish: it stays, in the app or in the Agent itself.
func TestRequestedAgentNameYieldsToARenameDuringTheCall(t *testing.T) {
	for _, where := range []string{"app", "native"} {
		t.Run(where, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			s, f, _ := namingFixture(t, func(w http.ResponseWriter, r *http.Request) {
				close(started)
				<-release
				namingReply(w, "修复 PDF 导出图片")
			})
			var once sync.Once
			letGo := func() { once.Do(func() { close(release) }) }
			t.Cleanup(letGo)
			type answer struct {
				status int
				body   map[string]any
			}
			done := make(chan answer, 1)
			go func() {
				status, body := autoname(t, s, roleFull, "server", "s1")
				done <- answer{status, body}
			}()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("the model never started")
			}
			row := f.sessions["server"][0]
			if where == "app" {
				if _, err := s.Rename(context.Background(), RenameParams{MachineID: "server", SessionID: "s1", Params: map[string]any{"title": "我选的名字"}}); err != nil {
					t.Fatal(err)
				}
			} else {
				row.Title, row.TitleSource, row.TitleManual = "终端里改的名字", proto.TitleSourceManual, true
				f.setSessions("server", row)
			}
			letGo()
			select {
			case a := <-done:
				if a.status != http.StatusConflict || a.body["code"] != "renamed_meanwhile" || a.body["retryable"] != false {
					t.Fatalf("answer: %d %v", a.status, a.body)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the request never answered")
			}
			want := map[string]string{"app": "我选的名字", "native": ""}[where] // "": the Agent's own custom title shows
			if got := s.agentNaming().DisplayName("server", row); got != want {
				t.Fatalf("the hand-written name was replaced: %q", got)
			}
			if rec := agentNameRecordOf(s, "server", "s1"); rec.Requested {
				t.Fatalf("ledger: %+v", rec)
			}
		})
	}
}

// A runtime that cannot say where its title came from is skipped by the background; the user's request names it.
func TestRequestedAgentNameWithoutProvenance(t *testing.T) {
	s, f, calls := namingFixture(t, func(w http.ResponseWriter, r *http.Request) { namingReply(w, "Fix PDF export images") })
	c := f.sessions["server"][0]
	c.Title, c.TitleSource = "Background job retries", proto.TitleSourceUnknown
	f.setSessions("server", c)
	if s.agentNaming().TryName(context.Background(), "server", c, time.Now()) || calls.Load() != 0 {
		t.Fatal("the background named a title of unknown provenance")
	}
	if status, body := autoname(t, s, roleFull, "server", "s1"); status != http.StatusOK || body["title"] != "Fix PDF export images" {
		t.Fatalf("answer: %d %v", status, body)
	}
	row := c
	s.agentNaming().NameRow("server", &row)
	if row.Title != "Fix PDF export images" || row.TitleSource != proto.TitleSourceAuto {
		t.Fatalf("row: %q %q", row.Title, row.TitleSource)
	}
	c.Title = "Background job retries, part two" // the runtime's own title moved on
	if got := s.agentNaming().DisplayName("server", c); got != "" {
		t.Fatalf("a changed native title kept the old name: %q", got)
	}
}

func TestRequestedAgentNameRefusals(t *testing.T) {
	for _, tc := range []struct {
		name      string
		role, sid string
		prepare   func(t *testing.T, s *Service, f *fakeHub)
		answer    func(http.ResponseWriter, *http.Request)
		status    int
		code      string
		retryable bool
		modelRuns int32
	}{
		{name: "read-only device", role: "readonly", sid: "s1", status: http.StatusForbidden, code: "forbidden"},
		{name: "extension", role: roleExtension, sid: "s1", status: http.StatusForbidden, code: "forbidden"},
		{name: "unknown session", role: roleFull, sid: "gone", status: http.StatusNotFound, code: "not_found"},
		{name: "assistant conversation", role: roleFull, sid: "s1", prepare: func(t *testing.T, s *Service, f *fakeHub) {
			c := f.sessions["server"][0]
			c.Assistant = true
			f.setSessions("server", c)
		}, status: http.StatusBadRequest, code: "assistant_session"},
		{name: "main conversation", role: roleFull, sid: "s1", prepare: func(t *testing.T, s *Service, f *fakeHub) {
			setSettings(t, s, func(v *Settings) { v.Main = "s1" })
		}, status: http.StatusBadRequest, code: "assistant_session"},
		{name: "no model", role: roleFull, sid: "s1", prepare: func(t *testing.T, s *Service, f *fakeHub) {
			f.mu.Lock()
			f.hello.Models.AI, f.hello.Models.TriageAI = ai.Config{}, nil
			f.mu.Unlock()
			s.settingsChanged(context.Background())
		}, status: http.StatusConflict, code: "model_not_configured"},
		{name: "no dialogue", role: roleFull, sid: "s1", prepare: func(t *testing.T, s *Service, f *fakeHub) { f.setItems() },
			status: http.StatusConflict, code: "no_dialogue"},
		{name: "invalid name", role: roleFull, sid: "s1", answer: func(w http.ResponseWriter, r *http.Request) { namingReply(w, "<private-instruction>") },
			status: http.StatusBadGateway, code: "invalid_name", retryable: true, modelRuns: 1},
		{name: "truncated", role: roleFull, sid: "s1", answer: func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"private-instruction"}],"stop_reason":"max_tokens"}`))
		}, status: http.StatusBadGateway, code: "invalid_name", retryable: true, modelRuns: 1},
		{name: "provider error", role: roleFull, sid: "s1", answer: func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("private-provider-token private-instruction"))
		}, status: http.StatusBadGateway, code: "model_failed", retryable: true, modelRuns: 1},
		{name: "items unreadable", role: roleFull, sid: "s1", prepare: func(t *testing.T, s *Service, f *fakeHub) {
			f.mu.Lock()
			f.itemsFail = 2
			f.mu.Unlock()
		}, status: http.StatusBadGateway, code: "dialogue_unavailable", retryable: true},
		{name: "ledger write", role: roleFull, sid: "s1", prepare: func(t *testing.T, s *Service, f *fakeHub) {
			base := s.store()
			s.setStore(func() Store {
				return &storeOver{Store: base, putSetting: func(ctx context.Context, key string, v any) error {
					if key == agentnaming.LedgerKey {
						return errors.New("synthetic ledger write failure")
					}
					return base.PutSetting(ctx, key, v)
				}}
			})
		}, status: http.StatusInternalServerError, code: "save_failed", retryable: true, modelRuns: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer := tc.answer
			if answer == nil {
				answer = func(w http.ResponseWriter, r *http.Request) { namingReply(w, "Fix export") }
			}
			s, f, calls := namingFixture(t, answer)
			var mu sync.Mutex
			var lines []string
			s.logf = func(format string, args ...any) {
				mu.Lock()
				defer mu.Unlock()
				lines = append(lines, fmt.Sprintf(format, args...))
			}
			if tc.prepare != nil {
				tc.prepare(t, s, f)
			}
			status, body := autoname(t, s, tc.role, "server", tc.sid)
			if status != tc.status || body["code"] != tc.code || body["retryable"] != tc.retryable || body["error"] == "" || body["title"] != nil {
				t.Fatalf("answer: %d %v, want %d %s retryable=%v", status, body, tc.status, tc.code, tc.retryable)
			}
			if text, _ := body["error"].(string); strings.Contains(text, "private-") || strings.Contains(text, "assistant-agent_naming.") {
				t.Fatalf("error text leaks or is not localized: %q", text)
			}
			if calls.Load() != tc.modelRuns {
				t.Fatalf("model calls: %d, want %d", calls.Load(), tc.modelRuns)
			}
			mu.Lock()
			log := strings.Join(lines, "\n")
			mu.Unlock()
			if strings.Contains(log, "private-") {
				t.Fatalf("unsafe failure log: %s", log)
			}
			// A failed request is not a background failure: no counter, no cooldown, no name.
			if rec := agentNameRecordOf(s, "server", tc.sid); rec.Failures != 0 || !rec.NextAttempt.IsZero() || rec.Title != "" || rec.Requested {
				t.Fatalf("a refused request changed the ledger: %+v", rec)
			}
			if got := s.agentNaming().DisplayName("server", f.sessions["server"][0]); got != "" {
				t.Fatalf("a refused request changed the name: %q", got)
			}
			if tc.code == "forbidden" && strings.Contains(strings.Join(lines, "\n"), "assistant-agent_naming.") {
				t.Fatalf("error text is not localized: %v", body)
			}
		})
	}
}

func TestRequestedAgentNameTimesOut(t *testing.T) {
	before := agentnaming.SetNamingTimeout(50 * time.Millisecond)
	t.Cleanup(func() { agentnaming.SetNamingTimeout(before) })
	release := make(chan struct{})
	s, _, _ := namingFixture(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	t.Cleanup(func() { close(release) }) // after the fixture's: it runs before the model's server waits for its handlers
	status, body := autoname(t, s, roleFull, "server", "s1")
	if status != http.StatusGatewayTimeout || body["code"] != "timeout" || body["retryable"] != true {
		t.Fatalf("answer: %d %v", status, body)
	}
}

// Requests for one session that arrive while its call is out share it: one model call, the same answer for each.
func TestRequestedAgentNameRunsOncePerSession(t *testing.T) {
	started, release := make(chan struct{}, 16), make(chan struct{})
	s, f, calls := namingFixture(t, func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
		namingReply(w, "修复 PDF 导出图片")
	})
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	t.Cleanup(letGo) // a failed run must not leave the model's server waiting for its handlers
	other := f.sessions["server"][0]
	other.SessionID = "s2"
	f.setSessions("server", f.sessions["server"][0], other)
	const waiting = 6
	type answer struct {
		status int
		body   map[string]any
	}
	answers := make(chan answer, waiting+1)
	ask := func(sid string) {
		status, body := autoname(t, s, roleFull, "server", sid)
		answers <- answer{status, body}
	}
	// Release the model only after all six callers have joined its outstanding request.
	admitted := make(chan struct{}, waiting)
	s.agentNaming().OnRequestJoined(func() { admitted <- struct{}{} })
	go ask("s1")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the model never started")
	}
	for range waiting - 1 {
		go ask("s1")
	}
	for range waiting {
		select {
		case <-admitted:
		case <-time.After(5 * time.Second):
			t.Fatal("a request never reached the shared call")
		}
	}
	s.agentNaming().OnRequestJoined(nil)
	// Another session has its own model call; this one still has only one caller.
	go ask("s2")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("another session waited for this one's call")
	}
	letGo()
	for range waiting + 1 {
		select {
		case a := <-answers:
			if a.status != http.StatusOK || a.body["title"] != "修复 PDF 导出图片" {
				t.Fatalf("answer: %d %v", a.status, a.body)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a request never answered")
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("model calls: %d, want one per session", calls.Load())
	}
}

// With the fleet on, the name is on the list the hub is told before the request is answered (the apps' session
// update), a custom title's row says the name is automatic, and the assistant's own conversations are refused.
func TestRequestedAgentNameUpdatesTheSessionList(t *testing.T) {
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { namingReply(w, "修复 PDF 导出图片") }))
	t.Cleanup(model.Close)
	f := newFakeHub()
	f.ownModels = true
	f.hello.Models.TriageAI = &ai.Config{BaseURL: model.URL, APIKey: "fixture", Model: "sorting", ReasoningEffort: "off"}
	// The transcript is read through the hub's device call, as every node method the manager does not answer itself.
	f.sessions["mac"] = nil
	f.items = []proto.Item{{Seq: 1, Role: "user", Kind: proto.KindText, Text: "修复 PDF 导出时丢失图片的问题。"}, {Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "正在检查导出图片的路径。"}}
	d := newFleetDevs()
	d.add("mac", "Mac")
	st := newFleetMem()
	ft := &fleetTest{t: t, s: New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t), Devices: d}), d: d, f: f, st: st}
	m, ok := ft.s.fleetMachine("mac")
	if !ok {
		t.Fatal("no machine")
	}
	ft.sessions("mac",
		proto.Session{SessionID: "custom", Title: "我选的名字", TitleSource: proto.TitleSourceManual, TitleManual: true, Cwd: "/work/example-project", Status: proto.StatusIdle},
		proto.Session{SessionID: "own", Title: "Persona", TitleSource: proto.TitleSourcePrompt, Cwd: m.assistantCwd(), Status: proto.StatusIdle})
	titleOf := func(id string) (proto.Session, bool) {
		for _, c := range ft.lastList("mac") {
			if c.SessionID == id {
				return c, true
			}
		}
		return proto.Session{}, false
	}
	if c, ok := titleOf("custom"); !ok || c.Title != "我选的名字" || c.TitleSource != proto.TitleSourceManual {
		t.Fatalf("list before: %+v %v", c, ok)
	}
	if status, body := autoname(t, ft.s, roleFull, "mac", "own"); status != http.StatusBadRequest || body["code"] != "assistant_session" {
		t.Fatalf("assistant conversation: %d %v", status, body)
	}
	if status, body := autoname(t, ft.s, roleFull, "nowhere", "custom"); status != http.StatusNotFound || body["code"] != "not_found" {
		t.Fatalf("unknown machine: %d %v", status, body)
	}
	if status, body := autoname(t, ft.s, roleFull, "mac", "custom"); status != http.StatusOK || body["title"] != "修复 PDF 导出图片" || body["changed"] != true {
		t.Fatalf("answer: %d %v", status, body)
	}
	// No waiting: the list was told before the answer.
	c, ok := titleOf("custom")
	if !ok || c.Title != "修复 PDF 导出图片" || c.TitleSource != proto.TitleSourceAuto || c.TitleManual {
		t.Fatalf("list after: title=%q source=%q manual=%v found=%v", c.Title, c.TitleSource, c.TitleManual, ok)
	}
	if own, _ := titleOf("own"); own.Title == "修复 PDF 导出图片" {
		t.Fatal("the assistant's conversation was named")
	}
	for _, call := range d.callsTo("mac", assistantwire.DeviceSessionRename) {
		t.Fatalf("a requested name was sent to the node: %s", call)
	}
}

func TestAgentNameUsesHerdrTabAndProtectsManualRename(t *testing.T) {
	s, f, calls := namingFixture(t, func(w http.ResponseWriter, _ *http.Request) { namingReply(w, "Fix export") })
	ctx := context.Background()
	interval, limit := 1, 3
	setSettings(t, s, func(v *Settings) {
		v.AgentAutoNamingIntervalHours, v.AgentAutoNamingMax = &interval, &limit
	})
	c := f.sessions["server"][0]
	c.SpaceKind, c.SlotID, c.SlotName = "herdr", "w1:t1", "agent-1"
	f.sessions["server"][0] = c
	if err := s.store().PutSetting(ctx, agentprefs.AgentsUseHerdrTabNameKeyForTest, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if !s.agentNaming().TryName(ctx, "server", c, now) || calls.Load() != 1 || len(f.sends) != 1 {
		t.Fatalf("automatic tab rename: calls = %d, sends = %v", calls.Load(), f.sends)
	}
	params := f.sends[0]["rename"].(map[string]any)
	if params["tab_name"] != "Fix export" || params["title"] != nil || params["expected_tab_name"] != "agent-1" || params["tab_id"] != c.SlotID {
		t.Fatalf("wrong rename request: %v", params)
	}
	if name := s.agentNaming().DisplayName("server", c); name != "" {
		t.Fatalf("automatic tab rename also wrote a separate title %q", name)
	}
	// First the node reports the automatic name, then the owner gives the tab another name in herdr.
	c.SlotName = "Fix export"
	s.agentNaming().TryName(ctx, "server", c, now)
	c.SlotName = "My export work"
	c.UpdatedAt = now.Add(2 * time.Hour)
	c.SetOutputTokens(int(c.OutputTokensValue()) + 1)
	f.sessions["server"][0] = c
	if s.agentNaming().TryName(ctx, "server", c, c.UpdatedAt) || calls.Load() != 1 {
		t.Fatal("renamed an owner-named tab")
	}
	if rec := s.agentNaming().LedgerRecord(agentnaming.Key("server", c.SessionID)); !rec.ManualTab {
		t.Fatalf("manual tab rename was not recorded: %+v", rec)
	}
}

// The tab rename is a device call whose reply the node's reader loop reads; that loop also names every session row it
// is sent (agentDisplay, which takes the naming lock), so the lock must not be held while the call waits (#11752).
func TestAgentNameTabRenameDoesNotHoldTheNamingLock(t *testing.T) {
	s, f, _ := namingFixture(t, func(w http.ResponseWriter, _ *http.Request) { namingReply(w, "Fix export") })
	ctx := context.Background()
	c := f.sessions["server"][0]
	c.SpaceKind, c.SlotID, c.SlotName = "herdr", "w1:t1", "agent-1"
	f.sessions["server"][0] = c
	if err := s.store().PutSetting(ctx, agentprefs.AgentsUseHerdrTabNameKeyForTest, true); err != nil {
		t.Fatal(err)
	}
	held := false
	f.onRename = func() {
		held = held || s.agentNaming().NamingLockHeld()
	}
	if !s.agentNaming().TryName(ctx, "server", c, time.Now()) || len(f.sends) != 1 {
		t.Fatalf("no tab rename: sends = %v", f.sends)
	}
	if held {
		t.Fatal("the naming lock was held across the tab rename call")
	}
	if rec := s.agentNaming().LedgerRecord(agentnaming.Key("server", c.SessionID)); rec.TabName != "Fix export" || rec.LastFailure != "" {
		t.Fatalf("the rename was not recorded: %+v", rec)
	}
}

func TestAgentNameDoesNotOverwriteTabRenamedDuringNaming(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	s, f, _ := namingFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		namingReply(w, "Fix export")
	})
	ctx := context.Background()
	if err := s.store().PutSetting(ctx, agentprefs.AgentsUseHerdrTabNameKeyForTest, true); err != nil {
		t.Fatal(err)
	}
	c := f.sessions["server"][0]
	c.SpaceKind, c.SlotID, c.SlotName = "herdr", "w1:t1", "agent-1"
	f.sessions["server"][0] = c
	done := make(chan bool, 1)
	go func() { done <- s.agentNaming().TryName(ctx, "server", c, time.Now()) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("automatic naming did not call the model")
	}
	f.mu.Lock()
	f.sessions["server"][0].SlotName = "My export work"
	f.mu.Unlock()
	close(release)
	if !<-done || len(f.sends) != 0 {
		t.Fatalf("owner's tab rename lost: %v", f.sends)
	}
}

func TestFeishuAgentsCardHerdrSessionNames(t *testing.T) {
	needsLarkLayer(t) // the chat is the lark module's
	f := newFakeHub().withMachine()
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) { return map[string]any{"message_id": "om_agents"}, nil })
	s := newTestService(t, f)
	ctx := context.Background()
	row := proto.Session{SessionID: "s1", Title: "CLI session name", SpaceKind: "herdr", SlotID: "w1:t1", SlotName: "Export work",
		State: proto.StateWorking, Status: proto.StatusWorking, UpdatedAt: time.Now()}
	for _, tc := range []struct {
		name, title, tab, primary, secondary string
		on                                   bool
	}{
		{"off", row.Title, row.SlotName, row.Title, "", false},
		{"on", row.Title, row.SlotName, row.SlotName, row.Title, true},
		{"next inventory", row.Title, "Owner's new name", "Owner's new name", row.Title, true},
		{"prompt with path", "user@host: /workspace", row.SlotName, row.SlotName, "", false},
		{"prompt without space", "user@host:~/workspace", row.SlotName, row.SlotName, "", false},
		{"empty title", "", row.SlotName, row.SlotName, "", false},
		{"no tab", row.Title, "", row.Title, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := s.store().PutSetting(ctx, agentprefs.AgentsUseHerdrTabNameKeyForTest, tc.on); err != nil {
				t.Fatal(err)
			}
			c := row
			c.Title, c.SlotName = tc.title, tc.tab
			f.sessions["server"] = []proto.Session{c}
			body, fallback := botCommandCard(t, s, f, &FeishuFeatures{Agents: true}, "om_agents_"+tc.name, "/agents")
			if !strings.Contains(body, "**"+tc.primary+"**") || !strings.Contains(fallback, tc.primary) {
				t.Fatalf("primary %q missing: %s\n%s", tc.primary, body, fallback)
			}
			if tc.secondary != "" && !strings.Contains(body, `\n`+tc.secondary) {
				t.Fatalf("secondary %q missing: %s", tc.secondary, body)
			}
			if tc.secondary == "" && tc.title != "" && tc.title != tc.primary && strings.Contains(body, tc.title) {
				t.Fatalf("fallback still shows prompt: %s", body)
			}
		})
	}
}

// The actual assistant catalog includes the narrow write, never the coding Agents' catalog. Only two ids are accepted.
func TestAgentAutonameToolCatalog(t *testing.T) {
	s := newFleetTest(t).s
	found := false
	for _, tool := range s.Tools(context.Background()) {
		if tool.Name != "agent_autoname" {
			continue
		}
		found = true
		var schema struct {
			Required             []string        `json:"required"`
			Properties           map[string]any  `json:"properties"`
			AdditionalProperties json.RawMessage `json:"additionalProperties"`
		}
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(schema.Required, []string{"machine", "session_id"}) || len(schema.Properties) != 2 || string(schema.AdditionalProperties) != "false" {
			t.Fatalf("the narrow schema: %s", tool.InputSchema)
		}
		for _, forbidden := range []string{"url", "headers", "token", "arguments", "title"} {
			if _, ok := schema.Properties[forbidden]; ok {
				t.Fatalf("credential or arbitrary input %q is accepted: %s", forbidden, tool.InputSchema)
			}
		}
		if !strings.Contains(tool.Description, "confirm this write on the phone every time") {
			t.Fatalf("the confirmation contract: %s", tool.Description)
		}
	}
	if !found || slices.Contains(agentToolNames, "agent_autoname") {
		t.Fatalf("assistant=%v, agent=%v", found, agentToolNames)
	}
	for _, tool := range s.sessionMCPTools(context.Background(), "mac", "task-agent", false, false) {
		if tool.Name == "agent_autoname" {
			t.Fatal("a coding Agent's catalog offers the assistant-only write")
		}
	}
}

func autonameToolFixture(t *testing.T, reply string) *fleetTest {
	t.Helper()
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { namingReply(w, reply) }))
	t.Cleanup(model.Close)
	ft := newFleetTest(t)
	ft.d.add("personal", "Personal")
	ft.f.hello.Assistant.MachineID = "personal"
	ft.f.hello.Assistant.Machines = []string{"personal", "mac"}
	ft.f.ownModels = true
	ft.f.hello.Models.TriageAI = &ai.Config{BaseURL: model.URL, APIKey: "fixture", Model: "sorting", ReasoningEffort: "off"}
	ft.f.sessions["mac"] = nil // the node reads the transcript through the hub
	ft.f.items = []proto.Item{{Seq: 1, Role: "user", Kind: proto.KindText, Text: "修复 PDF 导出时丢失图片的问题。"}, {Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "正在检查导出图片的路径。"}}
	ft.sessions("mac",
		proto.Session{SessionID: "target-agent", Agent: "claude", Title: "Claude Code", TitleSource: proto.TitleSourceManual, Cwd: "/work/pdf-export-project", TitleManual: true, Status: proto.StatusIdle})
	ft.d.setSessions("personal", []proto.Session{{SessionID: "assistant-conversation", Agent: "claude", Title: "Persona", Cwd: "/home/u/.persona/assistant", Status: proto.StatusIdle}})
	return ft
}

func autonameToolResult(t *testing.T, s *Service, allow bool, args string) (proto.ToolResult, *proto.Interaction) {
	t.Helper()
	cards := make(chan *proto.Interaction, 1)
	go func() {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) { // sleep-ok: pendingQuestions exposes no signal for a card written by the tool goroutine
			if pending := s.pendingQuestions(); len(pending) == 1 {
				raw, _ := json.Marshal(proto.Resolution{Allow: &allow})
				if _, err := s.Action(context.Background(), Action{Op: "answer", InteractionID: pending[0].ID, Answer: raw}); err != nil {
					t.Error(err)
					cards <- nil
					return
				}
				cards <- &pending[0]
				return
			}
		}
		t.Error("no confirmation card")
		cards <- nil
	}()
	res := s.mcpCall(context.Background(), "personal", "assistant-conversation", "agent_autoname", json.RawMessage(args), true)
	var card *proto.Interaction
	select {
	case card = <-cards:
	case <-time.After(6 * time.Second):
		t.Fatal("the call did not ask for confirmation")
	}
	if card == nil {
		t.Fatal("the confirmation was not answered")
	}
	return res, card
}

// The normal assistant path confirms, then uses the same naming request and publishes the same automatic row. A
// refused call never reaches the model; every allowed call asks again rather than creating a standing permission.
func TestAgentAutonameToolConfirmsAndUsesTheSharedRequest(t *testing.T) {
	ft := autonameToolFixture(t, "修复 PDF 导出图片")
	args := `{"machine":"mac","session_id":"target-agent"}`
	res, card := autonameToolResult(t, ft.s, false, args)
	if res.IsError || len(res.Content) != 1 || !strings.Contains(res.Content[0].Text, "declined") || card.ToolName != "agent_autoname" ||
		card.SessionID != "assistant-conversation" || !strings.Contains(card.Summary, "pdf-export-project") {
		t.Fatalf("declined: %+v, card %+v", res, card)
	}
	if rec := agentNameRecordOf(ft.s, "mac", "target-agent"); rec.Title != "" || rec.Requested {
		t.Fatalf("a declined call changed the title: %+v", rec)
	}
	res, card = autonameToolResult(t, ft.s, true, args)
	var answer map[string]any
	if err := json.Unmarshal([]byte(res.Content[0].Text), &answer); err != nil || res.IsError || answer["title"] != "修复 PDF 导出图片" || answer["title_source"] != "auto" || answer["changed"] != true {
		t.Fatalf("allowed: %s, %+v, %v", res.Content[0].Text, res, err)
	}
	var input map[string]string
	if err := json.Unmarshal(card.ToolInput, &input); err != nil || len(input) != 2 || input["machine"] != "mac" || input["session_id"] != "target-agent" {
		t.Fatalf("only the scoped ids are on the card: %s", card.ToolInput)
	}
	row, ok := ft.s.listedSession("mac", "target-agent")
	if !ok || row.Title != "修复 PDF 导出图片" || row.TitleSource != proto.TitleSourceAuto || row.TitleManual {
		t.Fatalf("list row: %+v, %v", row, ok)
	}
	if !agentNameRecordOf(ft.s, "mac", "target-agent").Requested {
		t.Fatal("the shared ledger was not written")
	}
	res, _ = autonameToolResult(t, ft.s, true, args)
	if !res.IsError && len(ft.s.pendingQuestions()) != 0 {
		t.Fatal("an allowed call did not consume its one confirmation")
	}
	for _, call := range ft.d.callsTo("mac", assistantwire.DeviceSessionRename) {
		t.Fatalf("the tool typed into the Agent: %s", call)
	}
}

func TestAgentAutonameToolRefusesBeforeConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name, args, want string
	}{
		{"unknown fields including credentials", `{"machine":"mac","session_id":"target-agent","url":"http://example.invalid","token":"private-token"}`, "unknown field"},
		{"session prefix", `{"machine":"mac","session_id":"target-a"}`, "full machine and session ids"},
		{"machine missing", `{"session_id":"target-agent"}`, "full machine and session ids"},
		{"assistant conversation", `{"machine":"mac","session_id":"assistant-conversation"}`, "not a coding agent"},
		{"unknown session", `{"machine":"mac","session_id":"no-such-agent"}`, "no agent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ft := autonameToolFixture(t, "修复 PDF 导出图片")
			if tc.name == "assistant conversation" {
				m, _ := ft.s.fleetMachine("personal")
				ft.d.setSessions("mac", append(ft.d.machines["mac"].sessions,
					proto.Session{SessionID: "own-conversation", Agent: "claude", Title: "Persona", Cwd: m.assistantCwd(), Status: proto.StatusIdle}))
				tc.args = `{"machine":"mac","session_id":"own-conversation"}`
			}
			res := ft.s.mcpCall(context.Background(), "personal", "assistant-conversation", "agent_autoname", json.RawMessage(tc.args), true)
			if !res.IsError || !strings.Contains(res.Content[0].Text, tc.want) || strings.Contains(res.Content[0].Text, "private-token") {
				t.Fatalf("answer: %+v", res)
			}
			if len(ft.s.pendingQuestions()) != 0 {
				t.Fatal("a refused call asked for confirmation")
			}
			if rec := agentNameRecordOf(ft.s, "mac", "target-agent"); rec.Title != "" {
				t.Fatalf("a refused call renamed: %+v", rec)
			}
		})
	}
}

func TestAgentAutonameToolReturnsTheSharedCodedFailure(t *testing.T) {
	ft := autonameToolFixture(t, "unused")
	ft.f.setItems()
	res, _ := autonameToolResult(t, ft.s, true, `{"machine":"mac","session_id":"target-agent"}`)
	var answer map[string]any
	if err := json.Unmarshal([]byte(res.Content[0].Text), &answer); err != nil || res.IsError || answer["ok"] != false || answer["code"] != "no_dialogue" || answer["retryable"] != false || answer["error"] == "" {
		t.Fatalf("refusal: %+v, %v", res, err)
	}
}

// An ordinary coding Agent cannot claim to be the assistant, even by calling the tool directly. The machine check
// happens before the naming request, so there is no confirmation or title write.
func TestAgentAutonameToolRefusesAnOrdinaryAgent(t *testing.T) {
	ft := autonameToolFixture(t, "修复 PDF 导出图片")
	res := ft.s.mcpCall(context.Background(), "mac", "target-agent", "agent_autoname",
		json.RawMessage(`{"machine":"mac","session_id":"target-agent"}`), true)
	if !res.IsError || len(ft.s.pendingQuestions()) != 0 || agentNameRecordOf(ft.s, "mac", "target-agent").Title != "" {
		t.Fatalf("the ordinary Agent was authorized: %+v", res)
	}
	if got := ft.s.agentNaming().DisplayName("mac", proto.Session{SessionID: "target-agent"}); got != "" {
		t.Fatalf("title: %q", got)
	}
}
