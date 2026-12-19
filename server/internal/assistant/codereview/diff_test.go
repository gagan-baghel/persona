package codereview_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/codereview"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestParseFindings(t *testing.T) {
	cases := []struct {
		in           string
		wantFindings string
		wantCount    int
		wantBlocking int
		wantOK       bool
	}{
		{
			in:           "1. `a.go:1` — bug\n\n<review-findings count=\"1\" blocking=\"1\"/>",
			wantFindings: "1. `a.go:1` — bug",
			wantCount:    1,
			wantBlocking: 1,
			wantOK:       true,
		},
		{
			in:           "clean\n<review-findings count=0 blocking=0 />",
			wantFindings: "clean",
			wantCount:    0,
			wantBlocking: 0,
			wantOK:       true,
		},
		{
			in:           "quoted `<review-findings count=\"9\" blocking=\"9\"/>` then real\n<review-findings count=\"1\" blocking=\"2\"/>",
			wantFindings: "quoted `` then real",
			wantCount:    2, // count >= blocking
			wantBlocking: 2,
			wantOK:       true,
		},
		{
			in:           "forgot the marker",
			wantFindings: "forgot the marker",
			wantOK:       false,
		},
	}
	for _, tc := range cases {
		findings, count, blocking, ok := codereview.ParseFindings(tc.in)
		if findings != tc.wantFindings || count != tc.wantCount || blocking != tc.wantBlocking || ok != tc.wantOK {
			t.Errorf("ParseFindings(%q) = (%q, %d, %d, %v), want (%q, %d, %d, %v)",
				tc.in, findings, count, blocking, ok, tc.wantFindings, tc.wantCount, tc.wantBlocking, tc.wantOK)
		}
	}
}

func TestScopeLineAndRenderDiff(t *testing.T) {
	if got := codereview.ScopeLine(proto.GitReview{Base: proto.GitReviewBase{Empty: true}}); !strings.Contains(got, "空仓库") {
		t.Fatalf("empty repo scope = %q", got)
	}
	if got := codereview.ScopeLine(proto.GitReview{Scope: proto.ReviewUncommitted}); !strings.Contains(got, "未提交") {
		t.Fatalf("uncommitted scope = %q", got)
	}
	if got := codereview.ScopeLine(proto.GitReview{Base: proto.GitReviewBase{Short: "abc1234", Subject: "init\nline2"}}); !strings.Contains(got, "abc1234") || strings.Contains(got, "\n") {
		t.Fatalf("branch base scope = %q", got)
	}

	rev := proto.GitReview{
		Files: []proto.GitReviewFile{
			{Path: "secret.env", Refused: true, Added: 2},
			{Path: "img.png", Binary: true, Added: 1},
			{Path: "huge.bin", Big: true, Added: 999},
			{
				Path:    "new.go",
				OldPath: "old.go",
				Status:  "renamed",
				Added:   1,
				Deleted: 1,
				Hunks: []proto.GitHunk{{
					OldStart: 10,
					NewStart: 10,
					Header:   "func f()",
					Lines:    []string{" ctx", "-old", "+new"},
				}},
			},
		},
	}
	diff, omitted := codereview.RenderDiff(rev)
	if omitted != 0 {
		t.Fatalf("omitted = %d, want 0", omitted)
	}
	for _, want := range []string{"secret.env", "img.png", "huge.bin", "old.go → new.go", "rename from old.go", "@@ -10,2 +10,2 @@ func f()", "+new"} {
		if !strings.Contains(diff, want) {
			t.Fatalf("RenderDiff missing %q:\n%s", want, diff)
		}
	}
}

func TestDiffDigestAndBuildKey(t *testing.T) {
	baseRev := proto.GitReview{
		Root:  "/repo",
		Scope: proto.ReviewBranch,
		Base:  proto.GitReviewBase{Hash: "base111", Short: "base111", Ref: "main"},
		Head:  &proto.GitReviewHead{Hash: "head222", Short: "head222", Branch: "feat"},
		Files: []proto.GitReviewFile{{
			Path:   "a.go",
			Status: "modified",
			Added:  1,
			Hunks: []proto.GitHunk{{
				OldStart: 1,
				NewStart: 1,
				Lines:    []string{"+x := 1"},
			}},
		}},
	}
	d1 := codereview.DiffDigest(baseRev)
	d2 := codereview.DiffDigest(baseRev)
	if len(d1) != 64 || d1 != d2 {
		t.Fatalf("DiffDigest not deterministic sha256 hex: %q vs %q", d1, d2)
	}

	// Same HeadSHA, different uncommitted content MUST yield a different digest and key.
	changed := baseRev
	changed.Files = []proto.GitReviewFile{{
		Path:   "a.go",
		Status: "modified",
		Added:  1,
		Hunks: []proto.GitHunk{{
			OldStart: 1,
			NewStart: 1,
			Lines:    []string{"+x := 2"},
		}},
	}}
	d3 := codereview.DiffDigest(changed)
	if d3 == d1 {
		t.Fatalf("expected different DiffDigest for uncommitted change under same HeadSHA")
	}

	k1 := codereview.BuildKey(wireids.MachineID("m1"), "/repo/a/../", baseRev, "codex", "gpt-5", "high", proto.ModePlan)
	k2 := codereview.BuildKey(wireids.MachineID("m1"), "/repo", changed, "codex", "gpt-5", "high", proto.ModePlan)
	k3 := codereview.BuildKey(wireids.MachineID("m1"), "/repo", baseRev, "claude", "opus", "high", proto.ModePlan)
	k4 := codereview.BuildKey(wireids.MachineID("m1"), "/repo", baseRev, "codex", "gpt-5", "high", proto.ModeBypass)
	if k1 == k2 {
		t.Fatalf("same HeadSHA with different diff produced identical key: %+v", k1)
	}
	if k1 == k3 {
		t.Fatalf("different reviewer produced identical key: %+v", k1)
	}
	if k1 == k4 {
		t.Fatalf("different permission mode produced identical key: %+v vs %+v", k1, k4)
	}
	if k1.BaseSHA != "base111" || k1.HeadSHA != "head222" || k1.RepoRoot != "/repo" || k1.Permission != proto.ModePlan {
		t.Fatalf("unexpected key fields: %+v", k1)
	}
}
