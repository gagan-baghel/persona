import { common } from '@kit.AbilityKit';
import { scopeKey } from '../core/Domain';
import { decodeSessionSnapshot } from '../core/SessionSnapshot';
import type {
  ShareHandoffEnvelope,
  ShareTargetOption
} from '../core/ShareExtensionFlow';
import {
  SHARE_HANDOFF_CONSUMED_KEY,
  SHARE_HANDOFF_PREFS_NAME,
  SHARE_HANDOFF_WAL_KEY,
  buildDefaultShareTargets,
  consumeShareHandoffFromStoreState,
  serializeShareHandoffEnvelope,
  shouldPurgeShareHandoffForHub
} from '../core/ShareExtensionFlow';
import { Wire } from '../models/Wire';
import { LocalStore } from './LocalStore';
import { widgetSharedStore } from './WidgetSharedStore';
import type { WidgetStoreMutation } from './WidgetSharedStore';

/**
 * Persist a confirmed ShareExtension handoff envelope into the multi-process SQLite WAL store
 * so EntryAbility picks it up cleanly on cold start or foreground transition.
 */
export async function stageShareHandoff(
  context: common.Context,
  envelope: ShareHandoffEnvelope
): Promise<boolean> {
  if (!context || !envelope || !envelope.token) return false;
  try {
    const serialized = serializeShareHandoffEnvelope(envelope);
    await widgetSharedStore.update<void>(
      context,
      [SHARE_HANDOFF_WAL_KEY],
      (): WidgetStoreMutation<void> => {
        const writes: Record<string, string> = {};
        writes[SHARE_HANDOFF_WAL_KEY] = serialized;
        return { writes: writes, result: undefined };
      },
      SHARE_HANDOFF_PREFS_NAME
    );
    return true;
  } catch (_) {
    return false;
  }
}

/**
 * Atomically read, validate, mark consumed, and delete any staged WAL share handoff envelope.
 * Guarantees idempotency across cold start, onNewWant, and foreground resume races.
 */
export async function consumePendingShareHandoff(
  context: common.Context,
  expectedToken: string = ''
): Promise<ShareHandoffEnvelope | undefined> {
  if (!context) return undefined;
  try {
    return await widgetSharedStore.update<ShareHandoffEnvelope | undefined>(
      context,
      [SHARE_HANDOFF_WAL_KEY, SHARE_HANDOFF_CONSUMED_KEY],
      (current: Record<string, string>): WidgetStoreMutation<ShareHandoffEnvelope | undefined> => {
        const decision = consumeShareHandoffFromStoreState(
          current[SHARE_HANDOFF_WAL_KEY] || '',
          current[SHARE_HANDOFF_CONSUMED_KEY] || '',
          expectedToken,
          Date.now()
        );
        const writes: Record<string, string> = {};
        if (decision.nextEnvelopeRaw !== (current[SHARE_HANDOFF_WAL_KEY] || '')) {
          writes[SHARE_HANDOFF_WAL_KEY] = decision.nextEnvelopeRaw;
        }
        if (decision.nextConsumedRaw !== (current[SHARE_HANDOFF_CONSUMED_KEY] || '')) {
          writes[SHARE_HANDOFF_CONSUMED_KEY] = decision.nextConsumedRaw;
        }
        return { writes: writes, result: decision.envelope };
      },
      SHARE_HANDOFF_PREFS_NAME
    );
  } catch (_) {
    return undefined;
  }
}

/**
 * Purge any WAL-staged share handoff envelope belonging to a deleted/forgotten Hub.
 */
export async function purgeShareHandoffsForHub(
  context: common.Context,
  hubId: string,
  clearUnscoped: boolean = false
): Promise<void> {
  if (!context) return;
  try {
    await widgetSharedStore.update<void>(
      context,
      [SHARE_HANDOFF_WAL_KEY, SHARE_HANDOFF_CONSUMED_KEY],
      (current: Record<string, string>): WidgetStoreMutation<void> => {
        const raw = current[SHARE_HANDOFF_WAL_KEY] || '';
        const writes: Record<string, string> = {};
        if (shouldPurgeShareHandoffForHub(raw, hubId, clearUnscoped, Date.now())) {
          writes[SHARE_HANDOFF_WAL_KEY] = '';
        }
        if (clearUnscoped && current[SHARE_HANDOFF_CONSUMED_KEY]) {
          writes[SHARE_HANDOFF_CONSUMED_KEY] = '';
        }
        return { writes: writes, result: undefined };
      },
      SHARE_HANDOFF_PREFS_NAME
    );
  } catch (_) {}
}

/**
 * Load paired Hub profile and cached active session targets from LocalStore without touching the network.
 */
export async function loadShareTargetsFromLocalStore(context: common.Context): Promise<ShareTargetOption[]> {
  if (!context) return buildDefaultShareTargets();
  const local = new LocalStore('persona.db');
  try {
    await local.open(context);
    const saved = Wire.parse(await local.get('profiles'));
    const profileRows = Wire.rows(saved, 'profiles');
    const activeId = Wire.text(saved, 'active');
    let activeRow = profileRows.find((item: Record<string, Object>): boolean => Wire.text(item, 'id') === activeId);
    if (!activeRow && profileRows.length > 0) activeRow = profileRows[0];

    const profileId = activeRow ? Wire.text(activeRow, 'id') : '';
    const profileName = activeRow ? Wire.text(activeRow, 'name', profileId) : '';
    const managerId = activeRow ? Wire.text(activeRow, 'manager') : '';

    const sessions: ShareTargetOption[] = [];
    if (profileId) {
      const scope = scopeKey({ groupId: profileId, managerId: managerId });
      const snapRaw = await local.get('snapshot:' + scope);
      const snap = decodeSessionSnapshot(snapRaw);
      if (snap) {
        const rows = Wire.rows(snap, 'sessions');
        for (let i = 0; i < rows.length && sessions.length < 7; i++) {
          const row = rows[i];
          const data = Wire.parse(Wire.text(row, 'raw', '{}'));
          if (Wire.bool(data, 'archived') || Wire.bool(data, 'assistant')) continue;
          const machineId = Wire.text(row, 'machine');
          const sessionId = Wire.text(row, 'session', Wire.text(row, 'id'));
          if (!machineId || !sessionId) continue;
          const title = Wire.text(row, 'title', sessionId);
          const subtitle = Wire.text(data, 'machine_name', machineId);
          sessions.push({
            id: 'session:' + machineId + ':' + sessionId,
            kind: 'session',
            label: title,
            subtitle: subtitle,
            profileId: profileId,
            managerId: managerId,
            machineId: machineId,
            sessionId: sessionId
          });
        }
      }
    }
    return buildDefaultShareTargets(profileId, profileName, managerId, sessions);
  } catch (_) {
    return buildDefaultShareTargets();
  } finally {
    try { await local.close(); } catch (_) {}
  }
}
