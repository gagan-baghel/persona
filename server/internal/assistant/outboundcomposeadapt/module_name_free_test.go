package outboundcomposeadapt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Finding #8 (P2): Core adapter production code must not hardcode optional
// extension module ids. The module->purpose mapping belongs to the composition
// root (server/internal/modules/all). This scan fails if either legacy module
// literal returns in any non-test Go source of this package, comments included.
func TestAdaptProductionCodeHasNoHardcodedExtensionModuleNames(t *testing.T) {
	for _, literal := range []string{"outbound-style", "proposal-brief"} {
		var offenders []string
		entries, err := os.ReadDir(".")
		if err != nil {
			t.Fatalf("read package dir: %v", err)
		}
		for _, ent := range entries {
			name := ent.Name()
			if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(".", name))
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			if strings.Contains(string(data), literal) {
				offenders = append(offenders, name)
			}
		}
		if len(offenders) > 0 {
			t.Fatalf("production files %v still hardcode extension module literal %q; "+
				"register the domain target via RegisterModeBridgeTarget in the composition root",
				offenders, literal)
		}
	}
}
