import { LengthMetrics } from '@kit.ArkUI';
import type {
  KBRelationship,
  KBRemovedLinkRow,
  KBTrashEntry
} from '../core/KBCorrections';
import {
  ALL_KB_CORRECTION_KINDS,
  kbDetailAliases,
  kbFactsText,
  listKBRemovedLinkRows
} from '../core/KBCorrections';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { KnowledgeWorkspace } from '../models/KnowledgeWorkspace';
import { toastCenter } from '../models/ToastCenter';
import { Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/**
 * Reusable Confirmed Facts card + editor sheet across ALL KB kinds
 * (`projects`, `people`, `chats`, `docs`, `meetings`, `events`, `recordings`, `topics`).
 */
@ComponentV2
export struct KBConfirmedFactsCard {
  @Require @Param workspace: KnowledgeWorkspace;
  @Param compact: boolean = false;
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private editorOpen: boolean = false;
  @Local private draftText: string = '';
  @Local private baseline: string = '';
  @Local private conflict: boolean = false;
  @Local private saving: boolean = false;

  @Computed get pinnedText(): string {
    return kbFactsText(this.workspace.detail);
  }
  @Computed get supportsKind(): boolean {
    return ALL_KB_CORRECTION_KINDS.includes(this.workspace.selected.path) && Object.keys(this.workspace.detail).length > 0;
  }
  @Computed get dirty(): boolean {
    return this.draftText.trim() !== this.baseline.trim();
  }

  private openEditor(): void {
    const current = this.pinnedText;
    this.baseline = current;
    this.draftText = current;
    this.conflict = false;
    this.editorOpen = true;
  }

  private async saveDraft(): Promise<void> {
    if (this.saving || !this.dirty) return;
    this.saving = true;
    const ok = await this.workspace.saveFacts(this.draftText.trim(), this.baseline);
    this.saving = false;
    if (ok) {
      this.conflict = false;
      this.editorOpen = false;
      Haptics.success();
    } else if (this.workspace.error === 'phone_facts_changed') {
      this.baseline = this.pinnedText;
      this.conflict = true;
    }
  }

  private async deleteAllFacts(): Promise<void> {
    if (this.saving || !this.baseline) return;
    this.saving = true;
    const ok = await this.workspace.saveFacts('', this.baseline);
    this.saving = false;
    if (ok) {
      this.editorOpen = false;
      Haptics.success();
    } else if (this.workspace.error === 'phone_facts_changed') {
      this.baseline = this.pinnedText;
      this.conflict = true;
    }
  }

  @Builder editorSheetBuilder() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('kb_facts_title'),
        subtitle: this.workspace.selected.title || this.workspace.selected.id,
        closeIdentity: 'kb.facts.editor.close',
        trailingLabel: this.saving ? tr('sending') : tr('save'),
        trailingIdentity: 'kb.facts.editor.save',
        showDivider: true,
        onClose: () => { if (!this.saving) this.editorOpen = false; },
        onTrailing: () => { if (this.dirty && !this.saving) void this.saveDraft(); }
      })
      Scroll() {
        Column({ space: Tokens.spaceM }) {
          TextArea({ text: this.draftText })
            .fontSize(Tokens.typeSize('bodyReading', this.compact))
            .minFontScale(Tokens.typeMinScale('bodyReading'))
            .maxFontScale(Tokens.typeMaxScale('bodyReading'))
            .fontColor(Colors.ink)
            .backgroundColor(Colors.sheetCard)
            .borderRadius(Tokens.radiusCard)
            .padding(Tokens.spaceM)
            .width('100%')
            .constraintSize({ minHeight: 170 })
            .enabled(!this.saving)
            .onChange((val: string) => { this.draftText = val; })
            .id('kb.facts.editor.text')
          Text(tr('kb_facts_instruction').replace('{name}', this.workspace.selected.title || this.workspace.selected.id))
            .fontSize(Tokens.typeSize('caption', this.compact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .width('100%')
          if (this.conflict) {
            Text(tr('phone_facts_changed'))
              .fontSize(Tokens.typeSize('secondary', this.compact))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.needs)
              .width('100%')
            Text(this.baseline || tr('empty'))
              .fontSize(Tokens.typeSize('secondary', this.compact))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.ink)
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusCard)
          } else if (this.workspace.error) {
            Text(trError(this.workspace.error))
              .fontSize(Tokens.typeSize('secondary', this.compact))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.danger)
              .width('100%')
          }
          if (this.baseline) {
            Button(tr('kb_facts_delete')).attributeModifier(ButtonStyles.quiet)
              .fontColor(Colors.danger)
              .enabled(!this.saving)
              .onClick(() => { void this.deleteAllFacts(); })
              .id('kb.facts.editor.delete')
          }
        }.width('100%').padding(Tokens.spaceL).alignItems(HorizontalAlign.Start)
      }.layoutWeight(1).width('100%')
    }.width('100%').height('100%').backgroundColor(Colors.sheetBackground)
  }

  build() {
    if (this.supportsKind) {
      Column({ space: Tokens.spaceS }) {
        PersonaSectionLabel({ text: tr('kb_facts_title') })
        Column({ space: Tokens.spaceS }) {
          if (this.pinnedText) {
            Text(this.pinnedText)
              .fontSize(Tokens.typeSize('bodyReading', this.compact))
              .minFontScale(Tokens.typeMinScale('bodyReading'))
              .maxFontScale(Tokens.typeMaxScale('bodyReading'))
              .fontColor(Colors.ink)
              .width('100%')
              .copyOption(CopyOptions.LocalDevice)
              .id('kb.facts.value')
          }
          if (this.workspace.canEditFacts()) {
            Button(tr(this.pinnedText ? 'kb_facts_edit' : 'kb_facts_add')).attributeModifier(ButtonStyles.secondary)
              .onClick(() => { Haptics.tap(); this.openEditor(); })
              .id('kb.facts.open')
          }
        }
        .width('100%')
        .padding(Tokens.spaceM)
        .alignItems(HorizontalAlign.Start)
        .backgroundColor(Colors.surface)
        .borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })

        Column() {}
          .width(0)
          .height(0)
          .bindSheet($$this.editorOpen, this.editorSheetBuilder(), {
            height: SheetSize.LARGE,
            showClose: false,
            backgroundColor: Colors.sheetBackground
          })
      }.width('100%').alignItems(HorizontalAlign.Start).id('kb.facts.section')
    }
  }
}

/**
 * Unlink relationships (with optional lock_lists), re-allow removed links, and alias removal.
 */
@ComponentV2
export struct KBCorrectionsSection {
  @Require @Param workspace: KnowledgeWorkspace;
  @Param compact: boolean = false;
  @Event onOpenLink: (item: Record<string, Object>) => void = (_item: Record<string, Object>) => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private pendingUnlink: KBRelationship | undefined = undefined;
  @Local private lockLists: boolean = false;
  @Local private unlinkSheetOpen: boolean = false;
  @Local private busy: boolean = false;

  @Computed get removableLinks(): KBRelationship[] {
    const out: KBRelationship[] = [];
    for (const rawLink of Wire.rows(this.workspace.detail, 'links')) {
      const rel = this.workspace.relationshipForLink(rawLink);
      if (rel) out.push(rel);
    }
    return out;
  }

  @Computed get removedRows(): KBRemovedLinkRow[] {
    const ownerName = this.workspace.selected.title || this.workspace.selected.id;
    return listKBRemovedLinkRows(this.workspace.detail, ownerName);
  }

  @Computed get aliasesList(): string[] {
    return kbDetailAliases(this.workspace.detail);
  }

  private beginUnlink(rel: KBRelationship): void {
    this.pendingUnlink = rel;
    this.lockLists = false;
    this.unlinkSheetOpen = true;
  }

  private async confirmUnlink(): Promise<void> {
    const rel = this.pendingUnlink;
    if (!rel || this.busy) return;
    this.busy = true;
    const ok = await this.workspace.removeLink(rel, this.lockLists);
    this.busy = false;
    if (ok) {
      this.unlinkSheetOpen = false;
      this.pendingUnlink = undefined;
      Haptics.success();
    }
  }

  private async allowRemovedRow(row: KBRemovedLinkRow): Promise<void> {
    if (this.busy) return;
    this.busy = true;
    const ok = await this.workspace.allowLinkRelationship(row.relationship);
    this.busy = false;
    if (ok) Haptics.success();
  }

  private async removeAlias(alias: string): Promise<void> {
    if (this.busy || !alias) return;
    this.busy = true;
    const ok = await this.workspace.removeAliases([alias], false);
    this.busy = false;
    if (ok) Haptics.success();
  }

  @Builder unlinkSheetBuilder() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('kb_unlink_confirm'),
        closeIdentity: 'kb.unlink.close',
        showDivider: true,
        onClose: () => { if (!this.busy) this.unlinkSheetOpen = false; }
      })
      if (this.pendingUnlink) {
        Column({ space: Tokens.spaceM }) {
          Text(tr('kb_unlink_question')
            .replace('{first}', this.pendingUnlink.first.name)
            .replace('{second}', this.pendingUnlink.second.name))
            .fontSize(Tokens.typeSize('cardTitle', this.compact))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .width('100%')
          Text(tr('kb_unlink_note'))
            .fontSize(Tokens.typeSize('secondary', this.compact))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .width('100%')
          Row({ space: Tokens.spaceM }) {
            Text(tr('kb_unlink_lock_lists'))
              .fontSize(Tokens.typeSize('bodyUi', this.compact))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .layoutWeight(1)
            Toggle({ type: ToggleType.Switch, isOn: this.lockLists })
              .selectedColor(Colors.positive)
              .onChange((v: boolean) => { this.lockLists = v; })
              .id('kb.unlink.lock_lists')
          }.width('100%').padding(Tokens.spaceM).backgroundColor(Colors.sheetCard).borderRadius(Tokens.radiusCard)

          if (this.workspace.error) {
            Text(trError(this.workspace.error))
              .fontSize(Tokens.typeSize('secondary', this.compact))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.danger)
          }

          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
            Button(tr('cancel')).attributeModifier(ButtonStyles.secondary)
              .enabled(!this.busy)
              .onClick(() => { this.unlinkSheetOpen = false; })
            Button(tr('kb_unlink_confirm')).attributeModifier(ButtonStyles.primary)
              .enabled(!this.busy)
              .onClick(() => { void this.confirmUnlink(); })
              .id('kb.unlink.confirm')
          }.width('100%')
        }.width('100%').padding(Tokens.spaceL).alignItems(HorizontalAlign.Start)
      }
    }.width('100%').height('100%').backgroundColor(Colors.sheetBackground)
  }

  build() {
    Column({ space: Tokens.spaceM }) {
      if (this.removableLinks.length > 0) {
        Column({ space: Tokens.spaceS }) {
          PersonaSectionLabel({ text: tr('kb_unlink_menu'), trailing: String(this.removableLinks.length) })
          ForEach(this.removableLinks, (rel: KBRelationship) => {
            Row({ space: Tokens.spaceS }) {
              Text(rel.second.name || rel.second.id)
                .fontSize(Tokens.typeSize('bodyUi', this.compact))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
              Button(tr('kb_unlink_menu')).attributeModifier(ButtonStyles.quiet)
                .enabled(!this.busy)
                .onClick(() => { Haptics.tap(); this.beginUnlink(rel); })
                .id('kb.unlink.' + rel.id)
            }
            .width('100%')
            .padding({ left: Tokens.spaceM, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.surface)
            .borderRadius(Tokens.radiusCard)
          }, (rel: KBRelationship) => rel.id + ':' + (rel.second.name || rel.second.id))
        }.width('100%').alignItems(HorizontalAlign.Start)
      }

      if (this.removedRows.length > 0) {
        Column({ space: Tokens.spaceS }) {
          PersonaSectionLabel({ text: tr('kb_removed_links_title'), trailing: String(this.removedRows.length) })
          ForEach(this.removedRows, (row: KBRemovedLinkRow) => {
            Row({ space: Tokens.spaceS }) {
              Text(row.name)
                .fontSize(Tokens.typeSize('secondary', this.compact))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.secondary)
                .layoutWeight(1)
              Button(tr('kb_allow_again')).attributeModifier(ButtonStyles.secondary)
                .enabled(!this.busy)
                .onClick(() => { void this.allowRemovedRow(row); })
                .id('kb.allow.' + row.id)
            }
            .width('100%')
            .padding({ left: Tokens.spaceM, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.surface)
            .borderRadius(Tokens.radiusCard)
          }, (row: KBRemovedLinkRow) => row.id + ':' + row.name)
          Text(tr('kb_removed_links_footer'))
            .fontSize(Tokens.typeSize('caption', this.compact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .width('100%')
        }.width('100%').alignItems(HorizontalAlign.Start).id('kb.removed_links.section')
      }

      if (this.aliasesList.length > 0) {
        Column({ space: Tokens.spaceS }) {
          PersonaSectionLabel({ text: tr('kb_aliases_title'), trailing: String(this.aliasesList.length) })
          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
            ForEach(this.aliasesList, (alias: string) => {
              Row({ space: Tokens.spaceXs }) {
                Text(alias)
                  .fontSize(Tokens.typeSize('caption', this.compact))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.ink)
                Button({ type: ButtonType.Circle }) {
                  SymbolGlyph($r('sys.symbol.xmark')).fontSize('12vp').fontColor([Colors.secondary])
                }
                .width(Tokens.controlCompact)
                .height(Tokens.controlCompact)
                .padding(0)
                .backgroundColor(Color.Transparent)
                .responseRegion(ButtonStyles.touchRegion(Tokens.controlCompact))
                .accessibilityText(tr('kb_alias_remove') + ' ' + alias)
                .enabled(!this.busy)
                .onClick(() => { void this.removeAlias(alias); })
                .id('kb.alias.remove.' + alias)
              }
              .padding({ left: Tokens.spaceS, right: Tokens.spaceXs, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusCapsule)
            }, (alias: string) => alias)
          }.width('100%')
        }.width('100%').alignItems(HorizontalAlign.Start).id('kb.aliases.section')
      }

      Column() {}
        .width(0)
        .height(0)
        .bindSheet($$this.unlinkSheetOpen, this.unlinkSheetBuilder(), {
          height: SheetSize.MEDIUM,
          showClose: false,
          backgroundColor: Colors.sheetBackground
        })
    }.width('100%').alignItems(HorizontalAlign.Start)
  }
}

/**
 * Recently Deleted Projects Trash Bin (`GET /api/v1/kb-trash`, `POST /api/v1/kb-trash/{id}/restore`).
 */
@ComponentV2
export struct KBTrashSheet {
  @Require @Param workspace: KnowledgeWorkspace;
  @Event onRestored: (entry: KBTrashEntry) => void = (_entry: KBTrashEntry) => {};
  @Event onClose: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private conflictMessage: string = '';

  aboutToAppear(): void {
    this.conflictMessage = '';
    void this.workspace.loadTrash();
  }

  private async restoreItem(entry: KBTrashEntry): Promise<void> {
    this.conflictMessage = '';
    const outcome = await this.workspace.restoreTrashedProject(entry.id);
    if (outcome.conflict) {
      this.conflictMessage = tr('kb_project_restore_conflict').replace('{slug}', entry.slug || entry.id);
      Haptics.error();
    } else if (outcome.restored) {
      Haptics.success();
      toastCenter.success(tr('kb_project_restored_toast').replace('{name}', entry.name || entry.slug));
      this.onRestored(outcome.restored);
    } else if (outcome.error) {
      toastCenter.error(trError(outcome.error));
    }
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('kb_trash_title'),
        closeIdentity: 'kb.trash.close',
        trailingLabel: tr('refresh'),
        trailingIdentity: 'kb.trash.refresh',
        showDivider: true,
        onClose: () => this.onClose(),
        onTrailing: () => { void this.workspace.loadTrash(); }
      })
      if (this.conflictMessage) {
        Text(this.conflictMessage)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.danger)
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS })
          .width('100%')
          .id('kb.trash.conflict')
      }
      if (this.workspace.trashLoading && !this.workspace.trashItems.length) {
        LoadingProgress().width(Tokens.controlBar).height(Tokens.controlBar).margin(Tokens.spaceL)
      } else if (!this.workspace.trashItems.length) {
        Text(tr('kb_trash_empty'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .padding(Tokens.spaceL)
          .width('100%')
          .id('kb.trash.empty')
      } else {
        List({ space: Tokens.spaceS }) {
          ForEach(this.workspace.trashItems, (item: KBTrashEntry) => {
            ListItem() {
              Row({ space: Tokens.spaceS }) {
                Column({ space: Tokens.spaceXxs }) {
                  Text(item.name || item.slug || item.id)
                    .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('cardTitle'))
                    .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.ink)
                  Text(item.slug)
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                }.layoutWeight(1).alignItems(HorizontalAlign.Start)
                Button(tr('kb_trash_restore')).attributeModifier(ButtonStyles.secondary)
                  .enabled(!this.workspace.busy)
                  .onClick(() => { void this.restoreItem(item); })
                  .id('kb.trash.restore.' + item.id)
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(PhoneStyle.cardRadius)
            }
          }, (item: KBTrashEntry) => item.id + ':' + item.deleted_at)
        }
        .cachedCount(5)
        .layoutWeight(1)
        .width('100%')
        .padding(Tokens.spaceL)
        .id('kb.trash.list')
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('kb.trash.sheet')
  }
}
