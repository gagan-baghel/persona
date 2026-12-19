import { common } from '@kit.AbilityKit';
import { nativeHomeShortcuts } from './NativeHomeShortcuts';

/**
 * Delegates legacy Wave 17 shortcut status/forget hooks into the single authoritative
 * `nativeHomeShortcuts` controller so `pending_approvals` and launcher 4-slot visibility
 * never have conflicting updates.
 */
export function syncShortcutsOnStatus(pendingCount: number, _workingCount: number, _context: common.Context): void {
  nativeHomeShortcuts.setPendingApprovalsCount(pendingCount, true, false).catch(() => {});
}

export async function clearShortcutsOnForget(hubId: string, context: common.Context): Promise<void> {
  await nativeHomeShortcuts.clearOnForget(hubId, context);
}
