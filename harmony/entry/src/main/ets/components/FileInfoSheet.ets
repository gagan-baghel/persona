import { pasteboard } from '@kit.BasicServicesKit';
import {
  FileInfoData,
  formatDetailedFileSize,
  isWritableFileFolder,
  modeChangeSummaryWords,
  octalPermissions,
  parentFilePath,
  PermissionClassRow,
  permissionMatrix,
  permissionSummaryWords,
  PermissionSummaryLabels,
  symbolicPermissions,
  tildeFilePath,
  togglePermissionMatrixBit
} from '../core/FilePermissions';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { IconActions } from '../design/IconActions';
import { PersonaSectionLabel, PersonaSheetHeader } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { SessionWorkspace, WorkspaceEntry } from '../models/SessionWorkspace';
import { Wire } from '../models/Wire';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/**
 * File Info & POSIX Permissions sheet aligned with
 * `apple/Persona/Views/Session/FileInfoSheet.swift` and `FilePermissionsSheet.swift`.
 */
@ComponentV2
export struct FileInfoSheet {
  @Require @Param model: ClientModel;
  @Require @Param workspace: SessionWorkspace;
  @Require @Param entry: WorkspaceEntry;
  @Event onGoToRealLocation: (path: string, isDirectory: boolean) => void = (_path: string, _isDir: boolean) => {};
  @Event onClose: () => void = () => {};

  @Local private info: FileInfoData | undefined = undefined;
  @Local private loading: boolean = true;
  @Local private error: string = '';
  @Local private editingPermissions: boolean = false;
  @Local private originalMode: number = 0;
  @Local private draftMode: number = 0;
  @Local private hasMode: boolean = false;
  @Local private savingMode: boolean = false;
  @Local private mounted: boolean = true;
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private paneWidth: number = 0;

  @Computed get isCompact(): boolean { return this.env.isCompactSlab || Tokens.isCompactWidth(this.paneWidth); }

  aboutToAppear(): void {
    this.mounted = true;
    void this.loadInfo();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.loading = false;
    this.savingMode = false;
  }

  private async loadInfo(): Promise<void> {
    const targetPath = this.entry.path;
    this.loading = true;
    this.error = '';
    try {
      const data = await this.workspace.statFileInfo(targetPath);
      if (!this.mounted || this.entry.path !== targetPath) return;
      this.info = data;
      if (data && data.mode !== undefined) {
        this.hasMode = true;
        this.originalMode = data.mode & 0o777;
        this.draftMode = data.mode & 0o777;
      } else {
        this.hasMode = false;
      }
    } catch (err) {
      if (!this.mounted || this.entry.path !== targetPath) return;
      const msg = err instanceof Error ? err.message : 'failed';
      this.error = trError(msg);
    } finally {
      if (this.mounted && this.entry.path === targetPath) {
        this.loading = false;
      }
    }
  }

  private machineHome(): string {
    const machineId = this.workspace.currentMachineId();
    const machine = this.model.machines.find((row) => row.id === machineId);
    return machine ? String(machine.data()['home'] || '') : '';
  }

  private isWindows(): boolean {
    const machineId = this.workspace.currentMachineId();
    const machine = this.model.machines.find((row) => row.id === machineId);
    const os = machine ? String(machine.data()['os'] || '').toLowerCase() : '';
    return os === 'windows';
  }

  private isDirectory(): boolean {
    return this.info ? this.info.kind === 'dir' : this.entry.directory;
  }

  private canEditPermissions(): boolean {
    if (!this.model.connected) return false;
    const selectedData = this.model.selected.data();
    if (Wire.bool(selectedData, 'read_only', Wire.bool(selectedData, 'readonly')) || Wire.text(selectedData, 'read_only_reason')) {
      return false;
    }
    if (this.isWindows()) return false;
    if (this.info?.symlink || this.entry.symlink) return false;
    const features = this.model.features;
    const chmodAllowed = this.model.demo || features.length === 0 || features.includes('file_chmod');
    return chmodAllowed && isWritableFileFolder(parentFilePath(this.entry.path), this.machineHome());
  }

  private kindLabel(): string {
    const base = this.isDirectory() ? tr('file_info_folder') : tr('file');
    if (this.info?.linkBroken || this.entry.linkBroken) return tr('file_info_broken_link');
    if (this.info?.symlink || this.entry.symlink) return tr('file_info_symlink_to').replace('{kind}', base);
    return base;
  }

  private permissionLabels(): PermissionSummaryLabels {
    const labels: PermissionSummaryLabels = {
      owner: tr('file_perm_owner'),
      group: tr('file_perm_group'),
      others: tr('file_perm_others'),
      access: (bits: number): string => {
        const key = (bits & 7) >= 0 && (bits & 7) <= 7 ? `file_perm_access_${bits & 7}` : 'file_perm_access_0';
        return tr(key);
      }
    };
    return labels;
  }

  private copyPath(): void {
    try {
      pasteboard.getSystemPasteboard().setDataSync(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, this.entry.path)
      );
      Haptics.success();
      toastCenter.success(tr('file_info_path_copied'));
    } catch (_) {
      Haptics.error();
      toastCenter.error(tr('failed'));
    }
  }

  private confirmPermissionSave(): void {
    if (!this.hasMode || this.originalMode === this.draftMode || this.savingMode) return;
    const labels = this.permissionLabels();
    const diffWords = modeChangeSummaryWords(this.originalMode, this.draftMode, labels);
    const codeTransition = `${symbolicPermissions(this.originalMode)} (${octalPermissions(this.originalMode)}) → ${symbolicPermissions(this.draftMode)} (${octalPermissions(this.draftMode)})`;
    this.getUIContext().showAlertDialog({
      title: tr('file_perm_confirm_title').replace('{name}', this.entry.name),
      message: `${diffWords}\n${codeTransition}`,
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('file_perm_confirm_action'),
        action: () => { void this.savePermissions(); }
      }
    });
  }

  private async savePermissions(): Promise<void> {
    if (this.savingMode) return;
    const targetPath = this.entry.path;
    this.savingMode = true;
    try {
      const updated = await this.workspace.chmodFile(targetPath, this.draftMode);
      if (!this.mounted || this.entry.path !== targetPath) return;
      this.originalMode = updated & 0o777;
      this.draftMode = updated & 0o777;
      this.editingPermissions = false;
      Haptics.success();
      toastCenter.success(tr('file_perm_changed_toast'));
      await this.loadInfo();
    } catch (err) {
      if (!this.mounted || this.entry.path !== targetPath) return;
      Haptics.error();
      toastCenter.error(trError(err instanceof Error ? err.message : 'failed'));
    } finally {
      if (this.mounted && this.entry.path === targetPath) {
        this.savingMode = false;
      }
    }
  }

  @Builder infoRow(label: string, value: string, mono: boolean = false) {
    Row({ space: Tokens.spaceM }) {
      Text(label)
        .fontSize(Tokens.typeSize('secondary', this.isCompact))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.secondary)
        .maxLines(1)
      Text(value)
        .fontSize(Tokens.typeSize(mono ? 'codeBlock' : 'secondary', this.isCompact))
        .fontFamily(mono ? 'monospace' : undefined)
        .minFontScale(Tokens.typeMinScale(mono ? 'codeBlock' : 'secondary'))
        .maxFontScale(Tokens.typeMaxScale(mono ? 'codeBlock' : 'secondary'))
        .fontFeature(Tokens.tabularNumerals)
        .fontColor(Colors.ink)
        .textAlign(TextAlign.End)
        .layoutWeight(1)
        .maxLines(3)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .copyOption(CopyOptions.LocalDevice)
    }
    .width('100%')
    .constraintSize({ minHeight: Tokens.controlBar })
    .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })
    .alignItems(VerticalAlign.Center)
  }

  @Builder permissionToggleCell(row: number, col: number, active: boolean, label: string) {
    Button({ type: ButtonType.Circle }) {
      if (active) {
        SymbolGlyph(Symbols.check)
          .fontSize(Tokens.interfaceFontVp(14, this.env.fontScale))
          .fontColor([Colors.onAction])
      }
    }
    .width(Tokens.controlCompact)
    .height(Tokens.controlCompact)
    .backgroundColor(active ? Colors.action : Colors.control)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: active ? Color.Transparent : Colors.hairlineGlass,
      radius: Tokens.radiusCapsule
    })
    .responseRegion(ButtonStyles.touchRegion(Tokens.controlCompact))
    .accessibilityText(label)
    .accessibilitySelected(active)
    .onClick(() => {
      Haptics.selection();
      this.draftMode = togglePermissionMatrixBit(this.draftMode, row, col, !active);
    })
    .id(`files.perm.${row}.${col}`)
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('file_info'),
        subtitle: this.entry.name,
        closeIdentity: 'files.info.close',
        showDivider: true,
        onClose: () => this.onClose()
      })

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          Column({ space: Tokens.spaceXs }) {
            Stack({ alignContent: Alignment.Center }) {
              SymbolGlyph(this.isDirectory() ? $r('sys.symbol.folder_fill') : Symbols.document)
                .fontSize(Tokens.interfaceFontVp(24, this.env.fontScale))
                .fontColor([this.isDirectory() ? Colors.link : Colors.secondary])
            }
            .width(Tokens.touch)
            .height(Tokens.touch)
            .borderRadius(Tokens.radiusCard)
            .backgroundColor(this.isDirectory() ? Colors.accentWell : Colors.control)

            Text(this.entry.name)
              .fontSize(Tokens.typeSize('cardTitle', this.isCompact))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(FontWeight.Bold)
              .fontColor(Colors.ink)
              .textAlign(TextAlign.Center)
              .maxLines(3)

            Text(this.kindLabel())
              .fontSize(Tokens.typeSize('caption', this.isCompact))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)

            if (this.loading) {
              LoadingProgress().width(Tokens.controlCompact).height(Tokens.controlCompact)
            }
          }
          .width('100%')
          .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .alignItems(HorizontalAlign.Center)

          if ((this.info?.symlink || this.entry.symlink) && (this.info?.linkTarget || this.entry.linkTarget)) {
            Column({ space: 0 }) {
              PersonaSectionLabel({ text: tr('file_info_link_section') })
              Column({ space: 0 }) {
                this.infoRow(tr('file_info_link_says'), this.info?.linkTarget || this.entry.linkTarget, true)
                if (this.info?.linkBroken || this.entry.linkBroken) {
                  Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
                  Text(tr('file_info_link_missing'))
                    .fontSize(Tokens.typeSize('secondary', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontColor(Colors.danger)
                    .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })
                    .width('100%')
                } else if (this.info?.linkReal) {
                  Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
                  this.infoRow(tr('file_info_link_real'), tildeFilePath(this.info.linkReal, this.machineHome()), true)
                  Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
                  Button({ type: ButtonType.Normal }) {
                    Row({ space: Tokens.spaceS }) {
                      SymbolGlyph(IconActions.symbol('open'))
                        .fontSize(Tokens.symbolFont)
                        .fontColor([Colors.link])
                      Text(tr('file_info_go_real'))
                        .fontSize(Tokens.typeSize('secondary', this.isCompact))
                        .minFontScale(Tokens.typeMinScale('secondary'))
                        .maxFontScale(Tokens.typeMaxScale('secondary'))
                        .fontColor(Colors.link)
                    }
                    .width('100%')
                  }
                  .buttonStyle(ButtonStyleMode.TEXTUAL)
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
                  .onClick(() => {
                    const real = this.info?.linkReal || '';
                    if (real) {
                      this.onClose();
                      this.onGoToRealLocation(real, this.isDirectory());
                    }
                  })
                  .id('files.info.real')
                }
              }
              .width('100%')
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusCard)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusCard })
            }
            .width('100%')
          }

          Column({ space: 0 }) {
            this.infoRow(tr('location'), tildeFilePath(parentFilePath(this.entry.path), this.machineHome()) || '/', true)
            if (this.isDirectory() && this.info?.items !== undefined) {
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              this.infoRow(
                tr('file_info_contents'),
                this.info.itemsMore
                  ? tr('file_info_items_more').replace('{count}', String(this.info.items))
                  : tr('file_info_items_count').replace('{count}', String(this.info.items))
              )
            } else if (!this.isDirectory() && (this.info?.hasSize || this.entry.size >= 0)) {
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              this.infoRow(tr('file_info_size'), formatDetailedFileSize(this.info?.hasSize ? this.info.size : this.entry.size))
            }
            if (this.info?.birthtime) {
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              this.infoRow(tr('file_info_created'), this.info.birthtime)
            }
            if (this.info?.mtime || this.entry.mtime) {
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              this.infoRow(tr('file_info_modified'), this.info?.mtime || this.entry.mtime)
            }
            if (this.info?.ctime) {
              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              this.infoRow(tr('file_info_ctime'), this.info.ctime)
            }
          }
          .width('100%')
          .backgroundColor(Colors.sheetCard)
          .borderRadius(Tokens.radiusCard)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusCard })

          if (!this.isWindows() && this.info && this.info.mode !== undefined) {
            Column({ space: Tokens.spaceXs }) {
              PersonaSectionLabel({ text: tr('file_permissions') })
              Column({ space: 0 }) {
                this.infoRow(tr('file_perm_who'), permissionSummaryWords(this.info.mode, this.permissionLabels()))
                if (this.info.owner) {
                  Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
                  this.infoRow(
                    tr('file_perm_owner'),
                    this.info.group ? `${this.info.owner} (${this.info.group})` : this.info.owner
                  )
                }
                Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
                this.infoRow(
                  tr('file_perm_code'),
                  `${symbolicPermissions(this.info.mode)} · ${octalPermissions(this.info.mode)}`,
                  true
                )

                if (this.canEditPermissions()) {
                  Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
                  if (!this.editingPermissions) {
                    Button({ type: ButtonType.Normal }) {
                      Row({ space: Tokens.spaceS }) {
                        SymbolGlyph(IconActions.symbol('edit'))
                          .fontSize(Tokens.symbolFont)
                          .fontColor([Colors.link])
                        Text(tr('file_perm_change'))
                          .fontSize(Tokens.typeSize('secondary', this.isCompact))
                          .minFontScale(Tokens.typeMinScale('secondary'))
                          .maxFontScale(Tokens.typeMaxScale('secondary'))
                          .fontColor(Colors.link)
                          .layoutWeight(1)
                      }
                      .width('100%')
                    }
                    .buttonStyle(ButtonStyleMode.TEXTUAL)
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
                    .onClick(() => {
                      Haptics.tap();
                      this.editingPermissions = true;
                    })
                    .id('files.info.permissions')
                  } else {
                    Column({ space: Tokens.spaceM }) {
                      Row({ space: Tokens.spaceS }) {
                        Blank().layoutWeight(1)
                        Text(tr('file_perm_col_read'))
                          .fontSize(Tokens.typeSize('sectionHeader', this.isCompact))
                          .minFontScale(Tokens.typeMinScale('sectionHeader'))
                          .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
                          .fontColor(Colors.secondary)
                          .constraintSize({ minWidth: Tokens.controlBar })
                          .textAlign(TextAlign.Center)
                        Text(tr('file_perm_col_write'))
                          .fontSize(Tokens.typeSize('sectionHeader', this.isCompact))
                          .minFontScale(Tokens.typeMinScale('sectionHeader'))
                          .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
                          .fontColor(Colors.secondary)
                          .constraintSize({ minWidth: Tokens.controlBar })
                          .textAlign(TextAlign.Center)
                        Text(tr('file_perm_col_run'))
                          .fontSize(Tokens.typeSize('sectionHeader', this.isCompact))
                          .minFontScale(Tokens.typeMinScale('sectionHeader'))
                          .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
                          .fontColor(Colors.secondary)
                          .constraintSize({ minWidth: Tokens.controlBar })
                          .textAlign(TextAlign.Center)
                      }
                      .width('100%')
                      .constraintSize({ minHeight: 44 })

                      ForEach(
                        permissionMatrix(this.draftMode),
                        (row: PermissionClassRow, rowIndex: number) => {
                          Row({ space: Tokens.spaceS }) {
                            Column({ space: Tokens.spaceXxs }) {
                              Text(tr(row.labelKey))
                                .fontSize(Tokens.typeSize('secondary', this.isCompact))
                                .minFontScale(Tokens.typeMinScale('secondary'))
                                .maxFontScale(Tokens.typeMaxScale('secondary'))
                                .fontColor(Colors.ink)
                              Text(tr(row.accessKey))
                                .fontSize(Tokens.typeSize('label', this.isCompact))
                                .minFontScale(Tokens.typeMinScale('label'))
                                .maxFontScale(Tokens.typeMaxScale('label'))
                                .fontColor(Colors.secondary)
                            }
                            .layoutWeight(1)
                            .alignItems(HorizontalAlign.Start)

                            Row() {
                              this.permissionToggleCell(rowIndex, 0, row.read, `${tr(row.labelKey)}: ${tr('file_perm_col_read')}`)
                            }.constraintSize({ minWidth: Tokens.controlBar }).justifyContent(FlexAlign.Center)

                            Row() {
                              this.permissionToggleCell(rowIndex, 1, row.write, `${tr(row.labelKey)}: ${tr('file_perm_col_write')}`)
                            }.constraintSize({ minWidth: Tokens.controlBar }).justifyContent(FlexAlign.Center)

                            Row() {
                              this.permissionToggleCell(rowIndex, 2, row.run, `${tr(row.labelKey)}: ${tr('file_perm_col_run')}`)
                            }.constraintSize({ minWidth: Tokens.controlBar }).justifyContent(FlexAlign.Center)
                          }
                          .width('100%')
                          .constraintSize({ minHeight: Tokens.controlBar })
                          .alignItems(VerticalAlign.Center)
                        },
                        (row: PermissionClassRow) => row.id
                      )

                      Text(`${symbolicPermissions(this.draftMode)} · ${octalPermissions(this.draftMode)}`)
                        .fontSize(Tokens.typeSize('codeBlock', this.isCompact))
                        .minFontScale(Tokens.typeMinScale('codeBlock'))
                        .maxFontScale(Tokens.typeMaxScale('codeBlock'))
                        .fontFeature(Tokens.tabularNumerals)
                        .fontFamily('monospace')
                        .fontColor(Colors.ink)
                        .width('100%')

                      if (this.originalMode !== this.draftMode) {
                        Text(`${tr('file_perm_before')}: ${symbolicPermissions(this.originalMode)} · ${octalPermissions(this.originalMode)}`)
                          .fontSize(Tokens.typeSize('label', this.isCompact))
                          .minFontScale(Tokens.typeMinScale('label'))
                          .maxFontScale(Tokens.typeMaxScale('label'))
                          .fontFeature(Tokens.tabularNumerals)
                          .fontFamily('monospace')
                          .fontColor(Colors.secondary)
                          .width('100%')
                      }

                      Text(tr('file_perm_run_hint'))
                        .fontSize(Tokens.typeSize('label', this.isCompact))
                        .minFontScale(Tokens.typeMinScale('label'))
                        .maxFontScale(Tokens.typeMaxScale('label'))
                        .fontColor(Colors.secondary)
                        .width('100%')

                      Row({ space: Tokens.spaceS }) {
                        Button(tr('cancel'), { type: ButtonType.Capsule })
                          .layoutWeight(1)
                          .constraintSize({ minHeight: Tokens.controlBar })
                          .fontSize(Tokens.typeSize('buttonSecondary', this.isCompact))
                          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                          .backgroundColor(Colors.control)
                          .fontColor(Colors.ink)
                          .onClick(() => {
                            Haptics.tap();
                            this.draftMode = this.originalMode;
                            this.editingPermissions = false;
                          })
                        Button(tr('save'), { type: ButtonType.Capsule })
                          .layoutWeight(1)
                          .constraintSize({ minHeight: Tokens.controlBar })
                          .fontSize(Tokens.typeSize('buttonPrimary', this.isCompact))
                          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                          .backgroundColor(Colors.action)
                          .fontColor(Colors.onAction)
                          .enabled(this.originalMode !== this.draftMode && !this.savingMode)
                          .onClick(() => this.confirmPermissionSave())
                          .id('files.perm.save')
                      }
                      .width('100%')
                    }
                    .width('100%')
                    .padding(Tokens.spaceL)
                  }
                }
              }
              .width('100%')
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusCard)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusCard })
            }
            .width('100%')
          }

          if (this.error) {
            Text(this.error)
              .fontSize(Tokens.typeSize('caption', this.isCompact))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.danger)
              .width('100%')
          } else if (this.info?.kind === 'missing') {
            Text(tr('file_info_missing'))
              .fontSize(Tokens.typeSize('caption', this.isCompact))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .width('100%')
          }

          Button({ type: ButtonType.Capsule }) {
            Row({ space: Tokens.spaceXs }) {
              SymbolGlyph(IconActions.symbol('copy'))
                .fontSize(Tokens.interfaceFontVp(15, this.env.fontScale))
                .fontColor([Colors.onAction])
              Text(tr('project_copy_path'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.isCompact))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.onAction)
            }
          }
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlBar })
          .backgroundColor(Colors.action)
          .onClick(() => this.copyPath())
          .id('files.info.copy_path')
        }
        .width('100%')
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceXl })
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .layoutWeight(1)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .onAreaChange((_old: Area, area: Area) => {
      const w = Number(area.width);
      if (Number.isFinite(w) && w > 0 && Math.abs(w - this.paneWidth) > 0.5) this.paneWidth = w;
    })
    .id('files.info')
  }
}
