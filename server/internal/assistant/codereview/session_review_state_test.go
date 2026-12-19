package codereview

import (
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestFillSessionReviewState(t *testing.T) {
	t.Run("empty cwd marks non-git without probing node", func(t *testing.T) {
		out := assistantwire.SessionReviewStateResponse{HasChanges: true}
		called := false
		err := FillSessionReviewState(&out, "", func(string) (*proto.GitReview, string, error) {
			called = true
			return nil, "", nil
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if called {
			t.Fatal("probe should not run for empty cwd")
		}
		if !out.NotGitRepo || out.HasChanges {
			t.Fatalf("out = %+v, want NotGitRepo=true HasChanges=false", out)
		}
	})

	t.Run("proto.CodeNotGit returns calm non-git state instead of error", func(t *testing.T) {
		out := assistantwire.SessionReviewStateResponse{HasChanges: true}
		err := FillSessionReviewState(&out, "/tmp/plain", func(string) (*proto.GitReview, string, error) {
			return nil, "", &rpc.Error{Code: proto.CodeNotGit, Message: "not a Git repository"}
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !out.NotGitRepo || out.HasChanges {
			t.Fatalf("out = %+v, want NotGitRepo=true HasChanges=false", out)
		}
	})

	t.Run("unexpected error is returned unchanged", func(t *testing.T) {
		wantErr := errors.New("machine offline")
		out := assistantwire.SessionReviewStateResponse{HasChanges: true}
		err := FillSessionReviewState(&out, "/tmp/repo", func(string) (*proto.GitReview, string, error) {
			return nil, "", wantErr
		})
		if !errors.Is(err, wantErr) {
			t.Fatalf("err = %v, want %v", err, wantErr)
		}
		if out.NotGitRepo {
			t.Fatalf("out.NotGitRepo = true on unrelated error")
		}
	})

	t.Run("git repo changes set HasChanges", func(t *testing.T) {
		out := assistantwire.SessionReviewStateResponse{}
		err := FillSessionReviewState(&out, "/tmp/repo", func(string) (*proto.GitReview, string, error) {
			return &proto.GitReview{Files: []proto.GitReviewFile{{Path: "main.go"}}}, "main", nil
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if out.NotGitRepo || !out.HasChanges {
			t.Fatalf("out = %+v, want NotGitRepo=false HasChanges=true", out)
		}
	})

	t.Run("truncated git review sets HasChanges", func(t *testing.T) {
		out := assistantwire.SessionReviewStateResponse{}
		err := FillSessionReviewState(&out, "/tmp/repo", func(string) (*proto.GitReview, string, error) {
			return &proto.GitReview{Truncated: true}, "main", nil
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if out.NotGitRepo || !out.HasChanges {
			t.Fatalf("out = %+v, want NotGitRepo=false HasChanges=true", out)
		}
	})

	t.Run("clean git repo clears HasChanges without marking NotGitRepo", func(t *testing.T) {
		out := assistantwire.SessionReviewStateResponse{HasChanges: true}
		err := FillSessionReviewState(&out, "/tmp/repo", func(string) (*proto.GitReview, string, error) {
			return &proto.GitReview{}, "main", nil
		})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if out.NotGitRepo || out.HasChanges {
			t.Fatalf("out = %+v, want NotGitRepo=false HasChanges=false", out)
		}
	})
}
