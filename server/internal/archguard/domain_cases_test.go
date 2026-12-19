package archguard

import (
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
)

// plantedDirs is the planted tree's files in the given package directories (and not their subpackages).
func plantedDirs(t *testing.T, dirs ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for rel, text := range plantedFiles(t) {
		i := strings.LastIndex(rel, "/")
		if i < 0 {
			continue
		}
		dir := rel[:i]
		if slices.Contains(dirs, dir) {
			out[rel] = text
		}
	}
	return out
}

// hook is a package's rules_test.go.
func hook(name string) string {
	return "package " + name + "_test\n\nimport (\n\t\"testing\"\n\n\t\"github.com/nwverse/persona/server/internal/archguard/domainrules\"\n)\n\n" +
		"func TestDomainRules(t *testing.T) { domainrules.Check(t) }\n"
}

// pkgFiles is a package at dir declaring layer, with a package comment, the hook, and body as its one file.
func pkgFiles(dir, layer, body string) map[string]string {
	name := dir[strings.LastIndex(dir, "/")+1:]
	return map[string]string{
		dir + "/doc.go":          "// Package " + name + " is a case.\n//\n//persona:layer " + layer + "\npackage " + name + "\n",
		dir + "/rules_test.go":   hook(name),
		dir + "/" + name + ".go": "package " + name + "\n\n" + body,
	}
}

// app is an application package at dir whose one file has body after an effect use.
func app(dir, imports, body string) map[string]string {
	files := pkgFiles(dir, "application", "import (\n\t\"sync\"\n"+imports+")\n\nfunc locked(mu *sync.Mutex) { mu.Lock() }\n\n"+body)
	delete(files, dir+"/rules_test.go")
	return files
}

// merged is the files of every map, later ones winning.
func merged(maps ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// rules is the rule of each finding and count a case gives, sorted.
func rules(got []string) []string {
	out := []string{}
	for _, g := range got {
		out = append(out, strings.Fields(g)[0])
	}
	slices.Sort(out)
	return out
}

const fleetImport = "\t\"github.com/nwverse/persona/server/internal/assistant/fleetcount\"\n"

// The in-memory cases: what each one adds to a tree of compliant packages fails (or passes) exactly as written.
func TestDomainRuleCases(t *testing.T) {
	fleet := plantedDirs(t, "internal/agentref", "internal/assistant/fleetcount")
	quiet := plantedDirs(t, "internal/assistant/quiethours")
	// The adapter reads the declarations of the contract types it names, so the contract comes with it.
	refAdapt := plantedDirs(t, "internal/agentref/agentrefadapt", "internal/assistantwire")
	// contract is the contract assistantwire with body as its one file; adapt is an adapter of fleetcount's beside it.
	contract := func(body string) map[string]string {
		files := pkgFiles("internal/assistantwire", "contract", body)
		delete(files, "internal/assistantwire/rules_test.go")
		return files
	}
	adapt := func(wire map[string]string, body string) map[string]string {
		return merged(fleet, wire, pkgFiles("internal/assistant/fleetcount/sampleadapt", "adapter", "import (\n"+fleetImport+
			"\t\"github.com/nwverse/persona/server/internal/assistantwire\"\n)\n\n"+body))
	}
	core := func(body string) map[string]string { return pkgFiles("internal/assistant/sample", "core", body) }
	for _, c := range []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{"an undeclared new package", map[string]string{"internal/fresh/fresh.go": "package fresh\n"},
			[]string{"layer-declared"}},
		{"an application package without effects", pkgFiles("internal/calc", "application",
			"// Sum is a plus b.\nfunc Sum(a, b int) int { return a + b }\n"), []string{"layer-application"}},
		{"an application package with only a context.Context", pkgFiles("internal/calc", "application",
			"import \"context\"\n\n// Run stops when ctx does.\nfunc Run(ctx context.Context) error { return ctx.Err() }\n"),
			[]string{"layer-application"}},
		{"kit outside domainkit", pkgFiles("internal/words", "kit", ""), []string{"layer-kit"}},
		// The kit is every core's import, so its own code is held to a core's purity: no import beyond the computing
		// standard library and the kit (instant's time aside), no effect and no clock call.
		{"impure code in the kit", pkgFiles("internal/domainkit/extra", "kit", "import (\n\t\"os\"\n\t\"time\"\n\n"+
			"\t\"github.com/nwverse/persona/server/internal/proto\"\n)\n\nfunc read() bool {\n\tgo func() {}()\n"+
			"\treturn os.Getenv(\"X\") == \"\" && time.Now().IsZero() && proto.Version == \"\"\n}\n"),
			[]string{"core-clock-call", "core-effect", "core-import", "core-import", "core-import"}},
		// Every other core rule runs over the kit too: only kitAPI's lines, each one needed by the kit's listed API,
		// leave a rule alone.
		{"a setter, a constant, a tag, a map range and a stray function in the kit", pkgFiles("internal/domainkit/extra",
			"kit", "// Slot is a place. The zero Slot is the first.\ntype Slot struct{ slot int32 }\n\n"+
				"// Max is the last place.\nconst Max = 1<<31 - 1\n\n// Advance moves s on.\nfunc (s *Slot) Advance() { s.slot++ }\n\n"+
				"// Row is a stored place. The zero Row is the first.\ntype Row struct {\n\trow Slot `db:\"first\"`\n}\n\n"+
				"func count(m map[uint8]bool) int {\n\tn := 0\n\tfor range m {\n\t\tn++\n\t}\n\treturn n\n}\n\n"+
				"// First is the first place.\nfunc First() Slot { return Slot{} }\n"),
			[]string{"core-constructor", "core-exported-const", "core-map-range", "core-pointer-receiver", "core-tag"}},
		{"two layers in one package", merged(pkgFiles("internal/two", "library", ""), map[string]string{
			"internal/two/b.go": "// Package two again.\n//\n//persona:layer contract\npackage two\n"}),
			[]string{"layer-contract", "layer-one"}},
		{"core shared declaring a builder", pkgFiles("internal/shared", "core shared",
			"// Tag is a tag. The zero Tag is none.\ntype Tag struct{ tag uint8 }\n\n"+
				"// TagBuilder builds one. The zero TagBuilder is empty.\ntype TagBuilder struct{ tagBuilder Tag }\n"),
			[]string{"layer-shared"}},
		{"a missing hook", map[string]string{"internal/assistant/nohook/doc.go": "// Package nohook is a core.\n//\n" +
			"//persona:layer core\npackage nohook\n"}, []string{"core-hook"}},
		{"dot-import and alias", merged(fleet, app("internal/assistant/sample", ". "+fleetImport,
			"var working = StateWorking()\n"), map[string]string{"internal/assistant/sample/alias.go": "package sample\n\n" +
			"import \"github.com/nwverse/persona/server/internal/assistant/fleetcount\"\n\ntype State = fleetcount.State\n"}),
			[]string{"out-alias", "out-dot-import"}},
		{"a zero literal in a test", merged(fleet, app("internal/assistant/sample", "", ""), map[string]string{
			"internal/assistant/sample/sample_test.go": "package sample\n\nimport \"github.com/nwverse/persona/server/internal/" +
				"assistant/fleetcount\"\n\nvar zero = fleetcount.State{}\n"}), []string{"out-literal"}},
		{"a conversion fleetcount.Role(x)", merged(fleet, app("internal/assistant/sample", fleetImport,
			"func role(s fleetcount.State) fleetcount.Role { return fleetcount.Role(s) }\n")), []string{"out-conversion"}},
		{"a method value m.Wire", merged(fleet, app("internal/assistant/sample", fleetImport,
			"func count(n fleetcount.RowCount) func() int { return n.Wire }\n")), []string{"out-wire-ref"}},
		{"a method expression agentref.MachineID.Wire", merged(fleet, app("internal/assistant/sample",
			"\t\"github.com/nwverse/persona/server/internal/agentref\"\n", "var unwrap = agentref.MachineID.Wire\n")),
			[]string{"out-wire-ref"}},
		{"pkg.Wire{} where pkg is an import passes", merged(fleet, app("internal/assistant/sample",
			"\t\"github.com/nwverse/persona/server/internal/assistantwire\"\n", "var w = assistantwire.Wire{}\n")), []string{}},
		{"a visitor method in application code", merged(fleet, app("internal/assistant/sample",
			fleetImport+"\t\"github.com/nwverse/persona/server/internal/domainkit/instant\"\n"+
				"\t\"github.com/nwverse/persona/server/internal/domainkit/slot\"\n",
			"type view struct{ rows int }\n\nfunc (x *view) VisitAgent(a slot.Slot, w fleetcount.Why, s instant.Instant) {}\n")),
			[]string{"out-visitor-impl"}},
		{"a parameterless visitor method in application code", merged(fleet, app("internal/assistant/sample",
			fleetImport,
			"type whyView struct{ held bool }\n\nfunc (x *whyView) VisitNeedsYou() { x.held = false }\nfunc (x *whyView) VisitHeld() { x.held = true }\n")),
			[]string{"out-visitor-impl", "out-visitor-impl"}},
		{"a parameterless visitor split from the file that imports the core", merged(fleet, app("internal/assistant/sample",
			fleetImport,
			"func check(w fleetcount.Why) { var v whyView; w.Accept(&v) }\n"), map[string]string{
			"internal/assistant/sample/view.go": "package sample\n\ntype whyView struct{ held bool }\n\nfunc (x *whyView) VisitNeedsYou() { x.held = false }\nfunc (x *whyView) VisitHeld() { x.held = true }\n",
		}), []string{"out-visitor-impl", "out-visitor-impl"}},
		{"an unrelated parameterless Visit method in application code passes", merged(fleet, app("internal/assistant/sample",
			fleetImport,
			"type other struct{}\n\nfunc (other) VisitNothing() {}\nfunc (other) VisitHeld() bool { return false }\n")),
			[]string{}},
		// A core's own black-box tests implement its visitors, whatever the kit's or a shared kernel's types they take
		// (quiethours' VisitHoldUntil takes only an instant.Instant); another domain package's visitor in such a test is
		// a finding against that package, one that takes only the kit's types included.
		{"a core's own test visiting it with the kit's types passes", merged(fleet, quiet, map[string]string{
			"internal/assistant/quiethours/visit_test.go": "package quiethours_test\n\n" +
				"import \"github.com/nwverse/persona/server/internal/domainkit/instant\"\n\n" +
				"type held struct{ at instant.Instant }\n\nfunc (h *held) VisitDeliver() {}\n\n" +
				"func (h *held) VisitHoldUntil(until instant.Instant) { h.at = until }\n"}), []string{}},
		{"a core's own test visiting it with a shared kernel's type passes", merged(fleet, map[string]string{
			"internal/assistant/fleetcount/asker.go": "package fleetcount\n\n" +
				"import \"github.com/nwverse/persona/server/internal/agentref\"\n\n" +
				"// AskerVisitor is told which session asked.\ntype AskerVisitor interface {\n\tVisitAsker(asker agentref.Ref)\n}\n",
			"internal/assistant/fleetcount/asker_test.go": "package fleetcount_test\n\n" +
				"import \"github.com/nwverse/persona/server/internal/agentref\"\n\n" +
				"type asked struct{ by agentref.Ref }\n\nfunc (a *asked) VisitAsker(asker agentref.Ref) { a.by = asker }\n"}),
			[]string{}},
		{"a core's own test visiting another core with the kit's types is a finding", merged(fleet, quiet, map[string]string{
			"internal/assistant/fleetcount/hold_visit_test.go": "package fleetcount_test\n\nimport (\n" +
				"\t\"github.com/nwverse/persona/server/internal/assistant/quiethours\"\n" +
				"\t\"github.com/nwverse/persona/server/internal/domainkit/instant\"\n)\n\n" +
				"type held struct{ at instant.Instant }\n\nfunc (h *held) VisitDeliver() {}\n\n" +
				"func (h *held) VisitHoldUntil(until instant.Instant) { h.at = until }\n\n" +
				"var _ quiethours.DecisionVisitor = (*held)(nil)\n"}),
			[]string{"out-visitor-impl", "out-visitor-impl"}},
		{"a core's own test visiting another core is a finding", merged(fleet, map[string]string{
			"internal/assistant/fleetcount/ref_visit_test.go": "package fleetcount_test\n\n" +
				"import \"github.com/nwverse/persona/server/internal/agentref\"\n\ntype seen struct{ m agentref.MachineID }\n\n" +
				"func (r *seen) VisitRef(m agentref.MachineID, _ agentref.SessionID) { r.m = m }\n"}),
			[]string{"out-visitor-impl"}},
		// A generic type's Visit method names no core, and the file that declares it need not import one: in a package
		// another file of which imports a core or the kit, it implements a visitor all the same, undeclared code included.
		{"a generic visitor split from its use in undeclared code", merged(fleet, map[string]string{
			"internal/legacy/peek.go": "package legacy\n\ntype peek[T any] struct{ total *T }\n\n" +
				"func (p peek[T]) VisitTotal(total T) { *p.total = total }\n",
			"internal/legacy/legacy.go": "package legacy\n\nimport \"github.com/nwverse/persona/server/internal/assistant/" +
				"fleetcount\"\n\nvar total peek[fleetcount.RowCount]\n"}), []string{"layer-declared", "out-visitor-impl"}},
		{"a generic Visit method in a package that imports no core passes", map[string]string{
			"internal/legacy/peek.go": "package legacy\n\ntype peek[T any] struct{ total *T }\n\n" +
				"func (p peek[T]) VisitTotal(total T) { *p.total = total }\n"}, []string{"layer-declared"}},
		{"a type parameter in a core", core("func same[H comparable](a, b H) bool { return a == b }\n"),
			[]string{"core-type-param"}},
		{"a package var in a core", core("var seen int\n"), []string{"core-package-var"}},
		// Every clock selector the timeline's own purity test banned before core-clock-call replaced it, called or not.
		{"clock calls in a core", core("import \"time\"\n\nfunc clocks() {\n\tnow, since, until := time.Now(), time.Since, time.Until\n" +
			"\tafter, afterFunc, tick := time.After, time.AfterFunc, time.Tick\n\ttimer, ticker := time.NewTimer, time.NewTicker\n" +
			"\tzone, err := time.LoadLocation(\"UTC\")\n\ttime.Sleep(0)\n" +
			"\t_, _, _, _, _, _, _, _, _, _ = now, since, until, after, afterFunc, tick, timer, ticker, zone, err\n}\n"),
			[]string{"core-clock-call", "core-clock-call", "core-clock-call", "core-clock-call", "core-clock-call",
				"core-clock-call", "core-clock-call", "core-clock-call", "core-clock-call", "core-clock-call", "core-import"}},
		{"a map range in a core", core("func count(m map[uint8]bool) int {\n\tn := 0\n\tfor range m {\n\t\tn++\n\t}\n\treturn n\n}\n"),
			[]string{"core-map-range"}},
		{"a receiver index write", core("// Tags is a list. The zero Tags is none.\ntype Tags struct{ tags []Tag }\n\n" +
			"// Tag is a tag. The zero Tag is none.\ntype Tag struct{ tag uint8 }\n\n" +
			"func (t Tags) first(g Tag) Tags {\n\tt.tags[0] = g\n\treturn t\n}\n"), []string{"core-receiver-write"}},
		{"a getter with a dummy parameter", core("// Note is a note. The zero Note is none.\ntype Note struct {\n\ttitle Tag\n\tbody  Tag\n}\n\n" +
			"// Tag is a tag. The zero Tag is none.\ntype Tag struct{ tag uint8 }\n\n" +
			"// Title hands the title out.\nfunc (n Note) Title(_ Tag) Tag { return n.title }\n"), []string{"core-accessor"}},
		{"multi-statement getter bodies in a core (switch, guard, named return)", core("// Note is a note. The zero Note is none.\ntype Note struct {\n\ttitle Tag\n\tbody  Tag\n}\n\n" +
			"// Tag is a tag. The zero Tag is none.\ntype Tag struct{ tag uint8 }\n\n" +
			"func (n Note) guard() {}\n\n" +
			"// GuardedTitle hands out a field after a guard call.\nfunc GuardedTitle(n Note) Tag {\n\tn.guard()\n\treturn n.title\n}\n\n" +
			"// SwitchedTitle hands out a field in every switch branch.\nfunc SwitchedTitle(a, b Note) Tag {\n\tswitch {\n\tcase a == b:\n\t\treturn a.title\n\tdefault:\n\t\treturn b.body\n\t}\n}\n\n" +
			"// OverwrittenNamed overwrites a named result before naked return, so it is not a getter.\nfunc OverwrittenNamed(n Note) (out Tag) {\n\tout = n.title\n\tvar zero Tag\n\tout = zero\n\treturn\n}\n\n" +
			"// MaybeBody returns self on one branch, so not every return hands a field out.\nfunc (n Note) MaybeBody(other Note) Note {\n\tif n == other {\n\t\treturn n\n\t}\n\treturn other\n}\n"),
			[]string{"core-accessor", "core-accessor"}},
		{"Decide with a sealed Command passes", plantedDirs(t, "internal/assistant/inbox/item"), []string{}},
		{"another package's interface as a parameter", merged(fleet, core("import \"github.com/nwverse/persona/server/internal/agentref\"\n\n"+
			"// Tag is a tag. The zero Tag is none.\ntype Tag struct{ tag uint8 }\n\n"+
			"// Tell tells v nothing.\nfunc (g Tag) Tell(v agentref.RefVisitor) {}\n")), []string{"core-interface-param"}},
		{"standard-library named primitives and collections in a core", core("import (\n\t\"bytes\"\n\t\"iter\"\n\ts \"sort\"\n\t\"strings\"\n)\n\n" +
			"// Tag is a tag. The zero Tag is none.\ntype Tag struct{ tag uint8 }\n\n" +
			"type rawLines s.StringSlice\n\n" +
			"// Note holds raw stdlib types. The zero Note is none.\ntype Note struct {\n\tlines rawLines\n\tbuf   strings.Builder\n\traw   bytes.Buffer\n\tseq   iter.Seq[Tag]\n}\n\n" +
			"// NewNote takes a stdlib named slice.\nfunc NewNote(lines s.IntSlice, t Tag) Note { return Note{} }\n\n" +
			"// Add takes a stdlib named slice.\nfunc (n Note) Add(lines s.Float64Slice) Note { return n }\n"),
			[]string{"core-collection", "core-primitive-field", "core-primitive-field", "core-primitive-field",
				"core-primitive-field", "core-primitive-signature", "core-primitive-signature"}},
		{"iter.Seq as a parameter reports core-interface-param only", core("import \"iter\"\n\n" +
			"// Tag is a tag. The zero Tag is none.\ntype Tag struct{ tag uint8 }\n\n" +
			"// Each walks tags.\nfunc (g Tag) Each(seq iter.Seq[Tag]) Tag { return g }\n"),
			[]string{"core-interface-param"}},
		{"the hub importing a core", merged(fleet, app("internal/hub", fleetImport, "var badge = fleetcount.SurfaceBadge()\n")),
			[]string{"path-no-core"}},
		// An adapter's Wire hands application code a domain value's raw shape, called or passed on; tests are not counted.
		{"an adapter's Wire passed on in undeclared code", merged(fleet, refAdapt,
			map[string]string{"internal/legacy/legacy.go": "package legacy\n\nimport \"github.com/nwverse/persona/server/internal/" +
				"agentref/agentrefadapt\"\n\nvar unwrap = agentrefadapt.Wire\n"}), []string{"app-bridge-call", "layer-declared"}},
		{"an adapter's Wire in a test passes", merged(fleet, refAdapt,
			app("internal/assistant/sample", "", ""), map[string]string{"internal/assistant/sample/sample_test.go": "package sample\n\n" +
				"import (\n\t\"github.com/nwverse/persona/server/internal/agentref\"\n\t\"github.com/nwverse/persona/server/internal/" +
				"agentref/agentrefadapt\"\n)\n\nfunc wire(r agentref.Ref) { _ = agentrefadapt.Wire(r) }\n"}), []string{}},
		{"calls on a core's package variable, chained aliases, index and type method expression", merged(
			pkgFiles("internal/assistant/legacycore", "core",
				"// Parser parses items. The zero Parser is idle.\ntype Parser struct{ parser uint8 }\n\n"+
					"// ParseItem parses an item.\nfunc (p Parser) ParseItem() Parser { return p }\n\n"+
					"// RestoreItem restores an item.\nfunc (p Parser) RestoreItem() Parser { return p }\n\n"+
					"// Describe describes the parser.\nfunc (p Parser) Describe() bool { return false }\n\n"+
					"// Holder wraps a parser. The zero Holder is idle.\ntype Holder struct{ Holder Parser }\n\n"+
					"// Default is a package var.\nvar Default Parser\n\n"+
					"// Holders is a slice package var.\nvar Holders []Holder\n"),
			app("internal/assistant/caller", "\"github.com/nwverse/persona/server/internal/assistant/legacycore\"",
				"var aliasB = aliasA\nvar aliasA = legacycore.Default\n\n"+
					"type fakeParser struct{}\nfunc (fakeParser) ParseItem() {}\n\n"+
					"func call() {\n"+
					"\t_ = legacycore.Default.ParseItem()\n"+
					"\t_ = legacycore.Holders[0].Holder.RestoreItem()\n"+
					"\t_ = aliasB.ParseItem()\n"+
					"\t_ = (*legacycore.Parser).RestoreItem(&legacycore.Default)\n"+
					"\t_ = legacycore.Default.Describe()\n"+
					"\tif aliasA := (fakeParser{}); true { aliasA.ParseItem() }\n"+
					"\t_ = aliasA.ParseItem()\n"+
					"}\n\n"+
					"func shadowed(aliasA fakeParser) { aliasA.ParseItem() }\n"),
			map[string]string{
				"internal/assistant/caller/other.go": "package caller\n\nvar aliasC = aliasB\n\nfunc callFromOtherFile() {\n\t_ = aliasC.ParseItem()\n}\n",
			},
		), []string{"core-exported-field", "core-field-name", "core-package-var", "core-package-var",
			"out-parse-call", "out-parse-call", "out-parse-call", "out-parse-call", "out-parse-call", "out-parse-call"}},
		{"calls on a core's package variable from its adapter pass", merged(
			pkgFiles("internal/assistant/legacycore", "core",
				"// Parser parses items. The zero Parser is idle.\ntype Parser struct{ parser uint8 }\n\n"+
					"// ParseItem parses an item.\nfunc (p Parser) ParseItem() Parser { return p }\n\n"+
					"// Default is a package var.\nvar Default Parser\n"),
			pkgFiles("internal/assistant/legacycore/legacycoreadapt", "adapter",
				"import \"github.com/nwverse/persona/server/internal/assistant/legacycore\"\n\n"+
					"func Parse() legacycore.Parser { return legacycore.Default.ParseItem() }\n"),
		), []string{"core-package-var"}},
		// A call written as a statement drops its results when the parsed declarations say it has some: another
		// core's method, an interface method; one they cannot tell (the standard library's, a name declared both
		// ways) is left alone.
		{"calls written as statements in a core", merged(fleet, core("import \"github.com/nwverse/persona/server/internal/agentref\"\n\n"+
			"// Tag is a tag. The zero Tag is none.\ntype Tag struct{ tag uint8 }\n\n"+
			"// next is what follows a tag.\ntype next interface{ following() Tag }\n\n"+
			"func skip(n next, r agentref.Ref) {\n\tr.IsSame(r)\n\tn.following()\n}\n")),
			[]string{"core-outcome-return", "core-outcome-return"}},
		{"calls the declarations cannot resolve pass", core("import \"strings\"\n\n" +
			"// Tag is a tag. The zero Tag is none.\ntype Tag struct{ tag uint8 }\n\nfunc (t Tag) mark() {}\n\n" +
			"// marker is something marked.\ntype marker interface{ mark() Tag }\n\n" +
			"func keep(m marker, raw string) {\n\tstrings.ToUpper(raw)\n\tm.mark()\n}\n"), []string{}},
		{"a library importing the kit", pkgFiles("internal/lib", "library",
			"import \"github.com/nwverse/persona/server/internal/domainkit/instant\"\n\nvar zero instant.Instant\n"),
			[]string{"layer-library"}},
		// An adapter reads the contract types it names from their declarations: what their methods and funcs take
		// (and, handed out, return) is what an adapter may hand out, or it is a way out for raw values.
		{"a contract interface embedding one that takes raw text, as a parameter", adapt(contract(
			"// Records keeps raw records.\ntype Records interface{ Put(key string) error }\n\n"+
				"// Store is the records and a close.\ntype Store interface {\n\tRecords\n\tClose() error\n}\n"),
			"func Save(w fleetcount.Why, s assistantwire.Store) error { return s.Close() }\n"),
			[]string{"adapter-exported-result"}},
		{"a pointer to a contract interface", adapt(contract(
			"// Records keeps raw records.\ntype Records interface{ Put(key string) error }\n"),
			"func Save(w fleetcount.Why, s *assistantwire.Records) {}\n"), []string{"adapter-exported-result"}},
		{"a contract func type declared in a generated file, as a result", adapt(merged(contract(""), map[string]string{
			"internal/assistantwire/lookup_gen.go": "// Code generated by a case. DO NOT EDIT.\n\npackage assistantwire\n\n" +
				"// Lookup finds raw text.\ntype Lookup func(key string) string\n"}),
			"func Look(w fleetcount.Why) assistantwire.Lookup { return nil }\n"), []string{"adapter-exported-result"}},
		{"a contract type the tree does not declare", adapt(contract(""),
			"func Gone(w fleetcount.Why) assistantwire.Missing { return assistantwire.Missing{} }\n"),
			[]string{"adapter-exported-result"}},
		{"a contract struct holding a standard interface, as a result", adapt(contract("import \"io\"\n\n"+
			"// Upload is a body to send.\ntype Upload struct{ Body io.Reader }\n"),
			"func Up(w fleetcount.Why) assistantwire.Upload { return assistantwire.Upload{} }\n"),
			[]string{"adapter-exported-result"}},
		{"a callback whose result the adapter can write into", adapt(contract(""),
			"func Get(w fleetcount.Why, next func() map[string]string) {}\n"), []string{"adapter-exported-result"}},
		{"contract data and an interface over contracts pass", adapt(contract("import \"time\"\n\n"+
			"// Row is a stored row.\ntype Row struct {\n\tWhy  string\n\tAt   time.Time\n\tTags map[string]string\n}\n\n"+
			"// Rows takes rows.\ntype Rows interface {\n\tPut(r Row) error\n\tLast() (Row, error)\n}\n"),
			"func Put(w fleetcount.Why, rows assistantwire.Rows) error { return rows.Put(assistantwire.Row{}) }\n\n"+
				"func Fill(w fleetcount.Why, r *assistantwire.Row) {}\n\n"+
				"func Rows(w fleetcount.Why) (assistantwire.Rows, []assistantwire.Row) { return nil, nil }\n"), []string{}},
		{"contract types holding any or interface{} are refused as results and parameters", adapt(contract(""+
			"// Bag is a map of untyped values.\ntype Bag map[string]any\n\n"+
			"// Empty is a named empty interface.\ntype Empty interface{}\n\n"+
			"// Wrap holds a slice of any.\ntype Wrap struct { Items []any }\n\n"+
			"// EmbedAny embeds any in an interface.\ntype EmbedAny interface { any }\n\n"+
			"// EmbedEmpty embeds interface{} in an interface.\ntype EmbedEmpty interface { interface{} }\n"),
			"func ReturnBag(w fleetcount.Why) assistantwire.Bag { return nil }\n\n"+
				"func ReturnEmpty(w fleetcount.Why) assistantwire.Empty { return nil }\n\n"+
				"func ReturnWrap(w fleetcount.Why) assistantwire.Wrap { return assistantwire.Wrap{} }\n\n"+
				"func ReturnEmbedAny(w fleetcount.Why) assistantwire.EmbedAny { return nil }\n\n"+
				"func ReturnEmbedEmpty(w fleetcount.Why) assistantwire.EmbedEmpty { return nil }\n\n"+
				"func TakeBag(w fleetcount.Why, b assistantwire.Bag) {}\n\n"+
				"func TakeWrap(w fleetcount.Why, x assistantwire.Wrap) {}\n\n"+
				"func TakeEmbedAny(w fleetcount.Why, e assistantwire.EmbedAny) {}\n\n"+
				"func TakeEmbedEmpty(w fleetcount.Why, e assistantwire.EmbedEmpty) {}\n"),
			[]string{
				"adapter-exported-result", "adapter-exported-result", "adapter-exported-result",
				"adapter-exported-result", "adapter-exported-result", "adapter-exported-result",
				"adapter-exported-result", "adapter-exported-result", "adapter-exported-result",
			}},
		{"contract struct with json.RawMessage and unexported any passes", adapt(contract("import \"encoding/json\"\n\n"+
			"// Envelope holds raw JSON bytes and an unexported any.\ntype Envelope struct {\n\tRaw    json.RawMessage\n\thidden any\n}\n"),
			"func Encode(w fleetcount.Why) assistantwire.Envelope { return assistantwire.Envelope{} }\n\n"+
				"func Decode(w fleetcount.Why, e assistantwire.Envelope) {}\n"), []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, findings, _ := domainCase(t, c.files, []string{"internal/assistantwire"})
			if have := rules(got); !slices.Equal(have, c.want) {
				var msgs []string
				for _, f := range findings {
					msgs = append(msgs, f.String())
				}
				t.Errorf("got %q, want %q:\n%s", have, c.want, strings.Join(msgs, "\n"))
			}
		})
	}
}

// legacyCore is a core that predates the rules (tokenuse, one of the five legacyCores names): two package variables,
// a frozen import of time, and an application package that builds one of its types by literal.
func legacyCore() map[string]string {
	return merged(pkgFiles("internal/tokenuse", "core", "import \"time\"\n\nvar a, b int\n\nfunc since(t time.Time) bool { return t.IsZero() }\n\n"+
		"// Row is a row. The zero Row is none.\ntype Row struct{ row uint8 }\n"),
		app("internal/user", "\t\"github.com/nwverse/persona/server/internal/tokenuse\"\n", "var r = tokenuse.Row{}\n"))
}

// judge runs every rule over files and holds them to the lists' text.
func judge(t *testing.T, files map[string]string, undeclared, edges, baseline string, base *domainrules.Base) domainrules.Verdict {
	t.Helper()
	_, findings, counts := domainCase(t, files, nil)
	lists := domainrules.ParseLists("", undeclared, edges, baseline)
	all := merged(plantedKit(t), files)
	pkgs, err := domainrules.LoadFiles(serverModule, all)
	if err != nil {
		t.Fatal(err)
	}
	return domainrules.Judge(findings, counts, pkgs, lists, base, "")
}

// baseOf is the merge base a case is held to: files measured as TestDomainLayers measures the merge base's tree, the
// lists it had, the files the change moved since, and the struct types those files declared.
func baseOf(t *testing.T, files map[string]string, undeclared, edges, baseline string, moves ...domainrules.Move) *domainrules.Base {
	t.Helper()
	_, findings, counts := domainCase(t, files, nil)
	pkgs, err := domainrules.LoadFiles(serverModule, merged(plantedKit(t), files))
	if err != nil {
		t.Fatal(err)
	}
	structs, err := domainrules.MovedStructs(pkgs, moves)
	if err != nil {
		t.Fatal(err)
	}
	return &domainrules.Base{Measure: domainrules.Measured(findings, counts),
		Lists: domainrules.ParseLists("", undeclared, edges, baseline), Moves: moves, Structs: structs}
}

// failing is the failures that contain want, and whether every failure is one of them.
func failing(v domainrules.Verdict, want ...string) bool {
	if len(v.Failures) != len(want) {
		return false
	}
	for i, w := range want {
		if !strings.Contains(v.Failures[i], w) {
			return false
		}
	}
	return true
}

// The lists hold the legacy code: counts that only fall (with a base, never above the merge base's either), frozen
// imports and frozen undeclared packages, each reporting what can be tidied.
func TestDomainLists(t *testing.T) {
	files := legacyCore()
	const edges = "internal/tokenuse imports time\n"
	const baseline = "internal/tokenuse core-package-var 2\ninternal/tokenuse out-literal 1\n"
	if v := judge(t, files, "", edges, baseline, nil); len(v.Failures)+len(v.Notices) != 0 {
		t.Errorf("the legacy core at its baseline: %q, %q", v.Failures, v.Notices)
	}

	// A rise fails and names the findings; a fall is a notice saying how to lower.
	v := judge(t, files, "", edges, "internal/tokenuse core-package-var 1\ninternal/tokenuse out-literal 1\n", nil)
	if len(v.Failures) != 3 || !strings.Contains(v.Failures[2], "2 now, above its limit (baseline 1)") {
		t.Errorf("a baseline rise: %q", v.Failures)
	}
	v = judge(t, files, "", edges, "internal/tokenuse core-package-var 3\ninternal/tokenuse out-literal 1\n", nil)
	if len(v.Failures) != 0 || len(v.Notices) != 1 || !strings.Contains(v.Notices[0], "lower_baselines.py --only domain-rules") {
		t.Errorf("a count under its baseline: %q, %q", v.Failures, v.Notices)
	}

	// The importer's literal counts against the legacy core it builds.
	v = judge(t, files, "", edges, "internal/tokenuse core-package-var 2\n", nil)
	if len(v.Failures) != 2 || !strings.Contains(v.Failures[0], "RULE out-literal") ||
		!strings.Contains(v.Failures[1], "internal/tokenuse out-literal: 1 now") {
		t.Errorf("an importer literal of a legacy core: %q", v.Failures)
	}

	// With a base, a count may not rise above the merge base's.
	fewer := merged(files, map[string]string{"internal/tokenuse/tokenuse.go": strings.Replace(
		files["internal/tokenuse/tokenuse.go"], "var a, b int", "var a int", 1)})
	v = judge(t, files, "", edges, baseline, baseOf(t, fewer, "", edges, baseline))
	if len(v.Failures) != 3 || !strings.Contains(v.Failures[2], "merge base 1, baseline 2") {
		t.Errorf("a rise above the merge base: %q", v.Failures)
	}

	// A swapped import fails, and the frozen one that left is a notice.
	swapped := merged(files, map[string]string{"internal/tokenuse/tokenuse.go": strings.Replace(files["internal/tokenuse/tokenuse.go"],
		"import \"time\"\n\nvar a, b int\n\nfunc since(t time.Time) bool { return t.IsZero() }\n",
		"import \"os\"\n\nvar a, b int\n\nfunc since(name string) bool { return os.Getenv(name) == \"\" }\n", 1)})
	v = judge(t, swapped, "", edges, baseline, nil)
	if len(v.Failures) != 1 || !strings.Contains(v.Failures[0], "RULE core-import internal/tokenuse/tokenuse.go imports os") ||
		!strings.Contains(v.Failures[0], "\"Domain model\". If the import only moved here with its package and legacy_edges.txt lists it under the old path, python3 scripts/test/name_freezes.py moves carries its line.") ||
		len(v.Notices) != 1 || !strings.Contains(v.Notices[0], "imports time no longer happens") {
		t.Errorf("a swapped legacy import: %q, %q", v.Failures, v.Notices)
	}

	// A rule without a count takes no baseline line.
	v = judge(t, files, "", edges, "internal/tokenuse core-hook 1\n"+baseline, nil)
	if len(v.Failures) != 1 || !strings.Contains(v.Failures[0], "core-hook takes no count") {
		t.Errorf("a strict rule in the baseline: %q", v.Failures)
	}

	// Undeclared packages: a frozen one passes, a new one fails, one that declares now or is gone is a notice.
	fresh := map[string]string{"internal/old/old.go": "package old\n", "internal/fresh/fresh.go": "package fresh\n"}
	v = judge(t, merged(files, fresh), "internal/gone\ninternal/old\ninternal/tokenuse\ninternal/user\ninternal/waiting #77\n", edges, baseline, nil)
	if len(v.Failures) != 1 || !strings.Contains(v.Failures[0], "RULE layer-declared internal/fresh declares no layer") ||
		!strings.Contains(v.Failures[0], "Domain model\". If the package only moved here and undeclared.txt lists its old path, python3 scripts/test/name_freezes.py moves carries its line.") ||
		len(v.Notices) != 4 {
		t.Errorf("frozen undeclared packages: %q, %q", v.Failures, v.Notices)
	}
}

// No change grants itself room: core, seam and outside counts are kept only for the five legacy cores, and with a
// base a count line, an allowance or a frozen name the merge base's lists lack gives nothing and fails.
func TestDomainListsGiveNoNewRoom(t *testing.T) {
	legacy := legacyCore()
	const edges = "internal/tokenuse imports time\n"
	const baseline = "internal/tokenuse core-package-var 2\ninternal/tokenuse out-literal 1\n"

	// A core declared since the rules landed: its findings take no line, base or not.
	newCore := merged(legacy, pkgFiles("internal/zzcore", "core",
		"// Note is a note. The zero Note is none.\ntype Note struct {\n\tTitle string\n\tsize  uint8\n}\n"))
	lines := baseline + "internal/zzcore core-exported-field 1\ninternal/zzcore core-primitive-field 2\n"
	sorted := "internal/tokenuse core-package-var 2\ninternal/tokenuse out-literal 1\ninternal/zzcore core-exported-field 1\n" +
		"internal/zzcore core-primitive-field 2\n"
	if lines != sorted {
		t.Fatal("the case's baseline is out of order")
	}
	lists := domainrules.ParseLists("", "", edges, lines)
	if len(lists.Problems) != 2 || !strings.Contains(lists.Problems[0], "line 3 counts core-exported-field for internal/zzcore: "+
		"core-*, seam-* and out-* counts hold only the cores that predate the rules (internal/assistant/todo/timeline, "+
		"internal/chatsearch, internal/conversationlog, internal/sessionhistory, internal/tokenuse)") {
		t.Errorf("a new core's count lines: %q", lists.Problems)
	}
	v := judge(t, newCore, "", edges, lines, baseOf(t, legacy, "", edges, baseline))
	if !failing(v, "line 3 counts core-exported-field", "line 4 counts core-primitive-field",
		"RULE core-exported-field", "internal/zzcore core-exported-field: 1 now, above its limit (baseline 0)",
		"RULE core-primitive-field", "RULE core-primitive-field",
		"internal/zzcore core-primitive-field: 2 now, above its limit (baseline 0)") {
		t.Errorf("a new core with lines of its own, with a base: %q", v.Failures)
	}

	// An application package's count line it wrote itself holds without a base (the line is all there is), and with
	// one the merge base's count of zero holds it.
	seats := merged(legacy, app("internal/zznewapp", "", "// Seat is a record.\ntype Seat struct{ Name string }\n"))
	own := baseline + "internal/zznewapp app-exported-record 1\n"
	if v := judge(t, seats, "", edges, own, nil); len(v.Failures) != 0 {
		t.Errorf("an application count line without a base: %q", v.Failures)
	}
	v = judge(t, seats, "", edges, own, baseOf(t, legacy, "", edges, baseline))
	if !failing(v, "domain_layers/baseline.txt line 3: internal/zznewapp app-exported-record gives room for 1, more "+
		"than the 0 the merge base's baseline gives: a count's line only falls",
		"RULE app-exported-record internal/zznewapp adds an exported-field record (count 1 > 0)") {
		t.Errorf("an application count line the merge base lacks: %q", v.Failures)
	}

	// A count line raised by hand: the merge base's count holds the code, and the line itself fails, so it gives no
	// room to a later run without a base either.
	raised := "internal/tokenuse core-package-var 5\ninternal/tokenuse out-literal 1\n"
	v = judge(t, legacy, "", edges, raised, baseOf(t, legacy, "", edges, baseline))
	if !failing(v, "domain_layers/baseline.txt line 1: internal/tokenuse core-package-var gives room for 5, more than "+
		"the 2 the merge base's baseline gives") {
		t.Errorf("a count line raised by hand: %q", v.Failures)
	}

	// An allowance the change wrote for its own type: no room, and its line fails.
	withSeat := merged(legacy, app("internal/user", "\t\"github.com/nwverse/persona/server/internal/tokenuse\"\n",
		"var r = tokenuse.Row{}\n\n// Seat is a record.\ntype Seat struct{ Name string }\n"))
	allowed := baseline + "internal/user app-exported-record Seat #13999\n"
	v = judge(t, withSeat, "", edges, allowed, baseOf(t, legacy, "", edges, baseline))
	if !failing(v, "domain_layers/baseline.txt line 3: the allowance for Seat (#13999) is not on the merge base's baseline",
		"RULE app-exported-record internal/user adds an exported-field record (count 1 > 0)") {
		t.Errorf("an allowance the merge base lacks: %q", v.Failures)
	}

	// A frozen name the change wrote: an undeclared package of its own, an import of its own.
	bare := merged(legacy, map[string]string{"internal/zzbare/zzbare.go": "package zzbare\n"})
	v = judge(t, bare, "internal/tokenuse\ninternal/user\ninternal/zzbare\n", edges, baseline,
		baseOf(t, legacy, "internal/tokenuse\ninternal/user\n", edges, baseline))
	if !failing(v, "domain_layers/undeclared.txt line 3: internal/zzbare is not on the merge base's list") {
		t.Errorf("an undeclared package the merge base lacks: %q", v.Failures)
	}
	osImport := merged(legacy, map[string]string{"internal/tokenuse/env.go": "package tokenuse\n\nimport \"os\"\n\n" +
		"func set(name string) bool { return os.Getenv(name) != \"\" }\n"})
	v = judge(t, osImport, "", "internal/tokenuse imports os\n"+edges, baseline, baseOf(t, legacy, "", edges, baseline))
	if !failing(v, "domain_layers/legacy_edges.txt line 1: internal/tokenuse imports os is not on the merge base's list") {
		t.Errorf("a frozen import the merge base lacks: %q", v.Failures)
	}
}

// An allowance is one open PR's room: it names the type the PR adds and counts only while that type is in the
// package, so no other change can spend it. Once the type is on main the count takes it in; with a base, the merge
// base's count holds what it has already, and only an allowance its baseline lists gives room.
func TestDomainAllowances(t *testing.T) {
	legacy := legacyCore()
	files := merged(legacy, app("internal/seats", "", "// Seat is a record.\ntype Seat struct{ Name string }\n"))
	const lines = "internal/tokenuse core-package-var 2\ninternal/tokenuse out-literal 1\n"
	const edges = "internal/tokenuse imports time\n"
	const id = "internal/seats app-exported-record"
	v := judge(t, files, "", edges, lines, nil)
	if len(v.Failures) != 1 || !strings.Contains(v.Failures[0], "RULE app-exported-record internal/seats adds an exported-field record (count 1 > 0)") ||
		!strings.Contains(v.Failures[0], "If its code only moved here, python3 scripts/test/name_freezes.py moves carries its lines.") {
		t.Errorf("a new record with no line: %q", v.Failures)
	}
	v = judge(t, files, "", edges, id+" Seat #4512\n"+lines, nil)
	if len(v.Failures) != 0 || len(v.Notices) != 1 || !strings.Contains(v.Notices[0], "Seat (#4512) is in internal/seats now: take it into the count with python3 scripts/ci/lower_baselines.py --only domain-rules") {
		t.Errorf("the allowed type: %q, %q", v.Failures, v.Notices)
	}
	// The room is the named type's: another change's record does not get it.
	v = judge(t, files, "", edges, id+" Desk #4512\n"+lines, nil)
	if len(v.Failures) != 1 || !strings.Contains(v.Failures[0], "(count 1 > 0)") || len(v.Notices) != 1 ||
		!strings.Contains(v.Notices[0], "internal/seats app-exported-record allows Desk (#4512), not here yet; once a type's PRs have all closed, python3 scripts/test/name_freezes.py pending --write --only domain_layers_baseline drops its line") {
		t.Errorf("another type than the allowed one: %q, %q", v.Failures, v.Notices)
	}
	// With a base: the merge base without the type, whose baseline lists the allowance, leaves the room; one that has
	// the type (the PR merged) holds the count.
	v = judge(t, files, "", edges, id+" Seat #4512\n"+lines, baseOf(t, legacy, "", edges, id+" Seat #4512\n"+lines))
	if len(v.Failures) != 0 {
		t.Errorf("the allowed type, the merge base without it: %q", v.Failures)
	}
	more := merged(files, map[string]string{"internal/seats/desk.go": "package seats\n\n// Desk is another record.\ntype Desk struct{ Name string }\n"})
	landed := id + " 1\n" + id + " Seat #4512\n" + lines
	v = judge(t, more, "", edges, landed, baseOf(t, files, "", edges, landed))
	if len(v.Failures) != 1 || !strings.Contains(v.Failures[0], "(count 2 > 1)") {
		t.Errorf("a record beside an allowed type the merge base has: %q", v.Failures)
	}
	// Taking a landed type into its count (lower_baselines.py) keeps the room the same, so it passes with a base.
	v = judge(t, files, "", edges, id+" 1\n"+lines, baseOf(t, files, "", edges, id+" Seat #4512\n"+lines))
	if len(v.Failures) != 0 {
		t.Errorf("an allowance taken into its count: %q", v.Failures)
	}
	// Only the counts of named types take an allowance.
	lists := domainrules.ParseLists("", "", "", "internal/tokenuse core-package-var Seat #4512\n")
	if len(lists.Problems) != 1 || !strings.Contains(lists.Problems[0], "is an allowance for core-package-var, which takes none") {
		t.Errorf("an allowance for a finding: %q", lists.Problems)
	}
}

// Code that moves carries its lines: name_freezes.py moves (domainrules.Carried) renames a moved package's frozen
// name and counts along git's renames, and with a base the packages files moved between are held to their total at
// the merge base. A move that also adds a record still fails, and so does a package that only claims to have moved.
func TestDomainMoves(t *testing.T) {
	legacy := legacyCore()
	const edges = "internal/tokenuse imports time\n"
	const coreLines = "internal/tokenuse core-package-var 2\ninternal/tokenuse out-literal 1\n"
	old := merged(legacy, map[string]string{
		"internal/iphonectl/a.go": "package iphonectl\n\n// A is a record.\ntype A struct{ Name string }\n",
		"internal/iphonectl/b.go": "package iphonectl\n\n// B is a record.\ntype B struct{ Name string }\n\n// Mode is a mode.\ntype Mode string\n",
	})
	const undeclared = "internal/iphonectl\n"
	baseline := "internal/iphonectl app-exported-record 2\ninternal/iphonectl app-named-primitive 1\n" + coreLines
	moved := func(files map[string]string, to map[string]string) map[string]string {
		out := merged(files)
		for from, dest := range to {
			text := out[from]
			delete(out, from)
			pkg := dest[strings.LastIndex(dest[:strings.LastIndex(dest, "/")], "/")+1 : strings.LastIndex(dest, "/")]
			out[dest] = strings.Replace(text, "package iphonectl", "package "+pkg, 1)
		}
		return out
	}
	carry := func(files map[string]string, moves []domainrules.Move) domainrules.ListTexts {
		_, findings, counts := domainCase(t, files, nil)
		pkgs, err := domainrules.LoadFiles(serverModule, merged(plantedKit(t), files))
		if err != nil {
			t.Fatal(err)
		}
		texts := domainrules.ListTexts{Undeclared: "# frozen\n" + undeclared, Edges: edges, Baseline: "# counts\n" + baseline}
		lists := domainrules.ParseLists("", texts.Undeclared, texts.Edges, texts.Baseline)
		got, err := domainrules.Carried(texts, lists, findings, counts, pkgs, baseOf(t, old, undeclared, edges, baseline, moves...))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	base := func(moves ...domainrules.Move) *domainrules.Base {
		return baseOf(t, old, undeclared, edges, baseline, moves...)
	}

	// A whole package moves: before its lines are carried it fails, and the messages say how they follow it.
	whole := moved(old, map[string]string{"internal/iphonectl/a.go": "internal/modules/phone/iphonectl/a.go",
		"internal/iphonectl/b.go": "internal/modules/phone/iphonectl/b.go"})
	moves := domainrules.Moves([][2]string{{"internal/iphonectl/a.go", "internal/modules/phone/iphonectl/a.go"},
		{"internal/iphonectl/b.go", "internal/modules/phone/iphonectl/b.go"}})
	v := judge(t, whole, undeclared, edges, baseline, base(moves...))
	if !failing(v, "RULE layer-declared internal/modules/phone/iphonectl declares no layer",
		"RULE app-exported-record internal/modules/phone/iphonectl adds an exported-field record (count 2 > 0)",
		"RULE app-named-primitive internal/modules/phone/iphonectl adds a named primitive type (count 1 > 0)") ||
		!strings.Contains(v.Failures[0], "python3 scripts/test/name_freezes.py moves carries its line") {
		t.Errorf("a moved package before its lines are carried: %q", v.Failures)
	}
	got := carry(whole, moves)
	if got.Undeclared != "# frozen\ninternal/modules/phone/iphonectl\n" ||
		got.Baseline != "# counts\ninternal/modules/phone/iphonectl app-exported-record 2\n"+
			"internal/modules/phone/iphonectl app-named-primitive 1\n"+coreLines || got.Edges != edges {
		t.Errorf("the carried lists: %q", got)
	}
	v = judge(t, whole, got.Undeclared, got.Edges, got.Baseline, base(moves...))
	if len(v.Failures) != 0 {
		t.Errorf("a moved package with its lines carried: %q", v.Failures)
	}

	// A move that adds a record: the lines carry what moved, not the new record, and the check fails on it.
	grown := merged(whole, map[string]string{"internal/modules/phone/iphonectl/c.go": "package iphonectl\n\n// C is new.\ntype C struct{ Name string }\n"})
	got = carry(grown, moves)
	if !strings.Contains(got.Baseline, "internal/iphonectl app-exported-record 2\n") {
		t.Errorf("a group that rose keeps its lines: %q", got.Baseline)
	}
	v = judge(t, grown, "internal/modules/phone/iphonectl\n", edges,
		"internal/modules/phone/iphonectl app-exported-record 3\ninternal/modules/phone/iphonectl app-named-primitive 1\n"+coreLines, base(moves...))
	if !failing(v, "domain_layers/baseline.txt line 1: internal/modules/phone/iphonectl app-exported-record gives room for 3, more than the 2",
		"RULE app-exported-record internal/iphonectl, internal/modules/phone/iphonectl add an exported-field record (count 3 > 2 together)",
		"internal/iphonectl, internal/modules/phone/iphonectl app-exported-record: 3 now together, above their 2 at the merge base") {
		t.Errorf("a move that adds a record, its line raised by hand: %q", v.Failures)
	}

	// A split: each package the files went to keeps its own count, and together they hold the merge base's.
	split := moved(old, map[string]string{"internal/iphonectl/a.go": "internal/iphonewire/a.go",
		"internal/iphonectl/b.go": "internal/modules/phone/iphonectl/b.go"})
	splitMoves := domainrules.Moves([][2]string{{"internal/iphonectl/a.go", "internal/iphonewire/a.go"},
		{"internal/iphonectl/b.go", "internal/modules/phone/iphonectl/b.go"}})
	got = carry(split, splitMoves)
	if got.Undeclared != "# frozen\ninternal/iphonewire\ninternal/modules/phone/iphonectl\n" ||
		got.Baseline != "# counts\ninternal/iphonewire app-exported-record 1\ninternal/modules/phone/iphonectl app-exported-record 1\n"+
			"internal/modules/phone/iphonectl app-named-primitive 1\n"+coreLines {
		t.Errorf("the lists carried along a split: %q", got)
	}
	v = judge(t, split, got.Undeclared, got.Edges, got.Baseline, base(splitMoves...))
	if len(v.Failures) != 0 {
		t.Errorf("a split with its lines carried: %q", v.Failures)
	}

	// A package that did not move gets no carried line, and one that only claims a moved package's line fails.
	fresh := merged(old, map[string]string{"internal/zzother/x.go": "package zzother\n\n// X is a record.\ntype X struct{ Name string }\n"})
	if got := carry(fresh, nil); got.Undeclared != "# frozen\n"+undeclared || got.Baseline != "# counts\n"+baseline {
		t.Errorf("no move, nothing carried: %q", got)
	}
	v = judge(t, fresh, "internal/iphonectl\ninternal/zzother\n", edges, baseline+"internal/zzother app-exported-record 1\n", base())
	if !failing(v, "domain_layers/undeclared.txt line 2: internal/zzother is not on the merge base's list",
		"domain_layers/baseline.txt line 5: internal/zzother app-exported-record gives room for 1, more than the 0",
		"RULE app-exported-record internal/zzother adds an exported-field record (count 1 > 0)") {
		t.Errorf("a package that only claims a line: %q", v.Failures)
	}
}

// A move out of a package carries the records it had to export: with a base, in the group of packages files moved
// between, a record that moved from a struct type one of them declared at the merge base with an unexported name or no
// exported field into another (named alike, its fields renamed or not, or with the same fields in a file git renamed)
// counts as carried, less the records the moves unexported the same way, and name_freezes.py moves writes the group's
// lines with it. Only that: a record a moved file adds beside a type it exported, deleted or exported by name only,
// one a function declares, one in a new file that moved from no type, a package's own export, a copy whose original
// stays (under its name, in a function, or renamed in the moved file), a rename within one directory and a record
// outside the group are new and fail, naming it, and a line may rise by no more than was carried, on a second run too.
// A removal gives room as it always did; what the moves unexported does not, and an allowance and the carry do not
// both pay for one type.
func TestDomainMovedExports(t *testing.T) {
	legacy := legacyCore()
	const edges = "internal/tokenuse imports time\n"
	const coreLines = "internal/tokenuse core-package-var 2\ninternal/tokenuse out-literal 1\n"
	const undeclared = "internal/iphonectl\n"
	const baseline = "internal/iphonectl app-exported-record 2\n" + coreLines
	// The root: two records (A, R), the struct types the component will need exported (b, c, E: an unexported name
	// with an exported field, an unexported name and field, no exported field) and one that goes (helper).
	old := merged(legacy, map[string]string{
		"internal/iphonectl/a.go": "package iphonectl\n\n// A is a record.\ntype A struct{ Name string }\n\ntype helper struct{ name string }\n",
		"internal/iphonectl/b.go": "package iphonectl\n\n// R is a record.\ntype R struct{ Code string }\n\ntype b struct{ Name string }\n\n" +
			"type c struct{ code string }\n\n// E has no exported field.\ntype E struct{ e int }\n",
	})
	// part is the component the files move to: an application package, its moved files appended.
	part := func(files map[string]string) map[string]string {
		return merged(app("internal/iphonectl/part", "", ""), files)
	}
	const exportedB = "package part\n\n// R is a record.\ntype R struct{ Code string }\n\n// B was b.\ntype B struct{ Name string }\n\n" +
		"// Cee was c, renamed, its field exported.\ntype Cee struct{ Code string }\n\n// E was E.\ntype E struct{ E int }\n"
	// The moved a.go drops helper and declares a type of its own, which it does not count.
	const movedA = "package part\n\n// A is a record.\ntype A struct{ Name string }\n\ntype w struct{ n int }\n"
	const newD = "\n// D is new.\ntype D struct{ Note string }\n"
	moves := domainrules.Moves([][2]string{{"internal/iphonectl/a.go", "internal/iphonectl/part/a.go"},
		{"internal/iphonectl/b.go", "internal/iphonectl/part/b.go"}})
	tree := func(a, b string, more map[string]string) map[string]string {
		return merged(legacy, part(map[string]string{"internal/iphonectl/part/a.go": a, "internal/iphonectl/part/b.go": b}),
			map[string]string{
				// The root keeps a file, and a test of its own that declares a c: test files declare no record.
				"internal/iphonectl/keep.go":      "package iphonectl\n\nfunc keep() {}\n",
				"internal/iphonectl/keep_test.go": "package iphonectl\n\ntype c struct{ n int }\n",
			}, more)
	}
	base := func(moves ...domainrules.Move) *domainrules.Base {
		return baseOf(t, old, undeclared, edges, baseline, moves...)
	}
	// carry is name_freezes.py moves over the baseline text lines.
	carry := func(files map[string]string, b *domainrules.Base, lines string) string {
		_, findings, counts := domainCase(t, files, nil)
		pkgs, err := domainrules.LoadFiles(serverModule, merged(plantedKit(t), files))
		if err != nil {
			t.Fatal(err)
		}
		texts := domainrules.ListTexts{Undeclared: undeclared, Edges: edges, Baseline: lines}
		lists := domainrules.ParseLists("", texts.Undeclared, texts.Edges, texts.Baseline)
		got, err := domainrules.Carried(texts, lists, findings, counts, pkgs, b)
		if err != nil {
			t.Fatal(err)
		}
		return got.Baseline
	}
	const notice = "internal/iphonectl, internal/iphonectl/part app-exported-record: 3 records the moves exported are carried"
	noticed := func(v domainrules.Verdict, want string) bool {
		return slices.ContainsFunc(v.Notices, func(n string) bool { return strings.Contains(n, want) })
	}
	const carriedLines = "internal/iphonectl/part app-exported-record 5\n" + coreLines

	// The move exports b, c (renamed Cee) and E: the group counts 5 where the merge base counted 2, and 3 of them are
	// carried. Before the lines are carried the component has none; name_freezes.py moves writes them, and then it
	// passes; a second run keeps them.
	moved := tree(movedA, exportedB, nil)
	v := judge(t, moved, undeclared, edges, baseline, base(moves...))
	if !failing(v, "RULE app-exported-record internal/iphonectl/part adds an exported-field record (count 5 > 0)") ||
		strings.Contains(v.Failures[0], "New since") ||
		!noticed(v, notice+": each moved from a struct type these packages declared at the merge base with an "+
			"unexported name or no exported field into another of them, named alike or, in a file git renamed, with the "+
			"same fields: B, Cee, E; so their count and lines may rise by 3 (python3 scripts/test/name_freezes.py moves "+
			"writes the lines)") {
		t.Errorf("a move that exports, before its lines are carried: %q, %q", v.Failures, v.Notices)
	}
	if got := carry(moved, base(moves...), baseline); got != carriedLines {
		t.Errorf("the lines carried along a move that exports: %q", got)
	}
	if got := carry(moved, base(moves...), carriedLines); got != carriedLines {
		t.Errorf("the lines carried a second time: %q", got)
	}
	v = judge(t, moved, undeclared, edges, carriedLines, base(moves...))
	if len(v.Failures) != 0 || !noticed(v, notice) {
		t.Errorf("a move that exports, its lines carried: %q, %q", v.Failures, v.Notices)
	}
	// name_freezes.py moves finds the notice by the words it shares with it.
	script, err := os.ReadFile(filepath.Join("..", "..", "..", "scripts", "test", "name_freezes.py"))
	if err != nil {
		t.Fatal(err)
	}
	if words := "records the moves exported are carried"; !strings.Contains(notice, words) ||
		!strings.Contains(string(script), "CARRIED_EXPORTS = \""+words+"\"") {
		t.Errorf("name_freezes.py's CARRIED_EXPORTS is not the notice's %q", words)
	}
	// A line raised beyond what was carried gives room the merge base did not, and fails.
	v = judge(t, moved, undeclared, edges, "internal/iphonectl/part app-exported-record 6\n"+coreLines, base(moves...))
	if !failing(v, "domain_layers/baseline.txt line 1: internal/iphonectl/part app-exported-record gives room for 6, "+
		"more than the 2 the merge base's baseline gives and the 3 records the moves exported") {
		t.Errorf("a line raised beyond the carried records: %q", v.Failures)
	}
	// Without a base only the lines hold, as before.
	if v := judge(t, moved, undeclared, edges, baseline, nil); !failing(v, "internal/iphonectl/part adds an exported-field record (count 5 > 0)") {
		t.Errorf("a move that exports, without a base: %q", v.Failures)
	}

	// What is still new fails, naming the new record; the lines stay as they were, the merge base's or ones that
	// carried the exported records already.
	const partRose = "RULE app-exported-record internal/iphonectl/part adds an exported-field record (count 6 > 5)"
	renamedF := merged(old, map[string]string{"internal/iphonectl/f.go": "package iphonectl\n\ntype f struct{ name string }\n"})
	ownK := merged(old, map[string]string{"internal/iphonectl/k.go": "package iphonectl\n\ntype kee struct{ Name string }\n"})
	withX := merged(old, map[string]string{"internal/iphonectl/x.go": "package iphonectl\n\ntype xee struct{ Note string }\n"})
	for _, c := range []struct {
		name, rose, fresh string
		files, from       map[string]string
		moves             []domainrules.Move
	}{
		// D has the fields of c, which Cee took, and of R, a record already.
		{"a record the moved file adds beyond what it exported", partRose, "D", tree(movedA, exportedB+
			"\n// D is new.\ntype D struct{ Code string }\n", nil), old, moves},
		// D has the fields of b, which B took by its name.
		{"a record with the fields of a type the moved file exported by name", partRose, "D", tree(movedA, exportedB+
			"\n// D is new.\ntype D struct{ Name string }\n", nil), old, moves},
		// helper is gone from the moved a.go: a type the move deleted carries nothing, nor does A, a record already.
		{"a record a moved file adds where it deleted a type", partRose, "D", tree(movedA+newD, exportedB, nil), old, moves},
		// helper, exported by its name only, is still no record, so D, with helper's fields, is new.
		{"a record beside a type the move exported by name only", partRose, "D", tree(movedA+"\n// Helper was helper.\n"+
			"type Helper struct{ name string }\n\n// D is new.\ntype D struct{ Name string }\n", exportedB, nil), old, moves},
		{"a record a function of a moved file declares", partRose, "D",
			tree(movedA+"\nfunc f() any {\n\t// D is new.\n\ttype D struct{ Name string }\n\treturn D{}\n}\n", exportedB, nil), old, moves},
		{"a record in a new file of the component", partRose, "D", tree(movedA, exportedB, map[string]string{
			"internal/iphonectl/part/d.go": "package part\n" + newD}), old, moves},
		// The moved a.go declares a D that is no record, with helper's fields; the D counted is a new one, in a function.
		{"a record a function declares, named like a type of a moved file", partRose, "D", tree(movedA+"\n// D is no "+
			"record.\ntype D struct{ name string }\n", exportedB, map[string]string{"internal/iphonectl/part/d.go": "package part\n\n" +
			"func g() any {\n\t// D is new.\n\ttype D struct{ Name string }\n\treturn D{}\n}\n"}), old, moves},
		// A file renamed within its directory moved no code out of it: what it exports is new.
		{"a rename within the root beside the move", "RULE app-exported-record internal/iphonectl adds an exported-field " +
			"record (count 1 > 0)", "F", tree(movedA, exportedB, map[string]string{
			"internal/iphonectl/g.go": "package iphonectl\n\n// F was f.\ntype F struct{ Name string }\n"}), renamedF,
			append(domainrules.Moves([][2]string{{"internal/iphonectl/f.go", "internal/iphonectl/g.go"}}), moves...)},
		// A package's own export moved nothing either: kee stays in the root as Kee.
		{"a type the root exports where it is", "RULE app-exported-record internal/iphonectl adds an exported-field " +
			"record (count 1 > 0)", "Kee", tree(movedA, exportedB, map[string]string{
			"internal/iphonectl/k.go": "package iphonectl\n\n// Kee was kee.\ntype Kee struct{ Name string }\n"}), ownK, moves},
		// x.go, renamed within the root, keeps xee's body as xState: a copy, so the component's Xee is new.
		{"a record beside a copy a file renamed within the root keeps", partRose, "Xee", tree(movedA, exportedB, map[string]string{
			"internal/iphonectl/y.go":      "package iphonectl\n\ntype xState struct{ Note string }\n",
			"internal/iphonectl/part/x.go": "package part\n\n// Xee is new.\ntype Xee struct{ Note string }\n"}), withX,
			append(domainrules.Moves([][2]string{{"internal/iphonectl/x.go", "internal/iphonectl/y.go"}}), moves...)},
	} {
		b := baseOf(t, c.from, undeclared, edges, baseline, c.moves...)
		v := judge(t, c.files, undeclared, edges, carriedLines, b)
		if !failing(v, c.rose,
			"RULE app-exported-record internal/iphonectl, internal/iphonectl/part add an exported-field record (count 6 > 5 "+
				"together: 2 at the merge base and 3 records the moves exported)",
			"internal/iphonectl, internal/iphonectl/part app-exported-record: 6 now together, above their 2 at the merge "+
				"base and the 3 records the moves exported (B, Cee, E)") ||
			!strings.Contains(v.Failures[0], "New since the merge base, and no move exported them: "+c.fresh+". If its") ||
			!strings.Contains(v.Failures[1], "New since the merge base, and no move exported them: "+c.fresh+".") {
			t.Errorf("%s: %q", c.name, v.Failures)
		}
		for _, lines := range []string{baseline, carriedLines} {
			if got := carry(c.files, b, lines); got != lines {
				t.Errorf("%s: the lines carried over %q: %q", c.name, lines, got)
			}
		}
	}

	// A copy: the root still declares b, c and E uncounted, so the component's B, Cee and E are new.
	copied := tree(movedA, exportedB, map[string]string{"internal/iphonectl/kept.go": "package iphonectl\n\ntype b struct{ Name string }\n\n" +
		"type c struct{ code string }\n\n// E has no exported field.\ntype E struct{ e int }\n"})
	v = judge(t, copied, undeclared, edges, carriedLines, base(moves...))
	if len(v.Failures) != 3 || !strings.Contains(v.Failures[0], "gives room for 5, more than the 2 the merge base's baseline gives:") ||
		!strings.Contains(v.Failures[1], "(count 5 > 2 together). ") ||
		!strings.Contains(v.Failures[1], "New since the merge base, and no move exported them: B, Cee, E.") || noticed(v, "are carried") {
		t.Errorf("a copy: %q, %q", v.Failures, v.Notices)
	}
	// An alias declares no type: the b the root had as one was no struct type the move exported, so B is new.
	aliased := merged(old, map[string]string{"internal/iphonectl/b.go": strings.Replace(old["internal/iphonectl/b.go"],
		"type b struct", "type b = struct", 1)})
	v = judge(t, moved, undeclared, edges, carriedLines, baseOf(t, aliased, undeclared, edges, baseline, moves...))
	if !failing(v, "gives room for 5, more than the 2 the merge base's baseline gives and the 2 records the moves exported",
		"(count 5 > 4 together: 2 at the merge base and 2 records the moves exported)", "(Cee, E)") ||
		!strings.Contains(v.Failures[1], "no move exported them: B.") {
		t.Errorf("an alias the root had: %q", v.Failures)
	}
	// A copy the moved file keeps under another name, or a function keeps with b's fields, leaves b where it was: the B
	// beside it is new, whatever its fields. A function's type of that name with other fields is no copy.
	bCopied := strings.Replace(exportedB, "type B struct{ Name string }", "type bState struct{ Name string }\n\n// B is new.\n"+
		"type B struct{ Token, Secret string }", 1)
	keepB := func(body string) map[string]string {
		return map[string]string{"internal/iphonectl/keep.go": "package iphonectl\n\nfunc keep() any {\n\t" + body + "\n\treturn b{}\n}\n"}
	}
	for _, c := range []struct {
		name  string
		files map[string]string
		fresh string
	}{
		{"a copy the moved file keeps renamed", tree(movedA, bCopied, nil), "B"},
		{"a copy the moved file keeps renamed, and a record with its fields",
			tree(movedA, strings.Replace(bCopied, "type B struct{ Token, Secret string }", "type Label struct{ Name string }", 1), nil), "Label"},
		{"a copy a function keeps", tree(movedA, exportedB, keepB("type b struct{ Name string }")), "B"},
	} {
		v := judge(t, c.files, undeclared, edges, carriedLines, base(moves...))
		if !failing(v, "gives room for 5, more than the 2 the merge base's baseline gives and the 2 records the moves exported",
			"(count 5 > 4 together: 2 at the merge base and 2 records the moves exported)", "(Cee, E)") ||
			!strings.Contains(v.Failures[1], "no move exported them: "+c.fresh+".") {
			t.Errorf("%s: %q", c.name, v.Failures)
		}
	}
	// What moved is carried however its fields were renamed: B with its field renamed, E with one added, a pair renamed
	// with its fields in another order; and C, named like c, in a file git does not see as renamed or in the other
	// moved file.
	paired := merged(old, map[string]string{"internal/iphonectl/b.go": old["internal/iphonectl/b.go"] + "\ntype pair struct{ y, x int }\n"})
	for _, c := range []struct {
		name, a, b, lines string
		more, from        map[string]string
		carried           string
	}{
		{"fields renamed or added", movedA, strings.NewReplacer("B struct{ Name string }", "B struct{ Title string }",
			"E struct{ E int }", "E struct{ E, F int }").Replace(exportedB), carriedLines, nil, old, "B, Cee, E"},
		{"fields in another order", movedA, exportedB + "\n// Couple was pair.\ntype Couple struct{ X, Y int }\n",
			"internal/iphonectl/part app-exported-record 6\n" + coreLines, nil, paired, "B, Cee, Couple, E"},
		{"a type that moved to a new file", movedA, strings.Replace(exportedB, "// Cee was c, renamed, its field exported.\n"+
			"type Cee struct{ Code string }\n", "", 1), carriedLines, map[string]string{
			"internal/iphonectl/part/c.go": "package part\n\n// C was c.\ntype C struct{ Code string }\n"}, old, "B, C, E"},
		{"a type that moved to the other moved file", movedA + "\n// C was c, in b.go.\ntype C struct{ Code string }\n",
			strings.Replace(exportedB, "type Cee struct{ Code string }", "type unrelated struct{ n int }", 1), carriedLines, nil, old, "B, C, E"},
		{"a function's type named like b, with other fields", movedA, exportedB, carriedLines,
			keepB("type b struct{ n int }"), old, "B, Cee, E"},
	} {
		files := tree(c.a, c.b, c.more)
		b := baseOf(t, c.from, undeclared, edges, baseline, moves...)
		v := judge(t, files, undeclared, edges, c.lines, b)
		if len(v.Failures) != 0 || !noticed(v, "are carried: each moved from") || !noticed(v, "fields: "+c.carried+"; so") {
			t.Errorf("%s: %q, %q", c.name, v.Failures, v.Notices)
		}
		if got := carry(files, b, baseline); got != c.lines {
			t.Errorf("%s: the lines carried: %q", c.name, got)
		}
	}
	// A move into an adapter, which counts no records (and fails on its own rules), carries none.
	wireMoves := domainrules.Moves([][2]string{{"internal/iphonectl/b.go", "internal/iphonectl/wire/b.go"}})
	wired := merged(legacy, pkgFiles("internal/iphonectl/wire", "adapter", ""), map[string]string{
		"internal/iphonectl/a.go":      old["internal/iphonectl/a.go"],
		"internal/iphonectl/wire/b.go": strings.Replace(exportedB, "package part", "package wire", 1)})
	if v := judge(t, wired, undeclared, edges, baseline, base(wireMoves...)); noticed(v, "are carried") ||
		slices.ContainsFunc(v.Failures, func(f string) bool { return strings.Contains(f, "app-exported-record") }) {
		t.Errorf("a move into an adapter: %q, %q", v.Failures, v.Notices)
	}
	// Lines below the group's count keep it when the moves exported nothing, as they did: a.go moves alone.
	aMoves := domainrules.Moves([][2]string{{"internal/iphonectl/a.go", "internal/iphonectl/part/a.go"}})
	aMoved := merged(legacy, part(map[string]string{"internal/iphonectl/part/a.go": movedA}),
		map[string]string{"internal/iphonectl/b.go": old["internal/iphonectl/b.go"]})
	if low := "internal/iphonectl app-exported-record 1\n" + coreLines; carry(aMoved, base(aMoves...), low) != low {
		t.Errorf("lines below the count, nothing exported: %q", carry(aMoved, base(aMoves...), low))
	}

	// A record outside the group fails as it did: the moves carry nothing into another package.
	outside := tree(movedA, exportedB, map[string]string{"internal/user/x.go": "package user\n\n// X is new.\ntype X struct{ Name string }\n"})
	v = judge(t, outside, undeclared, edges, carriedLines, base(moves...))
	if !failing(v, "RULE app-exported-record internal/user adds an exported-field record (count 1 > 0)") || !noticed(v, notice) {
		t.Errorf("a record outside the moves' group: %q, %q", v.Failures, v.Notices)
	}
	// Only the group's records at the merge base are not carried: a B another package counted there is no matter.
	userB := map[string]string{"internal/user/b.go": "package user\n\n// B is the user's.\ntype B struct{ Name string }\n"}
	const userLine = "internal/user app-exported-record 1\n"
	v = judge(t, tree(movedA, exportedB, userB), undeclared, edges, carriedLines+userLine,
		baseOf(t, merged(old, userB), undeclared, edges, baseline+userLine, moves...))
	if len(v.Failures) != 0 || !noticed(v, notice) {
		t.Errorf("a record named like another package's: %q, %q", v.Failures, v.Notices)
	}
	// Another count of the group that rises names no records.
	v = judge(t, tree(movedA, exportedB+newD+"\n// K is new.\ntype K string\n", nil), undeclared, edges, carriedLines, base(moves...))
	named := slices.IndexFunc(v.Failures, func(f string) bool { return strings.Contains(f, "RULE app-named-primitive") })
	if named < 0 || slices.ContainsFunc(v.Failures, func(f string) bool {
		return strings.Contains(f, "app-named-primitive") && strings.Contains(f, "New since")
	}) {
		t.Errorf("a named primitive beside a new record: %q", v.Failures)
	}

	// Only a record the merge base counted is not carried: one named like a named primitive the root keeps still is,
	// with fields added.
	const kind = "package iphonectl\n\n// Kind is a name.\ntype Kind string\n"
	kindLines := "internal/iphonectl app-named-primitive 1\n" + coreLines
	kindMoves := domainrules.Moves([][2]string{{"internal/iphonectl/b.go", "internal/iphonectl/part/b.go"}})
	kindBase := baseOf(t, merged(legacy, map[string]string{"internal/iphonectl/k.go": kind,
		"internal/iphonectl/b.go": "package iphonectl\n\ntype kind struct{ N int }\n"}), undeclared, edges, kindLines, kindMoves...)
	v = judge(t, merged(legacy, part(map[string]string{"internal/iphonectl/part/b.go": "package part\n\n// Kind was kind.\n" +
		"type Kind struct{ N, M int }\n"}), map[string]string{"internal/iphonectl/k.go": kind}), undeclared, edges,
		"internal/iphonectl app-named-primitive 1\ninternal/iphonectl/part app-exported-record 1\n"+coreLines, kindBase)
	if len(v.Failures) != 0 {
		t.Errorf("a record named like a named primitive the root keeps: %q", v.Failures)
	}

	// The carry is the moves' net rise: a record they unexported (A moved as a, or renamed aRow with its fields) takes
	// one off, so it makes no room for a new record, and name_freezes.py moves writes no room for one either, on a
	// second run too.
	partD := map[string]string{"internal/iphonectl/part/d.go": "package part\n" + newD}
	const unexportedLines = "internal/iphonectl/part app-exported-record 4\n" + coreLines
	for _, unexported := range []string{"a", "aRow"} {
		movedAUnexported := "package part\n\ntype " + unexported + " struct{ Name string }\n\ntype w struct{ n int }\n"
		files := tree(movedAUnexported, exportedB, nil)
		if got := carry(files, base(moves...), baseline); got != unexportedLines {
			t.Errorf("A as %s: the lines carried: %q", unexported, got)
		}
		v := judge(t, files, undeclared, edges, unexportedLines, base(moves...))
		if len(v.Failures) != 0 || !noticed(v, "fields: B, Cee, E; less the 1 records they unexported, moved the other way: "+
			"A; so their count and lines may rise by 2 (") {
			t.Errorf("A as %s: %q, %q", unexported, v.Failures, v.Notices)
		}
		withD := tree(movedAUnexported, exportedB, partD)
		v = judge(t, withD, undeclared, edges, unexportedLines, base(moves...))
		if !failing(v, "internal/iphonectl/part adds an exported-field record (count 5 > 4)",
			"(count 5 > 4 together: 2 at the merge base and 2 the moves carried, 3 records they exported, less 1 they "+
				"unexported). ",
			"5 now together, above their 2 at the merge base and the 2 the moves carried, 3 records "+
				"they exported (B, Cee, E), less 1 they unexported (A):") ||
			!strings.Contains(v.Failures[0], "New since the merge base, and no move exported them: D. If its") ||
			!strings.Contains(v.Failures[1], "New since the merge base, and no move exported them: D.") {
			t.Errorf("A as %s, and a new record: %q", unexported, v.Failures)
		}
		for _, lines := range []string{baseline, unexportedLines} {
			if got := carry(withD, base(moves...), lines); got != lines {
				t.Errorf("A as %s, and a new record: the lines carried over %q: %q", unexported, lines, got)
			}
		}
	}
	// It never falls below zero: moves that unexport more than they export (A and R, against helper) are held as before,
	// so a new record takes the room what they unexported made, as a removal's.
	lessFiles := merged(legacy, part(map[string]string{
		"internal/iphonectl/part/a.go": "package part\n\ntype a struct{ Name string }\n\n// Helper was helper.\ntype Helper struct{ Name string }\n",
		"internal/iphonectl/part/b.go": "package part\n\ntype r struct{ Code string }\n\ntype b struct{ Name string }\n\n" +
			"type c struct{ code string }\n\n// E has no exported field.\ntype E struct{ e int }\n" + newD,
	}))
	const lessLines = "internal/iphonectl/part app-exported-record 2\n" + coreLines
	if got := carry(lessFiles, base(moves...), baseline); got != lessLines {
		t.Errorf("moves that unexport more than they export: the lines carried: %q", got)
	}
	if v := judge(t, lessFiles, undeclared, edges, lessLines, base(moves...)); len(v.Failures) != 0 ||
		!noticed(v, "fields: Helper; less the 2 records they unexported, moved the other way: A, R; so their count and "+
			"lines may rise by 0 (") {
		t.Errorf("moves that unexport more than they export: %q, %q", v.Failures, v.Notices)
	}
	// A removal still makes room: A goes, and the a the root had beside it moves as it was, so A was not unexported.
	withA := merged(old, map[string]string{"internal/iphonectl/a.go": old["internal/iphonectl/a.go"] + "\ntype a struct{ n int }\n"})
	if v := judge(t, tree("package part\n\ntype a struct{ n int }\n", exportedB, partD), undeclared, edges, carriedLines,
		baseOf(t, withA, undeclared, edges, baseline, moves...)); len(v.Failures) != 0 || !noticed(v, "fields: B, Cee, E; so") {
		t.Errorf("a removal beside a move: %q, %q", v.Failures, v.Notices)
	}

	// An allowance and the carry do not both pay for one type: the merge base allows B (#999), which the move exports.
	// name_freezes.py moves takes the allowance into the count; lines that keep it beside the carried count, and a new
	// record, fail.
	const allowB = "internal/iphonectl app-exported-record B #999\n"
	allowBase := baseOf(t, old, undeclared, edges, "internal/iphonectl app-exported-record 2\n"+allowB+coreLines, moves...)
	if got := carry(moved, allowBase, "internal/iphonectl app-exported-record 2\n"+allowB+coreLines); got != carriedLines {
		t.Errorf("an allowance for a type the move exports: the lines carried: %q", got)
	}
	if v := judge(t, moved, undeclared, edges, carriedLines, allowBase); len(v.Failures) != 0 {
		t.Errorf("an allowance for a type the move exports, its lines carried: %q", v.Failures)
	}
	movedD := tree(movedA, exportedB, partD)
	v = judge(t, movedD, undeclared, edges, carriedLines, allowBase)
	if !failing(v, "(count 6 > 5)", "(count 6 > 5 together: 2 at the merge base and 3 records the moves exported)", "6 now together") {
		t.Errorf("an allowance for a type the move exports, and a new record: %q", v.Failures)
	}
	keptAllowance := "internal/iphonectl/part app-exported-record 5\ninternal/iphonectl/part app-exported-record B #999\n" + coreLines
	v = judge(t, movedD, undeclared, edges, keptAllowance, allowBase)
	if !failing(v, "gives room for 6, more than the 3 the merge base's baseline gives and the 2 the moves carried, 3 records "+
		"they exported, 1 of them allowed already:", "(count 6 > 5 together: 3 at the merge base and 2 the moves carried, 3 "+
		"records they exported, 1 of them allowed already)", "6 now together") {
		t.Errorf("an allowance kept beside the carried count, and a new record: %q", v.Failures)
	}

	// What the merge gate reads (Base.Carries, through TestDomainCarry): each group the moves connect, the rise
	// TestDomainLayers lets its record lines take over the merge base's, and its count and the most it may count.
	// Lines that take the rise pass, one more gives more room than the merge base's and fails; a new record adds
	// nothing to the rise and takes the count past what it may be, as it fails TestDomainLayers; what the moves
	// unexported takes one off; and an exported record the merge base allows already is not carried again.
	carries := func(files map[string]string, b *domainrules.Base, lines string) []domainrules.GroupCarry {
		t.Helper()
		_, findings, counts := domainCase(t, files, nil)
		pkgs, err := domainrules.LoadFiles(serverModule, merged(plantedKit(t), files))
		if err != nil {
			t.Fatal(err)
		}
		lists := domainrules.ParseLists("", undeclared, edges, lines)
		got, err := b.Carries(domainrules.Measured(findings, counts), pkgs, lists)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	failingWith := func(v domainrules.Verdict, text string) bool {
		return slices.ContainsFunc(v.Failures, func(f string) bool { return strings.Contains(f, text) })
	}
	group := []string{"internal/iphonectl", "internal/iphonectl/part"}
	exported := []string{"B", "Cee", "E"}
	const zed = "internal/iphonectl app-exported-record Zed #7\n"
	const zedPart = "internal/iphonectl/part app-exported-record Zed #7\n"
	zedBase := baseOf(t, old, undeclared, edges, "internal/iphonectl app-exported-record 2\n"+zed+coreLines, moves...)
	const zedLines = "internal/iphonectl/part app-exported-record 5\n" + zedPart + coreLines
	zedMoved := merged(moved, map[string]string{"internal/iphonectl/part/z.go": "package part\n\n// Zed is an open PR's.\n" +
		"type Zed struct{ Name string }\n"})
	unexportedA := tree("package part\n\ntype a struct{ Name string }\n\ntype w struct{ n int }\n", exportedB, nil)
	const kay = "internal/iphonectl app-named-primitive Kay #8\n"
	const kayLines = "internal/iphonectl/part app-exported-record 5\n" + zedPart +
		"internal/iphonectl/part app-named-primitive Kay #8\n" + coreLines
	kayMoved := merged(zedMoved, map[string]string{"internal/iphonectl/part/k.go": "package part\n\n// Kay is an open PR's.\n" +
		"type Kay string\n"})
	for _, c := range []struct {
		name  string
		files map[string]string
		base  *domainrules.Base
		lines string // the lists now
		then  int    // the merge base's record lines in the group: count lines and one for each allowance
		want  domainrules.GroupCarry
	}{
		{"a move that exports", moved, base(moves...), carriedLines, 2,
			domainrules.GroupCarry{Packages: group, Rise: 3, Exported: exported, Count: 5, Held: 5}},
		{"a move and a new record", movedD, base(moves...), carriedLines, 2,
			domainrules.GroupCarry{Packages: group, Rise: 3, Exported: exported, Count: 6, Held: 5, New: []string{"D"}}},
		{"a move that unexports one", unexportedA, base(moves...), unexportedLines, 2, domainrules.GroupCarry{
			Packages: group, Rise: 2, Exported: exported, Unexported: []string{"A"}, Count: 4, Held: 4}},
		{"an allowance for an exported record", moved, allowBase, carriedLines, 3,
			domainrules.GroupCarry{Packages: group, Rise: 2, Exported: exported, Paid: []string{"B"}, Count: 5, Held: 5}},
		{"an allowance for an exported record, kept", movedD, allowBase, keptAllowance, 3, domainrules.GroupCarry{
			Packages: group, Rise: 2, Exported: exported, Paid: []string{"B"}, Count: 6, Held: 5, New: []string{"D"}}},
		{"a move that exports nothing", aMoved, base(aMoves...), baseline, 2,
			domainrules.GroupCarry{Packages: group, Count: 2, Held: 2}},
		// An allowance whose type is in neither tree gives the lines room, and the count none.
		{"a waiting allowance", moved, zedBase, zedLines, 3,
			domainrules.GroupCarry{Packages: group, Rise: 3, Exported: exported, Count: 5, Held: 5}},
		// One whose type the merge adds (an open PR's, landing) lets the count take it: Zed is new, and allowed.
		{"a waiting allowance whose type the merge adds", zedMoved, zedBase, zedLines, 3, domainrules.GroupCarry{
			Packages: group, Rise: 3, Exported: exported, Count: 6, Held: 6, New: []string{"Zed"}}},
		// So does one the merge base keeps for a package of the group other than its first, before that package exists.
		{"a waiting allowance of another package of the group", zedMoved, baseOf(t, old, undeclared, edges,
			"internal/iphonectl app-exported-record 2\n"+zedPart+coreLines, moves...), zedLines, 3, domainrules.GroupCarry{
			Packages: group, Rise: 3, Exported: exported, Count: 6, Held: 6, New: []string{"Zed"}}},
		// An allowance of another rule gives the count no room: Kay, a named primitive the merge adds, takes its own.
		{"a waiting allowance of another rule", kayMoved, baseOf(t, old, undeclared, edges,
			"internal/iphonectl app-exported-record 2\n"+zed+kay+coreLines, moves...), kayLines, 3, domainrules.GroupCarry{
			Packages: group, Rise: 3, Exported: exported, Count: 6, Held: 6, New: []string{"Zed"}}},
	} {
		got := carries(c.files, c.base, c.lines)
		if len(got) != 1 || !slices.Equal(got[0].Packages, c.want.Packages) || got[0].Rise != c.want.Rise ||
			!slices.Equal(got[0].Exported, c.want.Exported) || !slices.Equal(got[0].Paid, c.want.Paid) ||
			!slices.Equal(got[0].Unexported, c.want.Unexported) || got[0].Count != c.want.Count ||
			got[0].Held != c.want.Held || !slices.Equal(got[0].New, c.want.New) {
			t.Errorf("%s: carries %+v, want %+v", c.name, got, c.want)
			continue
		}
		v := judge(t, c.files, undeclared, edges, c.lines, c.base)
		if failingWith(v, "now together, above") != (c.want.Count > c.want.Held) {
			t.Errorf("%s: TestDomainLayers on the count: %q", c.name, v.Failures)
		}
		for n, fails := range map[int]bool{c.then + c.want.Rise: false, c.then + c.want.Rise + 1: true} {
			lines := "internal/iphonectl/part app-exported-record " + strconv.Itoa(n) + "\n" + coreLines
			if v := judge(t, c.files, undeclared, edges, lines, c.base); failingWith(v, "gives room for") != fails {
				t.Errorf("%s: lines that give room for %d: %q", c.name, n, v.Failures)
			}
		}
	}
	// Two moves that connect no packages are two groups, each with its own rise, count and allowances.
	userMoves := append(domainrules.Moves([][2]string{{"internal/user/user.go", "internal/user/sub/user.go"}}), moves...)
	userMoved := merged(movedD, map[string]string{"internal/user/sub/user.go": legacy["internal/user/user.go"]})
	delete(userMoved, "internal/user/user.go")
	userBase := baseOf(t, old, undeclared, edges, "internal/iphonectl app-exported-record 2\n"+allowB+coreLines, userMoves...)
	if got := carries(userMoved, userBase, keptAllowance); len(got) != 2 || got[0].Rise != 2 || got[0].Held != 5 ||
		!slices.Equal(got[1].Packages, []string{"internal/user", "internal/user/sub"}) || got[1].Rise != 0 ||
		got[1].Count != 0 || got[1].Held != 0 {
		t.Errorf("two groups: %+v", got)
	}

	// Lists that fail as they read carry nothing: an allowance repeated would be two in Held, one record's room twice.
	zedPkgs, err := domainrules.LoadFiles(serverModule, merged(plantedKit(t), zedMoved))
	if err != nil {
		t.Fatal(err)
	}
	_, zedFindings, zedCounts := domainCase(t, zedMoved, nil)
	zedNow := domainrules.Measured(zedFindings, zedCounts)
	twice := strings.Replace(zedLines, zedPart, zedPart+zedPart, 1)
	if _, err := zedBase.Carries(zedNow, zedPkgs, domainrules.ParseLists("", undeclared, edges, twice)); err == nil ||
		!strings.Contains(err.Error(), "line 3 repeats internal/iphonectl/part app-exported-record Zed (line 2)") ||
		!failingWith(judge(t, zedMoved, undeclared, edges, twice, zedBase), "repeats") {
		t.Errorf("a repeated allowance: %v", err)
	}
	twiceBase := baseOf(t, old, undeclared, edges, "internal/iphonectl app-exported-record 2\n"+zed+zed+coreLines, moves...)
	if _, err := twiceBase.Carries(zedNow, zedPkgs, domainrules.ParseLists("", undeclared, edges, zedLines)); err == nil ||
		!strings.Contains(err.Error(), "the merge base's domain_layers/baseline.txt: line 3 repeats") {
		t.Errorf("a repeated allowance at the merge base: %v", err)
	}

	// TestDomainCarry's files: the group's packages at the merge base and now, each with its baseline, and the renames
	// in; carry.txt out.
	dir := t.TempDir()
	write := func(side string, files map[string]string, lines string) {
		files = merged(files, map[string]string{"internal/archguard/testdata/domain_layers/baseline.txt": lines})
		for rel, text := range files {
			if !strings.HasPrefix(rel, "internal/iphonectl/") && !strings.HasPrefix(rel, "internal/archguard/") {
				continue
			}
			path := filepath.Join(dir, side, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	write("base", old, "internal/iphonectl app-exported-record 2\n"+allowB+coreLines)
	write("merged", movedD, carriedLines)
	renames := "internal/iphonectl/a.go\tinternal/iphonectl/part/a.go\n" +
		"internal/iphonectl/b.go\tinternal/iphonectl/part/b.go\n"
	if err := os.WriteFile(filepath.Join(dir, "renames"), []byte(renames), 0o644); err != nil {
		t.Fatal(err)
	}
	written := func(lists domainrules.Lists) string {
		t.Helper()
		if err := writeDomainCarry(dir, lists); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "carry.txt"))
		if err != nil {
			t.Fatal(err)
		}
		return string(got)
	}
	const packages = `{"packages":["internal/iphonectl","internal/iphonectl/part"],`
	if got := written(domainrules.Lists{}); got != packages+`"rise":2,"exported":["B","Cee","E"],"paid":["B"],`+
		`"unexported":[],"count":6,"held":5,"new":["D"]}`+"\n" {
		t.Errorf("carry.txt: %q", got)
	}
	// The trusted lists' contracts count no records: the root as a contract counted none at the merge base, so the
	// move exported A and R too.
	if got := written(domainrules.Lists{Contracts: []string{"internal/iphonectl"}}); got != packages+`"rise":4,`+
		`"exported":["A","B","Cee","E","R"],"paid":["B"],"unexported":[],"count":6,"held":5,"new":["D"]}`+"\n" {
		t.Errorf("carry.txt, the root a contract: %q", got)
	}
	// A merged baseline that repeats a line fails the run, so the gate stops (exit 2) rather than count it twice.
	write("merged", movedD, carriedLines+"internal/tokenuse out-literal 1\n")
	if err := writeDomainCarry(dir, domainrules.Lists{}); err == nil || !strings.Contains(err.Error(), "repeats") {
		t.Errorf("a merged baseline that repeats a line: %v", err)
	}
}

// git's renames as TestDomainLayers and scripts/ci/changed_ratchets.py read them: -z output, a path outside ASCII as
// it is, only renames under server/. The files the change touched are read from -z output too, a path with a space,
// tab or byte outside ASCII whole.
func TestDomainRenames(t *testing.T) {
	out := "M\x00server/a.go\x00R100\x00server/internal/x/\u00e9.go\x00server/internal/y/\u00e9.go\x00R087\x00web/a.ts\x00" +
		"server/b.go\x00C100\x00server/c.go\x00server/d.go\x00A\x00server/e.go\x00R100\x00server/f g.go\x00server/h/f g.go\x00"
	want := [][2]string{{"internal/x/\u00e9.go", "internal/y/\u00e9.go"}, {"f g.go", "h/f g.go"}}
	if got := domainRenames(out); !slices.Equal(got, want) {
		t.Errorf("domainRenames: %q, want %q", got, want)
	}
	paths := []string{"server/a b.go", "server/t\tab.go", "server/\u00e9.go", "server/\"q\".go"}
	if got := domainPaths(strings.Join(paths, "\x00") + "\x00"); !slices.Equal(got, paths) {
		t.Errorf("domainPaths: %q, want %q", got, paths)
	}
}

// The lists' format, and lowering: counts fall to the tree's, an allowance whose type landed is taken into its count,
// one still waiting stays, and a count gone to zero leaves; no limit rises.
func TestDomainListFormat(t *testing.T) {
	for _, c := range []struct{ baseline, problem string }{
		{"b app-bridge-call 1\na app-bridge-call 1\n", "line 2 (a app-bridge-call) is out of order"},
		{"a app-bridge-call 1\na app-bridge-call 2\n", "line 2 repeats a app-bridge-call (line 1)"},
		{"internal/zzcore core-any 1\n", "line 1 counts core-any for internal/zzcore: core-*, seam-* and out-* counts hold only"},
		{"internal/zzseam seam-any 1\n", "line 1 counts seam-any for internal/zzseam"},
		{"internal/zzapp out-wire-ref 1\n", "line 1 counts out-wire-ref for internal/zzapp"},
		{"a app-exported-record B #1\na app-exported-record A #2\n", "line 2 (a app-exported-record) is out of order"},
		{"a app-exported-record A #1\na app-exported-record 2\n", "line 2 (a app-exported-record) is out of order"},
		{"a app-exported-record A #1\na app-exported-record A #2\n", "line 2 repeats a app-exported-record A (line 1)"},
		{"a no-such-rule 1\n", "line 1 names no rule: no-such-rule"},
		{"a core-any one\n", "line 1 is neither <key> <rule> <count> nor an allowance"},
		{"a core-any 4 #12\n", "line 1 is neither <key> <rule> <count> nor an allowance"},
		{"a app-exported-record Seat\n", "line 1 is neither <key> <rule> <count> nor an allowance"},
		{"a app-exported-record Seat 12\n", "line 1 is neither <key> <rule> <count> nor an allowance"},
	} {
		lists := domainrules.ParseLists("", "", "", c.baseline)
		if !slices.ContainsFunc(lists.Problems, func(p string) bool { return strings.Contains(p, c.problem) }) {
			t.Errorf("%q: problems %q, want %q", c.baseline, lists.Problems, c.problem)
		}
	}
	lists := domainrules.ParseLists("", "b\na\n", "", "")
	if len(lists.Problems) != 1 || !strings.Contains(lists.Problems[0], "line 2 (a) is out of order") {
		t.Errorf("an unsorted freeze list: %q", lists.Problems)
	}
	const text = "# header\n\na app-bridge-call 3\na app-lifecycle-write 2\nb app-exported-record 4\nb app-exported-record Landed #12\n" +
		"b app-exported-record Waiting #13 #15\nc app-bridge-call 1\nd app-named-primitive Fresh #14\ne app-named-primitive 2\n" +
		"e app-named-primitive Early #16\n"
	m := domainrules.Measure{
		Counts: map[string]int{"a app-bridge-call": 2, "a app-lifecycle-write": 5, "b app-exported-record": 5,
			"d app-named-primitive": 1, "e app-named-primitive": 2},
		Names: map[string]map[string]bool{"b app-exported-record": {"Landed": true, "Other": true},
			"d app-named-primitive": {"Fresh": true}, "e app-named-primitive": {"Early": true, "Kept": true}},
	}
	lists = domainrules.ParseLists("", "", "", text)
	if len(lists.Problems) != 0 {
		t.Fatalf("problems: %q", lists.Problems)
	}
	want := "# header\na app-bridge-call 2\na app-lifecycle-write 2\nb app-exported-record 5\nb app-exported-record Waiting #13 #15\n" +
		"d app-named-primitive 1\ne app-named-primitive 2\n"
	if lowered := lists.Baseline.Lowered(text, m); lowered != want {
		t.Errorf("Lowered = %q, want %q", lowered, want)
	}
}

// The hook checks one package: its own findings and the ones its importers' code counts against it, never another
// package's.
func TestDomainHookScope(t *testing.T) {
	all := merged(plantedKit(t), plantedFiles(t))
	pkgs, err := domainrules.LoadFiles(serverModule, all)
	if err != nil {
		t.Fatal(err)
	}
	idx := domainrules.NewIndex(serverModule, pkgs, plantedContracts).WithBareIDs(plantedBareIDs)
	for _, c := range []struct {
		scope string
		want  []string // the rules of its failures, sorted
	}{
		{"internal/assistant/hookless", []string{"core-hook"}},
		{"internal/assistant/inbox/item", []string{}},
		{"internal/assistant/quiethours", []string{}},
		{"internal/assistant/nofamily", []string{"core-fail-family"}},
		// fleetcount's own code passes; what its importers do to it is its hook's business too, the planted
		// parameterless visitors (badapp/visitorimpl.go's whyView) included.
		{"internal/assistant/fleetcount", []string{"core-importers", "out-alias", "out-conversion", "out-dot-import",
			"out-literal", "out-unsafe", "out-unsafe", "out-visitor-impl", "out-visitor-impl", "out-visitor-impl",
			"out-visitor-impl", "out-visitor-impl", "out-visitor-impl", "out-visitor-impl", "path-no-core"}},
	} {
		findings, _, err := domainrules.Run(pkgs, idx, c.scope)
		if err != nil {
			t.Fatal(err)
		}
		v := domainrules.Judge(findings, nil, pkgs, domainrules.Lists{}, nil, c.scope)
		got := []string{}
		for _, f := range v.Failures {
			if _, rest, ok := strings.Cut(f, "RULE "); ok {
				got = append(got, strings.Fields(rest)[0])
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, c.want) {
			t.Errorf("the hook in %s: %q, want %q", c.scope, v.Failures, c.want)
		}
	}
}

// External module contracts listed in contracts.txt are read through go.mod's local replace directives just like
// in-tree contracts: func fields, nested callbacks, standard interfaces, generated files and missing types are caught,
// while plain-data structs and unreplaced external modules pass.
func TestExternalModuleContracts(t *testing.T) {
	const (
		sdkMod     = "github.com/nwverse/persona/sdk/go"
		sdkWire    = sdkMod + "/wire"
		remoteWire = "example.com/other/wire"
	)
	fc := plantedDirs(t, "internal/agentref", "internal/assistant/fleetcount")
	adapt := func(extra map[string]string, imports, body string) map[string]string {
		return merged(fc, extra, pkgFiles("internal/assistant/fleetcount/caseadapt", "adapter",
			"import (\n\t\"github.com/nwverse/persona/server/internal/assistant/fleetcount\"\n"+imports+")\n\n"+body))
	}
	const singleReplace = "module " + serverModule + "\n\nreplace " + sdkMod + " => ../sdk/go // local sdk\n"
	const blockReplace = "module " + serverModule + "\n\nreplace (\n" +
		"\t\"example.com/remote/mod\" v1.0.0 => example.com/fork/mod v1.0.1\n" +
		"\t\"" + sdkMod + "\" => \"../sdk/go\"\n" +
		")\n"
	extWire := map[string]string{
		"../sdk/go/wire/agentpage.go": "package wire\n\nimport \"io\"\n\n" +
			"type AgentPageTitleRules struct {\n\tReserved []string\n\tOwner bool\n\tFold func(string) string\n}\n\n" +
			"type Wrapper struct {\n\tRules AgentPageTitleRules\n}\n\n" +
			"type Upload struct {\n\tBody io.Reader\n}\n\n" +
			"type Summary struct {\n\tTitle string\n\tMeta  SummaryMeta\n}\n\n" +
			"type SummaryMeta struct {\n\tCount int\n}\n",
		"../sdk/go/wire/wire_gen.go": "// Code generated by a case. DO NOT EDIT.\n\npackage wire\n\n" +
			"type GenHook func(string) string\n\n" +
			"type GenRow struct {\n\tID string\n}\n",
	}
	wireImport := "\t\"" + sdkWire + "\"\n"
	for _, c := range []struct {
		name      string
		files     map[string]string
		contracts []string
		want      []string
	}{
		{
			name: "single-line replace catches returned struct with func field",
			files: adapt(merged(map[string]string{"go.mod": singleReplace}, extWire), wireImport,
				"func Rules(w fleetcount.Why) wire.AgentPageTitleRules { return wire.AgentPageTitleRules{} }\n"),
			contracts: []string{sdkWire},
			want:      []string{"adapter-exported-result"},
		},
		{
			name: "block replace catches parameter struct with func field",
			files: adapt(merged(map[string]string{"go.mod": blockReplace}, extWire), wireImport,
				"func Fold(w fleetcount.Why, r wire.AgentPageTitleRules) {}\n"),
			contracts: []string{sdkWire},
			want:      []string{"adapter-exported-result"},
		},
		{
			name: "nested type inside external contract is traversed",
			files: adapt(merged(map[string]string{"go.mod": singleReplace}, extWire), wireImport,
				"func Wrap(w fleetcount.Why) wire.Wrapper { return wire.Wrapper{} }\n"),
			contracts: []string{sdkWire},
			want:      []string{"adapter-exported-result"},
		},
		{
			name: "external contract holding known stdlib interface is refused",
			files: adapt(merged(map[string]string{"go.mod": singleReplace}, extWire), wireImport,
				"func Up(w fleetcount.Why) wire.Upload { return wire.Upload{} }\n"),
			contracts: []string{sdkWire},
			want:      []string{"adapter-exported-result"},
		},
		{
			name: "generated file in external contract is read",
			files: adapt(merged(map[string]string{"go.mod": singleReplace}, extWire), wireImport,
				"func Hook(w fleetcount.Why) wire.GenHook { return nil }\n"),
			contracts: []string{sdkWire},
			want:      []string{"adapter-exported-result"},
		},
		{
			name: "missing type in locally replaced contract is refused",
			files: adapt(merged(map[string]string{"go.mod": singleReplace}, extWire), wireImport,
				"func Gone(w fleetcount.Why) wire.NoSuchType { return wire.NoSuchType{} }\n"),
			contracts: []string{sdkWire},
			want:      []string{"adapter-exported-result"},
		},
		{
			name: "plain-data structs in external contract pass (hand-written and generated)",
			files: adapt(merged(map[string]string{"go.mod": blockReplace}, extWire), wireImport,
				"func Plain(w fleetcount.Why, s wire.Summary) (wire.Summary, wire.GenRow) { return s, wire.GenRow{} }\n"),
			contracts: []string{sdkWire},
			want:      []string{},
		},
		{
			name: "unreplaced external module contract stays unread and passes as data",
			files: adapt(map[string]string{"go.mod": singleReplace}, "\t\""+remoteWire+"\"\n",
				"func Remote(w fleetcount.Why) wire.Opaque { return wire.Opaque{} }\n"),
			contracts: []string{remoteWire},
			want:      []string{},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, findings, _ := domainCase(t, c.files, c.contracts)
			if have := rules(got); !slices.Equal(have, c.want) {
				var msgs []string
				for _, f := range findings {
					msgs = append(msgs, f.String())
				}
				t.Errorf("got %q, want %q:\n%s", have, c.want, strings.Join(msgs, "\n"))
			}
		})
	}
}

// Against the real server/go.mod replace directive and ../sdk/go/wire on disk, an adapter returning or taking
// wire.AgentPageTitleRules is refused for its Fold callback while a plain-data wire.ToolSpec from wire_gen.go passes.
func TestRealExternalModuleContractResolve(t *testing.T) {
	lists, err := domainrules.ReadLists("testdata")
	if err != nil {
		t.Fatal(err)
	}
	goModBytes, err := os.ReadFile(filepath.Join(serverDir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(goModBytes), "replace github.com/nwverse/persona/sdk/go => ../sdk/go") {
		t.Fatalf("server/go.mod no longer carries the expected local sdk/go replace directive")
	}
	realSDKDir, err := filepath.Abs(filepath.Join(serverDir, "..", "sdk", "go"))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	relSDK, err := filepath.Rel(tmp, realSDKDir)
	if err != nil {
		t.Fatal(err)
	}
	const adaptDir = "internal/assistant/fleetcount/extcheckadapt"
	files := merged(
		plantedKit(t),
		plantedDirs(t, "internal/agentref", "internal/assistant/fleetcount"),
		map[string]string{
			"go.mod": strings.Replace(
				string(goModBytes),
				"replace github.com/nwverse/persona/sdk/go => ../sdk/go",
				"replace github.com/nwverse/persona/sdk/go => "+filepath.ToSlash(relSDK),
				1,
			),
			adaptDir + "/doc.go":        "// Package extcheckadapt checks real sdk/go/wire resolution.\n//\n//persona:layer adapter\npackage extcheckadapt\n",
			adaptDir + "/rules_test.go": hook("extcheckadapt"),
			adaptDir + "/extcheckadapt.go": `package extcheckadapt

import (
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/fleetcount"
)

func ReturnRules(w fleetcount.Why) wire.AgentPageTitleRules { return wire.AgentPageTitleRules{} }

func TakeRules(w fleetcount.Why, r wire.AgentPageTitleRules) {}

func PlainTool(w fleetcount.Why, spec wire.ToolSpec) wire.ToolSpec { return spec }
`,
		},
	)
	for rel, text := range files {
		dst := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pkgs, err := domainrules.Load(tmp, serverModule)
	if err != nil {
		t.Fatal(err)
	}
	idx := domainrules.NewIndex(serverModule, pkgs, lists.Contracts).WithBareIDs(lists.BareIDs)
	findings, _, err := domainrules.Run(pkgs, idx, adaptDir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range findings {
		if f.Rule == "adapter-exported-result" {
			got = append(got, f.Msg)
		}
	}
	if len(got) != 2 {
		t.Fatalf("got %d adapter-exported-result findings, want 2:\n%s", len(got), strings.Join(got, "\n"))
	}
	joined := strings.Join(got, "\n")
	for _, want := range []string{"ReturnRules returns wire.AgentPageTitleRules, whose Fold", "TakeRules hands out string through wire.AgentPageTitleRules (Fold)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("findings missing %q:\n%s", want, joined)
		}
	}
}

// Other packages' types inside a contract's type: in-tree non-contract packages' declarations are read like contracts
// (interfaces, funcs and structs holding callbacks are refused while plain-data structs and contract-only interfaces
// pass), and standard-library interfaces are matched by full import path (catching import aliases and newly listed
// stdlib interfaces while avoiding false matches against local packages that share a base name).
func TestContractOtherPackageTypes(t *testing.T) {
	fc := plantedDirs(t, "internal/agentref", "internal/assistant/fleetcount")
	libFiles := map[string]string{
		"internal/somelib/somelib.go": "// Package somelib is an in-tree library.\n//\n//persona:layer library\npackage somelib\n\n" +
			"import (\n\t\"time\"\n\n\t\"github.com/nwverse/persona/server/internal/assistantwire\"\n)\n\n" +
			"type RawSink interface{ Put(string) }\n\n" +
			"type Transform func(string) string\n\n" +
			"type Carrier struct{ On func(string) }\n\n" +
			"type Plain struct {\n\tTitle string\n\tAt    time.Time\n}\n\n" +
			"type RowSink interface{ Put(assistantwire.Row) error }\n",
		"internal/json/json.go": "// Package json is an in-tree library whose base name collides with encoding/json.\n//\n//persona:layer library\npackage json\n\n" +
			"type Marshaler struct{ Label string }\n",
	}
	wireImport := "\t\"github.com/nwverse/persona/server/internal/assistantwire\"\n"
	adapt := func(wireBody, adaptBody string) map[string]string {
		wire := map[string]string{
			"internal/assistantwire/wire.go": "// Package assistantwire is a contract.\n//\n//persona:layer contract\npackage assistantwire\n\n" +
				wireBody + "\ntype Row struct{ Title string }\n",
		}
		return merged(fc, libFiles, wire, pkgFiles("internal/assistant/fleetcount/caseadapt", "adapter",
			"import (\n\t\"github.com/nwverse/persona/server/internal/assistant/fleetcount\"\n"+wireImport+")\n\n"+adaptBody))
	}
	const somelibImport = "import \"github.com/nwverse/persona/server/internal/somelib\"\n\n"
	contracts := []string{"internal/assistantwire"}
	for _, c := range []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			name: "aliased stdlib interface inside contract is refused on return and parameter",
			files: adapt("import r \"io\"\n\ntype Upload struct{ Body r.Reader }\n",
				"func Out(w fleetcount.Why) assistantwire.Upload { return assistantwire.Upload{} }\n"+
					"func In(w fleetcount.Why, u assistantwire.Upload) {}\n"),
			want: []string{"adapter-exported-result", "adapter-exported-result"},
		},
		{
			name: "widened stdlib interfaces and callback funcs (fs.FS, http.RoundTripper, http.HandlerFunc, sync.Locker, driver.Valuer, slog.Handler, net.Conn) are refused",
			files: adapt("import (\n\t\"database/sql/driver\"\n\t\"io/fs\"\n\t\"log/slog\"\n\t\"net\"\n\t\"net/http\"\n\t\"sync\"\n)\n\n"+
				"type WithFS struct{ FS fs.FS }\n"+
				"type WithRT struct{ RT http.RoundTripper }\n"+
				"type WithHF struct{ HF http.HandlerFunc }\n"+
				"type WithLock struct{ L sync.Locker }\n"+
				"type WithValuer struct{ V driver.Valuer }\n"+
				"type WithHandler struct{ H slog.Handler }\n"+
				"type WithConn struct{ C net.Conn }\n",
				"func F1(w fleetcount.Why) assistantwire.WithFS { return assistantwire.WithFS{} }\n"+
					"func F2(w fleetcount.Why) assistantwire.WithRT { return assistantwire.WithRT{} }\n"+
					"func F3(w fleetcount.Why) assistantwire.WithHF { return assistantwire.WithHF{} }\n"+
					"func F4(w fleetcount.Why) assistantwire.WithLock { return assistantwire.WithLock{} }\n"+
					"func F5(w fleetcount.Why) assistantwire.WithValuer { return assistantwire.WithValuer{} }\n"+
					"func F6(w fleetcount.Why) assistantwire.WithHandler { return assistantwire.WithHandler{} }\n"+
					"func F7(w fleetcount.Why) assistantwire.WithConn { return assistantwire.WithConn{} }\n"),
			want: []string{
				"adapter-exported-result", "adapter-exported-result", "adapter-exported-result",
				"adapter-exported-result", "adapter-exported-result", "adapter-exported-result",
				"adapter-exported-result",
			},
		},
		{
			name: "external versioned interface (github.com/jackc/pgx/v5.Tx) inside contract is refused on return and parameter",
			files: adapt("import (\n\t\"github.com/jackc/pgx/v5\"\n\tpg \"github.com/jackc/pgx/v5\"\n)\n\n"+
				"type WithTx struct{ Tx pgx.Tx }\n"+
				"type WithAliasedTx struct{ Tx pg.Tx }\n",
				"func Out(w fleetcount.Why) assistantwire.WithTx { return assistantwire.WithTx{} }\n"+
					"func In(w fleetcount.Why, t assistantwire.WithTx) {}\n"+
					"func OutAliased(w fleetcount.Why) assistantwire.WithAliasedTx { return assistantwire.WithAliasedTx{} }\n"+
					"func InAliased(w fleetcount.Why, t assistantwire.WithAliasedTx) {}\n"),
			want: []string{
				"adapter-exported-result", "adapter-exported-result",
				"adapter-exported-result", "adapter-exported-result",
			},
		},
		{
			name: "in-tree non-contract interface taking raw text is refused on return and parameter",
			files: adapt(somelibImport+"type Env struct{ Sink somelib.RawSink }\n",
				"func Out(w fleetcount.Why) assistantwire.Env { return assistantwire.Env{} }\n"+
					"func In(w fleetcount.Why, e assistantwire.Env) {}\n"),
			want: []string{"adapter-exported-result", "adapter-exported-result"},
		},
		{
			name: "in-tree non-contract func type is refused on return and parameter",
			files: adapt(somelibImport+"type Env struct{ Fn somelib.Transform }\n",
				"func Out(w fleetcount.Why) assistantwire.Env { return assistantwire.Env{} }\n"+
					"func In(w fleetcount.Why, e assistantwire.Env) {}\n"),
			want: []string{"adapter-exported-result", "adapter-exported-result"},
		},
		{
			name: "in-tree non-contract struct holding callback is refused",
			files: adapt(somelibImport+"type Env struct{ Carrier somelib.Carrier }\n",
				"func Out(w fleetcount.Why) assistantwire.Env { return assistantwire.Env{} }\n"),
			want: []string{"adapter-exported-result"},
		},
		{
			name: "in-tree non-contract plain-data struct and contract-only interface pass",
			files: adapt(somelibImport+"type Env struct {\n\tPlain somelib.Plain\n\tSink  somelib.RowSink\n}\n",
				"func Pass(w fleetcount.Why, e assistantwire.Env) assistantwire.Env { return e }\n"),
			want: []string{},
		},
		{
			name: "local package named json with plain-data struct Marshaler does not falsely match encoding/json.Marshaler",
			files: adapt("import \"github.com/nwverse/persona/server/internal/json\"\n\ntype Env struct{ M json.Marshaler }\n",
				"func Pass(w fleetcount.Why, e assistantwire.Env) assistantwire.Env { return e }\n"),
			want: []string{},
		},
		{
			name: "aliased stdlib interface in a core parameter is caught by core-interface-param",
			files: merged(fc, pkgFiles("internal/assistant/aliased", "core",
				"import it \"iter\"\n\n"+
					"// Tag is a tag. The zero Tag is none.\ntype Tag struct{ tag uint8 }\n\n"+
					"// Each walks tags.\nfunc (g Tag) Each(seq it.Seq[Tag]) Tag { return g }\n")),
			want: []string{"core-interface-param"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, findings, _ := domainCase(t, c.files, contracts)
			var filtered []string
			for _, f := range got {
				if strings.HasPrefix(f, "app-exported-record internal/somelib ") ||
					strings.HasPrefix(f, "app-exported-record internal/json ") {
					continue
				}
				filtered = append(filtered, f)
			}
			if have := rules(filtered); !slices.Equal(have, c.want) {
				var msgs []string
				for _, f := range findings {
					msgs = append(msgs, f.String())
				}
				t.Errorf("got %q, want %q:\n%s", have, c.want, strings.Join(msgs, "\n"))
			}
		})
	}
}

// TestContractExternalInterfacesListed loads every contract package in contracts.txt plus internal/db and
// internal/prompts with go/types and verifies that every external interface type (outside serverModule and locally
// replaced sdk/go) referenced by an exported type is listed in domainrules.KnownInterface, and no external named func
// type escapes unread.
func TestContractExternalInterfacesListed(t *testing.T) {
	lists, err := domainrules.ReadLists("testdata")
	if err != nil {
		t.Fatal(err)
	}
	var targets []string
	for _, c := range lists.Contracts {
		if strings.Contains(strings.Split(c, "/")[0], ".") {
			targets = append(targets, c)
		} else {
			targets = append(targets, serverModule+"/"+c)
		}
	}
	targets = append(targets, serverModule+"/internal/db", serverModule+"/internal/prompts")
	listed, err := goListExport(serverDir, targets)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		p, ok := listed[path]
		if !ok || p.Export == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(p.Export)
	})
	const sdkPrefix = "github.com/nwverse/persona/sdk/go"
	readable := func(pkgPath string) bool {
		return pkgPath == serverModule || strings.HasPrefix(pkgPath, serverModule+"/") ||
			pkgPath == sdkPrefix || strings.HasPrefix(pkgPath, sdkPrefix+"/")
	}
	var missing []string
	seenMissing := map[string]bool{}
	var walk func(origin string, typ types.Type, seen map[types.Type]bool)
	walk = func(origin string, typ types.Type, seen map[types.Type]bool) {
		if typ == nil || seen[typ] {
			return
		}
		seen[typ] = true
		switch x := types.Unalias(typ).(type) {
		case *types.Named:
			obj := x.Obj()
			if obj != nil && obj.Pkg() != nil && !readable(obj.Pkg().Path()) {
				switch u := x.Underlying().(type) {
				case *types.Interface:
					if u.NumMethods() > 0 && !domainrules.KnownInterface(obj.Pkg().Path(), obj.Name()) {
						key := obj.Pkg().Path() + "." + obj.Name()
						if !seenMissing[key] {
							seenMissing[key] = true
							missing = append(missing, origin+" references unlisted external interface "+key)
						}
					}
				case *types.Signature:
					if !domainrules.KnownInterface(obj.Pkg().Path(), obj.Name()) {
						key := "func:" + obj.Pkg().Path() + "." + obj.Name()
						if !seenMissing[key] {
							seenMissing[key] = true
							missing = append(missing, origin+" references unlisted external named func type "+obj.Pkg().Path()+"."+obj.Name())
						}
					}
				}
				return
			}
			walk(origin, x.Underlying(), seen)
		case *types.Pointer:
			walk(origin, x.Elem(), seen)
		case *types.Slice:
			walk(origin, x.Elem(), seen)
		case *types.Array:
			walk(origin, x.Elem(), seen)
		case *types.Map:
			walk(origin, x.Key(), seen)
			walk(origin, x.Elem(), seen)
		case *types.Chan:
			walk(origin, x.Elem(), seen)
		case *types.Struct:
			for i := range x.NumFields() {
				if f := x.Field(i); f.Exported() {
					walk(origin+"."+f.Name(), f.Type(), seen)
				}
			}
		case *types.Interface:
			for i := range x.NumEmbeddeds() {
				walk(origin, x.EmbeddedType(i), seen)
			}
			for i := range x.NumExplicitMethods() {
				if m := x.ExplicitMethod(i); m.Exported() {
					walk(origin+"."+m.Name(), m.Type(), seen)
				}
			}
		case *types.Signature:
			for i := range x.Params().Len() {
				walk(origin, x.Params().At(i).Type(), seen)
			}
			for i := range x.Results().Len() {
				walk(origin, x.Results().At(i).Type(), seen)
			}
		}
	}
	for _, path := range targets {
		pkg, err := imp.Import(path)
		if err != nil {
			t.Fatalf("import %s: %v", path, err)
		}
		for _, name := range pkg.Scope().Names() {
			tn, ok := pkg.Scope().Lookup(name).(*types.TypeName)
			if !ok || !tn.Exported() {
				continue
			}
			walk(pkg.Name()+"."+name, tn.Type(), map[types.Type]bool{})
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		t.Errorf("external interfaces/funcs in contracts, db or prompts not covered by domainrules.KnownInterface:\n%s",
			strings.Join(missing, "\n"))
	}
}

// TestSeamValueObjectRules pins core-field-name and core-distinct-shape on application seam exported struct types
// (#15088), including grouped vs separate fields, local defined struct types, ID-suffix field naming, unexported
// structs, and same-name build-variant declarations.
func TestSeamValueObjectRules(t *testing.T) {
	seamCase := func(extra map[string]string) []string {
		files := map[string]string{
			"internal/assistant/myseam/doc.go":        "// Package myseam is a seam.\n//\n//persona:layer application seam\npackage myseam\n\nimport \"sync\"\n\nfunc locked(mu *sync.Mutex) { mu.Lock() }\n",
			"internal/assistant/myseam/rules_test.go": hook("myseam"),
		}
		for k, v := range extra {
			files[k] = v
		}
		got, _, _ := domainCase(t, files, nil)
		return got
	}

	t.Run("wrong single field name fails core-field-name", func(t *testing.T) {
		got := seamCase(map[string]string{
			"internal/assistant/myseam/seam.go": "package myseam\n\ntype LoopName struct{ name string }\n",
		})
		want := []string{"core-field-name internal/assistant/myseam/seam.go:3"}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("distinct single-field and ID-suffix seam values pass", func(t *testing.T) {
		got := seamCase(map[string]string{
			"internal/assistant/myseam/seam.go": "package myseam\n\n" +
				"type ModuleName struct{ moduleName string }\n" +
				"type LoopName struct{ loopName string }\n" +
				"type ModuleID struct{ module string }\n" +
				"type box struct{ v string }\n" +
				"type twin struct{ v string }\n",
		})
		if len(got) != 0 {
			t.Fatalf("compliant seam value objects failed: %v", got)
		}
	})

	t.Run("grouped and separate fields share shape", func(t *testing.T) {
		got := seamCase(map[string]string{
			"internal/assistant/myseam/seam.go": "package myseam\n\n" +
				"type RouteKey struct{ kind, id string }\n" +
				"type AliasKey struct {\n\tkind string\n\tid   string\n}\n",
		})
		want := []string{"core-distinct-shape internal/assistant/myseam/seam.go:4"}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("defined type over local struct shares shape and field name", func(t *testing.T) {
		got := seamCase(map[string]string{
			"internal/assistant/myseam/seam.go": "package myseam\n\n" +
				"type LoopName struct{ loopName string }\n" +
				"type ModuleName LoopName\n",
		})
		want := []string{
			"core-distinct-shape internal/assistant/myseam/seam.go:4",
			"core-field-name internal/assistant/myseam/seam.go:4",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("defined type over multi-field struct shares shape only", func(t *testing.T) {
		got := seamCase(map[string]string{
			"internal/assistant/myseam/seam.go": "package myseam\n\n" +
				"type RouteKey struct{ kind, id string }\n" +
				"type ModuleRoute RouteKey\n",
		})
		want := []string{"core-distinct-shape internal/assistant/myseam/seam.go:4"}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("defined type over unexported single-field struct fails core-field-name", func(t *testing.T) {
		got := seamCase(map[string]string{
			"internal/assistant/myseam/seam.go": "package myseam\n\n" +
				"type raw struct{ name string }\n" +
				"type ModuleName raw\n",
		})
		want := []string{"core-field-name internal/assistant/myseam/seam.go:4"}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("defined pointer type over struct is not treated as a struct", func(t *testing.T) {
		got := seamCase(map[string]string{
			"internal/assistant/myseam/seam.go": "package myseam\n\n" +
				"type ModuleName struct{ moduleName string }\n" +
				"type ModulePtr *ModuleName\n",
		})
		if len(got) != 0 {
			t.Fatalf("pointer defined type falsely failed: %v", got)
		}
	})

	t.Run("generic instantiations with distinct type arguments do not collide", func(t *testing.T) {
		got := seamCase(map[string]string{
			"internal/assistant/myseam/seam.go": "package myseam\n\n" +
				"type Box[T any] struct{ box T }\n" +
				"type IntBox Box[int]\n" +
				"type StrBox Box[string]\n",
		})
		if len(got) != 0 {
			t.Fatalf("distinct generic instantiations falsely failed: %v", got)
		}
	})

	t.Run("same-name build variants do not self-collide on shape", func(t *testing.T) {
		got := seamCase(map[string]string{
			"internal/assistant/myseam/hook_darwin.go": "package myseam\n\ntype Hook struct{}\n",
			"internal/assistant/myseam/hook_linux.go":  "package myseam\n\ntype Hook struct{}\n",
		})
		if len(got) != 0 {
			t.Fatalf("same-name build variants falsely failed: %v", got)
		}
	})
}
