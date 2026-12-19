package taskworkspace

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// Keep the built-in ports distinct from what the workspace actually consumes.
// In particular the owner's entire queue and the personal checklist are not
// dependencies of the board. Method values passed to jobs and routes count too.
func TestWorkspacePortContracts(t *testing.T) {
	api, module, info := workspaceTypes(t)
	for _, port := range []struct {
		name, selected, declaredOnly string
	}{
		{name: "workspaceTarget", selected: "CheckTarget"},
		{name: "workspaceErrorWriter", selected: "WriteError"},
		{
			name: "WorkspaceConfigPort",
			selected: `Manager Directions Direction CreateDirection RenameDirection EditDirectionNotes EndDirection
				Profile EditProfile AttentionPrefs SaveAttentionPrefs ProposeDirectionNotes ProposeProfile ProposeAttentionPrefs`,
			declaredOnly: "CheckTarget WriteError",
		},
		{
			name:         "WorkspaceOrchestrationPort",
			selected:     "Hierarchy SetParent SplitTask MergeTasks WriteConflicts MergeTrain",
			declaredOnly: "WriteError",
		},
		{
			name:         "WorkspaceGovernancePort",
			selected:     "DecisionGroups AnswerDecision Reorganize Retitle TaskTimeline ConfirmWrite",
			declaredOnly: "WriteError",
		},
		{
			name:         "OwnerUtterancePort",
			selected:     "RunOwnerUtteranceTriage TriageOwnerUtteranceWindow LatestOwnerUtteranceWindow CorrectOwnerUtterance OwnerWordsProgress",
			declaredOnly: "OwnerUtterances SortOwnerUtterance TriageOwnerUtterances TaskOwnerUtterances SeeOwnerWordsTask",
		},
		{
			name:         "OwnerWordsProgressPort",
			selected:     "Run Start Read Write Finish SortItems SortApply SortDone",
			declaredOnly: "Presence Apply",
		},
		{
			name: "TodoPort",
			selected: `InventoryLoaded WorkspaceBoard WorkspaceHistory WorkspaceConfig WorkspaceOrchestration
				WorkspaceGovernance TodoTitle`,
			declaredOnly: "Personal",
		},
	} {
		t.Run(port.name, func(t *testing.T) {
			pkg := api
			if port.name == "workspaceTarget" || port.name == "workspaceErrorWriter" {
				pkg = module
			}
			obj := pkg.Scope().Lookup(port.name)
			if obj == nil {
				t.Fatalf("missing %s", port.name)
			}
			iface, ok := obj.Type().Underlying().(*types.Interface)
			if !ok {
				t.Fatalf("%s must be an interface", port.name)
			}
			var declared []string
			for i := range iface.NumMethods() {
				declared = append(declared, iface.Method(i).Name())
			}
			used := map[string]bool{}
			for _, sel := range info.Selections {
				if types.Identical(sel.Recv(), obj.Type()) {
					used[sel.Obj().Name()] = true
				}
			}
			check := func(label string, got []string, expected string) {
				t.Helper()
				slices.Sort(got)
				want := strings.Fields(expected)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("%s methods = %v, want %v", label, got, want)
				}
			}
			check("declared", declared, port.selected+" "+port.declaredOnly)
			check("selected", slices.Collect(maps.Keys(used)), port.selected)
		})
	}
}

// Type-check just the module's production files against the build's export
// data. Matching a selector by spelling would confuse unrelated Read or Run calls.
func workspaceTypes(t *testing.T) (*types.Package, *types.Package, types.Info) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-export", "-json=ImportPath,Export,GoFiles,DepOnly", ".")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("list workspace dependencies: %v", err)
	}
	exports := map[string]string{}
	var modulePath string
	var sources []string
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var pkg struct {
			ImportPath, Export string
			GoFiles            []string
			DepOnly            bool
		}
		if err := dec.Decode(&pkg); err != nil {
			t.Fatal(err)
		}
		exports[pkg.ImportPath] = pkg.Export
		if !pkg.DepOnly {
			modulePath, sources = pkg.ImportPath, pkg.GoFiles
		}
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, path := range sources {
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	cfg := types.Config{Importer: importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(exports[path])
	})}
	info := types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}}
	module, err := cfg.Check(modulePath, fset, files, &info)
	if err != nil {
		t.Fatal(err)
	}
	api, err := cfg.Importer.Import("github.com/nwverse/persona/server/internal/modapi")
	if err != nil {
		t.Fatal(err)
	}
	return api, module, info
}
