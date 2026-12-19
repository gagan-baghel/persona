import { GROUP_COLORS, groupNameError, nextGroupColor } from '../core/ConversationGroups';
import type { GroupColor, GroupTagChoice } from '../core/ConversationGroups';
import { Colors } from '../design/Colors';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { ConversationGroupActions, GroupEditorTarget, recoloredGroupSnapshot } from '../models/AllChatActions';

import type { GroupActionSnapshot } from '../models/AllChatActions';
import { sidebarGroupColor } from './SidebarConversationGroups';

@ComponentV2
export struct ConversationGroupEditorSheet {
  @Require @Param actions: ConversationGroupActions;
  @Require @Param target: GroupEditorTarget;
  @Param choices: GroupTagChoice[] = [];
  @Local private name: string = '';
  @Local private color: GroupColor = 'blue';
  @Local private error: string = '';
  private mounted: boolean = false;
  private revision: number = 0;
  private draft?: GroupActionSnapshot;

  aboutToAppear(): void { this.mounted = true; this.resetDraft(); }
  aboutToDisappear(): void { this.mounted = false; this.revision++; }
  @Monitor('target') resetDraft(): void {
    this.revision++;
    this.draft = this.target.snapshot;
    const groups = this.draft.groups;
    this.name = this.target.tag;
    this.color = groups.find(group => group.tag === this.target.tag)?.color || nextGroupColor(groups);
    this.error = '';
  }

  private active(target: GroupEditorTarget, revision: number): boolean {
    return this.mounted && this.revision === revision && this.actions.editor === target && this.actions.editable(target.snapshot.owner);
  }

  private close(): void {
    if (this.actions.editor === this.target) this.actions.editor = undefined;
  }

  private async submit(): Promise<void> {
    const target = this.target;
    if (this.actions.busy) return;
    const revision = ++this.revision;
    if (!this.active(target, revision)) return;
    const invalid = groupNameError(this.name);
    if (invalid) { this.error = invalid; return; }
    const snapshot = this.draft;
    if (!snapshot) return;
    const error = target.tag ? await this.actions.rename(snapshot, target.tag, this.name)
      : target.chat ? await this.actions.move(snapshot, target.chat, this.name, this.color)
      : await this.actions.create(snapshot, this.name, this.color);
    if (!this.active(target, revision)) return;
    this.error = error;
    if (!error) this.close();
  }

  private async chooseColor(color: GroupColor): Promise<void> {
    const target = this.target;
    if (this.actions.busy) return;
    const revision = ++this.revision;
    if (!this.active(target, revision)) return;
    this.color = color;
    this.error = '';
    if (!target.tag) return;
    const snapshot = this.draft;
    if (!snapshot) return;
    const error = await this.actions.recolor(snapshot, target.tag, color);
    if (!this.active(target, revision)) return;
    this.error = error;
    // Only our acknowledged color write advances this draft, never an intervening refresh.
    if (!error) this.draft = recoloredGroupSnapshot(snapshot, target.tag, color);
    else this.color = snapshot.groups.find(group => group.tag === target.tag)?.color || color;
  }

  private choiceLabel(choice: GroupTagChoice): string {
    return tr('conversation_groups_quick_count').replace('{tag}', choice.tag).replace('{count}', String(choice.count));
  }

  build() {
    Scroll() {
      Column({ space: Tokens.inset }) {
        Text(tr(this.target.tag ? 'conversation_groups_edit_title' : 'conversation_groups_new_title'))
          .fontSize(Tokens.typeSize('cardTitle')).minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Medium).fontColor(Colors.ink)
        TextInput({ text: this.name, placeholder: tr('conversation_groups_name_placeholder') })
          .fontSize(Tokens.typeSize('bodyUi')).minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .constraintSize({ minHeight: Tokens.touch }).width('100%').backgroundColor(Colors.control).borderRadius(Tokens.radiusControl)
          .accessibilityText(tr('conversation_groups_name_placeholder')).onChange((value: string) => { this.name = value; this.error = ''; })
          .enabled(!this.actions.busy)
          .enterKeyType(EnterKeyType.Done).onSubmit(() => { void this.submit(); }).id('conversation.group.editor.name')
        Text(tr('conversation_groups_color')).fontSize(Tokens.typeSize('label')).minFontScale(Tokens.typeMinScale('label')).maxFontScale(Tokens.typeMaxScale('label')).fontColor(Colors.secondary)
        Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center }) {
          ForEach(GROUP_COLORS, (color: GroupColor) => {
            Button({ type: ButtonType.Circle }) {
              Stack() {
                Circle().fill(sidebarGroupColor(color)).width(22).height(22)
                if (this.color === color) SymbolGlyph(Symbols.check).fontSize(Tokens.symbolFont).fontColor([Colors.ink])
              }
            }.width(Tokens.touch).height(Tokens.touch).padding(0).backgroundColor(this.color === color ? Colors.control : Colors.surfaceTransparent)
              .minFontScale(Tokens.typeMinScale('label')).maxFontScale(Tokens.typeMaxScale('label'))
              .accessibilityText(tr('conversation_groups_color_' + color)).accessibilitySelected(this.color === color)
              .enabled(!this.actions.busy).onClick(() => { void this.chooseColor(color); })
          }, (color: GroupColor) => color)
        }.width('100%')
        if (!this.target.tag && this.choices.length) {
          Text(tr('conversation_groups_existing_tags')).fontSize(Tokens.typeSize('label')).minFontScale(Tokens.typeMinScale('label')).maxFontScale(Tokens.typeMaxScale('label')).fontColor(Colors.secondary)
          Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center }) {
            Repeat<GroupTagChoice>(this.choices).each((entry: RepeatItem<GroupTagChoice>) => {
              Button(this.choiceLabel(entry.item), { type: ButtonType.Capsule })
                .fontSize(Tokens.typeSize('label')).minFontScale(Tokens.typeMinScale('label')).maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.ink).backgroundColor(Colors.control).constraintSize({ minHeight: Tokens.touch })
                .enabled(!this.actions.busy).accessibilityText(this.choiceLabel(entry.item)).onClick(() => { this.name = entry.item.tag; this.error = ''; })
            }).key((choice: GroupTagChoice) => choice.tag)
          }.width('100%')
        }
        if (this.error) Text(tr(this.error)).fontSize(Tokens.typeSize('secondary')).minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.danger).width('100%')
        Row({ space: Tokens.gap }) {
          Button(tr('cancel')).fontSize(Tokens.typeSize('buttonSecondary')).minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontColor(Colors.ink).backgroundColor(Colors.control).constraintSize({ minHeight: Tokens.touch }).layoutWeight(1)
            .accessibilityText(tr('cancel')).onClick(() => this.close())
          Button(tr(this.target.tag ? 'save' : 'conversation_groups_create')).fontSize(Tokens.typeSize('buttonPrimary')).minFontScale(Tokens.typeMinScale('buttonPrimary')).maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .fontColor(Colors.onAction).backgroundColor(Colors.action).constraintSize({ minHeight: Tokens.touch }).layoutWeight(1)
            .accessibilityText(tr(this.target.tag ? 'save' : 'conversation_groups_create')).enabled(!this.actions.busy && this.actions.editable(this.target.snapshot.owner))
            .onClick(() => { void this.submit(); })
        }.width('100%')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.page)
    }.width('100%').height('100%').backgroundColor(Colors.sheetBackground)
  }
}
