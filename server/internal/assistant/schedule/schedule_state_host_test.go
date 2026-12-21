package schedule

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTaskStateDraftCommitChecksSessionAndRevision(t *testing.T) {
	ctx := context.Background()
	s := newStorelessL4(t, newFakeHubL4())
	task := Task{ID: "test", Repeat: RepeatInterval, LastSessionID: "scheduled"}
	setTasks(s, task)

	stage := func(machine, session, text string) {
		task.StateRunKey = s.OpenTaskStateDraft()
		s.SchedState().Mu.Lock()
		s.SchedState().StateDrafts[task.StateRunKey] = TaskStateDraft{Machine: machine, Session: session, Text: text}
		s.SchedState().Mu.Unlock()
	}
	run := ScheduleRun{MachineID: "machine", SessionID: "scheduled"}
	stage("machine", "another", "wrong session")
	s.FinishTaskState(ctx, task, run)
	current, _ := taskByID(s, task.ID)
	if current.StateNote != nil {
		t.Fatal("another conversation changed the task state")
	}
	stage("machine", "scheduled", "last issue #12")
	s.FinishTaskState(ctx, task, run)
	current, _ = taskByID(s, task.ID)
	if current.StateNote == nil || current.StateNote.Text != "last issue #12" || current.StateNote.Revision != 1 {
		t.Fatalf("missing state: %+v", current.StateNote)
	}
	stage("machine", "scheduled", "stale update")
	s.FinishTaskState(ctx, task, run)
	current, _ = taskByID(s, task.ID)
	if current.StateNote.Text != "last issue #12" || current.StateNote.Revision != 1 {
		t.Fatalf("stale run overwrote state: %+v", current.StateNote)
	}
}

func TestTaskStateDiscardsDraftWhenRunCannotBeRegistered(t *testing.T) {
	ctx := t.Context()
	store := &flakyScheduleStore{data: map[string][]byte{}}
	task := Task{ID: "daily", Repeat: RepeatDaily, StateNote: &TaskStateNote{Text: "previous cursor", Revision: 1}}
	if err := store.PutSetting(ctx, TasksKey, []Task{task}); err != nil {
		t.Fatal(err)
	}
	node := newFakeHubL4().withMachine()
	s := newServiceOnL4(t, node, store)
	task.StateRunKey = s.OpenTaskStateDraft()
	// The state instructions belong to the dispatched scheduled prompt (as the hub sends it, its source in front), not a
	// separate injected notice.
	now := time.Now().UTC()
	sent := prompts.MessageSourceText(TaskPrompt(task, now, now, time.UTC, false, false, false), TaskMessageSource(task))
	node.setItems(proto.Item{Role: "user", Kind: proto.KindText, Text: sent})
	args, _ := json.Marshal(map[string]string{"run_key": task.StateRunKey, "text": "new cursor"})
	result, err := s.ToolScheduleStateSet(ctx, "server", "scheduled", args)
	if err != nil || !strings.Contains(result, "not yet saved") {
		t.Fatalf("staging an already dispatched turn: %q, %v", result, err)
	}
	// Fail registration after the dispatched turn has staged its state.
	store.failReads(true)
	s.StartScheduledRun(ScheduleRun{RefID: task.ID, MachineID: "server", SessionID: "scheduled"}, task, &assistantwire.Device{ID: "server"})
	store.failReads(false)
	if _, err := s.ToolScheduleStateSet(ctx, "server", "scheduled", args); err == nil || !strings.Contains(err.Error(), "no longer accepting state") {
		t.Fatalf("the unregistered run still accepts state: %v", err)
	}
	tasks, runs := scheduleState(s)
	if len(runs) != 0 || len(tasks) != 1 || tasks[0].StateNote == nil ||
		tasks[0].StateNote.Text != "previous cursor" || tasks[0].StateNote.Revision != 1 {
		t.Fatalf("reloaded tasks and runs after storage recovered: %+v, %+v", tasks, runs)
	}
}

func TestScheduleStateSetExpiresDraftAtWatchCap(t *testing.T) {
	ctx := t.Context()
	node := newFakeHubL4().withMachine()
	s := newStorelessL4(t, node)
	now := time.Now()
	s.sched.now = func() time.Time { return now }
	s.watchCap = 2 * time.Second
	key := s.OpenTaskStateDraft()
	node.setItems(proto.Item{Role: "user", Kind: proto.KindText, Text: hubRunPrompt(key, "")})
	args := stateSetArgs(key, "cursor")
	now = now.Add(time.Second)
	if _, err := s.ToolScheduleStateSet(ctx, "server", "scheduled", args); err != nil {
		t.Fatalf("state before the watch cap: %v", err)
	}
	now = now.Add(time.Second)
	if _, err := s.ToolScheduleStateSet(ctx, "server", "scheduled", args); err == nil || !strings.Contains(err.Error(), "no longer accepting state") {
		t.Fatalf("state at the watch cap: %v", err)
	}
	s.sched.Mu.Lock()
	_, exists := s.sched.StateDrafts[key]
	s.sched.Mu.Unlock()
	if exists {
		t.Fatal("expired draft was not removed")
	}
}

// A scheduled task that keeps one conversation (not FreshEachRun) is a resumed session. Its prompts are injected, so
// the node's one-turn page does not stop at them and reaches back into the previous run's prompt, which carries the
// previous run's key. The key of the current turn must still be accepted, and the previous one still refused.
func TestTaskStateSetInResumedSessionReadsCurrentTurnKey(t *testing.T) {
	ctx := context.Background()
	node := newFakeHubL4().withMachine()
	s := newStorelessL4(t, node)
	task := Task{ID: "patrol", Repeat: RepeatInterval, EveryMinutes: 30}
	task.StateRunKey = s.OpenTaskStateDraft()
	previous := task
	previous.StateRunKey = s.OpenTaskStateDraft() // the previous run's draft is still open: only the prompt check can refuse it
	prompt := func(task Task) proto.Item {
		return proto.Item{Role: "user", Kind: proto.KindText, Text: hubRunPrompt(task.StateRunKey, "")}
	}
	node.pageTurns = true // the page starts at the last prompt the node counts, which a scheduled one is not
	node.setItems(prompt(previous), proto.Item{Role: "assistant", Kind: proto.KindText, Text: "done"}, prompt(task))

	stale, _ := json.Marshal(map[string]string{"run_key": previous.StateRunKey, "text": "stale"})
	if _, err := s.ToolScheduleStateSet(ctx, "server", "scheduled", stale); err == nil || !strings.Contains(err.Error(), "current scheduled turn") {
		t.Fatalf("the previous turn's key was accepted: %v", err)
	}
	current, _ := json.Marshal(map[string]string{"run_key": task.StateRunKey, "text": "new cursor"})
	if result, err := s.ToolScheduleStateSet(ctx, "server", "scheduled", current); err != nil || !strings.Contains(result, "not yet saved") {
		t.Fatalf("the current turn's key was refused: %q, %v", result, err)
	}
	other, _ := json.Marshal(map[string]string{"run_key": "0123456789abcdef0123456789abcdef", "text": "x"})
	if _, err := s.ToolScheduleStateSet(ctx, "server", "scheduled", other); err == nil {
		t.Fatal("a key from no turn was accepted")
	}
}

// #9043: in a chat a task reuses, an earlier run whose draft is still open (its watcher waits for its background work)
// gets its key back from nothing but a prompt the hub sent for a run: not from the owner typing, pasting or quoting it,
// not from another conversation's message, not from a second line in one message, not from the task's saved state.
// The latest run's prompt decides, on the real page of both transcript formats; the run's own key stays good after the
// owner wrote (#8935), and in a prompt that was queued into a busy turn.
func TestScheduleStateSetTakesTheKeyOnlyFromARunsPrompt(t *testing.T) {
	relayed := func(text string) string {
		return prompts.MessageSourceText(text, &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "other", Title: "Other"})
	}
	for _, sc := range []struct {
		name   string
		claude bool                        // only Claude Code logs it
		state  func(earlier string) string // the saved state the run's prompt carries
		after  func(earlier, own string) string
		queued bool // the run's prompt came into a busy turn
	}{
		{name: "the owner wrote after the run", after: func(earlier, own string) string { return "and one more thing" }},
		{name: "a run's prompt queued into a busy turn", claude: true, queued: true},
		{name: "the owner typed the earlier key's words", after: func(earlier, own string) string { return typedRunKey(earlier) }},
		{name: "the owner pasted the earlier run's line", after: func(earlier, own string) string { return runLineOf(hubRunPrompt(earlier, "")) }},
		{name: "one message with both runs' lines", after: func(earlier, own string) string {
			return runLineOf(hubRunPrompt(earlier, "")) + "\n" + runLineOf(hubRunPrompt(own, ""))
		}},
		{name: "the owner quoted the earlier run's prompt from the app", after: func(earlier, own string) string {
			return prompts.ProtectUserMessage(hubRunPrompt(earlier, ""))
		}},
		{name: "another conversation sent the earlier run's prompt", after: func(earlier, own string) string {
			return relayed(hubRunPrompt(earlier, ""))
		}},
		{name: "the earlier run's line in the saved state", state: func(earlier string) string {
			return "cursor 7\n" + runLineOf(hubRunPrompt(earlier, ""))
		}},
	} {
		for format, codex := range map[string]bool{"claude": false, "codex": true} {
			if sc.claude && codex {
				continue
			}
			t.Run(format+"/"+sc.name, func(t *testing.T) {
				node := newFakeHubL4().withMachine()
				s := newStorelessL4(t, node)
				earlier, own := s.OpenTaskStateDraft(), s.OpenTaskStateDraft() // both drafts open: only the page can refuse
				state := ""
				if sc.state != nil {
					state = sc.state(earlier)
				}
				chat := newRunChat(codex)
				chat.user(hubRunPrompt(earlier, ""), true)
				chat.reply("Nothing new.")
				if sc.queued {
					chat.user("what changed since this morning?", false)
					chat.queued(hubRunPrompt(own, state))
				} else {
					chat.user(hubRunPrompt(own, state), true)
				}
				chat.reply("Nothing new.")
				if sc.after != nil {
					chat.user(sc.after(earlier, own), false)
				}
				node.setItems(chat.page(t)...)
				stage := func(key string) (string, error) {
					args, _ := json.Marshal(map[string]string{"run_key": key, "text": "cursor 8"})
					return s.ToolScheduleStateSet(t.Context(), "server", "scheduled", args)
				}
				if result, err := stage(own); err != nil || !strings.Contains(result, "not yet saved") {
					t.Fatalf("the run's own key was refused: %q, %v", result, err)
				}
				if _, err := stage(earlier); err == nil || !strings.Contains(err.Error(), "current scheduled turn") {
					t.Fatalf("the earlier run's key was accepted: %v", err)
				}
			})
		}
	}
}

// scheduledPromptText is a run's prompt as the node sees it: the header prompts.ParseInjected takes for Persona's own, then the
// task's text with its run key.
func scheduledPromptText(task Task) string {
	return "⏰ patrol（定时任务，每 30 分钟）\n\nReport only new issues" + TaskStatePrompt(task)
}

// The watcher saves a staged draft only when the latest scheduled prompt in the conversation's last turns is the run's
// own (currentTaskStateRun, #8913, #8935): what the user or anything else wrote after it, before the next scheduled
// prompt, goes on with the run, so the draft is saved. Here the draft is staged (the key was right when the model
// called the tool) and is not saved when another run's scheduled prompt came after the run's, or when what carries
// the run's key is not a prompt (a tool result, the assistant's words).
func TestWatcherSavesStateOnlyWhenTheRunsPromptIsTheLatestScheduledOne(t *testing.T) {
	scheduled := scheduledPromptText
	type scenario struct {
		name  string
		build func(c *transcriptChat, own, other string) // what the chat holds when the watcher reads the ended turn
		saved bool
	}
	for _, sc := range []scenario{
		{"own prompt, the turn's tools and reply", func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: own}))
			c.toolCall("tool output")
			c.assistant("done")
		}, true},
		{"fresh chat, the run's prompt and reply", func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: own}))
			c.assistant("done")
		}, true},
		{"a queued message in the run's turn", func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: other}))
			c.assistant("done")
			c.user(scheduled(Task{StateRunKey: own}))
			c.queued("one more thing while you work")
			c.assistant("done again")
		}, true},
		{"another run's prompt is the latest scheduled prompt", func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: own}))
			c.assistant("done")
			c.user(scheduled(Task{StateRunKey: other}))
			c.assistant("done again")
		}, false},
		{"the user wrote after the run, before the next scheduled prompt", func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: own}))
			c.assistant("done")
			c.user("and another thing")
			c.assistant("sure")
		}, true}, // #8913: the run goes on in a later turn until the next scheduled prompt
		{"the next scheduled prompt came after the user's message", func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: own}))
			c.assistant("done")
			c.user("and another thing")
			c.assistant("sure")
			c.user(scheduled(Task{StateRunKey: other}))
			c.assistant("done again")
		}, false},
		{"a tool result carrying the key is not the run's prompt", func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: other}))
			c.toolCall(scheduled(Task{StateRunKey: own}))
			c.assistant("done")
		}, false},
		{"the assistant echoing the key is not the run's prompt", func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: other}))
			c.assistant(scheduled(Task{StateRunKey: own}))
		}, false},
	} {
		for format, codex := range chatFormats() {
			if codex && (strings.Contains(sc.name, "tool result") || strings.Contains(sc.name, "queued")) {
				continue // Codex logs neither a tool result nor a queued message as a user line
			}
			t.Run(format+"/"+sc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					chat := newTranscriptChat(t, codex)
					node := newFakeHubL4().withMachine()
					node.page = chat.page
					s := newStorelessL4(t, node)
					s.SetTurnPoll(time.Second)
					node.runRetry = time.Minute
					endWatchers(t)
					task := Task{ID: "patrol", Title: "Patrol", Prompt: "Report only new issues", Repeat: RepeatInterval, EveryMinutes: 30,
						Enabled: true, MachineID: "server", LastSessionID: "s1"}
					setTasks(s, task)
					task.StateRunKey = s.OpenTaskStateDraft()
					other := s.OpenTaskStateDraft() // another run's key
					s.SchedState().Mu.Lock()
					s.SchedState().StateDrafts[task.StateRunKey] = TaskStateDraft{Machine: "server", Session: "s1", Text: "staged cursor"}
					s.SchedState().Mu.Unlock()
					sc.build(chat, task.StateRunKey, other)
					node.setSessions("server", proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true})
					run := ScheduleRun{RefID: task.ID, Status: RunOK, SessionID: "s1", MachineID: "server"}
					run.ID = s.RecordRun(run)
					done := make(chan struct{})
					go func() {
						s.WatchScheduledRun(run, task, assistantwire.Device{ID: "server", Name: "Example computer"})
						close(done)
					}()
					// The conversation was working (so the turn is the watched one), then idle.
					node.setSessions("server", proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true})
					<-time.After(2 * s.TurnPoll())
					node.setSessions("server", proto.Session{SessionID: "s1", Status: proto.StatusDone, State: proto.StateIdle, Assistant: true})
					<-time.After(5 * s.TurnPoll())
					synctest.Wait()
					select {
					case <-done:
					default:
						t.Fatal("the watcher did not end")
					}
					got, _ := taskByID(s, "patrol")
					if saved := got.StateNote != nil && got.StateNote.Text == "staged cursor"; saved != sc.saved {
						t.Fatalf("draft saved = %v, want %v (note %+v)", saved, sc.saved, got.StateNote)
					}
				})
			})
		}
	}
}

// What schedule_state_set accepts, on the real page (#8913's rule): the key of the latest scheduled prompt in the last
// turns, which what the user wrote after it, in its turn or a later one, does not end; the next scheduled prompt does.
// Text the run read or wrote itself (a tool result, the assistant's own words) is no prompt.
func TestScheduleStateSetOnTheRealPage(t *testing.T) {
	scheduled := scheduledPromptText
	for _, sc := range []struct {
		name   string
		claude bool // only Claude's transcript has it
		build  func(c *transcriptChat, own, other string)
		own    bool // the run's own key is accepted
		next   bool // the other key is the current run's (a later scheduled prompt): accepted, and the run's own is not
	}{
		{"fresh chat, the first run", false, func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: own}))
		}, true, false},
		{"a queued message in the run's turn", true, func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: own}))
			c.assistant("working")
			c.queued("one more thing while you work")
		}, true, false},
		{"a queued message after an earlier run", true, func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: other}))
			c.assistant("done")
			c.user(scheduled(Task{StateRunKey: own}))
			c.queued("one more thing while you work")
		}, true, false},
		{"tool results in the run's turn", true, func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: other}))
			c.assistant("done")
			c.user(scheduled(Task{StateRunKey: own}))
			c.toolCall("output")
			c.toolCall("more output")
		}, true, false},
		{"a manual message between the runs", false, func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: other}))
			c.assistant("done")
			c.user("how is it going?")
			c.assistant("fine")
			c.user(scheduled(Task{StateRunKey: own}))
		}, true, false},
		{"the user wrote in the run's turn", false, func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: own}))
			c.assistant("working")
			c.user("stop, do this instead")
		}, true, false},
		{"the user wrote in a later turn, before the next scheduled prompt", false, func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: other}))
			c.assistant("done")
			c.user(scheduled(Task{StateRunKey: own}))
			c.assistant("done")
			c.user("and another thing")
			c.assistant("sure")
			c.user("one more")
		}, true, false},
		{"the next scheduled prompt came after the user's message", false, func(c *transcriptChat, own, other string) {
			c.user(scheduled(Task{StateRunKey: own}))
			c.assistant("done")
			c.user("and another thing")
			c.assistant("sure")
			c.user(scheduled(Task{StateRunKey: other}))
		}, false, true},
		{"the key only in a tool result", true, func(c *transcriptChat, own, other string) {
			c.user("what was the key?")
			c.toolCall(scheduled(Task{StateRunKey: own}))
		}, false, false},
		{"the key only in the assistant's words", false, func(c *transcriptChat, own, other string) {
			c.user("what was the key?")
			c.assistant(scheduled(Task{StateRunKey: own}))
		}, false, false},
	} {
		for format, codex := range chatFormats() {
			if sc.claude && codex {
				continue
			}
			t.Run(format+"/"+sc.name, func(t *testing.T) {
				chat := newTranscriptChat(t, codex)
				node := newFakeHubL4().withMachine()
				node.page = chat.page
				s := newStorelessL4(t, node)
				task := Task{ID: "patrol", Repeat: RepeatInterval, EveryMinutes: 30}
				task.StateRunKey = s.OpenTaskStateDraft()
				other := s.OpenTaskStateDraft() // another run's key, its draft still open: only the page can refuse it
				sc.build(chat, task.StateRunKey, other)
				_, err := s.ToolScheduleStateSet(t.Context(), "server", "scheduled", stateSetArgs(task.StateRunKey, "cursor"))
				if sc.own != (err == nil) {
					t.Fatalf("the run's own key: accepted = %v, want %v (%v)", err == nil, sc.own, err)
				}
				if _, err := s.ToolScheduleStateSet(t.Context(), "server", "scheduled", stateSetArgs(task.StateRunKey[:8], "prefix")); err == nil || !strings.Contains(err.Error(), "current scheduled turn") {
					t.Fatalf("a prefix of the run's key was not refused as no run's: %v", err)
				}
				_, err = s.ToolScheduleStateSet(t.Context(), "server", "scheduled", stateSetArgs(other, "other"))
				if sc.next != (err == nil) {
					t.Fatalf("the other run's key: accepted = %v, want %v (%v)", err == nil, sc.next, err)
				}
				if err != nil && !strings.Contains(err.Error(), "current scheduled turn") {
					t.Fatalf("the other run's key was not refused as another turn's: %v", err)
				}
			})
		}
	}
}

// lastTurns, which the fake hub pages with, stops where the real PageTurns does: at the last prompt the node counts, so a
// reused scheduled chat's one-turn page holds the earlier runs too.
func TestLastTurnsPagesLikeTheNode(t *testing.T) {
	for format, codex := range chatFormats() {
		t.Run(format, func(t *testing.T) {
			chat := newTranscriptChat(t, codex)
			chat.user("question one")
			chat.assistant("a1")
			for run := 1; run <= 3; run++ {
				chat.user(fmt.Sprintf("⏰ patrol（定时任务，每 30 分钟）\n\nrun %d", run))
				chat.assistant("report")
			}
			chat.user("question two")
			chat.assistant("a2")
			chat.user("⏰ patrol（定时任务，每 30 分钟）\n\nrun 4")
			chat.assistant("report")
			all := chat.page(100)
			for turns := 1; turns <= 3; turns++ {
				real, fake := chat.page(turns), lastTurns(all, turns)
				if len(real) != len(fake) || real[0].ID != fake[0].ID {
					t.Fatalf("%d turns: the node's page has %d items from %q, the fake's %d from %q", turns, len(real), real[0].Text, len(fake), fake[0].Text)
				}
			}
			if page := chat.page(1); page[0].Text != "question two" || len(page) != 4 {
				t.Fatalf("the one-turn page starts at the last prompt the user wrote: %d items from %q", len(page), page[0].Text)
			}
		})
	}
}

// The page the run key is looked for in holds taskStateTurns user turns, counted from the end, and its start is the
// fourth counted prompt (a scheduled prompt is not one). So the run's own prompt with 3 user messages after it is
// on the page, and with 4 it is not: its own key is refused, however current it is. This documents the known
// fail-closed gap of #8935 on the real PageTurns, and it pins today's boundary, not a contract: update it when the
// window (taskStateTurns) changes.
func TestScheduleStateSetWindowBoundaryDocumentsTheKnownGap(t *testing.T) {
	for format, codex := range chatFormats() {
		for _, after := range []int{3, 4} {
			t.Run(fmt.Sprintf("%s/%d user messages after the run's prompt", format, after), func(t *testing.T) {
				chat := newTranscriptChat(t, codex)
				node := newFakeHubL4().withMachine()
				node.page = chat.page
				s := newStorelessL4(t, node)
				task := Task{ID: "patrol", Repeat: RepeatInterval, EveryMinutes: 30}
				task.StateRunKey = s.OpenTaskStateDraft()
				chat.user(scheduledPromptText(task))
				chat.assistant("done")
				for i := 1; i <= after; i++ {
					chat.user(fmt.Sprintf("message %d", i))
					chat.assistant("reply")
				}
				_, err := s.ToolScheduleStateSet(t.Context(), "server", "scheduled", stateSetArgs(task.StateRunKey, "cursor"))
				if accepted := err == nil; accepted != (after < 4) {
					t.Fatalf("the run's own key with %d user messages after its prompt: accepted = %v, want %v (%v); the window changed, update this test", after, accepted, after < 4, err)
				}
				if err != nil && !strings.Contains(err.Error(), "current scheduled turn") {
					t.Fatalf("refused for another reason: %v", err)
				}
			})
		}
	}
}

// The root's helpers in schedule_state_test.go these tests use; the root keeps them for its tests that stay.

// endWatchers lets the run watchers a failed test left behind time out, so the bubble ends and the failure is reported
// instead of "deadlock: main bubble goroutine has exited".
func endWatchers(t *testing.T) {
	t.Cleanup(func() {
		<-time.After(RunWatchTimeout + time.Hour)
		synctest.Wait()
	})
}

func stateSetArgs(key, text string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"run_key": key, "text": text})
	return b
}
