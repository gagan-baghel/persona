import { WorkSchedulerExtensionAbility, workScheduler } from '@kit.BackgroundTasksKit';
import { formBindingData, formProvider } from '@kit.FormKit';
import {
  WIDGET_STORE_CARDS_KEY,
  WIDGET_STORE_FORM_DIMS_KEY,
  WIDGET_STORE_FORM_IDS_KEY,
  WIDGET_STORE_FORM_NAMES_KEY,
  WIDGET_STORE_LAST_BG_REFRESH_KEY,
  WIDGET_STORE_NAME,
  WIDGET_STORE_PENDING_TOGGLES_KEY,
  WIDGET_STORE_RECONCILE_FLAG_KEY,
  WIDGET_STORE_SNAPSHOT_KEY,
  isPermanentFormUpdateError,
  normalizeWidgetFormName,
  parsePendingTodoToggles,
  parseWidgetCardsSnapshot,
  serializeWidgetCardsSnapshot,
  toCardFormBindingObject
} from '../core/WidgetCards';
import type { WidgetCardsSnapshot, WidgetFormName } from '../core/WidgetCards';
import { parseWidgetSnapshot, toFormBindingObject } from '../core/WidgetSnapshot';
import { LocalStore } from '../platform/LocalStore';
import { widgetSharedStore } from '../platform/WidgetSharedStore';
import type { WidgetStoreMutation } from '../platform/WidgetSharedStore';

function parseStringArray(raw: string): string[] {
  if (!raw) return [];
  try {
    const parsed = JSON.parse(raw) as Object;
    if (!Array.isArray(parsed)) return [];
    const items = parsed as Object[];
    const out: string[] = [];
    for (let i = 0; i < items.length; i++) {
      const item = items[i];
      if (typeof item === 'string' && item.trim().length > 0 && !out.includes(item.trim())) {
        out.push(item.trim());
      }
    }
    return out;
  } catch (_) {
    return [];
  }
}

function parseStringRecord(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  if (!raw) return out;
  try {
    const parsed = JSON.parse(raw) as Object;
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return out;
    const rec = parsed as Record<string, Object>;
    const keys = Object.keys(rec);
    for (let i = 0; i < keys.length; i++) {
      const key = keys[i];
      const val = rec[key];
      if (typeof val === 'string' && val.trim().length > 0) {
        out[key] = val.trim();
      }
    }
  } catch (_) {}
  return out;
}

interface BackgroundMaintenanceSnapshot {
  legacyRaw: string;
  updatedCards: WidgetCardsSnapshot;
  formIds: string[];
  dims: Record<string, string>;
  names: Record<string, string>;
}

/**
 * Deferred background `WorkSchedulerExtensionAbility` that refreshes desktop FormKit widget
 * snapshots from multi-process SQLite WAL storage and inspects persisted unsettled mutations
 * (`"state":"unknown"` and crashed in-flight `"state":"pending"` with `"confirmedPending":false`)
 * plus queued widget todo toggles so `EntryAbility` / `ClientModel` reconciles on next resume.
 */
export default class PersonaWorkSchedulerAbility extends WorkSchedulerExtensionAbility {
  private stopped: boolean = false;

  onWorkStart(_work: workScheduler.WorkInfo): void {
    this.stopped = false;
    void this.runBackgroundMaintenance();
  }

  onWorkStop(_work: workScheduler.WorkInfo): void {
    this.stopped = true;
  }

  private async countStaleUnknownMutations(): Promise<number> {
    const local = new LocalStore();
    try {
      await local.open(this.context);
      if (this.stopped) return 0;
      const unknownKeys = await local.keys('mutations:', '"state":"unknown"');
      if (this.stopped) return 0;
      const pendingKeys = await local.keys('mutations:', '"state":"pending"');
      const unsettled = new Set<string>();
      for (let i = 0; i < unknownKeys.length; i++) {
        unsettled.add(unknownKeys[i]);
      }
      // Crashed in-flight pending writes (`confirmedPending: false`) transition to 'unknown' on restore.
      for (let i = 0; i < pendingKeys.length; i++) {
        const key = pendingKeys[i];
        if (unsettled.has(key)) continue;
        try {
          const raw = await local.get(key);
          if (raw && raw.includes('"confirmedPending":false')) {
            unsettled.add(key);
          }
        } catch (_) {}
      }
      return unsettled.size;
    } catch (_) {
      return 0;
    } finally {
      try {
        await local.close();
      } catch (_) {}
    }
  }

  async runBackgroundMaintenance(): Promise<number> {
    if (this.stopped) return 0;
    let refreshedForms = 0;
    try {
      const unknownMutationsCount = await this.countStaleUnknownMutations();
      if (this.stopped) return 0;

      const nowMs = Date.now();
      const readKeys: string[] = [
        WIDGET_STORE_SNAPSHOT_KEY,
        WIDGET_STORE_CARDS_KEY,
        WIDGET_STORE_PENDING_TOGGLES_KEY,
        WIDGET_STORE_FORM_IDS_KEY,
        WIDGET_STORE_FORM_DIMS_KEY,
        WIDGET_STORE_FORM_NAMES_KEY
      ];

      const prepared = await widgetSharedStore.update<BackgroundMaintenanceSnapshot>(
        this.context,
        readKeys,
        (current: Record<string, string>): WidgetStoreMutation<BackgroundMaintenanceSnapshot> => {
          const cardsSnapshot = parseWidgetCardsSnapshot(current[WIDGET_STORE_CARDS_KEY] || '');
          const pendingToggles = parsePendingTodoToggles(current[WIDGET_STORE_PENDING_TOGGLES_KEY] || '');
          const reconcileTotal = unknownMutationsCount + pendingToggles.length;
          const updatedCards: WidgetCardsSnapshot = {
            version: cardsSnapshot.version,
            profileId: cardsSnapshot.profileId,
            managerId: cardsSnapshot.managerId,
            todos: cardsSnapshot.todos,
            openTodos: cardsSnapshot.openTodos,
            pendingToggleCount: pendingToggles.length,
            needsYouCount: cardsSnapshot.needsYouCount,
            workingCount: cardsSnapshot.workingCount,
            idleCount: cardsSnapshot.idleCount,
            unreadCount: cardsSnapshot.unreadCount,
            topAgentTitle: cardsSnapshot.topAgentTitle,
            topAgentState: cardsSnapshot.topAgentState,
            topAgentMachine: cardsSnapshot.topAgentMachine,
            topAgentSession: cardsSnapshot.topAgentSession,
            todayTokens: cardsSnapshot.todayTokens,
            todayTokensRaw: cardsSnapshot.todayTokensRaw,
            onlineComputers: cardsSnapshot.onlineComputers,
            totalComputers: cardsSnapshot.totalComputers,
            topComputerName: cardsSnapshot.topComputerName,
            reconcilePendingCount: reconcileTotal,
            updatedAt: cardsSnapshot.updatedAt,
            lastBackgroundRefreshAt: nowMs,
            demoMode: cardsSnapshot.demoMode
          };

          const writes: Record<string, string> = {};
          writes[WIDGET_STORE_CARDS_KEY] = serializeWidgetCardsSnapshot(updatedCards);
          writes[WIDGET_STORE_LAST_BG_REFRESH_KEY] = String(nowMs);
          if (reconcileTotal > 0) {
            writes[WIDGET_STORE_RECONCILE_FLAG_KEY] = JSON.stringify({
              pendingCount: reconcileTotal,
              flaggedAt: nowMs,
              reason: unknownMutationsCount > 0 ? 'unknown_mutations' : 'pending_widget_toggles'
            });
          }

          return {
            writes: writes,
            result: {
              legacyRaw: current[WIDGET_STORE_SNAPSHOT_KEY] || '',
              updatedCards: updatedCards,
              formIds: parseStringArray(current[WIDGET_STORE_FORM_IDS_KEY] || ''),
              dims: parseStringRecord(current[WIDGET_STORE_FORM_DIMS_KEY] || ''),
              names: parseStringRecord(current[WIDGET_STORE_FORM_NAMES_KEY] || '')
            }
          };
        },
        WIDGET_STORE_NAME
      );

      if (this.stopped) return 0;

      const legacySnapshot = parseWidgetSnapshot(prepared.legacyRaw);
      const staleIds: string[] = [];

      for (let i = 0; i < prepared.formIds.length; i++) {
        if (this.stopped) break;
        const formId = prepared.formIds[i];
        const dim = prepared.dims[formId] || '2*4';
        const formName: WidgetFormName = normalizeWidgetFormName(prepared.names[formId]);
        try {
          const payload = formName === 'PersonaWidgetCard'
            ? toFormBindingObject(legacySnapshot, dim)
            : toCardFormBindingObject(formName, prepared.updatedCards, dim);
          const binding = formBindingData.createFormBindingData(payload);
          await formProvider.updateForm(formId, binding);
          refreshedForms++;
        } catch (err) {
          // Prune ONLY permanent FormKit error codes (16501001 non-existent, 16501003 not owned).
          if (isPermanentFormUpdateError(err as Object)) {
            staleIds.push(formId);
          }
        }
      }

      if (staleIds.length > 0 && !this.stopped) {
        await widgetSharedStore.update<void>(
          this.context,
          [WIDGET_STORE_FORM_IDS_KEY, WIDGET_STORE_FORM_DIMS_KEY, WIDGET_STORE_FORM_NAMES_KEY],
          (current: Record<string, string>): WidgetStoreMutation<void> => {
            const curIds = parseStringArray(current[WIDGET_STORE_FORM_IDS_KEY] || '');
            const curDims = parseStringRecord(current[WIDGET_STORE_FORM_DIMS_KEY] || '');
            const curNames = parseStringRecord(current[WIDGET_STORE_FORM_NAMES_KEY] || '');
            const remaining = curIds.filter((id: string) => !staleIds.includes(id));
            const nextDims: Record<string, string> = {};
            const nextNames: Record<string, string> = {};
            const dimKeys = Object.keys(curDims);
            for (let i = 0; i < dimKeys.length; i++) {
              const key = dimKeys[i];
              if (!staleIds.includes(key)) nextDims[key] = curDims[key];
            }
            const nameKeys = Object.keys(curNames);
            for (let i = 0; i < nameKeys.length; i++) {
              const key = nameKeys[i];
              if (!staleIds.includes(key)) nextNames[key] = curNames[key];
            }
            const writes: Record<string, string> = {};
            writes[WIDGET_STORE_FORM_IDS_KEY] = JSON.stringify(remaining);
            writes[WIDGET_STORE_FORM_DIMS_KEY] = JSON.stringify(nextDims);
            writes[WIDGET_STORE_FORM_NAMES_KEY] = JSON.stringify(nextNames);
            return { writes: writes, result: undefined };
          },
          WIDGET_STORE_NAME
        );
      }
    } catch (_) {}
    return refreshedForms;
  }
}
