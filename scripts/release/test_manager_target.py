"""manager_target staging rolls back failed transactions and leaves no stray temp files."""
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import stat
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import manager_target as target_module
sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "test"))
import file_modes  # noqa: E402


def gzip_bytes(data):
    buf = io.BytesIO()
    with gzip.GzipFile(fileobj=buf, mode='wb') as stream:
        stream.write(data)
    return io.BytesIO(buf.getvalue())


class ManagerTargetStagingTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix='persona-manager-target-')
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        self.target = {'dir': str(self.root)}
        self.payload = b'fake-manager-binary-bytes'
        self.sha256 = hashlib.sha256(self.payload).hexdigest()

    def make_plan(self, run_id='run-1', idle_verified_at='2026-12-02T00:00:00Z'):
        return {
            'run_id': run_id,
            'size': len(self.payload),
            'binary_sha256': self.sha256,
            'idle_verified_at': idle_verified_at,
            'idle_valid_until': '2026-12-02T01:00:00Z',
            'idle_snapshot_sha256': '0' * 64,
        }

    def test_stage_rolls_back_directory_on_checksum_mismatch_allowing_retry(self):
        plan = self.make_plan('run-retry')
        bad = b'X' * len(self.payload)
        with patch.object(target_module, 'inspect', return_value={}):
            with self.assertRaisesRegex(ValueError, 'checksum or size'):
                target_module.stage(self.target, plan, gzip_bytes(bad))
            self.assertFalse((self.root / '.manager-updates' / 'run-retry').exists(),
                             'failed stage left transaction directory behind')
            staged = target_module.stage(self.target, plan, gzip_bytes(self.payload))
        self.assertTrue(Path(staged['candidate']).is_file())
        self.assertTrue(Path(staged['plan']).is_file())

    def test_stage_rolls_back_directory_on_size_overflow_and_corrupt_gzip(self):
        with patch.object(target_module, 'inspect', return_value={}):
            with self.assertRaisesRegex(ValueError, 'exceeds release size'):
                target_module.stage(self.target, self.make_plan('run-big'), gzip_bytes(self.payload + b'!'))
            self.assertFalse((self.root / '.manager-updates' / 'run-big').exists())

            with self.assertRaises((OSError, EOFError, gzip.BadGzipFile)):
                target_module.stage(self.target, self.make_plan('run-corrupt'), io.BytesIO(b'not-gzip-data'))
            self.assertFalse((self.root / '.manager-updates' / 'run-corrupt').exists())

    def test_stage_rejects_traversal_and_unsafe_run_id(self):
        abs_escape = str(self.root / 'abs-escape')
        bad_ids = ['', '.', '..', '../escape', 'nested/run', abs_escape, 'bad\\slash', 'bad\0nul', None, 123]
        with patch.object(target_module, 'inspect', return_value={}):
            for bad_id in bad_ids:
                with self.subTest(run_id=bad_id):
                    plan = self.make_plan(bad_id)
                    with self.assertRaises(ValueError):
                        target_module.stage(self.target, plan, gzip_bytes(self.payload))
        self.assertFalse((self.root / 'escape').exists())
        self.assertFalse((self.root / 'abs-escape').exists())

    def test_stage_creates_candidate_and_plan_with_private_modes_at_open_time(self):
        plan = self.make_plan('run-modes')
        observed_plan_mode = []
        real_dump = target_module.json.dump

        def spy_dump(obj, fp, *args, **kwargs):
            observed_plan_mode.append(stat.S_IMODE(os.fstat(fp.fileno()).st_mode))
            return real_dump(obj, fp, *args, **kwargs)

        with patch.object(target_module, 'inspect', return_value={}), \
                patch.object(target_module.json, 'dump', side_effect=spy_dump):
            staged = target_module.stage(self.target, plan, gzip_bytes(self.payload))
        self.assertEqual(observed_plan_mode, [file_modes.reported(0o600)],
                         f'plan.json must be created 0600 before writing, got {[oct(m) for m in observed_plan_mode]}')
        file_modes.assert_mode(self, staged['candidate'], 0o700)
        file_modes.assert_mode(self, staged['plan'], 0o600)

    def test_refresh_plan_cleans_up_temp_file_on_write_or_replace_failure(self):
        plan = self.make_plan('run-refresh')
        updated = self.make_plan('run-refresh', idle_verified_at='2026-12-02T00:05:00Z')
        with patch.object(target_module, 'inspect', return_value={}):
            staged = target_module.stage(self.target, plan, gzip_bytes(self.payload))
            run_dir = Path(staged['plan']).parent

            with patch.object(target_module.os, 'replace', side_effect=OSError('replace failed')):
                with self.assertRaises(OSError):
                    target_module.refresh_plan(self.target, updated)
            self.assertEqual(sorted(p.name for p in run_dir.iterdir()), ['candidate', 'plan.json'])
            self.assertEqual(json.loads(Path(staged['plan']).read_text()), plan)

            with patch.object(target_module.json, 'dump', side_effect=RuntimeError('dump failed')):
                with self.assertRaises(RuntimeError):
                    target_module.refresh_plan(self.target, updated)
            self.assertEqual(sorted(p.name for p in run_dir.iterdir()), ['candidate', 'plan.json'])
            self.assertEqual(json.loads(Path(staged['plan']).read_text()), plan)

            with self.assertRaises(ValueError):
                target_module.refresh_plan(self.target, self.make_plan('../escape'))

            refreshed = target_module.refresh_plan(self.target, updated)
            self.assertEqual(json.loads(Path(refreshed['plan']).read_text()), updated)
            self.assertEqual(sorted(p.name for p in run_dir.iterdir()), ['candidate', 'plan.json'])


if __name__ == '__main__':
    unittest.main()
