package gitlabhost_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/gitlabhost"
	"github.com/nwverse/persona/server/internal/assistant/repository"
)

const selfHosted = "https://gitlab.example.test/team/app/-/merge_requests/7"

// managerJSON writes body as a manager.json of its own and returns its path.
func managerJSON(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manager.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// instanceJSON is a manager.json naming one GitLab instance and its token_file.
func instanceJSON(t *testing.T, instance, tokenFile string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"gitlab": map[string]any{"instances": []map[string]string{
		{"instance_url": instance, "token_file": tokenFile}}}})
	if err != nil {
		t.Fatal(err)
	}
	return managerJSON(t, string(raw))
}

// reader is a ReviewFunc that answers merged and keeps what it was asked: "instance path!number token".
type reader struct{ asked []string }

func (r *reader) read(_ context.Context, id repository.Identity, link repository.TaskLink, token string) (repository.ReviewStatus, error) {
	r.asked = append(r.asked, id.InstanceURL+" "+id.Path+"!"+link.Number+" "+token)
	return repository.ReviewStatus{State: repository.ReviewMerged}, nil
}

// RepositoryChecker carries manager.json's trusted targets and GitHub proxy; no path, or no file there, is a checker
// with neither, and a file that is empty or not JSON of that shape cannot be read.
func TestRepositoryChecker(t *testing.T) {
	for _, path := range []string{"", filepath.Join(t.TempDir(), "manager.json")} {
		if c, err := gitlabhost.RepositoryChecker(path); err != nil || !reflect.DeepEqual(c, repository.Checker{}) {
			t.Fatalf("RepositoryChecker(%q) = %+v, %v; want one with neither", path, c, err)
		}
	}
	c, err := gitlabhost.RepositoryChecker(managerJSON(t, `{"repository_trusted_targets":[{"instance_url":"https://code.example.test","networks":["fd00::/8"]}],`+
		`"github":{"proxy":"http://proxy.example.test:3128"},`+
		`"gitlab":{"instances":[{"instance_url":"https://gitlab.example.test","token_file":"~/.persona/gitlab.token"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := repository.Checker{GitHubProxy: "http://proxy.example.test:3128",
		TrustedTargets: []repository.TrustedTarget{{InstanceURL: "https://code.example.test", Networks: []string{"fd00::/8"}}}}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("read %+v, want %+v", c, want)
	}
	for _, body := range []string{"", " \n", "{", `{"gitlab":[]}`} {
		if c, err := gitlabhost.RepositoryChecker(managerJSON(t, body)); err == nil || err.Error() != "manager.json cannot be read" ||
			!reflect.DeepEqual(c, repository.Checker{}) {
			t.Fatalf("RepositoryChecker of %q: %+v, %v", body, c, err)
		}
	}
}

// For is built-in GitLab for gitlab.com and for the https instances manager.json names, by host name in any case; a
// manager.json that cannot be read names none.
func TestForPicksTheHost(t *testing.T) {
	path := managerJSON(t, `{"gitlab":{"instances":[{"instance_url":"https://GitLab.Example.Test/","token_file":"t"},`+
		`{"instance_url":"http://plain.example.test","token_file":"t"}]}}`)
	for host, want := range map[string]bool{"gitlab.com": true, "gitlab.example.test": true, "plain.example.test": false, "github.com": false} {
		if h, ok := gitlabhost.For(host, path, nil); ok != want || ok && h.Name() != "GitLab" {
			t.Fatalf("For(%q) = %v, want %v", host, ok, want)
		}
	}
	unreadable := managerJSON(t, "{")
	if _, ok := gitlabhost.For("gitlab.example.test", unreadable, nil); ok {
		t.Fatal("an unreadable manager.json named an instance")
	}
	if _, ok := gitlabhost.For("gitlab.com", unreadable, nil); !ok {
		t.Fatal("gitlab.com without a manager.json")
	}
}

// A named instance's merge request is read with its token, read from token_file ("~/" is the home) at each read, and
// review is asked at each read too: a reader set after the host was made is the one that reads.
func TestReviewStatusReadsWithTheInstanceToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	token := filepath.Join(home, "gitlab.token")
	if err := os.WriteFile(token, []byte("first-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var read gitlabhost.ReviewFunc
	h, ok := gitlabhost.For("gitlab.example.test", instanceJSON(t, "https://gitlab.example.test/", "~/gitlab.token"),
		func() gitlabhost.ReviewFunc { return read })
	if !ok {
		t.Fatal("the named instance was not GitLab's")
	}
	r := &reader{}
	read = r.read
	if st, err := h.ReviewStatus(context.Background(), selfHosted); err != nil || st.State != repository.ReviewMerged {
		t.Fatalf("read %+v, %v", st, err)
	}
	if err := os.WriteFile(token, []byte("second-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ReviewStatus(context.Background(), selfHosted); err != nil {
		t.Fatal(err)
	}
	want := []string{"https://gitlab.example.test team/app!7 first-token", "https://gitlab.example.test team/app!7 second-token"}
	if !slices.Equal(r.asked, want) {
		t.Fatalf("asked %q, want %q", r.asked, want)
	}
}

// gitlab.com with no entry reads without a token.
func TestReviewStatusOnGitLabComWithoutAToken(t *testing.T) {
	r := &reader{}
	h, ok := gitlabhost.For("gitlab.com", "", func() gitlabhost.ReviewFunc { return r.read })
	if !ok {
		t.Fatal("gitlab.com was not GitLab's")
	}
	if _, err := h.ReviewStatus(context.Background(), "https://gitlab.com/team/app/-/merge_requests/3"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"https://gitlab.com team/app!3 "}; !slices.Equal(r.asked, want) {
		t.Fatalf("asked %q, want %q", r.asked, want)
	}
}

// A link that is not a merge request, an address on another instance than the token's and a token_file that cannot
// be read are refused before the reader is asked.
func TestReviewStatusRefuses(t *testing.T) {
	r := &reader{}
	h, _ := gitlabhost.For("gitlab.example.test", instanceJSON(t, "https://gitlab.example.test", filepath.Join(t.TempDir(), "missing.token")),
		func() gitlabhost.ReviewFunc { return r.read })
	ctx := context.Background()
	for _, link := range []string{"https://gitlab.example.test/team/app/-/issues/7", "https://github.com/team/app/pull/7"} {
		if _, err := h.ReviewStatus(ctx, link); !errors.Is(err, repository.ErrNotReviewRequest) {
			t.Fatalf("%s: %v", link, err)
		}
	}
	if _, err := h.ReviewStatus(ctx, "https://gitlab.com/team/app/-/merge_requests/3"); err == nil ||
		!strings.Contains(err.Error(), "not on the instance") {
		t.Fatalf("another instance: %v", err)
	}
	if _, err := h.ReviewStatus(ctx, selfHosted); !errors.Is(err, gitlabhost.ErrTokenUnreadable) {
		t.Fatalf("unreadable token_file: %v", err)
	}
	if len(r.asked) != 0 {
		t.Fatalf("asked %q", r.asked)
	}
}
