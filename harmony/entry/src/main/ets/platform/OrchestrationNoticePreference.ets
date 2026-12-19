import { common } from '@kit.AbilityKit';
import { preferences } from '@kit.ArkData';

const NOTICE_PREFS_NAME = 'persona_orchestration_notice';
const MODEL_LED_RETIRED_SEEN_KEY = 'model_led_retired.seen';

/**
 * Remembers on this device that the owner dismissed the one-time "Balanced was retired" notice (#29028), so it does not
 * come back while the hub keeps reporting `orchestration_policy_notice`. Nothing is written to the hub. If the store
 * cannot be opened the notice shows again next time, which is harmless.
 */
@ObservedV2
export class OrchestrationNoticePreference {
  @Trace modelLedRetiredSeen: boolean = false;
  private store: preferences.Preferences | undefined;

  load(context: common.Context | undefined): void {
    if (this.store || !context) return;
    try {
      const store = preferences.getPreferencesSync(context, { name: NOTICE_PREFS_NAME });
      this.modelLedRetiredSeen = store.getSync(MODEL_LED_RETIRED_SEEN_KEY, false) === true;
      this.store = store;
    } catch (_) { /* The notice stays dismissible for this session. */ }
  }

  dismissModelLedRetired(): void {
    this.modelLedRetiredSeen = true;
    const store = this.store;
    if (!store) return;
    try {
      store.putSync(MODEL_LED_RETIRED_SEEN_KEY, true);
      store.flush().catch(() => {});
    } catch (_) { /* Shown again next time; harmless. */ }
  }
}

export const orchestrationNoticePreference = new OrchestrationNoticePreference();
