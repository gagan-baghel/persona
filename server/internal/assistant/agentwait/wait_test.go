package agentwait

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// waitCall is one Call a wait made: the device, the method and the params as JSON.
type waitCall struct{ device, method, params string }

// waitRig is a FakeBase whose calls are kept whole and answered with items (session.items) and cards
// (interactions.list).
type waitRig struct {
	base  *platformtest.FakeBase
	mu    sync.Mutex
	calls []waitCall
	items func() ([]proto.Item, error)
	cards func() ([]proto.Interaction, error)
}

func newWaitRig(t *testing.T) *waitRig {
	r := &waitRig{base: platformtest.NewBase(t)}
	r.base.SetWebBase("https://persona.example/")
	r.base.HandleCalls(func(_ context.Context, device, method string, params any) (any, error) {
		raw, err := json.Marshal(params)
		if err != nil {
			t.Error(err)
		}
		r.mu.Lock()
		r.calls = append(r.calls, waitCall{device, method, string(raw)})
		items, cards := r.items, r.cards
		r.mu.Unlock()
		switch {
		case method == assistantwire.DeviceSessionItems && items != nil:
			list, err := items()
			return map[string]any{"items": list}, err
		case method == assistantwire.DeviceInteractionsList && cards != nil:
			list, err := cards()
			return map[string]any{"interactions": list}, err
		}
		t.Errorf("unexpected call %s %s %s", device, method, raw)
		return nil, errors.New("unexpected call")
	})
	return r
}

func (r *waitRig) recorded() []waitCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

func fixedTarget(machine, session string) Target {
	return func(context.Context) (string, string, error) { return machine, session, nil }
}

func noSummary(t *testing.T) func(proto.Interaction) string {
	return func(ix proto.Interaction) string {
		t.Errorf("summary asked for %s", ix.ID)
		return ""
	}
}

const (
	sentReceipt = "Sent."
	observation = "\n\nInline observation (normal supervision and task_review still apply):\n"
	itemsParams = `{"lazy_images":true,"session_id":"s1","turns":10}`
)

func TestWaitWithoutAWaitOrAnInputIsTheReceipt(t *testing.T) {
	r := newWaitRig(t)
	target := func(context.Context) (string, string, error) {
		t.Error("the target was asked")
		return "", "", nil
	}
	for _, tc := range []struct {
		name, input string
		wait        time.Duration
	}{{"no wait", "mine", 0}, {"a negative wait", "mine", -time.Second}, {"no input", "", time.Second}} {
		text, res := Wait(context.Background(), r.base, sentReceipt, tc.input, tc.wait, time.Millisecond, target, noSummary(t))
		if text != sentReceipt || res != nil {
			t.Errorf("%s: Wait = %q, %+v; want the receipt alone and no outcome", tc.name, text, res)
		}
	}
	if calls := r.recorded(); len(calls) != 0 {
		t.Fatalf("calls = %+v, want none", calls)
	}
}

func TestWaitReportsTheReplyToItsInput(t *testing.T) {
	r := newWaitRig(t)
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	r.items = func() ([]proto.Item, error) { return inlineItems("mine", t0), nil }
	r.base.SetSessions("box", proto.Session{SessionID: "s1", Status: proto.StatusDone, UpdatedAt: t0.Add(time.Second)})

	text, res := Wait(context.Background(), r.base, sentReceipt, "mine", time.Second, time.Millisecond, fixedTarget("box", "s1"), noSummary(t))
	want := Result{State: "completed", AgentState: proto.StatusDone, InputID: "mine", Machine: "box", Session: "s1",
		Link: "https://persona.example/s/box/s1", Reply: "sample checked"}
	if res == nil || *res != want {
		t.Fatalf("outcome = %+v, want %+v", res, want)
	}
	wantText := sentReceipt + observation + `{"state":"completed","agent_state":"done","input_id":"mine","machine":"box",` +
		`"session_id":"s1","link":"https://persona.example/s/box/s1","reply":"sample checked"}`
	if text != wantText {
		t.Fatalf("text =\n%s\nwant\n%s", text, wantText)
	}
	if calls, want := r.recorded(), []waitCall{{"box", assistantwire.DeviceSessionItems, itemsParams}}; !slices.Equal(calls, want) {
		t.Fatalf("calls = %+v, want %+v", calls, want)
	}
}

func TestWaitReportsAQuestionItsInputRaised(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	card := proto.Interaction{ID: "q1", MachineID: "box", SessionID: "s1", Kind: proto.IxQuestion, CreatedAt: t0,
		Summary: "Which sample?", Questions: []proto.Question{{Question: "Sample A or B?"}}}
	for _, tc := range []struct{ name, summary, want string }{
		{"its summary", "Sample A or B?", "Sample A or B?"},
		{"the card's summary when it has none", "", "Which sample?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newWaitRig(t)
			r.items = func() ([]proto.Item, error) { return inlineItems("mine", t0)[:2], nil }
			r.cards = func() ([]proto.Interaction, error) { return []proto.Interaction{card}, nil }
			r.base.SetSessions("box", proto.Session{SessionID: "s1", Status: proto.StatusBlocked, UpdatedAt: t0})
			var asked []proto.Interaction
			summary := func(ix proto.Interaction) string {
				asked = append(asked, ix)
				return tc.summary
			}

			text, res := Wait(context.Background(), r.base, sentReceipt, "mine", time.Second, time.Millisecond, fixedTarget("box", "s1"), summary)
			want := Result{State: "question", AgentState: proto.StatusBlocked, InputID: "mine", Machine: "box", Session: "s1",
				Link: "https://persona.example/s/box/s1", Question: tc.want, Interaction: "q1"}
			if res == nil || *res != want {
				t.Fatalf("outcome = %+v, want %+v", res, want)
			}
			raw, _ := json.Marshal(want)
			if text != sentReceipt+observation+string(raw) {
				t.Fatalf("text = %s", text)
			}
			if len(asked) != 1 || asked[0].ID != "q1" {
				t.Fatalf("summary asked for %+v, want the card q1 once", asked)
			}
			wantCalls := []waitCall{
				{"box", assistantwire.DeviceSessionItems, itemsParams},
				{assistantwire.DeviceAll, assistantwire.DeviceInteractionsList, `{}`},
			}
			if calls := r.recorded(); !slices.Equal(calls, wantCalls) {
				t.Fatalf("calls = %+v, want %+v", calls, wantCalls)
			}
		})
	}
}

func TestWaitReportsAFailedDispatchAndAnUnreadableAgent(t *testing.T) {
	t.Run("failed", func(t *testing.T) {
		r := newWaitRig(t)
		target := func(context.Context) (string, string, error) { return "", "", errors.New("synthetic launch refused") }
		_, res := Wait(context.Background(), r.base, sentReceipt, "mine", time.Second, time.Millisecond, target, noSummary(t))
		if want := (Result{State: "failed", InputID: "mine", Detail: "synthetic launch refused"}); res == nil || *res != want {
			t.Fatalf("outcome = %+v, want %+v", res, want)
		}
		if calls := r.recorded(); len(calls) != 0 {
			t.Fatalf("calls = %+v, want none", calls)
		}
	})
	t.Run("unavailable", func(t *testing.T) {
		r := newWaitRig(t)
		r.items = func() ([]proto.Item, error) { return nil, errors.New("synthetic node down") }
		_, res := Wait(context.Background(), r.base, sentReceipt, "mine", time.Minute, time.Millisecond, fixedTarget("box", "s1"), noSummary(t))
		want := Result{State: "unavailable", InputID: "mine", Machine: "box", Session: "s1", Link: "https://persona.example/s/box/s1",
			Detail: "The dispatched input was not resent; read the agent before trying again."}
		if res == nil || *res != want {
			t.Fatalf("outcome = %+v, want %+v", res, want)
		}
		if calls, want := r.recorded(), []waitCall{{"box", assistantwire.DeviceSessionItems, itemsParams}}; !slices.Equal(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}
	})
}

func TestWaitEndsInATimeoutOrACancellation(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newWaitRig(t)
			t0 := time.Now()
			r.items = func() ([]proto.Item, error) { return inlineItems("mine", t0)[:2], nil }
			r.cards = func() ([]proto.Interaction, error) { return nil, nil }
			r.base.SetSessions("box", proto.Session{SessionID: "s1", Status: proto.StatusWorking, UpdatedAt: t0})
			// The deadline falls between two polls, so which comes first is not left to the scheduler.
			text, res := Wait(context.Background(), r.base, sentReceipt, "mine", 2500*time.Millisecond, time.Second, fixedTarget("box", "s1"), noSummary(t))
			want := Result{State: "timeout", AgentState: proto.StatusWorking, InputID: "mine", Machine: "box", Session: "s1",
				Link: "https://persona.example/s/box/s1"}
			if res == nil || *res != want {
				t.Fatalf("outcome = %+v, want %+v", res, want)
			}
			if raw, _ := json.Marshal(want); text != sentReceipt+observation+string(raw) {
				t.Fatalf("text = %s", text)
			}
			// The first poll reads the transcript; the polls at 1 and 2 s only look for a question; the final read at
			// the deadline reads both.
			items := waitCall{"box", assistantwire.DeviceSessionItems, itemsParams}
			list := waitCall{assistantwire.DeviceAll, assistantwire.DeviceInteractionsList, `{}`}
			if calls, want := r.recorded(), []waitCall{items, list, list, list, items, list}; !slices.Equal(calls, want) {
				t.Fatalf("calls = %+v, want %+v", calls, want)
			}
		})
	})
	t.Run("cancelled", func(t *testing.T) {
		r := newWaitRig(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, res := Wait(ctx, r.base, sentReceipt, "mine", time.Second, time.Millisecond, fixedTarget("box", "s1"), noSummary(t))
		if want := (Result{State: "cancelled", InputID: "mine"}); res == nil || *res != want {
			t.Fatalf("outcome = %+v, want %+v", res, want)
		}
		if calls := r.recorded(); len(calls) != 0 {
			t.Fatalf("calls = %+v, want none", calls)
		}
	})
}

// Wait polls every poll it is given, and while the session is working and unchanged it reads the transcript again
// only after FallbackPollMultiplier polls, or once more at the deadline.
func TestWaitPollsAtItsIntervalAndReadsTheTranscriptWhenDue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newWaitRig(t)
		t0 := time.Now()
		r.items = func() ([]proto.Item, error) { return inlineItems("mine", t0)[:2], nil }
		r.cards = func() ([]proto.Interaction, error) { return nil, nil }
		r.base.SetSessions("box", proto.Session{SessionID: "s1", Status: proto.StatusWorking, UpdatedAt: t0})
		var asked []time.Duration
		target := func(context.Context) (string, string, error) {
			asked = append(asked, time.Since(t0))
			return "box", "s1", nil
		}
		_, res := Wait(context.Background(), r.base, sentReceipt, "mine", 9*time.Second, 2*time.Second, target, noSummary(t))
		if res == nil || res.State != "timeout" {
			t.Fatalf("outcome = %+v, want a timeout", res)
		}
		// Polls at 0, 2, 4, 6 and 8 s, then the final read at the 9 s deadline.
		if want := []time.Duration{0, 2 * time.Second, 4 * time.Second, 6 * time.Second, 8 * time.Second, 9 * time.Second}; !slices.Equal(asked, want) {
			t.Fatalf("polls at %v, want %v", asked, want)
		}
		// The transcript is read by the first poll and the final read: the polls between see the same working session,
		// and a read 16 s apart is not due. Every poll and the final read look for a question the input raised.
		items := waitCall{"box", assistantwire.DeviceSessionItems, itemsParams}
		list := waitCall{assistantwire.DeviceAll, assistantwire.DeviceInteractionsList, `{}`}
		if calls, want := r.recorded(), []waitCall{items, list, list, list, list, list, items, list}; !slices.Equal(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}
	})
}

// A wait that has read the session once reads it before the transcript on every poll; when it cannot read the session
// any more, it reads the transcript on every poll instead of waiting for one to be due.
func TestWaitReadsTheTranscriptWhileItCannotReadTheSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newWaitRig(t)
		t0 := time.Now()
		r.items = func() ([]proto.Item, error) { return inlineItems("mine", t0)[:2], nil }
		r.cards = func() ([]proto.Interaction, error) { return nil, nil }
		r.base.SetSessions("box", proto.Session{SessionID: "s1", Status: proto.StatusWorking, UpdatedAt: t0})
		polls := 0
		target := func(context.Context) (string, string, error) {
			polls++
			if polls == 2 {
				r.base.SetSessions("box")
			}
			return "box", "s1", nil
		}
		_, res := Wait(context.Background(), r.base, sentReceipt, "mine", 9*time.Second, 2*time.Second, target, noSummary(t))
		want := Result{State: "timeout", AgentState: proto.StatusWorking, InputID: "mine", Machine: "box", Session: "s1",
			Link: "https://persona.example/s/box/s1"}
		if res == nil || *res != want {
			t.Fatalf("outcome = %+v, want %+v", res, want)
		}
		// The first poll reads the transcript and looks for a question; the polls at 2, 4, 6 and 8 s and the final
		// read at 9 s find no session and read the transcript each time.
		items := waitCall{"box", assistantwire.DeviceSessionItems, itemsParams}
		list := waitCall{assistantwire.DeviceAll, assistantwire.DeviceInteractionsList, `{}`}
		if calls, want := r.recorded(), []waitCall{items, list, items, items, items, items, items}; !slices.Equal(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}
	})
}

// The agent's state a wait reports is the one it saw last, also when the session read that saw it is not followed by a
// transcript it can read.
func TestWaitReportsTheAgentsNewStateWhenItsTranscriptFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newWaitRig(t)
		t0 := time.Now()
		reads := 0
		r.items = func() ([]proto.Item, error) {
			reads++
			if reads == 1 {
				return inlineItems("mine", t0)[:2], nil
			}
			return nil, errors.New("synthetic node down")
		}
		r.cards = func() ([]proto.Interaction, error) { return nil, nil }
		r.base.SetSessions("box", proto.Session{SessionID: "s1", Status: proto.StatusWorking, UpdatedAt: t0})
		polls := 0
		target := func(context.Context) (string, string, error) {
			polls++
			if polls == 2 {
				r.base.SetSessions("box", proto.Session{SessionID: "s1", Status: proto.StatusIdle, UpdatedAt: t0.Add(time.Second)})
			}
			return "box", "s1", nil
		}
		_, res := Wait(context.Background(), r.base, sentReceipt, "mine", 10*time.Second, time.Second, target, noSummary(t))
		want := Result{State: "unavailable", AgentState: proto.StatusIdle, InputID: "mine", Machine: "box", Session: "s1",
			Link: "https://persona.example/s/box/s1", Detail: "The dispatched input was not resent; read the agent before trying again."}
		if res == nil || *res != want {
			t.Fatalf("outcome = %+v, want %+v", res, want)
		}
		items := waitCall{"box", assistantwire.DeviceSessionItems, itemsParams}
		list := waitCall{assistantwire.DeviceAll, assistantwire.DeviceInteractionsList, `{}`}
		if calls, want := r.recorded(), []waitCall{items, list, items}; !slices.Equal(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}
	})
}

// A wait cancelled while its target or its transcript read fails reports the cancellation, with the failure's detail.
func TestWaitCancelledWhileItsTargetOrItsTranscriptFails(t *testing.T) {
	t.Run("the target", func(t *testing.T) {
		r := newWaitRig(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		target := func(context.Context) (string, string, error) {
			cancel()
			return "", "", errors.New("synthetic launch refused")
		}
		_, res := Wait(ctx, r.base, sentReceipt, "mine", time.Second, time.Millisecond, target, noSummary(t))
		if want := (Result{State: "cancelled", InputID: "mine", Detail: "synthetic launch refused"}); res == nil || *res != want {
			t.Fatalf("outcome = %+v, want %+v", res, want)
		}
		if calls := r.recorded(); len(calls) != 0 {
			t.Fatalf("calls = %+v, want none", calls)
		}
	})
	t.Run("the transcript", func(t *testing.T) {
		r := newWaitRig(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r.items = func() ([]proto.Item, error) {
			cancel()
			return nil, errors.New("synthetic node down")
		}
		_, res := Wait(ctx, r.base, sentReceipt, "mine", time.Second, time.Millisecond, fixedTarget("box", "s1"), noSummary(t))
		want := Result{State: "cancelled", InputID: "mine", Machine: "box", Session: "s1", Link: "https://persona.example/s/box/s1",
			Detail: "The dispatched input was not resent; read the agent before trying again."}
		if res == nil || *res != want {
			t.Fatalf("outcome = %+v, want %+v", res, want)
		}
		if calls, want := r.recorded(), []waitCall{{"box", assistantwire.DeviceSessionItems, itemsParams}}; !slices.Equal(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}
	})
}

func TestWaitStartsReadingOnceItsTargetIsKnown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newWaitRig(t)
		t0 := time.Now()
		r.items = func() ([]proto.Item, error) { return inlineItems("mine", t0), nil }
		r.base.SetSessions("box", proto.Session{SessionID: "s1", Status: proto.StatusDone, UpdatedAt: t0.Add(time.Second)})
		polls := 0
		target := func(context.Context) (string, string, error) {
			polls++
			if polls < 3 {
				if calls := r.recorded(); len(calls) != 0 {
					t.Errorf("poll %d: calls %+v before the target is known", polls, calls)
				}
				return "box", "", nil
			}
			return "box", "s1", nil
		}
		_, res := Wait(context.Background(), r.base, sentReceipt, "mine", 10*time.Second, time.Second, target, noSummary(t))
		if res == nil || res.State != "completed" || res.Reply != "sample checked" || polls != 3 {
			t.Fatalf("outcome = %+v after %d polls, want the reply on the third", res, polls)
		}
		if calls, want := r.recorded(), []waitCall{{"box", assistantwire.DeviceSessionItems, itemsParams}}; !slices.Equal(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}
	})
}

func TestWaitLogsAFailedQuestionReadOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newWaitRig(t)
		t0 := time.Now()
		r.items = func() ([]proto.Item, error) { return inlineItems("mine", t0)[:2], nil }
		r.cards = func() ([]proto.Interaction, error) { return nil, errors.New("synthetic list refused") }
		r.base.SetSessions("box", proto.Session{SessionID: "s1", Status: proto.StatusBlocked, UpdatedAt: t0})
		_, res := Wait(context.Background(), r.base, sentReceipt, "mine", 2500*time.Millisecond, time.Second, fixedTarget("box", "s1"), noSummary(t))
		want := Result{State: "timeout", AgentState: proto.StatusBlocked, InputID: "mine", Machine: "box", Session: "s1",
			Link: "https://persona.example/s/box/s1"}
		if res == nil || *res != want {
			t.Fatalf("outcome = %+v, want %+v", res, want)
		}
		// The unchanged blocked session is read again once at 1 s; at 2 s only the questions are; the final read at the
		// deadline reads both. Every question read fails.
		items := waitCall{"box", assistantwire.DeviceSessionItems, itemsParams}
		list := waitCall{assistantwire.DeviceAll, assistantwire.DeviceInteractionsList, `{}`}
		if calls, want := r.recorded(), []waitCall{items, list, items, list, list, items, list}; !slices.Equal(calls, want) {
			t.Fatalf("calls = %+v, want %+v", calls, want)
		}
		wantLogs := []string{"assistant: agent_wait box/s1: interactions.list: synthetic list refused"}
		if logs := r.base.Logs(); !slices.Equal(logs, wantLogs) {
			t.Fatalf("logs = %q, want %q", logs, wantLogs)
		}
	})
}

func TestWaitReconcilesTerminalSnapshotWithDelayedTranscript(t *testing.T) {
	for _, tc := range []struct {
		name, input, state, reply string
	}{
		{"matching reply", "mine", "completed", "sample checked"},
		{"unrelated reply", "other", "timeout", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newWaitRig(t)
				start := time.Now()
				const wait = 500 * time.Millisecond
				r.base.SetSessions("box", proto.Session{SessionID: "s1", Status: proto.StatusWorking, UpdatedAt: start})
				r.cards = func() ([]proto.Interaction, error) { return nil, nil }
				r.items = func() ([]proto.Item, error) {
					elapsed := time.Since(start)
					if elapsed >= wait {
						// The deadline read sees done before the transcript publishes the reply.
						r.base.SetSessions("box", proto.Session{SessionID: "s1", Status: proto.StatusDone, UpdatedAt: start.Add(wait)})
					}
					if elapsed > wait+FinalReadBudget/3 {
						return inlineItems(tc.input, start), nil
					}
					return inlineItems("mine", start)[:2], nil
				}
				_, got := Wait(t.Context(), r.base, sentReceipt, "mine", wait, time.Second, fixedTarget("box", "s1"), noSummary(t))
				if got == nil || got.State != tc.state || got.Reply != tc.reply || got.AgentState != proto.StatusDone {
					t.Fatalf("unexpected observation: %+v", got)
				}
				if time.Since(start) > wait+FinalReadBudget {
					t.Fatal("exceeded the final read budget")
				}
			})
		})
	}
}

func TestWaitReturnsCompletedNotTimeoutDone(t *testing.T) {
	r := newWaitRig(t)
	items := inlineItems("wait_input", time.Now())
	r.items = func() ([]proto.Item, error) { return items, nil }
	r.base.SetSessions("box", proto.Session{SessionID: "s1", Status: proto.StatusDone, UpdatedAt: items[2].TS})
	_, res := Wait(context.Background(), r.base, sentReceipt, "wait_input", time.Second, time.Millisecond, fixedTarget("box", "s1"), noSummary(t))
	if res == nil || res.State != "completed" || res.Reply != items[2].Text || len(r.recorded()) != 1 {
		t.Fatalf("first read = %+v, calls %v", res, r.recorded())
	}
}
