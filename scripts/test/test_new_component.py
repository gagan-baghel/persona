#!/usr/bin/env python3
"""scripts/gen/new_component.py writes an assistant component that builds, and keeps writing it.

The golden, server/internal/archguard/testdata/component, is a run with every flag, its report included. Here it is
written again into a temporary tree and compared byte for byte, and archguard's TestComponentScaffoldGoldenPasses
holds those same bytes to the domain rules: what this says about a fresh run therefore carries over to them. The
temporary tree also carries copies of the three files the scaffold edits, so the lines it adds to them are checked
where they land, among their neighbours.

Then one run into the repository itself, under a throwaway name, shows the code builds: the component's package is
built, vetted and its own test run, and the root's half of the wiring is type-checked in a package of its own (the
generated <name>_wire.go with its package clause renamed, beside a stand-in Service that holds the field the scaffold
added to service.go and takes platform.Base the way the root's platform_host.go gives it). In place is the only honest
way: a component names internal/assistant/platform and its testkit by the server's own module path, which only
resolves inside the server module, and compiling the assistant's root package itself costs about a minute and 17 GiB.
The three tracked files it edits are put back as soon as the scaffold has run, before anything is built, so no other
suite can read them changed; what it wrote is deleted when the run ends, however it ends.

To write the golden again after changing the scaffold, run this with COMPONENT_GOLDEN_UPDATE=1 and read the diff.
"""
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import module_classification as mc  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]
SERVER = ROOT / "server"
SCRIPT = ROOT / "scripts" / "gen" / "new_component.py"
GOLDEN = SERVER / "internal" / "archguard" / "testdata" / "component"
UPDATE = "COMPONENT_GOLDEN_UPDATE"

ASSISTANT = "server/internal/assistant"
CLASSIFICATION = "schema/module-classification.txt"
SERVICE = ASSISTANT + "/service.go"
COMPONENTS = "server/internal/archguard/assistant_components_test.go"
# The files the scaffold edits, which a tree it writes into has to carry.
EDITED = (CLASSIFICATION, SERVICE, COMPONENTS)

# The golden's command: every flag.
GOLDEN_ARGS = ["sample", "--doc", "keeps the golden of scripts/gen/new_component.py: the component every new one "
                                 "starts as, before it is written into the words of its own", "--hooks"]
# The name the run in the repository takes, which nothing else may use.
PROBE = "scaffoldprobe"
# The stand-in root package the generated <name>_wire.go is type-checked in. %s is the field service.go gained.
STUB = '''// Package %(probe)swire type-checks the root's half of what scripts/gen/new_component.py wrote: its
// %(probe)s_wire.go, with its package clause renamed, beside this stand-in for the root's *Service.
// scripts/test/test_new_component.py writes this package, builds it and deletes it.
//
//persona:layer application
package %(probe)swire

import (
\t"os"
\t"sync/atomic"

\t"github.com/nwverse/persona/server/internal/assistant/platform"
\t"github.com/nwverse/persona/server/internal/assistant/%(probe)s"
)

// Service stands in for the root's *Service: platform.Base as the root's platform_host.go gives it, and the field the
// scaffold added to service.go.
type Service struct {
\tplatform.Base
%(field)s}

// touch is an effect use, so this package's layer declaration is judged like the root's own code. Nothing calls it.
func (s *Service) touch() string { return os.Getenv("PERSONA_COMPONENT_SCAFFOLD_PROBE") }
'''


def scaffold(*args, root):
    return subprocess.run([sys.executable, "-B", str(SCRIPT), *args, "--root", str(root)], capture_output=True,
                          encoding="utf-8", timeout=120)


def seeded(work):
    """A tree laid out like this repository, with copies of the files the scaffold edits."""
    root = Path(work)
    for rel in EDITED:
        (root / rel).parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(ROOT / rel, root / rel)
    return root


def files_under(root, skip=()):
    return {p.relative_to(root).as_posix(): p.read_bytes() for p in sorted(root.rglob("*"))
            if p.is_file() and p.relative_to(root).as_posix() not in skip}


def added_lines(output, rel):
    """The lines the report says it added to rel, as they read in the file."""
    out, taking = [], False
    for line in output.splitlines():
        if line.startswith("added to " + rel):
            taking = True
        elif taking:
            if not line.strip():
                break
            out.append(line[2:])
    return out


class GenerateTests(unittest.TestCase):
    @unittest.skipUnless(shutil.which("gofmt") or shutil.which("go"), "needs gofmt")
    def test_the_golden_is_what_the_scaffold_writes(self):
        with tempfile.TemporaryDirectory(prefix="component-scaffold-") as work:
            root = seeded(work)
            before = files_under(root)
            done = scaffold(*GOLDEN_ARGS, root=root)
            self.assertEqual(done.returncode, 0, done.stderr)
            got = files_under(root, skip=set(before))
            got["report.txt"] = done.stdout.encode()
            if os.environ.get(UPDATE):
                shutil.rmtree(GOLDEN, ignore_errors=True)
                for rel, data in got.items():
                    (GOLDEN / rel).parent.mkdir(parents=True, exist_ok=True)
                    (GOLDEN / rel).write_bytes(data)
            want = files_under(GOLDEN)
        self.assertEqual(sorted(got), sorted(want), f"the golden's files differ; rerun with {UPDATE}=1")
        for rel in sorted(want):
            self.assertEqual(got[rel].decode(), want[rel].decode(), f"{rel} differs; rerun with {UPDATE}=1")

    @unittest.skipUnless(shutil.which("gofmt") or shutil.which("go"), "needs gofmt")
    def test_the_lines_it_adds_land_among_their_neighbours(self):
        with tempfile.TemporaryDirectory(prefix="component-scaffold-") as work:
            root = seeded(work)
            done = scaffold(*GOLDEN_ARGS, root=root)
            self.assertEqual(done.returncode, 0, done.stderr)
            # The package is classified as core, sorted among the assistant's other components.
            text = (root / CLASSIFICATION).read_text(encoding="utf-8")
            lines = [l for l in text.splitlines() if l.startswith("go " + ASSISTANT)]
            at = lines.index(f"go {ASSISTANT}/sample core")
            self.assertEqual(added_lines(done.stdout, CLASSIFICATION), [lines[at]])
            self.assertEqual(sorted(lines[at - 1:at + 2]), lines[at - 1:at + 2], lines[at - 1:at + 2])
            self.assertEqual(mc.classify(f"{ASSISTANT}/sample", "go", mc.parse(text)[1])[0], mc.CORE)
            # The field is the last of type Service struct, its import sorted with the other components'.
            service = (root / SERVICE).read_text(encoding="utf-8").splitlines()
            added = added_lines(done.stdout, SERVICE)
            imports = [l for l in service if l.startswith('\t"github.com/nwverse/persona/server/internal/assistant/')]
            self.assertEqual(sorted(imports), imports)
            self.assertEqual([l for l in added if l.startswith('"')],
                             ['"github.com/nwverse/persona/server/internal/assistant/sample"'])
            self.assertIn('\t"github.com/nwverse/persona/server/internal/assistant/sample"', imports)
            field = [l for l in added if not l.startswith('"')]
            start = service.index("type Service struct {")
            end = next(i for i in range(start, len(service)) if service[i] == "}")
            self.assertEqual(service[end - len(field):end], ["\t" + l for l in field])
            self.assertLess(start, end - len(field))
            # The hooks row is the newest component's, last in componentHooks, and counts the hooks there are: none.
            rows = (root / COMPONENTS).read_text(encoding="utf-8").split("}{\n")[1].split("\n}\n")[0].splitlines()
            # The report shows the row without the padding gofmt aligns its comment with (new_component.py's shown).
            self.assertEqual(re.sub(r" {2,}//", " //", rows[-1]), "\t" + added_lines(done.stdout, COMPONENTS)[0])
            self.assertIn('{"internal/assistant/sample/hooks.go", 0}', rows[-1])

    @unittest.skipUnless(shutil.which("gofmt") or shutil.which("go"), "needs gofmt")
    def test_without_hooks_it_writes_no_hooks_file_and_no_row(self):
        with tempfile.TemporaryDirectory(prefix="component-scaffold-") as work:
            root = seeded(work)
            before = files_under(root)
            done = scaffold(*[a for a in GOLDEN_ARGS if a != "--hooks"], root=root)
            self.assertEqual(done.returncode, 0, done.stderr)
            self.assertEqual(sorted(files_under(root, skip=set(before))),
                             [f"{ASSISTANT}/sample/host.go", f"{ASSISTANT}/sample/sample.go",
                              f"{ASSISTANT}/sample/sample_test.go", f"{ASSISTANT}/sample_wire.go"])
            self.assertEqual((root / COMPONENTS).read_bytes(), before[COMPONENTS])
            self.assertNotIn("hooks", done.stdout)

    def test_it_refuses_a_name_the_tree_or_the_rules_would(self):
        cases = {
            ("Sample",): "a component's name is its Go package name",
            ("owner_words",): "a component's name is its Go package name",
            ("type",): "is a Go keyword",
            ("platform",): "a name the component's own files already use",
            ("availability",): f"already classifies {ASSISTANT}/availability",
            ("models",): f"already classifies {ASSISTANT}/models",
            ("taken",): "the root package already names takenHost",
            ("kept",): "the root package already names keptComponent",
            ("held",): "the root package already names held",
        }
        with tempfile.TemporaryDirectory(prefix="component-scaffold-") as work:
            root = seeded(work)
            # A root file naming what an adapter, a Service field and an accessor of those names would collide with.
            (root / ASSISTANT / "taken.go").write_text(
                "package assistant\n\ntype takenHost struct{}\n\ntype book struct {\n"
                "\tkeptComponent int\n}\n\nfunc (s *Service) held() int { return 0 }\n", encoding="utf-8", newline="\n")
            before = files_under(root)
            for args, says in cases.items():
                done = scaffold(*args, "--doc", "is refused", root=root)
                self.assertEqual(done.returncode, 2, (args, done.stdout))
                self.assertIn(says, done.stderr, args)
            for args in (("sample", "--doc", "Package sample is refused"), ("sample", "--doc", "   ")):
                done = scaffold(*args, root=root)
                self.assertEqual(done.returncode, 2, (args, done.stdout))
                self.assertIn('--doc is one sentence that follows "Package <name> "', done.stderr)
            self.assertEqual(files_under(root), before)

    @unittest.skipUnless(shutil.which("gofmt") or shutil.which("go"), "needs gofmt")
    def test_it_refuses_a_component_that_exists(self):
        with tempfile.TemporaryDirectory(prefix="component-scaffold-") as work:
            root = seeded(work)
            first = scaffold("sample", "--doc", "is written once", root=root)
            self.assertEqual(first.returncode, 0, first.stderr)
            before = files_under(root)
            second = scaffold("sample", "--doc", "is written again", root=root)
            self.assertEqual(second.returncode, 2)
            self.assertIn("exists: the scaffold starts a component, it never writes over one", second.stderr)
            self.assertEqual(files_under(root), before)

    def test_the_help_says_what_each_flag_writes(self):
        helped = subprocess.run([sys.executable, "-B", str(SCRIPT), "--help"], capture_output=True, encoding="utf-8",
                                timeout=60)
        self.assertEqual(helped.returncode, 0, helped.stderr)
        for said in ("--doc", "--hooks", "--root", "<name>_wire.go", "host.go", "//persona:layer application",
                     CLASSIFICATION, COMPONENTS, "TestAssistantRootOnlyShrinks"):
            self.assertIn(said, helped.stdout, said)


def go_env():
    env = dict(os.environ, GOWORK="off")
    flags = env.get("GOFLAGS", "").split()
    if "-trimpath" not in flags:
        flags.append("-trimpath")
    env["GOFLAGS"] = " ".join(flags)
    return env


def go(*args, timeout=600):
    return subprocess.run(["go", *args], cwd=SERVER, env=go_env(), capture_output=True, encoding="utf-8",
                          timeout=timeout)


@unittest.skipUnless(shutil.which("go") and (ROOT / ".git").exists(), "needs go and this repository")
class BuildTests(unittest.TestCase):
    """One run into the repository under PROBE's name: what it wrote builds, vets and passes its own test."""

    @classmethod
    def setUpClass(cls):
        cls.dir = ROOT / ASSISTANT / PROBE
        cls.wire = ROOT / ASSISTANT / f"{PROBE}_wire.go"
        cls.stub = ROOT / ASSISTANT / (PROBE + "wire")
        kept = {rel: (ROOT / rel).read_bytes() for rel in EDITED}
        # A run killed outright (SIGKILL, a pulled plug) runs no cleanup, and what it leaves behind does not just fail
        # this suite: the untracked <PROBE>_wire.go names a Service field that went back, so the assistant's root
        # package stops compiling for everyone in the clone. Heal that here rather than only reporting it. A tracked
        # file still carrying the probe's lines cannot be healed, because `kept` would bake them in as the baseline,
        # so say exactly what to undo instead.
        baked = [rel for rel, data in kept.items() if PROBE.encode() in data]
        if baked:
            raise AssertionError(
                f"{', '.join(baked)} still carry {PROBE}'s lines from a run that was killed. Restore them with "
                f"`git checkout -- {' '.join(baked)}`, then run this again; it deletes what else was left behind.")
        cls.clean(kept)
        cls.addClassCleanup(cls.clean, kept)
        done = scaffold(PROBE, "--doc", "proves the component scaffold writes code that builds", "--hooks", root=ROOT)
        # The lists go back before anything else reads them; what it wrote is untracked, so only this suite sees it.
        for rel, data in kept.items():
            (ROOT / rel).write_bytes(data)
        if done.returncode != 0:
            raise AssertionError(done.stderr)
        cls.report = done.stdout
        cls.field = [l for l in added_lines(done.stdout, SERVICE) if not l.startswith('"')]

    @classmethod
    def clean(cls, kept):
        shutil.rmtree(cls.dir, ignore_errors=True)
        shutil.rmtree(cls.stub, ignore_errors=True)
        if cls.wire.exists():
            cls.wire.unlink()
        for rel, data in kept.items():
            if (ROOT / rel).read_bytes() != data:
                (ROOT / rel).write_bytes(data)
        left = [p for p in (cls.dir, cls.wire, cls.stub) if p.exists()]
        assert not left, f"the probe left {left} behind"

    def test_what_it_wrote_is_formatted(self):
        listed = subprocess.run(["gofmt", "-l", str(self.dir), str(self.wire)], capture_output=True, encoding="utf-8",
                                timeout=120)
        self.assertEqual(listed.returncode, 0, listed.stderr)
        self.assertEqual(listed.stdout.split(), [])

    def test_the_component_builds_vets_and_passes_its_own_test(self):
        pkg = f"./internal/assistant/{PROBE}/"
        vet = go("vet", pkg)
        self.assertEqual(vet.returncode, 0, vet.stdout + vet.stderr)
        tested = go("test", "-count=1", pkg)
        self.assertEqual(tested.returncode, 0, tested.stdout + tested.stderr)
        self.assertIn(f"assistant/{PROBE}", tested.stdout)

    def test_the_roots_half_type_checks_on_the_field_it_added(self):
        self.stub.mkdir(exist_ok=True)
        text = self.wire.read_text(encoding="utf-8")
        self.assertTrue(text.startswith("package assistant\n"), text[:40])
        (self.stub / "wire.go").write_text(text.replace("package assistant\n", f"package {PROBE}wire\n", 1),
                                           encoding="utf-8", newline="\n")
        (self.stub / "service.go").write_text(STUB % {
            "probe": PROBE, "field": "".join("\t" + l + "\n" for l in self.field)}, encoding="utf-8", newline="\n")
        built = go("build", f"./internal/assistant/{PROBE}wire/")
        self.assertEqual(built.returncode, 0, built.stdout + built.stderr)
        shutil.rmtree(self.stub)


if __name__ == "__main__":
    unittest.main()
