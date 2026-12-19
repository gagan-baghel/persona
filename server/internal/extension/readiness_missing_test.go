package extension

import (
	"context"
	"errors"
	"testing"
)

// failingSecretsStore wraps the test in-memory store and makes every secret read fail with an infrastructure
// error, modeling a secret-store/database outage during the readiness dependency check.
type failingSecretsStore struct {
	*memStore
	err error
}

func (s *failingSecretsStore) ExtensionSecrets(context.Context, string) (map[string]string, error) {
	return nil, s.err
}

// secretRequiredPackage writes an installed package that declares one required secret, so the readiness graph must
// read the secret store to decide whether setup is complete.
func secretRequiredPackage(t *testing.T, id string) string {
	t.Helper()
	return dependencyPackage(t, id, "1.0.0", nil, func(m map[string]any) {
		m["secrets"] = []any{map[string]any{"name": "api_key", "title": "API Key", "required": true}}
	})
}

// TestMissingWithReadErrorDistinguishesUnknown pins the tri-state readiness distinction the scheduler relies on
// (#13402 round blocking finding 2): a plain secret-store/database error is returned as a non-nil read error even
// though the problems list carries a diagnostic, so callers treat readiness as unknown rather than definitively
// not-ready; a healthy store with a required secret unset is a definitive missing answer with no read error.
func TestMissingWithReadErrorDistinguishesUnknown(t *testing.T) {
	ctx := context.Background()

	t.Run("infrastructure read error is unknown", func(t *testing.T) {
		store := &failingSecretsStore{memStore: newMemStore(), err: errors.New("temporary readiness read failure")}
		r := NewRegistry(t.TempDir(), store, rot13{}, 202611100000)
		dir := secretRequiredPackage(t, "ready-unknown")
		pv, err := r.Preview(ctx, dir, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Install(ctx, pv.ID, pv.Digest, "test"); err != nil {
			t.Fatal(err)
		}
		p := r.Get("ready-unknown")
		if p == nil {
			t.Fatal("extension not installed")
		}
		missing, readErr := r.MissingWithReadError(ctx, p)
		if readErr == nil {
			t.Fatalf("a failing secret read must be reported as an unknown readiness error; missing=%v", missing)
		}
		if !errors.Is(readErr, store.err) {
			t.Fatalf("read error = %v, want %v", readErr, store.err)
		}
		if len(missing) == 0 {
			t.Fatal("the graph still appends the status diagnostic for the failed read")
		}
		// The legacy Missing view keeps returning the diagnostic slice without the error.
		if got := r.Missing(ctx, p); len(got) == 0 {
			t.Fatal("Missing must still return the readiness diagnostics")
		}
	})

	t.Run("unset required secret is definitively not ready", func(t *testing.T) {
		r, _, _ := newTestRegistry(t)
		dir := secretRequiredPackage(t, "ready-missing")
		pv, err := r.Preview(ctx, dir, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Install(ctx, pv.ID, pv.Digest, "test"); err != nil {
			t.Fatal(err)
		}
		p := r.Get("ready-missing")
		missing, readErr := r.MissingWithReadError(ctx, p)
		if readErr != nil {
			t.Fatalf("a healthy secret store with an unset secret is a definitive missing answer, got read error %v", readErr)
		}
		if len(missing) == 0 {
			t.Fatal("the required unset secret must be reported missing")
		}
	})
}
