import { pasteboard } from '@kit.BasicServicesKit';
import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaStatusPill } from '../design/NormalizedPrimitives';
import type { PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr, trError } from '../design/Strings';
import {
  desktopEntryKind,
  machineDesktopPath,
  parseMachineDesktop
} from '../core/MachineDesktop';
import type { MachineDesktopInfo } from '../core/MachineDesktop';
import {
  buildEngineSaveBody,
  buildGrantGuideSteps,
  busiestCorePercent,
  classifyDoctorUnavailable,
  currentMachineEngine,
  deriveNodeHealthFeatures,
  fixableDoctorChecks,
  infoDoctorChecks,
  isMachineEngineSet,
  machineBotmuxPath,
  machineClipboardPath,
  machineClipboardSettingsPath,
  machineComputerActionPath,
  machineComputerAppRemovePath,
  machineComputerAppsPath,
  machineComputerPath,
  machineDoctorFixPath,
  machineDoctorPath,
  machineEnginePath,
  missingComputerPermissions,
  NO_ENGINE_ID,
  parseComputerApps,
  parseDoctorReport,
  parseMachineClipboardContent,
  parseMachineClipboardState,
  parseMachineComputer,
  parseMachineEngineOptions,
  summarizeNodeHealth
} from '../core/MachineOps';
import type {
  ComputerApprovedApp,
  DoctorCheckItem,
  DoctorReportData,
  DoctorUnavailableKind,
  GrantGuideStep,
  MachineClipboardState,
  MachineComputerInfo,
  MachineEngineOption,
  NodeHealthFeature
} from '../core/MachineOps';
import { ClientModel } from '../models/ClientModel';
import {
  MachineAlert,
  formatMachineAlertLabel,
  machineBytes,
  opensLimitSheetKind
} from '../models/MachineDashboard';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { HttpFailure } from '../platform/HubTransport';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { ScreenBiometricAuth } from '../platform/ScreenBiometricAuth';
import { ScreenCredentialStore } from '../platform/ScreenCredentialStore';

function machineOwner(model: ClientModel, row: ResourceRow): ClientModel | undefined {
  return model.directoryOwnerFor(row) || (model.connected || model.demo ? model : undefined);
}

export function machineAlertDisplayLabel(alert: MachineAlert): string {
  if (alert.kind === 'processes' || alert.kind === 'open_files' || (alert.kind === 'disk' && alert.problem)) {
    return formatMachineAlertLabel(
      {
        key: alert.key,
        severity: alert.severity,
        kind: alert.kind,
        problem: alert.problem
      },
      {
        processesTitle: tr('machine_problem_processes'),
        openFilesTitle: tr('machine_problem_open_files'),
        cpuTitle: tr('machine_high_cpu'),
        memoryTitle: tr('machine_low_memory'),
        diskTitle: tr('machine_full_disk'),
        loadTitle: tr('machine_high_load'),
        ofLimitTemplate: tr('machine_of_limit'),
        alertWithValueTemplate: tr('machine_alert_with_value'),
        diskFreeTemplate: tr('machine_alert_disk_free'),
        formatBytes: machineBytes
      }
    );
  }
  return tr(alert.key);
}

/** Tappable alert/problem chips: processes & open_files open MachineLimitSheet; disk opens Storage Usage Map. */
@ComponentV2
export struct MachineAlertChips {
  @Require @Param alerts: MachineAlert[];
  @Param compact: boolean = false;
  @Param machineId: string = '';
  @Param hasStorageMap: boolean = true;
  @Event onSelectLimit: (alert: MachineAlert) => void = (_alert: MachineAlert): void => {};
  @Event onSelectDisk: () => void = (): void => {};

  private alertId(alert: MachineAlert): string {
    const suffix = this.machineId ? '.' + this.machineId : '';
    return 'machine.alert.' + alert.kind + suffix;
  }

  private isLimitAlert(alert: MachineAlert): boolean {
    return opensLimitSheetKind(alert.kind) && !!alert.problem;
  }

  private isDiskTapAlert(alert: MachineAlert): boolean {
    return alert.kind === 'disk' && this.hasStorageMap;
  }

  @Builder chipContent(alert: MachineAlert, interactive: boolean) {
    Row({ space: Tokens.spaceXs }) {
      SymbolGlyph(
        alert.severity === 2
          ? $r('sys.symbol.exclamationmark_circle_fill')
          : $r('sys.symbol.exclamationmark_triangle_fill')
      )
        .fontSize('12vp')
        .fontColor([alert.severity === 2 ? Colors.danger : Colors.working])
      Text(machineAlertDisplayLabel(alert))
        .fontSize(Tokens.typeSize('label', this.compact))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .fontFeature(Tokens.tabularNumerals)
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.ink)
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .flexShrink(1)
      if (interactive) {
        SymbolGlyph(Symbols.expand)
          .fontSize('10vp')
          .fontColor([Colors.tertiary])
      }
    }
    .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
    .borderRadius(Tokens.radiusCapsule)
    .backgroundColor(alert.severity === 2 ? Colors.dangerWash : Colors.workingWash)
  }

  build() {
    if (this.alerts.length > 0) {
      Flex({
        wrap: FlexWrap.Wrap,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(6), cross: LengthMetrics.vp(3) }
      }) {
        ForEach(this.alerts, (alert: MachineAlert) => {
          if (this.isLimitAlert(alert)) {
            Button({ type: ButtonType.Normal }) {
              this.chipContent(alert, true)
            }
            .padding(0)
            .backgroundColor(Color.Transparent)
            .borderRadius(Tokens.radiusCapsule)
            .responseRegion(ButtonStyles.barTouchRegion(24))
            .accessibilityText(machineAlertDisplayLabel(alert) + ' · ' + tr('machine_limit_open'))
            .id(this.alertId(alert))
            .onClick(() => {
              Haptics.tap();
              this.onSelectLimit(alert);
            })
          } else if (this.isDiskTapAlert(alert)) {
            Button({ type: ButtonType.Normal }) {
              this.chipContent(alert, true)
            }
            .padding(0)
            .backgroundColor(Color.Transparent)
            .borderRadius(Tokens.radiusCapsule)
            .responseRegion(ButtonStyles.barTouchRegion(24))
            .accessibilityText(machineAlertDisplayLabel(alert) + ' · ' + tr('machine_problem_open_storage'))
            .id(this.alertId(alert))
            .onClick(() => {
              Haptics.tap();
              this.onSelectDisk();
            })
          } else {
            this.chipContent(alert, false)
          }
        }, (alert: MachineAlert) =>
          alert.kind + ':' + alert.key + ':' + String(alert.severity) + ':' +
          (alert.problem ? String(alert.problem.used) + '/' + String(alert.problem.limit) : '')
        )
      }.width('100%')
    }
  }
}

/** Per-core CPU utilization bars (`latest.cores`) for multi-core computers. */
@ComponentV2
export struct MachineCoreBarsCard {
  @Require @Param cores: number[];
  @Param elevated: boolean = true;
  @Local private env: NativeEnvironment = nativeEnvironment;

  private barColor(percent: number): ResourceColor {
    if (percent >= 90) return Colors.danger;
    if (percent >= 75) return Colors.working;
    return Colors.chartBlue;
  }

  build() {
    if (this.cores.length > 1) {
      Column({ space: Tokens.spaceS }) {
        Row({ space: Tokens.spaceS }) {
          Text(tr('machine_cpu_cores_title'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .layoutWeight(1)
          Text(tr('machine_cores_busiest').replace('{value}', String(Math.round(busiestCorePercent(this.cores))) + '%'))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.secondary)
        }.width('100%')

        Row({ space: this.cores.length > 24 ? 1 : 2 }) {
          ForEach(this.cores, (pct: number, idx: number) => {
            Column() {
              Blank().layoutWeight(1)
              Column()
                .width('100%')
                .height(Math.max(3, Math.round((Math.min(100, Math.max(0, pct)) / 100) * 34)))
                .borderRadius(2)
                .backgroundColor(this.barColor(pct))
            }
            .layoutWeight(1)
            .height(36)
            .backgroundColor(Colors.control)
            .borderRadius(2)
            .clip(true)
            .id('machines.core.' + String(idx))
          }, (pct: number, idx: number) => String(idx) + ':' + String(Math.round(pct)))
        }
        .width('100%')
        .height(36)
      }
      .width('100%')
      .padding(12)
      .backgroundColor(Colors.card(this.elevated))
      .borderRadius(PhoneStyle.cardRadius)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.cardBorder(this.env.dark),
        radius: PhoneStyle.cardRadius
      })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
      .accessibilityGroup(true)
      .accessibilityText(tr('machine_cpu_cores_title') + ' ' + String(this.cores.length) + ' · ' +
        tr('machine_cores_busiest').replace('{value}', String(Math.round(busiestCorePercent(this.cores))) + '%'))
      .id('machines.core_bars')
    }
  }
}

/** Linux Desktop VNC section (`GET /api/v1/machines/{mid}/desktop`, `#18147`). */
@ComponentV2
export struct MachineDesktopSection {
  @Require @Param model: ClientModel;
  @Require @Param row: ResourceRow;
  @Param online: boolean = false;
  @Event onOpenVnc: (row: ResourceRow) => void = (_row: ResourceRow): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private fresh: MachineDesktopInfo | undefined = undefined;
  @Local private loading: boolean = false;
  private mounted: boolean = false;
  private rev: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
    void this.refresh();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.rev++;
  }

  @Monitor('row', 'online')
  onTargetChanged(): void {
    void this.refresh();
  }

  private shown(): MachineDesktopInfo {
    return this.fresh || parseMachineDesktop(this.row.data()['desktop']);
  }

  private entry(): string {
    return desktopEntryKind(this.shown(), this.online, true);
  }

  private async refresh(): Promise<void> {
    if (!this.online) return;
    const owner = machineOwner(this.model, this.row);
    if (!owner) return;
    const rev = ++this.rev;
    this.loading = true;
    try {
      const raw = typeof owner.prefetchComputerStatus === 'function'
        ? await owner.prefetchComputerStatus(this.row, true)
        : await owner.repo().call(machineDesktopPath(this.row.id));
      if (!raw || !this.mounted || rev !== this.rev) return;
      this.fresh = parseMachineDesktop(raw);
    } catch (_) {
      // 404 means screen-share module off or non-Linux; keep roster desktop info.
    } finally {
      if (this.mounted && rev === this.rev) this.loading = false;
    }
  }

  build() {
    Column() {
      if (this.entry() !== 'hidden') {
        Column({ space: Tokens.spaceS }) {
          Row({ space: Tokens.spaceS }) {
            Text(tr('machine_desktop_title'))
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(FontWeight.Bold)
              .fontColor(Colors.ink)
              .layoutWeight(1)
            if (this.shown().vnc) {
              Text('VNC :' + String(this.shown().vncPort))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(Colors.positive)
                .padding({ left: 8, right: 8, top: 2, bottom: 2 })
                .backgroundColor(Colors.unreadWash)
                .borderRadius(Tokens.radiusCapsule)
            }
            if (this.loading) LoadingProgress().width(16).height(16).color(Colors.link)
          }.width('100%')

          if (this.entry() === 'vnc') {
            Text(tr('machine_desktop_vnc_ready').replace('{port}', String(this.shown().vncPort)))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .width('100%')
            if (this.shown().version) {
              Text(this.shown().version)
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontFamily('monospace')
                .fontColor(Colors.tertiary)
            }
            Button(tr('machine_desktop_open_vnc'), { type: ButtonType.Capsule })
              .attributeModifier(ButtonStyles.primary)
              .constraintSize({ minHeight: Tokens.touch })
              .id('machines.desktop.vnc')
              .onClick((): void => { Haptics.tap(); this.onOpenVnc(this.row); })
          } else if (this.entry() === 'unsupported') {
            Text(tr('machine_desktop_vnc_unsupported'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.working)
              .width('100%')
              .id('machines.desktop.unsupported')
          } else {
            Text(tr('machine_desktop_no_server'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .width('100%')
              .id('machines.desktop.no_server')
          }
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
        .padding(14)
        .backgroundColor(Colors.card(true))
        .borderRadius(PhoneStyle.cardRadius)
        .border({
          width: PhoneStyle.surfaceEdgeWidth(0.5),
          color: PhoneStyle.cardBorder(this.env.dark),
          radius: PhoneStyle.cardRadius
        })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
        .id('machines.desktop.section')
      }
    }.width('100%')
  }
}

/** Mac Control Computer section (`GET/PUT /api/v1/machines/{mid}/computer`, Cua/LCU, Lock, One-Tap Unlock, Apps). */
@ComponentV2
export struct MachineComputerControlSection {
  @Require @Param model: ClientModel;
  @Require @Param row: ResourceRow;
  @Param online: boolean = false;
  @Event onOpenScreen: (row: ResourceRow, autoUnlock: boolean) => void = (_row: ResourceRow, _autoUnlock: boolean): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private info: MachineComputerInfo | undefined = undefined;
  @Local private apps: ComputerApprovedApp[] = [];
  @Local private appsManager: string = '';
  @Local private loading: boolean = false;
  @Local private saving: boolean = false;
  @Local private busyAction: string = '';
  @Local private unavailable: boolean = false;
  @Local private toggleRevision: number = 0;
  @Local private hasSavedCredential: boolean = false;

  private mounted: boolean = false;
  private rev: number = 0;
  private pollTimer: number = -1;

  aboutToAppear(): void {
    this.mounted = true;
    const initial = Wire.object(this.row.data(), 'computer');
    if (Object.keys(initial).length > 0) {
      this.info = parseMachineComputer(initial);
    }
    void this.refresh();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.rev++;
    this.clearPoll();
  }

  @Monitor('row', 'online')
  onTargetChanged(): void {
    void this.refresh();
  }

  private clearPoll(): void {
    if (this.pollTimer !== -1) {
      clearTimeout(this.pollTimer);
      this.pollTimer = -1;
    }
  }

  private toast(message: string): void {
    try { this.getUIContext().getPromptAction().showToast({ message }); } catch (_) { /* ignore */ }
  }

  private async checkSavedCredential(owner: ClientModel, rev: number): Promise<void> {
    if (!owner.profile.id || !owner.profile.hubId || owner.demo) {
      this.hasSavedCredential = false;
      return;
    }
    try {
      const data = this.row.data();
      const uid = Wire.text(data, 'machine_uid');
      const manager = this.row.manager || owner.profile.manager;
      const store = new ScreenCredentialStore(
        owner.profile.id,
        owner.profile.hubId,
        owner.profile.pin || owner.profile.baseUrl,
        manager,
        this.row.id,
        uid
      );
      const saved = await store.load();
      const found = !!saved && !!saved.password;
      if (saved) {
        saved.account = '';
        saved.password = '';
      }
      if (this.mounted && rev === this.rev) {
        this.hasSavedCredential = found;
      }
    } catch (_) {
      if (this.mounted && rev === this.rev) this.hasSavedCredential = false;
    }
  }

  private async refresh(): Promise<void> {
    this.clearPoll();
    if (!this.online) return;
    const owner = machineOwner(this.model, this.row);
    if (!owner) return;
    const rev = ++this.rev;
    this.loading = true;
    void this.checkSavedCredential(owner, rev);
    try {
      const raw = typeof owner.prefetchComputerStatus === 'function'
        ? await owner.prefetchComputerStatus(this.row, true)
        : await owner.repo().call(machineComputerPath(this.row.id));
      if (!raw || !this.mounted || rev !== this.rev) return;
      const parsed = parseMachineComputer(raw);
      this.info = parsed;
      this.unavailable = false;
      if (parsed.enabled) {
        try {
          const appsRaw = await owner.repo().call(machineComputerAppsPath(this.row.id));
          if (this.mounted && rev === this.rev) {
            const parsedApps = parseComputerApps(appsRaw);
            this.apps = parsedApps.apps;
            this.appsManager = parsedApps.manager;
          }
        } catch (_) { /* optional */ }
      }
      if (parsed.job?.running) {
        this.pollTimer = setTimeout((): void => {
          if (this.mounted && rev === this.rev) void this.refresh();
        }, 2500);
      }
    } catch (err) {
      if (this.mounted && rev === this.rev && err instanceof HttpFailure && err.status === 404) {
        this.unavailable = true;
      }
    } finally {
      if (this.mounted && rev === this.rev) this.loading = false;
    }
  }

  private async putFlag(field: 'enabled' | 'no_auto_lock' | 'screen_x264', value: boolean): Promise<void> {
    const owner = machineOwner(this.model, this.row);
    if (!owner || this.saving) return;
    this.saving = true;
    try {
      const payload = Wire.payload([field], [value]);
      const raw = await owner.repo().call(machineComputerPath(this.row.id), 'PUT', payload);
      if (typeof owner.updateComputerStatusCache === 'function') owner.updateComputerStatusCache(this.row, raw);
      if (!this.mounted) return;
      this.info = parseMachineComputer(raw);
      Haptics.selection();
    } catch (err) {
      if (this.mounted) this.toggleRevision++;
      this.toast(trError((err as Error).message || 'failed'));
    } finally {
      if (this.mounted) this.saving = false;
    }
  }

  private confirmFlagOn(field: 'no_auto_lock' | 'screen_x264', titleKey: string, bodyKey: string): void {
    this.getUIContext().showAlertDialog({
      title: tr(titleKey),
      message: tr(bodyKey),
      primaryButton: { value: tr('cancel'), action: (): void => { this.toggleRevision++; } },
      secondaryButton: { value: tr('computer_turn_on'), action: (): void => { void this.putFlag(field, true); } },
      cancel: (): void => { this.toggleRevision++; }
    });
  }

  private async runAction(action: 'install' | 'grant' | 'cancel' | 'lock'): Promise<void> {
    const owner = machineOwner(this.model, this.row);
    if (!owner || this.busyAction) return;
    this.busyAction = action;
    try {
      const raw = await owner.repo().call(machineComputerActionPath(this.row.id, action), 'POST', {});
      if (typeof owner.updateComputerStatusCache === 'function') owner.updateComputerStatusCache(this.row, raw);
      if (!this.mounted) return;
      const parsed = parseMachineComputer(raw);
      this.info = parsed;
      Haptics.tap();
      if (parsed.job?.running) {
        this.clearPoll();
        this.pollTimer = setTimeout((): void => { if (this.mounted) void this.refresh(); }, 2000);
      }
    } catch (err) {
      this.toast(trError((err as Error).message || 'failed'));
    } finally {
      if (this.mounted) this.busyAction = '';
    }
  }

  private async removeApprovedApp(app: ComputerApprovedApp): Promise<void> {
    const owner = machineOwner(this.model, this.row);
    if (!owner) return;
    try {
      const raw = await owner.repo().call(
        machineComputerAppRemovePath(this.row.id, app.bundle_id, this.appsManager),
        'DELETE',
        {},
        '',
        undefined,
        false,
        undefined,
        true
      );
      if (!this.mounted) return;
      const parsed = parseComputerApps(raw);
      this.apps = parsed.apps;
      if (parsed.manager) this.appsManager = parsed.manager;
      Haptics.tap();
    } catch (err) {
      this.toast(trError((err as Error).message || 'failed'));
    }
  }

  private async triggerOneTapUnlock(): Promise<void> {
    Haptics.tap();
    const name = this.row.title || this.row.id;
    const auth = await ScreenBiometricAuth.authenticate(tr('screen_unlock_auth_title').replace('{name}', name));
    if (!auth.authenticated) {
      if (auth.reason !== 'canceled') this.toast(tr('screen_unlock_auth_failed'));
      return;
    }
    this.onOpenScreen(this.row, true);
  }

  build() {
    if (!this.unavailable && this.info) {
      Column({ space: Tokens.spaceS }) {
        Row({ space: Tokens.spaceS }) {
          Text(tr('machine_computer_title'))
            .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.ink)
            .layoutWeight(1)
          Text(this.info.backend === 'lcu' ? 'LCU' : 'Cua Driver')
            .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('badge'))
            .maxFontScale(Tokens.typeMaxScale('badge'))
            .fontWeight(FontWeight.Medium)
            .fontColor(this.info.backend === 'lcu' ? Colors.ai : Colors.link)
            .padding({ left: 8, right: 8, top: 2, bottom: 2 })
            .backgroundColor(this.info.backend === 'lcu' ? Colors.aiWash : Colors.needsWash)
            .borderRadius(Tokens.radiusCapsule)
            .id('machines.computer.backend')
        }.width('100%')

        Row({ space: Tokens.spaceS }) {
          Column({ space: 2 }) {
            Text(tr('machine_computer_enable'))
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
            Text(tr(this.info.backend === 'lcu' ? 'machine_computer_lcu_desc' : 'machine_computer_cua_desc'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
          }.layoutWeight(1).alignItems(HorizontalAlign.Start)
          ForEach([this.toggleRevision], (_rev: number) => {
            Toggle({ type: ToggleType.Switch, isOn: this.info!.enabled })
              .enabled(!this.saving && this.online)
              .accessibilityText(tr('machine_computer_enable'))
              .id('machines.computer.enabled')
              .onChange((checked: boolean): void => {
                if (this.info && checked !== this.info.enabled) {
                  void this.putFlag('enabled', checked);
                }
              })
          }, (rev: number) => 'computer-enabled:' + String(rev) + ':' + String(this.info!.enabled))
        }.width('100%').constraintSize({ minHeight: Tokens.touch })

        if (this.info.enabled) {
          Divider().strokeWidth(Tokens.divider).color(Colors.divider)

          if (this.info.job?.running) {
            Row({ space: Tokens.spaceS }) {
              LoadingProgress().width(18).height(18).color(Colors.link)
              Text(this.info.job.step || tr('machine_computer_installing'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
              if (this.info.job.kind === 'install') {
                Button(tr('cancel'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.touch })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.danger).backgroundColor(Colors.dangerWash)
                  .enabled(!this.busyAction)
                  .id('machines.computer.cancel')
                  .onClick((): void => { void this.runAction('cancel'); })
              }
            }.width('100%')
          } else if (!this.info.installed) {
            Column({ space: Tokens.spaceS }) {
              Text(this.info.job?.state === 'failed' && this.info.job.error
                ? this.info.job.error
                : tr(this.info.backend === 'lcu' ? 'machine_computer_lcu_missing' : 'machine_computer_cua_missing'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.working)
                .width('100%')
              Button(tr(this.info.backend === 'lcu' ? 'machine_computer_install_lcu' : 'machine_computer_install_cua'), { type: ButtonType.Capsule })
                .attributeModifier(ButtonStyles.primary)
                .constraintSize({ minHeight: Tokens.touch })
                .enabled(!this.busyAction && this.online)
                .id('machines.computer.install')
                .onClick((): void => { void this.runAction('install'); })
            }.width('100%').alignItems(HorizontalAlign.Start)
          } else if (this.info.desktop === 'locked') {
            Column({ space: Tokens.spaceS }) {
              Text(tr('machine_computer_locked_note'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.working)
                .width('100%')
              Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
                if (this.info.screen_sharing) {
                  if (this.hasSavedCredential) {
                    Button(tr('screen_one_tap_unlock'), { type: ButtonType.Capsule })
                      .attributeModifier(ButtonStyles.primary)
                      .constraintSize({ minHeight: Tokens.touch })
                      .id('machines.computer.unlock')
                      .onClick((): void => { void this.triggerOneTapUnlock(); })
                  }
                  Button(tr('computer_screen_open'), { type: ButtonType.Capsule })
                    .attributeModifier(this.hasSavedCredential ? ButtonStyles.secondary : ButtonStyles.primary)
                    .constraintSize({ minHeight: Tokens.touch })
                    .id('machines.computer.open_screen')
                    .onClick((): void => { Haptics.tap(); this.onOpenScreen(this.row, false); })
                }
              }.width('100%')
            }.width('100%').alignItems(HorizontalAlign.Start)
          } else if (this.info.daemon && missingComputerPermissions(this.info).length > 0) {
            Column({ space: Tokens.spaceXs }) {
              Text(tr('machine_computer_grant_header'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.working)
              ForEach(buildGrantGuideSteps(this.info), (step: GrantGuideStep) => {
                Row({ space: Tokens.spaceXs }) {
                  SymbolGlyph(step.done ? Symbols.check : $r('sys.symbol.exclamationmark_circle'))
                    .fontSize('14vp')
                    .fontColor([step.done ? Colors.positive : Colors.working])
                  Text(tr(step.labelKey))
                    .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(step.done ? Colors.secondary : Colors.ink)
                    .layoutWeight(1)
                }.width('100%')
              }, (step: GrantGuideStep) => step.id + ':' + String(step.done))
              Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
                Button(tr('machine_computer_grant_action'), { type: ButtonType.Capsule })
                  .attributeModifier(ButtonStyles.primary)
                  .constraintSize({ minHeight: Tokens.touch })
                  .enabled(!this.busyAction && this.online)
                  .id('machines.computer.grant')
                  .onClick((): void => { void this.runAction('grant'); })
                Button(tr('doctor_check_again'), { type: ButtonType.Capsule })
                  .attributeModifier(ButtonStyles.secondary)
                  .constraintSize({ minHeight: Tokens.touch })
                  .enabled(!this.loading)
                  .id('machines.computer.recheck')
                  .onClick((): void => { void this.refresh(); })
              }.width('100%')
            }.width('100%').alignItems(HorizontalAlign.Start)
          } else if (this.info.ready) {
            Row({ space: Tokens.spaceXs }) {
              SymbolGlyph(Symbols.check).fontSize('15vp').fontColor([Colors.positive])
              Text(tr('machine_computer_ready') + (this.info.version ? ' · ' + this.info.version : ''))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
              Button(tr('screen_lock_action'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.touch })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.ink).backgroundColor(Colors.control)
                .enabled(!this.busyAction && this.online)
                .id('machines.computer.lock')
                .onClick((): void => { void this.runAction('lock'); })
            }.width('100%')

            Row({ space: Tokens.spaceS }) {
              Column({ space: 2 }) {
                Text(tr('machine_computer_no_auto_lock'))
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.ink)
                Text(tr('machine_computer_no_auto_lock_desc'))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondary)
              }.layoutWeight(1).alignItems(HorizontalAlign.Start)
              ForEach([this.toggleRevision], (_rev: number) => {
                Toggle({ type: ToggleType.Switch, isOn: this.info!.no_auto_lock })
                  .enabled(!this.saving && this.online)
                  .accessibilityText(tr('machine_computer_no_auto_lock'))
                  .id('machines.computer.no_auto_lock')
                  .onChange((checked: boolean): void => {
                    if (!this.info || checked === this.info.no_auto_lock) return;
                    if (checked) {
                      this.confirmFlagOn('no_auto_lock', 'machine_computer_no_auto_lock', 'machine_computer_no_auto_lock_warn');
                    } else {
                      void this.putFlag('no_auto_lock', false);
                    }
                  })
              }, (rev: number) => 'computer-nolock:' + String(rev) + ':' + String(this.info!.no_auto_lock))
            }.width('100%').constraintSize({ minHeight: Tokens.touch })

            if (this.info.x264_ffmpeg || this.info.screen_x264) {
              Row({ space: Tokens.spaceS }) {
                Column({ space: 2 }) {
                  Text(tr('machine_computer_x264'))
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontColor(Colors.ink)
                  Text(this.info.x264_ffmpeg
                    ? tr('machine_computer_x264_desc').replace('{ffmpeg}', this.info.x264_ffmpeg)
                    : tr('machine_computer_x264_none'))
                    .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.secondary)
                }.layoutWeight(1).alignItems(HorizontalAlign.Start)
                ForEach([this.toggleRevision], (_rev: number) => {
                  Toggle({ type: ToggleType.Switch, isOn: this.info!.screen_x264 })
                    .enabled(!this.saving && this.online)
                    .accessibilityText(tr('machine_computer_x264'))
                    .id('machines.computer.x264')
                    .onChange((checked: boolean): void => {
                      if (!this.info || checked === this.info.screen_x264) return;
                      if (checked) {
                        this.confirmFlagOn('screen_x264', 'machine_computer_x264', 'machine_computer_x264_warn');
                      } else {
                        void this.putFlag('screen_x264', false);
                      }
                    })
                }, (rev: number) => 'computer-x264:' + String(rev) + ':' + String(this.info!.screen_x264))
              }.width('100%').constraintSize({ minHeight: Tokens.touch })
            }

            if (this.apps.length > 0) {
              Column({ space: Tokens.spaceXs }) {
                Text(tr('machine_computer_allowed_apps'))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondary)
                ForEach(this.apps, (app: ComputerApprovedApp) => {
                  Row({ space: Tokens.spaceS }) {
                    Text(app.name)
                      .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('secondary'))
                      .maxFontScale(Tokens.typeMaxScale('secondary'))
                      .fontColor(Colors.ink)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .layoutWeight(1)
                    Button(tr('remove'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
                      .constraintSize({ minHeight: Tokens.touch })
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.danger)
                      .id('machines.computer.app.remove.' + app.bundle_id)
                      .onClick((): void => { void this.removeApprovedApp(app); })
                  }.width('100%')
                }, (app: ComputerApprovedApp) => app.bundle_id + ':' + app.name)
              }.width('100%').alignItems(HorizontalAlign.Start)
            }
          } else if (this.info.note) {
            Text(this.info.note)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
          }
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .padding(14)
      .backgroundColor(Colors.card(true))
      .borderRadius(PhoneStyle.cardRadius)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.cardBorder(this.env.dark),
        radius: PhoneStyle.cardRadius
      })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
      .id('machines.computer.section')
    }
  }
}

/** Per-machine Clipboard Share section (`GET/PUT .../clipboard/settings` & `GET/PUT .../clipboard`). */
@ComponentV2
export struct MachineClipboardSection {
  @Require @Param model: ClientModel;
  @Require @Param row: ResourceRow;
  @Param online: boolean = false;

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private state: MachineClipboardState = { supported: false, enabled: false, reason: '', reason_code: '', usable: false };
  @Local private fetchedPreview: string = '';
  @Local private saving: boolean = false;
  @Local private busy: string = '';
  @Local private loaded: boolean = false;
  @Local private toggleRevision: number = 0;

  private mounted: boolean = false;
  private rev: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
    const listed = this.row.data()['clipboard'];
    if (listed) {
      this.state = parseMachineClipboardState(listed);
      this.loaded = true;
    }
    void this.refresh();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.rev++;
  }

  @Monitor('row', 'online')
  onTargetChanged(): void {
    void this.refresh();
  }

  private toast(message: string): void {
    try { this.getUIContext().getPromptAction().showToast({ message }); } catch (_) { /* ignore */ }
  }

  private async refresh(): Promise<void> {
    const owner = machineOwner(this.model, this.row);
    if (!owner) return;
    const rev = ++this.rev;
    try {
      const raw = await owner.repo().call(machineClipboardSettingsPath(this.row.id));
      if (!this.mounted || rev !== this.rev) return;
      this.state = parseMachineClipboardState(raw);
      this.loaded = true;
    } catch (_) { /* Keep listed state if hub does not expose clipboard settings. */ }
  }

  private async setEnabled(on: boolean): Promise<void> {
    const owner = machineOwner(this.model, this.row);
    if (!owner || this.saving) return;
    this.saving = true;
    try {
      const raw = await owner.repo().call(
        machineClipboardSettingsPath(this.row.id),
        'PUT',
        Wire.payload(['enabled'], [on])
      );
      if (!this.mounted) return;
      this.state = parseMachineClipboardState(raw);
      Haptics.selection();
    } catch (err) {
      if (this.mounted) this.toggleRevision++;
      this.toast(trError((err as Error).message || 'failed'));
    } finally {
      if (this.mounted) this.saving = false;
    }
  }

  private async sendClipboard(): Promise<void> {
    const owner = machineOwner(this.model, this.row);
    if (!owner || this.busy) return;
    this.busy = 'send';
    try {
      const data = await pasteboard.getSystemPasteboard().getData();
      const text = data ? (data.getPrimaryText() || '') : '';
      if (!text) {
        this.toast(tr('screen_clipboard_phone_empty'));
        return;
      }
      await owner.repo().call(
        machineClipboardPath(this.row.id),
        'PUT',
        Wire.payload(['text'], [text])
      );
      Haptics.tap();
      this.toast(tr('screen_clipboard_sent').replace('{name}', this.row.title || this.row.id));
    } catch (err) {
      this.toast(trError((err as Error).message || 'failed'));
    } finally {
      if (this.mounted) this.busy = '';
    }
  }

  private async getClipboard(): Promise<void> {
    const owner = machineOwner(this.model, this.row);
    if (!owner || this.busy) return;
    this.busy = 'get';
    try {
      const raw = await owner.repo().call(machineClipboardPath(this.row.id));
      if (!this.mounted) return;
      const content = parseMachineClipboardContent(raw);
      if (content.kind === 'text' && content.text) {
        await pasteboard.getSystemPasteboard().setData(
          pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, content.text)
        );
        this.fetchedPreview = content.text;
        Haptics.tap();
        this.toast(tr('screen_clipboard_copied').replace('{name}', this.row.title || this.row.id));
      } else if (content.kind === 'concealed') {
        this.toast(tr('machine_clipboard_concealed'));
      } else {
        this.toast(tr('screen_clipboard_remote_empty').replace('{name}', this.row.title || this.row.id));
      }
    } catch (err) {
      this.toast(trError((err as Error).message || 'failed'));
    } finally {
      if (this.mounted) this.busy = '';
    }
  }

  build() {
    if (this.loaded) {
      Column({ space: Tokens.spaceS }) {
        Text(tr('machine_clipboard_title'))
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Bold)
          .fontColor(Colors.ink)

        Row({ space: Tokens.spaceS }) {
          Column({ space: 2 }) {
            Text(tr('machine_clipboard_share'))
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
            Text(tr('machine_clipboard_share_desc'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
          }.layoutWeight(1).alignItems(HorizontalAlign.Start)
          ForEach([this.toggleRevision], (_rev: number) => {
            Toggle({ type: ToggleType.Switch, isOn: this.state.enabled })
              .enabled(!this.saving && this.online && this.state.supported)
              .accessibilityText(tr('machine_clipboard_share'))
              .id('machines.clipboard.enabled')
              .onChange((checked: boolean): void => {
                if (checked !== this.state.enabled) void this.setEnabled(checked);
              })
          }, (rev: number) => 'clipboard-enabled:' + String(rev) + ':' + String(this.state.enabled))
        }.width('100%').constraintSize({ minHeight: Tokens.touch })

        if (!this.state.supported) {
          Text(this.state.reason || tr('machine_clipboard_unsupported'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
        } else if (this.state.enabled && this.online) {
          Divider().strokeWidth(Tokens.divider).color(Colors.divider)
          Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
            Button(tr('machine_clipboard_send'), { type: ButtonType.Capsule })
              .attributeModifier(ButtonStyles.primary)
              .constraintSize({ minHeight: Tokens.touch })
              .enabled(!this.busy)
              .id('machines.clipboard.send')
              .onClick((): void => { void this.sendClipboard(); })
            Button(tr('machine_clipboard_get'), { type: ButtonType.Capsule })
              .attributeModifier(ButtonStyles.secondary)
              .constraintSize({ minHeight: Tokens.touch })
              .enabled(!this.busy)
              .id('machines.clipboard.get')
              .onClick((): void => { void this.getClipboard(); })
          }.width('100%')
          if (this.fetchedPreview) {
            Column({ space: 4 }) {
              Text(tr('machine_clipboard_preview_label'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.positive)
              Text(this.fetchedPreview)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.ink)
                .maxLines(4)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .width('100%')
                .padding(Tokens.spaceS)
                .backgroundColor(Colors.control)
                .borderRadius(Tokens.radiusControl)
            }.width('100%').alignItems(HorizontalAlign.Start).id('machines.clipboard.preview')
          }
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .padding(14)
      .backgroundColor(Colors.card(true))
      .borderRadius(PhoneStyle.cardRadius)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.cardBorder(this.env.dark),
        radius: PhoneStyle.cardRadius
      })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
      .id('machines.clipboard.section')
    }
  }
}

/** Node Doctor Self-Check & Repair section (`GET .../doctor` & `POST .../doctor/fix`). */
@ComponentV2
export struct MachineNodeDoctorSection {
  @Require @Param model: ClientModel;
  @Require @Param row: ResourceRow;
  @Param online: boolean = false;

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private report: DoctorReportData | undefined = undefined;
  @Local private loading: boolean = false;
  @Local private fixing: boolean = false;
  @Local private showAll: boolean = false;
  @Local private unavailable: DoctorUnavailableKind = '';
  @Local private errorText: string = '';

  private mounted: boolean = false;
  private rev: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
    void this.check();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.rev++;
  }

  @Monitor('row', 'online')
  onTargetChanged(): void {
    this.showAll = false;
    void this.check();
  }

  private toast(message: string): void {
    try { this.getUIContext().getPromptAction().showToast({ message }); } catch (_) { /* ignore */ }
  }

  private async check(): Promise<void> {
    if (!this.online) {
      this.report = undefined;
      this.unavailable = 'offline';
      this.errorText = '';
      return;
    }
    const owner = machineOwner(this.model, this.row);
    if (!owner) return;
    const rev = ++this.rev;
    this.loading = true;
    this.unavailable = '';
    this.errorText = '';
    try {
      const raw = await owner.repo().call(machineDoctorPath(this.row.id));
      if (!this.mounted || rev !== this.rev) return;
      this.report = parseDoctorReport(raw);
    } catch (err) {
      if (!this.mounted || rev !== this.rev) return;
      const status = err instanceof HttpFailure ? err.status : 0;
      const msg = (err as Error).message || '';
      const kind = classifyDoctorUnavailable(status, msg);
      if (kind) {
        this.unavailable = kind;
      } else {
        this.errorText = trError(msg || 'failed');
      }
    } finally {
      if (this.mounted && rev === this.rev) this.loading = false;
    }
  }

  private confirmRepair(): void {
    if (!this.report) return;
    const files = fixableDoctorChecks(this.report).map((c: DoctorCheckItem) => c.name).join(', ');
    this.getUIContext().showAlertDialog({
      title: tr('doctor_repair_confirm_title'),
      message: tr('doctor_repair_confirm_body').replace('{files}', files),
      primaryButton: { value: tr('cancel'), action: (): void => {} },
      secondaryButton: { value: tr('doctor_repair'), action: (): void => { void this.runFix(); } }
    });
  }

  private async runFix(): Promise<void> {
    const owner = machineOwner(this.model, this.row);
    if (!owner || this.fixing) return;
    const rev = ++this.rev;
    this.fixing = true;
    try {
      const raw = await owner.repo().call(machineDoctorFixPath(this.row.id), 'POST', {});
      if (!this.mounted || rev !== this.rev) return;
      const next = parseDoctorReport(raw);
      this.report = next;
      Haptics.tap();
      const failedFix = next.checks.find((c: DoctorCheckItem) => c.name === 'fix' && c.status === 'fail');
      if (failedFix) {
        this.toast(failedFix.detail || tr('failed'));
      } else if (next.fixed.length > 0) {
        this.toast(tr('doctor_fixed_count').replace('{count}', String(next.fixed.length)));
      } else {
        this.toast(tr('doctor_fixed_none'));
      }
    } catch (err) {
      this.toast(trError((err as Error).message || 'failed'));
    } finally {
      if (this.mounted && rev === this.rev) this.fixing = false;
    }
  }

  private featureTone(state: string): PersonaStatusTone {
    if (state === 'ready') return 'unread';
    if (state === 'partial') return 'working';
    if (state === 'broken') return 'danger';
    return 'neutral';
  }

  private featureLabelKey(state: string): string {
    if (state === 'ready') return 'doctor_state_ready';
    if (state === 'partial') return 'doctor_state_partial';
    if (state === 'broken') return 'doctor_state_broken';
    return 'doctor_state_off';
  }

  private checkTone(status: string): PersonaStatusTone {
    if (status === 'ok') return 'unread';
    if (status === 'warn') return 'working';
    return 'danger';
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        Text(tr('doctor_title'))
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Bold)
          .fontColor(Colors.ink)
          .layoutWeight(1)
        if (this.online) {
          Button(tr('doctor_check_again'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.link).backgroundColor(Colors.control)
            .enabled(!this.loading && !this.fixing)
            .id('machines.doctor.recheck')
            .onClick((): void => { Haptics.tap(); void this.check(); })
        }
      }.width('100%')

      if (!this.online || this.unavailable === 'offline') {
        Text(tr('doctor_offline'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
      } else if (this.loading && !this.report) {
        Row({ space: Tokens.spaceS }) {
          LoadingProgress().width(18).height(18).color(Colors.link)
          Text(tr('doctor_checking'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
        }
      } else if (this.unavailable) {
        Text(tr(this.unavailable === 'old_node'
          ? 'doctor_old_node'
          : this.unavailable === 'old_hub'
            ? 'doctor_old_hub'
            : 'doctor_forbidden'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
      } else if (this.errorText && !this.report) {
        Text(this.errorText)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
      } else if (this.report) {
        this.reportBody(this.report)
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(14)
    .backgroundColor(Colors.card(true))
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .id('machines.doctor.section')
  }

  @Builder reportBody(report: DoctorReportData) {
    Column({ space: Tokens.spaceS }) {
      this.reportSummary(report)
      if (fixableDoctorChecks(report).length > 0) {
        Row({ space: Tokens.spaceS }) {
          Text(tr('doctor_fixable_banner').replace('{count}', String(fixableDoctorChecks(report).length)))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.working)
            .layoutWeight(1)
          Button(this.fixing ? tr('doctor_repairing') : tr('doctor_repair'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.primary)
            .constraintSize({ minHeight: Tokens.touch })
            .enabled(!this.fixing && !this.loading)
            .id('machines.doctor.fix')
            .onClick((): void => this.confirmRepair())
        }.width('100%')
      }
      ForEach(deriveNodeHealthFeatures(report, currentMachineEngine(this.row.data())), (feat: NodeHealthFeature) => {
        Row({ space: Tokens.spaceS }) {
          Column({ space: 2 }) {
            Text(tr(feat.nameKey))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
            Text(feat.state === 'ready'
              ? tr(feat.detailKey)
              : (feat.noteKey ? tr(feat.noteKey) : (feat.note || tr(feat.detailKey))))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
          }.layoutWeight(1).alignItems(HorizontalAlign.Start)
          PersonaStatusPill({ tone: this.featureTone(feat.state), label: tr(this.featureLabelKey(feat.state)) })
        }
        .width('100%')
        .padding({ top: 4, bottom: 4 })
        .id('machines.doctor.feature.' + feat.id)
      }, (feat: NodeHealthFeature) => feat.id + ':' + feat.state + ':' + feat.note + ':' + feat.noteKey)

      ForEach(infoDoctorChecks(report), (info: DoctorCheckItem) => {
        Row({ space: Tokens.spaceXs }) {
          SymbolGlyph($r('sys.symbol.info_circle')).fontSize('14vp').fontColor([Colors.secondary])
          Text(info.detail + (info.hint ? ' · ' + info.hint : ''))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .layoutWeight(1)
        }.width('100%')
      }, (info: DoctorCheckItem) => info.name + ':' + info.detail)

      Divider().strokeWidth(Tokens.divider).color(Colors.divider)
      Button(this.showAll
        ? tr('doctor_hide_checks')
        : tr('doctor_show_checks').replace('{count}', String(report.checks.length)),
        { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
        .constraintSize({ minHeight: Tokens.touch })
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.link)
        .width('100%')
        .id('machines.doctor.toggle_all')
        .onClick((): void => { Haptics.selection(); this.showAll = !this.showAll; })

      if (this.showAll) {
        ForEach(report.checks, (check: DoctorCheckItem) => {
          Row({ space: Tokens.spaceS }) {
            PersonaStatusPill({ tone: this.checkTone(check.status), label: check.status.toUpperCase() })
            Column({ space: 2 }) {
              Text(check.name)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontFamily('monospace')
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
              if (check.detail) {
                Text(check.detail)
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondary)
              }
              if (check.status !== 'ok' && check.hint) {
                Text(check.hint)
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.working)
              }
            }.layoutWeight(1).alignItems(HorizontalAlign.Start)
          }
          .width('100%')
          .padding({ top: 3, bottom: 3 })
          .id('machines.doctor.check.' + check.name)
        }, (check: DoctorCheckItem) => check.name + ':' + check.status + ':' + check.state + ':' + check.detail + ':' + check.hint)
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  private doctorSummaryAttention(report: DoctorReportData): number {
    return summarizeNodeHealth(deriveNodeHealthFeatures(report, currentMachineEngine(this.row.data()))).attention;
  }

  @Builder reportSummary(report: DoctorReportData) {
    this.reportSummaryRow(this.doctorSummaryAttention(report))
  }

  @Builder reportSummaryRow(attention: number) {
    Row({ space: Tokens.spaceS }) {
      SymbolGlyph(attention === 0
        ? Symbols.check
        : $r('sys.symbol.exclamationmark_triangle_fill'))
        .fontSize('18vp')
        .fontColor([attention === 0
          ? Colors.positive
          : Colors.working])
      Text(attention === 0
        ? tr('doctor_all_good')
        : tr('doctor_attention_count').replace('{count}', String(attention)))
        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.ink)
        .layoutWeight(1)
    }.width('100%').id('machines.doctor.summary')
  }
}

/** Per-machine Engine Picker (`PUT .../engine`) and BotMux toggle (`GET/PUT .../botmux`). */
@ComponentV2
export struct MachineEngineSection {
  @Require @Param model: ClientModel;
  @Require @Param row: ResourceRow;
  @Param online: boolean = false;
  @Event onUpdated: () => void = (): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private selectedEngine: string = 'herdr';
  @Local private currentEngine: string = 'herdr';
  @Local private saving: boolean = false;
  @Local private botmuxLoaded: boolean = false;
  @Local private botmuxOn: boolean = false;
  @Local private botmuxSaving: boolean = false;
  @Local private toggleRevision: number = 0;

  private mounted: boolean = false;
  private rev: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
    this.syncFromRow();
    void this.loadBotmux();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.rev++;
  }

  @Monitor('row')
  onRowChanged(): void {
    this.syncFromRow();
    void this.loadBotmux();
  }

  private syncFromRow(): void {
    const cur = currentMachineEngine(this.row.data());
    this.currentEngine = cur;
    this.selectedEngine = cur;
  }

  private toast(message: string): void {
    try { this.getUIContext().getPromptAction().showToast({ message }); } catch (_) { /* ignore */ }
  }

  private async loadBotmux(): Promise<void> {
    const owner = machineOwner(this.model, this.row);
    if (!owner) return;
    const rev = ++this.rev;
    try {
      const raw = await owner.repo().call(machineBotmuxPath(this.row.id));
      if (!this.mounted || rev !== this.rev) return;
      if (Wire.has(raw, 'on')) {
        this.botmuxOn = Wire.bool(raw, 'on', false);
        this.botmuxLoaded = true;
      }
    } catch (_) { /* BotMux route optional */ }
  }

  private async saveEngine(): Promise<void> {
    const owner = machineOwner(this.model, this.row);
    if (!owner || this.saving || this.selectedEngine === this.currentEngine) return;
    this.saving = true;
    try {
      const body = buildEngineSaveBody(this.selectedEngine, this.row.data());
      await owner.repo().call(machineEnginePath(this.row.id), 'PUT', body);
      if (!this.mounted) return;
      this.currentEngine = this.selectedEngine;
      Haptics.tap();
      this.toast(tr('machine_engine_saved'));
      this.onUpdated();
    } catch (err) {
      this.toast(trError((err as Error).message || 'failed'));
    } finally {
      if (this.mounted) this.saving = false;
    }
  }

  private async setBotmux(on: boolean): Promise<void> {
    const owner = machineOwner(this.model, this.row);
    if (!owner || this.botmuxSaving) return;
    this.botmuxSaving = true;
    try {
      const raw = await owner.repo().call(
        machineBotmuxPath(this.row.id),
        'PUT',
        Wire.payload(['on'], [on])
      );
      if (!this.mounted) return;
      this.botmuxOn = Wire.bool(raw, 'on', on);
      Haptics.selection();
    } catch (err) {
      if (this.mounted) this.toggleRevision++;
      this.toast(trError((err as Error).message || 'failed'));
    } finally {
      if (this.mounted) this.botmuxSaving = false;
    }
  }

  private optionSubtitle(opt: MachineEngineOption): string {
    if (opt.id === NO_ENGINE_ID) return tr('machine_engine_none_desc');
    if (!this.online) return tr('machine_engine_offline');
    if (opt.available) return tr('machine_engine_available') + (opt.version ? ' · ' + opt.version : '');
    if (opt.state === 'stopped') return tr('machine_engine_stopped') + (opt.version ? ' · ' + opt.version : '');
    return opt.note || tr('machine_engine_not_found');
  }

  private engineOptions(): MachineEngineOption[] {
    return parseMachineEngineOptions(this.row.data());
  }

  private isMultiSet(): boolean {
    return isMachineEngineSet(this.row.data());
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        Text(tr('machine_engine_title'))
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Bold)
          .fontColor(Colors.ink)
          .layoutWeight(1)
        if (this.selectedEngine !== this.currentEngine) {
          Button(tr('save'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.primary)
            .constraintSize({ minHeight: Tokens.touch })
            .enabled(!this.saving)
            .id('machines.engine.save')
            .onClick((): void => { void this.saveEngine(); })
        }
      }.width('100%')

      if (this.isMultiSet()) {
        Text(tr('machine_engine_multi_notice'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .width('100%')
      }

      Column({ space: 0 }) {
        ForEach(this.engineOptions(), (opt: MachineEngineOption, idx: number) => {
          if (idx > 0) Divider().strokeWidth(Tokens.divider).color(Colors.divider)
          Button({ type: ButtonType.Normal }) {
            Row({ space: Tokens.spaceS }) {
              Column({ space: 2 }) {
                Text(opt.id === NO_ENGINE_ID ? tr('machine_engine_none') : opt.name)
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                Text(this.optionSubtitle(opt))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondary)
                  .maxLines(2)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }.layoutWeight(1).alignItems(HorizontalAlign.Start)
              if (this.selectedEngine === opt.id) {
                SymbolGlyph(Symbols.check).fontSize('18vp').fontColor([Colors.link])
              }
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ top: 6, bottom: 6 })
          }
          .width('100%').padding(0).backgroundColor(Color.Transparent)
          .enabled(!this.saving)
          .accessibilitySelected(this.selectedEngine === opt.id)
          .id('machines.engine.option.' + opt.id)
          .onClick((): void => { Haptics.selection(); this.selectedEngine = opt.id; })
        }, (opt: MachineEngineOption) => opt.id + ':' + String(this.selectedEngine === opt.id) + ':' + String(opt.available) + ':' + opt.state + ':' + opt.version + ':' + opt.note + ':' + String(this.online))
      }.width('100%')

      if (this.botmuxLoaded) {
        Divider().strokeWidth(Tokens.divider).color(Colors.divider)
        Row({ space: Tokens.spaceS }) {
          Column({ space: 2 }) {
            Text(tr('machine_engine_botmux'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.ink)
            Text(tr('machine_engine_botmux_desc'))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
          }.layoutWeight(1).alignItems(HorizontalAlign.Start)
          ForEach([this.toggleRevision], (_rev: number) => {
            Toggle({ type: ToggleType.Switch, isOn: this.botmuxOn })
              .enabled(!this.botmuxSaving)
              .accessibilityText(tr('machine_engine_botmux'))
              .id('machines.engine.botmux')
              .onChange((checked: boolean): void => {
                if (checked !== this.botmuxOn) void this.setBotmux(checked);
              })
          }, (rev: number) => 'engine-botmux:' + String(rev) + ':' + String(this.botmuxOn))
        }.width('100%').constraintSize({ minHeight: Tokens.touch })
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(14)
    .backgroundColor(Colors.card(true))
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .id('machines.engine.section')
  }
}
