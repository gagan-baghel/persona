"""scripts/test/fake_exe.py: a test's fake tool starts on every OS, by name and by path, from Python and from bash
(#32687); and the guard that keeps new test files from writing #! fakes by hand."""
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts" / "test"))
import fake_exe  # noqa: E402
sys.path.insert(0, str(ROOT / "scripts"))
import host_bash  # noqa: E402

# What a test may hand a fake: spaces, nothing, quotes, backslashes, and what a shell or cmd.exe would expand.
ARGUMENTS = ["one argument", "", "--flag", "a;$b", 'quote"inside', "back\\slash\\", "\\", "*.go", "~", "$HOME",
             "%PATH%", "a&b|c", "'single'", "中文"]


class WriteTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="fake exe ")  # a space, as in a Windows profile's path
        self.addCleanup(directory.cleanup)
        self.bin = Path(directory.name, "bin")
        self.bin.mkdir()
        self.env = dict(os.environ, PATH=str(self.bin) + os.pathsep + os.environ.get("PATH", ""))

    def run_program(self, program, *arguments, **options):
        return subprocess.run([str(program), *arguments], capture_output=True, encoding="utf-8", timeout=60,
                              env=self.env, **options)

    def test_a_python_fake_gets_its_arguments_stdin_and_exit_status(self):
        program = fake_exe.write(self.bin / "tool", fake_exe.PYTHON + "import json, sys\n"
                                 "print(json.dumps(sys.argv[1:]))\nprint(sys.stdin.read(), end='')\nsys.exit(3)\n")
        result = self.run_program(program, *ARGUMENTS, input="piped\n")
        self.assertEqual(3, result.returncode, result.stderr)
        # "\n" line ends as on macOS and Linux: Python on Windows writes "\r\n", and a bash caller keeps the "\r".
        self.assertEqual(json.dumps(ARGUMENTS) + "\npiped\n", result.stdout)

    def test_a_shell_fake_gets_its_arguments_stdin_and_exit_status(self):
        program = fake_exe.write(self.bin / "tool", "#!/bin/sh\nprintf '[%s]\\n' \"$@\"\ncat\nexit 4\n")
        result = self.run_program(program, *ARGUMENTS, input="piped\n")
        self.assertEqual(4, result.returncode, result.stderr)
        self.assertEqual("".join("[%s]\n" % argument for argument in ARGUMENTS) + "piped\n", result.stdout)

    def test_python_code_under_test_finds_the_fake_by_name(self):
        # What CreateProcess gets wrong for a script: a bare name, looked up on the PATH the code under test has.
        fake_exe.write(self.bin / "tool", '#!/bin/sh\necho "fake tool $1"\n')
        code = "import subprocess, sys; sys.exit(subprocess.run(['tool', 'x']).returncode)"
        result = subprocess.run([sys.executable, "-c", code], env=self.env, capture_output=True, encoding="utf-8",
                                timeout=60)
        self.assertEqual((0, "fake tool x\n"), (result.returncode, result.stdout), result.stderr)

    @unittest.skipUnless(host_bash.available(), "needs bash")
    def test_bash_runs_the_fake_by_name_and_by_path(self):
        fake_exe.write(self.bin / "tool", fake_exe.PYTHON + "import sys\nprint('fake', *sys.argv[1:])\n")
        script = 'tool a "b c"; "$1/tool" d; command -v tool >/dev/null && echo found'
        result = subprocess.run([host_bash.bash_path(), "-c", script, "bash", self.bin.as_posix()], env=self.env,
                                capture_output=True, encoding="utf-8", timeout=60)
        self.assertEqual("fake a b c\nfake d\nfound\n", result.stdout, result.stderr)

    def test_the_script_sits_in_the_directory_it_was_written_to(self):
        # A fake that logs beside itself through $0 (test_deployed_commits' gh) finds the same directory on every OS.
        program = fake_exe.write(self.bin / "tool", '#!/bin/sh\necho "$*" >> "$(dirname "$0")/calls"\n')
        self.assertEqual(self.bin, program.parent)
        self.run_program(program, "one", "two")
        self.assertEqual("one two\n", (self.bin / "calls").read_text(encoding="utf-8"))

    def test_the_script_keeps_newline_line_ends(self):
        fake_exe.write(self.bin / "tool", "#!/bin/sh\necho one\necho two\n")
        script = next(path for path in self.bin.iterdir() if path.suffix != ".exe")
        self.assertNotIn(b"\r", script.read_bytes())

    def test_a_fake_starts_with_the_line_that_names_what_runs_it(self):
        with self.assertRaisesRegex(ValueError, "#! line"):
            fake_exe.write(self.bin / "tool", "echo no interpreter\n")

    @unittest.skipUnless(fake_exe.WINDOWS, "the Windows launcher's job (a killed POSIX script's children live on too)")
    def test_killing_the_fake_ends_what_it_started(self):
        mark = self.bin / "still-running"
        child = "import pathlib, time; time.sleep(4); pathlib.Path(%r).write_text('yes')" % str(mark)
        program = fake_exe.write(self.bin / "hang", fake_exe.PYTHON + "import subprocess, sys, time\n"
                                 "subprocess.Popen([sys.executable, '-c', %r])\ntime.sleep(60)\n" % child)
        with self.assertRaises(subprocess.TimeoutExpired):
            subprocess.run([str(program)], capture_output=True, timeout=2)
        time.sleep(5)
        self.assertFalse(mark.exists(), "the fake's child outlived the killed fake")


class WindowsCommandTests(unittest.TestCase):
    """A fake's #! line, and the Windows command that runs it."""

    def test_python_and_shell_scripts(self):
        with tempfile.TemporaryDirectory() as directory:
            git_bin = Path(directory, "Git", "bin")
            git_bin.mkdir(parents=True)
            bash, sh = git_bin / "bash.exe", git_bin / "sh.exe"
            bash.write_bytes(b"")
            sh.write_bytes(b"")
            python = [sys.executable, "-c", fake_exe.PYTHON_START]
            unbuffered = [sys.executable, "-u", "-c", fake_exe.PYTHON_START]
            with mock.patch.object(fake_exe.host_bash, "bash", return_value=str(bash)):
                for line, command in ((sys.executable, python), ("/usr/bin/env python3", python),
                                      ("/usr/bin/python3", python), ("/usr/bin/env -S python3 -u", unbuffered),
                                      ("/bin/sh", [str(sh)]), ("/usr/bin/env sh", [str(sh)]),
                                      ("/bin/bash -e", [str(bash), "-e"]), ("/usr/bin/env bash", [str(bash)]),
                                      (str(bash), [str(bash)])):
                    with self.subTest(line=line):
                        self.assertEqual(command, fake_exe.windows_command(line))
                with self.assertRaisesRegex(ValueError, "no Windows program for #!/usr/bin/env node"):
                    fake_exe.windows_command("/usr/bin/env node")

    def test_the_compiler_is_the_dotnet_frameworks(self):
        with tempfile.TemporaryDirectory() as directory:
            compiler = Path(directory, "Microsoft.NET", "Framework64", "v4.0.30319", "csc.exe")
            compiler.parent.mkdir(parents=True)
            compiler.write_bytes(b"")
            self.assertEqual(compiler, fake_exe.csc({"SystemRoot": directory}))
            with self.assertRaisesRegex(fake_exe.FakeExeUnavailable, "csc.exe"):
                fake_exe.csc({"SystemRoot": str(Path(directory, "elsewhere"))})


# A string literal that starts a script (#!), and a chmod that gives the owner the executable bit.
HASH_BANG = re.compile(r"""(?<![\w'"])[rRbBfF]{0,2}(?:'''|\"\"\"|'|")#!""")
EXECUTABLE = re.compile(r"""\bchmod\((?:[^()]|\([^()]*\))*?"""
                        r"""(?:0o[0-7]?[1357][0-7]{2}\b|S_IX\w*|S_IEXEC|S_IRWXU|0o111)""")
# Test files that still write a #! file and set an executable bit by hand. A fake tool written that way can't start on
# Windows: move it to fake_exe.write() when you work on the file, then take the file off this list. It only shrinks.
HAND_WRITTEN = {
    "scripts/ci/test_affected.py",
    "scripts/ci/test_android_shards.py",
    "scripts/ci/test_changed_ratchets.py",
    "scripts/ci/test_ci.py",
    "scripts/ci/test_merge_assistant_root.py",
    "scripts/ci/test_release_pr_workflow.py",
    "scripts/ci/test_server_module_steps.py",
    "scripts/ci/test_voice_package_record.py",
    "scripts/deploy/test_compressed_publish.py",
    "scripts/deploy/test_db_sh.py",
    "scripts/deploy/test_deploy_hardening.py",
    "scripts/deploy/test_deployed_commits.py",
    "scripts/operations/test_autorelease.py",
    "scripts/operations/test_operation_lock.py",
    "scripts/operations/test_pr_watch_integration.py",
    "scripts/operations/test_pr_watch_repair_integration.py",
    "scripts/release/test_manager_transport.py",
    "scripts/release/test_publish_download_verification.py",
    "scripts/release/test_publish_site_relay.py",
    "scripts/release/test_release_debug_guard.py",
    "scripts/test/test_android_sh.py",
    "scripts/test/test_app_core_apple_build.py",
    "scripts/test/test_apple_build_watch.py",
    "scripts/test/test_apple_ci.py",
    "scripts/test/test_apple_dev_build.py",
    "scripts/test/test_apple_readiness.py",
    "scripts/test/test_backup_restore_drill.py",
    "scripts/test/test_check_deno_adapter_sh.py",
    "scripts/test/test_check_fast.py",
    "scripts/test/test_check_fast_inputs.py",
    "scripts/test/test_compose_cli.py",
    "scripts/test/test_deploy_is_here.py",
    "scripts/test/test_deploy_platform.py",
    "scripts/test/test_doc_sections.py",
    "scripts/test/test_docker_entrypoint.py",
    "scripts/test/test_go_test_partitioned.py",
    "scripts/test/test_go_trimpath.py",
    "scripts/test/test_hub_restart_mac.py",
    "scripts/test/test_hub_switch_deploy.py",
    "scripts/test/test_mac_link_bundle_id.py",
    "scripts/test/test_omp_smoke.py",
    "scripts/test/test_persona_install.py",
    "scripts/test/test_persona_script_identity.py",
    "scripts/test/test_persona_service_environment.py",
    "scripts/test/test_privacy_check.py",
    "scripts/test/test_recovery_drill_ci.py",
    "scripts/test/test_rolling_compatibility.py",
    "scripts/test/test_script_layout.py",
    "scripts/test/test_server_test_env.py",
    "scripts/test/test_spacepro_auto_pair.py",
    "scripts/test/test_web_development_update.py",
}


def hand_written(root=ROOT):
    """The test files under scripts/ that write a #! file and set an executable bit themselves."""
    found = set()
    for path in (root / "scripts").rglob("test_*.py"):
        if "node_modules" in path.parts or path.name == "test_fake_exe.py":
            continue
        text = path.read_text(encoding="utf-8", errors="replace")
        if HASH_BANG.search(text) and EXECUTABLE.search(text):
            found.add(path.relative_to(root).as_posix())
    return found


class HandWrittenFakeGuardTests(unittest.TestCase):
    def test_the_guard_sees_a_hand_written_fake(self):
        for text in ('gh.write_text("#!/bin/sh\\nexit 0\\n")\ngh.chmod(0o755)\n',
                     "path.write_text(f'#!{sys.executable}\\n' + body)\nos.chmod(path, 0o700)\n",
                     'tool.write_text("#!" + sys.executable + "\\n" + FAKE)\n'
                     'tool.chmod(tool.stat().st_mode | stat.S_IXUSR)\n',
                     'FAKE = """#!/usr/bin/env python3\nprint(1)\n"""\nfake.chmod(0o755)\n'):
            with self.subTest(text=text):
                self.assertTrue(HASH_BANG.search(text) and EXECUTABLE.search(text))
        for text in ('fake_exe.write(bin_dir / "gh", "#!/bin/sh\\nexit 0\\n")\n',  # through fake_exe
                     '#!/usr/bin/env python3\n"""A test."""\nkey.chmod(0o600)\n',  # its own #! line; a private file
                     'script.write_text("#!/bin/sh\\nexit 0\\n")\nscript.chmod(0o644)\n'):
            with self.subTest(text=text):
                self.assertFalse(HASH_BANG.search(text) and EXECUTABLE.search(text))

    def test_new_tests_write_their_fakes_with_fake_exe(self):
        found = hand_written()
        self.assertFalse(sorted(found - HAND_WRITTEN), "write fake tools with scripts/test/fake_exe.py's write(), "
                         "which makes a program that Windows starts too, not as a #! file and a chmod (#32687)")
        self.assertFalse(sorted(HAND_WRITTEN - found), "these no longer write #! files by hand: take them off "
                         "HAND_WRITTEN in scripts/test/test_fake_exe.py")


if __name__ == "__main__":
    unittest.main()
