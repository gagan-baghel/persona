package kbhistory

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/sdk/go/history"
)

func TestReviewUnavailableLeavesPlanUntouched(t *testing.T) {
	ht := newHistoryTest(t, directChat(3))
	p := ht.plan(true, nil).(*testPlan)
	before, err := os.ReadFile(p.path())
	if err != nil {
		t.Fatal(err)
	}
	unavailable := func() { ht.selection(func(s *testSelection) { s.Unavailable = true }) }
	ht.src.onEnter = unavailable
	ht.src.chats = append(ht.src.chats, history.HistoryChat{ID: "next", Kind: "group"})
	if got := ht.driver.historyPlanText(t.Context(), testLanguage{}, ht.e, ht.cfg.Sources[0]); got != "selection_unavailable" {
		t.Fatalf("tool response: %s", got)
	}
	ht.d.source = testSource
	cache := &historyAnchorsCache{Anchors: []history.HistoryAnchor{{Chat: "next", Mine: true}}}
	added, err := ht.d.addUnlisted(t.Context(), cache)
	var h *Halt
	if added || !errors.As(err, &h) || h.stop || h.why.Code != "selection_unavailable" {
		t.Fatalf("anchor result: %v, %v", added, err)
	}
	if got, err := os.ReadFile(p.path()); err != nil || string(got) != string(before) || len(ht.notices) != 0 {
		t.Fatalf("changed plan or sent notice: %v, %v", err, ht.notices)
	}
}

func TestRawListingDoesNotInheritConsent(t *testing.T) {
	ht := newHistoryTest(t, directChat(3))
	p := ht.plan(true, nil)
	if err := p.RecordChats([]history.HistoryChat{{ID: "next", Kind: Unlisted}}, ht.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if w, err := p.Check(); err != nil || !w.Changed {
		t.Fatalf("raw listing granted approval: %+v %v", w, err)
	}
}

type failedWithdrawal struct{ Plan }

func (failedWithdrawal) Check() (history.KBHistoryWidening, error) {
	return history.KBHistoryWidening{Changed: true, Count: 1}, nil
}
func (failedWithdrawal) RevokeIfWidened() (int, error) { return 0, os.ErrPermission }

type partialAssets struct{ Assets }

func (a partialAssets) LoadPlan(source string) (Plan, bool, error) {
	if source == "blocked" {
		return failedWithdrawal{}, true, nil
	}
	return a.Assets.LoadPlan(source)
}

func TestFailedWithdrawalAllowsHealthySource(t *testing.T) {
	ht := newHistoryTest(t, directChat(3))
	ht.plan(true, nil)
	bad := ht.cfg.Sources[0]
	bad.Name = "blocked"
	ht.cfg.Sources = append([]history.KBHistorySource{bad}, ht.cfg.Sources...)
	ht.d.assets = func(context.Context) (Assets, error) { return partialAssets{ht.e}, nil }
	ht.run()
	ht.run()
	if ht.state("a").State != history.HistoryDone || len(ht.notices) != 1 || !strings.Contains(ht.notices[0], "plan_save_failed") {
		t.Fatalf("work or notices: %v %v", ht.src.calls, ht.notices)
	}
}

func TestBlockSurvivesStatusFailureAndResets(t *testing.T) {
	ht := newHistoryTest(t, directChat(3))
	ht.plan(true, nil)
	// A directory in place of the status file fails even with elevated privileges.
	path := historyStatusPath(ht.data)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	block := func(code string) { ht.driver.newRun(ht.data).blocked(t.Context(), testSource, NewReason(code)) }
	block("plan_save_failed")
	block("plan_save_failed")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	block("plan_save_failed")
	if st := ht.d.status(testSource); len(ht.notices) != 1 || st.LastStop == nil || st.LastStop.Code != "plan_save_failed" {
		t.Fatalf("recovery: %+v %v", st, ht.notices)
	}
	ht.run()
	block("plan_save_failed")
	if len(ht.notices) != 2 {
		t.Fatalf("run did not reset notices: %v", ht.notices)
	}
	block("plan_unreadable")
	if _, err := ht.driver.Call(t.Context(), "kb_history_resume", []byte(`{"source":"chat"}`)); err != nil {
		t.Fatal(err)
	}
	if st := ht.d.status(testSource); st.State != "idle" {
		t.Fatalf("resume state: %s", st.State)
	}
	block("plan_unreadable")
	if len(ht.notices) != 4 {
		t.Fatalf("resume did not reset notices: %v", ht.notices)
	}
}

func TestHistoryConfigurationChangesEndQuietly(t *testing.T) {
	for _, code := range []string{"disabled", "not_listed"} {
		t.Run(code, func(t *testing.T) {
			ht := newHistoryTest(t, directChat(3))
			ht.plan(true, nil)
			ht.src.onEnter = func() {
				if code == "disabled" {
					ht.cfg.Enabled = false
				} else {
					ht.cfg.Sources = []history.KBHistorySource{{Name: "other"}}
				}
			}
			ht.run()
			if st := ht.d.status(testSource); st.State != "idle" || st.LastStop != nil || len(ht.notices) != 0 {
				t.Fatalf("configuration change: %s %v", st.State, ht.notices)
			}
		})
	}
}

func TestConcurrentBlockClaimsOneNotice(t *testing.T) {
	ht := newHistoryTest(t, directChat(3))
	var sent atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			d := ht.driver.newRun(ht.data)
			d.notify = func(context.Context, string, historyReason) {
				if st := d.status(testSource); st.State != "not_approved" || st.LastStop == nil {
					t.Error("notice preceded status")
				}
				sent.Add(1)
			}
			d.blocked(t.Context(), testSource, NewReason("plan_changed", "count", "1"))
			d.blocked(t.Context(), testSource, NewReason("not_approved"))
		})
	}
	wg.Wait()
	if sent.Load() != 1 {
		t.Fatalf("sent %d notices", sent.Load())
	}
}
