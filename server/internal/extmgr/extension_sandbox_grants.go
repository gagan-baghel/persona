package extmgr

import (
	"os"

	"github.com/nwverse/persona/server/internal/extension/sandbox"
)

// extensionSandboxGrant is one extension's entry in `extension_sandbox_grants`: the folders or files its macOS
// sandbox may read and the helper programs it may run, as absolute paths (sandbox.ResolveGrant checks them).
type extensionSandboxGrant struct {
	Read []string `json:"read,omitempty"`
	Exec []string `json:"exec,omitempty"`
}

// sandboxGrants is what the owner granted one extension's macOS sandbox in the machine config
// (`extension_sandbox_grants`, #31778), checked against this home directory: none when nothing is granted, or the
// refusal that keeps the extension from starting. The storage key, naming one installed copy, is looked up before the
// id; an entry is never merged from both.
func (ps *extensions) sandboxGrants(id, storageKey string) ([]sandbox.GrantedPath, error) {
	if ps == nil || ps.h == nil || ps.h.cfg == nil {
		return nil, nil
	}
	return resolveSandboxGrants(ps.h.cfg.ExtensionSandboxGrants, id, storageKey, sandboxHome)
}

// sandboxHome is the home directory grants are checked against (tests replace it).
var sandboxHome = os.UserHomeDir

func resolveSandboxGrants(all map[string]extensionSandboxGrant, id, storageKey string, home func() (string, error)) ([]sandbox.GrantedPath, error) {
	g, ok := all[storageKey]
	if !ok || storageKey == "" {
		g, ok = all[id]
	}
	if !ok {
		return nil, nil
	}
	dir, err := home()
	if err != nil {
		dir = ""
	}
	return sandbox.ResolveGrant(dir, g.Read, g.Exec)
}
