package main

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// toySrc is testdata/toy's absolute path, taken while the test binary's directory is still the package's.
var toySrc = sync.OnceValue(func() string {
	src, err := filepath.Abs("testdata/toy")
	if err != nil {
		panic(err)
	}
	return src
})

// copyToy copies testdata/toy, a small module whose package svc stands for the assistant's root package, into a
// temporary directory and works there.
func copyToy(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go command")
	}
	src := toySrc() // absolute, read before any t.Chdir: a test may copy the toy twice
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dst)
	return dst
}

func toyOptions() options {
	return options{dir: "svc", to: "svc/knowledge", set: []string{"kb.go", "kb_"}, trim: "kb", mapFile: "map.txt", exportMembers: true}
}

func mustRun(t *testing.T, mode string) string {
	t.Helper()
	var b bytes.Buffer
	if err := run(toyOptions(), mode, &b); err != nil {
		t.Fatalf("%s: %v", mode, err)
	}
	return b.String()
}

func TestReportNamesWhatTheSetNeedsAndGives(t *testing.T) {
	copyToy(t)
	report := mustRun(t, "report")
	for _, want := range []string{
		"set: 6 source files (114 lines), 0 test files (0 lines); rest: 2 files",
		"state (Service fields that become the component's): kb, kbMu",
		"- method language -> Base.Lang func() string: 1 uses in kb.go",
		"- field logf -> Base.Logf func(format string, args ...any): 2 uses in kb.go, kb_feed.go",
		"- method recordingDays -> Host.RecordingDays func(n int) []string: 2 uses in kb.go, kb_feed.go",
		// a host line renames the Host method, an ident line sends a root helper to another package, and an export
		// line names what the rest of the package reads it under (map.txt)
		"- method zoneName -> Host.Zone func() string: 1 uses in kb_zone.go",
		"- method Sorted -> Host.Sorted func() string: 1 uses in kb_zone.go",
		"- func clip (service.go): 1 uses in kb_zone.go; map: textx.Clip",
		"- Service method kbStamp (kb_zone.go) -> s.knowledge.Mark: 1 uses in other.go",
		"- var oneLine (service.go): 1 uses in kb.go; forwarder: textx.OneLine",
		"- Service method kbAdd (kb.go) -> s.knowledge.Add: 2 uses in other.go",
		"- func kbDays (kb_days.go) -> knowledge.Days: 1 uses in other.go",
		"- Service method kbSummary (kb.go) -> s.knowledge.Summary: 1 uses in service.go",
		"- Service method Notes (kb_zone.go) -> s.knowledge.Notes: 1 uses in other.go",
		"left out on this platform (moved, package clause only): kb_other.go",
		// -export-members: the fields and methods of set types the rest uses, and the type an embedded one names
		"- field text (kb_entry.go) -> Text: 2 uses in other.go",
		"- method label (kb_entry.go) -> Label: 1 uses in other.go",
		"- type kbMeta (kb_entry.go) -> knowledge.Meta: 3 uses in other.go",
		// a Service method becomes a Component method, which may share its exported name with a package-level one
		"- Service method kbMeta (kb_entry.go) -> s.knowledge.Meta: 1 uses in other.go",
		"embedded, moves with kb_seed.go: kb_seed.txt\nembedded, moves with kb_seed.go: kbshelf\n",
		// the domain rules' app-exported-record: Card was counted in the root already; the move exports Entry,
		// Record and Meta, and with -export-members Meta's field
		"## Domain count: app-exported-record (4 in knowledge, 3 of them exported by the move)\n\ncarried from the root (1): Card\n" +
			"exported by the move, the type or a field (3): Entry, Meta, Record\n",
		"## TODO (0)",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the report lacks %q:\n%s", want, report)
		}
	}
	if again := mustRun(t, "report"); again != report {
		t.Errorf("a second run reported differently:\n%s", again)
	}
	// Without -export-members the members stay unexported, each use a TODO.
	o := toyOptions()
	o.exportMembers = false
	var b bytes.Buffer
	if err := run(o, "report", &b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"- field text (kb_entry.go) stays unexported: 2 uses in other.go",
		"other.go:33: text of a set type stays unexported: export it or add a component method"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("the report without -export-members lacks %q:\n%s", want, b.String())
		}
	}
}

func TestRewriteMovesTheSetAndTheResultBuilds(t *testing.T) {
	dir := copyToy(t)
	todo := mustRun(t, "rewrite")
	if !strings.Contains(todo, "construct the component in New: s.knowledge = knowledge.New(knowledgeHost{s, s})") {
		t.Errorf("the TODO list lacks the constructor:\n%s", todo)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, gone := range []string{"svc/kb.go", "svc/kb_days.go", "svc/kb_feed.go", "svc/kb_other.go", "svc/kb_seed.txt", "svc/kbshelf"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); err == nil {
			t.Errorf("%s is still there", gone)
		}
	}
	for file, wants := range map[string][]string{
		"svc/knowledge/kb.go": {
			"package knowledge",
			"// Add adds a note.\nfunc (c *Component) Add(note string) {",
			"c.kb.notes = append(c.kb.notes, textx.OneLine(note))",
			`c.host.Logf("kb: %d notes", len(c.kb.notes))`,
			"return c.host.Lang() + \": \" + strings.Join(c.kb.notes, \"; \") + \" \" + Days(c.host.RecordingDays(2))",
		},
		"svc/knowledge/kb_days.go": {"func Days(days []string) string", "func (s *Component) kbCount() int {"},
		// A *Service held in a set type: the field is a *Component, and what is reached through it goes through Host.
		"svc/knowledge/kb_feed.go": {"type kbFeed struct{ s *Component }", `f.s.host.Logf("kb: feed of %d", len(f.s.kb.notes))`,
			"return f.s.Summary() + f.s.host.RecordingDays(1)[0]", "func (c *Component) kbFeedNext() string { return kbFeed{s: c}.next() }"},
		// Left out on this platform: moved, with only its package clause rewritten.
		"svc/knowledge/kb_other.go": {"//go:build toyother\n\npackage knowledge\n", "func kbOther() string"},
		"svc/knowledge/host.go":     {"\tplatform.Base\n", "RecordingDays(n int) []string", "kb   kbState", "kbMu sync.Mutex"},
		// The adapter holds the Service in a field, and as the platform.Base Host embeds, rather than embedding
		// *Service; an exported Service method it forwards to under the same name is the field's.
		"svc/knowledge_wire.go": {"\t\"example.com/toy/svc/platform\"\n", "type knowledgeHost struct {\n\tplatform.Base\n\ts *Service\n}\n",
			"var _ knowledge.Host = knowledgeHost{}", "func (h knowledgeHost) RecordingDays(n int) []string { return h.s.recordingDays(n) }",
			"func (h knowledgeHost) Sorted() string { return h.s.Sorted() }"},
		"svc/other.go": {"s.knowledge.Add(note)", `h.knowledge.Add("from the harness")`, "knowledge.Days([]string{oneLine(\"a\\nb\")})", "return s.knowledge.Notes()",
			"n := e.At + e.Meta.At + e.Hidden", `return e.Label() + " " + e.Text`,
			`&knowledge.Entry{Text: "t", Source: "s", Meta: knowledge.Meta{At: 1}}`, "return r.Seen + r.Day.N", "return s.knowledge.Meta().At"},
		// -export-members renames a member at its declaration, its doc comment and every use, and keeps a field out of
		// the encoders that may see it now: json always, xml as the package hands kbRecord (holding kbDay) to it. A
		// field embedding an exported type is named after it, in the set and out of it.
		"svc/knowledge/kb_entry.go": {"\t// Text is the note.\n\tText   string     `json:\"-\"`\n", "Source string     `toy:\"src\" json:\"-\"`",
			"Mu     sync.Mutex `json:\"-\"`", "\tMeta              // the rest names", "Hidden int        `json:\"-\"`\n",
			"// Label is the entry on one line.\nfunc (e *Entry) Label() string {", "return e.Source + \": \" + e.Text",
			"func (e *Entry) age() int { return e.Meta.At }", "Seen    int      `json:\"-\" xml:\"-\"`", "N int `json:\"-\" xml:\"-\"`",
			"func (c *Component) Meta() Meta { return Meta{At: len(c.kb.notes)} }"},
		"svc/knowledge/kb_seed.go":        {"//go:embed kb_seed.txt\nvar kbSeed string", "//go:embed \"kbshelf\"\n"},
		"svc/knowledge/kb_seed.txt":       {"seed"},
		"svc/knowledge/kbshelf/first.txt": {"first"},
		"svc/service.go":                  {"knowledge *knowledge.Component // the knowledge component (kb, kbMu)", "s.knowledge.Summary()"},
	} {
		got := read(file)
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s lacks %q:\n%s", file, want, got)
			}
		}
	}
	if strings.Contains(read("svc/service.go"), `"sync"`) {
		t.Error("service.go still imports sync, which only the moved fields used")
	}
	// Without -tests the package's test files are left as they were, so only its production code builds.
	mustGo(t, dir, "build", "./...")
}

// A Host that embeds no base interface, the map having no base lines: the adapter holds only the Service, in a field.
func TestHostWithoutABaseHoldsTheServiceInAField(t *testing.T) {
	dir := copyToy(t)
	var kept []string
	for _, l := range strings.Split(readFile(t, filepath.Join(dir, "map.txt")), "\n") {
		if !strings.HasPrefix(l, "base ") {
			kept = append(kept, l)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "map.txt"), []byte(strings.Join(kept, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	host := mustRun(t, "host")
	for _, want := range []string{"type knowledgeHost struct{ s *Service }", "func (h knowledgeHost) Language() string { return h.s.language() }"} {
		if !strings.Contains(host, want) {
			t.Errorf("host lacks %q:\n%s", want, host)
		}
	}
	if strings.Contains(host, "platform") {
		t.Errorf("host names the platform without a base:\n%s", host)
	}
}

// With -tests the set's own test files move with it, a file the map's "stay" lines name is left in the package and
// rewritten as a caller, and the whole toy, tests included, builds.
func TestRewriteWithTestsMovesThemAndLeavesTheOnesThatStay(t *testing.T) {
	dir := copyToy(t)
	o := toyOptions()
	o.tests = true
	var b bytes.Buffer
	if err := run(o, "rewrite", &b); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	read := func(name string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if _, err := os.Stat(filepath.Join(dir, "svc/kb_notes_test.go")); err == nil {
		t.Error("svc/kb_notes_test.go is still in the package: a test of the set's own code moves with it")
	}
	moved := read("svc/knowledge/kb_notes_test.go")
	for _, want := range []string{"package knowledge", "Days([]string{\"a\", \"b\"})", "textx.Clip(\"abcdef\", 3)"} {
		if !strings.Contains(moved, want) {
			t.Errorf("the moved test lacks %q:\n%s", want, moved)
		}
	}
	stayed := read("svc/kb_int_test.go")
	for _, want := range []string{"package svc", "s.knowledge.Add(\"note\")", "s.knowledge.Mark()"} {
		if !strings.Contains(stayed, want) {
			t.Errorf("the test that stays lacks %q:\n%s", want, stayed)
		}
	}
	mustGo(t, dir, "vet", "./...")
}

// Two runs of the same rewrite give the same tree, so an open draft can replay a move and get what landed.
func TestRewriteIsDeterministic(t *testing.T) {
	o := toyOptions()
	o.tests = true
	tree := func() map[string]string {
		dir := copyToy(t)
		var b bytes.Buffer
		if err := run(o, "rewrite", &b); err != nil {
			t.Fatalf("rewrite: %v", err)
		}
		out := map[string]string{b.String(): "the TODO list"}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(dir, path)
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[filepath.ToSlash(rel)] = string(raw)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	first, second := tree(), tree()
	if len(first) != len(second) {
		t.Fatalf("the two runs wrote %d and %d files", len(first), len(second))
	}
	for name, want := range first {
		if got := second[name]; got != want {
			t.Errorf("%s differs between two runs:\n%s\n--- and ---\n%s", name, want, got)
		}
	}
}

// -export-members leaves a member unexported where the new name would change the program, and says why; an export
// line names a member as Type.member. A file both the set and the rest embed stays.
func TestExportMembersRefusesWhatWouldChangeThePackage(t *testing.T) {
	dir := copyToy(t)
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("svc/kb_clash.go", `package svc

import (
	"bytes"
	_ "embed"
	"encoding/gob"
)

type kbClash struct {
	note   string
	tagged string `+"`json:\"tagged\"`"+`
	tag    string
}

func (c kbClash) Note() string   { return c.note }
func (c kbClash) string() string { return c.note }
func (c kbClash) name() string   { return "clash" }
func (c kbClash) key() string    { return c.tag }

type kbGob struct{ count int }

func kbGobBytes(g kbGob) []byte {
	var b bytes.Buffer
	_ = gob.NewEncoder(&b).Encode(g)
	return b.Bytes()
}

//go:embed shared.txt
var kbShared string

func (o other) kbTagged() string { return o.Tag }
`)
	write("svc/clash.go", `package svc

import (
	_ "embed"
	"strconv"
)

type namer interface{ name() string }

// kbClash would be keyed were its key exported as Key; kbEntry would not be labeled were its label exported as Label.
type keyed interface{ Key() string }
type labeled interface{ Label() int }

type other struct{ Tag string }

// pair embeds both: p.Tag is other's, and would be ambiguous with kbClash's tag exported as Tag.
type pair struct {
	*kbClash
	other
}

//go:embed shared.txt
var shared string

func clashUse(c kbClash, g kbGob, p pair) string {
	var n namer = c
	return c.note + c.tagged + c.string() + n.name() + c.name() + p.Tag + p.kbClash.tag + strconv.Itoa(g.count) + c.key()
}

func (c kbClash) extra() string { return other{}.kbTagged() }
`)
	write("svc/shared.txt", "shared\n")
	report := mustRun(t, "report")
	for _, want := range []string{
		"kb_clash.go:10: note cannot be exported as Note: kbClash has a Note already",
		"kb_clash.go:11: tagged cannot be exported as Tagged: it has a json tag, which nothing read while it was unexported",
		"kb_clash.go:12: tag cannot be exported as Tag: the selector at clash.go:27 would mean something else",
		"kb_clash.go:16: string cannot be exported as String: fmt, errors or an encoder looks for a method of that name at run time",
		"kb_clash.go:17: name cannot be exported as Name: it implements an interface of the package",
		"kb_clash.go:18: key cannot be exported as Key: the type would implement an interface of the package it does not now",
		"kb_clash.go:20: count cannot be exported as Count: its struct reaches encoding/gob, which encodes every exported field",
		"clash.go:27: note of a set type stays unexported: export it or add a component method",
		"svc/shared.txt: the set and the rest of the package both embed it: it stays; copy it",
		"clash.go:30: extra is a method of the set's kbClash: move it with the set or make it a function",
		"kb_clash.go:31: kbTagged is a method of the root's other: move it to the root or make it a function",
		"- field text (kb_entry.go) -> Text: 2 uses in other.go",
		"- method label (kb_entry.go) -> Label: 1 uses in other.go",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("the report lacks %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "embedded, moves with kb_clash.go") || strings.Contains(report, "method kbTagged") {
		t.Errorf("the report moves a file the rest embeds too, or exports a method of a root type:\n%s", report)
	}
	write("map.txt", readFile(t, filepath.Join(dir, "map.txt"))+"export kbClash.note Text\n")
	if report := mustRun(t, "report"); !strings.Contains(report, "- field note (kb_clash.go) -> Text: 1 uses in clash.go") {
		t.Errorf("the export line did not name the member:\n%s", report)
	}
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// mustGo runs the go command in dir and fails with its output.
func mustGo(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go %s in the rewritten toy: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// A new package under a directory that holds no Go package (internal/assistant/todo above todo/categories) is named
// after its nearest ancestor that does, and the rewritten toy imports it there and builds.
func TestRewriteIntoADirectoryThatIsNoPackage(t *testing.T) {
	dir := copyToy(t)
	o := toyOptions()
	o.to, o.field = "svc/notes/knowledge", "knowledge"
	o.base = "example.com/toy/svc/platform.Base"
	var b bytes.Buffer
	if err := run(o, "rewrite", &b); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	if got := readFile(t, filepath.Join(dir, "svc/notes/knowledge/kb.go")); !strings.Contains(got, "package knowledge") {
		t.Errorf("the moved file:\n%s", got)
	}
	if got := readFile(t, filepath.Join(dir, "svc/service.go")); !strings.Contains(got, `"example.com/toy/svc/notes/knowledge"`) {
		t.Errorf("service.go does not import the new package by its path:\n%s", got)
	}
	mustGo(t, dir, "build", "./...")
}
