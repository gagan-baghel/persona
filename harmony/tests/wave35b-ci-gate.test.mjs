import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { readFileSync, statSync } from 'node:fs';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const repoRoot = fileURLToPath(new URL('../..', import.meta.url));
const scriptPath = fileURLToPath(new URL('../../scripts/ci/harmony-native.sh', import.meta.url));
const workflowPath = fileURLToPath(new URL('../../.github/workflows/harmony-native.yml', import.meta.url));
const testPath = fileURLToPath(import.meta.url);

const USER_HOME_PREFIX = new RegExp('/' + 'Users/');
const BASH_BIN = process.platform === 'darwin' ? '/bin/bash' : 'bash';

function runScript(args, extraEnv = {}, unsetEnv = []) {
  const env = { ...process.env, ...extraEnv };
  for (const key of unsetEnv) {
    delete env[key];
  }
  const result = spawnSync(BASH_BIN, [scriptPath, ...args], {
    cwd: repoRoot,
    env,
    encoding: 'utf8',
    timeout: 30_000,
  });
  assert.ifError(result.error);
  return result;
}

test('harmony-native.sh is executable, passes bash -n, and contains no personal home paths', () => {
  const mode = statSync(scriptPath).mode;
  assert.notEqual(mode & 0o111, 0, 'scripts/ci/harmony-native.sh must be executable');

  const syntax = spawnSync(BASH_BIN, ['-n', scriptPath], {
    cwd: repoRoot,
    encoding: 'utf8',
    timeout: 10_000,
  });
  assert.ifError(syntax.error);
  assert.equal(syntax.status, 0, syntax.stderr);

  for (const [label, file] of [
    ['scripts/ci/harmony-native.sh', scriptPath],
    ['.github/workflows/harmony-native.yml', workflowPath],
    ['harmony/tests/wave35b-ci-gate.test.mjs', testPath],
  ]) {
    const content = readFileSync(file, 'utf8');
    assert.equal(USER_HOME_PREFIX.test(content), false, `${label} must not contain personal home directory paths`);
  }
});

test('harmony-native.sh --dry-run prints planned verification stages, debug HAP, and ohosTest HAP', () => {
  const result = runScript(['--dry-run']);
  assert.equal(result.status, 0, result.stderr + result.stdout);
  const out = result.stdout;
  assert.match(out, /HarmonyOS Node host tests/);
  assert.match(out, /HarmonyOS domain fixture suite/);
  assert.match(out, /test_wire_schema\.py/);
  assert.match(out, /test_locale_set_parity\.py/);
  assert.match(out, /test_path_case\.py/);
  assert.match(out, /test_harmony_core\.py/);
  assert.match(out, /test_doc_paths\.py/);
  assert.match(out, /cross_client_tracking\.py --check/);
  assert.match(out, /privacy_check\.py/);
  assert.match(out, /rm -rf harmony\/entry\/\.cxx/);
  assert.match(out, /hvigorw --no-daemon assembleHap -p product=default -p buildMode=debug --no-parallel/);
  assert.match(out, /hvigorw --no-daemon --mode module -p module=entry@ohosTest assembleHap --no-parallel/);
  assert.match(out, /entry-default-unsigned\.hap/);
  assert.match(out, /entry-ohosTest-unsigned\.hap/);
  assert.doesNotMatch(out, /buildMode=release/);
});

test('harmony-native.sh --dry-run plans OHOS native Rust .so builds when library env overrides are unset', () => {
  const result = runScript(
    ['--dry-run'],
    {},
    ['PERSONA_SSH_LIBRARY', 'PERSONA_CORE_LIBRARY', 'PERSONA_CORE_HOST_REPLAY'],
  );
  assert.equal(result.status, 0, result.stderr + result.stdout);
  const out = result.stdout;
  assert.match(out, /cargo build --locked -p persona-core-ohos --example host_replay/);
  assert.match(out, /HarmonyOS SSH Rust core.*cwd=harmony\/native\/ssh.*sh build-ohos\.sh/);
  assert.match(out, /HarmonyOS shared Rust core.*cwd=native\/app-core.*sh scripts\/build-ohos\.sh/);
});

test('harmony-native.sh absolutizes relative CARGO_TARGET_DIR for PERSONA_CORE_HOST_REPLAY', () => {
  const result = runScript(
    ['--host-only', '--dry-run'],
    { CARGO_TARGET_DIR: 'custom-rust-target' },
    ['PERSONA_CORE_HOST_REPLAY'],
  );
  assert.equal(result.status, 0, result.stderr + result.stdout);
  assert.match(result.stdout, /Export PERSONA_CORE_HOST_REPLAY=native\/app-core\/custom-rust-target\/debug\/examples\/host_replay/);
});

test('harmony-native.sh --host-only --dry-run and --skip-hap --dry-run skip HAP builds', () => {
  for (const flag of ['--host-only', '--skip-hap']) {
    const result = runScript([flag, '--dry-run']);
    assert.equal(result.status, 0, result.stderr + result.stdout);
    assert.match(result.stdout, /HarmonyOS Node host tests/);
    assert.match(result.stdout, /privacy_check\.py/);
    assert.doesNotMatch(result.stdout, /hvigorw/);
    assert.doesNotMatch(result.stdout, /assembleHap/);
  }
});

test('harmony-native.sh --release --dry-run includes debug, ohosTest, and unsigned release HAP builds', () => {
  const result = runScript(['--release', '--dry-run']);
  assert.equal(result.status, 0, result.stderr + result.stdout);
  assert.match(result.stdout, /hvigorw --no-daemon assembleHap -p product=default -p buildMode=debug --no-parallel/);
  assert.match(result.stdout, /hvigorw --no-daemon --mode module -p module=entry@ohosTest assembleHap --no-parallel/);
  assert.match(result.stdout, /hvigorw --no-daemon assembleHap -p product=default -p buildMode=release --no-parallel/);
});

test('harmony-native.sh --refresh-deps --dry-run forces OHPM install', () => {
  const result = runScript(['--refresh-deps', '--dry-run']);
  assert.equal(result.status, 0, result.stderr + result.stdout);
  assert.match(result.stdout, /HarmonyOS OHPM install \(300s, cwd=harmony\): ohpm install/);
  assert.match(result.stdout, /HarmonyOS entry OHPM install \(300s, cwd=harmony\/entry\): ohpm install/);
});

test('harmony-native.sh --emulators --dry-run plans the optional emulator smoke stage', () => {
  const result = runScript(['--emulators', '--dry-run']);
  assert.equal(result.status, 0, result.stderr + result.stdout);
  assert.match(result.stdout, /HarmonyOS emulator tri-device smoke/);
});

test('harmony-native.sh fails closed on unknown or conflicting CLI flags', () => {
  const unknown = runScript(['--definitely-unknown-flag']);
  assert.equal(unknown.status, 2);
  assert.match(unknown.stderr, /unknown option: --definitely-unknown-flag/);

  for (const pair of [
    ['--host-only', '--emulators'],
    ['--host-only', '--release'],
    ['--skip-hap', '--release'],
  ]) {
    const conflict = runScript(pair);
    assert.equal(conflict.status, 2, `expected exit 2 for ${pair.join(' ')}`);
    assert.match(conflict.stderr, /conflicting options:/);
  }
});

test('harmony-native.sh fails closed without --dry-run when --without-rust lacks prebuilt host_replay', () => {
  const result = runScript(
    ['--host-only', '--without-rust'],
    { CARGO_TARGET_DIR: 'nonexistent-target-dir-for-test' },
    ['PERSONA_CORE_HOST_REPLAY'],
  );
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /PERSONA_CORE_HOST_REPLAY is required when --without-rust is set/);
});

test('harmony-native.yml enforces opt-in self-hosted triggers, bash 3.2 safe args, and failure log uploads', () => {
  const raw = readFileSync(workflowPath, 'utf8');
  assert.match(raw, /^name:\s*HarmonyOS Native CI/m);
  assert.match(raw, /workflow_dispatch:/);
  assert.match(raw, /build_release:/);
  assert.match(raw, /run_emulators:/);
  assert.match(raw, /pull_request:/);
  assert.match(raw, /concurrency:/);
  assert.match(raw, /cancel-in-progress:\s*true/);
  assert.match(raw, /timeout-minutes:\s*\d+/);
  assert.match(raw, /runs-on:\s*\[self-hosted,\s*macOS,\s*arm64,\s*deveco\]/);
  assert.match(
    raw,
    /if:\s*github\.event_name == 'workflow_dispatch' \|\| contains\(github\.event\.pull_request\.labels\.\*\.name, 'harmony-native'\)/,
  );
  assert.match(raw, /\$\{args\[@\]\+"?\$\{args\[@\]\}"?\}/);
  assert.match(raw, /harmony\/\.hvigor\/outputs\/logs/);
  assert.match(raw, /harmony\/\.hvigor\/outputs\/build-logs/);
  assert.match(raw, /scripts\/ci\/harmony-native\.sh/);
  assert.match(raw, /if:\s*failure\(\)/);
  assert.match(raw, /actions\/upload-artifact@v4/);

  const pyCheckScript = `import json, sys, yaml
doc = yaml.safe_load(sys.stdin.read())
on = doc.get('on') or doc.get(True)
assert 'workflow_dispatch' in on, on
assert 'pull_request' in on, on
inputs = on['workflow_dispatch']['inputs']
assert set(inputs) == {'build_release', 'run_emulators'}
assert inputs['build_release']['type'] == 'boolean'
assert inputs['run_emulators']['type'] == 'boolean'
job = doc['jobs']['harmony-native']
assert "contains(github.event.pull_request.labels.*.name, 'harmony-native')" in job['if']
assert job['runs-on'] == ['self-hosted', 'macOS', 'arm64', 'deveco']
print(json.dumps({'ok': True}))`;

  const directYaml = spawnSync('python3', ['-c', 'import yaml'], { encoding: 'utf8' });
  const hasUv = directYaml.status !== 0 && spawnSync('uv', ['--version'], { encoding: 'utf8' }).status === 0;
  let check;
  if (directYaml.status === 0) {
    check = spawnSync('python3', ['-c', pyCheckScript], { input: raw, encoding: 'utf8' });
  } else if (hasUv) {
    check = spawnSync('uv', ['run', '--with', 'pyyaml', 'python3', '-c', pyCheckScript], {
      cwd: repoRoot,
      input: raw,
      encoding: 'utf8',
    });
  } else {
    const rubyCheckScript = `require 'yaml'; require 'json'
doc = YAML.safe_load(STDIN.read)
on = doc['on'] || doc[true]
raise 'missing on' unless on.is_a?(Hash) && on.key?('workflow_dispatch') && on.key?('pull_request')
inputs = on['workflow_dispatch']['inputs']
raise 'bad inputs' unless inputs.keys.sort == ['build_release', 'run_emulators']
raise 'bad types' unless inputs['build_release']['type'] == 'boolean' && inputs['run_emulators']['type'] == 'boolean'
job = doc['jobs']['harmony-native']
raise 'missing opt-in if' unless job['if'].include?("contains(github.event.pull_request.labels.*.name, 'harmony-native')")
raise 'bad runs-on' unless job['runs-on'] == ['self-hosted', 'macOS', 'arm64', 'deveco']
puts JSON.generate({ ok: true })`;
    check = spawnSync('ruby', ['-e', rubyCheckScript], { input: raw, encoding: 'utf8' });
  }
  assert.ifError(check.error);
  assert.equal(check.status, 0, check.stderr + check.stdout);
});
