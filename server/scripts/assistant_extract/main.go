// Command assistant_extract moves a set of the assistant root package's files into a component subpackage
// (docs/server/architecture.md "The assistant root package"; #22547). It type-checks the package with go/types and
// works only from what it resolves, so the same tree and the same flags always give the same result, and an open PR
// can replay a move on its own branch instead of rebasing by hand.
//
// Run it from the server module, in three steps:
//
//		go run ./scripts/assistant_extract -set kb_,kb.go -to internal/assistant/knowledge -map m.txt report
//		go run ./scripts/assistant_extract -set kb_,kb.go -to internal/assistant/knowledge -map m.txt host
//		go run ./scripts/assistant_extract -set kb_,kb.go -to internal/assistant/knowledge -map m.txt rewrite
//
//	  - report prints what the set takes from outside it (Service methods and fields, root-package objects, root types it
//	    reaches through values) and what the rest of the package takes from the set (the export surface), how many
//	    records the domain rules' app-exported-record count finds in the new package (counted in the root already, or
//	    exported by the move: archguard's TestDomainLayers carries both, net of what the move unexports, but not a
//	    record written new in the new package), with a TODO list of what the tool leaves to a person.
//	  - host prints a Host interface, a Component skeleton holding the set's state fields, and the root adapter that
//	    implements Host by forwarding to *Service. The adapter holds the Service in a field s, and as the base
//	    interface Host embeds ({s, s}), rather than embedding *Service, which would make the compiler write it a
//	    wrapper for each of the Service's thousands of methods (#23973).
//	  - rewrite moves the set's files into the new directory (git mv when the tree is a git checkout), with the files
//	    and directories their //go:embed lines name (to the same place in the new directory, so the lines stay as they
//	    are; one the rest of the package embeds too stays, as a TODO), and rewrites them:
//	    receivers (s *Service) become (c *Component), s.m(...) of a method outside the set becomes c.host.M(...), s.f of
//	    a state field becomes c.f, a root forwarder (var oneLine = textfmt.OneLine, type Hello = assistantwire.Hello)
//	    becomes what it forwards to, and an object the rest of the package uses is exported. The rest of the package
//	    is rewritten to call the component: s.m(...) becomes s.<field>.M(...), x becomes <pkg>.X; the Service fields that
//	    became the component's state are replaced by one field. It then prints the TODO list again.
//
// Flags: -dir is the package (default internal/assistant); -set lists file names and name prefixes (a prefix ends in
// "_"); -stay, and the map's own "stay" lines, list files -set names that stay where they are (with -tests, the tests
// that exercise the component through the Service: they are rewritten as the rest of the package is, so a map that
// lists them describes the whole move on its own); -tests includes the package's
// _test.go files on both sides; -to is the new package's directory (its parent need not be a package); -field names
// the Service field that holds the component (default: the new package's name); -state lists the Service fields that
// become the component's (default: the fields only the set uses); -trim strips a name prefix when exporting (kbOn
// becomes On with -trim kb); -export-members exports the fields and methods of the set's types the rest of the
// package uses (below); -base names the interface Host embeds (default: platform.Base when the map has base
// lines); -map lists files (comma-separated, a later one winning; platform.map here holds platform.Base's) of lines:
//
//	base <service member> <Name>    the member is reached through the embedded base interface: c.host.<Name>
//	host <service member> <Name>    the Host method's name for the member (default: the member's name capitalized)
//	ident <root name> <expr> [path] a root object the set uses becomes expr, importing path
//	export <set name> <Name>        the exported name of a set object the rest of the package uses
//	export <Type>.<member> <Name>   the same for a field or method of a set type (-export-members)
//	stay <file>                     a file -set names that stays where it is, as -stay lists it
//
// A *Service the set holds or hands on (a field of a set type, a parameter) becomes a *Component, and a member reached
// through it is rewritten as through the receiver: b.s.appCall(...) becomes b.s.host.AppCall(...).
//
// With -export-members, a field or method of a set type the rest of the package uses (selected, or a composite
// literal's key) is exported: renamed at its declaration, its doc comment and every use go/types resolves to it. A
// field embedding a set type the move exports is named after it, so its uses follow the type with or without the flag.
// Unexported, the field was never seen by a reflection-based encoder, so its declaration gets `json:"-"` (any value
// may reach encoding/json), and `xml:"-"`, `yaml:"-"` or `toml:"-"` where the package hands that encoder a value
// holding the struct or the struct already carries the key. A member stays unexported, with a TODO, where exporting
// it would change the program: a tag of an encoder other than "-", a struct that reaches encoding/gob, a type that
// has a member of the new name, a selector that would resolve differently, an interface's method, a method that
// implements one of the package's interfaces or would newly implement one, or a method name fmt, errors or an
// encoder look for (String, Error, MarshalJSON...).
//
// What it does not do is listed as TODO lines, each with its position: a root object with no mapping, a root type in a
// Host signature, a state field the rest of the package still reads, a method declared on the other side of the
// move's boundary from its type, a member -export-members leaves unexported. Unused imports left in rewritten files are for
// the compiler to name.
//
//persona:layer application
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type options struct {
	dir, to, field, mapFile, base, trim, tags string
	set, state, stay                          []string
	tests, exportMembers                      bool
}

func main() {
	var o options
	var set, state, stay string
	flag.StringVar(&o.dir, "dir", "internal/assistant", "the package directory")
	flag.StringVar(&set, "set", "", "comma-separated file names and prefixes (ending in _) that move")
	flag.BoolVar(&o.tests, "tests", false, "include the package's _test.go files")
	flag.StringVar(&stay, "stay", "", "comma-separated file names and prefixes that stay in the package although -set names them")
	flag.StringVar(&o.to, "to", "", "the new package's directory")
	flag.StringVar(&o.field, "field", "", "the Service field that holds the component (default: the new package's name)")
	flag.StringVar(&state, "state", "", "comma-separated Service fields that become the component's state (default: those only the set uses)")
	flag.StringVar(&o.trim, "trim", "", "a name prefix to strip when exporting")
	flag.StringVar(&o.mapFile, "map", "", "the mapping file")
	flag.StringVar(&o.base, "base", "", "the interface Host embeds, as path.Name (default: platform.Base when the map has base lines)")
	flag.StringVar(&o.tags, "tags", "", "build tags")
	flag.BoolVar(&o.exportMembers, "export-members", false, "export the fields and methods of the set's types the rest of the package uses")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: assistant_extract -set <names> -to <dir> [flags] report|host|rewrite")
		flag.PrintDefaults()
	}
	flag.Parse()
	o.set = splitList(set)
	o.state = splitList(state)
	o.stay = splitList(stay)
	if flag.NArg() != 1 || len(o.set) == 0 || o.to == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(o, flag.Arg(0), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "assistant_extract:", err)
		os.Exit(1)
	}
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// run loads the package, plans the move and does what mode asks.
func run(o options, mode string, w io.Writer) error {
	if o.field == "" {
		o.field = filepath.Base(o.to)
	}
	m, err := readMap(o.mapFile)
	if err != nil {
		return err
	}
	o.stay = append(o.stay, m.stay...) // the map's own "stay" lines, so it describes the whole move
	if o.base == "" && len(m.base) > 0 {
		path, err := importPathOf(filepath.Join(filepath.Dir(o.to), "platform"), o.tags)
		if err != nil {
			return err
		}
		o.base = path + ".Base"
	}
	p, err := load(o.dir, o.tags, o.tests)
	if err != nil {
		return err
	}
	toPath, err := newPackagePath(o.to, o.tags)
	if err != nil {
		return err
	}
	pl, err := analyze(p, o, m, toPath)
	if err != nil {
		return err
	}
	switch mode {
	case "report":
		pl.report(w)
	case "host":
		pl.host(w)
	case "rewrite":
		if err := pl.rewrite(); err != nil {
			return err
		}
		pl.todos(w)
	default:
		return fmt.Errorf("unknown mode %q (report, host or rewrite)", mode)
	}
	return nil
}

// mapping is the -map file.
type mapping struct {
	base, host, export map[string]string
	ident              map[string]identMap
	stay               []string // "stay" lines: files -set names that stay where they are, as -stay lists them
}

type identMap struct{ expr, path string }

// readMap reads the -map files, comma-separated; a later file's line for a name wins.
func readMap(files string) (mapping, error) {
	m := mapping{base: map[string]string{}, host: map[string]string{}, export: map[string]string{}, ident: map[string]identMap{}}
	for _, file := range splitList(files) {
		if err := m.read(file); err != nil {
			return m, err
		}
	}
	return m, nil
}

func (m *mapping) read(file string) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	for i, line := range strings.Split(string(b), "\n") {
		if j := strings.Index(line, "#"); j >= 0 {
			line = line[:j]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		bad := fmt.Errorf("%s:%d: want base|host|export <name> <Name>, ident <name> <expr> [path] or stay <file>",
			file, i+1)
		switch {
		case f[0] == "stay" && len(f) == 2:
			m.stay = append(m.stay, f[1])
		case f[0] == "base" && len(f) == 3:
			m.base[f[1]] = f[2]
		case f[0] == "host" && len(f) == 3:
			m.host[f[1]] = f[2]
		case f[0] == "export" && len(f) == 3:
			m.export[f[1]] = f[2]
		case f[0] == "ident" && (len(f) == 3 || len(f) == 4):
			im := identMap{expr: f[2]}
			if len(f) == 4 {
				im.path = f[3]
			}
			m.ident[f[1]] = im
		default:
			return bad
		}
	}
	return nil
}
