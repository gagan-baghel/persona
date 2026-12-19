import { LengthMetrics } from '@kit.ArkUI';
import type {
  InboxDocChange,
  InboxDueKind,
  InboxLineRow,
  InboxMute,
  InboxMuteOption,
  InboxPolicy,
  InboxPolicyTier,
  InboxPolicyTwin,
  InboxTreeData,
  InboxTriageBannerInfo,
  InboxTriageStatus,
  InboxUnreadSourceLine
} from '../core/InboxActions';
import {
  buildInboxLineRows,
  computeInboxTriageBanner,
  listInboxUnreadSources,
  parseInboxMuteOptions,
  sameMatterCandidates
} from '../core/InboxActions';
import { Colors } from '../design/Colors';
import { ButtonStyles, SelectStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { InboxWorkspace } from '../models/InboxWorkspace';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { OutboundSenderPicker } from './OutboundSenderPicker';

/**
 * Triage Banner & Unread Sources Notice from `GET /api/v1/inbox` (`triage`).
 */
@ComponentV2
export struct InboxTriageBannerCard {
  @Param triage: InboxTriageStatus | null = null;
  @Param canConfigure: boolean = false;
  @Param compact: boolean = false;
  @Event onSetupModel: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Computed get banner(): InboxTriageBannerInfo | null {
    return computeInboxTriageBanner(this.triage, this.canConfigure);
  }
  @Computed get unreadSources(): InboxUnreadSourceLine[] {
    return listInboxUnreadSources(this.triage);
  }

  build() {
    if (this.banner || this.unreadSources.length > 0) {
      Column({ space: Tokens.spaceXs }) {
        if (this.banner) {
          Row({ space: Tokens.spaceS }) {
            SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill'))
              .fontSize('15vp')
              .fontColor([Colors.working])
            Column({ space: Tokens.spaceXxs }) {
              Text(
                (this.banner.sourceName
                  ? tr('inbox_triage_waiting_source').replace('{count}', String(this.banner.count)).replace('{source}', this.banner.sourceName)
                  : tr('inbox_triage_waiting_generic').replace('{count}', String(this.banner.count)))
              )
                .fontSize(Tokens.typeSize('secondary', this.compact))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
              if (this.banner.reasonText || this.banner.reasonKey) {
                Text(this.banner.reasonText || tr(this.banner.reasonKey))
                  .fontSize(Tokens.typeSize('caption', this.compact))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
              }
            }.layoutWeight(1).alignItems(HorizontalAlign.Start)
            if (this.banner.configurable) {
              Button(tr('inbox_triage_setup')).attributeModifier(ButtonStyles.secondary)
                .onClick(() => { Haptics.tap(); this.onSetupModel(); })
                .id('inbox.triage.setup')
            }
          }
          .width('100%')
          .padding(Tokens.spaceM)
          .backgroundColor(Colors.workingWash)
          .borderRadius(Tokens.radiusCard)
          .id('inbox.triage.banner')
        }
        ForEach(this.unreadSources, (src: InboxUnreadSourceLine) => {
          Row({ space: Tokens.spaceS }) {
            SymbolGlyph($r('sys.symbol.exclamationmark_circle_fill'))
              .fontSize('14vp')
              .fontColor([Colors.danger])
            Text(src.name + ' · ' + (src.reason || tr('inbox_unread_fallback_reason')))
              .fontSize(Tokens.typeSize('caption', this.compact))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.ink)
              .layoutWeight(1)
          }
          .width('100%')
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .backgroundColor(Colors.dangerWash)
          .borderRadius(Tokens.radiusControl)
          .id('inbox.unread.source.' + src.source)
        }, (src: InboxUnreadSourceLine) => src.source)
      }.width('100%').padding({ left: Tokens.spaceL, right: Tokens.spaceL })
    }
  }
}

/**
 * Due date picker sheet for `POST /api/v1/inbox/todo`.
 */
@ComponentV2
export struct InboxTodoDueSheet {
  @Param count: number = 1;
  @Event onPick: (dueKind: InboxDueKind, customDate: Date) => void = (_kind: InboxDueKind, _dt: Date) => {};
  @Event onClose: () => void = () => {};
  @Local private customOpen: boolean = false;
  @Local private pickedDate: Date = new Date(Date.now() + 2 * 3600 * 1000);
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Column({ space: Tokens.spaceM }) {
      PersonaSheetHeader({
        title: tr('inbox_add_to_todos'),
        subtitle: this.count > 1 ? String(this.count) : '',
        closeIdentity: 'inbox.todo_due.close',
        showDivider: true,
        onClose: () => this.onClose()
      })
      Column({ space: Tokens.spaceS }) {
        Button(tr('inbox_todo_due_hour')).attributeModifier(ButtonStyles.secondary).width('100%')
          .onClick(() => { Haptics.tap(); this.onPick('hour', this.pickedDate); })
          .id('inbox.todo_due.hour')
        Button(tr('inbox_todo_due_today')).attributeModifier(ButtonStyles.secondary).width('100%')
          .onClick(() => { Haptics.tap(); this.onPick('today', this.pickedDate); })
          .id('inbox.todo_due.today')
        Button(tr('inbox_todo_due_none')).attributeModifier(ButtonStyles.secondary).width('100%')
          .onClick(() => { Haptics.tap(); this.onPick('none', this.pickedDate); })
          .id('inbox.todo_due.none')
        Button(tr('inbox_todo_due_pick')).attributeModifier(ButtonStyles.quiet).width('100%')
          .onClick(() => { Haptics.tap(); this.customOpen = !this.customOpen; })
          .id('inbox.todo_due.pick_toggle')
        if (this.customOpen) {
          DatePicker({ selected: this.pickedDate })
            .onDateChange((val: Date) => { this.pickedDate = val; })
          Button(tr('continue')).attributeModifier(ButtonStyles.primary).width('100%')
            .onClick(() => { Haptics.success(); this.onPick('at', this.pickedDate); })
            .id('inbox.todo_due.pick_confirm')
        }
      }.width('100%').padding(Tokens.spaceL)
    }.width('100%').height('100%').backgroundColor(Colors.sheetBackground)
  }
}

/**
 * Thread tree section inside Inbox detail (`GET /api/v1/inbox/tree/{kind}/{id}`, `PUT /parent`).
 */
@ComponentV2
export struct InboxThreadTreeCard {
  @Require @Param workspace: InboxWorkspace;
  @Param itemId: string = '';
  @Param compact: boolean = false;
  @Event onOpenItem: (item: Record<string, Object>) => void = (_item: Record<string, Object>) => {};
  @Event onPickSameMatter: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Computed get lineRows(): InboxLineRow[] {
    if (!this.workspace.itemTree) return [];
    return buildInboxLineRows(this.workspace.itemTree);
  }

  private async detach(detachId: string): Promise<void> {
    if (!detachId) return;
    const res = await this.workspace.setParent(detachId, null);
    if (res.ok) {
      Haptics.success();
    } else if (res.error) {
      toastCenter.error(trError(res.error));
    }
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        PersonaSectionLabel({ text: tr('inbox_thread_title') }).layoutWeight(1)
        Button(tr('inbox_same_matter')).attributeModifier(ButtonStyles.quiet)
          .onClick(() => { Haptics.tap(); this.onPickSameMatter(); })
          .id('inbox.tree.same_matter')
      }.width('100%').alignItems(VerticalAlign.Center)

      if (this.lineRows.length > 0) {
        ForEach(this.lineRows, (line: InboxLineRow) => {
          Row({ space: Tokens.spaceS }) {
            Column({ space: Tokens.spaceXxs }) {
              Text(tr(line.labelKey))
                .fontSize(Tokens.typeSize('label', this.compact))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.link)
              Text(line.title || line.id)
                .fontSize(Tokens.typeSize('bodyUi', this.compact))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }.layoutWeight(1).alignItems(HorizontalAlign.Start)
              .onClick(() => {
                if (line.itemData) this.onOpenItem(line.itemData);
              })
            if (line.detachItemId) {
              Button(tr('inbox_not_same_matter')).attributeModifier(ButtonStyles.quiet)
                .enabled(!this.workspace.actionBusy)
                .onClick(() => { void this.detach(line.detachItemId); })
                .id('inbox.tree.detach.' + line.id)
            }
          }
          .width('100%')
          .padding(Tokens.spaceM)
          .backgroundColor(Colors.surface)
          .borderRadius(Tokens.radiusCard)
          .id('inbox.tree.row.' + line.id)
        }, (line: InboxLineRow) => line.id + ':' + line.title)
      }
    }.width('100%').alignItems(HorizontalAlign.Start).id('inbox.tree.section')
  }
}

/**
 * Same Matter picker sheet (`PUT /api/v1/inbox/{id}/parent`, handling `409` cycle/depth).
 */
@ComponentV2
export struct InboxSameMatterSheet {
  @Require @Param workspace: InboxWorkspace;
  @Param item: Record<string, Object> = {};
  @Event onLinked: () => void = () => {};
  @Event onClose: () => void = () => {};
  @Local private query: string = '';
  @Local private conflictError: string = '';
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Computed get candidates(): Record<string, Object>[] {
    const all = this.workspace.items.filter((r: ResourceRow) => r.kind === 'inbox').map((r: ResourceRow) => r.data());
    const children = this.workspace.itemTree ? this.workspace.itemTree.children : [];
    return sameMatterCandidates(all, this.item, children, this.query);
  }

  private async pickCandidate(cand: Record<string, Object>): Promise<void> {
    const itemId = Wire.text(this.item, 'id');
    const targetId = Wire.text(cand, 'id');
    if (!itemId || !targetId) return;
    this.conflictError = '';
    const res = await this.workspace.setParent(itemId, { kind: 'inbox', id: targetId });
    if (res.ok) {
      Haptics.success();
      this.onLinked();
      this.onClose();
    } else {
      this.conflictError = res.conflict ? tr('inbox_parent_conflict') : trError(res.error || 'failed');
      Haptics.error();
    }
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('inbox_same_matter'),
        subtitle: Wire.text(this.item, 'title'),
        closeIdentity: 'inbox.same_matter.close',
        showDivider: true,
        onClose: () => this.onClose()
      })
      TextInput({ text: this.query, placeholder: tr('search') })
        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontColor(Colors.ink)
        .backgroundColor(Colors.sheetCard)
        .borderRadius(Tokens.radiusControl)
        .constraintSize({ minHeight: Tokens.controlTouch })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .margin({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceS })
        .onChange((val: string) => { this.query = val; })
        .id('inbox.same_matter.search')
      if (this.conflictError) {
        Text(this.conflictError)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.danger)
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceS })
          .id('inbox.same_matter.error')
      }
      if (!this.candidates.length) {
        Text(tr('inbox_same_matter_empty'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .padding(Tokens.spaceL)
          .width('100%')
      } else {
        List({ space: Tokens.spaceS }) {
          ForEach(this.candidates, (cand: Record<string, Object>) => {
            ListItem() {
              Button({ type: ButtonType.Normal }) {
                Column({ space: Tokens.spaceXxs }) {
                  Text(Wire.text(cand, 'title', Wire.text(cand, 'id')))
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontColor(Colors.ink)
                    .maxLines(1)
                  if (Wire.text(cand, 'where')) {
                    Text(Wire.text(cand, 'where'))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                  }
                }.width('100%').alignItems(HorizontalAlign.Start)
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.touch })
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusCard)
              .onClick(() => { void this.pickCandidate(cand); })
              .id('inbox.same_matter.pick.' + Wire.text(cand, 'id'))
            }
          }, (cand: Record<string, Object>) => Wire.text(cand, 'id'))
        }
        .cachedCount(5)
        .layoutWeight(1)
        .width('100%')
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceL })
      }
    }.width('100%').height('100%').backgroundColor(Colors.sheetBackground)
  }
}

/**
 * Rules & Mutes Manager Sheet (`GET/POST/PATCH/DELETE /api/v1/inbox/policies`, `/mutes`).
 */
@ComponentV2
export struct InboxRulesSheet {
  @Require @Param workspace: InboxWorkspace;
  @Param initialTab: 'rules' | 'mutes' = 'rules';
  @Param seedItem: Record<string, Object> | null = null;
  @Event onClose: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private activeTab: 'rules' | 'mutes' = 'rules';
  @Local private editorOpen: boolean = false;
  @Local private editingPolicy: InboxPolicy | null = null;
  @Local private createTag: string = 'sender';
  @Local private draftTier: InboxPolicyTier = 'action';
  @Local private draftTwin: InboxPolicyTwin = '';

  @Computed get seedMuteOptions(): InboxMuteOption[] {
    return this.seedItem ? parseInboxMuteOptions(this.seedItem) : [];
  }

  aboutToAppear(): void {
    this.activeTab = this.initialTab;
    void this.workspace.loadPolicies();
    void this.workspace.loadMutes();
  }

  private openCreatePolicy(tag: string): void {
    this.editingPolicy = null;
    this.createTag = tag;
    this.draftTier = 'action';
    this.draftTwin = '';
    this.editorOpen = true;
  }

  private openEditPolicy(policy: InboxPolicy): void {
    this.editingPolicy = policy;
    this.draftTier = policy.tier;
    this.draftTwin = policy.twin;
    this.editorOpen = true;
  }

  private async savePolicy(): Promise<void> {
    if (this.workspace.actionBusy) return;
    let ok = false;
    if (this.editingPolicy) {
      ok = await this.workspace.patchPolicy(this.editingPolicy.id, this.draftTier, this.draftTwin);
    } else if (this.seedItem) {
      const created = await this.workspace.createPolicy(Wire.text(this.seedItem, 'id'), this.createTag, this.draftTier, this.draftTwin);
      ok = !!created;
    }
    if (ok) {
      this.editorOpen = false;
      Haptics.success();
    }
  }

  @Builder policyEditorBuilder() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: this.editingPolicy
          ? tr('inbox_rule_for_target').replace('{name}', this.editingPolicy.name || this.editingPolicy.value)
          : tr('inbox_rules_title'),
        closeIdentity: 'inbox.policy.editor.close',
        trailingLabel: tr('save'),
        trailingIdentity: 'inbox.policy.editor.save',
        showDivider: true,
        onClose: () => { this.editorOpen = false; },
        onTrailing: () => { void this.savePolicy(); }
      })
      Column({ space: Tokens.spaceM }) {
        PersonaSectionLabel({ text: tr('inbox_rule_where_section') })
        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
          ForEach(['', 'action', 'fyi', 'noise'], (tierVal: string) => {
            Button(tr(tierVal ? 'inbox_tier_' + tierVal : 'inbox_rule_tier_unset'))
              .attributeModifier(this.draftTier === tierVal ? ButtonStyles.primary : ButtonStyles.secondary)
              .onClick(() => { this.draftTier = tierVal as InboxPolicyTier; })
              .id('inbox.policy.tier.' + (tierVal || 'unset'))
          }, (tierVal: string) => tierVal || 'unset')
        }.width('100%')

        PersonaSectionLabel({ text: tr('inbox_rule_twin_section') })
        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
          ForEach(['', 'first', 'never'], (twinVal: string) => {
            Button(tr(twinVal === 'first' ? 'inbox_rule_twin_first' : twinVal === 'never' ? 'inbox_rule_twin_never' : 'inbox_rule_twin_unset'))
              .attributeModifier(this.draftTwin === twinVal ? ButtonStyles.primary : ButtonStyles.secondary)
              .onClick(() => { this.draftTwin = twinVal as InboxPolicyTwin; })
              .id('inbox.policy.twin.' + (twinVal || 'unset'))
          }, (twinVal: string) => twinVal || 'unset')
        }.width('100%')

        if (this.editingPolicy) {
          Button(tr('inbox_rule_remove')).attributeModifier(ButtonStyles.quiet)
            .fontColor(Colors.danger)
            .onClick(async () => {
              if (this.editingPolicy && await this.workspace.deletePolicy(this.editingPolicy.id)) {
                this.editorOpen = false;
                Haptics.success();
              }
            })
            .id('inbox.policy.delete')
        }
      }.width('100%').padding(Tokens.spaceL).alignItems(HorizontalAlign.Start)
    }.width('100%').height('100%').backgroundColor(Colors.sheetBackground)
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr(this.activeTab === 'rules' ? 'inbox_rules_title' : 'inbox_mutes_title'),
        closeIdentity: 'inbox.rules.close',
        showDivider: true,
        onClose: () => this.onClose()
      })
      Row({ space: Tokens.spaceS }) {
        Button(tr('inbox_rules_title')).attributeModifier(this.activeTab === 'rules' ? ButtonStyles.primary : ButtonStyles.secondary)
          .layoutWeight(1)
          .onClick(() => { this.activeTab = 'rules'; })
          .id('inbox.rules.tab.rules')
        Button(tr('inbox_mutes_title')).attributeModifier(this.activeTab === 'mutes' ? ButtonStyles.primary : ButtonStyles.secondary)
          .layoutWeight(1)
          .onClick(() => { this.activeTab = 'mutes'; })
          .id('inbox.rules.tab.mutes')
      }.width('100%').padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })

      if (this.seedItem && this.seedMuteOptions.length > 0) {
        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
          ForEach(this.seedMuteOptions, (opt: InboxMuteOption) => {
            if (this.activeTab === 'rules') {
              Button('+ ' + opt.name).attributeModifier(ButtonStyles.secondary)
                .onClick(() => this.openCreatePolicy(opt.tag))
                .id('inbox.policy.create.' + opt.tag)
            } else {
              Button(tr('inbox_mute_by').replace('{tag}', opt.name)).attributeModifier(ButtonStyles.secondary)
                .onClick(() => { if (this.seedItem) void this.workspace.muteItem(Wire.text(this.seedItem, 'id'), opt.tag); })
                .id('inbox.mute.create.' + opt.tag)
            }
          }, (opt: InboxMuteOption) => opt.tag + ':' + opt.value)
        }.width('100%').padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceS })
      }

      if (this.activeTab === 'rules') {
        if (!this.workspace.policies.length) {
          Column({ space: Tokens.spaceXs }) {
            Text(tr('inbox_rules_empty'))
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontColor(Colors.ink)
            Text(tr('inbox_rules_hint'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
          }.width('100%').padding(Tokens.spaceL).alignItems(HorizontalAlign.Start)
        } else {
          List({ space: Tokens.spaceS }) {
            ForEach(this.workspace.policies, (policy: InboxPolicy) => {
              ListItem() {
                Row({ space: Tokens.spaceS }) {
                  Column({ space: Tokens.spaceXxs }) {
                    Text(policy.name || policy.value)
                      .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('bodyUi'))
                      .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                      .fontWeight(FontWeight.Medium)
                      .fontColor(Colors.ink)
                    Text([policy.source_name || policy.source, policy.tag, policy.tier, policy.twin].filter((v: string) => !!v).join(' · '))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                  }.layoutWeight(1).alignItems(HorizontalAlign.Start)
                  Button(tr('edit')).attributeModifier(ButtonStyles.quiet)
                    .onClick(() => this.openEditPolicy(policy))
                    .id('inbox.policy.edit.' + policy.id)
                }.width('100%').padding(Tokens.spaceM).backgroundColor(Colors.sheetCard).borderRadius(Tokens.radiusCard)
              }
            }, (policy: InboxPolicy) => policy.id + ':' + policy.updated_at)
          }.cachedCount(5).layoutWeight(1).width('100%').padding(Tokens.spaceL)
        }
      } else {
        if (!this.workspace.mutes.length) {
          Column({ space: Tokens.spaceXs }) {
            Text(tr('inbox_mutes_empty'))
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontColor(Colors.ink)
            Text(tr('inbox_mutes_hint'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
          }.width('100%').padding(Tokens.spaceL).alignItems(HorizontalAlign.Start)
        } else {
          List({ space: Tokens.spaceS }) {
            ForEach(this.workspace.mutes, (mute: InboxMute) => {
              ListItem() {
                Row({ space: Tokens.spaceS }) {
                  Column({ space: Tokens.spaceXxs }) {
                    Text(mute.name || mute.value)
                      .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('bodyUi'))
                      .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                      .fontWeight(FontWeight.Medium)
                      .fontColor(Colors.ink)
                    Text([mute.source_name || mute.source, mute.tag].filter((v: string) => !!v).join(' · '))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                  }.layoutWeight(1).alignItems(HorizontalAlign.Start)
                  Button(tr('inbox_mute_unmute')).attributeModifier(ButtonStyles.secondary)
                    .enabled(!this.workspace.actionBusy)
                    .onClick(() => { void this.workspace.deleteMute(mute.id); })
                    .id('inbox.mute.delete.' + mute.id)
                }.width('100%').padding(Tokens.spaceM).backgroundColor(Colors.sheetCard).borderRadius(Tokens.radiusCard)
              }
            }, (mute: InboxMute) => mute.id + ':' + mute.created_at)
          }.cachedCount(5).layoutWeight(1).width('100%').padding(Tokens.spaceL)
        }
      }

      Column() {}
        .width(0)
        .height(0)
        .bindSheet($$this.editorOpen, this.policyEditorBuilder(), {
          height: SheetSize.MEDIUM,
          showClose: false,
          backgroundColor: Colors.sheetBackground
        })
    }.width('100%').height('100%').backgroundColor(Colors.sheetBackground)
  }
}

/**
 * AI Draft Reply & Agent DocChanges Sheet (`POST /api/v1/inbox/{id}/draft`).
 */
@ComponentV2
export struct InboxDraftReplySheet {
  @Require @Param workspace: InboxWorkspace;
  @Param itemId: string = '';
  @Event onApplyDraft: (text: string, changes: InboxDocChange[]) => void = (_text: string, _changes: InboxDocChange[]) => {};
  @Event onClose: () => void = () => {};
  @Local private instruction: string = '';
  @Local private draftText: string = '';
  @Local private applyChanges: boolean = true;
  @Local private env: NativeEnvironment = nativeEnvironment;

  aboutToAppear(): void {
    const existing = Wire.text(this.workspace.draftReplyAgent, 'draft');
    if (existing) {
      this.draftText = existing;
    } else if (this.itemId) {
      void this.generate('');
    }
  }

  private async generate(prompt: string): Promise<void> {
    if (!this.itemId || this.workspace.draftReplyLoading) return;
    const res = await this.workspace.fetchDraftReply(this.itemId, prompt);
    if (res && res.draft) {
      this.draftText = res.draft;
    }
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('inbox_ai_draft_reply'),
        closeIdentity: 'inbox.draft.close',
        trailingLabel: tr('continue'),
        trailingIdentity: 'inbox.draft.apply',
        showDivider: true,
        onClose: () => this.onClose(),
        onTrailing: () => {
          const selectedChanges = this.applyChanges ? this.workspace.draftReplyChanges.slice() : [];
          if (this.draftText.trim() || selectedChanges.length > 0) {
            this.onApplyDraft(this.draftText, selectedChanges);
            this.onClose();
          }
        }
      })
      Scroll() {
        Column({ space: Tokens.spaceM }) {
          if (this.workspace.draftReplyLoading) {
            Row({ space: Tokens.spaceS }) {
              LoadingProgress().width(Tokens.controlCompact).height(Tokens.controlCompact)
              Text(tr('inbox_ai_drafting'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.secondary)
            }
          }
          if (this.workspace.draftReplyError) {
            Text(trError(this.workspace.draftReplyError))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.danger)
          }
          if (this.workspace.outboundSenderState().hasOptions || this.workspace.outboundSenderState().loading || this.workspace.outboundSenderState().loadFailed) {
            OutboundSenderPicker({
              state: this.workspace.outboundSenderState(),
              forApproval: false,
              disabled: !this.workspace.canWrite(),
              compact: this.env.isCompactSlab,
              canRetry: true,
              identityPrefix: 'inbox.draft.sender',
              onSelect: (key: string) => this.workspace.selectOutboundSender(key),
              onRetry: () => { void this.workspace.syncOutboundSenders(true); }
            })
          }
          TextArea({ text: this.draftText })
            .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyReading'))
            .maxFontScale(Tokens.typeMaxScale('bodyReading'))
            .fontColor(Colors.ink)
            .backgroundColor(Colors.sheetCard)
            .borderRadius(Tokens.radiusCard)
            .padding(Tokens.spaceM)
            .width('100%')
            .constraintSize({ minHeight: 160 })
            .onChange((val: string) => { this.draftText = val; })
            .id('inbox.draft.text')
          Row({ space: Tokens.spaceS }) {
            TextInput({ text: this.instruction, placeholder: tr('inbox_ai_rewrite_hint') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusControl)
              .constraintSize({ minHeight: Tokens.controlBar })
              .layoutWeight(1)
              .onChange((val: string) => { this.instruction = val; })
              .id('inbox.draft.instruction')
            Button(tr('inbox_ai_rewrite')).attributeModifier(ButtonStyles.secondary)
              .enabled(!this.workspace.draftReplyLoading)
              .onClick(() => { void this.generate(this.instruction); })
              .id('inbox.draft.rewrite')
          }.width('100%')

          if (this.workspace.draftReplyChanges.length > 0) {
            Column({ space: Tokens.spaceXs }) {
              Row({ space: Tokens.spaceS }) {
                Text(tr('inbox_ai_apply_changes'))
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.ink)
                  .layoutWeight(1)
                Toggle({ type: ToggleType.Switch, isOn: this.applyChanges })
                  .selectedColor(Colors.positive)
                  .onChange((v: boolean) => { if (v !== this.applyChanges) this.applyChanges = v; })
                  .id('inbox.draft.changes.toggle')
              }.width('100%')
              ForEach(this.workspace.draftReplyChanges, (chg: InboxDocChange) => {
                Text('• ' + chg.label)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .width('100%')
              }, (chg: InboxDocChange) => chg.key)
            }.width('100%').padding(Tokens.spaceM).backgroundColor(Colors.sheetCard).borderRadius(Tokens.radiusCard)
          }
        }.width('100%').padding(Tokens.spaceL).alignItems(HorizontalAlign.Start)
      }.layoutWeight(1).width('100%')
    }.width('100%').height('100%').backgroundColor(Colors.sheetBackground)
  }
}
