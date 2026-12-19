package clubagentread_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/clubagentread"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const key = "agent:claude_duet:acc_1:sess_1"

// host is one to-do following session key, kept the way the store keeps it: a terminal run never moves (it is
// cleared and linked again), and an update needs the run linked.
type host struct {
	mu      sync.Mutex
	run     *assistantwire.TodoExternalRun
	read    proto.ToolResult
	reads   int
	moves   []assistantwire.TodoExternalRunStatus
	cleared int
	clock   time.Time
}

func newHost(t *testing.T) (*host, *clubagentread.Follower, time.Time) {
	t.Helper()
	h := &host{clock: time.Date(2026, 12, 15, 19, 59, 0, 0, time.UTC)}
	h.run = &assistantwire.TodoExternalRun{Source: "club_agent", RunID: key, Status: assistantwire.TodoExternalRunStatusRunning, UpdatedAt: h.clock}
	f := &clubagentread.Follower{}
	f.Stretch(key, h.clock)
	return h, f, h.clock
}

func (h *host) Run(id string) (assistantwire.TodoExternalRun, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id != "todo_1" || h.run == nil {
		return assistantwire.TodoExternalRun{}, false
	}
	return *h.run, true
}

func (h *host) Read(context.Context, string) (proto.ToolResult, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reads++
	return h.read, true
}

func (h *host) Put(_ context.Context, _ string, run assistantwire.TodoExternalRun, link bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case link && h.run != nil, !link && h.run == nil:
		return errors.New("not linked as asked")
	case !link && (h.run.Status == assistantwire.TodoExternalRunStatusDone || h.run.Status == assistantwire.TodoExternalRunStatusFailed):
		return errors.New("a terminal run never moves back")
	}
	h.run = &run
	h.moves = append(h.moves, run.Status)
	return nil
}

func (h *host) Clear(context.Context, string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.run, h.cleared = nil, h.cleared+1
	return nil
}

func (h *host) At(string) time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clock = h.clock.Add(time.Second)
	return h.clock
}

func (*host) Summary(reply string) string { return reply }
func (*host) Logf(string, ...any)         {}

func (h *host) set(state string, extra map[string]any, msgs ...msg) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.read = read(state, extra, msgs...)
}

func (h *host) now() assistantwire.TodoExternalRun {
	run, _ := h.Run("todo_1")
	return run
}

func (h *host) want(t *testing.T, step string, status assistantwire.TodoExternalRunStatus, summary string) {
	t.Helper()
	if run := h.now(); run.Status != status || run.Summary != summary {
		t.Fatalf("%s: %+v, want %s %q (moves %v)", step, run, status, summary, h.moves)
	}
}

func at(t time.Time, d time.Duration) string { return t.Add(d).Format(time.RFC3339) }

// The reported bug: the acknowledgement finishes the run (as a synchronous Agent's answer would), the session is then
// read only every AfterDoneEvery, and the real result posted hours later follows the run again (running), then
// finishes it with that result once two reads agree; the same result read again changes nothing.
func TestFollowerAsyncAnswerAfterAcknowledgement(t *testing.T) {
	ctx := context.Background()
	h, f, start := newHost(t)
	ack := msg{Role: "assistant", At: at(start, 11*time.Second), Text: "好，就按你给的这份资料来做方案，不读仓库。"} // i18n-ignore
	h.set("", nil, ack)
	now := start.Add(time.Minute)
	f.Poll(ctx, h, []string{"todo_1"}, now)
	h.want(t, "one read", assistantwire.TodoExternalRunStatusRunning, "")
	f.Poll(ctx, h, []string{"todo_1"}, now)
	h.want(t, "two reads", assistantwire.TodoExternalRunStatusDone, ack.Text)

	reads := h.reads
	f.Poll(ctx, h, []string{"todo_1"}, now.Add(time.Minute))
	if h.reads != reads {
		t.Fatal("a finished run was read before it was due")
	}
	f.Poll(ctx, h, []string{"todo_1"}, now.Add(clubagentread.AfterDoneEvery))
	if h.reads != reads+1 || len(h.moves) != 1 {
		t.Fatalf("a quiet finished session: reads %d→%d, moves %v", reads, h.reads, h.moves)
	}

	answer := msg{Role: "assistant", At: at(start, 3*time.Hour), Text: "方案已完成：plan.md，共 12 页。"} // i18n-ignore
	h.set("", nil, ack, answer)
	later := start.Add(3 * time.Hour)
	f.Poll(ctx, h, []string{"todo_1"}, later)
	h.want(t, "the late answer read once", assistantwire.TodoExternalRunStatusRunning, "")
	if h.cleared != 1 {
		t.Fatalf("the finished run was not unlinked before it was followed again: %d", h.cleared)
	}
	f.Poll(ctx, h, []string{"todo_1"}, later)
	h.want(t, "the late answer read twice", assistantwire.TodoExternalRunStatusDone, answer.Text)

	f.Poll(ctx, h, []string{"todo_1"}, later.Add(clubagentread.AfterDoneEvery))
	f.Poll(ctx, h, []string{"todo_1"}, later.Add(2*clubagentread.AfterDoneEvery))
	if h.cleared != 1 || len(h.moves) != 3 {
		t.Fatalf("the same answer moved the run again: moves %v", h.moves)
	}
}

// The connector says running, even with text on the turn: the run stays running; its done is taken at once.
func TestFollowerExplicitRunningThenDone(t *testing.T) {
	ctx := context.Background()
	h, f, start := newHost(t)
	h.set("running", nil, msg{Role: "assistant", At: at(start, time.Second), Text: "OK, on it."})
	for range 3 {
		f.Poll(ctx, h, []string{"todo_1"}, start)
	}
	h.want(t, "explicit running", assistantwire.TodoExternalRunStatusRunning, "")
	if len(h.moves) != 0 {
		t.Fatalf("running wrote: %v", h.moves)
	}
	h.set("done", nil, msg{Role: "assistant", At: at(start, time.Hour), Text: "The plan is ready."})
	f.Poll(ctx, h, []string{"todo_1"}, start)
	h.want(t, "explicit done", assistantwire.TodoExternalRunStatusDone, "The plan is ready.")
	f.Poll(ctx, h, []string{"todo_1"}, start.Add(clubagentread.AfterDoneEvery))
	h.want(t, "read again", assistantwire.TodoExternalRunStatusDone, "The plan is ready.")
	if h.cleared != 0 || len(h.moves) != 1 {
		t.Fatalf("a finished run moved: %v", h.moves)
	}
}

// After a restart (a zero Follower) the run's summary and time stand in for the message it finished on: the same
// acknowledgement and the owner's own message reopen nothing; an explicit idle with a new answer reopens and finishes
// on the same read.
func TestFollowerLateAnswerAfterRestart(t *testing.T) {
	ctx := context.Background()
	h, f, start := newHost(t)
	ack := msg{Role: "assistant", At: at(start, 10*time.Second), Text: "On it; I will post the plan here."}
	h.set("", nil, ack)
	f.Poll(ctx, h, []string{"todo_1"}, start)
	f.Poll(ctx, h, []string{"todo_1"}, start)
	h.want(t, "the acknowledgement", assistantwire.TodoExternalRunStatusDone, ack.Text)

	f = &clubagentread.Follower{}
	f.Poll(ctx, h, []string{"todo_1"}, start.Add(time.Minute))
	h.set("", nil, ack, msg{Role: "user", At: at(start, time.Hour), Text: "any news?"})
	f.Poll(ctx, h, []string{"todo_1"}, start.Add(time.Hour))
	if h.cleared != 0 {
		t.Fatal("the same acknowledgement or the owner's message reopened the run")
	}
	f = &clubagentread.Follower{}
	h.set("idle", nil, msg{Role: "assistant", At: at(start, 2*time.Hour), Text: "The plan is ready."})
	f.Poll(ctx, h, []string{"todo_1"}, start.Add(2*time.Hour))
	h.want(t, "the late answer after a restart", assistantwire.TodoExternalRunStatusDone, "The plan is ready.")
	if h.cleared != 1 {
		t.Fatalf("cleared %d", h.cleared)
	}
}

// A finished session that the connector says waits on a confirmation again is followed again and waits; one past
// FollowAfterDone is not read at all.
func TestFollowerAfterDoneWindow(t *testing.T) {
	ctx := context.Background()
	h, f, start := newHost(t)
	h.set("idle", nil, msg{Role: "assistant", At: at(start, time.Minute), Text: "Done."})
	f.Poll(ctx, h, []string{"todo_1"}, start)
	h.set("needs_confirmation", nil, msg{Role: "assistant", At: at(start, time.Minute), Text: "Done."})
	f.Poll(ctx, h, []string{"todo_1"}, start.Add(clubagentread.AfterDoneEvery))
	h.want(t, "waiting after done", assistantwire.TodoExternalRunStatusWaiting, "Done.")

	h2, f2, start2 := newHost(t)
	h2.set("idle", nil, msg{Role: "assistant", At: at(start2, time.Minute), Text: "Done."})
	f2.Poll(ctx, h2, []string{"todo_1"}, start2)
	reads := h2.reads
	h2.set("busy", nil)
	f2.Poll(ctx, h2, []string{"todo_1"}, h2.now().UpdatedAt.Add(clubagentread.FollowAfterDone))
	if h2.reads != reads || h2.cleared != 0 {
		t.Fatalf("a run past its window was read: reads %d→%d", reads, h2.reads)
	}
}

// Idle while background work goes on is not done, nor is a reply that still streams; the run finishes when the work does.
func TestFollowerIdleWithBackgroundWork(t *testing.T) {
	ctx := context.Background()
	h, f, start := newHost(t)
	ack := msg{Role: "assistant", At: at(start, 10*time.Second), Text: "Started a background job."}
	h.set("idle", map[string]any{"background_tasks": []map[string]any{{"id": "job_1", "status": "running"}}}, ack)
	f.Poll(ctx, h, []string{"todo_1"}, start)
	f.Poll(ctx, h, []string{"todo_1"}, start)
	h.want(t, "background job running", assistantwire.TodoExternalRunStatusRunning, "")
	h.set("", nil, msg{Role: "assistant", At: at(start, time.Minute), Text: "The plan so far", Status: "streaming"})
	f.Poll(ctx, h, []string{"todo_1"}, start)
	f.Poll(ctx, h, []string{"todo_1"}, start)
	h.want(t, "streaming", assistantwire.TodoExternalRunStatusRunning, "")
	h.set("idle", map[string]any{"background_tasks": []map[string]any{{"id": "job_1", "status": "completed"}}},
		msg{Role: "assistant", At: at(start, time.Hour), Text: "Done: plan.md."})
	f.Poll(ctx, h, []string{"todo_1"}, start)
	h.want(t, "background job finished", assistantwire.TodoExternalRunStatusDone, "Done: plan.md.")
}

// A run another to-do or nobody follows, or one that failed, is never read.
func TestFollowerReadsOnlyFollowedRuns(t *testing.T) {
	ctx := context.Background()
	h, f, start := newHost(t)
	f.Poll(ctx, h, []string{"todo_2"}, start)
	h.run.Status = assistantwire.TodoExternalRunStatusFailed
	f.Poll(ctx, h, []string{"todo_1"}, start)
	if h.reads != 0 {
		t.Fatalf("read %d times", h.reads)
	}
}

func TestStartedKey(t *testing.T) {
	res := proto.TextResult(fmt.Sprintf(`已新开会话：{"title":"x {y}","session_key":%q}`, "agent:p:a:s"), false) // i18n-ignore
	if got := clubagentread.StartedKey(res); got != "agent:p:a:s" {
		t.Fatalf("got %q", got)
	}
	if got := clubagentread.StartedKey(proto.TextResult("no session", false)); got != "" {
		t.Fatalf("got %q", got)
	}
}
