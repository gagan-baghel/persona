from pathlib import Path
import unittest

import yaml

ROOT = Path(__file__).resolve().parents[2]
REPO = "${{ github.repository }}"
BRANCH = "${{ github.ref_name }}"
FULL = "${{ inputs.full }}"
CI_LANE = "${{ inputs.lanes }}"
APPLE_LANE = "${{ inputs.lane || 'ios' }}"
# The vision lane runs one UI journey per dispatch (#19877); each journey is its own group.
# server-test.yml's compile-only runs (tests: false) are a group of their own (#28208).
SERVER_TESTS = "${{ !inputs.tests && '-build' || '' }}"
VISION_JOURNEY = "${{ inputs.lane == 'vision' && format('-{0}', inputs.vision_journey || 'pairing') || '' }}"


def workflow(filename):
    return yaml.load((ROOT / '.github/workflows' / filename).read_text(), Loader=yaml.BaseLoader)


def group(filename, repo='example/project', branch='main', full='true', lanes='auto', lane='ios', journey='pairing',
          tests='true'):
    template = workflow(filename)['concurrency']['group']
    return (template.replace(REPO, repo).replace(BRANCH, branch).replace(FULL, full)
            .replace(CI_LANE, lanes).replace(VISION_JOURNEY, '-' + journey if lane == 'vision' else '')
            .replace(APPLE_LANE, lane).replace(SERVER_TESTS, '' if tests == 'true' else '-build'))


class ConcurrencyTests(unittest.TestCase):
    def test_all_manual_entry_points_cancel_same_branch_lane_not_same_commit_key(self):
        for filename, prefix in [('ci.yml', 'ci'), ('apple-test.yml', 'apple'),
                                 ('server-test.yml', 'server'), ('android-test.yml', 'android'),
                                 ('scripts-tests.yml', 'scripts'), ('web-ui-e2e.yml', 'web-ui-e2e')]:
            with self.subTest(filename=filename):
                config = workflow(filename)['concurrency']
                self.assertEqual(config['cancel-in-progress'], 'true')
                self.assertTrue(config['group'].startswith(prefix + '-'))
                self.assertIn(REPO, config['group'])
                self.assertIn(BRANCH, config['group'])
                self.assertNotIn('github.sha', config['group'])
                self.assertNotIn('github.run_id', config['group'])
                self.assertNotIn('${{', group(filename))
                self.assertNotEqual(group(filename, repo='example/project'), group(filename, repo='another/project'))
                self.assertNotEqual(group(filename, branch='main'), group(filename, branch='feature'))

    def test_lanes_and_caller_groups_remain_independent(self):
        self.assertNotEqual(group('ci.yml', full='false', lanes='server'),
                            group('ci.yml', full='false', lanes='android'))
        self.assertNotEqual(group('ci.yml', full='true', lanes='auto'),
                            group('ci.yml', full='false', lanes='auto'))
        self.assertNotEqual(group('apple-test.yml', lane='ios'), group('apple-test.yml', lane='macos'))
        self.assertNotEqual(group('apple-test.yml', lane='vision', journey='pairing'),
                            group('apple-test.yml', lane='vision', journey='navigation'))
        self.assertEqual(group('apple-test.yml', lane='ios', journey='pairing'),
                         group('apple-test.yml', lane='ios', journey='navigation'))
        self.assertNotEqual(group('ci.yml', lanes='apple'), group('apple-test.yml', lane='ios'))
        # A compile-only server run never cancels one with the test shards, nor the other way round.
        self.assertNotEqual(group('server-test.yml', tests='true'), group('server-test.yml', tests='false'))
        # Stable file prefixes deduplicate direct/reusable lane dispatches without
        # reusing the caller's github.workflow group, which would cancel the caller.
        for filename in ('apple-test.yml', 'server-test.yml', 'android-test.yml', 'scripts-tests.yml'):
            self.assertNotIn('github.workflow', workflow(filename)['concurrency']['group'])
        self.assertEqual(set(workflow('ci.yml')['on']), {'workflow_dispatch'})
        self.assertIn('workflow_call', workflow('apple-test.yml')['on'])
        self.assertIn('workflow_dispatch', workflow('apple-test.yml')['on'])

    def test_web_matrix_shards_full_and_core_only_suites(self):
        job = workflow('web-test.yml')['jobs']['web']
        self.assertIn('strategy', job)
        strategy = job['strategy']
        self.assertEqual(int(strategy['max-parallel']), 2)
        self.assertEqual(strategy['fail-fast'], 'false')
        self.assertEqual(strategy['matrix']['shard'], ['1/2', '2/2'])
        self.assertEqual(job['env']['PERSONA_WEB_TEST_SHARD'], '${{ matrix.shard }}')

    def test_heavy_matrices_keep_all_shards_with_bounded_parallelism(self):
        for filename, job, maximum, size in [('server-test.yml', 'server', 2, 7),
                                              ('android-test.yml', 'android', 2, 2),
                                              ('scripts-tests.yml', 'scripts', 1, 2)]:
            with self.subTest(filename=filename):
                strategy = workflow(filename)['jobs'][job]['strategy']
                self.assertEqual(int(strategy['max-parallel']), maximum)
                self.assertEqual(strategy['fail-fast'], 'false')
                self.assertEqual(len(next(iter(strategy['matrix'].values()))), size)


if __name__ == '__main__':
    unittest.main()
