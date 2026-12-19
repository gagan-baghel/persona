//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type ownerPassFailureStore struct {
	failure error
}

func (d *ownerPassFailureStore) ReviewTodo(context.Context, string, string, bool, time.Time, *db.TodoSupervisionRow, *db.FeedRow, db.TodoReviewGuard, func() error) (*db.TodoRow, bool, error) {
	return nil, false, d.failure
}

func TestOwnerPassReportsClosureFailure(t *testing.T) {
	for _, tc := range []struct {
		name          string
		cause         error
		status        int
		code, message string
	}{
		{"delivery", db.ErrTodoDeliveryChanged, 422, "todo_accept_delivery_changed", "交付记录"},
		{"repository", db.ErrTodoRepositoryRevision, 422, "todo_accept_delivery_changed", "交付记录"},
		{"round", db.ErrTodoStateConflict, 422, "todo_accept_round_changed", "验收轮次"},
		{"storage", errors.New("synthetic closure failure"), 503, "todo_accept_store_unavailable", "保存验收结果"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &ownerPassFailureStore{failure: tc.cause}
			s, _, todo := acceptedForUserCheckOn(t, overrideDB(todoTestDB(t), store))
			ask := askOf(s, todo.ID)
			r := httptest.NewRequest(http.MethodPost, "/api/v1/todos/"+todo.ID+"/accept", strings.NewReader(`{"asked_at":"`+ask.AskedAt.Format(timeKeyLayout)+`"}`))
			r.Header.Set("Accept-Language", "zh-Hans")
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, r)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.code) || !strings.Contains(rec.Body.String(), tc.message) {
				t.Fatalf("Pass failure = %d %s", rec.Code, rec.Body.String())
			}
			if a := askOf(s, todo.ID); !a.AcceptedAt.IsZero() || todoNow(s, todo.ID).DoneAt != nil {
				t.Fatal("failed Pass was consumed")
			}
		})
	}
}

func TestOwnerPassWithMergedDeliveryAndOfflineAgent(t *testing.T) {
	store := todoTestDB(t)
	s, f, todo, _, _ := conclusionServiceOn(t, store, false)
	s.deploy.forge = &fakeForge{merged: true}
	s.setTaskStage(t.Context(), todo.ID, "review", "https://github.com/example/app/pull/42")
	waitsForReview(t, s, f, todo.ID, "The layout is ready to inspect.")
	f.judge = `{"changed":"The layout is updated","link":"","how":"Inspect the task page"}`
	reviewTask(t, s, todo.ID, map[string]any{"verdict": "accepted", "user_check": true, "checks": completeReviewChecks(todoNow(s, todo.ID))})
	f.setSessions("box", []proto.Session{}...)
	ask := askOf(s, todo.ID)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/todos/"+todo.ID+"/accept", strings.NewReader(`{"asked_at":"`+ask.AskedAt.Format(timeKeyLayout)+`"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("offline owner Pass: %d %s", rec.Code, rec.Body.String())
	}
	got := todoNow(s, todo.ID)
	if got.DoneAt == nil || got.Supervision.State != reviewAccepted {
		t.Fatalf("Pass did not close task: %+v", got)
	}
}

// Multiple review rounds and an earlier criterion approval preserve the whole-task Pass.
// Pure repository metadata edits do not block Pass, while an actual delivery change still requires a fresh review.
func TestOwnerPassRepositoryBackedRound(t *testing.T) {
	for _, scenario := range []string{"current proof", "repository metadata only after review", "new delivery link after review", "offset ask", "unmerged current delivery"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			store := repositorystore.New(todoTestDB(t))
			s, f, todo, _, _ := conclusionServiceOn(t, store, false)
			s.deploy.forge = &fakeForge{merged: true, issueState: "closed"}
			const pr = "https://github.com/example/app/pull/42"
			const extraPR = "https://github.com/example/app/pull/43"
			const issue = "https://github.com/example/app/issues/7"
			if _, _, err := store.ImportTodoRepositoryLinkDetails(ctx, todo.ID, []repository.LinkInput{{URL: pr, Role: repository.LinkRoleDelivery}, {URL: issue, Role: repository.LinkRoleDelivery}}, "explicit"); err != nil {
				t.Fatal(err)
			}
			s.setTaskStage(ctx, todo.ID, "deploy", pr)
			if _, _, err := s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool {
				v.DoneWhen = []string{"The page works", "The regression passes", "The PR is merged", "The result is documented"}
				return true
			}); err != nil {
				t.Fatal(err)
			}
			waitsForReview(t, s, f, todo.ID, "Ready for owner verification")
			f.judge = `{"changed":"Updated layout","link":"","how":"Inspect task"}`
			for range 2 {
				reviewTask(t, s, todo.ID, map[string]any{"verdict": "accepted", "user_check": true, "checks": completeReviewChecks(todoNow(s, todo.ID))})
			}
			if _, _, err := s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool {
				at := time.Now().Add(-time.Hour).UTC()
				v.Criteria[0].By = "user"
				v.Criteria[0].At = &at
				return true
			}); err != nil {
				t.Fatal(err)
			}
			if scenario == "repository metadata only after review" {
				saved, err := store.TodoRepositories(ctx, todo.ID)
				if err != nil {
					t.Fatal(err)
				}
				updated, err := store.SetTodoRepositoryLinks(ctx, todo.ID, saved.Repositories[0].RepoID, repository.LinksInput{ExpectedRevision: &saved.Revision, Links: []repository.LinkInput{{URL: pr, Title: "Merged delivery", Role: repository.LinkRoleDelivery}, {URL: issue, Role: repository.LinkRoleDelivery}}})
				if err != nil {
					t.Fatal(err)
				}
				proof := triageLatestReview(todoNow(s, todo.ID).Supervision).VerifiedDelivery
				if proof == nil || proof.RepoRevision == nil || updated.Revision <= *proof.RepoRevision {
					t.Fatal("fixture did not bump repository revision")
				}
				t.Logf("deferred repository revision=%d; current revision=%d; metadata-only title edit", *proof.RepoRevision, updated.Revision)
			}
			if scenario == "new delivery link after review" || scenario == "unmerged current delivery" {
				updated, _, err := store.ImportTodoRepositoryLinkDetails(ctx, todo.ID, []repository.LinkInput{{URL: extraPR, Role: repository.LinkRoleDelivery}}, "explicit")
				if err != nil {
					t.Fatal(err)
				}
				proof := triageLatestReview(todoNow(s, todo.ID).Supervision).VerifiedDelivery
				if proof == nil || proof.RepoRevision == nil || updated.Revision <= *proof.RepoRevision {
					t.Fatal("fixture did not retain an older delivery snapshot")
				}
				t.Logf("deferred repository revision=%d; current revision=%d; added delivery link", *proof.RepoRevision, updated.Revision)
			}
			if scenario == "offset ask" {
				s.accept.mu.Lock()
				a := s.accept.asks[todo.ID]
				a.AskedAt = a.AskedAt.In(time.FixedZone("fixture", 8*60*60))
				err := s.saveAcceptErrLocked(ctx)
				s.accept.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "unmerged current delivery" {
				s.deploy.forge = &fakeForge{}
			}
			f.setSessions("box")
			ask := askOf(s, todo.ID)
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/todos/"+todo.ID+"/accept", strings.NewReader(`{"asked_at":"`+ask.AskedAt.Format(timeKeyLayout)+`"}`)))
			if scenario == "unmerged current delivery" || scenario == "new delivery link after review" {
				code := "todo_accept_delivery_changed"
				if rec.Code != 422 || !strings.Contains(rec.Body.String(), code) {
					t.Fatalf("unsafe Pass: %d %s", rec.Code, rec.Body.String())
				}
				if todoNow(s, todo.ID).DoneAt != nil || !askOf(s, todo.ID).AcceptedAt.IsZero() {
					t.Fatal("refused Pass consumed the round")
				}
			} else {
				if rec.Code != http.StatusOK {
					t.Fatalf("repository-backed owner Pass: %d %s", rec.Code, rec.Body.String())
				}
				got := todoNow(s, todo.ID)
				if got.DoneAt == nil || got.Supervision.State != reviewAccepted || got.Supervision.Criteria[0].By != "user" {
					t.Fatalf("Pass lost completion or the earlier criterion approval: %+v", got)
				}
			}
		})
	}
}
