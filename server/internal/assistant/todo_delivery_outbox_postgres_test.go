//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	todoruntime "github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// A real transaction failure separates the fact commit from the creation of its first delivery envelope.
func TestTodoOutboxCommittedPRFactReplaysPostgres(t *testing.T) {
	ctx := t.Context()
	st := todoTestDB(t)
	worker := outboxWorker(proto.StatusIdle)
	s, f, task := newBoundPRTask(t, st, worker)
	now := time.Now().UTC()
	status := TodoPRStatus{URL: task.PRURL, State: "open", HeadOID: "head-merge", CheckedAt: now}
	if err := s.applyPRStatus(ctx, task, status); err != nil {
		t.Fatal(err)
	}
	blockOutboxWrites(t, st, `NEW.key LIKE 'assistant.todo_outbox/%'`)
	status.State, status.CheckedAt = "merged", now.Add(time.Second)
	if err := s.applyPRStatus(ctx, todoNow(s, task.ID), status); err == nil {
		t.Fatal("the outbox write should fail after the fact commits")
	}
	var stages map[string]todoStage
	if _, err := st.Setting(ctx, reportStagesKey, &stages); err != nil || stages[task.ID].PRStatus.State != "merged" {
		t.Fatalf("merge fact did not commit: %v", err)
	}
	claims, err := st.SettingsPrefix(ctx, prStatusClaimPrefix)
	if err != nil || len(claims) != 1 || len(f.notices()) != 0 {
		t.Fatalf("want one recoverable transition before dispatch, claims %d notices %d err %v", len(claims), len(f.notices()), err)
	}
	unblockOutboxWrites(t, st)

	restarted, after := newQuietServiceTimed(t, st, heldSuperviseTimings())
	if err := restarted.replayPRStatusClaims(ctx); err != nil {
		t.Fatal(err)
	}
	key := wakeDeliveryKey(superviseSignal{Todo: task.ID, Kind: sigPRMerged, Key: prMergeSignalKey(task.PRURL)})
	requireTodoDeliveryState(t, restarted, key, todoruntime.Queued())
	sendV2WakeupDigest(t, restarted)
	waitFor(t, "confirmed merge wake", func() bool { return todoDeliveryState(t, restarted, key) == todoruntime.Acked() })
	if got := len(after.notices()); got != 1 {
		t.Fatalf("merge notices = %d, want one", got)
	}
	claims, err = st.SettingsPrefix(ctx, prStatusClaimPrefix)
	if err != nil || len(claims) != 0 {
		t.Fatalf("handed-off transition remains: claims %d err %v", len(claims), err)
	}
}

func TestTodoOutboxQueuedAndDispatchedReplayPostgres(t *testing.T) {
	ctx := t.Context()
	st := todoTestDB(t)
	s, _ := newQuietServiceTimed(t, st, heldSuperviseTimings())
	parent := createRequestAndPiece(t, s, "conv1", "Review completed work", "", "", nil)
	child := createRequestAndPiece(t, s, "conv1", "Complete the work", "", parent.ID, nil)
	blockOutboxWrites(t, st, `NEW.key = 'assistant.relay'`)
	if _, err := s.editTodo(ctx, child.ID, dbTodoDoneEdit(true)); err != nil {
		t.Fatal(err)
	}
	key := wakeDeliveryKey(superviseSignal{Todo: parent.ID, Kind: sigParentCloseout, Key: parentCloseoutKey(parent, []Todo{child})})
	requireTodoDeliveryState(t, s, key, todoruntime.Queued())
	unblockOutboxWrites(t, st)

	restarted, busy := newQuietServiceTimed(t, st, heldSuperviseTimings())
	busy.setSessions("server", proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusWorking})
	if err := restarted.replayTodoOutbox(ctx); err != nil {
		t.Fatal(err)
	}
	sendV2WakeupDigest(t, restarted)
	admitted := requireTodoDeliveryState(t, restarted, key, todoruntime.Dispatched())
	if admitted.Transport().Kind() != todoruntime.Relay() || admitted.Transport().ID() == "" || len(busy.notices()) != 0 {
		t.Fatalf("durable relay admission is pending delivery: %+v", admitted)
	}

	again, idle := newQuietServiceTimed(t, st, heldSuperviseTimings())
	if err := again.replayTodoOutbox(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := again.sessions(ctx, "server")
	if err != nil {
		t.Fatal(err)
	}
	again.drainRelays("server", list)
	waitFor(t, "confirmed relay from the previous manager", func() bool { return todoDeliveryState(t, again, key) == todoruntime.Acked() })
	acked := requireTodoDeliveryState(t, again, key, todoruntime.Acked())
	if acked.Transport() != admitted.Transport() || acked.Attempt() != admitted.Attempt() || len(idle.notices()) != 1 {
		t.Fatalf("replay should confirm the original relay once: state %+v notices %d", acked, len(idle.notices()))
	}
}

func TestTodoOutboxPREventReceiptsPostgres(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		name := "direct node queue"
		if fallback {
			name = "uncertain worker to supervisor"
		}
		t.Run(name, func(t *testing.T) {
			st := todoTestDB(t)
			worker := outboxWorker(proto.StatusWorking)
			s, f, task := newBoundPRTask(t, st, worker)
			quietDigest(s) // a PR event falling back to the supervisor hands work back and goes at once (#22427)
			turnPREventsRouteOn(t, s)
			var sends atomic.Int32
			f.answerNode(DeviceSessionSend, func(_ string, _ json.RawMessage) (any, error) {
				sends.Add(1)
				if fallback {
					return nil, context.DeadlineExceeded
				}
				return agentSendReply{OK: true, Queued: true}, nil
			})
			ctx := t.Context()
			status := TodoPRStatus{URL: task.PRURL, State: "open", HeadOID: "head-worker", Checks: "failure", CheckedAt: time.Now().UTC()}
			var racers sync.WaitGroup
			for range 5 {
				racers.Go(func() {
					if err := s.applyPRStatus(ctx, task, status); err != nil {
						t.Error(err)
					}
				})
			}
			racers.Wait()
			event := extractPREvents(task, todoStage{PR: task.PRURL}, nil, status)[0]
			e := requirePREventState(t, s, event, todoruntime.Dispatched(), todoruntime.Worker())
			if sends.Load() != 1 || e.Attempt() != 1 {
				t.Fatalf("duplicate scans made %d sends, %d attempts", sends.Load(), e.Attempt())
			}

			restarted, after := newQuietServiceTimed(t, st, heldSuperviseTimings())
			turnPREventsRouteOn(t, restarted)
			after.setSessions(worker.MachineID, worker)
			if !fallback {
				after.answerNode(DeviceSessionItems, func(_ string, _ json.RawMessage) (any, error) {
					return map[string]any{"items": []proto.Item{{Role: "user", Kind: proto.KindText, ClientMsgID: e.Transport().ID(), Queued: true}}}, nil
				})
				if err := restarted.replayTodoOutbox(ctx); err != nil {
					t.Fatal(err)
				}
				requirePREventState(t, restarted, event, todoruntime.Dispatched(), todoruntime.Worker())
				after.answerNode(DeviceSessionItems, func(_ string, _ json.RawMessage) (any, error) {
					return map[string]any{"items": []proto.Item{{Role: "user", Kind: proto.KindText, ClientMsgID: e.Transport().ID()}}}, nil
				})
				if err := restarted.replayTodoOutbox(ctx); err != nil {
					t.Fatal(err)
				}
				requirePREventState(t, restarted, event, todoruntime.Acked(), todoruntime.Worker())
				if len(sentToAgent(after)) != 0 || len(after.notices()) != 0 {
					t.Fatal("a confirmed worker receipt was resent or escalated")
				}
				return
			}

			started, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			releaseSend := func() { once.Do(func() { close(release) }) }
			defer releaseSend()
			after.mu.Lock()
			after.beforeAssistantSend = func() { close(started); <-release }
			after.mu.Unlock()
			setSuperviseTimingsForTest(restarted, shortSuperviseTimings)
			restarted.sendDigest(ctx)
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("supervisor relay did not dispatch")
			}
			requirePREventState(t, restarted, event, todoruntime.Dispatched(), todoruntime.Relay())
			releaseSend()
			waitFor(t, "fallback transcript acknowledgment", func() bool {
				return todoDeliveryState(t, restarted, prEventDeliveryKey(event)) == todoruntime.Acked()
			})
			final := requirePREventState(t, restarted, event, todoruntime.Acked(), todoruntime.Relay())
			if final.Attempt() != 2 || len(sentToAgent(after)) > 0 || len(after.notices()) != 1 {
				t.Fatalf("fallback should settle the same envelope once: state %+v notices %d", final, len(after.notices()))
			}
		})
	}
}

func outboxWorker(status string) proto.Session {
	return proto.Session{SessionID: "agent-outbox", MachineID: "box", Cwd: "/code/app", Agent: "claude", Title: "Worker", Status: status}
}

func blockOutboxWrites(t *testing.T, st *db.DB, when string) {
	t.Helper()
	err := st.Transaction(t.Context(), func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `CREATE FUNCTION refuse_outbox_test_write() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'test write blocked'; END $$;
		CREATE TRIGGER refuse_outbox_test_write BEFORE INSERT OR UPDATE ON settings
		FOR EACH ROW WHEN (`+when+`) EXECUTE FUNCTION refuse_outbox_test_write()`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unblockOutboxWrites(t, st) })
}

func unblockOutboxWrites(t *testing.T, st *db.DB) {
	t.Helper()
	err := st.Transaction(context.Background(), func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `DROP TRIGGER IF EXISTS refuse_outbox_test_write ON settings;
		DROP FUNCTION IF EXISTS refuse_outbox_test_write()`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
