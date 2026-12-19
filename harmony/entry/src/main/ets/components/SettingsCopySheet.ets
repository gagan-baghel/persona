import { managerHeader } from '../core/LabsSettings';
import type {
  PortableCopyKey,
  SettingsCopyApplySelection,
  SettingsCopyManagerInfo,
  SettingsCopyResult,
  SettingsCopyStatus,
  SettingsCopyTargetResult
} from '../core/SettingsCopy';
import {
  buildSettingsCopyApplyPayload,
  buildSettingsCopyPreviewPayload,
  buildSettingsCopyTargets,
  countCopyDiffsByKey,
  parseSettingsCopyResult,
  PORTABLE_COPY_KEYS,
  portableCopyKeyLabelKey,
  selectDefaultCopyTargets,
  SETTINGS_COPY_APPLY_PATH,
  SETTINGS_COPY_MAX_TARGETS,
  SETTINGS_COPY_PREVIEW_PATH,
  settingsCopyErrorKey
} from '../core/SettingsCopy';
import { Colors } from '../design/Colors';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill, PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { HttpFailure } from '../platform/HubTransport';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct SettingsCopySheet {
  @Require @Param model: ClientModel;
  @Param sourceManagerId: string = '';
  @Param sourceManagerName: string = '';
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private selectedKeys: PortableCopyKey[] = PORTABLE_COPY_KEYS.slice();
  @Local private selectedTargets: string[] = [];
  @Local private sourceValues: Record<string, boolean> = {};
  @Local private hasSourceValues: boolean = false;
  @Local private previewResult: SettingsCopyResult | undefined = undefined;
  @Local private previewLoading: boolean = false;
  @Local private previewError: string = '';
  @Local private previewUnavailable: boolean = false;
  @Local private applying: boolean = false;
  @Local private applyError: string = '';
  @Local private needsRefresh: boolean = false;
  @Local private receipts: SettingsCopyTargetResult[] | undefined = undefined;

  private mounted: boolean = false;
  private previewSeq: number = 0;
  private initializedTargets: boolean = false;

  aboutToAppear(): void {
    this.mounted = true;
    void this.runPreview(this.selectedKeys, true);
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.previewSeq++;
  }

  private effectiveSourceId(): string {
    return (this.sourceManagerId || this.model.profile.manager || this.model.rosterDefaultId || '').trim();
  }

  private effectiveSourceName(): string {
    const explicit = (this.sourceManagerName || '').trim();
    if (explicit) return explicit;
    const id = this.effectiveSourceId();
    const list = this.model.listedManagers();
    for (let i = 0; i < list.length; i++) {
      if (list[i].id === id && list[i].title) return list[i].title;
    }
    return id || tr('persona');
  }

  private allManagerInfos(): SettingsCopyManagerInfo[] {
    const out: SettingsCopyManagerInfo[] = [];
    const defaultId = this.model.rosterDefaultId;
    const rows = this.model.listedManagers().filter((r: ResourceRow) => !r.isInstallingManager());
    for (let i = 0; i < rows.length; i++) {
      const row = rows[i];
      const data = row.data();
      const online = row.state !== 'offline' && Wire.bool(data, 'online', true);
      out.push({
        id: row.id,
        name: row.title || row.id,
        online,
        isDefault: row.id === defaultId
      });
    }
    return out;
  }

  private partitionedTargets() {
    return buildSettingsCopyTargets(this.allManagerInfos(), this.effectiveSourceId());
  }

  private targetName(managerId: string): string {
    const part = this.partitionedTargets();
    for (let i = 0; i < part.targets.length; i++) {
      if (part.targets[i].id === managerId) return part.targets[i].name;
    }
    return managerId;
  }

  private previewTargetMap(): Record<string, SettingsCopyTargetResult> {
    const map: Record<string, SettingsCopyTargetResult> = {};
    if (!this.previewResult) return map;
    for (let i = 0; i < this.previewResult.targets.length; i++) {
      const item = this.previewResult.targets[i];
      map[item.manager] = item;
    }
    return map;
  }

  private errorTextForCopy(error: Error | HttpFailure): string {
    if (error instanceof HttpFailure) {
      const key = settingsCopyErrorKey(error.status, error.code);
      if (key !== 'failed') return tr(key);
      return error.userMessage || trError(error.code || 'failed');
    }
    return trError(error.message || 'failed');
  }

  private async runPreview(keys: readonly PortableCopyKey[], resetTargetSelection: boolean): Promise<void> {
    const sourceId = this.effectiveSourceId();
    const part = this.partitionedTargets();
    if (!sourceId || keys.length === 0 || part.targets.length === 0) {
      this.previewResult = undefined;
      this.previewLoading = false;
      this.previewError = '';
      return;
    }
    const seq = ++this.previewSeq;
    const owner = this.model;
    const scope = owner.scope();
    const generation = owner.connectionGeneration();
    const targetIds = part.targets.map((m: SettingsCopyManagerInfo) => m.id);

    this.previewLoading = true;
    this.previewError = '';
    this.previewUnavailable = false;
    this.applyError = '';
    this.needsRefresh = false;

    try {
      const payload = buildSettingsCopyPreviewPayload(keys, targetIds);
      const raw = await owner.repo().call(
        SETTINGS_COPY_PREVIEW_PATH,
        'POST',
        payload,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        managerHeader(sourceId)
      );
      if (!this.mounted || seq !== this.previewSeq || owner !== this.model || !owner.owns(generation, scope)) return;
      const parsed = parseSettingsCopyResult(raw);
      this.previewResult = parsed;
      const nextValues: Record<string, boolean> = {};
      const existingKeys = Object.keys(this.sourceValues);
      for (let i = 0; i < existingKeys.length; i++) {
        nextValues[existingKeys[i]] = this.sourceValues[existingKeys[i]];
      }
      for (let i = 0; i < parsed.source_values.length; i++) {
        nextValues[parsed.source_values[i].key] = parsed.source_values[i].value;
      }
      this.sourceValues = nextValues;
      this.hasSourceValues = Object.keys(nextValues).length > 0;
      if (resetTargetSelection || !this.initializedTargets) {
        this.initializedTargets = true;
        this.selectedTargets = selectDefaultCopyTargets(parsed);
      }
    } catch (error) {
      if (!this.mounted || seq !== this.previewSeq || owner !== this.model || !owner.owns(generation, scope)) return;
      this.previewResult = undefined;
      this.previewUnavailable = error instanceof HttpFailure &&
        settingsCopyErrorKey(error.status, error.code) === 'settings_copy_unavailable';
      this.previewError = this.errorTextForCopy(error as Error);
    } finally {
      if (this.mounted && seq === this.previewSeq) {
        this.previewLoading = false;
      }
    }
  }

  private toggleKey(key: PortableCopyKey): void {
    Haptics.selection();
    const has = this.selectedKeys.includes(key);
    const next: PortableCopyKey[] = [];
    for (let i = 0; i < PORTABLE_COPY_KEYS.length; i++) {
      const candidate = PORTABLE_COPY_KEYS[i];
      if (candidate === key) {
        if (!has) next.push(candidate);
      } else if (this.selectedKeys.includes(candidate)) {
        next.push(candidate);
      }
    }
    this.selectedKeys = next;
    this.receipts = undefined;
    this.applyError = '';
    void this.runPreview(next, false);
  }

  private toggleTarget(managerId: string): void {
    Haptics.selection();
    if (this.selectedTargets.includes(managerId)) {
      this.selectedTargets = this.selectedTargets.filter((id: string) => id !== managerId);
    } else {
      this.selectedTargets = this.selectedTargets.concat([managerId]);
    }
    this.receipts = undefined;
    this.applyError = '';
  }

  private async runApply(): Promise<void> {
    if (!this.previewResult || this.previewLoading || this.applying ||
      this.selectedKeys.length === 0 || this.selectedTargets.length === 0) {
      return;
    }
    const sourceId = this.effectiveSourceId();
    if (!sourceId) return;
    const owner = this.model;
    const scope = owner.scope();
    const generation = owner.connectionGeneration();
    const targetMap = this.previewTargetMap();
    const selections: SettingsCopyApplySelection[] = [];
    for (let i = 0; i < this.selectedTargets.length; i++) {
      const id = this.selectedTargets[i];
      const previewTarget = targetMap[id];
      selections.push({
        manager: id,
        revision: previewTarget ? previewTarget.revision : ''
      });
    }

    this.applying = true;
    this.applyError = '';
    this.receipts = undefined;
    this.needsRefresh = false;
    Haptics.tap();

    try {
      const payload = buildSettingsCopyApplyPayload(this.selectedKeys, this.previewResult.source_revision, selections);
      const raw = await owner.repo().call(
        SETTINGS_COPY_APPLY_PATH,
        'POST',
        payload,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        managerHeader(sourceId)
      );
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      const parsed = parseSettingsCopyResult(raw);
      this.receipts = parsed.targets;
      let hasConflict = false;
      let okCount = 0;
      for (let i = 0; i < parsed.targets.length; i++) {
        const st = parsed.targets[i].status;
        if (st === 'conflict' || st === 'unknown') hasConflict = true;
        if (st === 'ok') okCount++;
      }
      this.needsRefresh = hasConflict;
      const msg = tr('settings_copy_toast_done')
        .replace('{ok}', String(okCount))
        .replace('{total}', String(parsed.targets.length));
      if (okCount > 0) toastCenter.success(msg);
      else toastCenter.info(msg);
    } catch (error) {
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      this.applyError = this.errorTextForCopy(error as Error);
      if (error instanceof HttpFailure && (error.status === 409 || error.code === 'configuration_conflict')) {
        this.needsRefresh = true;
      }
    } finally {
      if (this.mounted) {
        this.applying = false;
      }
    }
  }

  private canApply(): boolean {
    return !this.previewLoading &&
      !this.previewUnavailable &&
      !this.applying &&
      this.previewResult !== undefined &&
      this.selectedKeys.length > 0 &&
      this.selectedTargets.length > 0;
  }

  private previewTargetFor(managerId: string): SettingsCopyTargetResult | undefined {
    if (!this.previewResult) return undefined;
    for (let i = 0; i < this.previewResult.targets.length; i++) {
      const item = this.previewResult.targets[i];
      if (item.manager === managerId) return item;
    }
    return undefined;
  }

  private targetChangedSummary(managerId: string): string {
    const info = this.previewTargetFor(managerId);
    if (!info || info.status !== 'ok' || info.changed_keys.length === 0) return '';
    return info.changed_keys.map((k: PortableCopyKey) => tr(portableCopyKeyLabelKey(k))).join(' · ');
  }

  private targetEffectiveStatus(target: SettingsCopyManagerInfo): SettingsCopyStatus | undefined {
    const info = this.previewTargetFor(target.id);
    if (info) return info.status;
    return target.online ? undefined : 'offline';
  }

  private targetChangedCount(managerId: string): number {
    const info = this.previewTargetFor(managerId);
    return info ? info.changed_keys.length : 0;
  }

  private targetBadgeTone(status: SettingsCopyStatus | undefined, changedCount: number): PersonaStatusTone {
    if (status === 'offline' || status === 'unknown') return 'neutral';
    if (status === 'conflict') return 'needs';
    if (status === 'denied') return 'danger';
    if (status === 'ok' && changedCount > 0) return 'working';
    return 'neutral';
  }

  private targetBadgeLabel(status: SettingsCopyStatus | undefined, changedCount: number): string {
    if (status === 'offline') return tr('settings_copy_status_offline');
    if (status === 'conflict') return tr('settings_copy_status_conflict');
    if (status === 'denied') return tr('settings_copy_status_denied');
    if (status === 'unknown') return tr('settings_copy_status_unknown');
    if (status === 'ok') {
      return changedCount > 0
        ? tr('settings_copy_preview_changes').replace('{count}', String(changedCount))
        : tr('settings_copy_preview_match');
    }
    return '';
  }

  private receiptTone(status: SettingsCopyStatus): PersonaStatusTone {
    if (status === 'ok') return 'working';
    if (status === 'conflict') return 'needs';
    if (status === 'denied') return 'danger';
    return 'neutral';
  }

  private receiptLabel(result: SettingsCopyTargetResult): string {
    if (result.status === 'ok') {
      return result.changed_keys.length > 0
        ? tr('settings_copy_receipt_ok').replace('{count}', String(result.changed_keys.length))
        : tr('settings_copy_receipt_unchanged');
    }
    if (result.status === 'offline') return tr('settings_copy_receipt_offline');
    if (result.status === 'conflict') return tr('settings_copy_receipt_conflict');
    if (result.status === 'denied') return tr('settings_copy_receipt_denied');
    return tr('settings_copy_receipt_unknown');
  }

  private keyRowAccessibilityText(key: PortableCopyKey): string {
    const parts: string[] = [tr(portableCopyKeyLabelKey(key))];
    if (this.hasSourceValues && typeof this.sourceValues[key] === 'boolean') {
      parts.push(tr(this.sourceValues[key] === true ? 'settings_copy_value_on' : 'settings_copy_value_off'));
    }
    if (this.selectedKeys.includes(key) && this.previewResult && !this.previewLoading) {
      const diffCount = countCopyDiffsByKey(this.previewResult)[key] || 0;
      parts.push(diffCount > 0
        ? tr('settings_copy_key_diff_count').replace('{count}', String(diffCount))
        : tr('settings_copy_key_all_match'));
    }
    return parts.join(', ');
  }

  private targetRowAccessibilityText(target: SettingsCopyManagerInfo): string {
    const parts: string[] = [target.name];
    const summary = this.targetChangedSummary(target.id);
    if (summary) parts.push(summary);
    const badge = this.targetBadgeLabel(this.targetEffectiveStatus(target), this.targetChangedCount(target.id));
    if (badge) parts.push(badge);
    return parts.join(', ');
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('settings_copy_dialog_title').replace('{source}', this.effectiveSourceName()),
        closeIdentity: 'settings.copy.close',
        closeLabel: tr('settings_copy_close'),
        trailingLabel: this.needsRefresh ? tr('settings_copy_refresh_preview') : '',
        trailingIdentity: 'settings.copy.refresh',
        showDivider: true,
        onClose: () => { this.onClose(); },
        onTrailing: () => {
          this.receipts = undefined;
          void this.runPreview(this.selectedKeys, false);
        }
      })

      Scroll() {
        Column({ space: Tokens.spaceL }) {
          if (this.previewError) {
            Row({ space: Tokens.spaceS }) {
              SymbolGlyph(this.previewUnavailable ? $r('sys.symbol.info_circle') : $r('sys.symbol.exclamationmark_circle_fill'))
                .fontSize('18vp')
                .fontColor([this.previewUnavailable ? Colors.secondary : Colors.danger])
                .accessibilityLevel('no')
              Text(this.previewError)
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(this.previewUnavailable ? Colors.secondary : Colors.danger)
                .layoutWeight(1)
              if (!this.previewUnavailable) {
                Button(tr('labs_reload'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(Colors.control)
                  .fontColor(Colors.ink)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .onClick(() => {
                    Haptics.tap();
                    void this.runPreview(this.selectedKeys, true);
                  })
                  .id('settings.copy.preview.retry')
              }
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(this.previewUnavailable ? Colors.surface : Colors.dangerWash)
            .borderRadius(PhoneStyle.cardRadius)
            .border(this.previewUnavailable
              ? { width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius }
              : { width: 0, color: Color.Transparent })
            .id('settings.copy.preview.error')
          }

          Column({ space: 0 }) {
            PersonaSectionLabel({
              text: tr('settings_copy_step_keys'),
              trailing: this.previewLoading ? tr('settings_copy_previewing') : ''
            })
            Column({ space: 0 }) {
              ForEach(PORTABLE_COPY_KEYS.slice(), (key: PortableCopyKey, idx: number) => {
                Row({ space: Tokens.spaceM }) {
                  Toggle({ type: ToggleType.Checkbox, isOn: this.selectedKeys.includes(key) })
                    .selectedColor(Colors.action)
                    .enabled(!this.applying && !this.previewUnavailable)
                    .accessibilityText(this.keyRowAccessibilityText(key))
                    .onChange((isOn: boolean) => {
                      if (isOn !== this.selectedKeys.includes(key)) {
                        this.toggleKey(key);
                      }
                    })
                    .id('settings.copy.key.' + key)

                  Column({ space: Tokens.spaceXxs }) {
                    Text(tr(portableCopyKeyLabelKey(key)))
                      .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('bodyUi'))
                      .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                      .fontColor(Colors.ink)
                    if (this.selectedKeys.includes(key) && this.previewResult && !this.previewLoading) {
                      Text((countCopyDiffsByKey(this.previewResult)[key] || 0) > 0
                        ? tr('settings_copy_key_diff_count').replace('{count}', String(countCopyDiffsByKey(this.previewResult)[key] || 0))
                        : tr('settings_copy_key_all_match'))
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .fontColor(Colors.secondary)
                    }
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)

                  if (this.hasSourceValues && typeof this.sourceValues[key] === 'boolean') {
                    PersonaStatusPill({
                      tone: this.sourceValues[key] === true ? 'ai' : 'neutral',
                      label: tr(this.sourceValues[key] === true ? 'settings_copy_value_on' : 'settings_copy_value_off')
                    })
                  }
                }
                .width('100%')
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceL, top: Tokens.spaceSm, bottom: Tokens.spaceSm })
                .accessibilityGroup(true)
                .accessibilityText(this.keyRowAccessibilityText(key))
                .onClick(() => {
                  if (!this.applying && !this.previewUnavailable) this.toggleKey(key);
                })

                if (idx < PORTABLE_COPY_KEYS.length - 1) {
                  Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
                }
              }, (key: PortableCopyKey) => key)
            }
            .width('100%')
            .backgroundColor(Colors.surface)
            .borderRadius(PhoneStyle.cardRadius)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          }
          .width('100%')

          Column({ space: 0 }) {
            PersonaSectionLabel({
              text: tr('settings_copy_step_targets'),
              trailing: this.partitionedTargets().truncatedCount > 0
                ? tr('settings_copy_targets_limit').replace('{max}', String(SETTINGS_COPY_MAX_TARGETS))
                : ''
            })
            if (this.previewLoading && !this.previewResult && !this.previewError) {
              Row({ space: Tokens.spaceS }) {
                LoadingProgress().width(20).height(20)
                Text(tr('settings_copy_previewing'))
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.secondary)
              }
              .width('100%')
              .padding(Tokens.spaceL)
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)
            } else {
              Column({ space: 0 }) {
                ForEach(this.partitionedTargets().targets, (target: SettingsCopyManagerInfo, idx: number) => {
                  Row({ space: Tokens.spaceM }) {
                    Toggle({ type: ToggleType.Checkbox, isOn: this.selectedTargets.includes(target.id) })
                      .selectedColor(Colors.action)
                      .enabled(!this.applying && !this.previewUnavailable)
                      .accessibilityText(this.targetRowAccessibilityText(target))
                      .onChange((isOn: boolean) => {
                        if (isOn !== this.selectedTargets.includes(target.id)) {
                          this.toggleTarget(target.id);
                        }
                      })
                      .id('settings.copy.target.' + target.id)

                    Column({ space: Tokens.spaceXxs }) {
                      Text(target.name)
                        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('bodyUi'))
                        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                        .fontColor(Colors.ink)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                      if (this.targetChangedSummary(target.id)) {
                        Text(this.targetChangedSummary(target.id))
                          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('caption'))
                          .maxFontScale(Tokens.typeMaxScale('caption'))
                          .fontColor(Colors.secondary)
                          .maxLines(2)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                      }
                    }
                    .layoutWeight(1)
                    .alignItems(HorizontalAlign.Start)

                    if (this.targetBadgeLabel(this.targetEffectiveStatus(target), this.targetChangedCount(target.id))) {
                      PersonaStatusPill({
                        tone: this.targetBadgeTone(this.targetEffectiveStatus(target), this.targetChangedCount(target.id)),
                        label: this.targetBadgeLabel(this.targetEffectiveStatus(target), this.targetChangedCount(target.id))
                      })
                    }
                  }
                  .width('100%')
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceL, top: Tokens.spaceSm, bottom: Tokens.spaceSm })
                  .accessibilityGroup(true)
                  .accessibilityText(this.targetRowAccessibilityText(target))
                  .onClick(() => {
                    if (!this.applying && !this.previewUnavailable) this.toggleTarget(target.id);
                  })

                  if (idx < this.partitionedTargets().targets.length - 1) {
                    Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
                  }
                }, (target: SettingsCopyManagerInfo) => target.id)
              }
              .width('100%')
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
            }
          }
          .width('100%')

          if (this.applyError) {
            Row({ space: Tokens.spaceS }) {
              SymbolGlyph($r('sys.symbol.exclamationmark_circle_fill'))
                .fontSize('18vp')
                .fontColor([Colors.danger])
                .accessibilityLevel('no')
              Text(this.applyError)
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.danger)
                .layoutWeight(1)
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.dangerWash)
            .borderRadius(PhoneStyle.cardRadius)
            .id('settings.copy.apply.error')
          }

          if (this.receipts && this.receipts.length > 0) {
            Column({ space: 0 }) {
              PersonaSectionLabel({ text: tr('settings_copy_receipts_title') })
              Column({ space: 0 }) {
                ForEach(this.receipts, (receipt: SettingsCopyTargetResult, idx: number) => {
                  Row({ space: Tokens.spaceM }) {
                    Text(this.targetName(receipt.manager))
                      .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('bodyUi'))
                      .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                      .fontColor(Colors.ink)
                      .layoutWeight(1)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                    PersonaStatusPill({
                      tone: this.receiptTone(receipt.status),
                      label: this.receiptLabel(receipt)
                    })
                  }
                  .width('100%')
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceSm, bottom: Tokens.spaceSm })

                  if (idx < (this.receipts?.length || 0) - 1) {
                    Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
                  }
                }, (receipt: SettingsCopyTargetResult) => receipt.manager)
              }
              .width('100%')
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
            }
            .width('100%')
            .id('settings.copy.receipts')
          }

          Row({ space: Tokens.spaceS }) {
            SymbolGlyph($r('sys.symbol.checkmark_shield'))
              .fontSize('15vp')
              .fontColor([Colors.secondary])
              .accessibilityLevel('no')
            Text(tr('settings_copy_isolation_note'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .layoutWeight(1)
          }
          .width('100%')
          .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: Tokens.spaceXl })
      }
      .layoutWeight(1)
      .width('100%')
      .backgroundColor(Colors.grouped)

      Row({ space: Tokens.spaceM }) {
        if (this.needsRefresh) {
          Button(tr('settings_copy_refresh_preview'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
            .backgroundColor(Colors.control)
            .fontColor(Colors.ink)
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .enabled(!this.previewLoading && !this.applying)
            .onClick(() => {
              this.receipts = undefined;
              void this.runPreview(this.selectedKeys, false);
            })
            .id('settings.copy.footer.refresh')
        }
        Blank().layoutWeight(1)
        Button(tr('settings_copy_close'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
          .backgroundColor(Colors.control)
          .fontColor(Colors.ink)
          .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .onClick(() => {
            Haptics.selection();
            this.onClose();
          })
          .id('settings.copy.footer.close')

        Button(tr('settings_copy_apply'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceXl, right: Tokens.spaceXl })
          .backgroundColor(this.canApply() ? Colors.action : Colors.control)
          .fontColor(this.canApply() ? Colors.onAction : Colors.secondary)
          .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .enabled(this.canApply())
          .onClick(() => {
            void this.runApply();
          })
          .id('settings.copy.apply')
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceM, bottom: Tokens.spaceL })
      .backgroundColor(Colors.surface)
      .border({ width: { top: Tokens.divider }, color: Colors.hairlineGlass })
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('settings.copy.sheet')
  }
}
