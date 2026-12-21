package extmgr

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/extension/sandbox"
)

func TestResolveSandboxGrants(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, "Projects", "site")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	homeFn := func() (string, error) { return home, nil }
	var cfg Config
	raw := `{"extension_sandbox_grants":{"pac":{"read":[` + grantJSON(t, project) + `]},"pac@market":{"read":[` + grantJSON(t, home) + `]}}}`
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}

	if got, err := resolveSandboxGrants(cfg.ExtensionSandboxGrants, "other", "", homeFn); err != nil || got != nil {
		t.Fatalf("an extension with no grant keeps the default sandbox: %v %v", got, err)
	}
	got, err := resolveSandboxGrants(cfg.ExtensionSandboxGrants, "pac", "", homeFn)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	// The storage key's entry wins over the id's, and its bad path refuses the start rather than falling back.
	if got, err := resolveSandboxGrants(cfg.ExtensionSandboxGrants, "pac", "pac@market", homeFn); !errors.Is(err, sandbox.ErrGrant) || got != nil {
		t.Fatalf("want refusal, got %v %v", got, err)
	}
	if got, err := resolveSandboxGrants(cfg.ExtensionSandboxGrants, "pac", "", func() (string, error) { return "", errors.New("no home") }); !errors.Is(err, sandbox.ErrGrant) || got != nil {
		t.Fatalf("no home must refuse: %v %v", got, err)
	}
	var none *extensions
	if got, err := none.sandboxGrants("pac", ""); err != nil || got != nil {
		t.Fatalf("%v %v", got, err)
	}
}

func grantJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
