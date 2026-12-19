package archguard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
)

// The type-aware domain rules (docs/server/architecture.md "Domain model", "The rules and their checks"): what the
// syntax-only rules of domainrules cannot see, because it takes a value's type to see it. TestDomainTyped runs them
// over the cores that predate no rule (every core but the legacy ones the baseline holds), every application seam,
// every package that reaches one through its production imports, directly or through others (an adapter hands a core's
// value to code that never imports the core), and every non-adapter/non-testkit/non-core package whose production
// source (or a package it reaches) declares a strict core's *Visitor method name (so a helper that reaches no core and
// converts a visitor at run time inside generic code cannot slip past typed-visitor-impl), type-checked from source
// against the gc export data of what they import (go list -export -deps; go/types and go/importer, the standard library
// only).

// typedRule is what a typed finding says besides what was found, as domainrules' rules do.
type typedRule struct{ why, fix, good string }

var typedRules = map[string]typedRule{
	"typed-visitor-impl": {
		"a visitor is how a core's data leaves it, and only an adapter turns that data into anything else",
		"move the type into the core's adapter and call behaviour from the application",
		"server/internal/assistant/fleetcount/fleetcountadapt/render.go",
	},
	"typed-discard": {
		"an outcome or a failure dropped is a failure nobody handles",
		"unpack it (outcome.Unpack) and act on the failure, or log it through the adapter's Log",
		"server/internal/assistant/fleetlive/fleet_live.go (fill)",
	},
	"typed-codec": {
		"fmt, log, slog, json, templates, and custom loggers or any-typed sinks read a value's unexported fields through reflection, a getter by another name",
		"hand the value to its adapter, which writes its wire form or its Log line",
		"server/internal/agentref/agentrefadapt/agentrefadapt.go (Log)",
	},
	"typed-map-range": {
		"a map's order changes from run to run, so a core that ranges over one is not a function of its arguments",
		"range over slices.Sorted(maps.Keys(m)), or keep the entries in a slice",
		"server/internal/assistant/fleetcount/tally.go",
	},
	"typed-fail-compare": {
		"a failure's code cannot be compared, so == between Fail values panics at run time",
		"visit the failure (fail.FailVisitor), or compare it with nil only",
		"server/internal/domainkit/domaintest/domaintest.go (Describe)",
	},
	"typed-seam-contract": {
		"a generic seam lets any type cross the boundary that seam-any keeps typed, and bus methods encode and decode their type arguments on the wire",
		"declare the request and reply as exported named types in a contract package listed in contracts.txt",
		"server/internal/assistant/inbox_module.go (Register)",
	},
}

func typedMessage(id, what string) string {
	r := typedRules[id]
	return "RULE " + id + " " + what + ". WHY " + r.why + ". FIX " + r.fix + ". GOOD " + r.good +
		`. see docs/server/architecture.md "Domain model"`
}

const domainKit = serverModule + "/internal/domainkit"

// typedUnit is one package to check: its import path, layer and files (the ones the build takes).
type typedUnit struct {
	path, layer string
	files       []string
}

// typedFinding is one breach: its rule and position (for the planted cases) and its message.
type typedFinding struct {
	rule string
	pos  token.Position
	msg  string
}

func contractSet(module string, entries []string) map[string]bool {
	out := make(map[string]bool, len(entries))
	for _, c := range entries {
		if strings.Contains(strings.Split(c, "/")[0], ".") {
			out[c] = true
		} else {
			out[module+"/"+c] = true
		}
	}
	return out
}

func TestDomainTyped(t *testing.T) {
	start := time.Now()
	lists, err := domainrules.ReadLists("testdata")
	if err != nil {
		t.Fatal(err)
	}
	contracts := contractSet(serverModule, lists.Contracts)
	pkgs, err := domainrules.Load(serverDir, serverModule)
	if err != nil {
		t.Fatal(err)
	}
	strict := map[string]bool{} // import paths of the cores the rules hold in full
	seams := map[string]bool{}  // import paths of the application seams
	for _, p := range pkgs {
		switch p.Layer {
		case "core", "core shared":
			if !domainrules.LegacyCore(p.Rel) {
				strict[p.Path] = true
			}
		case "application seam":
			seams[p.Path] = true
		}
	}
	layers := map[string]string{}
	byPath := map[string]*domainrules.Pkg{}
	for _, p := range pkgs {
		layers[p.Path] = p.Layer
		byPath[p.Path] = p
	}
	reach := reachesRoots(byPath, strict, seams)
	var targets []string
	inTargets := map[string]bool{}
	for _, p := range pkgs {
		if (strict[p.Path] || seams[p.Path] || reach(p.Path)) && p.Name != "" {
			targets = append(targets, p.Path)
			inTargets[p.Path] = true
		}
	}
	listed, err := goListExport(serverDir, targets)
	if err != nil {
		t.Fatal(err)
	}
	visitorMethods, err := strictVisitorMethodNames(strict, listed)
	if err != nil {
		t.Fatal(err)
	}
	extraTargets, err := visitorCandidatePaths(pkgs, byPath, inTargets, visitorMethods, func(rel string) ([]byte, error) {
		return os.ReadFile(filepath.Join(serverDir, filepath.FromSlash(rel)))
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(extraTargets) > 0 {
		extraListed, err := goListExport(serverDir, extraTargets)
		if err != nil {
			t.Fatal(err)
		}
		maps.Copy(listed, extraListed)
		targets = append(targets, extraTargets...)
	}
	var units []typedUnit
	for _, path := range targets {
		l := listed[path]
		var files []string
		for _, f := range l.GoFiles {
			files = append(files, filepath.Join(l.Dir, f))
		}
		units = append(units, typedUnit{path: path, layer: layers[path], files: files})
	}
	findings, checked, err := typedCheck(units, strict, layers, contracts, listed)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("domain typed: %d packages (%d strict cores, %d seams), %d files type-checked in %s", len(units), len(strict), len(seams), checked,
		time.Since(start).Round(time.Millisecond))
	if len(units) == 0 || checked == 0 {
		t.Fatalf("the typed domain rules inspected nothing: %d cores, %d packages", len(strict), len(units))
	}
	for _, f := range findings {
		t.Error(guardDiagnostic(t.Name(), f.pos.String()+": "+f.msg, "Use the declared domain type"))
	}
}

// Every typed rule fails on its planted case and passes its compliant twin (testdata/domaintyped: an application
// package, a core, an application seam, one that reaches a core only through its adapter and a helper that reaches
// none; each case is marked with a "planted: <rule>" comment on its line, and a twin names none).
func TestDomainTypedPlanted(t *testing.T) {
	lists, err := domainrules.ReadLists("testdata")
	if err != nil {
		t.Fatal(err)
	}
	contracts := contractSet(serverModule, lists.Contracts)
	planted := filepath.Join("testdata", "domaintyped")
	units := []typedUnit{ // the ones another imports first
		{path: "planted/helper", layer: "library"},
		{path: "planted/seam", layer: "application seam"},
		{path: "planted/app", layer: "application"},
		{path: "planted/core", layer: "core"},
		{path: "planted/viaadapt", layer: "application"},
	}
	want := map[string]bool{}
	for i := range units {
		dir := filepath.Join(planted, filepath.Base(units[i].path))
		names, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(names) == 0 {
			t.Fatalf("no planted files in %s: %v", dir, err)
		}
		for _, name := range names {
			units[i].files = append(units[i].files, name)
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			for n, line := range strings.Split(string(b), "\n") {
				if _, rule, ok := strings.Cut(line, "// planted: "); ok {
					want[rule+" "+filepath.Base(name)+":"+fmt.Sprint(n+1)] = true
				}
			}
		}
	}
	strict := map[string]bool{serverModule + "/internal/assistant/fleetcount": true, serverModule + "/internal/agentref": true,
		"planted/core": true}
	layers := map[string]string{
		serverModule + "/internal/assistant/fleetcount/fleetcountadapt": "adapter",
		serverModule + "/internal/agentref/agentrefadapt":               "adapter",
		serverModule + "/internal/assistant/kernel/seam":                "application seam",
	}
	for _, u := range units {
		layers[u.path] = u.layer
	}
	listed, err := goListExport(serverDir, []string{
		serverModule + "/internal/assistant/fleetcount/fleetcountadapt",
		serverModule + "/internal/agentref/agentrefadapt",
		serverModule + "/internal/assistant/kernel/seam",
		serverModule + "/internal/assistantwire",
		serverModule + "/internal/buswire",
		"context", "fmt", "maps", "slices", "encoding/json", "log/slog",
	})
	if err != nil {
		t.Fatal(err)
	}
	findings, _, err := typedCheck(units, strict, layers, contracts, listed)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range findings {
		got[f.rule+" "+filepath.Base(f.pos.Filename)+":"+fmt.Sprint(f.pos.Line)] = true
		if !strings.Contains(f.msg, ". WHY ") || !strings.Contains(f.msg, ". GOOD ") {
			t.Errorf("message without WHY/GOOD: %s", f.msg)
		}
	}
	for k := range want {
		if !got[k] {
			t.Errorf("planted %s: not found", k)
		}
	}
	for k := range got {
		if !want[k] {
			t.Errorf("found %s, which no planted comment names", k)
		}
	}
	for id := range typedRules {
		planted := false
		for k := range want {
			planted = planted || strings.HasPrefix(k, id+" ")
		}
		if !planted {
			t.Errorf("rule %s has no planted case", id)
		}
		if _, err := os.Stat(filepath.Join(serverDir, "..", strings.Fields(typedRules[id].good)[0])); err != nil {
			t.Errorf("rule %s's GOOD path: %v", id, err)
		}
	}
}

// reachesRoots says of a package of the tree whether its production imports reach any package in roots, directly or
// through other packages of the tree.
func reachesRoots(byPath map[string]*domainrules.Pkg, roots ...map[string]bool) func(path string) bool {
	isRoot := func(path string) bool {
		for _, r := range roots {
			if r[path] {
				return true
			}
		}
		return false
	}
	memo := map[string]bool{}
	var reach func(path string) bool
	reach = func(path string) bool {
		if r, ok := memo[path]; ok {
			return r
		}
		memo[path] = false // production imports cannot cycle; this only ends the walk if they did
		r := false
		if p := byPath[path]; p != nil {
			for _, f := range p.Files {
				for _, imp := range f.Imports {
					r = r || !f.Test && (isRoot(imp.Path) || reach(imp.Path))
				}
			}
		}
		memo[path] = r
		return r
	}
	return reach
}

// The typed rules check a package that reaches a strict core or an application seam through production code, and leave
// out one that reaches them only from its tests.
func TestDomainTypedReach(t *testing.T) {
	const module = "planted"
	pkgs, err := domainrules.LoadFiles(module, map[string]string{
		"core/core.go":              "// Package core.\n//\n//persona:layer core\npackage core\n",
		"coreadapt/adapt.go":        "// Package coreadapt.\n//\n//persona:layer adapter\npackage coreadapt\n\nimport _ \"planted/core\"\n",
		"app/app.go":                "// Package app.\npackage app\n\nimport _ \"planted/coreadapt\"\n",
		"seam/seam.go":              "// Package seam.\n//\n//persona:layer application seam\npackage seam\n",
		"seamapp/app.go":            "// Package seamapp.\npackage seamapp\n\nimport _ \"planted/seam\"\n",
		"seamtested/tested.go":      "// Package seamtested.\npackage seamtested\n",
		"seamtested/tested_test.go": "package seamtested\n\nimport _ \"planted/seam\"\n",
		"tested/tested.go":          "// Package tested.\npackage tested\n",
		"tested/tested_test.go":     "package tested\n\nimport _ \"planted/core\"\n",
		"alone/alone.go":            "// Package alone.\npackage alone\n\nimport _ \"strings\"\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]*domainrules.Pkg{}
	for _, p := range pkgs {
		byPath[p.Path] = p
	}
	reach := reachesRoots(byPath, map[string]bool{module + "/core": true}, map[string]bool{module + "/seam": true})
	for path, want := range map[string]bool{
		"coreadapt":  true,
		"app":        true,
		"seamapp":    true,
		"seamtested": false,
		"tested":     false,
		"alone":      false,
	} {
		if byPath[module+"/"+path] == nil {
			t.Fatalf("%s was not loaded", path)
		}
		if got := reach(module + "/" + path); got != want {
			t.Errorf("%s reaches a root: %v, want %v", path, got, want)
		}
	}
}

// visitorCandidatePaths finds non-reaching packages that declare a strict core's *Visitor method name and any
// non-adapter/non-testkit/non-core package that reaches one through production imports (for example, composing a
// visitor by embedding types from two helper packages), while skipping test-only mentions, unrelated Visit methods,
// adapters, testkit and cores. End-to-end typedCheck reports both named and anonymous embedded compositions even when
// none of those packages imports any core.
func TestDomainTypedVisitorCandidates(t *testing.T) {
	const module = "planted"
	files := map[string]string{
		"core/core.go": "// Package core.\n//\n//persona:layer core\npackage core\n\n" +
			"type FlagVisitor interface {\n\tVisitAlpha()\n\tVisitBeta()\n}\n",
		"adapt/adapt.go": "// Package adapt.\n//\n//persona:layer adapter\npackage adapt\n\n" +
			"type A struct{}\nfunc (*A) VisitAlpha() {}\nfunc (*A) VisitBeta() {}\n",
		"tk/tk.go": "// Package tk.\n//\n//persona:layer testkit\npackage tk\n\n" +
			"type T struct{}\nfunc (*T) VisitAlpha() {}\nfunc (*T) VisitBeta() {}\n",
		"parta/parta.go": "// Package parta.\n//\n//persona:layer library\npackage parta\n\n" +
			"type A struct{}\nfunc (*A) VisitAlpha() {}\n",
		"partb/partb.go": "// Package partb.\n//\n//persona:layer library\npackage partb\n\n" +
			"type B struct{}\nfunc (*B) VisitBeta() {}\n",
		"composer/composer.go": "// Package composer.\n//\n//persona:layer library\npackage composer\n\n" +
			"import (\n\t\"planted/parta\"\n\t\"planted/partb\"\n)\n\n" +
			"type Combined struct {\n\tparta.A\n\tpartb.B\n}\n\n" +
			"func Anon[X interface{ Accept(V) }, V any](x X) {\n" +
			"\tvar v struct {\n\t\tparta.A\n\t\tpartb.B\n\t}\n" +
			"\tx.Accept(any(&v).(V))\n" +
			"}\n",
		"testonly/t.go":      "// Package testonly.\npackage testonly\n",
		"testonly/t_test.go": "package testonly\n\ntype x struct{}\nfunc (*x) VisitAlpha() {}\n",
		"unrelated/u.go":     "// Package unrelated.\npackage unrelated\n\ntype u struct{}\nfunc (*u) VisitOther() {}\n",
	}
	pkgs, err := domainrules.LoadFiles(module, files)
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]*domainrules.Pkg{}
	for _, p := range pkgs {
		byPath[p.Path] = p
	}
	methods := map[string]bool{"VisitAlpha": true, "VisitBeta": true}
	extra, err := visitorCandidatePaths(pkgs, byPath, map[string]bool{module + "/core": true}, methods,
		func(rel string) ([]byte, error) { return []byte(files[rel]), nil })
	if err != nil {
		t.Fatal(err)
	}
	wantExtra := []string{module + "/composer", module + "/parta", module + "/partb"}
	if !slices.Equal(extra, wantExtra) {
		t.Fatalf("visitorCandidatePaths = %q, want %q", extra, wantExtra)
	}

	tmp := t.TempDir()
	write := func(rel string) string {
		dst := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(files[rel]), 0o644); err != nil {
			t.Fatal(err)
		}
		return dst
	}
	units := []typedUnit{
		{path: module + "/core", layer: "core", files: []string{write("core/core.go")}},
		{path: module + "/parta", layer: "library", files: []string{write("parta/parta.go")}},
		{path: module + "/partb", layer: "library", files: []string{write("partb/partb.go")}},
		{path: module + "/composer", layer: "library", files: []string{write("composer/composer.go")}},
	}
	layers := map[string]string{
		module + "/core":     "core",
		module + "/parta":    "library",
		module + "/partb":    "library",
		module + "/composer": "library",
	}
	findings, _, err := typedCheck(units, map[string]bool{module + "/core": true}, layers, nil, map[string]listedPkg{})
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 2 {
		var msgs []string
		for _, f := range findings {
			msgs = append(msgs, f.pos.String()+": "+f.msg)
		}
		t.Fatalf("got %d findings, want 2 (named Combined + anonymous struct in composer):\n%s", len(findings), strings.Join(msgs, "\n"))
	}
	for _, f := range findings {
		if f.rule != "typed-visitor-impl" || filepath.Base(f.pos.Filename) != "composer.go" {
			t.Errorf("unexpected finding: %s %s: %s", f.rule, f.pos, f.msg)
		}
	}
}

// listedPkg is what go list says of a package.
type listedPkg struct {
	ImportPath, Dir, Export string
	GoFiles, Deps           []string
}

// goListExport is go list -export -deps over pkgs, from dir: every package they reach, with its export data file.
func goListExport(dir string, pkgs []string) (map[string]listedPkg, error) {
	cmd := exec.Command("go", append([]string{"list", "-export", "-deps", "-json=ImportPath,Dir,Export,GoFiles,Deps"}, pkgs...)...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list -export: %v: %s", err, stderr.String())
	}
	listed := map[string]listedPkg{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listedPkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		listed[p.ImportPath] = p
	}
	return listed, nil
}

// typedCheck type-checks each unit from source, against the export data listed of what it imports, and runs the
// rules over it; layers is the layer each package of the tree declares, and contracts is the set of contract package
// import paths from contracts.txt. It returns the findings and the number of files checked.
func typedCheck(units []typedUnit, strict map[string]bool, layers map[string]string, contracts map[string]bool,
	listed map[string]listedPkg) ([]typedFinding, int, error) {
	fset := token.NewFileSet()
	imp := unitImporter{listed: listed, checked: map[string]*types.Package{},
		gc: gcExportImporter(fset, listed)}
	type checkedUnit struct {
		unit   typedUnit
		parsed []*ast.File
		pkg    *types.Package
		info   *types.Info
	}
	checked := make([]checkedUnit, 0, len(units))
	files := 0
	for _, u := range units {
		var parsed []*ast.File
		for _, name := range u.files {
			src, err := os.ReadFile(name)
			if err != nil {
				return nil, 0, err
			}
			f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution|parser.ParseComments)
			if err != nil {
				return nil, 0, err
			}
			parsed = append(parsed, f)
		}
		info := &types.Info{
			Types:     map[ast.Expr]types.TypeAndValue{},
			Defs:      map[*ast.Ident]types.Object{},
			Uses:      map[*ast.Ident]types.Object{},
			Instances: map[*ast.Ident]types.Instance{},
		}
		conf := types.Config{Importer: imp}
		pkg, err := conf.Check(u.path, fset, parsed, info)
		if err != nil {
			return nil, 0, fmt.Errorf("type-checking %s: %v", u.path, err)
		}
		files += len(parsed)
		imp.checked[u.path] = pkg
		checked = append(checked, checkedUnit{unit: u, parsed: parsed, pkg: pkg, info: info})
	}
	allVisitors, err := strictVisitors(strict, imp)
	if err != nil {
		return nil, 0, err
	}
	var findings []typedFinding
	for _, cu := range checked {
		c := typedChecks{
			fset:        fset,
			unit:        cu.unit,
			pkg:         cu.pkg,
			info:        cu.info,
			strict:      strict,
			layers:      layers,
			contracts:   contracts,
			allVisitors: allVisitors,
		}
		c.fail = c.failInterface()
		for _, f := range cu.parsed {
			c.file(f)
		}
		c.visitors(cu.parsed)
		c.seamContracts()
		findings = append(findings, c.findings...)
	}
	slices.SortFunc(findings, func(a, b typedFinding) int {
		return strings.Compare(a.pos.String()+a.rule+a.msg, b.pos.String()+b.rule+b.msg)
	})
	return findings, files, nil
}

func gcExportImporter(fset *token.FileSet, listed map[string]listedPkg) types.Importer {
	return importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		p, ok := listed[path]
		if !ok || p.Export == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(p.Export)
	})
}

// strictVisitors returns every exported *Visitor interface (with at least one method) declared in any strict core.
func strictVisitors(strict map[string]bool, imp types.Importer) ([]*types.TypeName, error) {
	var ifaces []*types.TypeName
	for _, path := range slices.Sorted(maps.Keys(strict)) {
		p, err := imp.Import(path)
		if err != nil {
			return nil, fmt.Errorf("loading strict core %s: %v", path, err)
		}
		for _, name := range p.Scope().Names() {
			obj, ok := p.Scope().Lookup(name).(*types.TypeName)
			if !ok || !obj.Exported() || !strings.HasSuffix(name, "Visitor") {
				continue
			}
			if iface, ok := obj.Type().Underlying().(*types.Interface); ok && iface.NumMethods() > 0 {
				ifaces = append(ifaces, obj)
			}
		}
	}
	return ifaces, nil
}

// strictVisitorMethodNames returns the set of method names across every exported *Visitor interface of every strict core.
func strictVisitorMethodNames(strict map[string]bool, listed map[string]listedPkg) (map[string]bool, error) {
	ifaces, err := strictVisitors(strict, gcExportImporter(token.NewFileSet(), listed))
	if err != nil {
		return nil, err
	}
	methods := map[string]bool{}
	for _, v := range ifaces {
		iface := v.Type().Underlying().(*types.Interface)
		for i := range iface.NumMethods() {
			methods[iface.Method(i).Name()] = true
		}
	}
	return methods, nil
}

// visitorCandidatePaths returns every non-adapter, non-testkit, non-core package not already in inTargets whose
// production source mentions a strict core's *Visitor method name, plus any such package that reaches one through
// production imports (catching types composed via embedded structs from helper packages).
func visitorCandidatePaths(pkgs []*domainrules.Pkg, byPath map[string]*domainrules.Pkg, inTargets, methodNames map[string]bool,
	readFile func(rel string) ([]byte, error)) ([]string, error) {
	if len(methodNames) == 0 {
		return nil, nil
	}
	seeds := map[string]bool{}
	for _, p := range pkgs {
		if p.Name == "" || visits(p.Layer) {
			continue
		}
		for _, f := range p.Files {
			if f.Test {
				continue
			}
			src, err := readFile(f.Rel)
			if err != nil {
				return nil, err
			}
			if containsAnyIdent(src, methodNames) {
				seeds[p.Path] = true
				break
			}
		}
	}
	if len(seeds) == 0 {
		return nil, nil
	}
	reachSeed := reachesRoots(byPath, seeds)
	var extra []string
	for _, p := range pkgs {
		if p.Name == "" || visits(p.Layer) || inTargets[p.Path] {
			continue
		}
		if seeds[p.Path] || reachSeed(p.Path) {
			extra = append(extra, p.Path)
		}
	}
	slices.Sort(extra)
	return extra, nil
}

func containsAnyIdent(src []byte, names map[string]bool) bool {
	isIdent := func(b byte) bool {
		return b == '_' || b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= 0x80
	}
	for i := 0; i < len(src); {
		if !isIdent(src[i]) {
			i++
			continue
		}
		start := i
		for i < len(src) && isIdent(src[i]) {
			i++
		}
		if names[string(src[start:i])] {
			return true
		}
	}
	return false
}

// unitImporter imports a package from its gc export data, or, when go list knows no such package (a planted one), as
// typedCheck type-checked it from source before: the planted units import one another that way.
type unitImporter struct {
	gc      types.Importer
	listed  map[string]listedPkg
	checked map[string]*types.Package
}

func (u unitImporter) Import(path string) (*types.Package, error) {
	if _, known := u.listed[path]; !known && u.checked[path] != nil {
		return u.checked[path], nil
	}
	return u.gc.Import(path)
}

// typedChecks is the rules over one type-checked unit.
type typedChecks struct {
	fset        *token.FileSet
	unit        typedUnit
	pkg         *types.Package
	info        *types.Info
	strict      map[string]bool
	layers      map[string]string
	contracts   map[string]bool
	fail        *types.Interface // the kit's fail.Fail, nil when the unit reaches none
	allVisitors []*types.TypeName
	findings    []typedFinding
}

func (c *typedChecks) add(pos token.Pos, rule, what string) {
	c.findings = append(c.findings, typedFinding{rule: rule, pos: c.fset.Position(pos), msg: typedMessage(rule, what)})
}

// core says whether the unit is a core, which the syntax rules hold to discarding nothing already.
func (c *typedChecks) core() bool { return c.unit.layer == "core" || c.unit.layer == "core shared" }

// visits says whether a layer may declare a core's visitor: adapters, testkit and cores.
func visits(layer string) bool {
	return layer == "adapter" || layer == "testkit" || layer == "core" || layer == "core shared"
}

func (c *typedChecks) file(f *ast.File) {
	var fnResults []*types.Tuple
	var walk func(ast.Node)
	walk = func(node ast.Node) {
		ast.Inspect(node, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				var res *types.Tuple
				if obj, ok := c.info.Defs[x.Name].(*types.Func); ok {
					if sig, ok := obj.Type().(*types.Signature); ok {
						res = sig.Results()
					}
				}
				if x.Body != nil {
					fnResults = append(fnResults, res)
					walk(x.Body)
					fnResults = fnResults[:len(fnResults)-1]
				}
				return false
			case *ast.FuncLit:
				var res *types.Tuple
				if sig, ok := c.info.Types[x.Type].Type.(*types.Signature); ok {
					res = sig.Results()
				}
				if x.Body != nil {
					fnResults = append(fnResults, res)
					walk(x.Body)
					fnResults = fnResults[:len(fnResults)-1]
				}
				return false
			case *ast.ExprStmt:
				if call, ok := ast.Unparen(x.X).(*ast.CallExpr); ok && !c.core() {
					if t := c.info.Types[call].Type; t != nil && c.mustUse(t) {
						c.add(call.Pos(), "typed-discard", types.ExprString(call.Fun)+" discards "+c.typeName(t))
					}
				}
			case *ast.AssignStmt:
				if !c.core() {
					c.blanks(x)
				}
				c.assignAny(x)
			case *ast.ValueSpec:
				c.valueSpecAny(x)
			case *ast.CompositeLit:
				c.compositeLitAny(x)
			case *ast.SendStmt:
				c.sendAny(x)
			case *ast.ReturnStmt:
				if len(fnResults) > 0 {
					c.returnAny(x, fnResults[len(fnResults)-1])
				}
			case *ast.CallExpr:
				c.codec(x)
			case *ast.RangeStmt:
				if c.core() {
					if t := c.info.Types[x.X].Type; t != nil {
						if _, ok := t.Underlying().(*types.Map); ok {
							c.add(x.Pos(), "typed-map-range", c.unit.path+" ranges over "+types.ExprString(x.X)+", a map")
						}
					}
				}
			case *ast.BinaryExpr:
				if x.Op == token.EQL || x.Op == token.NEQ {
					l, r := c.info.Types[x.X], c.info.Types[x.Y]
					if !l.IsNil() && !r.IsNil() && c.isFail(l.Type) && c.isFail(r.Type) {
						c.add(x.Pos(), "typed-fail-compare", types.ExprString(x)+" compares two failures")
					}
				}
			}
			return true
		})
	}
	walk(f)
}

// blanks is typed-discard on an assignment's blank identifiers: an outcome or a failure assigned to _ is dropped.
func (c *typedChecks) blanks(a *ast.AssignStmt) {
	var results []types.Type
	if len(a.Rhs) == 1 && len(a.Lhs) > 1 {
		if tuple, ok := c.info.Types[a.Rhs[0]].Type.(*types.Tuple); ok {
			for i := range tuple.Len() {
				results = append(results, tuple.At(i).Type())
			}
		}
	} else {
		for _, r := range a.Rhs {
			results = append(results, c.info.Types[r].Type)
		}
	}
	for i, l := range a.Lhs {
		if id, ok := l.(*ast.Ident); ok && id.Name == "_" && i < len(results) && results[i] != nil && c.mustUse(results[i]) {
			c.add(l.Pos(), "typed-discard", "an assignment to _ discards "+c.typeName(results[i]))
		}
	}
}

// codecs are the functions and methods that read a value's fields through reflection, by package and name ("" for
// any name in the package).
var codecs = map[string][]string{
	"fmt":           {""},
	"log":           {""},
	"log/slog":      {""},
	"encoding/json": {"Marshal", "MarshalIndent", "Encode"},
	"text/template": {"Execute", "ExecuteTemplate"},
	"html/template": {"Execute", "ExecuteTemplate"},
}

// isAny reports whether t's underlying type is the empty interface (any / interface{}), excluding type parameters.
func isAny(t types.Type) bool {
	if t == nil {
		return false
	}
	if _, tp := types.Unalias(t).(*types.TypeParam); tp {
		return false
	}
	iface, ok := t.Underlying().(*types.Interface)
	return ok && iface.Empty()
}

// exprValues yields the (position, expression text, type) of each value in exprs, unpacking a single multi-return call
// into its tuple elements when expected > 1.
func (c *typedChecks) exprValues(exprs []ast.Expr, expected int) []struct {
	pos  token.Pos
	text string
	typ  types.Type
} {
	var out []struct {
		pos  token.Pos
		text string
		typ  types.Type
	}
	if len(exprs) == 1 && expected > 1 {
		if tuple, ok := c.info.Types[exprs[0]].Type.(*types.Tuple); ok {
			pos, text := exprs[0].Pos(), types.ExprString(exprs[0])
			for i := range tuple.Len() {
				out = append(out, struct {
					pos  token.Pos
					text string
					typ  types.Type
				}{pos: pos, text: text, typ: tuple.At(i).Type()})
			}
			return out
		}
	}
	for _, e := range exprs {
		out = append(out, struct {
			pos  token.Pos
			text string
			typ  types.Type
		}{pos: e.Pos(), text: types.ExprString(e), typ: c.info.Types[e].Type})
	}
	return out
}

// codec is typed-codec on one call or type conversion: an argument that is, or holds, a strict core's value passed to
// a reflection codec, passed to an any / ...any parameter (such as a custom logger logf func(string, ...any)), or
// converted directly to any.
func (c *typedChecks) codec(call *ast.CallExpr) {
	funTV := c.info.Types[call.Fun]
	if funTV.IsType() {
		if len(call.Args) == 1 && isAny(funTV.Type) {
			arg := call.Args[0]
			if t := c.info.Types[arg].Type; t != nil {
				if core := c.holdsCore(t, map[types.Type]bool{}); core != "" {
					c.add(arg.Pos(), "typed-codec", types.ExprString(arg)+" holds "+core+", converted to "+c.typeName(funTV.Type))
				}
			}
		}
		return
	}
	var obj types.Object
	switch fn := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		obj = c.info.Uses[fn]
	case *ast.SelectorExpr:
		obj = c.info.Uses[fn.Sel]
	}
	if obj != nil && obj.Pkg() != nil {
		if names, ok := codecs[obj.Pkg().Path()]; ok && (slices.Contains(names, "") || slices.Contains(names, obj.Name())) {
			for _, v := range c.exprValues(call.Args, 2) {
				if v.typ != nil {
					if core := c.holdsCore(v.typ, map[types.Type]bool{}); core != "" {
						c.add(v.pos, "typed-codec", v.text+" holds "+core+", passed to "+obj.Pkg().Path()+"."+obj.Name())
					}
				}
			}
			return
		}
	}
	if funTV.Type == nil {
		return
	}
	sig, ok := funTV.Type.Underlying().(*types.Signature)
	if !ok {
		return
	}
	params := sig.Params()
	n := params.Len()
	if n == 0 {
		return
	}
	ellipsis := call.Ellipsis.IsValid()
	isContextWithValue := obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == "context" && obj.Name() == "WithValue"
	for i, v := range c.exprValues(call.Args, n) {
		if v.typ == nil {
			continue
		}
		if isContextWithValue && i == 2 {
			// context.WithValue stores an opaque request-scoped value and never reflects on its fields
			// (its String method prints "<not Stringer>" for non-Stringer values).
			continue
		}
		var pt types.Type
		if sig.Variadic() && i >= n-1 {
			if ellipsis && i == n-1 {
				pt = params.At(n - 1).Type()
			} else if sl, ok := params.At(n - 1).Type().(*types.Slice); ok {
				pt = sl.Elem()
			}
		} else if i < n {
			pt = params.At(i).Type()
		}
		if !isAny(pt) {
			continue
		}
		if core := c.holdsCore(v.typ, map[types.Type]bool{}); core != "" {
			c.add(v.pos, "typed-codec", v.text+" holds "+core+", passed to "+types.ExprString(call.Fun)+" as "+c.typeName(pt))
		}
	}
}

func (c *typedChecks) checkAnyValue(pos token.Pos, text string, target, val types.Type, where string) {
	if !isAny(target) || val == nil {
		return
	}
	if core := c.holdsCore(val, map[types.Type]bool{}); core != "" {
		c.add(pos, "typed-codec", text+" holds "+core+", "+where+" "+c.typeName(target))
	}
}

func (c *typedChecks) assignAny(a *ast.AssignStmt) {
	if a.Tok != token.ASSIGN {
		return
	}
	vals := c.exprValues(a.Rhs, len(a.Lhs))
	for i, lhs := range a.Lhs {
		if id, ok := lhs.(*ast.Ident); ok && id.Name == "_" {
			continue
		}
		if i < len(vals) {
			c.checkAnyValue(vals[i].pos, vals[i].text, c.info.Types[lhs].Type, vals[i].typ, "assigned to")
		}
	}
}

func (c *typedChecks) valueSpecAny(s *ast.ValueSpec) {
	if s.Type == nil || len(s.Values) == 0 {
		return
	}
	target := c.info.Types[s.Type].Type
	if !isAny(target) {
		return
	}
	for _, v := range c.exprValues(s.Values, len(s.Names)) {
		c.checkAnyValue(v.pos, v.text, target, v.typ, "assigned to")
	}
}

func (c *typedChecks) compositeLitAny(lit *ast.CompositeLit) {
	lt := c.info.Types[lit].Type
	if lt == nil {
		return
	}
	switch u := lt.Underlying().(type) {
	case *types.Slice:
		if !isAny(u.Elem()) {
			return
		}
		for _, elt := range lit.Elts {
			val := elt
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				val = kv.Value
			}
			c.checkAnyValue(val.Pos(), types.ExprString(val), u.Elem(), c.info.Types[val].Type, "placed in")
		}
	case *types.Array:
		if !isAny(u.Elem()) {
			return
		}
		for _, elt := range lit.Elts {
			val := elt
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				val = kv.Value
			}
			c.checkAnyValue(val.Pos(), types.ExprString(val), u.Elem(), c.info.Types[val].Type, "placed in")
		}
	case *types.Map:
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			c.checkAnyValue(kv.Key.Pos(), types.ExprString(kv.Key), u.Key(), c.info.Types[kv.Key].Type, "used as map key of")
			c.checkAnyValue(kv.Value.Pos(), types.ExprString(kv.Value), u.Elem(), c.info.Types[kv.Value].Type, "placed in")
		}
	case *types.Struct:
		for i, elt := range lit.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok {
					if obj := c.info.Uses[id]; obj != nil {
						c.checkAnyValue(kv.Value.Pos(), types.ExprString(kv.Value), obj.Type(), c.info.Types[kv.Value].Type, "placed in field of")
					}
				}
			} else if i < u.NumFields() {
				c.checkAnyValue(elt.Pos(), types.ExprString(elt), u.Field(i).Type(), c.info.Types[elt].Type, "placed in field of")
			}
		}
	}
}

func (c *typedChecks) sendAny(s *ast.SendStmt) {
	ct := c.info.Types[s.Chan].Type
	if ct == nil {
		return
	}
	if ch, ok := ct.Underlying().(*types.Chan); ok {
		c.checkAnyValue(s.Value.Pos(), types.ExprString(s.Value), ch.Elem(), c.info.Types[s.Value].Type, "sent to channel of")
	}
}

func (c *typedChecks) returnAny(r *ast.ReturnStmt, results *types.Tuple) {
	if results == nil || results.Len() == 0 || len(r.Results) == 0 {
		return
	}
	vals := c.exprValues(r.Results, results.Len())
	for i := range results.Len() {
		if i < len(vals) {
			c.checkAnyValue(vals[i].pos, vals[i].text, results.At(i).Type(), vals[i].typ, "returned as")
		}
	}
}

// holdsCore is the strict core type a value of type t is or holds (through pointers, slices, arrays, maps and struct
// fields), "" for none.
func (c *typedChecks) holdsCore(t types.Type, seen map[types.Type]bool) string {
	if seen[t] {
		return ""
	}
	seen[t] = true
	if n, ok := t.(*types.Named); ok && n.Obj().Pkg() != nil && c.strict[n.Obj().Pkg().Path()] {
		return n.Obj().Pkg().Name() + "." + n.Obj().Name()
	}
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		return c.holdsCore(u.Elem(), seen)
	case *types.Slice:
		return c.holdsCore(u.Elem(), seen)
	case *types.Array:
		return c.holdsCore(u.Elem(), seen)
	case *types.Map:
		if k := c.holdsCore(u.Key(), seen); k != "" {
			return k
		}
		return c.holdsCore(u.Elem(), seen)
	case *types.Struct:
		for i := range u.NumFields() {
			if k := c.holdsCore(u.Field(i).Type(), seen); k != "" {
				return k
			}
		}
	}
	return ""
}

// mustUse says whether a value of type t may not be dropped: an outcome.Of, or a failure.
func (c *typedChecks) mustUse(t types.Type) bool {
	if n, ok := t.(*types.Named); ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == domainKit+"/outcome" &&
		n.Obj().Name() == "Of" {
		return true
	}
	return c.isFail(t)
}

// isFail says whether t is a failure: fail.Fail, a family that embeds it, or a type that implements it.
func (c *typedChecks) isFail(t types.Type) bool {
	if c.fail == nil || t == nil {
		return false
	}
	if _, basic := t.(*types.Basic); basic {
		return false
	}
	return types.Implements(t, c.fail)
}

// failInterface is the kit's fail.Fail as the unit sees it, nil when the unit reaches no failure at all.
func (c *typedChecks) failInterface() *types.Interface {
	var found *types.Interface
	var walk func(p *types.Package, seen map[*types.Package]bool)
	walk = func(p *types.Package, seen map[*types.Package]bool) {
		if found != nil || seen[p] {
			return
		}
		seen[p] = true
		if p.Path() == domainKit+"/fail" {
			if obj := p.Scope().Lookup("Fail"); obj != nil {
				found, _ = obj.Type().Underlying().(*types.Interface)
			}
			return
		}
		for _, i := range p.Imports() {
			walk(i, seen)
		}
	}
	walk(c.pkg, map[*types.Package]bool{})
	return found
}

// typeName is t as a message names it.
func (c *typedChecks) typeName(t types.Type) string {
	return types.TypeString(t, func(p *types.Package) string { return p.Name() })
}

// visitors is typed-visitor-impl over the unit: a type that implements any strict core's *Visitor interface (whether or
// not the unit reaches that core: a generic helper that reaches no core can still convert a concrete visitor at run
// time), outside adapters, testkit and cores. It reads the types the unit declares and the type of every expression in
// it (including unnamed structs with embedded fields), which also finds a visitor another package declares and a
// generic one that implements the interface only once its type arguments are the core's.
func (c *typedChecks) visitors(files []*ast.File) {
	if visits(c.unit.layer) || len(c.allVisitors) == 0 {
		return
	}
	ifaces := c.allVisitors
	reported := map[*types.TypeName]bool{}
	implements := func(pos token.Pos, t types.Type, origin *types.TypeName) {
		for _, v := range ifaces {
			iface := v.Type().Underlying().(*types.Interface)
			if types.Implements(t, iface) || types.Implements(types.NewPointer(t), iface) {
				if origin != nil {
					reported[origin] = true
				}
				c.add(pos, "typed-visitor-impl", c.typeName(t)+" implements "+v.Pkg().Name()+"."+v.Name()+" outside an adapter")
			}
		}
	}
	seenNamed := map[*types.Named]bool{}
	seenStruct := map[*types.Struct]bool{}
	for id, obj := range c.info.Defs {
		tn, ok := obj.(*types.TypeName)
		if !ok || id.Name == "_" {
			continue
		}
		if named, ok := tn.Type().(*types.Named); ok && named.TypeParams().Len() > 0 {
			continue // a generic type is read where it is instantiated, below
		}
		if st, ok := tn.Type().Underlying().(*types.Struct); ok {
			seenStruct[st] = true // already checked through the type declaration itself
		}
		implements(id.Pos(), tn.Type(), tn)
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			e, ok := n.(ast.Expr)
			if !ok {
				return true
			}
			t := c.info.Types[e].Type
			if p, ok := t.(*types.Pointer); ok {
				t = p.Elem()
			}
			switch x := t.(type) {
			case *types.Named:
				if seenNamed[x] {
					return true
				}
				seenNamed[x] = true
				origin := x.Origin().Obj()
				if reported[origin] || origin.Pkg() == nil || origin.Pkg() == c.pkg && x.TypeArgs().Len() == 0 ||
					c.strict[origin.Pkg().Path()] || visits(c.layers[origin.Pkg().Path()]) {
					return true // read with its declaration above, or declared where a visitor may be
				}
				implements(e.Pos(), x, origin)
			case *types.Struct:
				if seenStruct[x] || !hasEmbeddedField(x) {
					return true
				}
				seenStruct[x] = true
				implements(e.Pos(), x, nil)
			}
			return true
		})
	}
}

func hasEmbeddedField(st *types.Struct) bool {
	for i := range st.NumFields() {
		if st.Field(i).Embedded() {
			return true
		}
	}
	return false
}

// seamContracts is typed-seam-contract over the unit: every instantiation of an exported generic function or type
// declared in an application seam package (explicit, inferred, method-value, or instantiated function value) must
// pass exported named types declared in a package listed in contracts.txt. Inside the same seam package, forwarding
// a type parameter of an exported generic declaration to another exported generic declaration is allowed because
// callers are checked at their own instantiation; forwarding from an unexported helper or from outside the seam is
// rejected so a generic wrapper cannot smuggle untyped values across the seam.
func (c *typedChecks) seamContracts() {
	var exportedTP map[*types.TypeParam]bool
	if c.unit.layer == "application seam" {
		exportedTP = map[*types.TypeParam]bool{}
		for _, obj := range c.info.Defs {
			if obj == nil || !obj.Exported() {
				continue
			}
			if params := typeParamList(obj); params != nil {
				for i := range params.Len() {
					exportedTP[params.At(i)] = true
				}
			}
		}
	}
	for id, inst := range c.info.Instances {
		obj := c.info.Uses[id]
		if obj == nil || obj.Pkg() == nil || !obj.Exported() || c.layers[obj.Pkg().Path()] != "application seam" {
			continue
		}
		sameSeam := c.unit.layer == "application seam" && obj.Pkg() == c.pkg
		for i := range inst.TypeArgs.Len() {
			arg := inst.TypeArgs.At(i)
			if sameSeam {
				if tp, isTP := types.Unalias(arg).(*types.TypeParam); isTP && exportedTP[tp] {
					continue
				}
			}
			if !c.isContractType(arg) {
				label := c.typeName(arg)
				if tp := typeParamName(obj, i); tp != "" {
					label = tp + " (" + label + ")"
				}
				c.add(id.Pos(), "typed-seam-contract", obj.Pkg().Name()+"."+obj.Name()+" type argument "+label+" is not a contract type")
			}
		}
	}
}

// isContractType says whether t is an exported named type declared in a contract package listed in contracts.txt;
// for a generic contract type, every type argument must also be a contract type.
func (c *typedChecks) isContractType(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	if obj == nil || obj.Pkg() == nil || !obj.Exported() || !c.contracts[obj.Pkg().Path()] {
		return false
	}
	for i := range named.TypeArgs().Len() {
		if !c.isContractType(named.TypeArgs().At(i)) {
			return false
		}
	}
	return true
}

func typeParamList(obj types.Object) *types.TypeParamList {
	switch x := obj.(type) {
	case *types.Func:
		if sig, ok := x.Type().(*types.Signature); ok {
			return sig.TypeParams()
		}
	case *types.TypeName:
		switch t := x.Type().(type) {
		case *types.Named:
			return t.TypeParams()
		case *types.Alias:
			return t.TypeParams()
		}
	}
	return nil
}

func typeParamName(obj types.Object, idx int) string {
	if params := typeParamList(obj); params != nil && idx < params.Len() {
		return params.At(idx).Obj().Name()
	}
	return ""
}
