import { abilityDelegatorRegistry, TestRunner } from '@kit.TestKit';
import { TEST_MODULE } from '../test/NativeContext';
import { fixtureArgument } from '../test/NativeTransport.test';
import { mockHubSmokeTests } from '../test/MockHubHarness';

// TestAbility calls this inside Hypium, after binding the native test context.
export function registerMockHubSmoke(classArg: string): boolean {
  const selected: boolean = fixtureArgument('mockHubSmoke') === '1' || classArg === 'MockHubHarnessSmoke' ||
    classArg.startsWith('MockHubHarnessSmoke#');
  if (selected) mockHubSmokeTests();
  return selected;
}

export default class OpenHarmonyTestRunner implements TestRunner {
  onPrepare(): void {}
  onRun(): void {
    const delegator = abilityDelegatorRegistry.getAbilityDelegator();
    delegator.startAbility({ bundleName: abilityDelegatorRegistry.getArguments().bundleName, moduleName: TEST_MODULE, abilityName: 'TestAbility' })
      .catch(() => delegator.finishTest('Unable to start native test context', -1, () => {}));
  }
}
