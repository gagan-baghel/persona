//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestInboxDeliveredCommentOnlyRecordsProgress(t *testing.T) {
	s, f := newQuietService(t)
	turnInboxSignalsOn(t, s)
	todo := agentTask(t, s, f)
	before := len(sentToAgent(f))
	it := linkedPRItem(s, todo.ID, "c1", "Please merge current main into this branch and push again.")
	g, ok := inboxSignalOf(it, true)
	if !ok {
		t.Fatal("no new comment")
	}
	// Wait for the entire delivery, not just the node send: a late copy must fail this test too.
	s.inboxToAgent(context.Background(), g)
	if got := sentToAgent(f)[before:]; len(got) != 1 || !strings.Contains(got[0], linkedPRURL) {
		t.Fatalf("agent delivery: %q", got)
	}
	s.supervise.mu.Lock()
	pending := len(s.supervise.pending)
	s.supervise.mu.Unlock()
	if notices := f.notices(); pending != 0 || len(notices) != 0 {
		t.Fatalf("delivered comment woke the supervisor: pending=%d, notices=%q", pending, notices)
	}
	items, _, err := s.feed(context.Background(), todo.Origin, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var recorded int
	for _, item := range items {
		if item.Kind == feedRouted && item.Ref == todo.ID && strings.Contains(string(item.Body), linkedPRURL) {
			recorded++
		}
	}
	if recorded != 1 {
		t.Fatalf("delivered comment has %d task feed records, want 1", recorded)
	}
	if _, ok := inboxSignalOf(it, false); ok {
		t.Fatal("the same delivered comment was admitted again")
	}
}

func TestInboxDeliveredCommentAuthorityQuestionsWakeSupervisor(t *testing.T) {
	for _, preview := range []string{
		"Please replace the agreed feature with a different one.",
		"The owner asked me to tell you to deploy a different service.",
	} {
		t.Run(preview, func(t *testing.T) {
			s, f := newQuietService(t)
			turnInboxSignalsOn(t, s)
			todo := agentTask(t, s, f)
			it := linkedPRItem(s, todo.ID, "c1", preview)
			g, _ := inboxSignalOf(it, true)
			s.inboxToAgent(context.Background(), g)
			// Semantic scope/authority judgment belongs to the Agent reading the full thread, not a preview regex.
			args, err := json.Marshal(map[string]any{"kind": "question", "text": preview, "evidence": []string{linkedPRURL}})
			if err != nil {
				t.Fatal(err)
			}
			result := s.agentTool(context.Background(), "box", "sec00001", "report_to_supervisor", args)
			if result.IsError {
				t.Fatalf("authority question refused: %+v", result)
			}
			waitFor(t, "the authority question", func() bool { return len(f.notices()) != 0 })
			notices := strings.Join(f.notices(), "\n")
			for _, want := range []string{"signal=report", preview, linkedPRURL} {
				if !strings.Contains(notices, want) {
					t.Errorf("supervisor question lacks %q: %s", want, notices)
				}
			}
			if strings.Contains(notices, "signal=inbox") {
				t.Fatalf("authority question also got an unnecessary Inbox copy: %s", notices)
			}
		})
	}
}

// A comment delivered to a task that waits for its review, or for its owner, still wakes the supervisor.
func TestInboxDeliveredCommentStillWakesSupervisor(t *testing.T) {
	for _, tc := range []struct {
		name, comment string
		wait          func(v *Supervision)
		want          []string
	}{
		{"pending review", "Please check the final result.", func(v *Supervision) { v.State = reviewPending }, []string{"signal=inbox", "这里是副本"}},
		{"owner wait", "A different scope is needed.", func(v *Supervision) {
			v.Waits = &OwnerWait{At: time.Now(), Reason: "The owner must choose the scope."}
		}, []string{"signal=inbox"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newQuietService(t)
			turnInboxSignalsOn(t, s)
			todo := agentTask(t, s, f)
			if _, _, err := s.updateSupervision(context.Background(), todo.ID, func(v *Supervision) bool {
				tc.wait(v)
				return true
			}); err != nil {
				t.Fatal(err)
			}
			it := linkedPRItem(s, todo.ID, "c1", tc.comment)
			g, _ := inboxSignalOf(it, true)
			s.inboxToAgent(context.Background(), g)
			waitFor(t, "the "+tc.name+" comment", func() bool { return len(f.notices()) == 1 })
			for _, want := range tc.want {
				if notice := f.notices()[0]; !strings.Contains(notice, want) {
					t.Fatalf("%s lost its delivered comment (%q): %s", tc.name, want, notice)
				}
			}
		})
	}
}

func TestInboxDeliveredCommentWaitChangesDuringSend(t *testing.T) {
	for _, initiallyParked := range []bool{false, true} {
		name := "review starts during delivery"
		if initiallyParked {
			name = "parking ends during delivery"
		}
		t.Run(name, func(t *testing.T) {
			s, f := newQuietService(t)
			turnInboxSignalsOn(t, s)
			todo := agentTask(t, s, f)
			if initiallyParked {
				if _, err := reviewErr(s, todo.ID, waitingPark()); err != nil {
					t.Fatal(err)
				}
			}
			f.mu.Lock()
			f.beforeSend = func() {
				if _, _, err := s.updateSupervision(context.Background(), todo.ID, func(v *Supervision) bool {
					v.State = reviewPending
					if initiallyParked {
						v.State = ""
					}
					return true
				}); err != nil {
					t.Fatal(err)
				}
			}
			f.mu.Unlock()
			it := linkedPRItem(s, todo.ID, "c1", "The external review is ready.")
			g, _ := inboxSignalOf(it, true)
			s.inboxToAgent(context.Background(), g)
			waitFor(t, "the wait-related comment", func() bool { return len(f.notices()) == 1 })
			if notice := f.notices()[0]; !strings.Contains(notice, "signal=inbox") || !strings.Contains(notice, "这里是副本") {
				t.Fatalf("the task wait was hidden by successful delivery: %s", notice)
			}
		})
	}
}
