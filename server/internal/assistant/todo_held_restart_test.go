//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

// Item 14 of #12216: held todo.changed events (created, updated, deleted) survive a manager restart,
// are delivered once their verdict becomes todoShown, are dropped once todoHidden, and do not replay
// on a subsequent restart.
func TestHeldTodoChangedSurvivesManagerRestart(t *testing.T) {
	health := identity.HealthDir("/home/owner")
	for _, healthSpace := range []bool{false, true} {
		name := "main space"
		if healthSpace {
			name = "health space"
		}
		t.Run(name, func(t *testing.T) {
			st := newHeldRestartStore()
			e := newTodoEventEnv(t, st)
			e.sessions("server", scopeListed()...)

			// Baseline: two existing ordinary to-dos already told to extensions.
			updated := e.create("Old update title")
			deleted := e.create("Soon deleted")
			if got := e.settle(); len(got) != 2 {
				t.Fatalf("baseline created = %+v, want 2", got)
			}

			// Now make three untold changes (unlisted runs with no saved cwd): created, updated, deleted.
			created := e.create("New untold task")
			e.linkUnlisted(created.ID, "server", "u_create")

			e.linkUnlisted(updated.ID, "server", "u_update")
			e.must("PATCH", "/api/v1/todos/"+updated.ID, `{"title":"Renamed after untold"}`)

			e.linkUnlisted(deleted.ID, "server", "u_delete")
			e.must("DELETE", "/api/v1/todos/"+deleted.ID, "")

			if got := e.settle(); len(got) != 0 {
				t.Fatalf("told while untold = %+v, want none", got)
			}
			var persisted []savedTodoChanged
			if ok, err := st.Setting(context.Background(), todoChangedHeldKey, &persisted); err != nil || !ok || len(persisted) != 3 {
				t.Fatalf("persisted todo.changed = (%v, %v, %d), want 3", ok, err, len(persisted))
			}

			// Simulate a manager restart over the same durable store.
			restarted := newTodoEventEnv(t, st)
			restarted.sessions("server", scopeListed()...)
			restarted.s.recoverHeldTodoWork(context.Background())

			// Still unlisted: advancing the retry delay must not emit or drop anything.
			restarted.clock.advance(todoRetryAfter)
			if got := restarted.told(); len(got) != 0 {
				t.Fatalf("after restart while still untold = %+v, want none", got)
			}

			// Reveal all three runs in either main space or health space, then advance the next retry delay.
			cwd := "/home/owner/errands"
			if healthSpace {
				cwd = health
			}
			restarted.sessions("server", append(scopeListed(),
				scopeSession("u_create", "Create run", cwd),
				scopeSession("u_update", "Update run", cwd),
				scopeSession("u_delete", "Delete run", cwd),
			)...)
			restarted.clock.advance(todoRetryDelay(1))
			got := restarted.told()

			if healthSpace {
				if len(got) != 0 {
					t.Fatalf("health space after restart = %+v, want none", got)
				}
			} else {
				byID := map[string]assistantwire.TodoChangedEvent{}
				for _, ev := range got {
					c := changedOf(t, ev)
					byID[c.ID.String()] = c
				}
				if len(byID) != 3 {
					t.Fatalf("main space after restart = %+v, want 3 events", got)
				}
				if c := byID[created.ID]; c.What != assistantwire.TodoCreated || c.Title != "New untold task" {
					t.Errorf("created after restart = %+v", c)
				}
				if c := byID[updated.ID]; c.What != assistantwire.TodoUpdated || c.Title != "Renamed after untold" {
					t.Errorf("updated after restart = %+v", c)
				}
				if c := byID[deleted.ID]; c.What != assistantwire.TodoDeleted || c.Title != "Soon deleted" {
					t.Errorf("deleted after restart = %+v", c)
				}
			}

			// Persisted list must be cleared once resolved, and a second restart must not replay anything.
			persisted = nil
			if _, err := st.Setting(context.Background(), todoChangedHeldKey, &persisted); err != nil || len(persisted) != 0 {
				t.Fatalf("persisted todo.changed after resolve = (%v, %+v), want empty", err, persisted)
			}
			again := newTodoEventEnv(t, st)
			again.sessions("server", append(scopeListed(),
				scopeSession("u_create", "Create run", cwd),
				scopeSession("u_update", "Update run", cwd),
				scopeSession("u_delete", "Delete run", cwd),
			)...)
			again.s.recoverHeldTodoWork(context.Background())
			again.clock.advance(todoRetryAfter)
			if replay := again.told(); len(replay) != 0 {
				t.Fatalf("second restart replayed events = %+v, want none", replay)
			}
		})
	}
}

// Item 14 of #12216: held todo.decision and leader.report notices survive a manager restart even when
// todos have not yet been loaded before recovery/release; ordering is preserved, hidden verdicts drop
// them, and resolved notices are cleared from storage.
func TestHeldTodoDecisionAndLeaderReportSurviveManagerRestart(t *testing.T) {
	health := identity.HealthDir("/home/owner")
	for _, healthSpace := range []bool{false, true} {
		name := "main space"
		if healthSpace {
			name = "health space"
		}
		t.Run(name, func(t *testing.T) {
			st := newHeldRestartStore()
			e := newTodoEventEnv(t, st)
			e.sessions("server", scopeListed()...)

			td := e.create("Confirm the schedule")
			e.linkUnlisted(td.ID, "server", "u_dec")
			if got := e.settle(); len(got) != 0 {
				t.Fatalf("initial settle while untold = %+v, want none", got)
			}

			// Emit two decisions (to verify order) and a leader.report for the untold to-do.
			w1 := e.do("POST", "/api/v1/todos/"+td.ID+"/decisions", `{"question":"First?","choice":"A","source":"manual"}`)
			w2 := e.do("POST", "/api/v1/todos/"+td.ID+"/decisions", `{"question":"Second?","choice":"B","source":"manual"}`)
			if w1.Code != http.StatusOK || w2.Code != http.StatusOK {
				t.Fatalf("decisions failed: %d / %d", w1.Code, w2.Code)
			}
			e.s.todoQueue(todoNotice{
				event: assistantwire.EventLeaderReport,
				params: assistantwire.LeaderReportEvent{
					Leader: "conv1",
					Todo:   td.ID,
					Kind:   assistantwire.LeaderReached,
					Text:   "Schedule confirmed",
				},
			})
			if got := e.told(); len(got) != 0 {
				t.Fatalf("notices while untold = %+v, want none", got)
			}
			var persisted []savedTodoNotice
			if ok, err := st.Setting(context.Background(), todoNoticesHeldKey, &persisted); err != nil || !ok || len(persisted) != 3 {
				t.Fatalf("persisted notices = (%v, %v, %d), want 3", ok, err, len(persisted))
			}

			// Restart without calling ensureTodosLoaded first, and clear held todo.changed so
			// recoverHeldTodoWork exercises loading todos on demand inside todoDecisionVerdict.
			if err := st.PutSetting(context.Background(), todoChangedHeldKey, []savedTodoChanged{}); err != nil {
				t.Fatal(err)
			}
			restarted := newTodoEventEnv(t, st)
			restarted.sessions("server", scopeListed()...)
			restarted.s.recoverHeldTodoWork(context.Background())

			// Still unlisted: must stay held (not dropped as missing todo!).
			restarted.clock.advance(todoRetryAfter)
			if got := restarted.told(); len(got) != 0 {
				t.Fatalf("after restart while still untold = %+v, want none", got)
			}
			persisted = nil
			if ok, err := st.Setting(context.Background(), todoNoticesHeldKey, &persisted); err != nil || !ok || len(persisted) != 3 {
				t.Fatalf("persisted notices still untold = (%v, %v, %d), want 3", ok, err, len(persisted))
			}

			// Reveal run outside or inside health, then advance retry timer.
			cwd := "/home/owner/schedule"
			if healthSpace {
				cwd = health
			}
			restarted.sessions("server", append(scopeListed(), scopeSession("u_dec", "Schedule", cwd))...)
			restarted.clock.advance(todoRetryDelay(1))
			got := restarted.told()

			if healthSpace {
				if len(got) != 0 {
					t.Fatalf("health space notices after restart = %+v, want none", got)
				}
			} else {
				if len(got) != 3 {
					t.Fatalf("main space notices after restart = %+v, want 3", got)
				}
				var d1, d2 assistantwire.TodoDecisionEvent
				var lr assistantwire.LeaderReportEvent
				if got[0].name != assistantwire.EventTodoDecision || json.Unmarshal(got[0].raw, &d1) != nil || d1.Decision.Question != "First?" {
					t.Errorf("event 0 = %s %s, want First? decision", got[0].name, got[0].raw)
				}
				if got[1].name != assistantwire.EventTodoDecision || json.Unmarshal(got[1].raw, &d2) != nil || d2.Decision.Question != "Second?" {
					t.Errorf("event 1 = %s %s, want Second? decision", got[1].name, got[1].raw)
				}
				if got[2].name != assistantwire.EventLeaderReport || json.Unmarshal(got[2].raw, &lr) != nil || lr.Todo != td.ID || lr.Text != "Schedule confirmed" {
					t.Errorf("event 2 = %s %s, want leader.report", got[2].name, got[2].raw)
				}
			}

			// Storage cleared; a second restart must not replay anything.
			persisted = nil
			if _, err := st.Setting(context.Background(), todoNoticesHeldKey, &persisted); err != nil || len(persisted) != 0 {
				t.Fatalf("persisted notices after resolve = (%v, %+v), want empty", err, persisted)
			}
			again := newTodoEventEnv(t, st)
			again.sessions("server", append(scopeListed(), scopeSession("u_dec", "Schedule", cwd))...)
			again.s.recoverHeldTodoWork(context.Background())
			again.clock.advance(todoRetryAfter)
			if replay := again.told(); len(replay) != 0 {
				t.Fatalf("second restart replayed notices = %+v, want none", replay)
			}
		})
	}
}

// Item 14 of #12216: held task outcome lines survive a manager restart and are written to the
// knowledge-base project timeline once told outside the health space, dropped once told inside it,
// and not duplicated on a second restart.
func TestHeldOutcomeLineSurvivesManagerRestart(t *testing.T) {
	health := identity.HealthDir("/home/owner")
	for _, healthSpace := range []bool{false, true} {
		name := "main space"
		if healthSpace {
			name = "health space"
		}
		t.Run(name, func(t *testing.T) {
			st := newHeldRestartStore()
			kbDir := t.TempDir()
			newSvc := func(f *fakeHub) *Service {
				f.mu.Lock()
				if f.hello.KB == nil {
					f.hello.KB = &KBSettings{}
				}
				f.mu.Unlock()
				s := withSettings(t, f, New(Options{
					Hub:   f,
					Store: func() Store { return st },
					Logf:  testLogf(t),
					KB:    &knowledge.Options{Dir: kbDir},
				}))
				t.Cleanup(s.knowledge.End)
				return s
			}

			f1 := newFakeHub().withMachine()
			f1.setSessions("box", proto.Session{SessionID: "s1", Title: "Fix login", Cwd: "/code/weather/ios"})
			f1.setItems(proto.Item{Kind: proto.KindText, Role: "assistant", Text: outcomeReply})
			f1.outcome = `{"outcome":"Fixed landscape login crash","links":["https://github.com/o/weather/pull/12"]}`
			s1 := newSvc(f1)
			fakeOutcomeTimers(s1)

			if _, err := kbEng(t, s1).Apply(kb.KindProject, "Weather App", kb.Update{Dirs: []string{"box:/code/weather"}}); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			todo, err := s1.createTodo(ctx, "Fix landscape login crash", "Notes", "conv1", "")
			if err != nil {
				t.Fatal(err)
			}
			if err := s1.linkTodoAgent(ctx, todo.ID, "box", "s1", "Fix login", "/code/weather/ios", "claude"); err != nil {
				t.Fatal(err)
			}
			// conv1 is never noted and not listed on server -> todoUntold.
			f1.setSessions("server")
			s1.recordTaskOutcome(todoNow(s1, todo.ID), time.Now().UTC())

			if log := kbEng(t, s1).Store.Log("weather-app", 10); len(log) != 0 {
				t.Fatalf("timeline while untold = %q, want empty", log)
			}
			var persisted []savedOutcomeLine
			if ok, err := st.Setting(ctx, outcomeLinesHeldKey, &persisted); err != nil || !ok || len(persisted) != 1 {
				t.Fatalf("persisted outcome lines = (%v, %v, %d), want 1", ok, err, len(persisted))
			}

			// Restart manager over the same store and KB directory (close old KB lock first, as a real restart does).
			s1.knowledge.End()
			f2 := newFakeHub().withMachine()
			f2.setSessions("box", proto.Session{SessionID: "s1", Title: "Fix login", Cwd: "/code/weather/ios"})
			f2.setSessions("server") // still unlisted
			s2 := newSvc(f2)
			timers2 := fakeOutcomeTimers(s2)
			s2.recoverHeldTodoWork(ctx)

			if n := timers2.fire(); n != 1 {
				t.Fatalf("first retry after restart = %d, want 1", n)
			}
			if log := kbEng(t, s2).Store.Log("weather-app", 10); len(log) != 0 {
				t.Fatalf("timeline after restart while still untold = %q, want empty", log)
			}

			conv1 := proto.Session{SessionID: "conv1", Title: "Persona", Assistant: true}
			if healthSpace {
				conv1.Cwd, conv1.Space = health, SpaceHealth
			}
			f2.setSessions("server", conv1)
			if n := timers2.fire(); n != 1 {
				t.Fatalf("retry once told = %d, want 1", n)
			}
			log := kbEng(t, s2).Store.Log("weather-app", 10)
			if healthSpace {
				if len(log) != 0 {
					t.Fatalf("health space timeline = %q, want empty", log)
				}
			} else if len(log) != 1 || !strings.Contains(log[0], "Fixed landscape login crash") {
				t.Fatalf("main space timeline = %q, want 1 outcome line", log)
			}

			// Persisted list cleared; a second restart must not duplicate the outcome line.
			persisted = nil
			if _, err := st.Setting(ctx, outcomeLinesHeldKey, &persisted); err != nil || len(persisted) != 0 {
				t.Fatalf("persisted outcome lines after resolve = (%v, %+v), want empty", err, persisted)
			}
			s2.knowledge.End()
			f3 := newFakeHub().withMachine()
			f3.setSessions("server", conv1)
			s3 := newSvc(f3)
			timers3 := fakeOutcomeTimers(s3)
			s3.recoverHeldTodoWork(ctx)
			if n := timers3.fire(); n != 0 {
				t.Fatalf("second restart scheduled %d retries, want 0", n)
			}
			if gotLog := kbEng(t, s3).Store.Log("weather-app", 10); len(gotLog) != len(log) {
				t.Fatalf("timeline after second restart = %q, want %q", gotLog, log)
			}
		})
	}
}

// Corrupt or unrecognized persisted entries are ignored cleanly on recovery without blocking valid ones.
func TestRecoveredHeldTodoWorkIgnoresCorruptEntries(t *testing.T) {
	st := newHeldRestartStore()
	ctx := context.Background()
	if err := st.PutSetting(ctx, todoNoticesHeldKey, []savedTodoNotice{
		{Event: "unknown.event", Params: json.RawMessage(`{"id":"x"}`)},
		{Event: assistantwire.EventTodoDecision, Params: json.RawMessage(`123`)},
		{Event: assistantwire.EventTodoDecision, Params: json.RawMessage(`{"id":""}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, outcomeLinesHeldKey, []savedOutcomeLine{
		{Todo: Todo{ID: ""}},
	}); err != nil {
		t.Fatal(err)
	}

	e := newTodoEventEnv(t, st)
	timers := fakeOutcomeTimers(e.s)
	e.s.recoverHeldTodoWork(ctx)
	e.clock.advance(todoRetryAfter)
	if got := e.told(); len(got) != 0 {
		t.Fatalf("corrupt notices emitted = %+v, want none", got)
	}
	if n := timers.fire(); n != 0 {
		t.Fatalf("corrupt outcome lines fired = %d, want 0", n)
	}
}

// Holding a new untold notice or outcome line after a restart before recoverHeldTodoWork runs must
// preserve previously persisted entries rather than overwriting them.
func TestNewHoldBeforeRecoveryPreservesPersistedEntries(t *testing.T) {
	st := newHeldRestartStore()
	ctx := context.Background()
	e1 := newTodoEventEnv(t, st)
	e1.sessions("server", scopeListed()...)

	td := e1.create("Keep earlier held notice")
	e1.linkUnlisted(td.ID, "server", "u_early")
	_ = e1.settle()
	if w := e1.do("POST", "/api/v1/todos/"+td.ID+"/decisions", `{"question":"Earlier?","choice":"A","source":"manual"}`); w.Code != http.StatusOK {
		t.Fatalf("earlier decision: %d", w.Code)
	}
	if got := e1.told(); len(got) != 0 {
		t.Fatalf("earlier while untold = %+v", got)
	}

	// Restart and hold a second decision BEFORE calling recoverHeldTodoWork.
	e2 := newTodoEventEnv(t, st)
	e2.sessions("server", scopeListed()...)
	if w := e2.do("POST", "/api/v1/todos/"+td.ID+"/decisions", `{"question":"Later?","choice":"B","source":"manual"}`); w.Code != http.StatusOK {
		t.Fatalf("later decision: %d", w.Code)
	}
	if got := e2.told(); len(got) != 0 {
		t.Fatalf("later while untold = %+v", got)
	}
	e2.s.recoverHeldTodoWork(ctx)

	e2.sessions("server", append(scopeListed(), scopeSession("u_early", "Work", "/home/owner/work"))...)
	e2.clock.advance(todoRetryAfter)
	var decisions []assistantwire.TodoDecisionEvent
	sawCreated := false
	for _, ev := range e2.told() {
		switch ev.name {
		case assistantwire.EventTodoChanged:
			if c := changedOf(t, ev); c.ID.String() == td.ID && c.What == assistantwire.TodoCreated {
				sawCreated = true
			}
		case assistantwire.EventTodoDecision:
			var d assistantwire.TodoDecisionEvent
			if err := json.Unmarshal(ev.raw, &d); err != nil {
				t.Fatal(err)
			}
			decisions = append(decisions, d)
		}
	}
	if !sawCreated {
		t.Fatalf("after reveal: missing recovered todo.changed created for %s", td.ID)
	}
	if len(decisions) != 2 || decisions[0].Decision.Question != "Earlier?" || decisions[1].Decision.Question != "Later?" {
		t.Fatalf("decisions after reveal = %+v, want Earlier? then Later?", decisions)
	}
}

// Deleting a known to-do that already has a held todo.changed entry must persist its gone snapshot
// immediately, so a manager restart before the next settle flush still retries and delivers (or drops
// for health space) the deletion once its verdict becomes known.
func TestHeldTodoDeletedBetweenFlushesSurvivesManagerRestart(t *testing.T) {
	health := identity.HealthDir("/home/owner")
	for _, healthSpace := range []bool{false, true} {
		name := "main space"
		if healthSpace {
			name = "health space"
		}
		t.Run(name, func(t *testing.T) {
			st := newHeldRestartStore()
			e := newTodoEventEnv(t, st)
			e.sessions("server", scopeListed()...)

			td := e.create("Known before untold")
			if got := e.settle(); len(got) != 1 {
				t.Fatalf("baseline created = %+v, want 1", got)
			}

			// First flush holds the untold update (Known=true, Was="Known before untold", Gone=nil).
			e.linkUnlisted(td.ID, "server", "u_between")
			e.must("PATCH", "/api/v1/todos/"+td.ID, `{"title":"Renamed while untold"}`)
			if got := e.settle(); len(got) != 0 {
				t.Fatalf("told while untold = %+v, want none", got)
			}

			// Delete the to-do and restart BEFORE the next settle flush runs.
			e.must("DELETE", "/api/v1/todos/"+td.ID, "")
			var persisted []savedTodoChanged
			if ok, err := st.Setting(context.Background(), todoChangedHeldKey, &persisted); err != nil || !ok || len(persisted) != 1 || persisted[0].Gone == nil {
				t.Fatalf("persisted after delete before flush = (%v, %v, %+v), want 1 entry with Gone snapshot", ok, err, persisted)
			}

			restarted := newTodoEventEnv(t, st)
			restarted.sessions("server", scopeListed()...)
			restarted.s.recoverHeldTodoWork(context.Background())

			// Still unlisted: must stay held, not be misjudged hidden and dropped.
			restarted.clock.advance(todoRetryAfter)
			if got := restarted.told(); len(got) != 0 {
				t.Fatalf("after restart while still untold = %+v, want none", got)
			}
			persisted = nil
			if ok, err := st.Setting(context.Background(), todoChangedHeldKey, &persisted); err != nil || !ok || len(persisted) != 1 || persisted[0].Gone == nil {
				t.Fatalf("persisted still untold after restart = (%v, %v, %+v), want 1 entry with Gone snapshot", ok, err, persisted)
			}

			// Reveal the run and advance the next retry delay.
			cwd := "/home/owner/errands"
			if healthSpace {
				cwd = health
			}
			restarted.sessions("server", append(scopeListed(), scopeSession("u_between", "Between run", cwd))...)
			restarted.clock.advance(todoRetryDelay(1))
			got := restarted.told()
			if healthSpace {
				if len(got) != 0 {
					t.Fatalf("health space after restart = %+v, want none", got)
				}
			} else {
				if len(got) != 1 {
					t.Fatalf("main space after restart = %+v, want 1 deleted event", got)
				}
				c := changedOf(t, got[0])
				if c.ID.String() != td.ID || c.What != assistantwire.TodoDeleted || c.Title != "Known before untold" {
					t.Fatalf("deleted event after restart = %+v, want deleted %s %q", c, td.ID, "Known before untold")
				}
			}

			// Persisted list must be cleared once resolved.
			persisted = nil
			if _, err := st.Setting(context.Background(), todoChangedHeldKey, &persisted); err != nil || len(persisted) != 0 {
				t.Fatalf("persisted after resolve = (%v, %+v), want empty", err, persisted)
			}
		})
	}
}
