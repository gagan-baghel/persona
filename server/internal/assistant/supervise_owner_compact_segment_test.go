//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// installCompactTailPoison reproduces the production deadlock state for a
// read-only task whose worker session finished its judged result turn and then
// ran a context compaction. The fleet watcher observes the compaction fragment
// as a fresh working edge (working mark moves to the compact time) while the
// done receipt reservation still names the judged stretch, so
// turnStartHeard reports an unclosed newer start and ownerResultDelivery used
// to return nil before reading any delivery proof. The worker page then holds
// the original result turn followed by compaction meta notices only.
func installCompactTailPoison(t *testing.T, s *Service, f *fakeHub, todo Todo, endAt time.Time, tail ...proto.Item) {
	t.Helper()
	agent := todoNow(s, todo.ID).Agents[0]
	f.mu.Lock()
	base := append([]proto.Item(nil), f.sentItems[agent.SessionID]...)
	f.mu.Unlock()
	if len(base) == 0 {
		t.Fatalf("worker session %s has no injected turn items", agent.SessionID)
	}
	items := make([]proto.Item, 0, len(base)+len(tail))
	items = append(items, base...)
	items = append(items, tail...)
	ownerDeliveryHistory(f, agent.SessionID, items...)

	poison := time.Now().UTC()
	s.tasks.mu.Lock()
	s.tasks.working[todo.ID] = poison
	s.tasks.mu.Unlock()
	// The settlement that re-read the same closed result turn rewrites the
	// ledger turn's Work to the newer stretch (takeTurnAs), as in production.
	b := &s.tasks.turns
	b.mu.Lock()
	if e, ok := b.doc.Turns[todo.ID]; ok {
		e.Work = poison
		b.doc.Turns[todo.ID] = e
	}
	b.mu.Unlock()
}

func compactMetaTail(at time.Time) []proto.Item {
	return []proto.Item{
		{ID: "compact-command#0", Seq: 6, TS: at.Add(time.Minute), Role: "system", Kind: proto.KindNotice, Text: transcript.CompactNotice},
		{ID: "compact-checkpoint#0", Seq: 7, TS: at.Add(time.Minute + time.Second), Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice},
	}
}

// A bare accepted review carrying a full reason/note in the original
// supervision conversation must close even when the worker's post-result
// compaction poisoned the start-heard gate. The compaction-only tail must not
// block the live-round result proof.
func TestOwnerResultBareAcceptAfterCompactionTail(t *testing.T) {
	t.Run("substantive note in cardless supervision round closes", func(t *testing.T) {
		s, f, todo, at := ownerDeliveryTask(t, nil)
		installCompactTailPoison(t, s, f, todo, at, compactMetaTail(at)...)

		// The latest supervision wake is the cardless shape: source carries only
		// {"kind":"supervision"} and no result turn id.
		input := ownerDeliveryInput(at.Add(time.Nanosecond), true)
		ownerDeliveryHistory(f, todo.Origin, input)

		machine := s.conversationMachine(t.Context(), todo.Origin, "")
		ctx := withToolCaller(t.Context(), machine, todo.Origin)
		_, err := s.runTool(ctx, "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
			"verdict": reviewAccepted,
			"note":    investigationAnswer,
		}))
		if err != nil {
			t.Fatalf("compact-only tail must not block the proven result: %v", err)
		}
		assertOwnerResultClosed(t, s, todo.ID, assistantwire.TodoPhaseDone)
		assertOwnerResultNotice(t, s, todo, at)
	})

	t.Run("substantive reason in cardless supervision round closes", func(t *testing.T) {
		s, f, todo, at := ownerDeliveryTask(t, nil)
		installCompactTailPoison(t, s, f, todo, at, compactMetaTail(at)...)

		// The review carries the full result in both reason and note; the
		// delivery proof accepts the result in either field.
		input := ownerDeliveryInput(at.Add(time.Nanosecond), true)
		ownerDeliveryHistory(f, todo.Origin, input)

		_, err := s.runTool(t.Context(), "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
			"verdict": reviewAccepted,
			"reason":  investigationAnswer,
			"note":    "full investigation record attached in the supervision thread",
		}))
		if err != nil {
			t.Fatalf("a substantive reason must prove the delivered result: %v", err)
		}
		assertOwnerResultClosed(t, s, todo.ID, assistantwire.TodoPhaseDone)
		assertOwnerResultNotice(t, s, todo, at)
	})

	t.Run("visible reply to the bound result wake closes", func(t *testing.T) {
		s, f, todo, at := ownerDeliveryTask(t, nil)
		installCompactTailPoison(t, s, f, todo, at, compactMetaTail(at)...)

		turn, ok := s.turnOf(t.Context(), todo.ID)
		if !ok {
			t.Fatal("missing judged turn")
		}
		input := ownerDeliveryInput(at.Add(time.Nanosecond), true)
		input.Source.ConversationID = todo.Origin
		input.Source.TaskResultTurnID = proto.TaskResultTurnID(receiptID(todo.ID, turn))
		items := ownerDeliveryReply(input, input.TS)
		ownerDeliveryHistory(f, todo.Origin, items...)

		_, err := s.runTool(t.Context(), "server", todo.Origin, "task_review",
			reviewRaw(t, todo.ID, map[string]any{"verdict": reviewAccepted}))
		if err != nil {
			t.Fatalf("the visible reply must settle the compact-poisoned task: %v", err)
		}
		assertOwnerResultClosed(t, s, todo.ID, assistantwire.TodoPhaseDone)
	})

	t.Run("empty result still refused", func(t *testing.T) {
		s, f, todo, at := ownerDeliveryTask(t, nil)
		installCompactTailPoison(t, s, f, todo, at, compactMetaTail(at)...)
		input := ownerDeliveryInput(at.Add(time.Nanosecond), true)
		ownerDeliveryHistory(f, todo.Origin, input)

		_, err := s.runTool(t.Context(), "server", todo.Origin, "task_review",
			reviewRaw(t, todo.ID, map[string]any{"verdict": reviewAccepted}))
		assertOwnerResultRefused(t, s, todo.ID, err)
	})

	t.Run("supervisor caller on another machine refused", func(t *testing.T) {
		s, f, todo, at := ownerDeliveryTask(t, nil)
		installCompactTailPoison(t, s, f, todo, at, compactMetaTail(at)...)
		input := ownerDeliveryInput(at.Add(time.Nanosecond), true)
		ownerDeliveryHistory(f, todo.Origin, input)

		ctx := withToolCaller(t.Context(), "machine-not-the-origin", todo.Origin)
		_, err := s.runTool(ctx, "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
			"verdict": reviewAccepted, "note": investigationAnswer,
		}))
		assertOwnerResultRefused(t, s, todo.ID, err)
	})

	// A real resume after the judged result is not a compaction fragment: the
	// worker page opens a new user prompt and new assistant activity. The gate
	// must keep refusing even when the supervision round carries a full note.
	t.Run("genuine resume after result still refused", func(t *testing.T) {
		s, f, todo, at := ownerDeliveryTask(t, nil)
		resumeAt := at.Add(time.Minute)
		resumeTail := []proto.Item{
			{ID: "resume-prompt#0", Seq: 6, TS: resumeAt, Role: "user", Kind: proto.KindText, Text: "Also check the second sample."},
			{ID: "resume-reply#1", Seq: 7, TS: resumeAt.Add(time.Second), Role: "assistant", Kind: proto.KindText, Text: "Checking the second sample now."},
		}
		installCompactTailPoison(t, s, f, todo, at, resumeTail...)
		input := ownerDeliveryInput(at.Add(time.Nanosecond), true)
		ownerDeliveryHistory(f, todo.Origin, input)

		_, err := s.runTool(t.Context(), "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
			"verdict": reviewAccepted, "note": investigationAnswer,
		}))
		assertOwnerResultRefused(t, s, todo.ID, err)
	})

	// A newer Working edge whose runtime row has not been re-settled into the
	// ledger turn (turn.Work stays on the judged stretch) is the pre-row resume
	// race even when the page already shows compaction notices. The predicate's
	// stretch-currency check must keep the gate closed; this is the same shape
	// as the existing "Agent resumed" guard.
	t.Run("working mark moved without ledger resettlement still refused", func(t *testing.T) {
		s, f, todo, at := ownerDeliveryTask(t, nil)
		agent := todoNow(s, todo.ID).Agents[0]
		f.mu.Lock()
		base := append([]proto.Item(nil), f.sentItems[agent.SessionID]...)
		f.mu.Unlock()
		ownerDeliveryHistory(f, agent.SessionID, append(base, compactMetaTail(at)...)...)

		poison := time.Now().UTC()
		s.tasks.mu.Lock()
		s.tasks.working[todo.ID] = poison
		s.tasks.mu.Unlock()
		// Deliberately do not rewrite the ledger turn's Work: the newer start
		// was heard but its row never re-settled the turn.

		input := ownerDeliveryInput(at.Add(time.Nanosecond), true)
		ownerDeliveryHistory(f, todo.Origin, input)

		_, err := s.runTool(t.Context(), "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
			"verdict": reviewAccepted,
			"reason":  "The read-only attribution is complete with a closed first-hand evidence chain.",
			"note":    investigationAnswer,
		}))
		assertOwnerResultRefused(t, s, todo.ID, err)
	})
}
