import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneSectionTitle, PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import {
  extractUrlHost,
  formatQuotaAmount,
  GroupedLaunchersDirectory,
  groupLaunchersForDirectory,
  isManagedLauncher,
  LauncherCheck,
  LauncherQuotaAnswer,
  LauncherQuotaPool,
  LauncherQuotaUsage,
  LauncherQuotaWindow,
  LauncherSync,
  launcherTitle,
  LauncherView,
  parseLauncherCheck,
  parseLauncherQuota,
  parseLauncherSyncList,
  parseLauncherView,
  RcFileLauncherGroup
} from '../core/ProviderWizard';
import { AdminWorkspace } from '../models/AdminWorkspace';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { ProviderWizardSheet } from './ProviderWizardSheet';

@ComponentV2
export struct ModelLaunchersDirectory {
  @Require @Param model: ClientModel;
  @Require @Param workspace: AdminWorkspace;
  @Event onRefresh: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private query: string = '';
  @Local private showHidden: boolean = false;
  @Local private wizardOpen: boolean = false;
  @Local private wizardExisting: LauncherView | undefined = undefined;
  @Local private detailOpen: boolean = false;
  @Local private detailName: string = '';
  @Local private quotaLoading: boolean = false;
  @Local private quotaAnswer: LauncherQuotaAnswer | undefined = undefined;
  @Local private checkLoading: boolean = false;
  @Local private checkResult: LauncherCheck | undefined = undefined;
  @Local private showSourceDefinition: boolean = false;
  @Local private confirmDelete: boolean = false;

  private machineNameMap(): Record<string, string> {
    const out: Record<string, string> = {};
    for (const row of this.workspace.machineRows) {
      out[row.id] = row.title || row.id;
    }
    for (const syncRow of this.syncItems()) {
      if (syncRow.name && !out[syncRow.machine]) out[syncRow.machine] = syncRow.name;
    }
    return out;
  }

  private machineName(id: string): string {
    return this.machineNameMap()[id] || id;
  }

  private parsedLaunchers(): LauncherView[] {
    return this.workspace.launchers
      .map((row: Record<string, Object>): LauncherView | undefined => parseLauncherView(row))
      .filter((l: LauncherView | undefined): boolean => l !== undefined) as LauncherView[];
  }

  private grouped(): GroupedLaunchersDirectory {
    return groupLaunchersForDirectory(this.parsedLaunchers(), this.query, this.machineNameMap());
  }

  private syncItems(): LauncherSync[] {
    return parseLauncherSyncList(this.workspace.launchersSync as Object);
  }

  private detailLauncher(): LauncherView | undefined {
    if (!this.detailName) return undefined;
    const fromDetail = Wire.text(this.workspace.launcherDetail, 'name') === this.detailName
      ? parseLauncherView(this.workspace.launcherDetail)
      : undefined;
    const fromList = this.parsedLaunchers().find((l: LauncherView): boolean => l.name === this.detailName);
    return fromDetail || fromList;
  }

  private syncSummary(s: LauncherSync): string {
    if (s.state === 'ok') {
      return s.rc_file ? tr('pw_dir_synced') + ' · ' + s.rc_file : tr('pw_dir_synced');
    }
    if (s.state === 'offline') return tr('pw_dir_offline');
    if (s.state === 'timeout') return tr('pw_dir_timeout');
    return tr('pw_dir_error') + (s.error ? ': ' + s.error : '');
  }

  private openDetail(l: LauncherView): void {
    this.detailName = l.name;
    this.checkResult = undefined;
    this.quotaAnswer = undefined;
    this.showSourceDefinition = false;
    this.confirmDelete = false;
    this.workspace.selectLauncher(l.name);
    this.workspace.reloadLauncherDetail(l.name).catch(() => undefined);
    this.detailOpen = true;
    if (l.kind !== 'api') {
      this.loadQuota(l.name, false).catch(() => undefined);
    }
  }

  private async loadQuota(name: string, refresh: boolean): Promise<void> {
    if (this.quotaLoading) return;
    this.quotaLoading = true;
    try {
      const raw = await this.workspace.loadLauncherQuota(this.workspace.capture(), name, refresh);
      if (raw) {
        this.quotaAnswer = parseLauncherQuota(raw);
      }
    } finally {
      this.quotaLoading = false;
    }
  }

  private async runCheck(name: string): Promise<void> {
    if (this.checkLoading) return;
    this.checkLoading = true;
    try {
      const machine = this.workspace.selectedMachine;
      const path = '/api/v1/launchers/' + encodeURIComponent(name) + '/check' +
        (machine ? '?machine=' + encodeURIComponent(machine) : '');
      const ok = await this.workspace.checkLauncher(this.workspace.capture(path), name);
      if (ok) {
        this.checkResult = parseLauncherCheck(this.workspace.healthResult);
      }
    } finally {
      this.checkLoading = false;
    }
  }

  private async restore(name: string): Promise<void> {
    const path = '/api/v1/launchers/' + encodeURIComponent(name) + '/restore';
    const ok = await this.workspace.restoreLauncher(this.workspace.capture(path), name);
    if (ok) {
      Haptics.success();
      toastCenter.success(tr('pw_dir_unhide'));
      this.detailOpen = false;
      this.onRefresh();
    } else {
      Haptics.error();
    }
  }

  private async deleteOrHide(l: LauncherView): Promise<void> {
    const path = '/api/v1/launchers/' + encodeURIComponent(l.name);
    const ok = await this.workspace.deleteLauncher(this.workspace.capture(path), l.name);
    if (ok) {
      Haptics.success();
      this.detailOpen = false;
      this.onRefresh();
    } else {
      Haptics.error();
    }
  }

  @Builder private launcherRowCard(l: LauncherView) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: Tokens.spaceM }) {
        Column({ space: Tokens.spaceXxs }) {
          Row({ space: Tokens.spaceS }) {
            Text(launcherTitle(l))
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            if (isManagedLauncher(l)) {
              PersonaStatusPill({ tone: 'ai', label: 'Persona' })
            }
            if ((l.stale || []).length > 0) {
              PersonaStatusPill({ tone: 'needs', label: tr('pw_dir_not_updated') })
            }
          }.width('100%')

          if (l.model || extractUrlHost(l.base_url)) {
            Text([l.model || '', extractUrlHost(l.base_url)].filter((s: string): boolean => !!s).join(' · '))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }

          if ((l.machines || []).length > 0) {
            Text((l.machines || []).map((id: string): string => this.machineName(id)).join(', '))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .maxLines(1)
          }
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)

        if (l.hidden === true) {
          Button(tr('pw_dir_unhide'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.secondary)
            .onClick(() => {
              Haptics.tap();
              this.restore(l.name).catch(() => undefined);
            })
        } else {
          SymbolGlyph(Symbols.expand).fontSize('14vp').fontColor([Colors.secondary])
        }
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.touch })
      .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })
    }
    .buttonStyle(ButtonStyleMode.TEXTUAL)
    .backgroundColor(Color.Transparent)
    .width('100%')
    .onClick(() => {
      Haptics.tap();
      this.openDetail(l);
    })
    .id('launcher.row.' + l.name)
  }

  @Builder private wizardSheetBuilder() {
    ProviderWizardSheet({
      model: this.model,
      workspace: this.workspace,
      existing: this.wizardExisting,
      initialStep: this.wizardExisting ? 'connect' : 'pick',
      onSaved: () => {
        this.onRefresh();
      },
      onClose: () => {
        this.wizardOpen = false;
        this.wizardExisting = undefined;
      }
    })
  }

  @Builder private quotaWindowRow(w: LauncherQuotaWindow) {
    Column({ space: 4 }) {
      Row({ space: Tokens.spaceS }) {
        Text(w.label).fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).fontColor(Colors.ink).layoutWeight(1)
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        Text(formatQuotaAmount(w))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(w.exhausted === true ? Colors.danger : Colors.secondary)
      }.width('100%')
      if (w.used_ratio !== undefined) {
        Progress({ value: Math.min(Math.max(w.used_ratio * 100, 0), 100), total: 100, type: ProgressType.Linear })
          .color(w.exhausted === true || w.used_ratio >= 0.9 ? Colors.danger : w.used_ratio >= 0.7 ? Colors.needs : Colors.action)
          .width('100%')
      }
    }.width('100%')
  }

  @Builder private detailSheetBuilder() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: this.detailLauncher() ? launcherTitle(this.detailLauncher()!) : this.detailName,
        leadingMark: 'navigationClose',
        trailingLabel: this.detailLauncher() && isManagedLauncher(this.detailLauncher()!) ? tr('mp_edit') : '',
        trailingIdentity: 'launcher.detail.edit',
        showDivider: true,
        onClose: () => { this.detailOpen = false; },
        onTrailing: () => {
          const l = this.detailLauncher();
          if (!l || !isManagedLauncher(l)) return;
          this.detailOpen = false;
          this.wizardExisting = l;
          this.wizardOpen = true;
        }
      })

      if (this.detailLauncher()) {
        Scroll() {
          Column({ space: Tokens.spaceM }) {
            // Core info card
            Column({ space: Tokens.spaceS }) {
              Text(isManagedLauncher(this.detailLauncher()!) ? tr('pw_dir_managed') : this.detailLauncher()!.source)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
              if (this.detailLauncher()!.base_url) {
                Text(this.detailLauncher()!.base_url!)
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontFamily('monospace')
                  .fontColor(Colors.ink)
              }
              if (this.detailLauncher()!.model) {
                Text(tr('pw_default_model') + ': ' + this.detailLauncher()!.model!)
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontFamily('monospace')
                  .fontColor(Colors.ink)
              }
              if ((this.detailLauncher()!.machines || []).length > 0) {
                Text(tr('pw_dir_computers') + ': ' + (this.detailLauncher()!.machines || []).map((id: string): string => this.machineName(id)).join(', '))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
              }
            }
            .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
            .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)

            // Quota card
            if (this.detailLauncher()!.kind !== 'api' && !this.quotaAnswer?.unsupported) {
              PersonaSectionLabel({ text: this.quotaAnswer?.quota ? (tr('pw_dir_quota') + ' · ' + (this.quotaAnswer.quota.gateway_name || this.quotaAnswer.quota.gateway)) : tr('pw_dir_quota') })
              Column({ space: Tokens.spaceS }) {
                if (this.quotaLoading && !this.quotaAnswer) {
                  LoadingProgress().width(24).height(24)
                } else if (this.quotaAnswer?.quota) {
                  ForEach((this.quotaAnswer.quota.budget || []).slice(), (w: LauncherQuotaWindow) => {
                    this.quotaWindowRow(w)
                  }, (w: LauncherQuotaWindow) => w.label)
                  ForEach((this.quotaAnswer.quota.pools || []).slice(), (pool: LauncherQuotaPool) => {
                    Column({ space: Tokens.spaceXs }) {
                      Row({ space: Tokens.spaceS }) {
                        Text(pool.name).fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab)).fontWeight(FontWeight.Medium).fontColor(Colors.ink).layoutWeight(1)
                        .minFontScale(Tokens.typeMinScale('secondary'))
                        .maxFontScale(Tokens.typeMaxScale('secondary'))
                        if (pool.detail) {
                          Text(pool.detail).fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).fontColor(Colors.secondary)
                          .minFontScale(Tokens.typeMinScale('caption'))
                          .maxFontScale(Tokens.typeMaxScale('caption'))
                        }
                      }.width('100%')
                      ForEach((pool.windows || []).slice(), (w: LauncherQuotaWindow) => {
                        this.quotaWindowRow(w)
                      }, (w: LauncherQuotaWindow) => w.label)
                    }.width('100%')
                  }, (pool: LauncherQuotaPool) => pool.name)
                  ForEach((this.quotaAnswer.quota.usage || []).slice(), (u: LauncherQuotaUsage) => {
                    Text(u.label + ': ' + String(u.requests) + ' req · ' + String(u.tokens) + ' tokens' + (u.cost_usd !== undefined ? ' · $' + u.cost_usd.toFixed(2) : ''))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                  }, (u: LauncherQuotaUsage) => u.label)
                } else if (this.quotaAnswer?.error) {
                  Text(this.quotaAnswer.error).fontSize(Tokens.typeSize('caption', this.env.isCompactSlab)).fontColor(Colors.secondary)
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                }
              }
              .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
              .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
            }

            // Availability check
            if (this.detailLauncher()!.kind !== 'api') {
              Column({ space: Tokens.spaceS }) {
                Button(this.checkLoading ? '...' : tr('pw_dir_check'), { type: ButtonType.Capsule })
                  .attributeModifier(ButtonStyles.secondary)
                  .width('100%')
                  .enabled(!this.checkLoading)
                  .onClick(() => {
                    Haptics.tap();
                    this.runCheck(this.detailLauncher()!.name).catch(() => undefined);
                  })
                  .id('launcher.detail.check')

                if (this.checkResult) {
                  Text((this.checkResult.ok ? tr('pw_connected') : tr('pw_connection_failed')) +
                    (this.checkResult.model ? ' · ' + this.checkResult.model : '') +
                    (this.checkResult.error ? ' · ' + this.checkResult.error : ''))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(this.checkResult.ok ? Colors.positive : Colors.danger)
                }
              }
              .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
              .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
            }

            // Masked source disclosure
            if (this.detailLauncher()!.definitions && Object.keys(this.detailLauncher()!.definitions!).length > 0) {
              Column({ space: Tokens.spaceS }) {
                Button(tr('pw_dir_source_disclosure'), { buttonStyle: ButtonStyleMode.TEXTUAL })
                  .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                  .width('100%')
                  .onClick(() => {
                    Haptics.tap();
                    this.showSourceDefinition = !this.showSourceDefinition;
                  })
                if (this.showSourceDefinition) {
                  ForEach(Object.keys(this.detailLauncher()!.definitions!).sort(), (machineId: string) => {
                    Column({ space: 4 }) {
                      Text(this.machineName(machineId))
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .fontWeight(FontWeight.Medium)
                        .fontColor(Colors.secondary)
                      Text(this.detailLauncher()!.definitions![machineId])
                        .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('codeBlock'))
                        .maxFontScale(Tokens.typeMaxScale('codeBlock'))
                        .fontFamily('monospace')
                        .fontColor(Colors.ink)
                        .copyOption(CopyOptions.LocalDevice)
                    }.width('100%').alignItems(HorizontalAlign.Start)
                  }, (machineId: string) => machineId)
                  Text(tr('pw_dir_source_masked_hint'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                }
              }
              .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
              .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
            }

            // Restore / Hide / Delete
            Column({ space: Tokens.spaceS }) {
              if (this.detailLauncher()!.hidden === true) {
                Button(tr('pw_dir_unhide'), { type: ButtonType.Capsule })
                  .attributeModifier(ButtonStyles.primary)
                  .width('100%')
                  .onClick(() => {
                    Haptics.tap();
                    this.restore(this.detailLauncher()!.name).catch(() => undefined);
                  })
                  .id('launcher.detail.restore')
              } else if (this.detailLauncher()!.source !== 'builtin') {
                if (isManagedLauncher(this.detailLauncher()!) && this.confirmDelete) {
                  Text(tr('pw_dir_delete_confirm'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.danger)
                  Row({ space: Tokens.spaceS }) {
                    Button(tr('pw_dir_delete'), { type: ButtonType.Capsule })
                      .attributeModifier(ButtonStyles.primary)
                      .backgroundColor(Colors.danger)
                      .layoutWeight(1)
                      .onClick(() => {
                        Haptics.tap();
                        this.confirmDelete = false;
                        this.deleteOrHide(this.detailLauncher()!).catch(() => undefined);
                      })
                    Button(tr('cancel'), { type: ButtonType.Capsule })
                      .attributeModifier(ButtonStyles.secondary)
                      .layoutWeight(1)
                      .onClick(() => {
                        Haptics.tap();
                        this.confirmDelete = false;
                      })
                  }.width('100%')
                } else {
                  Button(isManagedLauncher(this.detailLauncher()!) ? tr('pw_dir_delete') : tr('pw_dir_hide'), { type: ButtonType.Capsule })
                    .attributeModifier(ButtonStyles.secondary)
                    .fontColor(isManagedLauncher(this.detailLauncher()!) ? Colors.danger : Colors.ink)
                    .width('100%')
                    .onClick(() => {
                      Haptics.tap();
                      if (isManagedLauncher(this.detailLauncher()!)) {
                        this.confirmDelete = true;
                      } else {
                        this.deleteOrHide(this.detailLauncher()!).catch(() => undefined);
                      }
                    })
                    .id('launcher.detail.delete')
                }
              }
            }.width('100%')
          }.width('100%').padding(Tokens.spaceL)
        }.layoutWeight(1).width('100%')
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('launcher.detail')
  }

  build() {
    Column() {
      Column({ space: Tokens.spaceM }) {
      // Search + Add Provider bar
      Row({ space: Tokens.spaceS }) {
        TextInput({ text: this.query, placeholder: tr('pw_dir_search_placeholder') })
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .constraintSize({ minHeight: Tokens.controlTouch })
          .layoutWeight(1)
          .onChange((v: string) => { this.query = v; })
          .id('launchers.search')

        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(Symbols.plus).fontSize(Tokens.symbolFont).fontColor([Colors.onAction])
        }
        .attributeModifier(ButtonStyles.iconPrimary)
        .accessibilityText(tr('pw_add_provider'))
        .onClick(() => {
          Haptics.tap();
          this.wizardExisting = undefined;
          this.wizardOpen = true;
        })
        .id('launchers.add')
      }.width('100%')

      if (this.query.trim().length > 0 && this.grouped().totalMatched === 0) {
        Text(tr('pw_dir_no_matches'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .padding(Tokens.spaceM)
      }

      // Managed by Persona
      if (this.query.trim().length === 0 || this.grouped().managed.length > 0) {
        PhoneSectionTitle({ text: tr('pw_dir_managed'), trailing: String(this.grouped().managed.length) })
        Column({ space: 0 }) {
          if (this.grouped().managed.length === 0) {
            Text(tr('pw_dir_managed_empty'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
              .padding(Tokens.spaceL)
          } else {
            ForEach(this.grouped().managed, (l: LauncherView, idx: number) => {
              this.launcherRowCard(l)
              if (idx < this.grouped().managed.length - 1) {
                Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              }
            }, (l: LauncherView) => l.name)
          }
        }
        .width('100%').backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius).clip(true)
      }

      // From rc files (~/.zshrc, ~/.bashrc)
      ForEach(this.grouped().rcFiles, (group: RcFileLauncherGroup) => {
        Column({ space: Tokens.spaceXs }) {
          PhoneSectionTitle({ text: tr('pw_dir_from_file').replace('{file}', group.file), trailing: String(group.items.length) })
          Column({ space: 0 }) {
            ForEach(group.items, (l: LauncherView, idx: number) => {
              this.launcherRowCard(l)
              if (idx < group.items.length - 1) {
                Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              }
            }, (l: LauncherView) => l.name)
          }
          .width('100%').backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius).clip(true)
        }.width('100%').alignItems(HorizontalAlign.Start)
      }, (group: RcFileLauncherGroup) => group.file)

      // From PATH
      if (this.grouped().onPath.length > 0) {
        PhoneSectionTitle({ text: tr('pw_dir_from_path'), trailing: String(this.grouped().onPath.length) })
        Column({ space: 0 }) {
          ForEach(this.grouped().onPath, (l: LauncherView, idx: number) => {
            this.launcherRowCard(l)
            if (idx < this.grouped().onPath.length - 1) {
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
            }
          }, (l: LauncherView) => l.name)
        }
        .width('100%').backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius).clip(true)
      }

      // Built-in
      if (this.grouped().builtin.length > 0) {
        PhoneSectionTitle({ text: tr('pw_dir_builtin'), trailing: String(this.grouped().builtin.length) })
        Column({ space: 0 }) {
          ForEach(this.grouped().builtin, (l: LauncherView) => {
            ForEach((l.machines || []).slice(), (machineId: string, idx: number) => {
              Column({ space: 2 }) {
                Text('Built-in claude · ' + this.machineName(machineId))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                if (l.versions && l.versions[machineId]) {
                  Text('Claude Code ' + l.versions[machineId])
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                }
              }
              .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
              if (idx < (l.machines || []).length - 1) {
                Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              }
            }, (machineId: string) => l.name + ':' + machineId)
          }, (l: LauncherView) => l.name)
        }
        .width('100%').backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius).clip(true)
      }

      // Hidden
      if (this.grouped().hidden.length > 0) {
        Button({ type: ButtonType.Normal }) {
          Row({ space: Tokens.spaceS }) {
            Text(tr('pw_dir_hidden') + ' (' + String(this.grouped().hidden.length) + ')')
              .fontSize(Tokens.typeSize('sectionHeader', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('sectionHeader'))
              .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
              .fontWeight(600)
              .fontColor(Colors.secondary)
              .layoutWeight(1)
            SymbolGlyph((this.showHidden || this.query.trim().length > 0) ? Symbols.down : Symbols.expand)
              .fontSize('14vp')
              .fontColor([Colors.secondary])
          }.width('100%').padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceS, bottom: Tokens.spaceS })
        }
        .buttonStyle(ButtonStyleMode.TEXTUAL)
        .backgroundColor(Color.Transparent)
        .width('100%')
        .enabled(this.query.trim().length === 0)
        .onClick(() => {
          Haptics.tap();
          this.showHidden = !this.showHidden;
        })
        .id('launchers.hidden.toggle')

        if (this.showHidden || this.query.trim().length > 0) {
          Column({ space: 0 }) {
            ForEach(this.grouped().hidden, (l: LauncherView, idx: number) => {
              this.launcherRowCard(l)
              if (idx < this.grouped().hidden.length - 1) {
                Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              }
            }, (l: LauncherView) => l.name)
          }
          .width('100%').backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius).clip(true)
        }
      }

      // Computers sync status cards
      if (this.syncItems().length > 0 && this.query.trim().length === 0) {
        PhoneSectionTitle({ text: tr('pw_dir_computers'), trailing: String(this.syncItems().length) })
        Column({ space: 0 }) {
          ForEach(this.syncItems(), (s: LauncherSync, idx: number) => {
            Row({ space: Tokens.spaceM }) {
              SymbolGlyph(s.state === 'ok' ? $r('sys.symbol.checkmark_circle_fill') : $r('sys.symbol.exclamationmark_circle'))
                .fontSize('18vp')
                .fontColor([s.state === 'ok' ? Colors.positive : s.state === 'error' ? Colors.danger : Colors.needs])
              Column({ space: 2 }) {
                Text(s.name || this.machineName(s.machine))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontColor(Colors.ink)
                Text(this.syncSummary(s))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
              }.alignItems(HorizontalAlign.Start).layoutWeight(1)
            }
            .width('100%').padding(Tokens.spaceL)
            if (idx < this.syncItems().length - 1) {
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
            }
          }, (s: LauncherSync) => s.machine)
        }
        .width('100%').backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius).clip(true)
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .bindSheet($$this.detailOpen, this.detailSheetBuilder(), {
      height: SheetSize.LARGE,
      showClose: false,
      onWillDismiss: (dismiss: DismissSheetAction) => { dismiss.dismiss(); }
    })
    }
    .width('100%')
    .bindSheet($$this.wizardOpen, this.wizardSheetBuilder(), {
      height: SheetSize.LARGE,
      showClose: false,
      onWillDismiss: (dismiss: DismissSheetAction) => { dismiss.dismiss(); }
    })
  }
}
