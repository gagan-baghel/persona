//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
)

// fakeGitHubExt stands in for extmgr.Manager when a standalone GitHub extension is enabled (or disconnected).
type fakeGitHubExt struct {
	ExtensionTools
	mu        sync.Mutex
	connected bool
	get       func(ctx context.Context, path string, out any) (bool, error)
	calls     int
}

func (f *fakeGitHubExt) GitHubConnected(context.Context) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.connected
}

func (f *fakeGitHubExt) GitHubGet(ctx context.Context, path string, out any) (bool, error) {
	f.mu.Lock()
	f.calls++
	fn := f.get
	f.mu.Unlock()
	if fn == nil {
		return false, nil
	}
	return fn(ctx, path, out)
}

func (f *fakeGitHubExt) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func fakePRGet(hub, status string) func(context.Context, string, any) (bool, error) {
	return func(_ context.Context, path string, out any) (bool, error) {
		switch {
		case path == "/repos/o/r/pulls/9":
			return true, json.Unmarshal([]byte(`{"merged":true,"merge_commit_sha":"`+mergeSHA+`"}`), out)
		case status != "" && strings.HasPrefix(path, "/repos/o/r/compare/"+mergeSHA+"..."+hub):
			return true, json.Unmarshal([]byte(`{"status":"`+status+`"}`), out)
		default:
			return true, fmt.Errorf("GitHub GET %s: 404 Not Found", path)
		}
	}
}

func setVerifiedMode(t *testing.T, s *Service, todoID string) {
	t.Helper()
	if _, err := runJSON(t, s, "conv1", "task_scope", map[string]any{"todo_id": todoID, "change": "Require live verification", "why": "Verify standalone GitHub extension delivery gate", "completion_mode": "verified"}); err != nil {
		t.Fatal(err)
	}
}

func newExtDeployService(t *testing.T, ext *fakeGitHubExt, hubCommit string, listPaths ...string) (*Service, Todo) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	s, _, todo := newSupervisedService(t)
	s.ext, s.deploy.forge, s.deploy.hubBuild = ext, nil, (&runningHub{commit: hubCommit}).build
	if listPaths == nil {
		listPaths = []string{}
	}
	s.deploy.listPaths = listPaths
	return s, todo
}

// End-to-end delivery gate verification through s.ext (standalone GitHub extension), without local gh CLI or env tokens.
func TestDeliveryGateLiveUsesStandaloneGitHubExtension(t *testing.T) {
	newService := func(t *testing.T, ext *fakeGitHubExt, hubCommit string) (*Service, Todo) {
		t.Helper()
		s, todo := newExtDeployService(t, ext, hubCommit)
		s.setTaskStage(t.Context(), todo.ID, "review", "https://github.com/o/r/pull/9")
		setVerifiedMode(t, s, todo.ID)
		return s, todo
	}

	t.Run("same repo merged and live accepts through extension", func(t *testing.T) {
		ext := &fakeGitHubExt{connected: true, get: fakePRGet(newHub, "ahead")}
		s, todo := newService(t, ext, newHub)
		if res, err := acceptReview(s, todo.ID, nil); err != nil {
			t.Fatalf("live gate refused deployed PR via extension: %v (%s)", err, res)
		}
		if got := todoNow(s, todo.ID); got.DoneAt == nil {
			t.Fatal("task was not closed after extension-verified live delivery")
		}
		if ext.callCount() < 2 {
			t.Fatalf("expected PRMerge + Contains via extension, got %d calls", ext.callCount())
		}
	})

	t.Run("same repo merged but not yet deployed is held", func(t *testing.T) {
		ext := &fakeGitHubExt{connected: true, get: fakePRGet(oldHub, "behind")}
		s, todo := newService(t, ext, oldHub)
		_, err := acceptReview(s, todo.ID, nil)
		if err == nil || !strings.Contains(err.Error(), "does not contain it yet") {
			t.Fatalf("expected not-deployed refusal, got: %v", err)
		}
		if got := todoNow(s, todo.ID); got.DoneAt != nil {
			t.Fatal("task closed although hub commit did not contain merge")
		}
	})

	t.Run("external repo merged PR with compare 404 lacks deployment proof", func(t *testing.T) {
		// Reproduces a plugin repository PR whose hub commit does not exist in the PR repository (404 on compare).
		ext := &fakeGitHubExt{connected: true, get: fakePRGet(newHub, "")}
		s, todo := newService(t, ext, newHub)
		if _, err := acceptReview(s, todo.ID, nil); err == nil || !strings.Contains(err.Error(), "not live") || todoNow(s, todo.ID).DoneAt != nil {
			t.Fatalf("external-repo merged PR needs deployment proof: %v", err)
		}
		if !s.deploy.githubDown.IsZero() {
			t.Fatalf("compare 404 triggered global GitHub pause: %v", s.deploy.githubDown)
		}
	})

	t.Run("extension error propagates instead of falling back to unconfigured CLI", func(t *testing.T) {
		ext := &fakeGitHubExt{
			connected: true,
			get: func(_ context.Context, path string, _ any) (bool, error) {
				return true, fmt.Errorf("GitHub GET %s: 502 Bad Gateway", path)
			},
		}
		s, todo := newService(t, ext, newHub)
		_, err := acceptReview(s, todo.ID, nil)
		if err == nil {
			t.Fatal("expected extension failure to block acceptance")
		}
		if !strings.Contains(err.Error(), "502 Bad Gateway") {
			t.Fatalf("lost extension error detail: %v", err)
		}
		if strings.Contains(err.Error(), "GitHub authentication unavailable") {
			t.Fatalf("incorrectly fell back to local CLI unconfigured error: %v", err)
		}
		if got := todoNow(s, todo.ID); got.DoneAt != nil {
			t.Fatal("task closed despite extension 502 error")
		}
	})

	t.Run("initial followup watch state recognizes connected standalone extension", func(t *testing.T) {
		ext := &fakeGitHubExt{connected: true}
		s, _ := newService(t, ext, newHub)
		status, reason := s.initialFollowupWatchState(t.Context(), "https://github.com/o/r/pull/9")
		if status != repository.PRFollowupWatchActive || reason != "" {
			t.Fatalf("initialFollowupWatchState = (%q, %q), want (%q, \"\")", status, reason, repository.PRFollowupWatchActive)
		}
	})
}

func TestDeliveryGateUnconfiguredDoesNotPauseAndRecoversImmediately(t *testing.T) {
	t.Run("merged gate requires a connected host", func(t *testing.T) {
		s, todo := newExtDeployService(t, &fakeGitHubExt{connected: false}, oldHub)
		s.setTaskStage(t.Context(), todo.ID, "review", "https://github.com/o/r/pull/9")

		if _, err := acceptReview(s, todo.ID, nil); err == nil || !strings.Contains(err.Error(), "github.com") || todoNow(s, todo.ID).DoneAt != nil {
			t.Fatalf("unconfigured GitHub should block acceptance: %v", err)
		}
		if !s.deploy.githubDown.IsZero() {
			t.Fatalf("merged gate unconfigured path armed githubDown: %v", s.deploy.githubDown)
		}
	})

	t.Run("live gate fails closed without global pause and recovers as soon as extension connects", func(t *testing.T) {
		ext := &fakeGitHubExt{connected: false}
		s, todo := newExtDeployService(t, ext, newHub)
		s.setTaskStage(t.Context(), todo.ID, "review", "https://github.com/o/r/pull/9")
		setVerifiedMode(t, s, todo.ID)

		// First attempt while GitHub is genuinely unconfigured: fails closed with the real auth error, no global pause.
		_, err := acceptReview(s, todo.ID, nil)
		if err == nil || !strings.Contains(err.Error(), "GitHub authentication unavailable") {
			t.Fatalf("first unconfigured attempt = %v, want GitHub authentication unavailable", err)
		}
		if strings.Contains(err.Error(), "GitHub verification paused until") {
			t.Fatalf("first unconfigured attempt reported pause: %v", err)
		}
		if !s.deploy.githubDown.IsZero() {
			t.Fatalf("errGitHubUnconfigured armed 10-minute global pause: %v", s.deploy.githubDown)
		}

		// Second attempt on another PR while still unconfigured must NOT be masked by a global pause.
		second := s.compareGitHub(t.Context(), "o/r", 10, newHub)
		if second.State != deployUnknown || !errors.Is(second.Err, errGitHubUnconfigured) {
			t.Fatalf("second unconfigured check = %+v, want errGitHubUnconfigured", second)
		}
		if strings.Contains(second.Err.Error(), "GitHub verification paused until") {
			t.Fatalf("second unconfigured check hit global pause: %v", second.Err)
		}

		// Now the standalone GitHub extension connects: the very next acceptance on the SAME PR must succeed immediately.
		ext.mu.Lock()
		ext.connected, ext.get = true, fakePRGet(newHub, "ahead")
		ext.mu.Unlock()

		if res, err := acceptReview(s, todo.ID, nil); err != nil {
			t.Fatalf("acceptance did not recover immediately after extension connected: %v (%s)", err, res)
		}
		if got := todoNow(s, todo.ID); got.DoneAt == nil {
			t.Fatal("task did not close after GitHub extension connected")
		}
	})

	t.Run("real upstream outage still arms global pause", func(t *testing.T) {
		s, _ := newExtDeployService(t, nil, oldHub)
		forge := &fakeForge{err: errors.New("upstream 503 service unavailable")}
		s.deploy.forge = forge
		first := s.compareGitHub(t.Context(), "o/r", 9, oldHub)
		second := s.compareGitHub(t.Context(), "o/r", 10, oldHub)
		if first.State != deployUnknown || second.State != deployUnknown || forge.calls != 1 {
			t.Fatalf("unexpected outage handling: %+v %+v calls=%d", first, second, forge.calls)
		}
		if s.deploy.githubDown.IsZero() || !strings.Contains(second.Err.Error(), "GitHub verification paused until") {
			t.Fatalf("real upstream outage failed to arm global pause: down=%v err=%v", s.deploy.githubDown, second.Err)
		}
	})
}

func TestDeliveryGateUnconfiguredTransitionRace(t *testing.T) {
	var connected atomic.Bool
	prGet := fakePRGet(newHub, "ahead")
	ext := &fakeGitHubExt{get: func(ctx context.Context, path string, out any) (bool, error) {
		if !connected.Load() {
			return false, nil
		}
		return prGet(ctx, path, out)
	}}
	s, _ := newExtDeployService(t, ext, newHub)
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				r := s.checkDeployed(t.Context(), "https://github.com/o/r/pull/9")
				if r.State != deployUnknown && r.State != deployIn {
					t.Errorf("unexpected deploy state during transition: %+v", r)
				}
			}
		}()
	}
	connected.Store(true)
	wg.Wait()

	if r := s.checkDeployed(t.Context(), "https://github.com/o/r/pull/9"); r.State != deployIn {
		t.Fatalf("after extension connected, checkDeployed = %+v, want deployIn", r)
	}
	if !s.deploy.githubDown.IsZero() {
		t.Fatalf("githubDown was armed during unconfigured->connected transition: %v", s.deploy.githubDown)
	}
}

func TestDeployCheckDoesNotCacheUnconfiguredOrPausedWithDeployedCommits(t *testing.T) {
	const pr = "https://github.com/o/r/pull/9"
	writeList := func(t *testing.T, body string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), deployedCommitsName)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Run("hasList unconfigured deployNotIn recovers once extension connects", func(t *testing.T) {
		ext := &fakeGitHubExt{connected: false}
		s, _ := newExtDeployService(t, ext, newHub, writeList(t, deployedCommitsHeader+"\n# repo: o/r\n"+newHub+" build\n"))
		if r := s.checkDeployed(t.Context(), pr); r.State != deployNotIn {
			t.Fatalf("unconfigured with list = %+v, want deployNotIn", r)
		}
		ext.mu.Lock()
		ext.connected, ext.get = true, fakePRGet(newHub, "ahead")
		ext.mu.Unlock()
		if r := s.checkDeployed(t.Context(), pr); r.State != deployIn {
			t.Fatalf("after extension connected = %+v, want deployIn", r)
		}
	})
	for _, tc := range []struct {
		name   string
		paused bool
	}{{"receipt checkMerge unconfigured", false}, {"receipt checkMerge paused", true}} {
		t.Run(tc.name, func(t *testing.T) {
			ext := &fakeGitHubExt{connected: tc.paused}
			if tc.paused {
				ext.get = fakePRGet(newHub, "ahead")
			}
			s, _ := newExtDeployService(t, ext, newHub, writeList(t, deployedCommitsHeader+"\n# repo: o/r\n"+newHub+" build\n"+mergeSHA+" fix (#9)\n"))
			if tc.paused {
				s.deploy.githubDown = time.Now().Add(time.Minute)
			}
			if r := s.checkPRDeployment(t.Context(), pr, true); r.State != deployIn || r.Merge != "" {
				t.Fatalf("initial checkPRDeployment = %+v, want deployIn with empty Merge", r)
			}
			s.deploy.githubDown = time.Time{}
			ext.mu.Lock()
			ext.connected, ext.get = true, fakePRGet(newHub, "ahead")
			ext.mu.Unlock()
			if r := s.checkPRDeployment(t.Context(), pr, true); r.State != deployIn || r.Merge != mergeSHA {
				t.Fatalf("recovered checkPRDeployment = %+v, want Merge=%s", r, mergeSHA)
			}
		})
	}
}
