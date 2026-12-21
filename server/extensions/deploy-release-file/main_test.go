package deployreleasefile

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestReleaseFileVerifierCheck(t *testing.T) {
	const shaA = "0123456789abcdef0123456789abcdef01234567"
	const shaB = "fedcba9876543210fedcba9876543210fedcba98"
	path := filepath.Join(t.TempDir(), "releases.json")
	if err := os.WriteFile(path, []byte(`{"releases":[{"environment":"prod","repository":"gitlab.com/acme/svc","running_commit":"`+shaA+`","running_version":"1.2.0","included_commits":["`+shaB+`"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	v := NewVerifier(path)
	res, err := v.Check(context.Background(), wire.DeployCheckParams{
		Contribution: contributionID,
		Environment:  "prod",
		Repository:   "gitlab.com/acme/svc",
		Commit:       shaB,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.State != wire.DeployStateIn || res.RunningCommit != shaA || res.RunningVersion != "1.2.0" {
		t.Fatalf("unexpected result: %+v", res)
	}

	out, err := v.Check(context.Background(), wire.DeployCheckParams{
		Contribution: contributionID,
		Environment:  "prod",
		Repository:   "gitlab.com/acme/svc",
		Commit:       "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	})
	if err != nil || out.State != wire.DeployStateOut {
		t.Fatalf("expected out: %+v, %v", out, err)
	}
}
