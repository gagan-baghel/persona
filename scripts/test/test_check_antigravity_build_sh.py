"""Pre-commit and pre-push refuse stale Antigravity builds."""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
SCRIPTS = ROOT / "scripts"
AGY_SRC_PKG = ROOT / "integrations/antigravity"


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


class AntigravityBuildHooksTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="agy-build-hooks-test-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.repo = self.root / "repo"
        self.home = self.root / "home"
        self.tools = self.root / "tools"
        self.remote = self.root / "remote.git"
        for d in (self.repo, self.home, self.tools):
            d.mkdir()
        (self.tools / "python3").symlink_to(sys.executable)

        self.env = {k: v for k, v in os.environ.items()
                    if not k.startswith(("GIT_", "PERSONA_ANTIGRAVITY_")) and k not in {"PYTHONPATH", "PYTHONHOME"}}
        self.env.update({
            "HOME": str(self.home),
            "XDG_CONFIG_HOME": str(self.home / ".config"),
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_AUTHOR_NAME": "Test User",
            "GIT_AUTHOR_EMAIL": "test@example.com",
            "GIT_COMMITTER_NAME": "Test User",
            "GIT_COMMITTER_EMAIL": "test@example.com",
        })
        self.without_node = dict(self.env, PATH=os.pathsep.join([str(self.tools), "/usr/bin", "/bin"]))
        node_bin = shutil.which("node")
        self.real_nm = AGY_SRC_PKG / "node_modules"
        self.has_real_toolchain = bool(
            node_bin and (self.real_nm / "typescript/bin/tsc").is_file() and (self.real_nm / "esbuild").is_dir()
        )
        if self.has_real_toolchain:
            (self.tools / "node").symlink_to(node_bin)
            self.with_node = dict(
                self.env,
                PATH=os.pathsep.join([str(self.tools), "/usr/bin", "/bin"]),
                PERSONA_ANTIGRAVITY_NODE_MODULES=str(self.real_nm),
            )
        else:
            self.with_node = dict(self.without_node)

        self.git("init", "-q")
        self.git("config", "core.hooksPath", "scripts/hooks")
        self.git("config", "commit.gpgSign", "false")
        (self.repo / "scripts").mkdir(parents=True, exist_ok=True)
        shutil.copy2(SCRIPTS / "privacy_check.py", self.repo / "scripts/privacy_check.py")
        shutil.copytree(SCRIPTS / "hooks", self.repo / "scripts/hooks")
        self.write("config.example.json", "{}\n")
        self.write("integrations/runtime-sdk/package.json", '{"name":"persona-runtime-sdk","type":"module"}\n')
        self.write("integrations/runtime-sdk/index.js", "export function noop() {}\n")
        (self.repo / "integrations/antigravity/scripts").mkdir(parents=True, exist_ok=True)
        shutil.copy2(AGY_SRC_PKG / "package.json", self.repo / "integrations/antigravity/package.json")
        shutil.copy2(AGY_SRC_PKG / "tsconfig.json", self.repo / "integrations/antigravity/tsconfig.json")
        shutil.copy2(AGY_SRC_PKG / "scripts/build.mjs", self.repo / "integrations/antigravity/scripts/build.mjs")
        self.write_synced_ts("src/sample.ts", "export function greet(name: string): string {\n  return `hi ${name}`;\n}\n")

        self.git("add", "-A")
        self.git("commit", "-q", "--no-verify", "-m", "base")
        self.git("branch", "-M", "main")
        self.git("update-ref", "refs/remotes/origin/main", "HEAD")
        self.git("checkout", "-q", "-b", "topic")
        self.run_command("git", "init", "-q", "--bare", str(self.remote))

    def run_command(self, *args, env=None):
        return subprocess.run(args, cwd=self.repo, env=env or self.without_node, capture_output=True, text=True, timeout=60)

    def git(self, *args, env=None):
        result = self.run_command("git", *args, env=env)
        if result.returncode:
            self.fail(result.stdout + result.stderr)
        return result

    def write(self, name, text):
        path = self.repo / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")

    def write_synced_ts(self, src_rel, ts_text):
        """Write src_rel and regenerate lib/*.js + .build-manifest.json using real build.mjs when available, else deterministic hashes."""
        pkg = self.repo / "integrations/antigravity"
        (pkg / src_rel).parent.mkdir(parents=True, exist_ok=True)
        (pkg / src_rel).write_text(ts_text, encoding="utf-8")
        if self.has_real_toolchain:
            nm_link = pkg / "node_modules"
            if not nm_link.exists():
                nm_link.symlink_to(self.real_nm)
            res = subprocess.run([sys.executable, "-c", "import os,subprocess,sys; sys.exit(subprocess.call(['node', 'scripts/build.mjs']))"],
                                 cwd=pkg, env=self.with_node, capture_output=True, text=True, timeout=60)
            self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
            return
        name = Path(src_rel).stem
        out_rel = f"lib/{name}.js"
        out_bytes = f"/* compiled from {src_rel} */\nexport const compiled = true;\n".encode("utf-8")
        (pkg / out_rel).parent.mkdir(parents=True, exist_ok=True)
        (pkg / out_rel).write_bytes(out_bytes)
        manifest = {
            "version": 1,
            "esbuildVersion": "0.28.2",
            "tsconfigSha256": sha256_bytes((pkg / "tsconfig.json").read_bytes()),
            "buildScriptSha256": sha256_bytes((pkg / "scripts/build.mjs").read_bytes()),
            "typeDeclarations": {},
            "files": {
                src_rel: {
                    "srcSha256": sha256_bytes(ts_text.encode("utf-8")),
                    "out": out_rel,
                    "outSha256": sha256_bytes(out_bytes),
                },
            },
        }
        (pkg / ".build-manifest.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")

    def test_pre_commit_skips_unrelated_paths_without_node(self):
        self.write("README.md", "hello\n")
        self.git("add", "README.md")
        res = self.run_command("git", "commit", "-qm", "docs update", env=self.without_node)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)

    def test_pre_commit_rejects_stale_ts_edit_hand_edited_js_and_unlisted_source(self):
        # 1. Edit src/sample.ts without rebuilding lib/sample.js or .build-manifest.json
        self.write("integrations/antigravity/src/sample.ts", "export function greet(): string {\n  return 'v2';\n}\n")
        self.git("add", "integrations/antigravity/src/sample.ts")
        res = self.run_command("git", "commit", "-qm", "forgot build", env=self.without_node)
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("antigravity build manifest:", res.stderr)

        # 2. Sync cleanly -> commit passes with zero Node required in pre-commit
        self.write_synced_ts("src/sample.ts", "export function greet(): string {\n  return 'v2';\n}\n")
        self.git("add", "integrations/antigravity")
        res = self.run_command("git", "commit", "-qm", "synced build", env=self.without_node)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)

        # 3. Hand-edit lib/sample.js -> pre-commit refuses
        self.write("integrations/antigravity/lib/sample.js", "export function greet() { return 'tampered'; }\n")
        self.git("add", "integrations/antigravity/lib/sample.js")
        res = self.run_command("git", "commit", "-qm", "hand edit lib", env=self.without_node)
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("lib/sample.js does not match", res.stderr)
        self.git("checkout", "--", "integrations/antigravity/lib/sample.js")

        # 4. Both source extensions require a manifest entry.
        for suffix in ("ts", "js"):
            with self.subTest(suffix=suffix):
                path = f"integrations/antigravity/src/extra.{suffix}"
                self.write(path, "export const x = 1;\n")
                self.git("add", path)
                res = self.run_command("git", "commit", "-qm", "unlisted source", env=self.without_node)
                self.assertNotEqual(res.returncode, 0)
                self.assertIn(f"{path} is missing from", res.stderr)
                self.git("reset", "-q", "HEAD", "--", path)
                (self.repo / path).unlink()

        # 5. Add or modify src/types/*.d.ts without rebuilding manifest -> pre-commit refuses
        self.write("integrations/antigravity/src/types/env.d.ts", "declare const EXTRA: string;\n")
        self.git("add", "integrations/antigravity/src/types/env.d.ts")
        res_dts = self.run_command("git", "commit", "-qm", "stale dts", env=self.without_node)
        self.assertNotEqual(res_dts.returncode, 0)
        self.assertIn("src/types/env.d.ts is missing from", res_dts.stderr)

    def test_pre_push_unrelated_change_succeeds_without_node(self):
        self.write("README.md", "notes\n")
        self.git("add", "README.md")
        self.git("commit", "-q", "--no-verify", "-m", "readme")
        res = self.run_command("git", "push", "-q", str(self.remote), "topic", env=self.without_node)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)

    def test_pre_push_unmigrated_antigravity_js_succeeds_without_node(self):
        self.write("integrations/antigravity/lib/runtime.js", "export const unmigrated = true;\n")
        self.git("add", "integrations/antigravity/lib/runtime.js")
        res_commit = self.run_command("git", "commit", "-qm", "edit unmigrated runtime.js", env=self.without_node)
        self.assertEqual(res_commit.returncode, 0, res_commit.stdout + res_commit.stderr)
        res_push = self.run_command("git", "push", "-q", str(self.remote), "topic", env=self.without_node)
        self.assertEqual(res_push.returncode, 0, res_push.stdout + res_push.stderr)

    def test_pre_push_refuses_missing_node_modules_and_stale_commits_and_accepts_synced(self):
        if not self.has_real_toolchain:
            self.skipTest("requires installed node and integrations/antigravity/node_modules")

        # Missing node (only python3 on PATH) fails when antigravity TS files changed
        self.write_synced_ts("src/sample.ts", "export function greet(n: string): string { return `v2 ${n}`; }\n")
        self.git("add", "integrations/antigravity")
        self.git("commit", "-q", "--no-verify", "-m", "synced v2")
        if not shutil.which("node", path=self.without_node["PATH"]):
            res = self.run_command("git", "push", "-q", str(self.remote), "topic", env=self.without_node)
            self.assertNotEqual(res.returncode, 0)
            self.assertIn("pre-push: refused refs/heads/topic;", res.stderr)

        # Pinned mismatch triggers clean failure without modifying commit
        bad_nm = self.root / "bad-nm"
        (bad_nm / "typescript/bin").mkdir(parents=True)
        (bad_nm / "typescript/bin/tsc").write_text("")
        (bad_nm / "typescript/package.json").write_text('{"version":"5.9.3"}\n')
        (bad_nm / "esbuild").mkdir(parents=True)
        (bad_nm / "esbuild/package.json").write_text('{"version":"0.0.1"}\n')
        bad_env = dict(self.with_node, PERSONA_ANTIGRAVITY_NODE_MODULES=str(bad_nm))
        res_bad = self.run_command("git", "push", "-q", str(self.remote), "topic", env=bad_env)
        self.assertNotEqual(res_bad.returncode, 0)
        self.assertIn("esbuild 0.0.1, expected 0.28.2", res_bad.stderr)

        # Relative PERSONA_ANTIGRAVITY_NODE_MODULES resolves cleanly before symlinking into temp dir
        rel_nm = self.root / "rel-nm"
        rel_nm.symlink_to(self.real_nm)
        rel_env = dict(self.with_node, PERSONA_ANTIGRAVITY_NODE_MODULES="../rel-nm")
        res_rel = self.run_command("git", "push", "-q", str(self.remote), "topic:refs/heads/topic-rel", env=rel_env)
        self.assertEqual(res_rel.returncode, 0, res_rel.stdout + res_rel.stderr)

        # Real synced commit passes pre-push full `git archive` + `tsc --noEmit` + `esbuild` byte-check
        res_ok = self.run_command("git", "push", "-q", str(self.remote), "topic", env=self.with_node)
        self.assertEqual(res_ok.returncode, 0, res_ok.stdout + res_ok.stderr)

        # Fake manifest hash matching hand-tampered lib/sample.js STILL fails pre-push `build.mjs --check`
        pkg = self.repo / "integrations/antigravity"
        tampered = b"export function greet(n) { return 'tampered ' + n; }\n"
        (pkg / "lib/sample.js").write_bytes(tampered)
        manifest = json.loads((pkg / ".build-manifest.json").read_text(encoding="utf-8"))
        manifest["files"]["src/sample.ts"]["outSha256"] = sha256_bytes(tampered)
        (pkg / ".build-manifest.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
        self.git("add", "integrations/antigravity")
        self.git("commit", "-q", "--no-verify", "-m", "forged manifest")
        res_forged = self.run_command("git", "push", "-q", str(self.remote), "topic", env=self.with_node)
        self.assertNotEqual(res_forged.returncode, 0)
        self.assertIn("stale built file lib/sample.js", res_forged.stderr)


if __name__ == "__main__":
    unittest.main()
