"""deploy.sh web's swap on the hub (scripts/deploy/web-swap.sh, #20716): the new build replaces web/, and the previous
build's own hashed assets stay one more deploy so a page still open loads its lazy chunks instead of a 404.

Runs the script as upload_web sends it, with PERSONA_HOME in a temporary directory and the build as a tar stream.
"""
import io
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))  # scripts/, for host_bash
import host_bash  # noqa: E402

ROOT = Path(__file__).resolve().parents[2]
SWAP = ROOT / 'scripts/deploy/web-swap.sh'
DEPLOY = ROOT / 'scripts/deploy/deploy.sh'
BASH = host_bash.bash_path() or '/bin/bash'


def tarball(files):
    out = io.BytesIO()
    with tarfile.open(fileobj=out, mode='w:gz') as tar:
        for name, text in files.items():
            data = text.encode()
            info = tarfile.TarInfo('./' + name)
            info.size = len(data)
            tar.addfile(info, io.BytesIO(data))
    return out.getvalue()


def build(n, shared='shared-AAAA.js'):
    """A web build: its shell, two chunks of its own and one whose name (content hash) did not change."""
    return {'index.html': f'build {n}', f'assets/main-{n}.js': f'main {n}', f'assets/Dialog-{n}.js': f'dialog {n}', f'assets/{shared}': f'shared from {n}'}


class WebSwapTests(unittest.TestCase):
    def setUp(self):
        self.home = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.home)

    def deploy(self, files):
        subprocess.run([BASH, str(SWAP)], input=tarball(files), env={**os.environ, 'PERSONA_HOME': str(self.home)}, check=True)

    def served(self):
        web = self.home / 'web'
        return sorted(str(p.relative_to(web)) for p in web.rglob('*') if p.is_file())

    def own(self):
        return sorted((self.home / 'web/.assets-own').read_text().split())

    def test_keeps_the_previous_builds_assets_one_deploy_more(self):
        self.deploy(build(1))
        self.assertEqual(self.served(), ['.assets-own', 'assets/Dialog-1.js', 'assets/main-1.js', 'assets/shared-AAAA.js', 'index.html'])
        self.deploy(build(2))
        # the shell is the new one; build 1's chunks are still there for a page loaded before
        self.assertEqual((self.home / 'web/index.html').read_text(), 'build 2')
        self.assertEqual(self.served(), ['.assets-own', 'assets/Dialog-1.js', 'assets/Dialog-2.js', 'assets/main-1.js', 'assets/main-2.js', 'assets/shared-AAAA.js', 'index.html'])
        # a file of the new build is never overwritten by the old one's
        self.assertEqual((self.home / 'web/assets/shared-AAAA.js').read_text(), 'shared from 2')
        # only the build's own files are listed: the next deploy carries build 2, not build 1 again
        self.assertEqual(self.own(), ['assets/Dialog-2.js', 'assets/main-2.js', 'assets/shared-AAAA.js'])
        self.deploy(build(3))
        self.assertEqual(self.served(), ['.assets-own', 'assets/Dialog-2.js', 'assets/Dialog-3.js', 'assets/main-2.js', 'assets/main-3.js', 'assets/shared-AAAA.js', 'index.html'])
        self.assertFalse((self.home / 'web.new').exists())
        self.assertFalse((self.home / 'web.old').exists())

    def test_a_build_deployed_before_the_lists_is_carried_whole_once(self):
        old = self.home / 'web/assets'
        old.mkdir(parents=True)
        (old / 'main-0.js').write_text('main 0')
        (self.home / 'web/index.html').write_text('build 0')
        self.deploy(build(1))
        self.assertIn('assets/main-0.js', self.served())
        self.assertNotIn('.assets-previous', self.served())
        self.assertEqual(self.own(), ['assets/Dialog-1.js', 'assets/main-1.js', 'assets/shared-AAAA.js'])
        self.deploy(build(2))
        self.assertNotIn('assets/main-0.js', self.served())

    def test_upload_web_sends_this_script(self):
        self.assertIn('$(cat ../scripts/deploy/web-swap.sh)', DEPLOY.read_text())


if __name__ == '__main__':
    unittest.main()
