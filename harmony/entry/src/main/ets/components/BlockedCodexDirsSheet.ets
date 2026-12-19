import { LengthMetrics } from '@kit.ArkUI';
import { util } from '@kit.ArkTS';
import {
  BlockedCodexDirsRuleRow,
  BlockedCodexDirsState,
  CodexDirEntry,
  buildBlockedCodexDirsPayload,
  codexDirsBlockedPutPath,
  codexDirsGetPath,
  mapBlockedCodexDirsError,
  parseBlockedCodexDirsState,
  summarizeBlockedCodexDirRules,
  toggleCodexDirBlocked,
  validateCodexDirPatternInput
} from '../core/BlockedCodexDirs';
import type { JsonObject } from '../core/Domain';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { HttpFailure } from '../platform/HubTransport';
import { nativeEnvironment, NativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct BlockedCodexDirsSheet {
  @Require @Param model: ClientModel;
  @Require @Param machineId: string;
  @Param machineLabel: string = '';
  @Param canEdit: boolean = true;
  @Event onClose: () => void = () => {};
  @Event onUpdated: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private paneWidth: number = 0;
  @Local private loading: boolean = false;
  @Local private saving: boolean = false;
  @Local private error: string = '';
  @Local private patternDraft: string = '';
  @Local private state: BlockedCodexDirsState = {
    machineId: '',
    dirs: [],
    blocked: [],
    home: '',
    live: true
  };
  private loadSeq: number = 0;
  private saveSeq: number = 0;
  private mounted: boolean = false;

  @Computed get isCompact(): boolean {
    return this.env.isCompactSlab || Tokens.isCompactWidth(this.paneWidth);
  }

  aboutToAppear(): void {
    this.mounted = true;
    void this.loadDirs();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.loadSeq++;
    this.saveSeq++;
    this.loading = false;
    this.saving = false;
  }

  @Monitor('machineId')
  machineChanged(): void {
    this.loadSeq++;
    this.saveSeq++;
    this.patternDraft = '';
    this.error = '';
    this.saving = false;
    void this.loadDirs();
  }

  private defaultLegacyHome(): string {
    const def = this.state.dirs.find((d: CodexDirEntry) => d.isDefault);
    return def ? def.path : '';
  }

  private ownerClient(): ClientModel {
    const row = this.model.machines.find((m: ResourceRow) => (m.machine || m.id) === this.machineId);
    return (row && this.model.directoryOwnerFor(row)) || this.model;
  }

  private extractError(err: Object): string {
    if (err instanceof HttpFailure) {
      return mapBlockedCodexDirsError(err.status, err.code, err.userMessage);
    }
    const obj = err as Record<string, Object>;
    return mapBlockedCodexDirsError(Wire.number(obj, 'status'), Wire.text(obj, 'code'), Wire.text(obj, 'userMessage'));
  }

  private validationMessage(reason: string): string {
    if (reason === 'empty') return '';
    if (reason === 'prefix') return tr('codex_dirs_pattern_prefix');
    if (reason === 'catch_all') return tr('codex_dirs_pattern_catch_all');
    if (reason === 'syntax') return tr('codex_dirs_pattern_syntax');
    if (reason === 'duplicate') return tr('codex_dirs_pattern_duplicate');
    if (reason === 'default_protected') return tr('codex_dirs_default_protected');
    if (reason === 'too_long') return tr('codex_dirs_pattern_too_long');
    return tr('codex_dirs_invalid_pattern');
  }

  private async loadDirs(): Promise<void> {
    if (!this.machineId || !this.mounted) return;
    const seq = ++this.loadSeq;
    const targetMid = this.machineId;
    const owner = this.ownerClient();
    if (!owner.connected && !owner.demo) {
      this.error = 'codex_dirs_unavailable';
      return;
    }
    this.loading = true;
    this.error = '';
    try {
      const resp = await owner.repo().call(codexDirsGetPath(targetMid));
      if (!this.mounted || seq !== this.loadSeq || targetMid !== this.machineId) return;
      this.state = parseBlockedCodexDirsState(targetMid, resp as Object as JsonObject);
    } catch (e) {
      if (!this.mounted || seq !== this.loadSeq || targetMid !== this.machineId) return;
      this.error = this.extractError(e as Object);
    } finally {
      if (this.mounted && seq === this.loadSeq) this.loading = false;
    }
  }

  private async saveBlocked(nextPatterns: string[], removedPatterns: string[] = []): Promise<boolean> {
    if (!this.machineId || !this.canEdit || this.saving || !this.mounted) return false;
    const seq = ++this.saveSeq;
    const targetMid = this.machineId;
    const owner = this.ownerClient();
    this.saving = true;
    this.error = '';
    try {
      const body = buildBlockedCodexDirsPayload(nextPatterns);
      const resp = await owner.repo().call(
        codexDirsBlockedPutPath(targetMid),
        'PUT',
        body,
        util.generateRandomUUID()
      );
      if (!this.mounted || seq !== this.saveSeq || targetMid !== this.machineId) return false;
      this.state = parseBlockedCodexDirsState(targetMid, resp as Object as JsonObject);
      if (removedPatterns.length > 0) {
        toastCenter.success(tr('codex_dirs_rules_updated'));
      } else {
        toastCenter.success(tr('codex_dirs_saved'));
      }
      this.onUpdated();
      return true;
    } catch (e) {
      if (!this.mounted || seq !== this.saveSeq || targetMid !== this.machineId) return false;
      this.error = this.extractError(e as Object);
      return false;
    } finally {
      if (seq === this.saveSeq) this.saving = false;
    }
  }

  private handleToggleEntry(entry: CodexDirEntry): void {
    if (!this.canEdit || entry.isDefault || this.saving || !this.mounted) return;
    Haptics.selection();
    const res = toggleCodexDirBlocked(
      this.state.blocked,
      entry.path,
      this.state.home,
      !entry.blocked,
      this.defaultLegacyHome()
    );
    if (res.rejectedReason) {
      this.error = this.validationMessage(res.rejectedReason);
      return;
    }
    void this.saveBlocked(res.nextBlocked, res.removedPatterns);
  }

  private handleRemovePattern(pattern: string): void {
    if (!this.canEdit || this.saving || !this.mounted) return;
    Haptics.tap();
    const next = this.state.blocked.filter((p: string) => p !== pattern);
    void this.saveBlocked(next, [pattern]);
  }

  private handleAddPattern(): void {
    if (!this.canEdit || this.saving || !this.mounted) return;
    const check = validateCodexDirPatternInput(
      this.patternDraft,
      this.state.blocked,
      this.state.home,
      this.defaultLegacyHome()
    );
    if (!check.valid) {
      this.error = this.validationMessage(check.reason);
      return;
    }
    const targetMid = this.machineId;
    Haptics.tap();
    void this.saveBlocked(this.state.blocked.concat([check.normalized])).then((ok: boolean) => {
      if (ok && this.mounted && this.machineId === targetMid) this.patternDraft = '';
    });
  }

  private draftProblem(): string {
    if (!this.patternDraft.trim()) return '';
    const check = validateCodexDirPatternInput(
      this.patternDraft,
      this.state.blocked,
      this.state.home,
      this.defaultLegacyHome()
    );
    return check.valid ? '' : this.validationMessage(check.reason);
  }

  private ruleRows(): BlockedCodexDirsRuleRow[] {
    return summarizeBlockedCodexDirRules(this.state.blocked, this.state.dirs, this.state.home);
  }

  private dirMetricsText(entry: CodexDirEntry): string {
    const parts: string[] = [entry.source || 'found'];
    if (entry.running > 0) {
      parts.push(tr('codex_dirs_running').replace('{count}', String(entry.running)));
    }
    if (entry.sessions > 0) {
      parts.push(tr('codex_dirs_sessions').replace('{count}', String(entry.sessions)));
    }
    return parts.join(' · ');
  }

  build() {
    Column() {
      PersonaSheetHeader({
        title: tr('codex_dirs_title'),
        subtitle: this.machineLabel || this.machineId,
        closeIdentity: 'codex_dirs.close',
        onClose: () => {
          Haptics.tap();
          this.onClose();
        }
      })

      Scroll() {
        Column({ space: Tokens.section }) {
          Text(tr('codex_dirs_summary'))
            .fontSize(Tokens.typeSize('secondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .width('100%')

          if (!this.state.live && !this.loading) {
            Row({ space: Tokens.gap }) {
              SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill'))
                .fontSize('15vp')
                .fontColor([Colors.working])
                .accessibilityLevel('no')
              Text(tr('codex_dirs_offline_cached'))
                .fontSize(Tokens.typeSize('caption', this.isCompact))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
            }
            .width('100%')
            .padding(Tokens.inset)
            .backgroundColor(Colors.sheetCard)
            .borderRadius(PhoneStyle.cardRadius)
            .id('codex_dirs.offline_banner')
          }

          if (this.error) {
            Column({ space: Tokens.gap }) {
              Text(this.error.startsWith('codex_dirs_') || this.error === 'failed' ? tr(this.error) : this.error)
                .fontSize(Tokens.typeSize('secondary', this.isCompact))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.danger)
                .width('100%')
              Button(tr('retry'), { buttonStyle: ButtonStyleMode.TEXTUAL })
                .fontSize(Tokens.typeSize('buttonSecondary', this.isCompact))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.link)
                .constraintSize({ minHeight: Tokens.touch })
                .onClick(() => {
                  Haptics.tap();
                  void this.loadDirs();
                })
                .id('codex_dirs.retry')
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .padding(Tokens.inset)
            .backgroundColor(Colors.sheetCard)
            .borderRadius(PhoneStyle.cardRadius)
            .id('codex_dirs.error')
          }

          if (this.loading && this.state.dirs.length === 0) {
            Row({ space: Tokens.gap }) {
              LoadingProgress().width(Tokens.touch / 2).height(Tokens.touch / 2).color(Colors.secondary)
              Text(tr('loading'))
                .fontSize(Tokens.typeSize('secondary', this.isCompact))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.secondary)
            }
            .width('100%')
            .padding(Tokens.inset)
            .id('codex_dirs.loading')
          }

          Column({ space: Tokens.gap }) {
            Text(tr('codex_dirs_discovered_heading'))
              .fontSize(Tokens.typeSize('caption', this.isCompact))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.secondary)
              .width('100%')

            if (this.state.dirs.length === 0 && !this.loading) {
              Text(tr('codex_dirs_empty'))
                .fontSize(Tokens.typeSize('secondary', this.isCompact))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.secondary)
                .padding(Tokens.inset)
                .width('100%')
                .backgroundColor(Colors.sheetCard)
                .borderRadius(PhoneStyle.cardRadius)
            } else {
              Column({ space: Tokens.spaceS }) {
                ForEach(this.state.dirs, (entry: CodexDirEntry, idx: number) => {
                  Column({ space: Tokens.spaceXs }) {
                    Flex({
                      wrap: FlexWrap.Wrap,
                      alignItems: ItemAlign.Center,
                      alignContent: FlexAlign.Center,
                      justifyContent: FlexAlign.SpaceBetween,
                      space: { main: LengthMetrics.vp(Tokens.gap), cross: LengthMetrics.vp(Tokens.spaceXs) }
                    }) {
                      Column({ space: 2 }) {
                        Text(entry.path)
                          .fontFamily('monospace')
                          .fontSize(Tokens.typeSize('bodyUi', this.isCompact))
                          .minFontScale(Tokens.typeMinScale('bodyUi'))
                          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                          .fontWeight(FontWeight.Medium)
                          .fontColor(entry.blocked ? Colors.secondary : Colors.ink)
                          .maxLines(2)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                        Text(this.dirMetricsText(entry))
                          .fontSize(Tokens.typeSize('caption', this.isCompact))
                          .minFontScale(Tokens.typeMinScale('caption'))
                          .maxFontScale(Tokens.typeMaxScale('caption'))
                          .fontColor(Colors.secondary)
                      }
                      .alignItems(HorizontalAlign.Start)
                      .flexGrow(1)
                      .flexShrink(1)

                      if (entry.isDefault) {
                        PersonaStatusPill({ label: tr('codex_dirs_default_badge'), tone: 'neutral' })
                      } else if (this.canEdit) {
                        Button(tr(entry.blocked ? 'codex_dirs_unblock' : 'codex_dirs_block'), { type: ButtonType.Capsule })
                          .attributeModifier(entry.blocked ? ButtonStyles.secondary : ButtonStyles.primary)
                          .fontSize(Tokens.typeSize('caption', this.isCompact))
                          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                          .constraintSize({ minHeight: Tokens.touch })
                          .enabled(!this.saving)
                          .onClick(() => this.handleToggleEntry(entry))
                          .id('codex_dirs.row.toggle.' + String(idx))
                      } else if (entry.blocked) {
                        PersonaStatusPill({ label: tr('codex_dirs_blocked_badge'), tone: 'danger' })
                      }
                    }
                    .width('100%')

                    if (entry.blocked && entry.blockedBy) {
                      Text(tr('codex_dirs_blocked_by').replace('{pattern}', entry.blockedBy))
                        .fontFamily('monospace')
                        .fontSize(Tokens.typeSize('label', this.isCompact))
                        .minFontScale(Tokens.typeMinScale('label'))
                        .maxFontScale(Tokens.typeMaxScale('label'))
                        .fontColor(Colors.danger)
                        .width('100%')
                    }
                    if (entry.isDefault) {
                      Text(tr('codex_dirs_default_note'))
                        .fontSize(Tokens.typeSize('label', this.isCompact))
                        .minFontScale(Tokens.typeMinScale('label'))
                        .maxFontScale(Tokens.typeMaxScale('label'))
                        .fontColor(Colors.tertiary)
                        .width('100%')
                    }
                  }
                  .width('100%')
                  .padding(Tokens.inset)
                  .backgroundColor(Colors.sheetCard)
                  .borderRadius(PhoneStyle.cardRadius)
                  .id('codex_dirs.row.' + String(idx))
                }, (entry: CodexDirEntry, idx: number) => String(idx) + ':' + entry.path + ':' + (entry.blocked ? '1' : '0') + ':' + entry.blockedBy)
              }
              .width('100%')
            }
          }
          .width('100%')

          if (this.canEdit) {
            Column({ space: Tokens.gap }) {
              Text(tr('codex_dirs_add_heading'))
                .fontSize(Tokens.typeSize('caption', this.isCompact))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.secondary)
                .width('100%')

              Row({ space: Tokens.gap }) {
                TextInput({ text: this.patternDraft, placeholder: tr('codex_dirs_pattern_placeholder') })
                  .layoutWeight(1)
                  .fontFamily('monospace')
                  .fontSize(Tokens.typeSize('bodyUi', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .constraintSize({ minHeight: Tokens.touch })
                  .padding({ left: Tokens.inset, right: Tokens.inset })
                  .backgroundColor(Colors.sheetCard)
                  .borderRadius(Tokens.radiusControl)
                  .onChange((value: string) => {
                    this.patternDraft = value;
                    if (this.error) this.error = '';
                  })
                  .onSubmit(() => this.handleAddPattern())
                  .id('codex_dirs.pattern_input')

                Button(tr('codex_dirs_add_action'), { type: ButtonType.Capsule })
                  .attributeModifier(ButtonStyles.primary)
                  .fontSize(Tokens.typeSize('buttonPrimary', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                  .constraintSize({ minHeight: Tokens.touch })
                  .enabled(!this.saving && !!this.patternDraft.trim() && !this.draftProblem())
                  .onClick(() => this.handleAddPattern())
                  .id('codex_dirs.add_button')
              }
              .width('100%')

              if (this.draftProblem()) {
                Text(this.draftProblem())
                  .fontSize(Tokens.typeSize('caption', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.danger)
                  .width('100%')
                  .id('codex_dirs.pattern_error')
              } else {
                Text(tr('codex_dirs_pattern_hint'))
                  .fontSize(Tokens.typeSize('label', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondary)
                  .width('100%')
              }
            }
            .width('100%')
          }

          if (this.state.blocked.length > 0) {
            Column({ space: Tokens.gap }) {
              Text(tr('codex_dirs_rules_heading'))
                .fontSize(Tokens.typeSize('caption', this.isCompact))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.secondary)
                .width('100%')

              Column({ space: Tokens.spaceS }) {
                ForEach(this.ruleRows(), (rule: BlockedCodexDirsRuleRow, idx: number) => {
                  Row({ space: Tokens.gap }) {
                    Column({ space: 2 }) {
                      Text(rule.pattern)
                        .fontFamily('monospace')
                        .fontSize(Tokens.typeSize('bodyUi', this.isCompact))
                        .minFontScale(Tokens.typeMinScale('bodyUi'))
                        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                        .fontColor(Colors.ink)
                        .maxLines(2)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                      if (rule.matchedCount > 0) {
                        Text(tr('codex_dirs_rule_matches').replace('{count}', String(rule.matchedCount)))
                          .fontSize(Tokens.typeSize('label', this.isCompact))
                          .minFontScale(Tokens.typeMinScale('label'))
                          .maxFontScale(Tokens.typeMaxScale('label'))
                          .fontColor(Colors.secondary)
                      }
                    }
                    .alignItems(HorizontalAlign.Start)
                    .layoutWeight(1)

                    if (this.canEdit) {
                      Button({ type: ButtonType.Circle }) {
                        SymbolGlyph($r('sys.symbol.trash'))
                          .fontSize('15vp')
                          .fontColor([Colors.danger])
                      }
                      .width(Tokens.touch)
                      .height(Tokens.touch)
                      .backgroundColor(Color.Transparent)
                      .accessibilityText(tr('remove') + ' ' + rule.pattern)
                      .enabled(!this.saving)
                      .onClick(() => this.handleRemovePattern(rule.pattern))
                      .id('codex_dirs.rule.remove.' + String(idx))
                    }
                  }
                  .width('100%')
                  .padding(Tokens.inset)
                  .backgroundColor(Colors.sheetCard)
                  .borderRadius(PhoneStyle.cardRadius)
                }, (rule: BlockedCodexDirsRuleRow, idx: number) => String(idx) + ':' + rule.pattern + ':' + String(rule.matchedCount))
              }
              .width('100%')
            }
            .width('100%')
          }
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.section })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.Top)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .onAreaChange((_old: Area, area: Area) => {
      const w = Number(area.width);
      if (Number.isFinite(w) && w > 0 && Math.abs(w - this.paneWidth) > 0.5) this.paneWidth = w;
    })
    .id('codex_dirs.sheet')
  }
}
