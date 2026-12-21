//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTaskRelaySkipsIneligibleSessions(t *testing.T) {
	s, f, todo := newSupervisedService(t)
	now := time.Now()
	machine := todo.Agents[0].MachineID
	worker := proto.Session{MachineID: machine, SessionID: todo.Agents[0].SessionID,
		Status: proto.StatusIdle, State: proto.StateIdle, UpdatedAt: now}
	child := proto.Session{MachineID: machine, SessionID: "child", IsSubagent: true,
		Status: proto.StatusDone, State: proto.StateUnread, UpdatedAt: now}
	history := proto.Session{MachineID: machine, SessionID: "history", SourceKind: "codex_history",
		Status: proto.StatusDone, State: proto.StateUnread, UpdatedAt: now.Add(time.Second),
		Capabilities: &proto.SessionCapabilities{Read: true}}
	for _, c := range []proto.Session{child, history} {
		if err := s.linkTodoAgent(t.Context(), todo.ID, machine, c.SessionID, "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	f.setSessions(machine, child, history, worker)
	item, err := s.relayToTask(t.Context(), todo.Origin, todo.ID, "Use the alternative.", "Use the alternative.", nil)
	var body struct {
		SessionID string `json:"session_id"`
	}
	if err != nil || json.Unmarshal(item.Body, &body) != nil || body.SessionID != worker.SessionID {
		t.Fatalf("relay did not reach the live worker: %s, %v", item.Body, err)
	}

	f.setSessions(machine, child, history)
	before := len(sentToAgent(f))
	if _, err := s.relayToTask(t.Context(), todo.Origin, todo.ID, "Use the alternative.", "Use the alternative.", nil); !noAgentCanTake(err) {
		t.Fatalf("expected the no-Agent supervisor fallback, got %v", err)
	}
	if len(sentToAgent(f)) != before {
		t.Fatal("relay sent a message to an ineligible session")
	}
}

func TestTaskRelayRetriesOtherMachineAfterFiltering(t *testing.T) {
	for _, tc := range []struct {
		name           string
		stoppedPrimary bool
		recovers       bool
		checked        bool
		successor      bool
	}{
		{name: "finished subagent and recovered worker", recovers: true},
		{name: "finished subagent and unreachable worker"},
		{name: "stopped primary and recovered worker", stoppedPrimary: true, recovers: true},
		{name: "stopped primary and unreachable worker", stoppedPrimary: true},
		{name: "checked route reaches recovered worker", stoppedPrimary: true, recovers: true, checked: true},
		{name: "checked route starts successor when machines are reachable and no worker remains", stoppedPrimary: true, checked: true, successor: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newQuietService(t)
			ineligible := proto.Session{MachineID: "machine-a", SessionID: "previous-worker", IsSubagent: true,
				Status: proto.StatusDone, State: proto.StateUnread}
			if tc.stoppedPrimary {
				ineligible.IsSubagent, ineligible.Status, ineligible.State = false, proto.StatusOffline, proto.StateOffline
				ineligible.Capabilities = &proto.SessionCapabilities{Read: true, Terminal: true}
			}
			worker := proto.Session{MachineID: "machine-b", SessionID: "worker", Status: proto.StatusIdle, State: proto.StateIdle}
			todo := Todo{ID: "todo_relay", Origin: "conv1", Agents: []TodoAgent{
				{MachineID: ineligible.MachineID, SessionID: ineligible.SessionID},
				{MachineID: worker.MachineID, SessionID: worker.SessionID},
			}}
			putTodo(s, todo)
			f.setSessions(ineligible.MachineID, ineligible)
			if tc.successor {
				f.setSessions(worker.MachineID)
			} else {
				f.setSessions(worker.MachineID, worker)
			}
			failures := 1
			if !tc.recovers && !tc.successor {
				failures += agentReachAttempts
			}
			f.mu.Lock()
			f.sessionsFail[worker.MachineID] = failures
			firstMachineLists := 0
			if tc.successor {
				f.onList = func(h *fakeHub, machine string) {
					if machine == ineligible.MachineID {
						firstMachineLists++
						if firstMachineLists == 2 {
							h.sessions[machine] = nil
						}
					}
				}
			}
			f.mu.Unlock()

			const decision = "Use the alternative."
			route := func(ctx context.Context, conversation, todoID, text string, guard func(Todo) bool) (FeedItem, error) {
				return s.relayToTask(ctx, conversation, todoID, text, decision, guard)
			}
			var guard func(Todo) bool
			if tc.checked {
				route, guard = s.routeToTaskChecked, func(cur Todo) bool { return cur.ID == todo.ID }
			}
			item, err := route(t.Context(), todo.Origin, todo.ID, decision, guard)
			if tc.successor {
				f.mu.Lock()
				listedAgain := firstMachineLists >= 2
				f.mu.Unlock()
				if !listedAgain {
					t.Fatal("checked route started a successor before rechecking the stopped worker")
				}
				var body struct {
					NewAgent   string `json:"new_agent"`
					NewMachine string `json:"new_agent_machine"`
				}
				if err != nil || json.Unmarshal(item.Body, &body) != nil || body.NewAgent == "" || body.NewMachine != ineligible.MachineID {
					t.Fatalf("checked route did not start the stopped agent's successor: %s, %v", item.Body, err)
				}
				return
			}
			if !tc.recovers {
				var routeErr *i18n.Message
				if !errors.As(err, &routeErr) || routeErr.Key != "assistant-tasks.route_offline" || noAgentCanTake(err) {
					t.Fatalf("expected a retryable offline error, got %v", err)
				}
				if len(sentToAgent(f)) != 0 {
					t.Fatal("relay sent a message while the worker was unreachable")
				}
				return
			}
			var body struct {
				MachineID string `json:"machine_id"`
				SessionID string `json:"session_id"`
			}
			if err != nil || json.Unmarshal(item.Body, &body) != nil || body.MachineID != worker.MachineID || body.SessionID != worker.SessionID {
				t.Fatalf("relay did not reach the recovered worker: %s, %v", item.Body, err)
			}
			if sent := sentToAgent(f); len(sent) != 1 || sent[0] != decision {
				t.Fatalf("expected one decision message, got %v", sent)
			}
		})
	}
}

// A task whose agents have all stopped (read-only, #4754): the user's message on its card starts a new agent for it,
// on the same computer, in the same directory with the same launcher, its first message the user's after who worked
// on it before and that agent's last reply; the new agent is linked to the task and the feed line names it. Persona's
// own follow-ups (a rework, a relayed answer) start nothing and send nothing.
func TestStoppedTaskGoesOnWithANewAgent(t *testing.T) {
	s, f := newQuietService(t)
	secretary(f)
	ctx := context.Background()
	if _, err := runJSON(t, s, "conv1", "agent_send", map[string]any{"machine": "box", "session_id": "sec00001", "text": "把周报数据拉一下",
		"task": map[string]any{"title": "拉周报数据"}}); err != nil {
		t.Fatal(err)
	}
	todo := onlyTodo(s)
	// Its agent stops: the node lists it read-only.
	f.setSessions("box", proto.Session{SessionID: "sec00001", MachineID: "box", Cwd: "/code/desk", Agent: "claude", Title: "秘书",
		Launcher: "work", PermissionMode: "acceptEdits", LastText: "表格在 /code/desk/out.xlsx",
		Status: proto.StatusOffline, State: proto.StateOffline, UpdatedAt: time.Now(),
		Capabilities: &proto.SessionCapabilities{Read: true, Terminal: true}, ReadOnlyReason: "stopped"})
	sent := len(sentToAgent(f))

	if _, err := s.sendToTask(ctx, todo, "（督办：返工）"); !errors.Is(err, errTaskAgentsStopped) {
		t.Fatalf("rework to a stopped task: %v", err)
	}
	if _, err := s.routeToTaskAs(ctx, "conv1", todo.ID, "接着把环比也算上", "acceptance", "接着把环比也算上", nil); err == nil {
		t.Fatal("a relayed answer went to a stopped task")
	}
	f.mu.Lock()
	starts := len(f.starts)
	f.mu.Unlock()
	if starts != 0 || len(sentToAgent(f)) != sent {
		t.Fatalf("Persona's follow-ups started %d agents, sent %d", starts, len(sentToAgent(f))-sent)
	}

	item, err := s.routeToTask(ctx, "conv1", todo.ID, "接着把环比也算上")
	if err != nil {
		t.Fatalf("the user's message: %v", err)
	}
	f.mu.Lock()
	if len(f.starts) != 1 {
		f.mu.Unlock()
		t.Fatalf("started %d agents", len(f.starts))
	}
	start := f.starts[0]
	f.mu.Unlock()
	prompt, _ := start["prompt"].(string)
	if start["cwd"] != "/code/desk" || start["launcher"] != "work" || start["permission_mode"] != "acceptEdits" ||
		!strings.Contains(prompt, "秘书") || !strings.Contains(prompt, "sec00001") ||
		!strings.Contains(prompt, "/code/desk/out.xlsx") || !strings.HasSuffix(prompt, "接着把环比也算上") {
		t.Fatalf("start = %v", start)
	}
	var body struct {
		NewAgent string `json:"new_agent"`
	}
	_ = json.Unmarshal(item.Body, &body)
	if body.NewAgent == "" {
		t.Fatalf("the feed line does not name the new agent: %s", item.Body)
	}
	linked := false
	for _, a := range todoNow(s, todo.ID).Agents {
		linked = linked || a.SessionID == body.NewAgent
	}
	if !linked {
		t.Fatalf("the new agent %s is not on the task: %+v", body.NewAgent, todoNow(s, todo.ID).Agents)
	}
	if len(sentToAgent(f)) != sent {
		t.Fatal("the stopped agent was sent the message")
	}
}

type routed struct {
	text string
	item FeedItem
	err  error
}

// newAgentOf is the new agent a routed feed line names ("" for a message sent to an agent already there).
func newAgentOf(item FeedItem) string {
	var body struct {
		NewAgent string `json:"new_agent"`
	}
	_ = json.Unmarshal(item.Body, &body)
	return body.NewAgent
}

// linkedSuccessors are the task's agents other than the stopped first one.
func linkedSuccessors(s *Service, todo string) []string {
	var out []string
	for _, a := range todoNow(s, todo).Agents {
		if a.SessionID != "sec00001" && a.active() {
			out = append(out, a.SessionID)
		}
	}
	return out
}

// Two messages on the card of a task whose agents have all stopped, the second while the new agent the first one
// starts is still starting (the owner's next line, or the same one sent again after the app stopped waiting): one new
// agent starts, with the first message, and the second message goes to it once it is there. Nothing is lost and no
// second agent works in the same directory.
func TestStoppedTaskSecondMessageGoesToTheStartingAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, h, todo := stoppedTaskOnGate(t)
		results := make(chan routed, 2)
		route := func(text string) {
			item, err := s.routeToTask(context.Background(), "conv1", todo.ID, text)
			results <- routed{text, item, err}
		}
		go route("接着把环比也算上")
		<-h.arrived // the first message's session.start is at the node

		go route("顺便把同比也算上")
		synctest.Wait() // the second message either reached the node too or waits for the first start
		select {
		case <-h.arrived:
			t.Error("the second message reached session.start while the first new agent was still starting")
		default:
		}
		close(h.gate)
		got := map[string]routed{}
		for range 2 {
			r := <-results
			if r.err != nil {
				t.Fatalf("%q: %v", r.text, r.err)
			}
			got[r.text] = r
		}
		f := h.Hub.(*fakeHub)
		f.mu.Lock()
		starts := len(f.starts)
		var prompt string
		if starts > 0 {
			prompt, _ = f.starts[0]["prompt"].(string)
		}
		f.mu.Unlock()
		if starts != 1 {
			t.Fatalf("%d agents were started for one stopped task, want 1", starts)
		}
		if !strings.HasSuffix(prompt, "接着把环比也算上") {
			t.Fatalf("the new agent's first message is not the first one's: %q", prompt)
		}
		agent := newAgentOf(got["接着把环比也算上"].item)
		if agent == "" || newAgentOf(got["顺便把同比也算上"].item) != "" {
			t.Fatalf("feed lines: first %s, second %s", got["接着把环比也算上"].item.Body, got["顺便把同比也算上"].item.Body)
		}
		f.mu.Lock()
		var sent []map[string]any
		sent = append(sent, f.agentSent...)
		f.mu.Unlock()
		delivered := false
		for _, a := range sent {
			delivered = delivered || (a["session_id"] == agent && agentWords(a) == "顺便把同比也算上")
		}
		if !delivered {
			t.Fatalf("the second message was not sent to the new agent %s: %v", agent, sent)
		}
		if linked := linkedSuccessors(s, todo.ID); len(linked) != 1 || linked[0] != agent {
			t.Fatalf("new agents linked to the task = %v, want [%s]", linked, agent)
		}
	})
}

// The first message's start fails: the message that waited for it starts the new agent itself, with its own words, so
// it is not lost either.
func TestStoppedTaskMessageAfterAFailedStartStartsTheAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, h, todo := stoppedTaskOnGate(t)
		h.fail = 1
		results := make(chan routed, 2)
		route := func(text string) {
			item, err := s.routeToTask(context.Background(), "conv1", todo.ID, text)
			results <- routed{text, item, err}
		}
		go route("接着把环比也算上")
		<-h.arrived
		go route("顺便把同比也算上")
		synctest.Wait()
		select {
		case <-h.arrived:
			t.Error("the second message reached session.start while the first new agent was still starting")
		default:
		}
		close(h.gate)
		got := map[string]routed{}
		for range 2 {
			r := <-results
			got[r.text] = r
		}
		if got["接着把环比也算上"].err == nil {
			t.Fatal("the first message's failed start was not answered as failed")
		}
		second := got["顺便把同比也算上"]
		if second.err != nil {
			t.Fatalf("the waiting message: %v", second.err)
		}
		agent := newAgentOf(second.item)
		h.Hub.(*fakeHub).mu.Lock()
		starts := len(h.Hub.(*fakeHub).starts)
		var prompt string
		if starts > 0 {
			prompt, _ = h.Hub.(*fakeHub).starts[starts-1]["prompt"].(string)
		}
		h.Hub.(*fakeHub).mu.Unlock()
		if starts != 1 || agent == "" || !strings.HasSuffix(prompt, "顺便把同比也算上") {
			t.Fatalf("after the failed start: %d starts reached the fake, new agent %q, prompt %q", starts, agent, prompt)
		}
		if linked := linkedSuccessors(s, todo.ID); len(linked) != 1 || linked[0] != agent {
			t.Fatalf("new agents linked to the task = %v, want [%s]", linked, agent)
		}
	})
}

func TestStoppedTaskUncertainStartDoesNotRepeatTheMessage(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"deadline across the bus", relayedDeadline},
		{"node failed after writing", nodeAfterWrite},
		{"unreadable start receipt", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, h, todo := stoppedTaskOnGate(t)
				if ok, err := s.autoDoneTodo(t.Context(), todo.ID, "finished", time.Now()); !ok || err != nil {
					t.Fatalf("complete task: %v, %v", ok, err)
				}
				if tc.err == nil {
					h.Hub.(*fakeHub).answerNode(DeviceSessionStart, unreadableWriteReceipt)
				} else {
					h.fail, h.startErr = 1, tc.err
				}
				first, waiting := make(chan error, 1), make(chan error, 1)
				route := func(result chan<- error) {
					_, err := s.routeToTask(t.Context(), "conv1", todo.ID, "Check the weekly figures")
					result <- err
				}
				go route(first)
				<-h.arrived
				go route(waiting)
				synctest.Wait()
				close(h.gate)
				for _, ch := range []chan error{first, waiting} {
					if err := <-ch; err == nil || !strings.Contains(i18n.Localize(err, i18n.En), "before sending again") {
						t.Errorf("route returned %v; want to check the agent before sending again", err)
					}
				}
				if extra := len(h.arrived); extra != 0 {
					t.Errorf("the waiting message started %d more agents", extra)
				}
				if got := todoNow(s, todo.ID); got.DoneAt != nil || got.ReopenedAt == nil {
					t.Errorf("an uncertain start did not reopen the task")
				}
			})
		})
	}
}

// A start that outlasts its own bound: the message that waited for it is answered as not sent, rather than waiting
// for good or starting a second agent beside it.
func TestStoppedTaskMessageStopsWaitingForAStuckStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, h, todo := stoppedTaskOnGate(t)
		results := make(chan routed, 2)
		route := func(text string) {
			item, err := s.routeToTask(context.Background(), "conv1", todo.ID, text)
			results <- routed{text, item, err}
		}
		go route("接着把环比也算上")
		<-h.arrived
		go route("顺便把同比也算上")
		r := <-results // the gate never opens until the second message is answered
		var m *i18n.Message
		if r.text != "顺便把同比也算上" || !errors.As(r.err, &m) || m.Key != "assistant-tasks.route_starting" {
			t.Fatalf("%q answered %v, want the second message refused while the start is still going", r.text, r.err)
		}
		select {
		case <-h.arrived:
			t.Error("the second message started a second agent")
		default:
		}
		close(h.gate)
		<-results
	})
}

// A bare /exit on the card while the new agent another message started is still starting is a second message like any
// other (#8272): it waits for that start and goes to the agent it brought up. Only when no agent is there or on its way
// is there nothing to exit: after the start failed, the waiting /exit is refused and starts no agent itself (#7539).
func TestStoppedTaskExitWaitsForTheStartingAgent(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail bool
	}{{name: "the start comes up"}, {name: "the start fails", fail: true}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, h, todo := stoppedTaskOnGate(t)
				if tc.fail {
					h.fail = 1
				}
				results := make(chan routed, 2)
				route := func(text string) {
					item, err := s.routeToTask(context.Background(), "conv1", todo.ID, text)
					results <- routed{text, item, err}
				}
				go route("接着把环比也算上")
				<-h.arrived
				go route("/exit")
				synctest.Wait()
				close(h.gate)
				got := map[string]routed{}
				for range 2 {
					r := <-results
					got[r.text] = r
				}
				select {
				case <-h.arrived:
					t.Fatal("/exit started an agent")
				default:
				}
				f := h.Hub.(*fakeHub)
				f.mu.Lock()
				starts := len(f.starts) // a start the gate failed never reaches the fake
				var exits []map[string]any
				for _, a := range f.agentSent {
					if a["text"] == "/exit" {
						exits = append(exits, a)
					}
				}
				f.mu.Unlock()
				if want := map[bool]int{false: 1, true: 0}[tc.fail]; starts != want {
					t.Fatalf("%d starts reached the fake, want %d", starts, want)
				}
				exit := got["/exit"]
				if tc.fail {
					var m *i18n.Message
					if !errors.As(exit.err, &m) || m.Key != "assistant-tasks.route_agents_exited" || len(exits) != 0 {
						t.Fatalf("/exit after the failed start: %v, sent %v; want route_agents_exited, nothing sent", exit.err, exits)
					}
					return
				}
				agent := newAgentOf(got["接着把环比也算上"].item)
				if exit.err != nil || agent == "" || newAgentOf(exit.item) != "" {
					t.Fatalf("/exit: %v, feed %s; first feed %s", exit.err, exit.item.Body, got["接着把环比也算上"].item.Body)
				}
				if len(exits) != 1 || exits[0]["session_id"] != agent {
					t.Fatalf("/exit sent %v, want once to the new agent %s", exits, agent)
				}
			})
		})
	}
}

func TestTaskSuccessorRuntimeFromOwnerCard(t *testing.T) {
	s, f, todo, _, _ := conclusionServiceOn(t, todoTestDB(t), false)
	waitsForReview(t, s, f, todo.ID, "Choose a worker")
	reviewTask(t, s, todo.ID, rolloutDecision())
	seedModelRoles(t, s, map[string]assistantwire.ModelTier{"builder": {DisplayName: "Builder", CandidatePolicy: assistantwire.CandidatePolicyOrdered, Candidates: []assistantwire.TierCandidate{{Launcher: "codex"}, {Launcher: "claude", Model: "current"}}}})
	enablePipelineOffline(t, s)
	c := stoppedBoxAgent(todo.Agents[0].SessionID)
	c.Agent, c.Launcher = "codex", "codex"
	f.answerNode(DeviceLaunchersList, func(_ string, _ json.RawMessage) (any, error) {
		return map[string]any{"launchers": []proto.Launcher{{Name: "claude", Agent: "claude", Source: "zshrc"}, {Name: "codex", Agent: "codex", Source: "zshrc"}}}, nil
	})
	f.setSessions("box", c)
	s.recordCustodyResolvedLaunch(t.Context(), "box", c.SessionID, assistantwire.ResolvedLaunchWire{Machine: "box", Todo: todo.ID, Preset: "builder", Runtime: "codex", LegacyLauncher: "codex", Model: "old"}, launchCustodyMeta{TodoID: todo.ID, ParentSession: todo.Origin})
	f.answerNode(DeviceSessionStart, func(_ string, raw json.RawMessage) (any, error) {
		var params map[string]any
		_ = json.Unmarshal(raw, &params)
		if params["resume_session_id"] != nil {
			return nil, errors.New("launcher is unavailable")
		}
		return map[string]any{"session": proto.Session{SessionID: "next", Agent: "claude"}}, nil
	})
	before := len(startCalls(f))
	ask := decisionReceiptKey(askOf(s, todo.ID).AskedAt)
	rec := answerTodoAsk(s, todo.ID, ask, `{"text":"Continue with my selection.","successor_runtime":"claude"}`)
	if rec.Code != 200 {
		t.Fatalf("answer returned %d: %s", rec.Code, rec.Body.String())
	}
	starts := startCalls(f)[before:]
	if len(starts) == 0 || starts[len(starts)-1]["launcher"] != "claude" || starts[len(starts)-1]["model"] != "current" {
		prev, _ := s.resolvedLaunchFor(t.Context(), "box", c.SessionID)
		got, _ := s.resolvedLaunchFor(t.Context(), "box", "next")
		t.Fatalf("prior=%+v next=%+v starts=%v", prev, got, starts)
	}
}
