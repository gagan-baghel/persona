import { LengthMetrics } from '@kit.ArkUI';
import type {
  DonePref,
  ExtensionNotificationCategory,
  NotifyPrefsMutationKind,
  NotifyPrefsState,
  QuietHoursConfig,
  QuietHoursPatch
} from '../core/NotificationSettings';
import {
  applyOptimisticExtensionCategoryEnabled,
  buildExtensionCategoryTogglePayload,
  clockToMinutes,
  currentTimeZoneId,
  DEFAULT_QUIET_END,
  DEFAULT_QUIET_START,
  devicePrefsPath,
  EXTENSION_NOTIFY_CATEGORIES_FEATURE,
  extensionCategoryKey,
  extensionCategorySubtitle,
  extensionNotificationCategoriesPath,
  extensionNotificationCategoryTogglePath,
  extensionNotificationLanguageHeaders,
  filterMutedManagersByRoster,
  formatNotifyDurationSpec,
  minutesToClock,
  NotifyPrefsMutationQueue,
  parseExtensionNotificationCategories,
  quietTimeZoneDiffers
} from '../core/NotificationSettings';
import { buildLnModePayload, parseLnModeResponse, pushLnModePath } from '../core/PushIntercepts';
import { Colors } from '../design/Colors';
import { PersonaSectionLabel } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { assistantNotificationsStore } from '../models/AssistantNotificationsStore';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { HttpFailure } from '../platform/HubTransport';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

const DONE_OPTIONS: DonePref[] = ['off', 'long', 'always'];

@ComponentV2
export struct NotificationSettingsPanel {
  @Require @Param model: ClientModel;
  @Param active: boolean = true;
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private loading: boolean = false;
  @Local private loadError: string = '';
  @Local private prefs: NotifyPrefsState | undefined = undefined;
  @Local private lnModeLoaded: boolean = false;
  @Local private lnModeSupported: boolean = false;
  @Local private lnModeEnabled: boolean = false;
  @Local private lnModeBusy: boolean = false;
  @Local private extCategories: ExtensionNotificationCategory[] = [];
  @Local private extSavingKeys: string[] = [];

  private mounted: boolean = false;
  private readSeq: number = 0;
  private lnWriteSeq: number = 0;
  private extWriteSeq: number = 0;
  private queue: NotifyPrefsMutationQueue | undefined = undefined;

  aboutToAppear(): void {
    this.mounted = true;
    void this.loadAll();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.readSeq++;
    this.lnWriteSeq++;
    this.extWriteSeq++;
    this.extSavingKeys = [];
    this.queue?.reset();
    this.queue = undefined;
  }

  @Monitor('active', 'model', 'model.connected', 'model.profile', 'model.demo', 'model.features')
  onScopeChanged(): void {
    if (!this.mounted) return;
    if (this.active) {
      this.queue?.reset();
      this.prefs = undefined;
      this.extWriteSeq++;
      this.extSavingKeys = [];
      this.extCategories = [];
      void this.loadAll();
    }
  }

  @Monitor('model.pushGradingEnabled')
  onPushGradingBroadcast(): void {
    if (typeof this.model.pushGradingEnabled === 'boolean' && this.lnModeSupported) {
      this.lnModeEnabled = this.model.pushGradingEnabled;
    }
  }

  private cardRim(): ResourceColor {
    return this.env.dark ? (Colors.styleEdge || Colors.hairlineGlass) : PhoneStyle.cardBorder(this.env.dark);
  }

  private createQueue(
    owner: ClientModel,
    generation: number,
    scope: string,
    deviceId: string
  ): NotifyPrefsMutationQueue {
    const admit = (): boolean => this.mounted && owner === this.model && owner.owns(generation, scope);
    return new NotifyPrefsMutationQueue({
      putPrefs: async (payload: Record<string, Object>): Promise<Record<string, Object>> => {
        return await owner.repo().call(devicePrefsPath(deviceId), 'PUT', payload, '', admit);
      },
      registerDevice: async (): Promise<boolean> => {
        if (!admit()) return false;
        return await owner.registerPushDevice();
      },
      onApplied: (next: NotifyPrefsState): void => {
        if (admit()) {
          this.prefs = next;
        }
      },
      onSaved: (): void => {
        if (admit()) Haptics.success();
      },
      onFailed: (error: Error, _kind: NotifyPrefsMutationKind): void => {
        if (!admit()) return;
        Haptics.error();
        toastCenter.error(this.formatFailure(error, 'notif_prefs_save_failed'));
      }
    });
  }

  private async loadAll(): Promise<void> {
    if (!this.mounted || !this.active) return;
    const owner = this.model;
    const seq = ++this.readSeq;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const current = (): boolean => this.mounted && seq === this.readSeq && owner === this.model && owner.owns(generation, scope);

    if (!owner.profile.id || (!owner.connected && !owner.demo)) {
      this.loading = false;
      this.loadError = '';
      this.prefs = undefined;
      this.lnModeLoaded = false;
      this.lnModeSupported = false;
      this.extCategories = [];
      this.extSavingKeys = [];
      return;
    }

    this.loading = true;
    this.loadError = '';
    const loadExtCategories = !owner.demo && owner.features.includes(EXTENSION_NOTIFY_CATEGORIES_FEATURE);
    try {
      const deviceId = await owner.pushDeviceId();
      if (!current()) return;

      const repo = owner.repo();
      const extLangHeaders = extensionNotificationLanguageHeaders(owner.language);
      const settled = await Promise.allSettled([
        repo.call(devicePrefsPath(deviceId), 'GET', {}, '', current),
        repo.call(pushLnModePath(), 'GET', {}, '', current),
        loadExtCategories
          ? repo.call(extensionNotificationCategoriesPath(), 'GET', {}, '', current, false, undefined, false, undefined, extLangHeaders)
          : Promise.resolve({} as Record<string, Object>)
      ]);
      if (!current()) return;

      const prefsRes = settled[0];
      const lnRes = settled[1];
      const extRes = settled[2];

      if (loadExtCategories && extRes.status === 'fulfilled') {
        this.extCategories = parseExtensionNotificationCategories(extRes.value);
      } else {
        this.extCategories = [];
      }

      if (lnRes.status === 'fulfilled') {
        this.lnModeSupported = true;
        this.lnModeEnabled = parseLnModeResponse(lnRes.value);
        this.lnModeLoaded = true;
      } else {
        const err = lnRes.reason as Object;
        if (err instanceof HttpFailure && (err.status === 404 || err.status === 405 || err.status === 501)) {
          this.lnModeSupported = false;
          this.lnModeEnabled = false;
        }
        this.lnModeLoaded = true;
      }

      if (prefsRes.status === 'fulfilled') {
        const queue = this.createQueue(owner, generation, scope, deviceId);
        this.queue = queue;
        this.prefs = queue.setLoaded(prefsRes.value);
        this.loadError = '';
      } else {
        this.loadError = this.formatFailure(prefsRes.reason as Object, 'notif_prefs_load_failed');
      }
    } catch (err) {
      if (current()) {
        this.loadError = this.formatFailure(err as Object, 'notif_prefs_load_failed');
      }
    } finally {
      if (current()) {
        this.loading = false;
      }
    }
  }

  private async saveLnMode(nextEnabled: boolean): Promise<void> {
    if (!this.lnModeSupported || this.lnModeBusy || nextEnabled === this.lnModeEnabled) return;
    const owner = this.model;
    if (!owner.connected && !owner.demo) {
      toastCenter.error(tr('offline'));
      return;
    }
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const seq = ++this.lnWriteSeq;
    const admit = (): boolean => this.mounted && seq === this.lnWriteSeq && owner === this.model && owner.owns(generation, scope);
    const previous = this.lnModeEnabled;

    this.lnModeBusy = true;
    this.lnModeEnabled = nextEnabled;
    try {
      const res = await owner.repo().call(
        pushLnModePath(),
        'PUT',
        buildLnModePayload(nextEnabled),
        '',
        admit
      );
      if (!admit()) return;
      const confirmed = parseLnModeResponse(res);
      this.lnModeEnabled = confirmed;
      Haptics.success();
      assistantNotificationsStore.handlePushGradingChanged(owner, confirmed);
    } catch (err) {
      if (!admit()) return;
      this.lnModeEnabled = previous;
      Haptics.error();
      toastCenter.error(this.formatFailure(err as Object, 'notif_prefs_save_failed'));
    } finally {
      if (this.mounted && seq === this.lnWriteSeq) {
        this.lnModeBusy = false;
      }
    }
  }

  private isExtCategorySaving(category: ExtensionNotificationCategory): boolean {
    return this.extSavingKeys.includes(extensionCategoryKey(category.extension, category.id));
  }

  private isExtReadOnlySession(): boolean {
    return this.model.viewerRole === 'answer_only' || this.model.viewerRole === 'read_only' ||
      !this.model.connected || this.model.demo;
  }

  private async toggleExtensionCategory(category: ExtensionNotificationCategory, nextEnabled: boolean): Promise<void> {
    if (!category.canDisable || this.isExtReadOnlySession() || this.isExtCategorySaving(category) || nextEnabled === category.enabled) {
      return;
    }
    const owner = this.model;
    if (!owner.connected || owner.demo) {
      toastCenter.error(tr('offline'));
      return;
    }
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const writeEpoch = this.extWriteSeq;
    const key = extensionCategoryKey(category.extension, category.id);
    const admit = (): boolean => this.mounted && writeEpoch === this.extWriteSeq && owner === this.model && owner.owns(generation, scope);

    this.extSavingKeys = this.extSavingKeys.concat([key]);
    this.extCategories = applyOptimisticExtensionCategoryEnabled(this.extCategories, category.extension, category.id, nextEnabled);
    try {
      await owner.repo().call(
        extensionNotificationCategoryTogglePath(category.extension, category.id),
        'PUT',
        buildExtensionCategoryTogglePayload(nextEnabled),
        '',
        admit,
        false,
        undefined,
        false,
        undefined,
        extensionNotificationLanguageHeaders(owner.language)
      );
      if (!admit()) return;
      Haptics.success();
    } catch (err) {
      if (!admit()) return;
      this.extCategories = applyOptimisticExtensionCategoryEnabled(this.extCategories, category.extension, category.id, !nextEnabled);
      Haptics.error();
      const message = this.formatFailure(err as Object, 'failed');
      toastCenter.error(tr('extension_alerts_failed').replace('{error}', message));
    } finally {
      if (this.mounted && writeEpoch === this.extWriteSeq) {
        this.extSavingKeys = this.extSavingKeys.filter((item: string) => item !== key);
      }
    }
  }

  private rosterManagers(): ResourceRow[] {
    return this.model.listedManagers().filter((r: ResourceRow) => !r.isInstallingManager());
  }

  private rosterManagerIds(): string[] {
    return this.rosterManagers().map((r: ResourceRow) => r.id);
  }

  private isManagerMuted(managerId: string): boolean {
    if (!this.prefs || !Array.isArray(this.prefs.muted_managers)) return false;
    const activeMuted = filterMutedManagersByRoster(this.prefs.muted_managers, this.rosterManagerIds());
    return activeMuted.includes(managerId);
  }

  private toggleManagerNotifications(managerId: string, allowNotifications: boolean): void {
    const queue = this.queue;
    if (!queue || !this.prefs) return;
    const ids = this.rosterManagerIds();
    void queue.enqueueToggleMutedManager(managerId, !allowNotifications, ids);
  }

  private quietConfig(): QuietHoursConfig {
    return this.prefs?.quiet || { enabled: false, start: DEFAULT_QUIET_START, end: DEFAULT_QUIET_END };
  }

  private saveQuietHours(patch: QuietHoursPatch): void {
    const queue = this.queue;
    if (!queue) return;
    const localTz = currentTimeZoneId();
    const withTz: QuietHoursPatch = localTz
      ? { enabled: patch.enabled, start: patch.start, end: patch.end, tz: localTz }
      : patch;
    void queue.enqueueQuietHours(withTz);
  }

  private pickQuietClock(which: 'start' | 'end'): void {
    const current = this.quietConfig();
    const sourceClock = which === 'start' ? current.start : current.end;
    const mins = clockToMinutes(sourceClock);
    const seed = new Date();
    seed.setHours(Math.floor(mins / 60), mins % 60, 0, 0);
    this.getUIContext().showTimePickerDialog({
      selected: seed,
      useMilitaryTime: true,
      onAccept: (result: TimePickerResult): void => {
        const h = result.hour ?? Math.floor(mins / 60);
        const m = result.minute ?? (mins % 60);
        const picked = minutesToClock(h * 60 + m);
        this.saveQuietHours(which === 'start' ? { start: picked } : { end: picked });
      }
    });
  }

  private doneOptionLabel(option: DonePref): string {
    if (option === 'off') return tr('notif_prefs_done_off');
    if (option === 'always') return tr('notif_prefs_done_always');
    return tr('notif_prefs_done_long');
  }

  private durationText(seconds: number | undefined): string {
    const spec = formatNotifyDurationSpec(seconds);
    return tr(spec.unit === 'm' ? 'notif_prefs_duration_min' : 'notif_prefs_duration_sec')
      .replace('{count}', String(spec.count));
  }

  private doneFooterText(): string {
    return tr('notif_prefs_done_footer')
      .replace('{delay}', this.durationText(this.prefs?.done_delay_seconds))
      .replace('{long}', this.durationText(this.prefs?.long_turn_seconds));
  }

  private formatFailure(err: Object | undefined | null, fallbackKey: string): string {
    if (err instanceof HttpFailure) {
      if (err.userMessage && err.userMessage.trim()) return err.userMessage.trim();
      if (err.code) return trError(err.code);
    }
    const msg = err instanceof Error ? err.message : '';
    return msg ? trError(msg) : tr(fallbackKey);
  }

  build() {
    Column({ space: Tokens.spaceM }) {
      if (this.loadError) {
        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
        }) {
          Text(this.loadError)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.danger)
            .flexGrow(1)
            .flexShrink(1)
          Button(tr('retry'), { type: ButtonType.Normal })
            .buttonStyle(ButtonStyleMode.TEXTUAL)
            .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontColor(Colors.link)
            .enabled(!this.loading)
            .onClick(() => {
              Haptics.tap();
              void this.loadAll();
            })
            .id('notifications.prefs.retry')
        }
        .width('100%')
        .padding(Tokens.spaceM)
        .backgroundColor(Colors.dangerWash)
        .borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.danger, radius: PhoneStyle.cardRadius })
      }

      if (!this.model.profile.id || (!this.model.connected && !this.model.demo)) {
        Text(tr('notif_prefs_offline_note'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })
      }

      if (this.loading && !this.prefs && !this.lnModeLoaded) {
        Row() {
          LoadingProgress().width(28).height(28).color(Colors.link)
        }
        .width('100%')
        .padding(Tokens.spaceL)
        .justifyContent(FlexAlign.Center)
      }

      // Low-Distraction Mode (Hub-wide)
      if (this.lnModeSupported) {
        Column({ space: Tokens.spaceXs }) {
          Row({ space: Tokens.spaceM }) {
            Column({ space: Tokens.spaceXxs }) {
              Text(tr('push_ln_mode_title'))
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
              Text(tr('push_ln_mode_subtitle'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)

            Toggle({ type: ToggleType.Switch, isOn: this.lnModeEnabled })
              .selectedColor(Colors.action)
              .enabled(!this.lnModeBusy)
              .accessibilityText(tr('push_ln_mode_title'))
              .onChange((val: boolean) => {
                if (!this.lnModeLoaded || val === this.lnModeEnabled) return;
                Haptics.selection();
                void this.saveLnMode(val);
              })
              .id('notifications.prefs.ln_mode')
          }
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlTouch })
          .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceSm, bottom: Tokens.spaceSm })
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))

          Text(tr('notif_prefs_ln_mode_footer'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
            .width('100%')
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      }

      if (this.prefs) {
        // When You're Needed (input)
        Column({ space: Tokens.spaceXs }) {
          PersonaSectionLabel({ text: tr('notif_prefs_section_delivery') })
          Row({ space: Tokens.spaceM }) {
            Column({ space: Tokens.spaceXxs }) {
              Text(tr('notif_prefs_input_title'))
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.ink)
              Text(tr('notif_prefs_input_hint'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)

            Toggle({ type: ToggleType.Switch, isOn: this.prefs.input })
              .selectedColor(Colors.positive)
              .accessibilityText(tr('notif_prefs_input_title'))
              .onChange((val: boolean) => {
                if (!this.prefs || val === this.prefs.input || !this.queue) return;
                Haptics.selection();
                void this.queue.enqueueCoreChange({ input: val });
              })
              .id('notifications.prefs.input')
          }
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlTouch })
          .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceSm, bottom: Tokens.spaceSm })
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))

          Text(tr('notif_prefs_input_footer'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
            .width('100%')
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)

        // When an Agent Finishes (done: off | long | always)
        Column({ space: Tokens.spaceXs }) {
          PersonaSectionLabel({ text: tr('notif_prefs_done_title') })
          Column() {
            ForEach(DONE_OPTIONS, (option: DonePref, idx: number) => {
              Button({ type: ButtonType.Normal }) {
                Row({ space: Tokens.spaceM }) {
                  Text(this.doneOptionLabel(option))
                    .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('cardTitle'))
                    .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                    .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
                    .fontColor(Colors.ink)
                    .layoutWeight(1)
                    .textAlign(TextAlign.Start)
                  if (this.prefs?.done === option) {
                    SymbolGlyph(Symbols.check)
                      .fontSize('17vp')
                      .fontColor([Colors.link])
                  }
                }
                .width('100%')
                .constraintSize({ minHeight: Tokens.controlTouch })
                .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
              }
              .buttonStyle(ButtonStyleMode.TEXTUAL)
              .backgroundColor(Color.Transparent)
              .accessibilitySelected(this.prefs?.done === option)
              .onClick(() => {
                if (!this.prefs || this.prefs.done === option || !this.queue) return;
                Haptics.selection();
                void this.queue.enqueueCoreChange({ done: option });
              })
              .id('notifications.prefs.done.' + option)

              if (idx < DONE_OPTIONS.length - 1) {
                Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.page })
              }
            }, (option: DonePref) => option)
          }
          .width('100%')
          .clip(true)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))

          Text(this.doneFooterText())
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
            .width('100%')
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)

        // Quiet Hours
        Column({ space: Tokens.spaceXs }) {
          PersonaSectionLabel({ text: tr('notif_prefs_quiet_title') })
          Column() {
            Row({ space: Tokens.spaceM }) {
              SymbolGlyph($r('sys.symbol.moon'))
                .fontSize('18vp')
                .fontColor([Colors.indigo])
                .accessibilityLevel('no')
              Column({ space: Tokens.spaceXxs }) {
                Text(tr('notif_prefs_quiet_title'))
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('cardTitle'))
                  .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.ink)
                if (!this.quietConfig().enabled) {
                  Text(tr('notif_prefs_quiet_off_hint'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                    .fontColor(Colors.secondary)
                }
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Toggle({ type: ToggleType.Switch, isOn: this.quietConfig().enabled })
                .selectedColor(Colors.positive)
                .accessibilityText(tr('notif_prefs_quiet_title'))
                .onChange((val: boolean) => {
                  const cur = this.quietConfig();
                  if (val === cur.enabled) return;
                  Haptics.selection();
                  this.saveQuietHours({ enabled: val });
                })
                .id('notifications.prefs.quiet.toggle')
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlTouch })
            .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceSm, bottom: Tokens.spaceSm })

            if (this.quietConfig().enabled) {
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.page })
              Button({ type: ButtonType.Normal }) {
                Row({ space: Tokens.spaceM }) {
                  Text(tr('notif_prefs_quiet_start'))
                    .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('cardTitle'))
                    .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                    .fontColor(Colors.ink)
                    .layoutWeight(1)
                    .textAlign(TextAlign.Start)
                  Text(this.quietConfig().start)
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontFeature(Tokens.tabularNumerals)
                    .fontColor(Colors.link)
                }
                .width('100%')
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
              }
              .buttonStyle(ButtonStyleMode.TEXTUAL)
              .backgroundColor(Color.Transparent)
              .onClick(() => {
                Haptics.tap();
                this.pickQuietClock('start');
              })
              .id('notifications.prefs.quiet.start')

              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.page })
              Button({ type: ButtonType.Normal }) {
                Row({ space: Tokens.spaceM }) {
                  Text(tr('notif_prefs_quiet_end'))
                    .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('cardTitle'))
                    .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                    .fontColor(Colors.ink)
                    .layoutWeight(1)
                    .textAlign(TextAlign.Start)
                  Text(this.quietConfig().end)
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontFeature(Tokens.tabularNumerals)
                    .fontColor(Colors.link)
                }
                .width('100%')
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
              }
              .buttonStyle(ButtonStyleMode.TEXTUAL)
              .backgroundColor(Color.Transparent)
              .onClick(() => {
                Haptics.tap();
                this.pickQuietClock('end');
              })
              .id('notifications.prefs.quiet.end')
            }
          }
          .width('100%')
          .clip(true)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))

          Text(
            quietTimeZoneDiffers(this.quietConfig().tz)
              ? tr('notif_prefs_quiet_footer') + ' ' + tr('notif_prefs_quiet_tz_note').replace('{tz}', this.quietConfig().tz || '')
              : tr('notif_prefs_quiet_footer')
          )
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
            .width('100%')
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)

        // Live Activity & Lock Details + Mute While Desktop
        Column({ space: Tokens.spaceXs }) {
          PersonaSectionLabel({ text: tr('notif_prefs_live_section') })
          Column() {
            Row({ space: Tokens.spaceM }) {
              Column({ space: Tokens.spaceXxs }) {
                Text(tr('notif_prefs_live_activity'))
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('cardTitle'))
                  .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.ink)
                Text(tr('notif_prefs_live_activity_hint'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.secondary)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Toggle({ type: ToggleType.Switch, isOn: this.prefs.live_activity })
                .selectedColor(Colors.positive)
                .accessibilityText(tr('notif_prefs_live_activity'))
                .onChange((val: boolean) => {
                  if (!this.prefs || val === this.prefs.live_activity || !this.queue) return;
                  Haptics.selection();
                  void this.queue.enqueueCoreChange({ live_activity: val });
                })
                .id('notifications.prefs.live_activity')
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlTouch })
            .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceSm, bottom: Tokens.spaceSm })

            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.page })

            Row({ space: Tokens.spaceM }) {
              Column({ space: Tokens.spaceXxs }) {
                Text(tr('notif_prefs_lock_details'))
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('cardTitle'))
                  .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(this.prefs.live_activity ? Colors.ink : Colors.secondary)
                Text(tr('notif_prefs_lock_details_hint'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.secondary)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Toggle({ type: ToggleType.Switch, isOn: this.prefs.lock_details })
                .selectedColor(Colors.positive)
                .enabled(this.prefs.live_activity)
                .accessibilityText(tr('notif_prefs_lock_details'))
                .onChange((val: boolean) => {
                  if (!this.prefs || val === this.prefs.lock_details || !this.queue) return;
                  Haptics.selection();
                  void this.queue.enqueueCoreChange({ lock_details: val });
                })
                .id('notifications.prefs.lock_details')
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlTouch })
            .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceSm, bottom: Tokens.spaceSm })

            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.page })

            Row({ space: Tokens.spaceM }) {
              Column({ space: Tokens.spaceXxs }) {
                Text(tr('notif_prefs_mute_desktop_title'))
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('cardTitle'))
                  .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.ink)
                Text(tr('notif_prefs_mute_desktop_hint'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.secondary)
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Toggle({ type: ToggleType.Switch, isOn: this.prefs.mute_while_desktop })
                .selectedColor(Colors.positive)
                .accessibilityText(tr('notif_prefs_mute_desktop_title'))
                .onChange((val: boolean) => {
                  if (!this.prefs || val === this.prefs.mute_while_desktop || !this.queue) return;
                  Haptics.selection();
                  void this.queue.enqueueMuteWhileDesktop(val);
                })
                .id('notifications.prefs.mute_desktop')
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlTouch })
            .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceSm, bottom: Tokens.spaceSm })
          }
          .width('100%')
          .clip(true)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)

        // Muted Managers (Assistant Notifications per manager)
        if (this.prefs.muted_managers !== undefined && this.rosterManagers().length > 0) {
          Column({ space: Tokens.spaceXs }) {
            PersonaSectionLabel({ text: tr('notif_prefs_muted_managers_title') })
            Column() {
              ForEach(this.rosterManagers(), (mgr: ResourceRow, idx: number) => {
                Column() {
                  Row({ space: Tokens.spaceM }) {
                    Text(mgr.title || mgr.id)
                      .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('cardTitle'))
                      .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                      .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
                      .fontColor(Colors.ink)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .layoutWeight(1)

                    Toggle({ type: ToggleType.Switch, isOn: !this.isManagerMuted(mgr.id) })
                      .selectedColor(Colors.positive)
                      .accessibilityText(mgr.title || mgr.id)
                      .onChange((allow: boolean) => {
                        if (!this.prefs || allow === !this.isManagerMuted(mgr.id)) return;
                        Haptics.selection();
                        this.toggleManagerNotifications(mgr.id, allow);
                      })
                      .id('notifications.prefs.manager.' + mgr.id)
                  }
                  .width('100%')
                  .constraintSize({ minHeight: Tokens.controlTouch })
                  .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceSm, bottom: Tokens.spaceSm })

                  if (idx < this.rosterManagers().length - 1) {
                    Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.page })
                  }
                }
              }, (mgr: ResourceRow, idx: number) =>
                mgr.id + ':' + mgr.title + ':' + (idx < this.rosterManagers().length - 1 ? '1' : '0')
              )
            }
            .width('100%')
            .clip(true)
            .backgroundColor(Colors.surface)
            .borderRadius(PhoneStyle.cardRadius)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })
            .shadow(PhoneStyle.cardElevation(this.env.dark))

            Text(tr('notif_prefs_muted_managers_hint'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary)
              .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
              .width('100%')
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
      }

      // Extension Alert Categories (#13402)
      if (this.model.features.includes(EXTENSION_NOTIFY_CATEGORIES_FEATURE) && this.extCategories.length > 0) {
        Column({ space: Tokens.spaceXs }) {
          PersonaSectionLabel({ text: tr('extension_alerts_title') })
          Column() {
            ForEach(this.extCategories, (cat: ExtensionNotificationCategory, idx: number) => {
              Column() {
                if (idx > 0) {
                  Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.page })
                }
                Row({ space: Tokens.spaceM }) {
                  Column({ space: Tokens.spaceXxs }) {
                    Text(cat.title)
                      .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('cardTitle'))
                      .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                      .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
                      .fontColor(Colors.ink)
                      .maxLines(2)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                    Text(extensionCategorySubtitle(cat, this.isExtCategorySaving(cat), this.isExtReadOnlySession(), tr))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                      .fontColor(Colors.secondary)
                      .maxLines(2)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)

                  Toggle({ type: ToggleType.Switch, isOn: cat.enabled })
                    .selectedColor(Colors.positive)
                    .enabled(cat.canDisable && !this.isExtReadOnlySession() && !this.isExtCategorySaving(cat))
                    .accessibilityText(cat.title)
                    .onChange((val: boolean) => {
                      if (val === cat.enabled) return;
                      Haptics.selection();
                      void this.toggleExtensionCategory(cat, val);
                    })
                    .id('notifications.prefs.ext.' + cat.extension + '.' + cat.id)
                }
                .width('100%')
                .constraintSize({ minHeight: Tokens.controlTouch })
                .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceSm, bottom: Tokens.spaceSm })
              }
            }, (cat: ExtensionNotificationCategory) => cat.extension + ':' + cat.id)
          }
          .width('100%')
          .clip(true)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))

          Text(tr('extension_alerts_footer'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
            .width('100%')
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
        .id('notifications.prefs.extension_alerts')
      }
    }
    .width('100%')
  }
}
