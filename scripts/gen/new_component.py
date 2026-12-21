#!/usr/bin/env python3
"""Start an assistant component, so a new feature is cheaper to write there than in the assistant's root package.

    python3 scripts/gen/new_component.py <name> --doc "<one sentence>" [--hooks]

The root package only shrinks (docs/server/architecture.md "The assistant root package"), so a new feature goes into a
component package of its own. This writes one that builds and whose own tests pass on the first run: the component on
its Host, the Host over platform.Base and nothing else, a test on a platformtest fake Host (so the component needs no
*Service), the root's adapter and accessor in the form #23973 settled on, the Service field that accessor reads, and
the list entries a new package needs. Edit what it writes into the component's own words; `(cd server && go test
./internal/assistant/<name>/)` runs its tests without compiling the root. It refuses a name the tree already uses.

What it writes:

  server/internal/assistant/<name>/<name>.go       the package doc with //persona:layer application, the Component
                                                   struct holding its Host, and New(h Host) *Component
  server/internal/assistant/<name>/host.go         Host: platform.Base and nothing else, with what belongs in a Host
                                                   and what belongs in a shared platform port
  server/internal/assistant/<name>/<name>_test.go  New on a platformtest fake Host: the component takes no *Service
  server/internal/assistant/<name>/hooks.go        with --hooks only: the home of the root tests' entry points
  server/internal/assistant/<name>_wire.go         the root's side: the <name>Host adapter (platform.Base and the
                                                   Service in a field) and the accessor that makes it on first use

What it adds to the lists a new package needs:

  schema/module-classification.txt                          go server/internal/assistant/<name> core
  server/internal/assistant/service.go                      the Service field the accessor reads, and its import
  server/internal/archguard/assistant_components_test.go    with --hooks, the component's componentHooks row

The flags:

  --doc "<one sentence>"     the sentence after "Package <name> ": what the component keeps or decides
  --hooks                    also write hooks.go and its componentHooks row, for a component whose state the root's
                             integration tests read through the Service. A component no root test reads needs none.
  --root <dir>               the tree to write under, laid out like this repository (default: this repository)

The root ratchet counts the wire file and the Service field this adds (TestAssistantRootOnlyShrinks), so the PR that
wires a component moves at least as much out of the root, or carries a row granted in #7891.
"""
import argparse
import difflib
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import textwrap

ROOT = Path(__file__).resolve().parents[2]
SERVER = ROOT / "server"
ASSISTANT = "server/internal/assistant"
CLASSIFICATION = "schema/module-classification.txt"
SERVICE = ASSISTANT + "/service.go"
COMPONENTS = "server/internal/archguard/assistant_components_test.go"
PLATFORM = "github.com/nwverse/persona/server/internal/assistant/platform"
WIDTH = 120
GO_KEYWORDS = {"break", "case", "chan", "const", "continue", "default", "defer", "else", "fallthrough", "for", "func",
               "go", "goto", "if", "import", "interface", "map", "package", "range", "return", "select", "struct",
               "switch", "type", "var"}
# The names the files this writes already use for something else, which a component of that name would shadow.
TAKEN = {"assistant", "component", "host", "hooks", "new", "platform", "platformtest", "service", "sync", "testing"}


class Refused(Exception):
    """A request the scaffold turns down, with what to do instead."""


def declares(text, name):
    """Whether a Go file's text declares name as a Service method, a type, or a field of a struct."""
    return any(re.search(pattern % re.escape(name), text, re.M)
               for pattern in (r"^func \(s \*?Service\) %s\(", r"^type %s[ \t]", r"^\t%s[ \t]+[\w*.\[\]]"))


def comment(text, indent=""):
    """text as // lines no wider than WIDTH."""
    lines = textwrap.wrap(" ".join(text.split()), WIDTH - len(indent) - 3, break_long_words=False,
                          break_on_hyphens=False)
    return "".join(f"{indent}// {line}\n" for line in lines)


class Component:
    """What the flags ask for, checked against the tree it is written into."""

    def __init__(self, args):
        self.root = args.root
        self.name = args.name.strip()
        self.hooks = args.hooks
        if not re.fullmatch(r"[a-z][a-z0-9]*", self.name):
            raise Refused(f"{args.name}: a component's name is its Go package name, lowercase letters and digits "
                          "(availability, ownerwords), since it is also the root's accessor and its directory")
        if self.name in GO_KEYWORDS:
            raise Refused(f"{self.name} is a Go keyword")
        if self.name in TAKEN:
            raise Refused(f"{self.name} is a name the component's own files already use: give it another")
        self.doc = " ".join(args.doc.split())
        if not self.doc or self.doc.startswith("Package "):
            raise Refused('--doc is one sentence that follows "Package <name> " (--doc "keeps ...")')
        if not self.doc.endswith("."):
            self.doc += "."
        self.dir = self.root / ASSISTANT / self.name
        self.wire = self.root / ASSISTANT / f"{self.name}_wire.go"
        self.refuse_what_the_tree_has()

    def refuse_what_the_tree_has(self):
        """What a name the root package or the lists already use would collide with."""
        for path in (self.dir, self.wire):
            if path.exists():
                raise Refused(f"{os.path.relpath(path, self.root)} exists: the scaffold starts a component, it never "
                              "writes over one")
        line = f"go {ASSISTANT}/{self.name} "
        text = self.read(CLASSIFICATION)
        if any(l.startswith(line) for l in text.splitlines()):
            raise Refused(f"{CLASSIFICATION} already classifies {ASSISTANT}/{self.name}")
        names = [(f"{self.name}Host", "the adapter this writes"), (f"{self.name}Component", "the Service field"),
                 (self.name, "the accessor")]
        for path in sorted((self.root / ASSISTANT).glob("*.go")):
            text = path.read_text(encoding="utf-8")
            for name, what in names:
                if declares(text, name):
                    raise Refused(f"the root package already names {name} "
                                  f"({os.path.relpath(path, self.root)}), which is {what}: give the component "
                                  "another name")

    def read(self, rel):
        path = self.root / rel
        if not path.is_file():
            raise Refused(f"{rel} is not in {self.root}: --root is a tree laid out like this repository")
        return path.read_text(encoding="utf-8")

    # What it writes.

    def files(self):
        """The new files, by path from the repository root, in the order the report names them."""
        name = self.name
        out = [(f"{ASSISTANT}/{name}/{name}.go", self.component_go()), (f"{ASSISTANT}/{name}/host.go", self.host_go())]
        if self.hooks:
            out.append((f"{ASSISTANT}/{name}/hooks.go", self.hooks_go()))
        out.append((f"{ASSISTANT}/{name}/{name}_test.go", self.test_go()))
        out.append((f"{ASSISTANT}/{name}_wire.go", self.wire_go()))
        return out

    def component_go(self):
        name = self.name
        return (comment(f"Package {name} {self.doc} It is one component of the assistant "
                        '(docs/server/architecture.md "The assistant root package"): it keeps its own state, it '
                        f"reaches the rest of the assistant only through its Host (host.go), and the root reaches it "
                        f"only through the methods it exports (the root's {name}_wire.go).")
                + "//\n//persona:layer application\n"
                + f"package {name}\n\n"
                + 'import "sync"\n\n'
                + comment(f"Component is the {name} component on a Host: what it keeps and what it decides, both its "
                          f"own. A Service gets it at its first use (the root's {name}_wire.go), so a test that "
                          "builds a Service as a literal gets one too.")
                + "type Component struct {\n"
                + "\thost Host\n\n"
                + comment("mu guards the component's own state, which goes in the fields below it. State the root "
                          "keeps instead is a field of its Service, and the component reaches it through its Host.",
                          "\t")
                + "\tmu sync.Mutex\n"
                + "}\n\n"
                + comment(f"New is the {name} component on h, with no state yet.")
                + "func New(h Host) *Component { return &Component{host: h} }\n")

    def host_go(self):
        name = self.name
        return (f"package {name}\n\n"
                + f'import "{PLATFORM}"\n\n'
                + comment(f"Host is what the {name} component takes from the rest of the assistant: the platform's "
                          "base (the store, the user's language and time zone, the calls to the machines and to the "
                          "hub's apps, the sessions and devices, the events, the pushes, the run's context and the "
                          "log), and nothing else yet.")
                + "//\n"
                + comment("What belongs here is what this component alone asks of another part of the assistant, one "
                          "value or one answer at a time, each method named in the component's own words and answered "
                          f"by the root's {name}_wire.go. A collaborator does not: a Host that hands over another "
                          "component, or a helper that hands out more methods, is the root package with another "
                          "import path. What many components ask for does not either: that is a narrow port of "
                          "internal/assistant/platform, declared beside platform.Base, so the root answers it once "
                          "for all of them.")
                + "//\n"
                + comment("The width guard holds this (#24451): it counts the methods a Host declares over "
                          "platform.Base, caps a new component's at 30, and lets the count only fall. A method that "
                          "is no longer asked for goes, here and in the root's adapter.")
                + "type Host interface {\n\tplatform.Base\n}\n")

    def hooks_go(self):
        return (f"package {self.name}\n\n"
                + comment(f"The {self.name} component's test hooks: what only the root's integration tests take of "
                          "the component's state, because those tests still run it through the whole Service. A hook "
                          "is a debt of the move, not part of the component's surface: each one goes when the last "
                          "root test that uses it moves into this package (docs/server/architecture.md \"The "
                          "assistant root package\").")
                + "//\n"
                + comment("Archguard's componentHooks row counts what this file declares and only lets the count "
                          "fall, so set the row to the hooks written here as they are written, and lower it as they "
                          "go. A hook's name is the component's own: a name production code could use by accident can "
                          "never be deleted."))

    def test_go(self):
        return (f"package {self.name}\n\n"
                + "import (\n\t\"testing\"\n\n"
                + f'\t"{PLATFORM}/platformtest"\n)\n\n'
                + comment("fakeHost is the component's Host in its tests: the platform's fake, and the answers the "
                          "Host asks of the other parts of the assistant, which this struct gains as the Host does.")
                + "type fakeHost struct {\n\t*platformtest.FakeBase\n}\n\n"
                + comment("New builds the component on a fake Host alone, so the component's tests compile and run "
                          "without the assistant's root package, which is what a component is for "
                          '(docs/server/architecture.md "The assistant root package"). A test of what the component '
                          "keeps or decides goes beside this one, on the same fake.")
                + "func TestNewTakesNoService(t *testing.T) {\n"
                + "\tc := New(fakeHost{platformtest.NewBase(t)})\n"
                + "\tif c.host.Store() == nil {\n"
                + "\t\tt.Fatal(\"the component's Host hands it no store\")\n"
                + "\t}\n}\n")

    def wire_go(self):
        name = self.name
        return ("package assistant\n\n"
                + f'import (\n\t"{PLATFORM}"\n\t"github.com/nwverse/persona/server/internal/assistant/{name}"\n)\n\n'
                + comment(f"The {name} component's side of the root package (internal/assistant/{name}): what the "
                          "component asks of the rest of the assistant, each method named in the component's own "
                          "words and answered here. Nothing else of the component belongs in the root: its state and "
                          'its behaviour are its own (docs/server/architecture.md "The assistant root package").')
                + "\n"
                + comment(f"{name} is the Service's {name} component (internal/assistant/{name}). A Service gets it "
                          "at its first use, a Service a test builds as a literal too.")
                + f"func (s *Service) {name}() *{name}.Component {{\n"
                + f"\tif c := s.{name}Component.Load(); c != nil {{\n\t\treturn c\n\t}}\n"
                + f"\ts.{name}Component.CompareAndSwap(nil, {name}.New({name}Host{{s, s}}))\n"
                + f"\treturn s.{name}Component.Load()\n}}\n\n"
                + comment(f"{name}Host is the {name} component's Host: the Service it forwards to, held in a field "
                          "(platform_host.go says why). A method the component asks for goes below, one line "
                          "forwarding to h.s; the adapter never embeds *Service, which would make the compiler write "
                          "it a wrapper for each of the Service's thousands of methods (#23973).")
                + f"type {name}Host struct {{\n\tplatform.Base\n\ts *Service\n}}\n\n"
                + f"var _ {name}.Host = {name}Host{{}}\n")

    # What it adds to the lists.

    def edits(self):
        """The edited files, each (path from the repository root, its text now, its text after, where in it)."""
        out = [self.classified(), self.serviced()]
        if self.hooks:
            out.append(self.componented())
        return out

    def classified(self):
        """module-classification.txt with the component's package among its neighbours."""
        unit = f"{ASSISTANT}/{self.name}"
        was = self.read(CLASSIFICATION)
        lines = was.splitlines(True)
        at = None
        for i, text in enumerate(lines):
            if not text.startswith(f"go {ASSISTANT}/"):
                continue
            at = i if text.split()[1] > unit else i + 1
            if text.split()[1] > unit:
                break
        if at is None:
            raise Refused(f"{CLASSIFICATION} classifies no package under {ASSISTANT}: add the line by hand")
        lines.insert(at, f"go {unit} core\n")
        return CLASSIFICATION, was, "".join(lines), ""

    def serviced(self):
        """service.go with the field the accessor reads, and the component's import."""
        name = self.name
        added = (comment(f"{name}Component is the {name} component ({name}_wire.go: {name}() reads it, and makes it "
                         "for a Service a test builds as a literal).", "\t")
                 + f"\t{name}Component atomic.Pointer[{name}.Component]\n")
        was = self.read(SERVICE)
        lines = was.splitlines(True)
        imp = f'\t"github.com/nwverse/persona/server/internal/assistant/{name}"\n'
        if '\t"sync/atomic"\n' not in lines:
            raise Refused(f"{SERVICE} does not import sync/atomic, which the field needs: add the field by hand")
        own = [i for i, text in enumerate(lines)
               if text.startswith('\t"github.com/nwverse/persona/server/internal/')]
        if not own:
            raise Refused(f"{SERVICE} imports no package of this module: add the import by hand")
        after = [i for i in own if lines[i] > imp]
        lines.insert(after[0] if after else own[-1] + 1, imp)
        start = next((i for i, text in enumerate(lines) if text == "type Service struct {\n"), None)
        if start is None:
            raise Refused(f"{SERVICE} declares no Service struct: add the field by hand")
        end = next((i for i in range(start, len(lines)) if lines[i] == "}\n"), None)
        if end is None:
            raise Refused(f"{SERVICE}'s Service struct does not end: add the field by hand")
        lines.insert(end, added)
        return SERVICE, was, "".join(lines), "the import and the field in type Service struct"

    def componented(self):
        """assistant_components_test.go with the component's componentHooks row, which counts its hooks.go."""
        row = (f'\t{{"internal/assistant/{self.name}/hooks.go", 0}}, '
               f"// the root's integration tests that read the {self.name} component's state; none written yet\n")
        was = self.read(COMPONENTS)
        lines = was.splitlines(True)
        start = next((i for i, text in enumerate(lines) if text.startswith("var componentHooks = ")), None)
        if start is None:
            raise Refused(f"{COMPONENTS} declares no componentHooks: add the row by hand")
        literal = next((i for i in range(start, len(lines)) if lines[i] == "}{\n"), None)
        end = next((i for i in range(literal or start, len(lines)) if lines[i] == "}\n"), None)
        if literal is None or end is None:
            raise Refused(f"{COMPONENTS}'s componentHooks does not end: add the row by hand")
        lines.insert(end, row)
        return COMPONENTS, was, "".join(lines), "in componentHooks"


# Writing.

def gofmt():
    found = shutil.which("gofmt")
    if found:
        return found
    go = shutil.which("go")
    if go:
        root = subprocess.run([go, "env", "GOROOT"], capture_output=True, encoding="utf-8", timeout=60).stdout.strip()
        candidate = Path(root) / "bin" / "gofmt"
        if candidate.is_file():
            return str(candidate)
    raise Refused("gofmt is not on PATH: the scaffold formats what it writes with Go's own formatter")


def formatted(files):
    """files, each (path, text), with Go's own formatter run over every .go text."""
    tool = gofmt()
    out = []
    for name, text in files:
        if not name.endswith(".go"):
            out.append((name, text))
            continue
        # Bytes both ways: a text pipe would hand gofmt CRLF on Windows and decode in the locale's code page.
        done = subprocess.run([tool], input=text.encode("utf-8"), capture_output=True, timeout=60)
        if done.returncode != 0:
            raise RuntimeError(f"gofmt refused {name}, a bug in the scaffold:\n"
                               f"{done.stderr.decode('utf-8', 'replace')}\n{text}")
        out.append((name, done.stdout.decode("utf-8")))
    return out


def collapsed(text):
    """text with the padding gofmt aligns a trailing comment with collapsed to one space: that padding follows the
    widest of a line's neighbours, so it says nothing about the line itself."""
    return re.sub(r" {2,}//", " //", text)


def inserted(was, now):
    """The lines now has that was did not, collapsed: what the report shows of an edited file, as the file reads after
    it, without counting a neighbour gofmt only realigned."""
    diff = difflib.unified_diff(collapsed(was).splitlines(), collapsed(now).splitlines(), n=0, lineterm="")
    return [line[1:] for line in diff if line.startswith("+") and not line.startswith("+++")]


def parser():
    p = argparse.ArgumentParser(prog="new_component.py", description=__doc__.split("\n\n", 1)[0],
                                epilog=__doc__.split("\n\n", 1)[1],
                                formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("name", help="the component's Go package name, under server/internal/assistant/")
    p.add_argument("--doc", required=True, help="the one sentence after 'Package <name> '")
    p.add_argument("--hooks", action="store_true",
                   help="also write hooks.go and its componentHooks row, for a component whose state the root's "
                        "integration tests read through the Service")
    p.add_argument("--root", type=Path, default=ROOT,
                   help="the tree to write under, laid out like this repository (default: this repository)")
    return p


def told(text):
    """One line of the report's advice, wrapped, its later lines indented under the first."""
    return textwrap.fill(" ".join(text.split()), WIDTH, initial_indent="  ", subsequent_indent="    ")



def report(c, files, edits):
    """What it wrote, what it added to which list, and what to do next."""
    out = [f"new_component.py: the {c.name} component, {ASSISTANT}/{c.name}", "", "wrote:"]
    out += [f"  {name}" for name, _ in files]
    for name, _, where, added in edits:
        out += ["", f"added to {name}{', ' + where if where else ''}:"]
        out += ["  " + line.lstrip("\t") for line in added]
    out += ["", "next:",
            told(f"(cd server && go test ./internal/assistant/{c.name}/) runs the component's own tests, without "
                 "compiling the root package"),
            told(f"write what the component keeps and what it decides in {c.name}.go; a method it needs of the rest "
                 f"of the assistant goes into its Host (host.go) and is answered in {c.name}_wire.go")]
    if c.hooks:
        out.append(told("set the componentHooks row to the number of hooks hooks.go declares as you write them; from "
                        "then on the row only falls"))
    out.append(told("the root ratchet counts the wire file and the Service field: move at least as much out of the "
                    'root in the same PR (docs/server/architecture.md "The assistant root package")'))
    return "\n".join(out)


def main(argv=None):
    args = parser().parse_args(sys.argv[1:] if argv is None else argv)
    try:
        c = Component(args)
        files = formatted(c.files())
        asked = c.edits()
        edits = [(name, now, where, inserted(was, now))
                 for (name, now), (_, was, _, where) in zip(formatted([(n, t) for n, _, t, _ in asked]), asked)]
    except Refused as refused:
        print(f"new_component.py: {refused}", file=sys.stderr)
        return 2
    for name, text in files:
        path = args.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8", newline="\n")
    for name, text, _, _ in edits:
        (args.root / name).write_text(text, encoding="utf-8", newline="\n")
    print(report(c, files, edits))
    return 0


if __name__ == "__main__":
    sys.exit(main())
