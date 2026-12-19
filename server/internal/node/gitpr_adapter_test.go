//go:build !windows

package node

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

const (
	gitPRAdapterOrigin = "git@code.example.com:team/app.git"
	gitPRAdapterURL    = "https://code.example.com/team/app/reviews/12"
	gitPRAdapterBranch = "fix/check-app"
	gitPRAdapterDetail = `{"ok":true,"data":{"number":"12","canonical_url":"` + gitPRAdapterURL + `",
		"title":"Check the app","state":"open","draft":true,"base_ref":"main","head_ref":"` + gitPRAdapterBranch + `",
		"head_sha":"0123456789abcdef0123456789abcdef01234567","mergeable":"conflicting","review_state":"required",
		"ci_state":"failure","ci_checks":[{"name":"lint","status":"success"},{"name":"unit-test","status":"failure","url":"https://ci.example.com/run/1"},
			{"name":"build","status":"pending"},{"name":"deploy","status":"skipped"}]}}`
)

func TestGitPRLocalAdapter(t *testing.T) {
	for _, tc := range []struct {
		name, remote string
		tracked      bool
		capabilities []repositorywire.AdapterCapability
	}{
		{"origin with comments", gitPRAdapterOrigin, false, []repositorywire.AdapterCapability{repositorywire.AdapterCapabilityPRStatus, repositorywire.AdapterCapabilityPRRead}},
		{"tracked remote with status only", "https://code.example.com/team/app", true, []repositorywire.AdapterCapability{repositorywire.AdapterCapabilityPRStatus}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPullFixture(t)
			runPullGit(t, f.local, "switch", "-q", "-c", gitPRAdapterBranch)
			if tc.tracked {
				runPullGit(t, f.local, "remote", "add", "upstream", tc.remote)
				runPullGit(t, f.local, "config", "branch."+gitPRAdapterBranch+".remote", "upstream")
				runPullGit(t, f.local, "remote", "set-url", "origin", "https://github.com/team/app")
			} else {
				runPullGit(t, f.local, "remote", "set-url", "origin", tc.remote)
			}
			ghCalls := fakePRGh(t, "")
			calls := gitPRAdapterFixture(t, f.node, tc.capabilities, gitPRAdapterDetail)
			answer, err := callGitPR(t, f)
			if err != nil {
				t.Fatal(err)
			}
			p, ok := answer.(map[string]any)["pr"].(GitPR)
			if !ok || p.Number != 12 || p.URL != gitPRAdapterURL || p.Title != "Check the app" || p.State != "OPEN" ||
				!p.Draft || p.Base != "main" || p.Head != gitPRAdapterBranch || p.HeadOID != "0123456789abcdef0123456789abcdef01234567" ||
				p.Mergeable != "CONFLICTING" || p.Review != "REVIEW_REQUIRED" || p.ChecksState != "failing" {
				t.Fatalf("git.pr returned %+v", answer)
			}
			if len(p.Checks) != 4 || p.Checks[0].State != "pass" || p.Checks[1] != (GitCheck{Name: "unit-test", State: "fail", URL: "https://ci.example.com/run/1"}) ||
				p.Checks[2].State != "pending" || p.Checks[3].State != "skipped" {
				t.Fatalf("checks = %+v", p.Checks)
			}
			asks := calls()
			wantCalls := 2
			if !tc.tracked {
				wantCalls++
			}
			if len(asks) != wantCalls || asks[0].Op != repositorywire.AdapterOpRepoGet || asks[1].Op != repositorywire.AdapterOpPRGet {
				t.Fatalf("adapter calls = %+v", asks)
			}
			wantRepo := repositorywire.Identity{Provider: "node:acme-code", InstanceURL: "https://code.example.com",
				Path: "team/app", CanonicalURL: "https://code.example.com/team/app"}
			var lookup repositorywire.AdapterRepoGetParams
			if err := json.Unmarshal(asks[0].Params, &lookup); err != nil || lookup.URL != tc.remote || lookup.Check {
				t.Fatalf("repo.get params = %+v, %v", lookup, err)
			}
			var head repositorywire.AdapterPRGetParams
			if err := json.Unmarshal(asks[1].Params, &head); err != nil || head != (repositorywire.AdapterPRGetParams{Repo: wantRepo, HeadRef: gitPRAdapterBranch}) {
				t.Fatalf("pr.get params = %+v, %v", head, err)
			}
			if tc.tracked {
				if len(p.Threads) != 0 || p.ThreadsComplete {
					t.Fatalf("status-only adapter returned threads: %+v", p.Threads)
				}
			} else {
				var comments repositorywire.AdapterPRCommentsParams
				if err := json.Unmarshal(asks[2].Params, &comments); err != nil || asks[2].Op != repositorywire.AdapterOpPRComments ||
					comments != (repositorywire.AdapterPRCommentsParams{Repo: wantRepo, Number: "12", UnresolvedOnly: true, Limit: 30}) {
					t.Fatalf("pr.comments params = %+v, %v", comments, err)
				}
				if len(p.Threads) != 1 || p.Threads[0].Path != "src/app.go" || p.Threads[0].Line != 7 || len(p.Threads[0].Comments) != 1 {
					t.Fatalf("unresolved threads = %+v", p.Threads)
				}
				c := p.Threads[0].Comments[0]
				if c.Author != "alice" || c.Body != "Handle the empty input." || c.URL != gitPRAdapterURL+"#discussion-1" || c.At.IsZero() {
					t.Fatalf("comment = %+v", c)
				}
			}
			if got := ghCalls(); len(got) != 1 || got[0] != "" {
				t.Fatalf("adapter route called gh: %v", got)
			}
		})
	}
}

func TestGitPRLocalAdapterErrorsAndGitHubFallback(t *testing.T) {
	for _, tc := range []struct {
		name, remote string
		capability   repositorywire.AdapterCapability
		adapterError repositorywire.AdapterErrorCode
		wantCode     string
	}{
		{"no matching host", "https://github.com/team/app", repositorywire.AdapterCapabilityPRStatus, "", ""},
		{"no status capability", gitPRAdapterOrigin, repositorywire.AdapterCapabilityPRRead, "", ""},
		{"no pull request", gitPRAdapterOrigin, repositorywire.AdapterCapabilityPRStatus, repositorywire.AdapterErrorNotFound, ""},
		{"signed out", gitPRAdapterOrigin, repositorywire.AdapterCapabilityPRStatus, repositorywire.AdapterErrorNotSignedIn, proto.CodeNotSignedIn},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPullFixture(t)
			runPullGit(t, f.local, "remote", "set-url", "origin", tc.remote)
			ghCalls := fakePRGh(t, "")
			calls := gitPRAdapterFixture(t, f.node, []repositorywire.AdapterCapability{tc.capability},
				`{"ok":false,"error":{"code":"`+string(tc.adapterError)+`","message":"Acme Code could not read the review."}}`)

			answer, err := callGitPR(t, f)
			switch {
			case tc.wantCode != "":
				if code, _ := gitCodeOf(t, err); code != tc.wantCode {
					t.Fatalf("git.pr code = %s, want %s", code, tc.wantCode)
				}
			case tc.adapterError == repositorywire.AdapterErrorNotFound:
				if err != nil || answer.(map[string]any)["pr"] != nil || answer.(map[string]any)["branch"] != "main" {
					t.Fatalf("no PR answer = %+v, %v", answer, err)
				}
			default:
				if err != nil || answer.(map[string]any)["pr"].(GitPR).Number != 42 || !strings.HasPrefix(ghCalls()[0], "pr view ") || len(calls()) != 0 {
					t.Fatalf("git.pr gh fallback = %+v, %v; gh calls %v", answer, err, ghCalls())
				}
				return
			}
			if len(calls()) != 2 || ghCalls()[0] != "" {
				t.Fatalf("error took another path: adapter calls %v, gh calls %v", calls(), ghCalls())
			}
		})
	}
}

func TestGitPRLocalAdapterDoesNotWriteToASecondaryGitHubRemote(t *testing.T) {
	f := newPullFixture(t)
	runPullGit(t, f.local, "remote", "set-url", "origin", gitPRAdapterOrigin)
	runPullGit(t, f.local, "remote", "add", "github", "https://github.com/team/app")
	ghCalls := fakePRGh(t, "")
	calls := gitPRAdapterFixture(t, f.node, []repositorywire.AdapterCapability{repositorywire.AdapterCapabilityPRStatus}, gitPRAdapterDetail)

	_, err := f.node.gitPRMerge(t.Context(), f.local, 12, "squash", true, false)
	if code, _ := gitCodeOf(t, err); code != gitCodeNotGitHub {
		t.Fatalf("merge PR from a read-only adapter = %v", err)
	}
	_, err = f.node.gitPRCreate(t.Context(), f.local, "Check the app", "", "", false)
	if code, _ := gitCodeOf(t, err); code != gitCodeNotGitHub {
		t.Fatalf("create PR on a read-only adapter = %v", err)
	}
	if len(calls()) != 0 || ghCalls()[0] != "" {
		t.Fatalf("read-only source invoked a write command: adapter calls %v, gh calls %v", calls(), ghCalls())
	}
}

func callGitPR(t *testing.T, f pullFixture) (any, error) {
	t.Helper()
	params, err := json.Marshal(gitCwdParams{Cwd: f.local})
	if err != nil {
		t.Fatal(err)
	}
	return f.node.handleMethod(t.Context(), methodGitPR, params)
}

func gitPRAdapterFixture(t *testing.T, n *Node, capabilities []repositorywire.AdapterCapability, detail string) func() []repositorywire.AdapterCommandRequest {
	t.Helper()
	home := repoAdapterTestHome(t)
	program := filepath.Join(home, "adapter")
	script := `#!/bin/sh
IFS= read -r request
printf '%s\n' "$request" >> calls
case "$request" in
  *'"op":"repo.get"'*) cat <<'JSON'
{"ok":true,"data":{"instance_url":"https://code.example.com","path":"team/app","canonical_url":"https://code.example.com/team/app"}}
JSON
    ;;
  *'"op":"pr.get"'*) cat <<'JSON'
` + detail + `
JSON
    ;;
  *'"op":"pr.comments"'*) cat <<'JSON'
{"ok":true,"data":{"items":[
  {"id":"1","kind":"review_inline","author":"alice","body":"Handle the empty input.","path":"src/app.go","line":7,
   "resolved":"unresolved","created_at":"2026-12-04T06:30:00Z","url":"` + gitPRAdapterURL + `#discussion-1"},
  {"id":"2","kind":"review_inline","body":"Fixed.","resolved":"resolved"}]}}
JSON
    ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	entry := repoAdapterTestEntry(program)
	entry.Capabilities = capabilities
	writeRepoAdapterTestFile(t, filepath.Join(home, repoAdapterConfigFile), repoAdapterConfig{Version: 1, Adapters: []repoAdapterEntry{entry}}, 0o600)
	var err error
	n.repoAdapters, err = loadRepoAdapterRegistry(home)
	if err != nil {
		t.Fatal(err)
	}
	return func() []repositorywire.AdapterCommandRequest {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(home, "calls"))
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		var calls []repositorywire.AdapterCommandRequest
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var call repositorywire.AdapterCommandRequest
			if err := json.Unmarshal([]byte(line), &call); err != nil {
				t.Fatal(err)
			}
			calls = append(calls, call)
		}
		return calls
	}
}
