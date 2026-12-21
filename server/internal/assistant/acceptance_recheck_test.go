//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestUserCheckRequiresCurrentDeliveryProof(t *testing.T) {
	for _, change := range []string{"floor", "missing proof unmerged", "legacy policy unmerged", "reopened"} {
		t.Run(change, func(t *testing.T) {
			s, todo, forge := linkRoleTask(t)
			s.setTaskStage(t.Context(), todo.ID, "review", changedDeliveryPR)
			setDeliveryGate(t, s, deliveryGateOff)
			if change == "reopened" {
				if _, err := acceptReview(s, todo.ID, nil); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := acceptReview(s, todo.ID, map[string]any{"user_check": true}); err != nil {
				t.Fatal(err)
			}
			if change == "missing proof unmerged" || change == "legacy policy unmerged" {
				setDeliveryGate(t, s, deliveryGateMerged)
				if _, _, err := s.updateSupervision(t.Context(), todo.ID, func(v *Supervision) bool {
					review := ownerDeliveryReview(v)
					if change == "missing proof unmerged" {
						review.VerifiedDelivery = nil
					} else {
						review.VerifiedDelivery.Gate = ""
						review.VerifiedDelivery.DeliverySnapshot = false
					}
					return true
				}); err != nil {
					t.Fatal(err)
				}
			} else {
				setDeliveryGate(t, s, deliveryGateMerged)
			}
			rejectChangedPass(t, s, todo.ID)
			cur := todoNow(s, todo.ID)
			if cur.DoneAt != nil || pendingDeliveryRecheck(cur.Supervision) == nil {
				t.Fatal("stale Pass did not queue a recheck")
			}
			if (change == "floor" || change == "reopened") && forge.calls != 0 {
				t.Fatalf("policy floor change should reject locally without forge calls, got %d", forge.calls)
			}
		})
	}
}

func TestChangedDeliveryPassPersistsReviewRequest(t *testing.T) {
	store := repositorystore.New(todoTestDB(t))
	s, _, todo := changedDeliveryFixture(t, store, store)
	asked := askOf(s, todo.ID).AskedAt.Format(timeKeyLayout)
	for range 2 {
		if rec := passTodo(s, todo.ID, asked); rec.Code != 422 || !strings.Contains(rec.Body.String(), "todo_accept_delivery_changed") {
			t.Fatalf("refusal: %d %s", rec.Code, rec.Body.String())
		}
	}
	row := todoRecheckRow(t, s, "/api/v1/todos", todo.ID)
	if st := row.Supervision.Status; st == nil || st.Reason != "repository" || !st.Queued {
		t.Fatalf("missing waiting projection: %+v", st)
	}
	if r := row.Supervision.Reviews; len(r) == 0 || len(r[len(r)-1].DeliveryReview) == 0 {
		t.Fatalf("waiting state absent from task read projection: %+v", row)
	}
	compact := todoRecheckRow(t, s, "/api/v1/todos?fields=list", todo.ID)
	if got := compact.Supervision.Status; got == nil || *got != *row.Supervision.Status {
		t.Fatalf("compact list lost waiting status: got %+v, want %+v", got, row.Supervision.Status)
	}
	if r := compact.Supervision.Reviews; len(r) == 0 || len(r[len(r)-1].DeliveryReview) != 0 {
		t.Fatal("compact list must keep the review without its delivery recheck ledger")
	}
}

func TestChangedDeliveryCannotClosesWithoutPass(t *testing.T) {
	store := repositorystore.New(todoTestDB(t))
	s, _, todo := changedDeliveryFixture(t, store, store)
	rejectChangedPass(t, s, todo.ID)
	if pendingDeliveryRecheck(todoNow(s, todo.ID).Supervision) == nil {
		t.Fatal("expected a pending delivery recheck")
	}
	reviewTask(t, s, todo.ID, map[string]any{"verdict": "accepted", "outcome": "cannot", "reason": "No access", "user_check": false})
	closed := todoNow(s, todo.ID)
	review := triageLatestReview(closed.Supervision)
	if closed.DoneAt == nil || review == nil || !review.Cannot || review.UserCheck || review.VerifiedDelivery != nil || pendingDeliveryRecheck(closed.Supervision) != nil {
		t.Fatalf("cannot left a pending review or claimed delivery: %+v", review)
	}
	if _, ready, err := s.prerequisiteSatisfied(t.Context(), closed, true, true); err != nil || ready {
		t.Fatalf("require_accepted_after: ready=%v, err=%v", ready, err)
	}
}

func TestChangedDeliveryPassRequestsAssignedSupervisorOnce(t *testing.T) {
	for _, target := range []string{"conv1", "lead"} {
		t.Run(target, func(t *testing.T) {
			ctx := t.Context()
			store := repositorystore.New(todoTestDB(t))
			s, f, todo := changedDeliveryFixture(t, store, store)
			f.mu.Lock()
			f.known["lead"] = true
			f.mu.Unlock()
			f.setSessions("server", proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle}, proto.Session{SessionID: "lead", MachineID: "server", Assistant: true, Status: proto.StatusIdle})
			if _, _, err := s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool { v.Supervisor = target; return true }); err != nil {
				t.Fatal(err)
			}
			asked := askOf(s, todo.ID).AskedAt.Format(timeKeyLayout)
			for range 3 {
				if rec := passTodo(s, todo.ID, asked); rec.Code != 422 {
					t.Fatalf("Pass=%d %s", rec.Code, rec.Body.String())
				}
			}
			if target == "conv1" {
				var group sync.WaitGroup
				statuses := make(chan int, 10)
				for range 10 {
					group.Go(func() { statuses <- passTodo(s, todo.ID, asked).Code })
				}
				group.Wait()
				close(statuses)
				for code := range statuses {
					if code != 422 {
						t.Fatalf("concurrent Pass=%d", code)
					}
				}
			}
			s.sendDigest(ctx)
			waitFor(t, "review request delivered", func() bool { return recheckRequests(f, target, todo.ID) > 0 })
			s.sendDigest(ctx)
			if got := recheckRequests(f, target, todo.ID); got != 1 {
				t.Fatalf("same change sent %d review requests", got)
			}
			other := map[string]string{"conv1": "lead", "lead": "conv1"}[target]
			if got := recheckRequests(f, other, todo.ID); got != 0 {
				t.Fatalf("request went to wrong supervisor: %s", other)
			}
		})
	}
}

// recheckRow is what a to-do list says of a task's delivery recheck.
type recheckRow struct {
	ID          string `json:"id"`
	Supervision struct {
		Status  *acceptanceRecheckStatus `json:"acceptance_recheck"`
		Reviews []struct {
			Verdict        string          `json:"verdict"`
			DeliveryReview json.RawMessage `json:"delivery_recheck"`
		} `json:"reviews"`
	} `json:"supervision"`
}

// todoRecheckRow is task id's row in the to-do list at path.
func todoRecheckRow(t *testing.T, s *Service, path, id string) recheckRow {
	t.Helper()
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	var body struct{ Todos []recheckRow }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, row := range body.Todos {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("task absent from %s: %s", path, rec.Body.String())
	return recheckRow{}
}

// readDeliveryRecheck is the delivery recheck of the task's latest accepted review (nil: none).
func readDeliveryRecheck(t *testing.T, s *Service, id string) (v map[string]any) {
	t.Helper()
	reviews := todoRecheckRow(t, s, "/api/v1/todos", id).Supervision.Reviews
	for i := len(reviews) - 1; i >= 0; i-- {
		if reviews[i].Verdict == "accepted" {
			_ = json.Unmarshal(reviews[i].DeliveryReview, &v)
			return v
		}
	}
	return nil
}

func TestChangedDeliveryRequiresFreshReviewAndOwnerPass(t *testing.T) {
	ctx := t.Context()
	store := repositorystore.New(todoTestDB(t))
	s, _, todo := changedDeliveryFixture(t, store, store)
	passTodo(s, todo.ID, askOf(s, todo.ID).AskedAt.Format(timeKeyLayout))
	waiting := readDeliveryRecheck(t, s, todo.ID)
	if waiting == nil {
		t.Fatal("review wait missing")
	}
	key := waiting["key"].(string)
	args := map[string]any{"todo_id": todo.ID, "verdict": "accepted", "checks": completeReviewChecks(todoNow(s, todo.ID))}
	if _, err := runJSON(t, s, "conv1", "task_review", args); err == nil || !strings.Contains(err.Error(), "delivery_review_key") {
		t.Fatalf("unconfirmed review accepted or wrong refusal: %v", err)
	}
	args["delivery_review_key"] = key
	if err := changeDelivery(ctx, store, todo.ID, changedDeliveryPR3); err != nil {
		t.Fatal(err)
	}
	if _, err := runJSON(t, s, "conv1", "task_review", args); err == nil {
		t.Fatal("old review cleared a newer delivery")
	}
	latest := readDeliveryRecheck(t, s, todo.ID)
	if latest == nil || latest["key"] == key {
		t.Fatal("new delivery did not retain a fresh waiting request")
	}
	args["delivery_review_key"] = latest["key"]
	if _, err := runJSON(t, s, "conv1", "task_review", args); err != nil {
		t.Fatalf("latest re-review: %v", err)
	}
	if readDeliveryRecheck(t, s, todo.ID) != nil {
		t.Fatal("fresh acceptance did not clear waiting state")
	}
	if todoNow(s, todo.ID).DoneAt != nil {
		t.Fatal("supervisor consumed the owner's Pass")
	}
	if rec := passTodo(s, todo.ID, askOf(s, todo.ID).AskedAt.Format(timeKeyLayout)); rec.Code != 200 || todoNow(s, todo.ID).DoneAt == nil {
		t.Fatalf("owner Pass was not restored: %d %s", rec.Code, rec.Body.String())
	}
}

// changedDeliveryFixture uses the same persistent store for repository metadata and the review ledger: a task whose
// delivery was accepted with the owner's check asked, then changed.
func changedDeliveryFixture(t *testing.T, st Store, store *repositorystore.Store) (*Service, *fakeHub, Todo) {
	t.Helper()
	s, hub, todo := ownerDeliveryFixture(t, st, store, &fakeForge{merged: true})
	if err := changeDelivery(t.Context(), store, todo.ID, changedDeliveryPR2); err != nil {
		t.Fatal(err)
	}
	return s, hub, todo
}

func ownerDeliveryFixture(t *testing.T, st Store, store *repositorystore.Store, forge *fakeForge) (*Service, *fakeHub, Todo) {
	t.Helper()
	ctx := t.Context()
	s, f, todo, _, _ := conclusionServiceOn(t, st, false)
	s.deploy.forge = forge
	if err := changeDelivery(ctx, store, todo.ID, changedDeliveryPR); err != nil {
		t.Fatal(err)
	}
	s.setTaskStage(ctx, todo.ID, "deploy", changedDeliveryPR)
	waitsForReview(t, s, f, todo.ID, "Ready for owner verification")
	f.judge = `{"changed":"Updated layout","link":"","how":"Inspect task"}`
	reviewTask(t, s, todo.ID, map[string]any{"verdict": "accepted", "user_check": true, "checks": completeReviewChecks(todoNow(s, todo.ID))})
	return s, f, todo
}

const (
	changedDeliveryPR  = "https://github.com/example/app/pull/42"
	changedDeliveryPR2 = "https://github.com/example/app/pull/43"
	changedDeliveryPR3 = "https://github.com/example/app/pull/44"
	changedDeliveryPR4 = "https://github.com/example/app/pull/45"
)

// changeDelivery adds a new delivery-role PR link, so the substantive delivery set has changed.
func changeDelivery(ctx context.Context, store *repositorystore.Store, id, prURL string) error {
	_, _, err := store.ImportTodoRepositoryLinkDetails(ctx, id, []repository.LinkInput{{URL: prURL, Role: repository.LinkRoleDelivery}}, "explicit")
	return err
}

// passTodo is the owner's Pass on id's ask of asked.
func passTodo(s *Service, id, asked string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/todos/"+id+"/accept", strings.NewReader(`{"asked_at":"`+asked+`"}`)))
	return rec
}

// recheckRequests counts the review requests about id sent to conversation sid.
func recheckRequests(f *fakeHub, sid, id string) (n int) {
	for _, text := range sendsToConversation(f, sid) {
		if strings.Contains(text, "delivery_review_key") && strings.Contains(text, id) {
			n++
		}
	}
	return n
}

func rejectChangedPass(t *testing.T, s *Service, id string) {
	t.Helper()
	if rec := passTodo(s, id, askOf(s, id).AskedAt.Format(timeKeyLayout)); rec.Code != 422 {
		t.Fatalf("Pass=%d %s", rec.Code, rec.Body.String())
	}
}

func TestChangedDeliveryRetryAndRestartDoNotDuplicate(t *testing.T) {
	ctx := t.Context()
	store := repositorystore.New(todoTestDB(t))
	s, f, todo := changedDeliveryFixture(t, store, store)
	putSupervisionMode(t, s, "off")
	rejectChangedPass(t, s, todo.ID)
	p := pendingDeliveryRecheck(todoNow(s, todo.ID).Supervision)
	if p == nil || p.QueuedAt != nil {
		t.Fatal("refused queue must retain an unsent wait")
	}
	stopSupervisionTimers(s)
	next, nf := restartedService(t, store)
	if err := next.ensureTodosLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	if pendingDeliveryRecheck(todoNow(next, todo.ID).Supervision) == nil {
		t.Fatal("restart lost waiting record")
	}
	putSupervisionMode(t, next, "all")
	next.sweepAcceptanceRechecks(ctx)
	next.sendDigest(ctx)
	count := func(f *fakeHub) int { return recheckRequests(f, "conv1", todo.ID) }
	waitFor(t, "restarted review request", func() bool { return count(nf) == 1 })
	// Simulate a crash after the durable send but before its ledger receipt was stored.
	_, _, err := next.updateSupervision(ctx, todo.ID, func(v *Supervision) bool {
		r := ownerDeliveryReview(v)
		copy := *r.DeliveryRecheck
		copy.QueuedAt = nil
		r.DeliveryRecheck = &copy
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	stopSupervisionTimers(next)
	last, lf := restartedService(t, store)
	if err := last.ensureTodosLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	last.sweepAcceptanceRechecks(ctx)
	last.sendDigest(ctx)
	if count(f)+count(nf)+count(lf) != 1 {
		t.Fatal("same delivery was sent twice after restart")
	}
	if pendingDeliveryRecheck(todoNow(last, todo.ID).Supervision).QueuedAt == nil {
		t.Fatal("retry did not recover durable queue receipt")
	}
}

type recheckRaceStore struct {
	Store *repositorystore.Store
	armed atomic.Bool
}

func (d *recheckRaceStore) PutTodoSupervision(ctx context.Context, r db.TodoSupervisionRow) error {
	if r.StateGuard.Delivery != nil && d.armed.CompareAndSwap(true, false) {
		if err := changeDelivery(ctx, d.Store, r.TodoID, changedDeliveryPR4); err != nil {
			return err
		}
	}
	return d.Store.PutTodoSupervision(ctx, r)
}
func TestChangedDeliveryReviewCommitRejectsConcurrentChange(t *testing.T) {
	store := repositorystore.New(todoTestDB(t))
	race := &recheckRaceStore{Store: store}
	s, _, todo := changedDeliveryFixture(t, overrideRepos(store, race), store)
	rejectChangedPass(t, s, todo.ID)
	key := pendingDeliveryRecheck(todoNow(s, todo.ID).Supervision).Key
	race.armed.Store(true)
	_, err := runJSON(t, s, "conv1", "task_review", map[string]any{"todo_id": todo.ID, "verdict": "accepted", "delivery_review_key": key, "checks": completeReviewChecks(todoNow(s, todo.ID))})
	if err == nil {
		t.Fatal("concurrent delivery change cleared review wait")
	}
	p := pendingDeliveryRecheck(todoNow(s, todo.ID).Supervision)
	if p == nil || p.Key == key || todoNow(s, todo.ID).DoneAt != nil {
		t.Fatal("latest delivery must retain a new wait and owner Pass")
	}
}

type recheckFaultStore struct {
	Store *repositorystore.Store
	fail  atomic.Bool
}

func (d *recheckFaultStore) PutTodoSupervision(ctx context.Context, r db.TodoSupervisionRow) error {
	if d.fail.Load() && strings.Contains(string(r.Reviews), `"delivery_recheck"`) {
		return errors.New("review ledger unavailable")
	}
	return d.Store.PutTodoSupervision(ctx, r)
}
func TestChangedDeliveryRequestWriteFailureRemainsRetryable(t *testing.T) {
	store := repositorystore.New(todoTestDB(t))
	fault := &recheckFaultStore{Store: store}
	s, _, todo := changedDeliveryFixture(t, overrideRepos(store, fault), store)
	fault.fail.Store(true)
	rec := passTodo(s, todo.ID, askOf(s, todo.ID).AskedAt.Format(timeKeyLayout))
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "todo_accept_store_unavailable") {
		t.Fatalf("lost request must be retryable: %d %s", rec.Code, rec.Body.String())
	}
	if todoNow(s, todo.ID).DoneAt != nil || pendingDeliveryRecheck(todoNow(s, todo.ID).Supervision) != nil {
		t.Fatal("failed save must not pretend a request was recorded")
	}
	fault.fail.Store(false)
	rejectChangedPass(t, s, todo.ID)
	if pendingDeliveryRecheck(todoNow(s, todo.ID).Supervision) == nil {
		t.Fatal("retry did not persist recheck")
	}
}

func TestOwnerPassAllowsLegacyMissingProofWhenDeliveryQualifies(t *testing.T) {
	missingProof := func(review *TaskReview) { review.VerifiedDelivery = nil }
	preSnapshot := func(review *TaskReview) {
		proof := review.VerifiedDelivery
		proof.DeliverySnapshot, proof.DeliveryPRs, proof.DeliveryIssues = false, nil, nil
	}
	for _, tc := range []struct {
		name                           string
		merged                         bool
		forgeErr                       error
		mutateProof                    func(*TaskReview)
		wantCode                       int
		wantRecheck, wantNoForge, live bool
	}{
		{name: "legacy missing proof with merged PR", merged: true, mutateProof: missingProof, wantCode: http.StatusOK},
		{name: "inherited live with commitless hub", live: true, merged: true, mutateProof: missingProof, wantCode: http.StatusOK},
		{name: "missing gate and snapshot", merged: true, wantCode: http.StatusOK, mutateProof: func(review *TaskReview) {
			preSnapshot(review)
			review.VerifiedDelivery.Gate = ""
		}},
		{name: "pre-snapshot proof skips forge", merged: true, mutateProof: preSnapshot, wantCode: http.StatusOK, wantNoForge: true},
		{name: "unmerged PR still blocks", mutateProof: missingProof, wantCode: http.StatusUnprocessableEntity, wantRecheck: true},
		{name: "unavailable forge is retryable", forgeErr: errors.New("github unavailable"), mutateProof: missingProof, wantCode: http.StatusServiceUnavailable},
		{name: "GitHub not connected", forgeErr: errGitHubUnconfigured, mutateProof: missingProof, wantCode: http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := repositorystore.New(todoTestDB(t))
			forge := &fakeForge{merged: true}
			s, _, todo := ownerDeliveryFixture(t, store, store, forge)
			if tc.live {
				setDeliveryGate(t, s, deliveryGateLive)
				s.deploy.hubBuild = func(context.Context) (string, string, error) { return "dev", "", nil }
			}
			if _, _, err := s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool {
				tc.mutateProof(ownerDeliveryReview(v))
				return true
			}); err != nil {
				t.Fatal(err)
			}
			forge.mu.Lock()
			forge.calls = 0
			forge.merged = tc.merged
			forge.err = tc.forgeErr
			forge.mu.Unlock()

			rec := passTodo(s, todo.ID, askOf(s, todo.ID).AskedAt.Format(timeKeyLayout))
			if rec.Code != tc.wantCode {
				t.Fatalf("Pass=%d %s, want %d", rec.Code, rec.Body.String(), tc.wantCode)
			}
			cur := todoNow(s, todo.ID)
			if (cur.DoneAt != nil) != (tc.wantCode == http.StatusOK) {
				t.Fatalf("unexpected closure after Pass: done=%v", cur.DoneAt)
			}
			if tc.forgeErr == errGitHubUnconfigured && (!strings.Contains(rec.Body.String(), "delivery_gate") || !askOf(s, todo.ID).AcceptedAt.IsZero()) {
				t.Fatalf("missing recovery guidance or consumed Pass: %s", rec.Body.String())
			}
			if (pendingDeliveryRecheck(cur.Supervision) != nil) != tc.wantRecheck {
				t.Fatalf("recheck=%v, want %v", pendingDeliveryRecheck(cur.Supervision) != nil, tc.wantRecheck)
			}
			if tc.wantNoForge && forge.calls != 0 {
				t.Fatalf("expected zero forge calls, got %d", forge.calls)
			}
		})
	}
}

func TestOwnerPassIgnoresMetadataOnlyRepoRevisionBump(t *testing.T) {
	for _, tc := range []string{"pr title refresh", "reference link added", "metadata bump during pending recheck"} {
		t.Run(tc, func(t *testing.T) {
			ctx := t.Context()
			store := repositorystore.New(todoTestDB(t))
			s, _, todo := ownerDeliveryFixture(t, store, store, &fakeForge{merged: true})

			beforeRev := *ownerDeliveryReview(todoNow(s, todo.ID).Supervision).VerifiedDelivery.RepoRevision
			switch tc {
			case "pr title refresh":
				if err := store.SetTodoPRLinkTitle(ctx, todo.ID, changedDeliveryPR, "Polled PR Title"); err != nil {
					t.Fatal(err)
				}
			case "reference link added":
				if _, _, err := store.ImportTodoRepositoryLinkDetails(ctx, todo.ID, []repository.LinkInput{{URL: changedDeliveryPR2, Role: repository.LinkRoleReference}}, "explicit"); err != nil {
					t.Fatal(err)
				}
			case "metadata bump during pending recheck":
				if err := changeDelivery(ctx, store, todo.ID, changedDeliveryPR2); err != nil {
					t.Fatal(err)
				}
				rejectChangedPass(t, s, todo.ID)
				key := pendingDeliveryRecheck(todoNow(s, todo.ID).Supervision).Key
				if err := store.SetTodoPRLinkTitle(ctx, todo.ID, changedDeliveryPR, "Polled During Recheck"); err != nil {
					t.Fatal(err)
				}
				args := map[string]any{"todo_id": todo.ID, "verdict": "accepted", "delivery_review_key": key, "checks": completeReviewChecks(todoNow(s, todo.ID))}
				if _, err := runJSON(t, s, "conv1", "task_review", args); err != nil {
					t.Fatalf("metadata-only title refresh invalidated pending recheck key: %v", err)
				}
				if rec := passTodo(s, todo.ID, askOf(s, todo.ID).AskedAt.Format(timeKeyLayout)); rec.Code != http.StatusOK {
					t.Fatalf("restored Pass failed: %d %s", rec.Code, rec.Body.String())
				}
				return
			}
			afterSet, err := store.TodoRepositories(ctx, todo.ID)
			if err != nil || afterSet.Revision <= beforeRev {
				t.Fatalf("fixture did not bump repo_revision: before=%d after=%d err=%v", beforeRev, afterSet.Revision, err)
			}
			rec := passTodo(s, todo.ID, askOf(s, todo.ID).AskedAt.Format(timeKeyLayout))
			if rec.Code != http.StatusOK {
				t.Fatalf("metadata-only bump blocked Pass: %d %s", rec.Code, rec.Body.String())
			}
			cur := todoNow(s, todo.ID)
			if cur.DoneAt == nil || pendingDeliveryRecheck(cur.Supervision) != nil {
				t.Fatalf("metadata-only bump did not close cleanly: done=%v recheck=%v", cur.DoneAt != nil, pendingDeliveryRecheck(cur.Supervision))
			}
		})
	}
}

func TestOwnerPassRejectsSubstantiveDeliveryChanges(t *testing.T) {
	for _, tc := range []string{"new delivery pr", "pr head sha changed", "new delivery issue"} {
		t.Run(tc, func(t *testing.T) {
			ctx := t.Context()
			store := repositorystore.New(todoTestDB(t))
			s, f, todo, _, _ := conclusionServiceOn(t, store, false)
			s.deploy.forge = &fakeForge{merged: true, issueState: "closed"}
			if _, _, err := store.ImportTodoRepositoryLinkDetails(ctx, todo.ID, []repository.LinkInput{{URL: changedDeliveryPR, Role: repository.LinkRoleDelivery}}, "explicit"); err != nil {
				t.Fatal(err)
			}
			s.setTaskStage(ctx, todo.ID, "deploy", changedDeliveryPR)
			if tc == "pr head sha changed" {
				s.todos.mu.Lock()
				s.todos.todos[todo.ID].PRStatus = &TodoPRStatus{URL: changedDeliveryPR, State: "merged", HeadOID: "1111111111111111111111111111111111111111"}
				s.todos.mu.Unlock()
			}
			waitsForReview(t, s, f, todo.ID, "Ready for owner verification")
			f.judge = `{"changed":"Updated","link":"","how":"Inspect"}`
			reviewTask(t, s, todo.ID, map[string]any{"verdict": "accepted", "user_check": true, "checks": completeReviewChecks(todoNow(s, todo.ID))})

			switch tc {
			case "new delivery pr":
				if err := changeDelivery(ctx, store, todo.ID, changedDeliveryPR2); err != nil {
					t.Fatal(err)
				}
			case "pr head sha changed":
				s.todos.mu.Lock()
				s.todos.todos[todo.ID].PRStatus = &TodoPRStatus{URL: changedDeliveryPR, State: "merged", HeadOID: "2222222222222222222222222222222222222222"}
				s.todos.mu.Unlock()
			case "new delivery issue":
				if _, _, err := store.ImportTodoRepositoryLinkDetails(ctx, todo.ID, []repository.LinkInput{{URL: "https://github.com/example/app/issues/99", Role: repository.LinkRoleDelivery}}, "explicit"); err != nil {
					t.Fatal(err)
				}
			}

			rejectChangedPass(t, s, todo.ID)
			cur := todoNow(s, todo.ID)
			if cur.DoneAt != nil || pendingDeliveryRecheck(cur.Supervision) == nil {
				t.Fatalf("substantive change (%s) was not blocked with recheck", tc)
			}
		})
	}
}
