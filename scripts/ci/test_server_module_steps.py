from collections import Counter
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))  # scripts/, for host_bash
import host_bash  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]


class ServerModuleSteps(unittest.TestCase):
    def test_portable_jobs_and_hosted_jobs_cover_the_same_checks_once(self):
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            for name in ("scripts/ci/server.sh", "scripts/ci/full.sh", "scripts/test/go_trimpath.sh"):
                (root / name).parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(ROOT / name, root / name)
            (root / "scripts/ci/common.sh").write_text('''CI_IMPLEMENTATION_ROOT=$PWD
ci_run() { ci_run_step "$@"; }
ci_run_step() {
    printf '%s\\t%s\\t%s\\t%s\\t%s\\n' "$lane" "$1" "$2" "$GOFLAGS" "${*:3}" >> "$TEST_STEPS"
}
''')
            # The scheduled steps are captured above. Only the empty fixture's cleanup invokes Docker directly.
            bindir = root / "bin"
            bindir.mkdir()
            docker = bindir / "docker"
            docker.write_text('#!/bin/sh\ntest "$1" = rm\n')
            docker.chmod(0o700)
            modules = root / "server/internal/modules"
            (root / "server/extensions/volc").mkdir(parents=True)
            modules.mkdir(parents=True)
            steps = root / "scheduled"
            env = {**os.environ, "PATH": str(bindir) + os.pathsep + os.environ["PATH"],
                   "TEST_STEPS": str(steps), "PERSONA_CI_FULL_JOBS": "1"}
            for name in ("PERSONA_CI_PAIRED_SERVER_SHARDS", "PERSONA_CI_FULL_INCLUDE", "PERSONA_CI_FULL_EXCLUDE",
                         "PERSONA_CI_SERVER_VETTED"):
                env.pop(name, None)

            def trace(script, *args):
                steps.write_text("")
                subprocess.run([host_bash.bash(), str(root / "scripts/ci" / script), *args], cwd=root, env=env,
                               check=True, capture_output=True, text=True, timeout=30)
                return [line.split("\t", 4) for line in steps.read_text().splitlines()]

            def actual_checks(rows):
                setup = {"Postgres 18 fixture", "Postgres readiness", "Browser runner resources"}
                return Counter((label, seconds, flags, re.sub(r"(--database-file )\S+", r"\1<fixture>", cmd))
                               for _, label, seconds, flags, cmd in rows if label not in setup)

            def without_vetted(checks):
                """The checks as a run without 'Server vet' beside its shards runs them: the plain shards keep go
                test's vet (--vetted, docs/operations/testing.md "Test steps without go test's vet")."""
                return Counter({(label, seconds, flags, cmd.removesuffix(" --vetted")): n
                                for (label, seconds, flags, cmd), n in checks.items()})

            normal = ("build", "node", "managers", "other")
            hosted = (*normal, "core-node", "core-managers", "core-other")
            for expanded in (False, True):
                if expanded:
                    for module in ("office", "screen-share", "phone-extra", "recording", "lark"):
                        (modules / module).mkdir()
                    for extension in ("github", "imessage", "mail"):
                        (root / "server/extensions" / extension).mkdir()
                with self.subTest(expanded=expanded):
                    together = actual_checks(trace("server.sh", "all"))
                    remote = [row for lane in hosted for row in trace("server.sh", lane)]
                    local = trace("full.sh", *("server-" + lane for lane in normal))
                    # server.sh all and full.sh run 'Server vet' beside the shards; each hosted job runs one lane.
                    self.assertEqual(sorted(label for label, _, _, cmd in together if "--vetted" in cmd.split()),
                                     sorted(f"Server {lane} tests with Postgres" for lane in normal[1:]))
                    self.assertEqual(actual_checks(remote), without_vetted(together))
                    self.assertEqual(actual_checks(local), together)
                    self.assertTrue(all(n == 1 for n in together.values()))
                    where = {label: lane for lane, label, *_ in remote}
                    self.assertEqual(where["Core-only and module-less builds"], "node")
                    mail_step = "Builds without the mail module"
                    self.assertEqual(where.get(mail_step), "node" if expanded else None)
                    if expanded:
                        cmd, = [cmd for _, label, _, _, cmd in remote if label == mail_step]
                        for required in ("persona_without_mail", "go build -tags", "./internal/modules/all/...",
                                         "./internal/mailwire/...", "./internal/extmgr/mailhost/..."):
                            self.assertIn(required, cmd)
                    self.assertEqual(where["Builds without the speech modules"], "core-node")
                    self.assertEqual(where["Core-only hub smoke"], "build")
                    self.assertEqual(where["Core-only install from packages"], "core-other")
                    self.assertEqual(where["Builds without each module"], "build")
                    self.assertEqual(where["Non-root extension container isolation"], "other")
                    node_step = "Builds without the node modules"
                    self.assertEqual(where.get(node_step), "node")
                    command, = [cmd for _, label, _, _, cmd in remote if label == node_step]
                    for tag in ("persona_core_only", "persona_without_office", "persona_without_screen_share",
                                "persona_without_phone_extra", "persona_without_engines_extra",
                                "persona_without_computer_use"):
                        self.assertRegex(command, rf"\b{tag}\b")
                    for label, lane in (("Builds without the recording module", "node"),
                                        ("Builds without the Lark module", "core-node"),
                                        ("Messages stays out of trimmed commands", "managers"),
                                        ("Builds without the connector modules", "managers")):
                        self.assertEqual(where.get(label), lane if expanded else None)
                    for rows in (remote, local):
                        self.assertEqual(sum(label == "Postgres readiness" for _, label, *_ in rows), 6)
                        self.assertEqual(sum(label == "Browser runner resources" for _, label, *_ in rows), 2)

    def test_imessage_standard_extension_schedules_connector_steps_on_its_own(self):
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            for name in ("scripts/ci/server.sh", "scripts/test/go_trimpath.sh"):
                (root / name).parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(ROOT / name, root / name)
            (root / "scripts/ci/common.sh").write_text('''CI_IMPLEMENTATION_ROOT=$PWD
ci_run() { ci_run_step "$@"; }
ci_run_step() {
    printf '%s\\t%s\\n' "$1" "${*:3}" >> "$TEST_STEPS"
}
''')
            bindir = root / "bin"
            bindir.mkdir()
            docker = bindir / "docker"
            docker.write_text('#!/bin/sh\ntest "$1" = rm\n')
            docker.chmod(0o700)
            steps = root / "scheduled"
            env = {**os.environ, "PATH": str(bindir) + os.pathsep + os.environ["PATH"],
                   "TEST_STEPS": str(steps), "CI_SERVER_TESTS": "0"}

            def labels():
                steps.write_text("")
                subprocess.run([host_bash.bash(), str(root / "scripts/ci/server.sh"), "managers"], cwd=root, env=env,
                               check=True, capture_output=True, text=True, timeout=30)
                return [line.split("\t", 1)[0] for line in steps.read_text().splitlines()]

            # A legacy server/internal/modules/imessage directory without server/extensions/{github,imessage}
            # must not schedule the connector steps.
            (root / "server/internal/modules/imessage").mkdir(parents=True)
            self.assertNotIn("Messages stays out of trimmed commands", labels())
            self.assertNotIn("Builds without the connector modules", labels())

            # server/extensions/imessage on its own (without github) schedules both connector steps.
            (root / "server/extensions/imessage").mkdir(parents=True)
            got = labels()
            self.assertIn("Messages stays out of trimmed commands", got)
            self.assertIn("Builds without the connector modules", got)

    def test_module_link_imports_stay_in_external_test_packages_for_build_cache_sharing(self):
        # Keeping `import _ ".../internal/modules/all"` in external `_test` packages prevents every
        # `persona_without_<id>` build tag from invalidating the compiled internal/assistant and internal/extmgr
        # packages across module-less CI steps (#22221).
        modules_all = '"github.com/nwverse/persona/server/internal/modules/all"'
        for rel_dir, expected_ext_pkg in (("server/internal/assistant", "assistant_test"),
                                          ("server/internal/extmgr", "extmgr_test")):
            directory = ROOT / rel_dir
            link_file = directory / "modules_link_test.go"
            link_text = link_file.read_text(encoding="utf-8")
            self.assertRegex(link_text, rf"(?m)^package {expected_ext_pkg}\b")
            self.assertIn(modules_all, link_text)
            for path in sorted(directory.glob("*_test.go")):
                text = path.read_text(encoding="utf-8")
                if modules_all not in text:
                    continue
                match = re.search(r"(?m)^package\s+(\w+)", text)
                self.assertIsNotNone(match, path.name)
                self.assertEqual(match.group(1), expected_ext_pkg,
                                 f"{rel_dir}/{path.name} imports internal/modules/all in package {match.group(1)}; "
                                 f"keep it in {expected_ext_pkg} so persona_without_* tags share the build cache")
        # None of the core-node/managers module-less tags may fork server/internal/assistant's file set.
        shared_tags = re.compile(
            r"\bpersona_without_(?:volc|voice|lark|github|imessage)\b")
        for path in sorted((ROOT / "server/internal/assistant").glob("*.go")):
            for line in path.read_text(encoding="utf-8").splitlines():
                if line.startswith("package "):
                    break
                if line.startswith("//go:build "):
                    self.assertIsNone(shared_tags.search(line),
                                      f"server/internal/assistant/{path.name} has {line!r}, which forces a separate "
                                      "full compile of internal/assistant for that module tag")


if __name__ == "__main__":
    unittest.main()
