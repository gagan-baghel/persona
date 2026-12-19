package local

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	repository "github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

func TestConcurrentBackendWorkspacePreparesShareOneColdMirrorFetch(t *testing.T) {
	home := workspaceTemp(t)
	remote := workspaceRemote(t, "main")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	entered := make(chan struct{})
	release := make(chan struct{})
	var fetchCount atomic.Int32

	n := testService(&Service{home: home, dir: filepath.Join(home, ".persona"), state: &State{mirrors: mirrorManager{
		beforeFetch: func(ctx context.Context, _ string) error {
			if fetchCount.Add(1) == 1 {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		},
	}}})

	req := repository.MirrorEnsureRequest{
		RepoID:   "web",
		Identity: testRepoIdentity(t, "web"),
		CloneURL: remote,
	}

	var results [2]repository.MirrorInfo
	var errs [2]error
	wg.Go(func() { results[0], errs[0] = n.ensureRepoMirror(ctx, req) })

	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("first workspace never entered the mirror fetch")
	}
	wg.Go(func() { results[1], errs[1] = n.ensureRepoMirror(ctx, req) })

	// Hold the cold fetch until both preparations have joined it.
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		n.state.mirrors.mu.Lock()
		f := n.state.mirrors.flights[string(req.RepoID)]
		joined := f != nil && f.waiters == 2
		n.state.mirrors.mu.Unlock()
		if joined {
			break
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("second workspace never joined the in-flight mirror fetch")
		}
	}
	close(release)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d failed: %v", i, err)
		}
	}
	if fetchCount.Load() != 1 {
		t.Fatalf("expected single-flight to execute 1 fetch, got %d", fetchCount.Load())
	}
	if results[0].HeadCommit == "" || results[0].HeadCommit != results[1].HeadCommit {
		t.Fatalf("mismatched coalesced results: %+v vs %+v", results[0], results[1])
	}
	if results[0].Coalesced || !results[1].Coalesced {
		t.Fatalf("expected caller 0 Coalesced=false, caller 1 Coalesced=true; got %v, %v", results[0].Coalesced, results[1].Coalesced)
	}

	// Take the upstream offline after preflight. Both real workspace prepares must use the shared mirror.
	if err := os.Rename(remote, filepath.Join(workspaceTemp(t), "offline")); err != nil {
		t.Fatal(err)
	}
	source := workspacePlan(t, home, repository.LayoutRoot, remote).Source
	var preparations [2]taskworkspace.Record
	for i, todoID := range []string{"todo_first", "todo_second"} {
		source.TodoID, source.Repositories.TodoID = todoID, todoID
		preview := workspacenaming.Resolve(source, workspacenaming.NodeContext{Home: home, PersonaHome: n.dir})
		if preview.Plan == nil {
			t.Fatal(preview)
		}
		raw, err := json.Marshal(taskworkspace.Request{
			WorkspaceID: "ws_" + todoID,
			OperationID: "op_" + todoID,
			Plan:        *preview.Plan,
			MirrorRepos: []string{string(req.RepoID)},
		})
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			out, err := n.Execute(ctx, "prepare", raw, nil)
			errs[i] = err
			if err == nil {
				preparations[i] = out.(taskworkspace.Record)
			}
		})
	}
	wg.Wait()
	for i, prep := range preparations {
		if errs[i] != nil || prep.Error != nil || prep.State != "ready" || len(prep.Repositories) != 1 ||
			prep.Repositories[0].ResolvedCommit != results[i].HeadCommit {
			t.Fatalf("workspace %d did not prepare from the shared mirror: %+v, %v", i, prep, errs[i])
		}
	}
	if fetchCount.Load() != 1 {
		t.Fatalf("expected one mirror fetch across both workspace preparations, got %d", fetchCount.Load())
	}
}

func TestRepoMirrorLogsGitStderrOnSourceFailure(t *testing.T) {
	dir := workspaceTemp(t)
	var logs bytes.Buffer
	n := testService(&Service{logger: log.New(&logs, "", 0)})
	missing := filepath.Join(dir, "missing-remote.git")
	req := repository.MirrorEnsureRequest{CloneURL: missing}
	_, err := (repoMirrorGit{node: n, dir: dir, hooks: filepath.Join(dir, "hooks")}).source(t.Context(), req, taskworkspace.GitTimeout, "ls-remote", "--", missing, "HEAD")
	if err == nil || strings.Contains(strings.ToLower(err.Error()), "fatal:") || strings.Contains(err.Error(), missing) {
		t.Fatalf("expected public mirror failure, got %v", err)
	}
	if got := strings.ToLower(logs.String()); !strings.Contains(got, "fatal:") {
		t.Fatalf("expected Git stderr in node log, got %q", got)
	}
}

func TestRepoMirrorCommandBudgetStartsAfterAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const upstream = "https://example.com/team/repo.git"
		const timeout = repoMirrorFetchTimeout
		ctx, cancel := context.WithTimeout(t.Context(), 4*timeout)
		defer cancel()
		release := make(chan struct{})
		holder := make(chan error, 1)
		commandBudget := make(chan time.Duration, 1)
		n := &Service{state: &State{mirrors: mirrorManager{
			beforeFetch: func(ctx context.Context, _ string) error {
				deadline, _ := ctx.Deadline()
				commandBudget <- time.Until(deadline)
				<-ctx.Done()
				return ctx.Err()
			},
		}}}
		go func() {
			_, err := n.state.remoteFetches.run(ctx, upstream, func(ctx context.Context) (string, error) {
				select {
				case <-release:
					return "", nil
				case <-ctx.Done():
					return "", ctx.Err()
				}
			})
			holder <- err
		}()
		synctest.Wait()

		done := make(chan error, 1)
		req := repository.MirrorEnsureRequest{RepoID: "repo", CloneURL: upstream}
		go func() {
			_, err := (repoMirrorGit{node: n}).source(ctx, req, timeout, "fetch", "origin")
			done <- err
		}()
		<-time.After(2 * timeout)
		synctest.Wait()
		if len(commandBudget) != 0 || len(done) != 0 {
			t.Fatal("mirror command started or reached its command deadline while queued")
		}
		close(release)
		if err := <-holder; err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-commandBudget:
			if got != timeout {
				t.Fatalf("mirror command budget after admission = %v, want %v", got, timeout)
			}
		case err := <-done:
			t.Fatalf("mirror exited before running the admitted command: %v", err)
		}
		if err := <-done; !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			t.Fatalf("mirror command error = %v with outer context error %v", err, ctx.Err())
		}
		assertRemoteFetchIdle(t, &n.state.remoteFetches)
	})
}
