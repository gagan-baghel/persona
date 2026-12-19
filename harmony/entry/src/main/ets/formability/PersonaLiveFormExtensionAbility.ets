import type { UIExtensionContentSession, common } from '@kit.AbilityKit';
import { LiveFormExtensionAbility } from '@kit.FormKit';
import type { LiveFormInfo } from '@kit.FormKit';
import {
  WIDGET_STORE_CARDS_KEY,
  WIDGET_STORE_NAME,
  WIDGET_STORE_SNAPSHOT_KEY,
  parseWidgetCardsSnapshot
} from '../core/WidgetCards';
import { parseWidgetSnapshot } from '../core/WidgetSnapshot';
import { Strings } from '../design/Strings';
import { widgetSharedStore } from '../platform/WidgetSharedStore';

/**
 * HarmonyOS API 20+ LiveForm interactive widget extension ability.
 * Handles `onLiveFormCreate` / `onLiveFormDestroy` and projects privacy-safe widget counts
 * into `pages/LiveFormCardPage` via `LocalStorage`.
 */
export default class PersonaLiveFormExtensionAbility extends LiveFormExtensionAbility {
  private readonly activeForms: Map<string, UIExtensionContentSession> = new Map();

  private isFormSupported(): boolean {
    try {
      return canIUse('SystemCapability.Ability.Form');
    } catch (_) {
      return false;
    }
  }

  private bindResources(): void {
    try {
      const ctx = this.context as Object as common.Context | undefined;
      if (ctx?.resourceManager) {
        Strings.bind(ctx.resourceManager);
      }
    } catch (_) {
      // Context may be unmounted in host unit tests.
    }
  }

  activeFormCount(): number {
    return this.activeForms.size;
  }

  onLiveFormCreate(liveFormInfo: LiveFormInfo, session: UIExtensionContentSession): void {
    this.bindResources();
    const formId = liveFormInfo?.formId || '';
    if (formId) {
      this.activeForms.set(formId, session);
    }

    let workingCount = 0;
    let pendingCount = 0;
    try {
      const ctx = this.context as Object as common.Context;
      const cards = parseWidgetCardsSnapshot(
        widgetSharedStore.readSyncMirror(ctx, WIDGET_STORE_CARDS_KEY, WIDGET_STORE_NAME)
      );
      const legacy = parseWidgetSnapshot(
        widgetSharedStore.readSyncMirror(ctx, WIDGET_STORE_SNAPSHOT_KEY, WIDGET_STORE_NAME)
      );
      workingCount = cards.workingCount || legacy.workingCount;
      pendingCount = cards.needsYouCount || legacy.needsYouCount;
    } catch (_) {
      // Keep zero counts when shared widget store is unavailable.
    }

    const storage = new LocalStorage();
    const payload: Record<string, Object> = {};
    payload['formId'] = formId;
    payload['borderRadius'] = liveFormInfo?.borderRadius ?? 16;
    payload['workingCount'] = workingCount;
    payload['pendingCount'] = pendingCount;
    payload['watchesCount'] = 0;
    storage.setOrCreate('liveFormParamsJson', JSON.stringify(payload));
    storage.setOrCreate('liveFormSupported', this.isFormSupported() ? '1' : '0');
    session.loadContent('pages/LiveFormCardPage', storage);
  }

  onLiveFormDestroy(liveFormInfo: LiveFormInfo): void {
    const formId = liveFormInfo?.formId || '';
    if (formId) {
      this.activeForms.delete(formId);
    }
  }
}
