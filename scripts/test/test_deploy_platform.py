"""deploy.sh's machine_platform: which build a machine gets (#3103).

Runs the function as it is in scripts/deploy/deploy.sh with `field` and `is_here` stubbed and a PATH that holds only
stub `uname` / `ssh` commands, so it behaves the same on macOS and Linux.
"""
from pathlib import Path
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))  # scripts/, for host_bash
import host_bash  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]
DEPLOY = ROOT / 'scripts/deploy/deploy.sh'
BASH = host_bash.bash_path() or '/bin/bash'

UNAME = '''#!%s
printf '%%s\\n' "$*" >> "$CALLS"
case "$1" in
  -s) printf '%%s\\n' %s ;;
  -m) printf '%%s\\n' %s ;;
esac
'''

SSH = '''#!%s
printf 'ssh %%s\\n' "$*" >> "$CALLS"
[ -n "${REMOTE:-}" ] || exit 255
printf '%%s\\n' "$REMOTE"
'''


def machine_platform_source():
    match = re.search(r'^machine_platform\(\) \{\n.*?^\}\n', DEPLOY.read_text(), re.S | re.M)
    assert match, 'machine_platform not found in deploy.sh'
    return match.group(0)


def quote(value):
    return "'" + value.replace("'", "'\\''") + "'"


class MachinePlatformTests(unittest.TestCase):
    def platform(self, os_name='', arch='', remote='', local=None):
        """os_name / arch: what the config says ('' = the field is not written); remote: `uname -s` and `uname -m`
        the machine answers over ssh, one per line ('' = it cannot be reached); local: the same for this computer,
        None = it is not this computer."""
        with tempfile.TemporaryDirectory() as directory:
            stubs = Path(directory)
            calls = stubs / 'calls.log'
            calls.write_text('')
            stubs_scripts = {'ssh': SSH % BASH}
            if local is not None:
                stubs_scripts['uname'] = UNAME % (BASH, quote(local[0]), quote(local[1]))
            for name, body in stubs_scripts.items():
                (stubs / name).write_text(body)
                (stubs / name).chmod(0o755)
            here = 'true' if local is not None else 'false'
            script = '''field() { case "$1:$2" in
  m:os) printf %s @OS@ ;;
  m:arch) printf %s @ARCH@ ;;
  m:ssh) printf 'box1' ;;
esac; }
is_here() { @HERE@; }
@SOURCE@
machine_platform m
'''.replace('@OS@', quote(os_name)).replace('@ARCH@', quote(arch)) \
   .replace('@HERE@', here).replace('@SOURCE@', machine_platform_source())
            # Its own HOME and no stdin: with stdin a socket (ssh, a tool's shell) and no HOME, bash -c sources the
            # passwd home's ~/.bashrc, whose PATH puts the real uname / ssh ahead of the stubs.
            result = subprocess.run([BASH, '-c', script], capture_output=True, text=True, timeout=10,
                                    stdin=subprocess.DEVNULL,
                                    env={'PATH': str(stubs), 'HOME': str(stubs), 'CALLS': str(calls), 'REMOTE': remote})
            return result, calls.read_text()

    def test_an_intel_mac_gets_the_amd64_build(self):
        # The config can only say `os`: before this, darwin always got the arm64 build.
        result, _ = self.platform('darwin', remote='Darwin\nx86_64')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), 'darwin-amd64')

    def test_an_apple_silicon_mac_gets_the_arm64_build(self):
        result, _ = self.platform('darwin', remote='Darwin\narm64')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), 'darwin-arm64')

    def test_a_machine_without_os_is_asked_which_it_runs(self):
        # A Linux machine whose config entry has no `os` used to get darwin-arm64.
        result, _ = self.platform(remote='Linux\nx86_64')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), 'linux-amd64')

    def test_arm_linux_gets_its_own_build(self):
        result, _ = self.platform('linux', remote='Linux\naarch64')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), 'linux-arm64')

    def test_a_configured_platform_is_not_asked_again(self):
        result, calls = self.platform('darwin', 'arm64')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), 'darwin-arm64')
        self.assertEqual(calls.strip(), '')

    def test_this_computer_answers_without_ssh(self):
        result, calls = self.platform(local=('Darwin', 'arm64'))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.strip(), 'darwin-arm64')
        self.assertNotIn('ssh ', calls)

    def test_a_platform_without_a_build_is_an_error_not_a_guess(self):
        result, _ = self.platform('windows', 'amd64')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('no personad build for windows/amd64', result.stderr)

    def test_a_machine_that_cannot_be_asked_is_unreachable_not_a_platform(self):
        # 3, not 1: a laptop that is asleep is a normal deploy (`unreachable, skipped`), not a platform the hub has no
        # build for, and must not fail the run (#3103).
        result, _ = self.platform()
        self.assertEqual(result.returncode, 3, result.stderr)
        self.assertIn('could not reach it to ask its os and arch', result.stderr)

    def test_a_configured_os_without_arch_offline_is_unreachable_too(self):
        # Every config written before `arch` existed: the machine still has to be asked for it, and being offline is
        # not a platform problem.
        result, _ = self.platform('darwin')
        self.assertEqual(result.returncode, 3, result.stderr)

    def test_an_answer_that_is_not_a_platform_is_an_error(self):
        result, _ = self.platform(remote='FreeBSD\nriscv64')
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn('could not tell its os and arch', result.stderr)


class DeployBuildsEveryPlatformTests(unittest.TestCase):
    def test_the_deploy_and_the_hub_carry_all_four_platforms(self):
        # "Redeploy" takes the node binary from the hub's bin/nodes, so the hub needs every platform a node can run.
        text = DEPLOY.read_text()
        self.assertIn('PLATFORMS=(linux-amd64 linux-arm64 darwin-amd64 darwin-arm64)', text)
        build = text.index('for plat in "${PLATFORMS[@]}"; do\n    for p in ')
        loop = text[build:text.index('\n  done\n', build)]
        # Every program a node, a manager or a switch to Persona Link runs is built for every platform, and each build is
        # one of the packages the hub gets.
        self.assertIn('for p in personad persona-node persona-manager persona-link; do', loop)
        self.assertIn('GO_BUILD_OS+=("${plat%-*}")', loop)
        self.assertIn('GO_BUILD_ARCH+=("${plat#*-}")', loop)
        self.assertIn('GO_BUILD_OUT+=("bin/$p-$plat")', loop)
        self.assertIn('GO_BUILD_PKG+=("./cmd/$p")', loop)
        self.assertIn('PACKAGES+=("$p-$plat")', loop)
        self.assertIn('GOOS="${GO_BUILD_OS[$idx]}" GOARCH="${GO_BUILD_ARCH[$idx]}" CGO_ENABLED=0', text)
        self.assertIn('PACKAGES+=("$p-$plat.exe")', text)
        # The hub publishes them with the same publisher as its own updates (update.PublishPackages), from a private
        # staging directory: it lands each binary whole, its old version file gone first and the new one written last
        # (server/internal/update/packages_test.go), so a deploy that stops half way never leaves a torn package.
        hub = text.index('install_bin "$t" "bin/personad-$hub_plat"')
        publish = text.index('COPYFILE_DISABLE=1 tar -C bin -cf - "${PACKAGES[@]}" |', hub)
        upload = text[publish:text.index("'\n", text.index('hub publish-packages', publish)) + 1]
        self.assertIn('staging=$(mktemp -d "$PERSONA_HOME/.node-packages.XXXXXXXX")', upload)
        self.assertIn("trap '\\''rm -rf \"$staging\"'\\'' EXIT", upload)
        self.assertIn('tar -xf - -C "$staging"', upload)
        self.assertIn('"$PERSONA_HOME/bin/personad" hub publish-packages "$staging"\'', upload)

    def test_the_hub_carries_the_connector_of_its_version(self):
        # A switch of an ssh computer to Persona Link sends the hub's persona-link-<plat> only while its version file
        # says the hub's (devices/connector_package.go): it is built for every platform and is one of the packages the
        # hub's publisher lands with its version file (update.PublishPackages).
        text = DEPLOY.read_text()
        build = text.index('for plat in "${PLATFORMS[@]}"; do\n    for p in ')
        loop = text[build:text.index('\n  done\n', build)]
        self.assertIn(' persona-link; do', loop.splitlines()[1])
        self.assertIn('PACKAGES+=("$p-$plat")', loop)
        self.assertIn('hub publish-packages', text[text.index('tar -C bin -cf - "${PACKAGES[@]}"'):])

    def test_the_hub_and_the_nodes_do_not_pick_a_build_from_os_alone(self):
        text = DEPLOY.read_text()
        self.assertNotIn('[ "$os" = darwin ] && echo arm64', text)
        self.assertIn('hub_plat=$(machine_platform "$HUB")', text)
        self.assertIn('plat=$(machine_platform "$t"); then', text)
        # An unreachable machine is still skipped without failing the run; only a platform without a build fails it.
        self.assertIn('echo "$t: unreachable, skipped" >&2', text)

    def test_deploy_prepares_owned_build_outputs_before_building(self):
        text = DEPLOY.read_text()
        prepare = text.index('\n  prepare_build_outputs\n')
        build = text.index('for plat in "${PLATFORMS[@]}"; do\n    for p in ')
        self.assertLess(prepare, build)
        install = text[text.index('install_program() {'):text.index('\n}\n', text.index('install_program() {'))]
        self.assertIn('prepare_build_output "$bin"', install)


def prepare_build_outputs_source():
    text = DEPLOY.read_text()
    one = re.search(r'^prepare_build_output\(\) \{\n.*?^\}\n', text, re.S | re.M)
    many = re.search(r'^prepare_build_outputs\(\) \{\n.*?^\}\n', text, re.S | re.M)
    assert one and many, 'prepare_build_output(s) not found in deploy.sh'
    return one.group(0) + '\n' + many.group(0)


class DeployStaleBuildOutputTests(unittest.TestCase):
    def run_helper(self, cwd, body):
        script = (
            'set -euo pipefail\n'
            'PLATFORMS=(linux-amd64 linux-arm64 darwin-amd64 darwin-arm64)\n'
            'WINDOWS_PLATFORMS=(windows-amd64 windows-arm64)\n'
            + prepare_build_outputs_source()
            + '\n'
            + body
            + '\n'
        )
        return subprocess.run(
            [BASH, '--noprofile', '--norc', '-c', script],
            cwd=cwd,
            capture_output=True,
            text=True,
            timeout=60,
            stdin=subprocess.DEVNULL,
        )

    def init_repo(self, root):
        env = dict(
            os.environ,
            GIT_AUTHOR_NAME='Test',
            GIT_AUTHOR_EMAIL='test@example.com',
            GIT_COMMITTER_NAME='Test',
            GIT_COMMITTER_EMAIL='test@example.com',
            GIT_CONFIG_GLOBAL='/dev/null',
            GIT_CONFIG_NOSYSTEM='1',
        )
        subprocess.run(['git', 'init', '-q'], cwd=root, env=env, check=True)
        return env

    def test_recovers_stale_non_object_windows_output_and_preserves_unowned_files(self):
        go = shutil.which('go')
        self.assertIsNotNone(go, 'go toolchain required to verify stale output recovery')
        with tempfile.TemporaryDirectory() as directory:
            repo = Path(directory)
            self.init_repo(repo)
            server = repo / 'server'
            (server / 'bin').mkdir(parents=True)
            (server / 'go.mod').write_text('module example.test/stalebin\n\ngo 1.24\n')
            (server / 'main.go').write_text('package main\nfunc main() {}\n')

            stale = server / 'bin/personad-windows-amd64.exe'
            stale.write_bytes(b'corrupted or non-object leftover executable bytes')
            unowned = server / 'bin/unrelated-note.txt'
            unowned.write_text('keep me\n')

            # Confirm Go itself refuses to overwrite the stale non-object file before recovery.
            build_env = dict(os.environ, GOOS='windows', GOARCH='amd64', CGO_ENABLED='0')
            before = subprocess.run(
                [go, 'build', '-o', 'bin/personad-windows-amd64.exe', '.'],
                cwd=server,
                env=build_env,
                capture_output=True,
                text=True,
                timeout=60,
            )
            self.assertNotEqual(before.returncode, 0)
            self.assertIn('already exists and is not an object file', before.stderr)

            # Preparing owned outputs removes the stale file without touching unrelated files.
            res = self.run_helper(server, 'prepare_build_outputs')
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertFalse(stale.exists())
            self.assertEqual(unowned.read_text(), 'keep me\n')

            # Rebuilding now succeeds cleanly.
            after = subprocess.run(
                [go, 'build', '-o', 'bin/personad-windows-amd64.exe', '.'],
                cwd=server,
                env=build_env,
                capture_output=True,
                text=True,
                timeout=60,
            )
            self.assertEqual(after.returncode, 0, after.stderr)
            self.assertTrue(stale.is_file())
            self.assertEqual(stale.read_bytes()[:2], b'MZ')

    def test_refuses_symlinks_directories_unexpected_paths_and_tracked_files(self):
        with tempfile.TemporaryDirectory() as directory:
            repo = Path(directory)
            env = self.init_repo(repo)
            server = repo / 'server'
            bin_dir = server / 'bin'
            bin_dir.mkdir(parents=True)

            # Valid and dangling symlinks are refused without deleting their target.
            target = repo / 'live-artifact'
            target.write_text('live')
            link = bin_dir / 'personad-windows-amd64.exe'
            link.symlink_to(target)
            res = self.run_helper(server, 'prepare_build_outputs')
            self.assertNotEqual(res.returncode, 0)
            self.assertIn('symlink', res.stderr)
            self.assertTrue(link.is_symlink())
            self.assertEqual(target.read_text(), 'live')
            link.unlink()

            link.symlink_to(repo / 'missing-target')
            res = self.run_helper(server, 'prepare_build_outputs')
            self.assertNotEqual(res.returncode, 0)
            self.assertIn('symlink', res.stderr)
            link.unlink()

            # A directory at an output path is refused.
            link.mkdir()
            res = self.run_helper(server, 'prepare_build_outputs')
            self.assertNotEqual(res.returncode, 0)
            self.assertIn('non-regular', res.stderr)
            link.rmdir()

            # A git-tracked file at an output path is refused.
            link.write_text('tracked')
            subprocess.run(['git', 'add', '-f', 'server/bin/personad-windows-amd64.exe'], cwd=repo, env=env, check=True)
            res = self.run_helper(server, 'prepare_build_outputs')
            self.assertNotEqual(res.returncode, 0)
            self.assertIn('git-tracked', res.stderr)
            self.assertEqual(link.read_text(), 'tracked')
            subprocess.run(['git', 'rm', '-q', '--cached', 'server/bin/personad-windows-amd64.exe'], cwd=repo, env=env, check=True)
            link.unlink()

            # Unexpected paths outside bin/ or with traversal/dotfile names are refused.
            for bad in ('../outside', 'bin/', 'bin/.hidden', 'bin/sub/file', 'other/personad-linux-amd64'):
                res = self.run_helper(server, f'prepare_build_output {quote(bad)}')
                self.assertNotEqual(res.returncode, 0, bad)

            # A symlinked bin directory itself is refused.
            real_bin = repo / 'real-bin'
            real_bin.mkdir()
            bin_dir.rmdir()
            bin_dir.symlink_to(real_bin)
            res = self.run_helper(server, 'prepare_build_outputs')
            self.assertNotEqual(res.returncode, 0)
            self.assertIn('symlink build output directory', res.stderr)


if __name__ == '__main__':
    unittest.main()
