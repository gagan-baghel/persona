package uiplacements_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestLayoutPackagesHaveNoLegacyDependencies(t *testing.T) {
	output, err := exec.Command("go", "list", "-deps", "./...").CombinedOutput()
	if err != nil {
		t.Fatalf("read placement package dependencies: %v\n%s", err, output)
	}
	for _, dependency := range strings.Fields(string(output)) {
		for _, part := range strings.Split(dependency, "/") {
			if part == "navprefs" || part == "modapi" || strings.Contains(part, "compat") {
				t.Errorf("UI placements depends on %s", dependency)
			}
		}
	}
}
