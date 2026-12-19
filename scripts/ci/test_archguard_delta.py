"""Exercise the delta gate against a real Go package and detached Git worktree."""
import contextlib
import io
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import archguard_delta as delta  # noqa: E402


@unittest.skipUnless(shutil.which("go"), "requires Go")
class DeltaTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.git("init", "-q")
        package = self.root / "server/internal/archguard"
        package.mkdir(parents=True)
        (self.root / "server/go.mod").write_text("module example.com/server\n\ngo 1.27.1\n")
        self.file = package / "guard_test.go"
        self.write('t.Error("Violated: existing")')
        self.git("add", ".")
        self.git("-c", "user.name=test", "-c", "user.email=me@example.com", "commit", "-qm", "base")
        self.base = self.git("rev-parse", "HEAD").strip()

    def git(self, *args):
        return subprocess.check_output(["git", "-C", str(self.root), *args], text=True)

    def write(self, body):
        self.file.write_text('package archguard\nimport "testing"\n'
                             'func TestSize(t *testing.T) { t.Run("hub.go", func(t *testing.T) { ' + body + ' }) }\n'
                             'func TestOther(t *testing.T) {}\n')

    def run_gate(self, expected):
        with contextlib.redirect_stdout(io.StringIO()) as out:
            self.assertEqual(expected, delta.check(self.root, self.base), out.getvalue())
        self.assertEqual(1, self.git("worktree", "list", "--porcelain").count("worktree "))
        return out.getvalue()

    def test_pass_runs_once_without_worktree(self):
        self.write("")
        with mock.patch.object(subprocess, "run", wraps=subprocess.run) as run:
            with contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(0, delta.check(self.root, self.base))
            self.assertEqual(1, run.call_count)
            self.assertEqual(["go", "test", "-json"], run.call_args.args[0][:3])

    def test_identical_failure_warns_and_reruns_only_the_failed_subtest(self):
        self.write('t.Log("new context"); t.Error("Violated: existing")')
        self.file.write_text("\n" + self.file.read_text())  # Move the failing line.
        with mock.patch.object(subprocess, "run", wraps=subprocess.run) as run:
            output = self.run_gate(0)
        commands = [call.args[0] for call in run.call_args_list if call.args[0][0] == "go"]
        self.assertEqual(2, len(commands))
        self.assertEqual(["-run", r"^TestSize$/^hub\.go$"], commands[1][-2:])
        self.assertIn("::warning::", output)
        self.assertIn("TestSize/hub.go", output)

    def test_new_failure_blocks_even_with_an_inherited_failure(self):
        with self.file.open("a") as f:
            f.write('func TestNew(t *testing.T) { t.Fatal("new") }\n')
        output = self.run_gate(1)
        self.assertIn("::warning::", output)
        self.assertRegex(output, r"::error::.*TestNew")

    def test_an_extra_violation_in_the_same_test_blocks(self):
        self.write('t.Error("Violated: existing"); t.Error("Violated: new")')
        self.assertIn("Violated: new", self.run_gate(1))

    def test_same_test_with_a_different_error_blocks(self):
        self.write('t.Error("different failure")')
        self.assertIn("different failure", self.run_gate(1))

    def test_build_error_is_not_an_inherited_test_failure(self):
        self.write("undefined()")
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaisesRegex(RuntimeError, "named test"):
            delta.check(self.root, self.base)

    def test_multiline_error_continuation_catches_extra_violation_on_base_red_test(self):
        target = delta.Target(
            name="multiline",
            packages=("./internal/archguard",),
            include_continuations=True,
        )
        self.write('t.Errorf("more Chinese written into the code:\\n%s", "a.go: 2 (baseline 1)")')
        self.git("add", ".")
        self.git("-c", "user.name=test", "-c", "user.email=me@example.com", "commit", "-qm", "base-multiline")
        base_multi = self.git("rev-parse", "HEAD").strip()

        # Identical multiline failure passes with warning.
        with contextlib.redirect_stdout(io.StringIO()) as out:
            self.assertEqual(0, delta.check(self.root, base_multi, suite="cross-cutting", targets=(target,)), out.getvalue())
        self.assertIn("::warning::", out.getvalue())

        # Adding a second offending line inside the same static-header t.Errorf must block.
        self.write('t.Errorf("more Chinese written into the code:\\n%s\\n%s", "a.go: 2 (baseline 1)", "b.go: 1 (baseline 0)")')
        with contextlib.redirect_stdout(io.StringIO()) as out:
            self.assertEqual(1, delta.check(self.root, base_multi, suite="cross-cutting", targets=(target,)), out.getvalue())
        self.assertIn("::error::", out.getvalue())
        self.assertIn("b.go: 1 (baseline 0)", out.getvalue())

    def test_prompt_size_ratchet_shrinking_warns_and_growing_fails(self):
        old = "fixed_prefix.main grew from 83742 to 84668 bytes; shorten the text\n"
        shrunk = "fixed_prefix.main grew from 83742 to 84600 bytes; shorten the text\n"
        grew = "fixed_prefix.main grew from 83742 to 84700 bytes; shorten the text\n"
        self.assertTrue(delta.inherited("TestPromptSizeRatchet", delta.Counter([old]), delta.Counter([shrunk])))
        self.assertFalse(delta.inherited("TestPromptSizeRatchet", delta.Counter([old]), delta.Counter([grew])))

    def test_cross_cutting_suite_targets_and_explicit_tests_exist_in_server(self):
        import re
        server = Path(__file__).resolve().parents[2] / "server"
        func_re = re.compile(r"^func (Test\w*)\(\w+ \*testing\.T\)", re.M)
        for target in delta.SUITES["cross-cutting"]:
            defined = set()
            for pkg in target.packages:
                pkg_dir = server / pkg
                test_files = sorted(pkg_dir.glob("*_test.go"))
                self.assertTrue(test_files, f"{target.name}: {pkg} has no *_test.go files")
                for tf in test_files:
                    defined.update(func_re.findall(tf.read_text(encoding="utf-8")))
            if target.run:
                m = re.fullmatch(r"\^\(?(.+?)\)?\$", target.run)
                self.assertIsNotNone(m, f"{target.name}: unexpected -run pattern {target.run}")
                for entry in m.group(1).split("|"):
                    self.assertTrue(
                        any(re.fullmatch(entry, name) for name in defined),
                        f"{target.name}: -run entry {entry!r} matches no top-level func Test* in {target.packages}",
                    )
