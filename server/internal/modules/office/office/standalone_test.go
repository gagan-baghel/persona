package office_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestOfficeCommandIsStandalone(t *testing.T) {
	deps, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "../../../../extensions/office/cmd/office").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v: %s", err, deps)
	}
	for _, dep := range strings.Fields(string(deps)) {
		if strings.HasPrefix(dep, "github.com/nwverse/persona/server/internal/") {
			t.Errorf("standalone Office command depends on %s", dep)
		}
	}
}
