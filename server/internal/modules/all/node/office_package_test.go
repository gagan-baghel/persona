package node_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
)

var officeBuildFlags = []string{"build", "-mod=readonly"}

func buildOfficeSkill(t *testing.T) string {
	t.Helper()
	source := t.TempDir()
	if err := os.CopyFS(source, os.DirFS("../../../../extensions/office")); err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{
		"standalone.mod": "go.mod", "standalone.sum": "go.sum", "manifest.json": extension.ManifestFile,
	} {
		if err := os.Rename(filepath.Join(source, from), filepath.Join(source, to)); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(source, extension.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := extension.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	skills := manifest.Skills()
	if manifest.ID != "office" || manifest.Runtime != nil || manifest.Node != nil || len(manifest.Contributes) != 1 ||
		len(skills) != 1 || skills[0].ID != "persona-office" || !skills[0].Agents || skills[0].FromData() ||
		skills[0].Dir != "skills/persona-office" || len(skills[0].Programs) != 1 || len(skills[0].Programs["office"].ByPlatform) != 6 {
		t.Fatalf("expected one local Office skill with one program for six platforms, got %s", raw)
	}
	if _, err := os.Stat(filepath.Join(source, skills[0].Dir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	programs, ok := skills[0].ProgramsFor(extension.Platform())
	if !ok || programs["office"] == "" {
		t.Fatalf("no Office command for %s", extension.Platform())
	}
	binary := filepath.Join(source, programs["office"])
	build := exec.CommandContext(t.Context(), "go", append(officeBuildFlags, "-o", binary, "./cmd/office")...)
	build.Dir = source
	build.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("standalone Office build: %v: %s", err, output)
	}
	return binary
}
