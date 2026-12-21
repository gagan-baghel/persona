package archguard

import (
	"bytes"
	"encoding/json"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The guards of Persona Core and its feature modules (docs/architecture/core-and-modules.md "Guards"). They read the
// import lines of every .go file, whatever its build constraint or GOOS: a file only a persona_core_only build, or
// only Windows, compiles is checked as well as any other.

const (
	repoRoot   = "github.com/nwverse/persona"
	repoPath   = repoRoot + "/"
	modulesDir = "internal/modules"
	modulesAll = "internal/modules/all"
	// modulesNode is the node's composition root: the modules that also run on the user's computers.
	modulesNode      = "internal/modules/all/node"
	taskWorkspaceDir = modulesDir + "/task-workspace"
	modulesDoc       = `see docs/architecture/core-and-modules.md "Guards"`
)

// goFile is one .go file's package (its directory under the server module), whether it is a test, and its imports.
type goFile struct {
	pkg, name       string
	test            bool
	imports         []string
	mentionsBuiltin bool // A registry method can be called without importing its package.
}

// serverGoFiles are the server module's files as scanGoFiles reads them. Several guards read the whole module, which does
// not change while they run, so it is read once per test binary and every guard gets that one list (none changes it).
func serverGoFiles(t *testing.T) []goFile {
	t.Helper()
	files, err := serverGoFilesOnce()
	if err != nil {
		t.Fatal(err)
	}
	return files
}

var serverGoFilesOnce = sync.OnceValues(func() ([]goFile, error) { return readGoFiles(filepath.Join("..", "..")) })

// scanGoFiles reads the imports of every .go file under root (the server module's root), testdata, vendor and hidden
// directories left out except under extensions, where even explicitly imported packages must be portable.
func scanGoFiles(t *testing.T, root string) []goFile {
	t.Helper()
	files, err := readGoFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func readGoFiles(root string) ([]goFile, error) {
	var out []goFile
	fset := token.NewFileSet()
	extensions := filepath.Join(root, "extensions") + string(filepath.Separator)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && !strings.HasPrefix(path, extensions) && (name == "testdata" || name == "vendor" ||
				name == "node_modules" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(fset, path, src, parser.ImportsOnly)
		if err != nil {
			return err
		}
		dir, _ := filepath.Rel(root, filepath.Dir(path))
		g := goFile{pkg: filepath.ToSlash(dir), name: name, test: strings.HasSuffix(name, "_test.go")}
		g.mentionsBuiltin = bytes.Contains(src, []byte("Builtin"))
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			g.imports = append(g.imports, p)
		}
		out = append(out, g)
		return nil
	})
	return out, err
}

// goRootContext is go/build's default context with GOROOT filled in. A test binary can run without knowing its
// GOROOT (build.Default.GOROOT and runtime.GOROOT are empty), and go/build then finds no standard package at all, so
// every standard import read as a violation (#30485); `go env GOROOT` names the toolchain running the tests.
var goRootContext = sync.OnceValue(func() build.Context {
	ctxt := build.Default
	if ctxt.GOROOT == "" {
		if out, err := exec.Command("go", "env", "GOROOT").Output(); err == nil {
			ctxt.GOROOT = strings.TrimSpace(string(out))
		}
	}
	return ctxt
})

func standardExtensionImportProblems(files []goFile) []string {
	var problems []string
	ctxt := goRootContext()
	for _, file := range files {
		if !under(file.pkg, "extensions") {
			continue
		}
		_, relative, _ := strings.Cut(file.pkg, "/")
		id, _, _ := strings.Cut(relative, "/")
		for _, dep := range file.imports {
			if under(dep, repoPath+"sdk/go") || id != "" && under(dep, modulePath+"extensions/"+id) {
				continue
			}
			if !under(dep, repoRoot) {
				domain, _, _ := strings.Cut(dep, "/")
				if strings.Contains(domain, ".") && !build.IsLocalImport(dep) {
					continue
				}
				if pkg, err := ctxt.Import(dep, "", build.FindOnly|build.IgnoreVendor); err == nil && pkg.Goroot {
					continue
				}
			}
			problems = append(problems, "server/"+file.pkg+"/"+file.name+" imports "+dep+
				": standard extensions may import only their own packages, sdk/go, the standard library and third-party packages")
		}
	}
	return problems
}

func TestStandardExtensionImports(t *testing.T) {
	for _, problem := range standardExtensionImportProblems(serverGoFiles(t)) {
		t.Error(problem)
	}
}

// A successful build can still pull an omitted module in through an indirect host import.
func TestTrimmedCommandsExcludeOptionalPackages(t *testing.T) {
	github := []string{"extensions/github", "internal/modules/github", "internal/extmgr/githubport"}
	lark := []string{"extensions/lark", "internal/modules/lark"}
	engines := []string{"extensions/engines-extra", "internal/modules/engines-extra"}
	mail := []string{"extensions/mail"}
	imessage := []string{"extensions/imessage"}
	history := []string{"extensions/knowledge-history", "internal/knowledgeuihost/historyadapt"}
	computeruse := []string{"internal/modules/computer-use/nodebrowser"}
	for tag, excluded := range map[string][]string{
		"persona_without_github":            github,
		"persona_without_engines_extra":     engines,
		"persona_without_lark":              lark,
		"persona_without_mail":              mail,
		"persona_without_imessage":          imessage,
		"persona_without_knowledge_history": history,
		"persona_without_knowledge_ui":      history,
		"persona_without_computer_use":      computeruse,
		"persona_core_only":                 slices.Concat(engines, github, lark, mail, imessage, history, computeruse),
	} {
		t.Run(tag, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "-tags", tag, "./cmd/...")
			cmd.Dir = filepath.Join("..", "..")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go list with %s: %v\n%s", tag, err, out)
			}
			for _, dep := range strings.Fields(string(out)) {
				for _, pkg := range excluded {
					if under(dep, modulePath+pkg) {
						t.Errorf("%s includes %s: keep imports of %s behind its build tag", tag, dep, pkg)
					}
				}
			}
		})
	}
}

// A nested Go module is outside the server's ./... pattern. Check its full
// test dependency graph offline as well as the direct imports in every build.
func TestStandardExtensionsArePortable(t *testing.T) {
	mods, err := filepath.Glob(filepath.Join("..", "..", "extensions", "*", "go.mod"))
	if err != nil || len(mods) == 0 {
		t.Fatalf("find standalone standard extensions: %v, %v", mods, err)
	}
	for _, mod := range mods {
		dir := filepath.Dir(mod)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			run := func(args ...string) string {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), "go", args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
				}
				return string(out)
			}
			deps := run("list", "-mod=readonly", "-deps", "-test", "./...")
			if strings.Contains(deps, modulePath+"internal/") {
				t.Fatal("standalone extension depends on a private server package")
			}
			run("test", "-mod=readonly", "-count=1", "./...")
		})
	}
}

// coreModuleImports are the core's imports of a module, as "<package> <module package>" (a test file's as
// "<package> (test) <module package>"), and the roots that import internal/modules/all. A root's code may import
// internal/modules/all; so may any core package's tests, to run as the manager does, and a module's stand-in
// (internal/modules/<id>/<id>test, standIn), to play the outside service the module's program talks to; nothing else
// outside internal/modules imports a module.
func coreModuleImports(files []goFile, roots []string) (violations []string, rootsUsed map[string]bool) {
	rootsUsed = map[string]bool{}
	for _, f := range files {
		if under(f.pkg, modulesDir) {
			continue
		}
		for _, imp := range f.imports {
			rel, ok := strings.CutPrefix(imp, modulePath)
			if !ok || !under(rel, modulesDir) {
				continue
			}
			switch {
			case (rel == modulesAll || rel == modulesNode) && f.test:
			case f.test && standIn(rel): // a fake of the outside service a module talks to (standInProblems)
			case (rel == modulesAll || rel == modulesNode) && slices.Contains(roots, f.pkg):
				rootsUsed[f.pkg] = true
			case f.test:
				violations = append(violations, f.pkg+" (test) "+rel)
			default:
				violations = append(violations, f.pkg+" "+rel)
			}
		}
	}
	slices.Sort(violations)
	return slices.Compact(violations), rootsUsed
}

// No package of the core imports a module: only the modules themselves and the composition roots (testdata/
// module_roots.txt) import internal/modules/…, and a root imports only internal/modules/all. The core reaches a
// module through the kernel (internal/assistant/kernel), so a module can be left out (build tags) or switched off.
func TestCoreImportsNoModule(t *testing.T) {
	roots := readList(t, "module_roots.txt")
	baseline := readList(t, "module_imports_baseline.txt")
	violations, used := coreModuleImports(serverGoFiles(t), roots)
	for _, v := range violations {
		if !slices.Contains(baseline, v) {
			t.Errorf("%s: the core never imports a module; ask the kernel (internal/assistant/kernel) for what the module "+
				"added through modapi, or, for a binary's composition root, import %s (the node: %s) and list the package in "+
				"testdata/module_roots.txt; %s", v, modulesAll, modulesNode, modulesDoc)
		}
	}
	for _, b := range baseline {
		if !slices.Contains(violations, b) {
			t.Errorf("testdata/module_imports_baseline.txt lists %q, which no longer happens: delete the line", b)
		}
	}
	for _, r := range roots {
		if !used[r] {
			t.Errorf("testdata/module_roots.txt lists %s, which imports neither %s nor %s: delete the line", r, modulesAll, modulesNode)
		}
	}
}

// moduleManifest is what the guard reads of a module's module.json (schema/module.schema.json).
type moduleManifest struct {
	ID    string   `json:"id"`
	Needs []string `json:"needs"`
}

// moduleImportProblems checks the modules under root/internal/modules: each directory but all has a module.json whose
// id is its name, and every file in it (tests and every build constraint included) imports only the standard library,
// third-party packages, internal/modapi and the other contract packages, the leaf libraries (testdata/libraries.txt),
// its own packages (including its standard extension), and the modules its manifest needs. A module it only wants
// may be left out of the build (persona_without_<id>), so it is reached through the kernel, never imported.
// The known exceptions in testdata/module_services.txt are "<module id> <core package>" for any file of the module
// and "<module id> (test) <core package>" for its tests only. The used map records which were needed.
// Task Workspace uses only modapi from Persona and shares no imports with other modules.
func moduleImportProblems(t *testing.T, root string, files []goFile, contracts, libraries, services []string) (problems []string, checked int, used map[string]bool) {
	used = map[string]bool{}
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, modulesDir))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "all" {
			continue
		}
		id := e.Name()
		raw, err := os.ReadFile(filepath.Join(root, modulesDir, id, "module.json"))
		if err != nil {
			problems = append(problems, "internal/modules/"+id+" has no module.json: every module declares itself (schema/module.schema.json)")
			continue
		}
		var m moduleManifest
		if err := json.Unmarshal(raw, &m); err != nil || m.ID != id {
			problems = append(problems, "internal/modules/"+id+"/module.json: id "+strconv.Quote(m.ID)+", want the directory's name")
			continue
		}
		own := modulesDir + "/" + id
		allowed := []string{own}
		for _, need := range m.Needs {
			allowed = append(allowed, modulesDir+"/"+need)
		}
		for _, f := range files {
			if !under(f.pkg, own) {
				continue
			}
			for _, imp := range f.imports {
				rel, inServer := strings.CutPrefix(imp, modulePath)
				switch {
				case own == taskWorkspaceDir && strings.HasPrefix(imp, repoPath) && rel != "internal/modapi" && !under(rel, own):
					problems = append(problems, f.pkg+"/"+f.name+" imports "+rel+": task-workspace reaches Persona only through internal/modapi")
				case own != taskWorkspaceDir && under(rel, taskWorkspaceDir):
					problems = append(problems, f.pkg+"/"+f.name+" imports "+rel+": modules must not import task-workspace")
				case inServer && under(rel, "extensions"):
					if !under(rel, "extensions/"+id) {
						problems = append(problems, f.pkg+"/"+f.name+" imports "+rel+": a module may reuse only its own standard extension")
					}
				case !inServer && !strings.Contains(strings.SplitN(imp, "/", 2)[0], "."): // the standard library
				case !inServer && (slices.Contains(contracts, imp) || slices.Contains(libraries, imp)):
				case !inServer && !strings.HasPrefix(imp, repoPath): // a third-party package: not Persona's core
				case !inServer:
					problems = append(problems, "module "+id+" ("+f.pkg+"/"+f.name+") imports "+imp+": of Persona's own packages "+
						"outside the server a module uses only the listed contracts and libraries")
				case slices.Contains(contracts, rel), slices.Contains(libraries, rel),
					slices.ContainsFunc(allowed, func(a string) bool { return under(rel, a) }):
				case f.test && slices.Contains(services, id+" (test) "+rel):
					used[id+" (test) "+rel] = true
				case slices.Contains(services, id+" "+rel):
					used[id+" "+rel] = true
				default:
					problems = append(problems, "module "+id+" ("+f.pkg+"/"+f.name+") imports "+rel+": a module reaches the core only "+
						"through internal/modapi (add what it needs to modapi.Host) and imports another module only when its "+
						"module.json needs it (a module it wants is reached through the kernel)")
				}
			}
		}
		checked++
	}
	return problems, checked, used
}

// A module uses only the module API (moduleImportProblems). The known exceptions (testdata/module_services.txt) only
// shrink: a line no import needs fails.
func TestModulesUseOnlyTheSPI(t *testing.T) {
	root := filepath.Join("..", "..")
	services := readList(t, "module_services.txt")
	problems, checked, used := moduleImportProblems(t, root, serverGoFiles(t), readList(t, "contracts.txt"), readList(t, "libraries.txt"), services)
	for _, p := range problems {
		t.Errorf("%s; %s", p, modulesDoc)
	}
	for _, s := range services {
		if !used[s] {
			t.Errorf("testdata/module_services.txt lists %q, which no module file needs: delete the line", s)
		}
	}
	if checked == 0 {
		t.Error("no module under internal/modules: the guard checks nothing")
	}
}

// The guards see files no default build compiles: a core file only persona_core_only builds that imports a module,
// a Windows-only module file that imports the core, and a module that imports one it only wants are each caught. A
// core test may use a module's stand-in but not the module, and a stand-in that imports its module is caught.
func TestModuleGuardsSeeEveryBuild(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	imp := func(p string) string { return strconv.Quote(modulePath + p) }
	t.Run("standard extensions use only portable imports", func(t *testing.T) {
		write("extensions/sample/nested/main_windows.go", `package nested
import (
_ "net/http"
_ "github.com/yuin/goldmark/ast"
_ "github.com/nwverse/persona-extensions/example"
_ "github.com/nwverse/persona/sdk/go"
_ "github.com/nwverse/persona/sdk/go/wire"
_ "github.com/nwverse/persona/server/extensions/sample"
_ "github.com/nwverse/persona/server/extensions/sample/other"
)`)
		write("extensions_other/main.go", "package other\nimport _ "+imp("internal/hub"))
		if problems := standardExtensionImportProblems(scanGoFiles(t, root)); len(problems) != 0 {
			t.Fatalf("portable imports rejected: %q", problems)
		}
		badImports := []struct{ file, dep string }{
			{"main_test.go", modulePath + "internal/hub"},
			{"sibling.go", modulePath + "extensions/other"},
			{"nested/hidden_windows.go", modulePath + "extensions/sibling/sub"},
			{"other.go", modulePath + "extensions/sample-extra"},
			{"testdata/sample.go", repoPath + "sdk/goextra"},
			{".hidden/private.go", repoPath + "other"},
			{"root.go", repoRoot},
			{"vendor/local.go", "local/private"},
		}
		for _, bad := range badImports {
			write("extensions/sample/"+bad.file, "package sample\nimport _ "+strconv.Quote(bad.dep))
		}
		problems := standardExtensionImportProblems(scanGoFiles(t, root))
		for _, bad := range badImports {
			path := "extensions/sample/" + bad.file
			if !slices.ContainsFunc(problems, func(problem string) bool {
				return strings.HasPrefix(problem, "server/"+path+" imports "+bad.dep+":")
			}) {
				t.Errorf("missed %s importing %s: %q", path, bad.dep, problems)
			}
		}
	})
	write("internal/assistant/core_only.go", "//go:build persona_core_only\n\npackage assistant\n\nimport _ "+imp("internal/modules/briefing")+"\n")
	write("internal/assistant/task/events/import_windows.go", "package events\n\nimport _ "+imp("internal/modules/all")+"\n")
	write("internal/assistant/x_test.go", "package assistant\n\nimport _ "+imp("internal/modules/all")+"\n")
	write("internal/manager/modules.go", "package manager\n\nimport _ "+imp("internal/modules/all")+"\n")
	write("internal/nodecmd/modules.go", "package nodecmd\n\nimport _ "+imp("internal/modules/all/node")+"\n")
	write("internal/node/modules.go", "package node\n\nimport _ "+imp("internal/modules/all/node")+"\n")
	write("internal/extmgr/v_test.go", "package extmgr\n\nimport _ "+imp("internal/modules/voice/voicetest")+"\n")
	write("internal/extmgr/w_test.go", "package extmgr\n\nimport _ "+imp("internal/modules/voice")+"\n")
	write("internal/modules/voice/voicetest/fake.go", "package voicetest\n\nimport _ "+imp("internal/modules/voice")+"\n")
	write("internal/modules/briefing/module.json", `{"id":"briefing","api":1,"origin":"builtin","wants":["voice"]}`)
	write("internal/modules/briefing/b_windows.go", "package briefing\n\nimport _ "+imp("internal/assistant")+"\n")
	write("internal/modules/briefing/b.go", "package briefing\n\nimport (\n\t_ \"encoding/json\"\n\t_ "+imp("internal/modapi")+
		"\n\t_ "+imp("internal/modules/voice")+"\n)\n")
	write("internal/modules/voice/module.json", `{"id":"voice","api":1,"origin":"builtin"}`)
	write("internal/modules/voice/v.go", "//go:build !persona_without_voice\n\npackage voice\n")
	files := scanGoFiles(t, root)

	violations, used := coreModuleImports(files, []string{"internal/manager", "internal/nodecmd"})
	if want := []string{"internal/assistant internal/modules/briefing", "internal/assistant/task/events internal/modules/all",
		"internal/extmgr (test) internal/modules/voice",
		"internal/node internal/modules/all/node"}; !slices.Equal(violations, want) || !used["internal/manager"] || !used["internal/nodecmd"] {
		t.Fatalf("core imports %v (roots %v), want %v", violations, used, want)
	}
	problems, checked, _ := moduleImportProblems(t, root, files, []string{"internal/modapi"}, nil, nil)
	if checked != 2 || len(problems) != 2 || !strings.Contains(problems[0]+problems[1], "imports internal/assistant") ||
		!strings.Contains(problems[0]+problems[1], "imports internal/modules/voice") {
		t.Fatalf("checked %d modules, problems %q", checked, problems)
	}
	// A known exception for a module's tests does not cover its other files; one for any file does.
	if p, _, used := moduleImportProblems(t, root, files, []string{"internal/modapi"}, nil, []string{"briefing (test) internal/assistant"}); len(p) != 2 || len(used) != 0 {
		t.Fatalf("a tests-only exception: problems %q, used %v", p, used)
	}
	if p, _, used := moduleImportProblems(t, root, files, []string{"internal/modapi"}, nil, []string{"briefing internal/assistant"}); len(p) != 1 || !used["briefing internal/assistant"] {
		t.Fatalf("an exception for any file: problems %q, used %v", p, used)
	}
	if p := standInProblems(files, []string{"internal/modapi"}, nil); len(p) != 1 || !strings.Contains(p[0], "voicetest") {
		t.Fatalf("stand-in problems %q", p)
	}

	t.Run("a module can use only its own standard extension", func(t *testing.T) {
		for _, tc := range []struct {
			dep     string
			allowed bool
		}{
			{"extensions/briefing/reader", true},
			{"extensions/briefing-extra/reader", false},
			{"extensions/voice/reader", false},
			{"extensions/voice/internal/wire", false},
		} {
			file := goFile{pkg: "internal/modules/briefing", name: "read.go", imports: []string{modulePath + tc.dep}}
			problems, _, _ := moduleImportProblems(t, root, []goFile{file}, []string{"extensions/voice/internal/wire"}, nil, nil)
			if (len(problems) == 0) != tc.allowed {
				t.Errorf("briefing importing %s, allowed=%t, problems=%q", tc.dep, tc.allowed, problems)
			}
		}
	})

	t.Run("task workspace stays independent", func(t *testing.T) {
		write("internal/modules/personal-todos/module.json", `{"id":"personal-todos","needs":["task-workspace"]}`)
		write("internal/modules/personal-todos/port.go", "package personaltodos\nimport _ "+imp("internal/modules/task-workspace"))
		write("internal/modules/task-workspace/module.json", `{"id":"task-workspace","needs":["personal-todos"]}`)
		write("internal/modules/task-workspace/port_windows.go", "package taskworkspace\nimport (\n\t_ "+imp("internal/modapi")+
			"\n\t_ "+imp("internal/assistantwire")+"\n\t_ "+imp("internal/modules/personal-todos")+"\n)\n")
		write("internal/modules/task-workspace/port_test.go", "package taskworkspace\nimport _ "+imp("internal/assistant"))
		problems, _, _ := moduleImportProblems(t, root, scanGoFiles(t, root), []string{"internal/modapi", "internal/assistantwire"}, nil,
			[]string{"briefing internal/assistant", "task-workspace (test) internal/assistant"})
		// The briefing fixture still has its original violation. The other four imports must fail even though the
		// general guard allows listed contracts, existing service exceptions and manifest needs.
		if len(problems) != 5 {
			t.Fatalf("workspace import problems = %q, want four in addition to the briefing violation", problems)
		}
	})
}

// standIn says whether rel (a path under the server module) is a module's stand-in: internal/modules/<id>/<id>test, a
// fake of the outside service the module's program talks to (the Volcengine service, a realtime voice upstream).
func standIn(rel string) bool {
	rest, ok := strings.CutPrefix(rel, modulesDir+"/")
	id, sub, nested := strings.Cut(rest, "/")
	return ok && nested && id != "all" && sub == id+"test"
}

// standInProblems checks that a stand-in holds none of its module's code: it imports only the standard library,
// third-party packages, the contracts and the leaf libraries. That is what lets a core package's tests use it (the
// extension host's tests run a module's program against it) without reaching into the module.
func standInProblems(files []goFile, contracts, libraries []string) (problems []string) {
	for _, f := range files {
		if !standIn(f.pkg) || f.test {
			continue
		}
		for _, imp := range f.imports {
			rel, inServer := strings.CutPrefix(imp, modulePath)
			switch {
			case !inServer && !strings.HasPrefix(imp, repoPath):
			case !inServer && (slices.Contains(contracts, imp) || slices.Contains(libraries, imp)):
			case inServer && (slices.Contains(contracts, rel) || slices.Contains(libraries, rel)):
			default:
				problems = append(problems, "stand-in "+f.pkg+" ("+f.name+") imports "+imp+": a stand-in fakes the outside "+
					"service and holds none of the module's code, so core tests may use it")
			}
		}
	}
	return problems
}

// A module's stand-in holds none of its code (standInProblems).
func TestStandInsHoldNoModuleCode(t *testing.T) {
	for _, p := range standInProblems(serverGoFiles(t), readList(t, "contracts.txt"), readList(t, "libraries.txt")) {
		t.Errorf("%s; %s", p, modulesDoc)
	}
}

// Every leaf library (testdata/libraries.txt), the packages of the core a module may use, depends only on the standard
// library, third-party packages, the contracts and the other libraries: no manager, no hub, no node, no module, no
// store. A module that uses one so reaches no business logic of the core and nothing stateful of it.
func TestLibrariesAreLeaves(t *testing.T) {
	contracts, libraries := readList(t, "contracts.txt"), readList(t, "libraries.txt")
	for _, l := range libraries {
		if slices.Contains(contracts, l) {
			t.Errorf("testdata/libraries.txt lists %s, which is a contract: delete the line", l)
		}
		for _, dep := range goList(t, "{{if not .Standard}}{{.ImportPath}}{{end}}", true, l) {
			rel, inServer := strings.CutPrefix(dep, modulePath)
			switch {
			case dep == importPath(l):
			case !inServer && !strings.HasPrefix(dep, repoPath):
			case !inServer && (slices.Contains(contracts, dep) || slices.Contains(libraries, dep)):
			case inServer && (slices.Contains(contracts, rel) || slices.Contains(libraries, rel)):
			default:
				t.Errorf("library %s depends on %s, which is neither a contract nor a listed library: a module may import "+
					"%s, so it must stay a leaf; move what it needs into a library or a contract, or take %s off the "+
					"list; %s", l, dep, l, l, modulesDoc)
			}
		}
	}
}
