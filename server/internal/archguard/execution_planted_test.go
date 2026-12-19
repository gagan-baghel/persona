package archguard

import (
	"go/parser"
	"go/token"
	"slices"
	"testing"
)

func TestPlantedExecutionImports(t *testing.T) {
	files := []goFile{
		{pkg: "internal/agentexec/pi", imports: []string{modulePath + "internal/node"}},
		{pkg: "internal/sessionexec", imports: []string{modulePath + "internal/bridge"}},
		{pkg: "internal/bridge", name: "bridge_windows.go", imports: []string{modulePath + "internal/nodecmd/localrpc"}},
		{pkg: "internal/hooks", test: true, imports: []string{modulePath + "internal/node/nodekit"}},
		{pkg: "internal/hooks/hookwire", imports: []string{modulePath + "internal/node"}},
		{pkg: "internal/execpolicy", imports: []string{modulePath + "internal/node", modulePath + "internal/assistant/jobs"}},
		{pkg: "internal/agentexec", imports: []string{modulePath + "internal/nodeproto", modulePath + "internal/sessionhost"}},
		{pkg: "internal/sessionhost", test: true, imports: []string{modulePath + "internal/node"}},
		{pkg: "internal/nodecmd", imports: []string{modulePath + "internal/agentexec", modulePath + "internal/node"}},
	}
	want := []string{
		"internal/agentexec/pi -> internal/node",
		"internal/sessionexec -> internal/bridge -> internal/nodecmd/localrpc",
		"internal/hooks -> internal/node/nodekit",
		"internal/hooks/hookwire -> internal/node",
		"internal/execpolicy -> internal/node",
		"internal/execpolicy -> internal/assistant/jobs",
	}
	if got := executionImportProblems(files); !slices.Equal(got, want) {
		t.Fatalf("forbidden paths = %v, want %v", got, want)
	}
}

func TestPlantedExecutionPayloads(t *testing.T) {
	const src = `package adapter
type payload = map[string](any)
type sender interface { Send([]map[string]interface{}) }
type envelope struct { Body map[string]any }
func typed() map[string]string { return map[string]string{} }
func send() { _ = map[string]any{} }
`
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, "adapter.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var lines []int
	for _, pos := range executionUntypedMaps(file) {
		lines = append(lines, set.Position(pos).Line)
	}
	if !slices.Equal(lines, []int{2, 3, 4, 6}) {
		t.Fatalf("untyped payloads on lines %v, want [2 3 4 6]", lines)
	}
}
