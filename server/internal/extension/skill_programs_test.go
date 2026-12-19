package extension

import (
	"slices"
	"strings"
	"testing"
)

// A skill's programs (#16265): a name each, one package path per darwin-, linux- or windows-<arch>, at most two, not
// on a skill from the data directory; each platform gets only its own build, at bin/<name> (bin/<name>.exe on
// Windows), and a skill one of whose programs has no build for a platform does not go there.
func TestSkillPrograms(t *testing.T) {
	m, err := Parse([]byte(`{"manifest_version": 1, "id": "docs", "name": "Docs", "version": "1.0.0", "contributes": {
		"skills": [{"id": "docs", "dir": "skills/docs", "programs": {
			"docs": {"linux-amd64": "bin/docs-linux-amd64", "darwin-arm64": "bin/docs-darwin-arm64", "windows-amd64": "bin/docs-windows-amd64.exe"},
			"convert": {"linux-amd64": "bin/convert-linux-amd64", "windows-amd64": "bin/docs-windows-amd64.exe"}}},
			{"id": "plain", "dir": "skills/plain"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	docs, plain := m.Skills()[0], m.Skills()[1]
	if got, ok := docs.ProgramsFor("linux-amd64"); !ok || got["docs"] != "bin/docs-linux-amd64" || got["convert"] != "bin/convert-linux-amd64" {
		t.Fatal(got, ok)
	}
	if _, ok := docs.ProgramsFor("darwin-arm64"); ok {
		t.Fatal("convert has no darwin-arm64 build: the skill does not go there")
	}
	if got, ok := plain.ProgramsFor("linux-amd64"); !ok || len(got) != 0 {
		t.Fatal("a skill without programs goes everywhere", got, ok)
	}
	if got := docs.ProgramPaths(); !slices.Equal(got, []string{"bin/convert-linux-amd64", "bin/docs-darwin-arm64", "bin/docs-linux-amd64", "bin/docs-windows-amd64.exe"}) {
		t.Fatal("every platform's build, once each:", got)
	}
	for platform, want := range map[string]string{"linux-amd64": "bin/docs", "darwin-arm64": "bin/docs", "windows-amd64": "bin/docs.exe", "windows-arm64": "bin/docs.exe"} {
		if got := SkillProgramFile("docs", platform); got != want {
			t.Errorf("%s: %s, want %s", platform, got, want)
		}
	}

	bad := map[string]string{
		"on a skill from the data directory": `{"id": "x", "dir": "d", "source": "data", "programs": {"x": {"linux-amd64": "bin/x"}}}`,
		"three programs":                     `{"id": "x", "dir": "d", "programs": {"a": {"linux-amd64": "bin/a"}, "b": {"linux-amd64": "bin/b"}, "c": {"linux-amd64": "bin/c"}}}`,
		"one path for every platform":        `{"id": "x", "dir": "d", "programs": {"x": "bin/x"}}`,
		"no platform":                        `{"id": "x", "dir": "d", "programs": {"x": {}}}`,
		"none listed":                        `{"id": "x", "dir": "d", "programs": {}}`,
		"another system":                     `{"id": "x", "dir": "d", "programs": {"x": {"freebsd-amd64": "bin/x"}}}`,
		"not a platform":                     `{"id": "x", "dir": "d", "programs": {"x": {"linux": "bin/x"}}}`,
		"out of the package":                 `{"id": "x", "dir": "d", "programs": {"x": {"linux-amd64": "../x"}}}`,
		"an absolute path":                   `{"id": "x", "dir": "d", "programs": {"x": {"linux-amd64": "/usr/bin/x"}}}`,
		"the hub's own binary":               `{"id": "x", "dir": "d", "programs": {"x": {"linux-amd64": "personad"}}}`,
		"a name with a dot":                  `{"id": "x", "dir": "d", "programs": {"x.sh": {"linux-amd64": "bin/x"}}}`,
		"an upper-case name":                 `{"id": "x", "dir": "d", "programs": {"X": {"linux-amd64": "bin/x"}}}`,
		"a Windows device name":              `{"id": "x", "dir": "d", "programs": {"nul": {"windows-amd64": "bin/nul.exe"}}}`,
		"a Windows port name":                `{"id": "x", "dir": "d", "programs": {"com1": {"windows-amd64": "bin/c.exe"}}}`,
		"a name too long":                    `{"id": "x", "dir": "d", "programs": {"` + strings.Repeat("a", 33) + `": {"linux-amd64": "bin/x"}}}`,
	}
	for name, item := range bad {
		doc := `{"manifest_version": 1, "id": "kit", "name": "Kit", "version": "1.0.0", "contributes": {"skills": [` + item + `]}}`
		if _, err := Parse([]byte(doc)); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
	for _, ok := range []string{"com", "console", "lpt-tool", "nul2x"} {
		doc := `{"manifest_version": 1, "id": "kit", "name": "Kit", "version": "1.0.0", "contributes": {"skills": [{"id": "x", "dir": "d", "programs": {"` + ok + `": {"windows-arm64": "bin/x.exe"}}}]}}`
		if _, err := Parse([]byte(doc)); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
}
