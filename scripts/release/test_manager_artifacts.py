import copy
import gzip
import hashlib
import json
from pathlib import Path
import sys
import tempfile
import unittest

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import manager_artifacts as ma  # noqa: E402

COMMIT = 'a' * 40
BUILD = 202611070001


def _build_release_dir(directory, *, build=BUILD):
    directory = Path(directory)
    files = {}
    for platform in ('linux-amd64', 'darwin-arm64'):
        raw = f'manager-{platform}'.encode()
        packed = gzip.compress(raw, mtime=0)
        name = f'personad-{platform}.gz'
        (directory / name).write_bytes(packed)
        files[platform] = {
            'name': name,
            'size': len(packed),
            'sha256': hashlib.sha256(packed).hexdigest(),
            'binary_sha256': hashlib.sha256(raw).hexdigest(),
        }
    manifest = {
        'version': f'master-{COMMIT[:12]}-{build}',
        'build': build,
        'commit': COMMIT,
        'files': files,
    }
    latest = {
        'version': manifest['version'],
        'build': build,
        'commit': COMMIT,
        'files': {'linux-amd64': copy.deepcopy(files['linux-amd64'])},
    }
    (directory / 'manager-manifest.json').write_text(json.dumps(manifest), encoding='utf-8')
    (directory / 'latest.json').write_text(json.dumps(latest), encoding='utf-8')
    return manifest, latest


class ManagerArtifactsTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='manager-artifacts-')
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.manifest, self.latest = _build_release_dir(self.root)

    def test_valid_int_and_string_builds_and_absent_manifest(self):
        self.assertEqual(ma.manager_manifest(self.root, COMMIT, BUILD), self.manifest)
        self.assertEqual(ma.manager_manifest(self.root, COMMIT, str(BUILD)), self.manifest)

        str_dir = self.root / 'str-build'
        str_dir.mkdir()
        str_manifest, _ = _build_release_dir(str_dir, build=str(BUILD))
        self.assertEqual(ma.manager_manifest(str_dir, COMMIT, BUILD), str_manifest)
        self.assertEqual(ma.manager_manifest(str_dir, COMMIT, str(BUILD)), str_manifest)

        empty = self.root / 'empty'
        empty.mkdir()
        self.assertIsNone(ma.manager_manifest(empty))

    def test_malformed_json_shapes_and_types_raise_value_error(self):
        cases = [
            ('non-dict-manifest', '[]', json.dumps(self.latest)),
            ('null-manifest', 'null', json.dumps(self.latest)),
            ('non-dict-latest', json.dumps(self.manifest), '[]'),
            ('null-latest', json.dumps(self.manifest), 'null'),
            (
                'list-files-manifest',
                json.dumps(dict(self.manifest, files=['linux-amd64', 'darwin-arm64'])),
                json.dumps(self.latest),
            ),
            (
                'list-files-latest',
                json.dumps(self.manifest),
                json.dumps(dict(self.latest, files=['linux-amd64'])),
            ),
            (
                'non-string-commit',
                json.dumps(dict(self.manifest, commit=123)),
                json.dumps(dict(self.latest, commit=123)),
            ),
            (
                'null-commit',
                json.dumps(dict(self.manifest, commit=None)),
                json.dumps(dict(self.latest, commit=None)),
            ),
            (
                'bool-build',
                json.dumps(dict(self.manifest, build=True)),
                json.dumps(dict(self.latest, build=True)),
            ),
            (
                'float-build',
                json.dumps(dict(self.manifest, build=float(BUILD))),
                json.dumps(dict(self.latest, build=float(BUILD))),
            ),
        ]
        for label, manifest_text, latest_text in cases:
            with self.subTest(label=label):
                (self.root / 'manager-manifest.json').write_text(manifest_text, encoding='utf-8')
                (self.root / 'latest.json').write_text(latest_text, encoding='utf-8')
                with self.assertRaises(ValueError):
                    ma.manager_manifest(self.root)
        # Restore valid files and verify bool build parameter is rejected too.
        (self.root / 'manager-manifest.json').write_text(json.dumps(self.manifest), encoding='utf-8')
        (self.root / 'latest.json').write_text(json.dumps(self.latest), encoding='utf-8')
        with self.assertRaises(ValueError):
            ma.manager_manifest(self.root, COMMIT, True)

    def test_symlinked_manifests_are_rejected(self):
        outside = self.root / 'outside'
        outside.mkdir()
        for filename in ('manager-manifest.json', 'latest.json'):
            with self.subTest(filename=filename):
                target = self.root / filename
                original = target.read_bytes()
                shadow = outside / filename
                shadow.write_bytes(original)
                target.unlink()
                target.symlink_to(shadow)
                with self.assertRaises(ValueError):
                    ma.manager_manifest(self.root)
                target.unlink()
                target.write_bytes(original)


if __name__ == '__main__':
    unittest.main()
