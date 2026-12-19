//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestGoldenStandingAuthorizationDispatch(t *testing.T) {
	golden(t, "standing_authorizations.task", prompts.RenderStandingAuthorizations(prompts.StandingAuthorizations{
		Text: "Fix the login crash and run the affected tests.",
		Grants: []prompts.StandingAuthorization{{
			ID: "auth_example", MachineID: "box", Directory: "/code/app", Actions: []string{"merge", "deploy-test"},
			Conditions: []string{"CI is green", "No merge conflicts"}, Quote: "Merge this repository once its checks pass; no further review confirmation is needed.",
			GrantedAt: "2026-11-11T07:36:00Z", Source: "Main conversation", Reversible: true,
		}},
	}))
}
func dispatchAuthorization() StandingAuthorization {
	return StandingAuthorization{ID: "auth_dispatch", MachineID: "box", Directory: "/code/app", Actions: []string{"merge", "deploy-test"}, Conditions: []string{"CI is green", "No merge conflicts"}, Quote: "Merge this repository after its checks pass without asking again.", Source: "Main conversation", GrantedAt: time.Date(2026, time.November, 11, 7, 36, 0, 0, time.UTC), Reversible: true}
}
func assertDispatchAuthorization(t *testing.T, text string, grant StandingAuthorization, want bool) {
	t.Helper()
	if strings.Contains(text, grant.ID) != want {
		t.Fatalf("authorization present = %v, want %v:\n%s", strings.Contains(text, grant.ID), want, text)
	}
	if !want {
		return
	}
	for _, field := range []string{grant.Directory, grant.MachineID, grant.Quote, grant.Source, "merge, deploy-test", "CI is green; No merge conflicts", "Reversible: true", "never grant tool permissions"} {
		if !strings.Contains(text, field) {
			t.Errorf("dispatch omitted %q:\n%s", field, text)
		}
	}
}
func mockGitStatusRoot(f *fakeHub, sub, root string) {
	f.answerNode("git.status", func(_ string, args json.RawMessage) (any, error) {
		var p struct{ Cwd string }
		if err := json.Unmarshal(args, &p); err != nil {
			return nil, err
		}
		r := p.Cwd
		if r == sub {
			r = root
		}
		return proto.RepositoryIdentity{Version: 1, IsRepo: true, Cwd: p.Cwd, Root: r, CommonDir: r + "/.git"}, nil
	})
}

func TestStandingAuthorizationTaskPlanDispatch(t *testing.T) {
	for _, test := range []struct {
		name, directory, machine string
		want                     bool
	}{{"matching_repository", "/code/app", "box", true}, {"matching_subdirectory", "/code/app/server", "box", true}, {"other_repository", "/code/other", "box", false}, {"same_prefix_other_repository", "/code/application", "box", false}, {"other_machine", "/code/app", "another-box", false}} {
		t.Run(test.name, func(t *testing.T) {
			database, grant := taskRecoveryDatabase(t), dispatchAuthorization()
			grant.MachineID = test.machine
			saveDispatchAuthorizations(t, database, grant)
			s, f := newQuietServiceOn(t, database)
			seedVerifiedOwnerTurn(t, s, f, s.mainMachine(t.Context()), "conv1", "Proceed")
			t.Cleanup(func() { settleService(t, s) })
			mockGitStatusRoot(f, "/code/app/server", "/code/app")
			task := PlanTask{Title: "Fix the login crash", Prompt: "Fix the login crash and test the change.", Machine: "box", Cwd: test.directory, Permission: "bypassPermissions", UserRequested: true}
			if _, err := s.toolTaskPlan(t.Context(), "conv1", readonlyTaskArgs(t, task)); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "task dispatch", func() bool { return len(f.started()) == 1 })
			text, _ := f.started()[0]["prompt"].(string)
			assertDispatchAuthorization(t, text, grant, test.want)
		})
	}
}

func TestStandingAuthorizationTaskPlanReadsAtStart(t *testing.T) {
	for _, tc := range []struct {
		name   string
		revoke bool
	}{{"new_grant_after_plan", false}, {"revoked_after_plan", true}} {
		t.Run(tc.name, func(t *testing.T) {
			database, grant := taskRecoveryDatabase(t), dispatchAuthorization()
			if tc.revoke {
				saveDispatchAuthorizations(t, database, grant)
			}
			s, f := newQuietServiceOn(t, database)
			t.Cleanup(func() { settleService(t, s) })
			task := PlanTask{Title: "Fix the login crash", Prompt: "Fix the login crash and test the change.", Machine: "box", Cwd: "/code/app", Permission: "bypassPermissions"}
			if _, err := s.toolTaskPlan(outsideDataTurn(t.Context()), "conv1", readonlyTaskArgs(t, task)); err != nil {
				t.Fatal(err)
			}
			plans, err := s.conversationPlans(t.Context(), "conv1")
			if err != nil || len(plans) != 1 || len(f.started()) != 0 {
				t.Fatalf("pending plans = %v, error = %v, starts = %v", plans, err, f.started())
			}
			if tc.revoke {
				saveDispatchAuthorizations(t, database)
			} else {
				saveDispatchAuthorizations(t, database, grant)
			}
			if _, err := s.startPlan(t.Context(), plans[0].ID, nil, false); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "task dispatch", func() bool { return len(f.started()) == 1 })
			text, _ := f.started()[0]["prompt"].(string)
			assertDispatchAuthorization(t, text, grant, !tc.revoke)
		})
	}
	t.Run("revoked_before_plan_waits", func(t *testing.T) {
		database, grant, other := taskRecoveryDatabase(t), dispatchAuthorization(), dispatchAuthorization()
		other.ID, other.Directory = "auth_other", "/code/other"
		saveDispatchAuthorizations(t, database, grant, other)
		s, f := newQuietServiceOn(t, database)
		t.Cleanup(func() { settleService(t, s) })
		if w := request(s, "DELETE", "/api/v1/assistant/standing-authorizations/"+grant.ID, ""); w.Code != 200 {
			t.Fatalf("revoke: %d %s", w.Code, w.Body)
		}
		task := PlanTask{Title: "Fix the login crash", Prompt: "Fix the login crash and test the change.", Machine: "box", Cwd: "/code/app", Permission: "bypassPermissions"}
		if res, err := s.toolTaskPlan(t.Context(), "conv1", readonlyTaskArgs(t, task)); err != nil || strings.Contains(res, "without asking") || len(f.started()) != 0 {
			t.Fatalf("revoked standing authorization auto-started: %q %v starts=%v", res, err, f.started())
		}
	})
}

func TestStandingAuthorizationAgentSendTaskDispatch(t *testing.T) {
	for _, directory := range []string{"/code/desk", "/code/another"} {
		t.Run(directory, func(t *testing.T) {
			database, grant := taskRecoveryDatabase(t), dispatchAuthorization()
			grant.Directory = directory
			saveDispatchAuthorizations(t, database, grant)
			s, f := newQuietServiceOn(t, database)
			t.Cleanup(func() { settleService(t, s) })
			secretary(f)
			if _, err := runJSON(t, s, "conv1", "agent_send", map[string]any{"machine": "box", "session_id": "sec00001", "text": "Fix the login crash.", "task": map[string]any{"title": "Fix the login crash"}}); err != nil {
				t.Fatal(err)
			}
			if sent := sentToAgent(f); len(sent) != 1 {
				t.Fatalf("sent = %q", sent)
			} else {
				assertDispatchAuthorization(t, sent[0], grant, directory == "/code/desk")
			}
		})
	}
}

func TestStandingAuthorizationReadFailureStopsDispatch(t *testing.T) {
	s, f := newQuietServiceOn(t, unavailableStandingStore{Store: taskRecoveryDatabase(t)})
	t.Cleanup(func() { settleService(t, s) })
	task := PlanTask{Title: "Fix the login crash", Prompt: "Fix the login crash.", Machine: "box", Cwd: "/code/app", Permission: "bypassPermissions"}
	if _, _, err := s.startTaskAgent(t.Context(), &task, false); err == nil || !strings.Contains(err.Error(), "authorization registry unavailable") {
		t.Fatalf("task start error = %v", err)
	}
	secretary(f)
	if _, err := runJSON(t, s, "conv1", "agent_send", map[string]any{"machine": "box", "session_id": "sec00001", "text": "Fix the login crash.", "task": map[string]any{"title": "Fix the login crash"}}); err == nil || !strings.Contains(err.Error(), "authorization registry unavailable") {
		t.Fatalf("agent send error = %v", err)
	}
	if len(f.started()) != 0 || len(sentToAgent(f)) != 0 {
		t.Fatalf("work dispatched despite unavailable grants: starts=%v, sent=%v", f.started(), sentToAgent(f))
	}
}
