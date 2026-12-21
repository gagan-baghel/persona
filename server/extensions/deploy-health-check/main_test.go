package deployhealthcheck

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestHealthVerifierCheck(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"commit":"` + sha + `","version":"2.3.4"}`))
	}))
	defer srv.Close()

	v := NewVerifier(map[string]target{
		"prod:github.com/acme/api": {EndpointURL: srv.URL, TargetURL: "https://status.acme.test/api"},
	}, srv.Client())

	res, err := v.Check(context.Background(), wire.DeployCheckParams{
		Contribution: contributionID,
		Environment:  "prod",
		Repository:   "github.com/acme/api",
		Commit:       sha,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.State != wire.DeployStateIn || res.RunningCommit != sha || res.RunningVersion != "2.3.4" {
		t.Fatalf("unexpected result: %+v", res)
	}

	diff, err := v.Check(context.Background(), wire.DeployCheckParams{
		Contribution: contributionID,
		Environment:  "prod",
		Repository:   "github.com/acme/api",
		Commit:       "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	})
	if err != nil || diff.State != wire.DeployStateUnknown {
		t.Fatalf("mismatch without exclusion proof must return unknown: %+v, %v", diff, err)
	}

	unv, err := v.Check(context.Background(), wire.DeployCheckParams{
		Contribution: contributionID,
		Environment:  "prod",
		Repository:   "github.com/acme/unknown",
		Commit:       sha,
	})
	if err != nil || unv.State != wire.DeployStateUnverified {
		t.Fatalf("expected unverified: %+v, %v", unv, err)
	}
}
