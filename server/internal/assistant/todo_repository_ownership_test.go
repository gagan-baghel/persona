//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestStructuredTaskTracksOwnedPRFromWorkerReply(t *testing.T) {
	ctx := t.Context()
	st := repositorystore.New(todoTestDB(t))
	s, f := newQuietServiceOn(t, st)
	holdDigest(s)
	f.inbox = newFakeInbox()
	todo := artifactTask(t, s, f)
	if _, err := s.updateTaskRuntime(ctx, todo.ID, func(_ Todo, stage *todoStage) (bool, error) {
		stage.Phase = assistantwire.TaskPhaseReviewing
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	a := todo.Agents[0]
	f.setSessions(a.MachineID, proto.Session{SessionID: a.SessionID, Agent: "agy", Status: proto.StatusDone, Cwd: a.Cwd})
	artifactNodeProof(f, artifactPR, "contributor", "contributor", "fix/parser", "fix/parser", "abc", "abc")
	const blocker = "https://github.com/example/dependency/pull/9"
	reply := proto.Item{Role: "assistant", Kind: proto.KindText, TS: artifactTurnAt(todo),
		Text: "Opened the pull request.\n- **PR 链接**：" + artifactPR + "\nWaiting for the upstream dependency " + blocker} // i18n-ignore: report fixture
	f.setItems(reply)
	s.taskStageItems(ctx, SessionItems{MachineID: a.MachineID, SessionID: a.SessionID, Items: []proto.Item{reply}})
	if got := todoNow(s, todo.ID); got.PRURL != artifactPR || got.Phase != assistantwire.TaskPhaseReviewing {
		t.Fatalf("reply did not bind the verified PR without advancing the task phase: %q, %s", got.PRURL, got.Phase)
	}
	if got := linkRoles(t, s, todo.ID); len(got) != 1 || got[artifactPR] != repository.LinkRoleDelivery {
		t.Fatalf("saved link roles = %v, want only the verified delivery", got)
	}
	comment := artifactInboxItem(s, "github:worker-delivery", artifactPR+"#discussion_r21")
	s.linkInboxTaskURLs(ctx)
	if comment.Agent == nil || comment.Agent.TodoID != todo.ID {
		t.Fatalf("Inbox did not match the delivery PR: %+v", comment.Agent)
	}
	s.deploy.forge = &statusForge{status: TodoPRStatus{State: "merged"}}
	s.sweepPRStatuses(ctx, time.Now())
	if got := todoNow(s, todo.ID).PRStatus; got == nil || got.State != "merged" {
		t.Fatalf("PR merge was not tracked without a park: %+v", got)
	}
}

func TestTaskRepositoryOwnershipDeploymentReportCannotClaimOthersPRs(t *testing.T) {
	for _, entry := range []string{"progress report", "closeout", "model artifacts"} {
		t.Run(entry, func(t *testing.T) {
			st := repositorystore.New(todoTestDB(t))
			s, f := newQuietServiceOn(t, st)
			todo := artifactTask(t, s, f)
			urls := []string{}
			for _, number := range []int{17, 18, 19, 20, 21, 22} {
				urls = append(urls, fmt.Sprintf("https://github.com/example/project/pull/%d", number))
			}
			// These PRs may even have the same author account. The deployment
			// checkout is not any of their published head branches.
			artifactNodeProof(f, urls[0], "contributor", "contributor", "local/integration", "fix/17", "abc", "abc")
			text := "Deployment evidence includes other tasks' changes:\n" + strings.Join(urls, "\n")
			switch entry {
			case "closeout":
				text += "\n<closeout status=\"not_done\" merged=\"no\" deployed=\"no\">\n"
				for _, url := range urls {
					text += "artifact: pr " + url + "\n"
				}
				text += "</closeout>"
			case "model artifacts":
				work := artifactWork(todo)
				work.Work.Artifacts = nil
				for _, url := range urls {
					work.Work.Artifacts = append(work.Work.Artifacts, proto.WorkArtifact{Kind: "pr", Ref: url})
				}
				s.putWork(t.Context(), work)
			}
			if entry != "model artifacts" {
				s.taskStageItems(t.Context(), SessionItems{MachineID: todo.Agents[0].MachineID,
					SessionID: todo.Agents[0].SessionID,
					Items:     []proto.Item{{Role: "assistant", Kind: proto.KindText, Text: text}}})
			}
			it := artifactInboxItem(s, "github:deployment-ref", urls[0])
			s.linkInboxTaskURLs(t.Context())
			set, saved := savedArtifactURLs(t, st, todo.ID)
			current := todoNow(s, todo.ID)
			if set.Revision != 0 || len(saved) != 0 {
				t.Fatalf("unowned PRs changed repository links: %v", saved)
			}
			if current.PRURL != "" || len(current.PRs) != 0 || it.Agent != nil && it.Agent.TodoID == todo.ID {
				t.Fatalf("referenced PRs polluted delivery or Inbox routing: links=%v, task=%+v, inbox=%+v", saved, current, it.Agent)
			}
		})
	}
}

func TestTaskRepositoryOwnershipPreservesExplicitReference(t *testing.T) {
	ctx := t.Context()
	st := repositorystore.New(todoTestDB(t))
	s, f := newQuietServiceOn(t, st)
	todo := agentTask(t, s, f)
	const explicitPR = "https://github.com/example/project/pull/9"
	if _, _, err := st.ImportTodoRepositoryLinkDetails(ctx, todo.ID, []repository.LinkInput{
		{URL: artifactPR, Role: repository.LinkRoleReference},
		{URL: explicitPR, Role: repository.LinkRoleDelivery},
	}, "explicit"); err != nil {
		t.Fatal(err)
	}
	reply := artifactReportProof(f, todo, "<closeout status=\"done\">\nartifact: pr "+artifactPR+"\n</closeout>", artifactPR)
	a := todo.Agents[0]
	s.advanceTaskReplyAt(ctx, todo, a.MachineID, a.SessionID, reply.Text, reply.TS)
	if role := linkRoles(t, s, todo.ID)[artifactPR]; role != repository.LinkRoleReference {
		t.Errorf("verified report replaced saved reference role with %q", role)
	}
	if current := todoNow(s, todo.ID); current.PRURL != "" || len(current.PRs) != 0 {
		t.Errorf("verified report reused a saved reference as delivery: %q, %v", current.PRURL, current.PRs)
	}
	if pr, err := s.reportedRuntimeDeliveryPR(ctx, todo, a.MachineID, a.SessionID, explicitPR); err != nil || pr != explicitPR {
		t.Errorf("explicit delivery binding was not accepted: PR=%q err=%v", pr, err)
	}
}

func TestReportedRuntimeDeliveryPRAcceptsMultiHostAndExtensionLinks(t *testing.T) {
	ctx := t.Context()
	st := repositorystore.New(todoTestDB(t))
	s, f := newQuietServiceOn(t, st)
	todo := agentTask(t, s, f)
	a := todo.Agents[0]

	const (
		genericDelivery = "https://git.example.com/team/app/merge_requests/2466"
		genericRef      = "https://git.example.com/team/app/merge_requests/881"
		gitlabDelivery  = "https://gitlab.example.com/group/sub/app/-/merge_requests/42"
		giteaDelivery   = "https://codeberg.org/team/app/pulls/17"
		bbDelivery      = "https://bitbucket.org/workspace/app/pull-requests/9"
		extDelivery     = "https://code.acme.test/team/app/reviews/12"
		extRef          = "https://code.acme.test/team/app/reviews/13"
	)
	extIdentity := repository.Identity{
		Provider:     "ext:acme-code/acme",
		InstanceURL:  "https://code.acme.test",
		Path:         "team/app",
		CanonicalURL: "https://code.acme.test/team/app",
	}
	extSource := repository.SourceSnapshot{Identity: extIdentity, CloneURL: extIdentity.CanonicalURL, ProviderName: "Acme Code"}
	if _, _, err := st.ImportTodoRepositoryLinkDetails(ctx, todo.ID, []repository.LinkInput{
		{URL: genericDelivery, Role: repository.LinkRoleDelivery},
		{URL: genericRef, Role: repository.LinkRoleReference},
		{URL: gitlabDelivery, Role: repository.LinkRoleDelivery},
		{URL: giteaDelivery, Role: repository.LinkRoleDelivery},
		{URL: bbDelivery, Role: repository.LinkRoleDelivery},
		{
			URL:  extDelivery,
			Role: repository.LinkRoleDelivery,
			Resolved: &repository.ResolvedLink{
				Source: extSource,
				Link:   repository.TaskLink{Kind: "pull_request", Number: "12", CanonicalURL: extDelivery},
			},
		},
		{
			URL:  extRef,
			Role: repository.LinkRoleReference,
			Resolved: &repository.ResolvedLink{
				Source: extSource,
				Link:   repository.TaskLink{Kind: "pull_request", Number: "13", CanonicalURL: extRef},
			},
		},
	}, "explicit"); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		raw  string
		want string
	}{
		{genericDelivery, genericDelivery},
		{"https://Git.Example.com/Team/App/merge_requests/2466", genericDelivery},
		{gitlabDelivery, gitlabDelivery},
		{giteaDelivery, giteaDelivery},
		{bbDelivery, bbDelivery},
		{extDelivery, extDelivery},
	} {
		got, err := s.reportedRuntimeDeliveryPR(ctx, todo, a.MachineID, a.SessionID, tc.raw)
		if err != nil || got != tc.want {
			t.Errorf("reportedRuntimeDeliveryPR(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
		}
	}
	for _, refURL := range []string{genericRef, extRef} {
		if _, err := s.reportedRuntimeDeliveryPR(ctx, todo, a.MachineID, a.SessionID, refURL); err == nil || !strings.Contains(err.Error(), "reference") {
			t.Errorf("reportedRuntimeDeliveryPR(%q) = %v, want reference refusal", refURL, err)
		}
	}
	for _, bad := range []string{
		"not-a-url",
		"https://git.example.com/team/app/issues/1",
		"https://git.example.com/team/app/merge_requests/2466?token=secret",
	} {
		if _, err := s.reportedRuntimeDeliveryPR(ctx, todo, a.MachineID, a.SessionID, bad); err == nil || !strings.Contains(err.Error(), "full pull request URL") {
			t.Errorf("reportedRuntimeDeliveryPR(%q) = %v, want full pull request URL error", bad, err)
		}
	}
}

func TestTaskRepositoryOwnershipRequiresIndependentPublishedHead(t *testing.T) {
	for _, name := range []string{"owned", "own push", "wrong push branch", "other author", "other branch", "unpushed commit", "other PR", "old node", "unavailable"} {
		t.Run(name, func(t *testing.T) {
			st := repositorystore.New(todoTestDB(t))
			s, f := newQuietServiceOn(t, st)
			todo := artifactTask(t, s, f)
			url, author, branch, oid := artifactPR, "contributor", "fix/parser", "abc"
			switch name {
			case "own push", "wrong push branch", "other author":
				author = "someone-else"
			case "other branch":
				branch = "local/integration"
			case "unpushed commit":
				oid = "unpublished"
			case "other PR":
				url = "https://github.com/example/another/pull/7"
			}
			artifactNodeProof(f, url, author, "contributor", branch, "fix/parser", "abc", oid)
			if name == "own push" || name == "wrong push branch" {
				pushBranch := "fix/parser"
				if name == "wrong push branch" {
					pushBranch = "another/branch"
				}
				at := todo.Agents[0].LinkedAt.Add(time.Millisecond)
				raw, err := json.Marshal(map[string]string{"cmd": "git push fork HEAD:" + pushBranch})
				if err != nil {
					t.Fatal(err)
				}
				f.setItems(
					proto.Item{Kind: proto.KindToolUse, TS: at, ToolUseID: "push", ToolName: "functions.exec_command", ToolInput: raw},
					proto.Item{Kind: proto.KindToolResult, TS: at, ToolUseID: "push", Text: " * [new branch] HEAD -> " + pushBranch,
						Outcome: &proto.ToolOutcome{Status: proto.OutcomeOK}},
					proto.Item{Kind: proto.KindNotice, TS: artifactTurnAt(todo)},
				)
			}
			if name == "old node" {
				f.answerNode("git.pr", func(string, json.RawMessage) (any, error) {
					return map[string]any{"branch": "fix/parser", "pr": map[string]string{"url": artifactPR, "head": "fix/parser"}}, nil
				})
			}
			if name == "unavailable" {
				f.answerNode("git.pr", func(string, json.RawMessage) (any, error) { return nil, errors.New("node offline") })
			}
			work := artifactWork(todo)
			work.Work.Artifacts = work.Work.Artifacts[:1]
			if name == "own push" {
				f.setItems(append(f.items, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "PR: " + artifactPR, TS: work.TurnAt})...)
			}
			s.putWork(t.Context(), work)
			_, saved := savedArtifactURLs(t, st, todo.ID)
			want := name == "owned" || name == "own push"
			if slices.Contains(saved, artifactPR) != want {
				t.Fatalf("ownership=%s: saved=%v", name, saved)
			}
			s.advanceTaskReplyAt(t.Context(), todo, work.MachineID, work.SessionID, "PR: "+artifactPR, work.TurnAt)
			if got := todoNow(s, todo.ID).PRURL; (got == artifactPR) != want {
				t.Fatalf("legacy PR field bypassed ownership: %q", got)
			}
		})
	}
}

func TestTaskRepositoryOwnershipNativeCreateMustSucceedAfterTaskLink(t *testing.T) {
	for _, name := range []string{"created", "viewed", "failed", "old", "missing timestamp", "text only"} {
		t.Run(name, func(t *testing.T) {
			st := repositorystore.New(todoTestDB(t))
			s, f := newQuietServiceOn(t, st)
			todo := artifactTask(t, s, f)
			artifactCreationProof(f, todo, artifactPR)
			f.mu.Lock()
			it := &f.items[0]
			switch name {
			case "viewed":
				it.Outcome.Git.PR.Action = "viewed"
			case "failed":
				it.IsError = true
			case "old":
				it.TS = todo.Agents[0].LinkedAt.Add(-time.Second)
			case "missing timestamp":
				it.TS = time.Time{}
			case "text only":
				it.Kind, it.Text, it.Outcome = proto.KindText, "gh pr create returned "+artifactPR, nil
			}
			f.mu.Unlock()
			work := artifactWork(todo)
			work.Work.Artifacts = work.Work.Artifacts[:1]
			s.putWork(t.Context(), work)
			_, saved := savedArtifactURLs(t, st, todo.ID)
			if slices.Contains(saved, artifactPR) != (name == "created") {
				t.Fatalf("native evidence=%s: saved=%v", name, saved)
			}
		})
	}
}

func TestTaskRepositoryOwnershipAlreadyLinkedElsewhereDoesNotPolluteLegacyPR(t *testing.T) {
	st := repositorystore.New(todoTestDB(t))
	s, f := newQuietServiceOn(t, st)
	todo := artifactTask(t, s, f)
	owner, err := s.createPlainTodo(t.Context(), "Existing owner", "", db.TodoEdit{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.importTodoRepositoryLinks(t.Context(), owner.ID, []string{artifactPR}, "explicit"); err != nil {
		t.Fatal(err)
	}
	reply := artifactReportProof(f, todo, "<closeout status=\"not_done\" merged=\"no\" deployed=\"no\">\nartifact: pr "+artifactPR+"\n</closeout>", artifactPR)
	s.advanceTaskReplyAt(t.Context(), todo, todo.Agents[0].MachineID, todo.Agents[0].SessionID, reply.Text, reply.TS)
	if _, links := savedArtifactURLs(t, st, todo.ID); len(links) != 0 {
		t.Fatal("automatic import duplicated another open task", links)
	}
	if got := todoNow(s, todo.ID); got.PRURL != "" || len(got.PRs) != 0 {
		t.Fatal("legacy PR fields bypassed the cross-task exclusion", got)
	}
	if _, links := savedArtifactURLs(t, st, owner.ID); !slices.Equal(links, []string{artifactPR}) {
		t.Fatal("automatic import changed the existing owner", links)
	}
}

func TestTaskRepositoryOwnershipConflictingSavedLinkIsNotAnAcceptedClaim(t *testing.T) {
	st := repositorystore.New(todoTestDB(t))
	s, f := newQuietServiceOn(t, st)
	todo := artifactTask(t, s, f)
	owner, err := s.createPlainTodo(t.Context(), "Existing owner", "", db.TodoEdit{})
	if err != nil {
		t.Fatal(err)
	}
	// Preserve existing associations, including historical duplicates. Their
	// presence in the returned set must not make a rejected claim successful.
	for _, id := range []string{todo.ID, owner.ID} {
		if err := s.importTodoRepositoryLinks(t.Context(), id, []string{artifactPR}, "explicit"); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := savedArtifactURLs(t, st, todo.ID)
	reply := artifactReportProof(f, todo, "PR: "+artifactPR, artifactPR)
	s.advanceTaskReplyAt(t.Context(), todo, todo.Agents[0].MachineID, todo.Agents[0].SessionID, reply.Text, reply.TS)
	if got := todoNow(s, todo.ID); got.PRURL != "" || len(got.PRs) != 0 {
		t.Fatal("a conflicting saved association was mistaken for an accepted claim", got)
	}
	if after, urls := savedArtifactURLs(t, st, todo.ID); after.Revision != before.Revision ||
		!slices.Equal(urls, []string{artifactPR}) {
		t.Fatal("automatic claim changed existing explicit associations", after, urls)
	}
}

func TestTaskRepositoryOwnershipUsesNativeCLIResultsNotReportedCommands(t *testing.T) {
	for _, name := range []string{"created", "pushed", "pushed with options", "viewed", "echoed", "conditional", "dry run", "push dry run value",
		"push dry run bundle", "abbreviated dry run", "abbreviated delete", "delete refspec", "mirror", "deleted output",
		"deleted with structured evidence", "merely up to date",
		"create dry run", "create dry run value", "help", "help value", "web", "dynamic flags", "failed",
		"read tool", "wrong result", "older call", "ambiguous output"} {
		t.Run(name, func(t *testing.T) {
			st := repositorystore.New(todoTestDB(t))
			s, f := newQuietServiceOn(t, st)
			todo := artifactTask(t, s, f)
			args := map[string]string{"cmd": "gh pr create --title Fix --body-file /tmp/body.md", "workdir": "/code/feature"}
			tool, output := "functions.exec_command", artifactPR
			switch name {
			case "pushed", "pushed with options", "dry run", "push dry run value", "push dry run bundle", "abbreviated dry run", "abbreviated delete":
				args["cmd"] = "git push fork HEAD:fix/parser"
				switch name {
				case "pushed with options":
					args["cmd"] = "git push -uv --force-with-lease fork HEAD:fix/parser"
				case "dry run":
					args["cmd"] += " --dry-run"
				case "push dry run value":
					args["cmd"] += " --dry-run=true"
				case "push dry run bundle":
					args["cmd"] += " -nu"
				case "abbreviated dry run":
					args["cmd"] = "git push --dry fork HEAD:fix/parser"
				case "abbreviated delete":
					args["cmd"] = "git push --del fork fix/parser"
				}
				output = "To https://github.com/contributor/project.git\n   123..abc HEAD -> fix/parser\n"
				artifactNodeProof(f, artifactPR, "someone-else", "contributor", "fix/parser", "fix/parser", "abc", "abc")
			case "delete refspec", "mirror", "deleted output", "deleted with structured evidence", "merely up to date":
				args["cmd"] = "git push fork HEAD:fix/parser"
				output = "To https://github.com/contributor/project.git\n - [deleted]         (none) -> fix/parser\n"
				switch name {
				case "delete refspec":
					args["cmd"] = "git push fork +:fix/parser"
					output = "   123..abc HEAD -> fix/parser\n"
				case "mirror":
					args["cmd"] = "git push --mirror fork"
					output = "   123..abc HEAD -> fix/parser\n"
				case "merely up to date":
					output = " = [up to date]      HEAD -> fix/parser\n"
				}
				artifactNodeProof(f, artifactPR, "someone-else", "contributor", "fix/parser", "fix/parser", "abc", "abc")
			case "viewed":
				args["cmd"] = "gh pr view --json url"
			case "create dry run":
				args["cmd"] += " --dry-run"
			case "create dry run value":
				args["cmd"] += " --dry-run=true"
			case "help":
				args["cmd"] += " --help"
			case "help value":
				args["cmd"] += " --help=true"
			case "web":
				args["cmd"] += " -w"
			case "dynamic flags":
				args["cmd"] += " \"$EXTRA_FLAGS\""
			case "echoed":
				args["cmd"] = "echo 'gh pr create'"
			case "conditional":
				args["cmd"] = "false && gh pr create --title Fix"
			case "read tool":
				tool = "Read"
			case "ambiguous output":
				output += "\nhttps://github.com/example/project/pull/8"
			}
			raw, _ := json.Marshal(args)
			at := todo.Agents[0].LinkedAt.Add(time.Millisecond)
			call := proto.Item{Kind: proto.KindToolUse, ToolUseID: "native", ToolName: tool, ToolInput: raw, TS: at}
			result := proto.Item{Kind: proto.KindToolResult, ToolUseID: "native", Text: output, TS: at,
				Outcome: &proto.ToolOutcome{Status: proto.OutcomeOK}}
			switch name {
			case "deleted with structured evidence":
				result.Outcome.Git = &proto.OutcomeGit{Push: &proto.OutcomePush{Branch: "fix/parser"}}
			case "failed":
				result.IsError, result.Outcome.Status = true, proto.OutcomeFailed
			case "wrong result":
				result.ToolUseID = "unrelated"
			case "older call":
				call.TS = at.Add(-time.Hour)
			}
			work := artifactWork(todo)
			f.setItems(call, result, proto.Item{Kind: proto.KindNotice, TS: work.TurnAt})
			work.Work.Artifacts = work.Work.Artifacts[:1]
			s.putWork(t.Context(), work)
			_, saved := savedArtifactURLs(t, st, todo.ID)
			want := name == "created" || name == "pushed" || name == "pushed with options"
			if slices.Contains(saved, artifactPR) != want {
				t.Fatalf("native CLI result %s: links=%v", name, saved)
			}
			if name == "pushed" {
				f.mu.Lock()
				defer f.mu.Unlock()
				found := false
				for _, call := range f.calls {
					var args struct {
						Cwd string `json:"cwd"`
					}
					if call.Method == "git.pr" && json.Unmarshal(call.Params, &args) == nil && args.Cwd == "/code/feature" {
						found = true
					}
				}
				if !found {
					t.Fatal("native push's actual worktree was not verified")
				}
			}
		})
	}
}

func TestTaskRepositoryOwnershipDeliveryRecoveryCannotClaimReferencePR(t *testing.T) {
	st := repositorystore.New(todoTestDB(t))
	s, f := newQuietServiceOn(t, st)
	todo := artifactTask(t, s, f)
	s.deploy.forge = &fakeForge{}
	artifactNodeProof(f, artifactPR, "contributor", "contributor", "local/integration", "fix/parser", "abc", "abc")
	f.setItems(proto.Item{Role: "user", Kind: proto.KindText, Text: todo.Notes},
		proto.Item{Role: "assistant", Kind: proto.KindText, TS: todo.Agents[0].LinkedAt.Add(time.Millisecond),
			Text: "<closeout status=\"not_done\" merged=\"no\" deployed=\"no\">\nartifact: pr " + artifactPR + "\n</closeout>"})
	if pr, _, err := s.reportedTaskPR(t.Context(), todo, ""); pr != "" || err == nil {
		t.Fatal("delivery recovery bypassed ownership verification", pr, err)
	}
	if _, links := savedArtifactURLs(t, st, todo.ID); len(links) != 0 {
		t.Fatal("recovery imported a reference PR", links)
	}
}

func TestTaskRepositoryOwnershipRechecksAgentAfterNodeRead(t *testing.T) {
	st := repositorystore.New(todoTestDB(t))
	s, f := newQuietServiceOn(t, st)
	todo := artifactTask(t, s, f)
	f.answerNode("git.pr", func(string, json.RawMessage) (any, error) {
		now := time.Now()
		s.todos.mu.Lock()
		s.todos.todos[todo.ID].Agents[0].ReleasedAt = &now
		s.todos.mu.Unlock()
		return map[string]any{"branch": "fix/parser", "viewer": "contributor", "head_oid": "abc",
			"pr": map[string]string{"url": artifactPR, "author": "contributor", "head": "fix/parser", "head_oid": "abc"}}, nil
	})
	work := artifactWork(todo)
	work.Work.Artifacts = work.Work.Artifacts[:1]
	s.putWork(t.Context(), work)
	if _, links := savedArtifactURLs(t, st, todo.ID); len(links) != 0 {
		t.Fatal("a released Agent's late verification still changed associations", links)
	}
}

func TestReportedRuntimeDeliveryPRPassesExplicitForkURL(t *testing.T) {
	ctx := t.Context()
	st := repositorystore.New(todoTestDB(t))
	s, f := newQuietServiceOn(t, st)
	todo := artifactTask(t, s, f)
	f.answerNode("git.pr", func(_ string, args json.RawMessage) (any, error) {
		var in struct {
			URL string `json:"pr_url"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, err
		}
		if in.URL != artifactPR {
			return nil, fmt.Errorf("no pull requests found for branch fix/parser")
		}
		return map[string]any{"branch": "fix/parser", "head_oid": "abc", "viewer": "contributor", "pr": map[string]string{"url": artifactPR, "author": "contributor", "head": "fix/parser", "head_oid": "abc"}}, nil
	})
	raw, _ := json.Marshal(map[string]any{"kind": "progress", "text": "Fork PR ready", "delivery_pr": artifactPR})
	receipt, err := s.reportToSupervisor(ctx, todo.Agents[0].MachineID, todo.Agents[0].SessionID, raw, time.Now())
	if err != nil || !strings.Contains(receipt, `"delivery_pr":"`+artifactPR+`"`) || !strings.Contains(receipt, `"revision":1`) {
		t.Fatalf("receipt=%q err=%v", receipt, err)
	}
	_, urls := savedArtifactURLs(t, st, todo.ID)
	if !slices.Contains(urls, artifactPR) {
		t.Fatal(urls)
	}
}

func TestRejectedDeliveryPRIsVisibleToSupervisor(t *testing.T) {
	s, f, todo := newSupervisedServiceOn(t, repositorystore.New(todoTestDB(t)))
	s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
	a := todo.Agents[0]
	f.answerNode("git.pr", func(string, json.RawMessage) (any, error) {
		return map[string]any{}, nil
	})
	raw, _ := json.Marshal(map[string]any{"kind": "progress", "text": "Ready for review", "delivery_pr": artifactPR})
	if res := s.agentTool(t.Context(), a.MachineID, a.SessionID, "report_to_supervisor", raw); !res.IsError {
		t.Fatal("expected refusal")
	}
	current := todoNow(s, todo.ID)
	if current.Supervision.Progress == nil || current.Supervision.Progress.Kind != upReportBlocked || !strings.Contains(current.Supervision.Progress.Detail, artifactPR) {
		t.Fatalf("rejected delivery not visible on task: %+v", current.Supervision.Progress)
	}
	s.supervise.mu.Lock()
	found := false
	for _, g := range s.supervise.pending {
		if g.Todo == todo.ID && g.Kind == sigReport && g.Report == upReportBlocked && strings.Contains(g.Detail, artifactPR) {
			found = true
		}
	}
	s.supervise.mu.Unlock()
	if !found {
		t.Fatal("supervisor did not receive rejected delivery URL")
	}

	durable := storedSupervisePending(t, s)
	found = false
	for _, g := range durable {
		if g.Todo == todo.ID && g.Report == upReportBlocked && strings.Contains(g.Detail, artifactPR) && strings.Contains(g.Detail, "todo_repository_links_add") {
			found = true
		}
	}
	if !found {
		t.Fatal("rejected delivery did not survive in durable supervisor outbox")
	}

	s.superviseTimes = superviseTimings{gather: time.Nanosecond, every: time.Nanosecond, urgent: time.Nanosecond}
	s.sendDigest(t.Context())
	if notice := strings.Join(f.noticesTo("conv1"), "\n"); !strings.Contains(notice, artifactPR) || !strings.Contains(notice, "todo_repository_links_add") {
		t.Fatalf("supervisor did not receive repair notice: %s", notice)
	}
}

func TestMissingDeliveryPRSignalsReviewAndDeploy(t *testing.T) {
	for _, stage := range []string{"review", "deploy", "develop"} {
		t.Run(stage, func(t *testing.T) {
			s, _, todo := newSupervisedService(t)
			todo.StageKind, todo.Stage = "code", stage
			s.watchMissingDeliveryPR(t.Context(), todo, time.Now())
			s.supervise.mu.Lock()
			defer s.supervise.mu.Unlock()
			found := false
			for _, g := range s.supervise.pending {
				if g.Todo == todo.ID && g.Key == "missing-delivery-pr:"+stage {
					found = true
				}
			}
			if found != (stage != "develop") {
				t.Fatalf("stage=%s signalled=%v", stage, found)
			}
		})
	}
}

func TestTaskRepositoryOwnershipContinuesAfterCandidateFailure(t *testing.T) {
	const rejected = "https://github.com/example/other/pull/91"
	const secondRejected = "https://github.com/example/other/pull/92"
	for _, name := range []string{"rejected first", "owned first", "all rejected", "incomplete second proof"} {
		t.Run(name, func(t *testing.T) {
			st := repositorystore.New(todoTestDB(t))
			s, f := newQuietServiceOn(t, st)
			todo := artifactTask(t, s, f)
			urls := []string{rejected, artifactPR}
			if name == "owned first" {
				urls = []string{artifactPR, rejected}
			}
			if name == "all rejected" {
				urls = []string{rejected, secondRejected}
			}
			var called []string
			f.answerNode("git.pr", func(_ string, args json.RawMessage) (any, error) {
				var in struct {
					URL string `json:"pr_url"`
				}
				if err := json.Unmarshal(args, &in); err != nil {
					return nil, err
				}
				called = append(called, in.URL)
				if name == "incomplete second proof" {
					if in.URL == rejected {
						return map[string]any{"branch": "fix/parser", "head_oid": "abc", "viewer": "contributor", "pr": map[string]string{"url": rejected, "author": "someone-else", "head": "fix/parser", "head_oid": "abc"}}, nil
					}
					return map[string]any{"pr": map[string]string{"url": artifactPR, "author": "contributor", "head": "fix/parser", "head_oid": "abc"}}, nil
				}
				if in.URL != artifactPR {
					return nil, errors.New("head repository does not match checkout remote: " + in.URL)
				}
				return map[string]any{"branch": "fix/parser", "head_oid": "abc", "viewer": "contributor", "pr": map[string]string{"url": artifactPR, "author": "contributor", "head": "fix/parser", "head_oid": "abc"}}, nil
			})
			inputs := make([]repository.LinkInput, 0, len(urls))
			for _, u := range urls {
				inputs = append(inputs, repository.LinkInput{URL: u})
			}
			a := todo.Agents[0]
			owned, err := s.ownedTaskRepositoryLinkInputs(t.Context(), todo, a.MachineID, a.SessionID, inputs, "", "", time.Time{})
			if !slices.Equal(called, urls) {
				t.Fatalf("did not inspect every candidate: called=%v want=%v err=%v", called, urls, err)
			}
			switch name {
			case "all rejected":
				if err == nil || !strings.Contains(err.Error(), rejected) || len(owned) != 0 {
					t.Fatalf("first error not retained: owned=%v err=%v", owned, err)
				}
			case "incomplete second proof":
				if err != nil || len(owned) != 0 {
					t.Fatalf("incomplete proof borrowed prior candidate fields: owned=%v err=%v", owned, err)
				}
			default:
				if err != nil || len(owned) != 1 || owned[0].URL != artifactPR {
					t.Fatalf("verifiable delivery was lost: owned=%v err=%v", owned, err)
				}
			}
		})
	}
}

func TestExplicitDeliveryURLReportWithoutGitCwd(t *testing.T) {
	for _, tc := range []struct {
		name, author, address, head string
		verified, want              bool
	}{
		{"fork URL", "contributor", artifactPR, "abc", true, true},
		{"different author", "other", artifactPR, "abc", true, false},
		{"different review", "contributor", "https://github.com/example/project/pull/999", "abc", true, false},
		{"incomplete head", "contributor", artifactPR, "", true, false},
		{"old node lacks URL proof", "contributor", artifactPR, "abc", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := repositorystore.New(todoTestDB(t))
			s, f := newQuietServiceOn(t, st)
			todo := artifactTask(t, s, f)
			a := todo.Agents[0]
			f.setSessions(a.MachineID, proto.Session{SessionID: a.SessionID, Cwd: "/work/no-checkout"})
			explicitAttempted := false
			f.answerNode(proto.MethodGitStatus, func(string, json.RawMessage) (any, error) {
				// A rejected explicit report can subsequently be processed as an ordinary report.
				if !explicitAttempted || tc.want {
					t.Error("explicit delivery unnecessarily checked its working directory")
				}
				return proto.RepositoryIdentity{Version: 1, PathResolved: true}, nil
			})
			f.answerNode("git.pr", func(_ string, args json.RawMessage) (any, error) {
				var in struct {
					URL     string `json:"pr_url"`
					URLOnly bool   `json:"url_only"`
				}
				if err := json.Unmarshal(args, &in); err != nil {
					return nil, err
				}
				if !in.URLOnly || in.URL != artifactPR {
					return nil, errors.New("git symbolic-ref: not a git repository")
				}
				explicitAttempted = true
				return map[string]any{"url_verified": tc.verified, "viewer": "contributor", "pr": map[string]string{"url": tc.address, "author": tc.author, "head": "fork/topic", "head_oid": tc.head}}, nil
			})
			raw, _ := json.Marshal(map[string]any{"kind": "progress", "text": "Fork delivery from child checkout", "delivery_pr": artifactPR})
			receipt, err := s.reportToSupervisor(t.Context(), a.MachineID, a.SessionID, raw, time.Now())
			if tc.want {
				if err != nil || !strings.Contains(receipt, `"delivery_pr":"`+artifactPR+`"`) {
					t.Fatalf("explicit URL report rejected: receipt=%q err=%v", receipt, err)
				}
			} else if err == nil {
				t.Fatalf("unverified URL accepted: %q", receipt)
			}
			_, saved := savedArtifactURLs(t, st, todo.ID)
			if slices.Contains(saved, artifactPR) != tc.want {
				t.Fatalf("unexpected delivery links: %v", saved)
			}
		})
	}
}

func TestAutomaticDeliveryDiscoveryRejectsURLOnlyProof(t *testing.T) {
	st := repositorystore.New(todoTestDB(t))
	s, f := newQuietServiceOn(t, st)
	todo := artifactTask(t, s, f)
	f.answerNode("git.pr", func(_ string, args json.RawMessage) (any, error) {
		var in struct {
			URLOnly bool `json:"url_only"`
		}
		_ = json.Unmarshal(args, &in)
		if in.URLOnly {
			t.Error("automatic report discovery requested explicit URL ownership")
		}
		return map[string]any{"url_verified": true, "viewer": "contributor", "pr": map[string]string{"url": artifactPR, "author": "contributor", "head": "another/task", "head_oid": "abc"}}, nil
	})
	a := todo.Agents[0]
	owned, err := s.ownedTaskRepositoryLinkInputs(t.Context(), todo, a.MachineID, a.SessionID, []repository.LinkInput{{URL: artifactPR}}, "", "", time.Time{})
	if err != nil || len(owned) != 0 {
		t.Fatalf("automatic mention claimed another PR: %v %v", owned, err)
	}
}

func TestTaskRepositoryOwnershipSkipsNonPRGitHubLinks(t *testing.T) {
	s, f := newQuietService(t)
	todo := agentTask(t, s, f)
	a := todo.Agents[0]
	f.setSessions(a.MachineID, proto.Session{SessionID: a.SessionID, Cwd: "/code/project"})
	called := false
	f.answerNode("git.pr", func(string, json.RawMessage) (any, error) {
		called = true
		return nil, errors.New("invalid GitHub pull request URL")
	})
	var links []repository.LinkInput
	for _, url := range []string{
		"https://github.com",
		"https://www.github.com/example/project",
		"https://github.com/example/project/issues/7",
		"https://github.com/example/project/commit/abc",
		"https://api.github.com/repos/example/project",
		"https://ssh.github.com",
	} {
		links = append(links, repository.LinkInput{URL: url})
	}
	owned, err := s.ownedTaskRepositoryLinkInputs(t.Context(), todo, a.MachineID, a.SessionID, links, "", "", time.Time{})
	if called || err != nil || len(owned) != 0 {
		t.Fatalf("non-PR links reached ownership lookup: called=%v owned=%v err=%v", called, owned, err)
	}
}

func TestTaskRepositoryOwnershipRechecksCheckoutAndTransientFailure(t *testing.T) {
	s, f := newQuietService(t)
	todo := agentTask(t, s, f)
	a := todo.Agents[0]
	const cwd = "/code/project"
	f.setSessions(a.MachineID, proto.Session{SessionID: a.SessionID, Cwd: cwd})
	candidate := artifactPR
	identity := proto.RepositoryIdentity{Version: 1, PathResolved: true, Cwd: cwd}
	f.answerNode(proto.MethodGitStatus, func(_ string, raw json.RawMessage) (any, error) {
		var args proto.GitIdentityParams
		if err := json.Unmarshal(raw, &args); err != nil || args.Cwd != cwd || !args.IdentityOnly {
			t.Errorf("checkout preflight did not request local identity: %v, %v", args, err)
		}
		return identity, nil
	})
	calls := 0
	f.answerNode("git.pr", func(_ string, raw json.RawMessage) (any, error) {
		var args struct {
			URL     string `json:"pr_url"`
			URLOnly bool   `json:"url_only"`
		}
		if err := json.Unmarshal(raw, &args); err != nil || args.URL != candidate || args.URLOnly {
			t.Errorf("wrong checkout ownership request: %v, %v", args, err)
		}
		calls++
		if calls == 1 {
			return nil, context.DeadlineExceeded
		}
		return map[string]any{"branch": "topic", "head_oid": identity.HeadOID, "viewer": "contributor",
			"pr": map[string]string{"url": candidate, "author": "contributor", "head": "topic", "head_oid": identity.HeadOID}}, nil
	})
	lookup := func() ([]repository.LinkInput, error) {
		return s.ownedTaskRepositoryLinkInputs(t.Context(), todo, a.MachineID, a.SessionID,
			[]repository.LinkInput{{URL: candidate}}, "", "", time.Time{})
	}
	for range 2 {
		if owned, err := lookup(); len(owned) != 0 || err == nil || !strings.Contains(err.Error(), "not a Git repository") {
			t.Errorf("missing repository: owned=%v err=%v", owned, err)
		}
	}
	if calls != 0 {
		t.Fatalf("missing repository sent %d PR queries", calls)
	}
	identity.IsRepo = true
	if owned, err := lookup(); len(owned) != 0 || err == nil || !strings.Contains(err.Error(), "commit") {
		t.Fatalf("repository without a commit: owned=%v err=%v", owned, err)
	}
	if calls != 0 {
		t.Fatalf("missing commit sent %d PR queries", calls)
	}
	identity.HeadOID = "abc"
	if owned, err := lookup(); len(owned) != 0 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("transient failure after recovery: owned=%v err=%v", owned, err)
	}
	if owned, err := lookup(); len(owned) != 1 || owned[0].URL != artifactPR || err != nil || calls != 2 {
		t.Fatalf("transient lookup was not retried: owned=%v err=%v calls=%d", owned, err, calls)
	}
	candidate, identity.HeadOID = "https://github.com/example/project/pull/8", "def"
	if owned, err := lookup(); len(owned) != 1 || owned[0].URL != candidate || err != nil || calls != 3 {
		t.Fatalf("changed candidate and commit were not checked: owned=%v err=%v calls=%d", owned, err, calls)
	}
}
