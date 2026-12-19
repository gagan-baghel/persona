import { LengthMetrics } from '@kit.ArkUI';
import type { ClientModel } from '../models/ClientModel';
import { ChatMessage, ResourceRow, Wire } from '../models/Wire';
import type { SideSessionRow, SideSessionsState } from '../models/SideSessions';
import type { SideUnreadSummary } from '../core/SideFold';
import { SIDE_TEXT_MAX, validateSidePrompt } from '../core/SideChat';
import { Colors } from '../design/Colors';
import { Tokens } from '../design/Tokens';
import { Symbols } from '../design/Symbols';
import { ButtonStyles } from '../design/Controls';
import { tr } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { nativeEnvironment } from '../platform/NativeEnvironment';
import { toastCenter } from '../models/ToastCenter';
import { MarkdownText } from './MarkdownText';
import { AgentPendingCards } from './AgentPendingCards';
import { NeedsYouPulseDot, SessionWorkingDot, WorkingArcSpinner } from './StatusMotionMarks';

@ComponentV2
export struct SideSessionsChip {
  @Require @Param sides: SideSessionsState;
  @Event onOpen: () => void = () => {};

  private spokenLabel(): string {
    const title = tr('side_sessions_menu_title').replace('{count}', String(this.sides.count));
    if (!this.sides.needsYou) return title;
    return title + ' · ' + tr('side_sessions_needs_you_spoken');
  }

  build() {
    if (!this.sides.isEmpty) {
      Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
        Row({ space: Tokens.spaceXs }) {
          SymbolGlyph(Symbols.persona)
            .fontSize('14vp')
            .fontColor([Colors.secondary])
            .accessibilityLevel('no')
          Text(String(this.sides.count))
            .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontFeature(Tokens.tabularNumerals)
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(1)
          if (this.sides.needsYou) {
            Circle().width(6).height(6).fill(Colors.needs).accessibilityLevel('no')
          }
        }
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
        .backgroundColor(Colors.control)
        .borderRadius(Tokens.radiusCapsule)
      }
      .padding(0)
      .backgroundColor(Color.Transparent)
      .constraintSize({ minHeight: Tokens.touch })
      .accessibilityText(this.spokenLabel())
      .onClick(() => {
        Haptics.tap();
        this.onOpen();
      })
      .id('chat.side.sessions.chip')
    }
  }
}

@ComponentV2
export struct SideUnreadLine {
  @Require @Param summary: SideUnreadSummary;
  @Param fontScale: number = 1;
  @Event onOpenSide: (sideKey: string) => void = () => {};

  private countText(): string {
    return this.summary.count === 1
      ? tr('side_unread_count_one')
      : tr('side_unread_count_other').replace('{count}', String(this.summary.count));
  }

  private replyText(): string {
    return tr('side_unread_reply').replace('{title}', this.summary.latestTitle);
  }

  build() {
    if (this.summary.latestKey && this.summary.latestTitle) {
      Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(2) }
        }) {
          SymbolGlyph(Symbols.persona)
            .fontSize('12vp')
            .fontColor([Colors.link])
            .accessibilityLevel('no')
          Text(this.replyText())
            .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.link)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .flexShrink(1)
          if (this.summary.extraCount > 0) {
            Text(tr('side_unread_also_count').replace('{count}', String(this.summary.extraCount)))
              .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontFeature(Tokens.tabularNumerals)
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.link)
              .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: 1, bottom: 1 })
              .backgroundColor(Colors.selection)
              .borderRadius(Tokens.radiusBadge)
          }
        }
        .width('100%')
        .padding({ top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
      }
      .padding(0)
      .backgroundColor(Color.Transparent)
      .constraintSize({ minHeight: Tokens.touch })
      .width('100%')
      .accessibilityText(tr('side_unread_spoken').replace('{title}', this.summary.latestTitle))
      .onClick(() => {
        Haptics.tap();
        this.onOpenSide(this.summary.latestKey);
      })
      .id('agents.side.unread.' + this.summary.parentKey)
    } else {
      Row({ space: Tokens.spaceXs }) {
        SymbolGlyph(Symbols.persona)
          .fontSize('12vp')
          .fontColor([Colors.link])
          .accessibilityLevel('no')
        Text(this.countText())
          .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.link)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      .width('100%')
      .padding({ top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
      .id('agents.side.unread.count.' + this.summary.parentKey)
    }
  }
}

@ComponentV2
export struct SideSessionsSheet {
  @Require @Param sides: SideSessionsState;
  @Event onPick: (entry: SideSessionRow) => void = () => {};
  @Event onClose: () => void = () => {};

  private stateTone(state: string): ResourceColor {
    if (state === 'needs_you') return Colors.needs;
    if (state === 'working') return Colors.working;
    if (state === 'unread') return Colors.link;
    if (state === 'error') return Colors.danger;
    return Colors.secondary;
  }

  @Builder stateMark(entry: SideSessionRow) {
    Stack() {
      if (entry.state === 'needs_you') {
        NeedsYouPulseDot({ dotSize: 10, tint: Colors.needs, surface: Colors.sheetCard, bordered: false })
      } else if (entry.state === 'working') {
        SessionWorkingDot({ diameter: 12, tint: Colors.working, surface: Colors.sheetCard, active: true })
      } else {
        Circle().width(9).height(9).fill(this.stateTone(entry.state))
      }
    }.width(16).height(16)
  }

  build() {
    Column({ space: Tokens.gap }) {
      Row({ space: Tokens.gap }) {
        Text(tr('relation_side'))
          .fontSize(Tokens.typeSize('pageTitle', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('pageTitle'))
          .maxFontScale(Tokens.typeMaxScale('pageTitle'))
          .fontWeight(FontWeight.Bold)
          .fontColor(Colors.ink)
          .layoutWeight(1)
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.xmark')).fontSize('15vp').fontColor([Colors.ink])
        }
        .attributeModifier(ButtonStyles.icon)
        .width(Tokens.touch)
        .height(Tokens.touch)
        .accessibilityText(tr('close'))
        .onClick(() => { Haptics.tap(); this.onClose(); })
        .id('chat.side.sheet.close')
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.page })

      if (this.sides.rows.length === 0) {
        Column({ space: Tokens.gap }) {
          SymbolGlyph(Symbols.persona).fontSize('32vp').fontColor([Colors.tertiary])
          Text(tr('side_no_sessions'))
            .fontSize(Tokens.typeSize('cardTitle', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
          Text(tr('side_no_sessions_hint'))
            .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .padding(Tokens.section)
      } else {
        Scroll() {
          Column({ space: Tokens.gap }) {
            ForEach(this.sides.rows, (entry: SideSessionRow) => {
              Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
                Row({ space: Tokens.inset }) {
                  this.stateMark(entry)
                  Column({ space: Tokens.spaceXxs }) {
                    Flex({
                      wrap: FlexWrap.Wrap,
                      alignItems: ItemAlign.Center,
                      alignContent: FlexAlign.Center,
                      space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(2) }
                    }) {
                      Text(entry.title)
                        .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('bodyUi'))
                        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                        .fontWeight(FontWeight.Medium)
                        .fontColor(Colors.ink)
                        .maxLines(2)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                        .flexShrink(1)
                      if (entry.readOnlyAside) {
                        Text(tr('read_only'))
                          .fontSize(Tokens.typeSize('badge', nativeEnvironment.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('badge'))
                          .maxFontScale(Tokens.typeMaxScale('badge'))
                          .fontColor(Colors.secondary)
                          .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: 1, bottom: 1 })
                          .backgroundColor(Colors.subtle)
                          .borderRadius(Tokens.radiusBadge)
                      }
                    }
                    Text(tr(entry.stateLabelKey))
                      .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(this.stateTone(entry.state))
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                  }
                  .alignItems(HorizontalAlign.Start)
                  .layoutWeight(1)
                  SymbolGlyph(Symbols.expand).fontSize('13vp').fontColor([Colors.tertiary]).accessibilityLevel('no')
                }
                .width('100%')
                .padding(Tokens.inset)
                .backgroundColor(Colors.sheetCard)
                .borderRadius(Tokens.radiusCard)
              }
              .padding(0)
              .backgroundColor(Color.Transparent)
              .constraintSize({ minHeight: Tokens.touch })
              .width('100%')
              .onClick(() => {
                Haptics.tap();
                this.onPick(entry);
              })
              .id('chat.side.sheet.row.' + entry.sessionId)
            }, (entry: SideSessionRow) => `${entry.key}:${entry.state}:${entry.title}:${entry.readOnlyAside ? 1 : 0}`)
          }
          .width('100%')
          .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.section })
        }
        .width('100%')
        .layoutWeight(1)
        .align(Alignment.Top)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
  }
}

@ComponentV2
export struct AskOnSideSheetContent {
  @Require @Param model: ClientModel;
  @Require @Param targetRow: ResourceRow;
  @Event onCreated: (row: ResourceRow) => void = () => {};
  @Event onCancel: () => void = () => {};

  @Local private prompt: string = '';
  @Local private sending: boolean = false;
  @Local private errorKey: string = '';

  private submit(): void {
    const check = validateSidePrompt(this.prompt);
    if (!check.valid) {
      this.errorKey = check.errorKey;
      return;
    }
    if (this.sending) return;
    this.sending = true;
    this.errorKey = '';
    this.model.askOnTheSide(this.targetRow, check.trimmed)
      .then((created: ResourceRow) => {
        this.sending = false;
        Haptics.success();
        toastCenter.success(tr('side_chat_started'));
        if (this.model.detail) {
          toastCenter.info(tr('side_chat_not_sent').replace('{error}', this.model.detail));
        }
        this.onCreated(created);
      })
      .catch((err: Error) => {
        this.sending = false;
        Haptics.error();
        this.errorKey = err.message || 'side_chat_failed';
      });
  }

  build() {
    Column({ space: Tokens.inset }) {
      Row({ space: Tokens.gap }) {
        Column({ space: Tokens.spaceXxs }) {
          Text(tr('side_chat_title'))
            .fontSize(Tokens.typeSize('pageTitle', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('pageTitle'))
            .maxFontScale(Tokens.typeMaxScale('pageTitle'))
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.ink)
          Text(this.targetRow.title || tr('persona'))
            .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .alignItems(HorizontalAlign.Start)
        .layoutWeight(1)

        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.xmark')).fontSize('15vp').fontColor([Colors.ink])
        }
        .attributeModifier(ButtonStyles.icon)
        .width(Tokens.touch)
        .height(Tokens.touch)
        .enabled(!this.sending)
        .accessibilityText(tr('cancel'))
        .onClick(() => this.onCancel())
        .id('chat.ask_side.close')
      }
      .width('100%')

      Text(tr('side_chat_hint'))
        .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.secondary)
        .width('100%')

      TextArea({ text: this.prompt, placeholder: tr('side_chat_placeholder') })
        .maxLength(SIDE_TEXT_MAX)
        .width('100%')
        .constraintSize({ minHeight: 112, maxHeight: 220 })
        .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontColor(Colors.ink)
        .backgroundColor(Colors.sheetCard)
        .borderRadius(Tokens.radiusControl)
        .padding(Tokens.inset)
        .enabled(!this.sending)
        .onChange((value: string) => {
          this.prompt = value;
          if (this.errorKey) this.errorKey = '';
        })
        .id('chat.ask_side.input')

      if (this.errorKey) {
        Text(tr(this.errorKey))
          .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
          .width('100%')
          .id('chat.ask_side.error')
      }

      Flex({
        wrap: FlexWrap.Wrap,
        justifyContent: FlexAlign.End,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.gap), cross: LengthMetrics.vp(Tokens.gap) }
      }) {
        Button(tr('cancel'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
          .fontSize(Tokens.typeSize('buttonSecondary', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .fontColor(Colors.secondary)
          .constraintSize({ minHeight: Tokens.touch })
          .enabled(!this.sending)
          .onClick(() => this.onCancel())
          .id('chat.ask_side.cancel')

        Button({ type: ButtonType.Capsule }) {
          Row({ space: Tokens.spaceXs }) {
            if (this.sending) LoadingProgress().width(16).height(16).color(Colors.onAction)
            Text(tr('side_chat_ask'))
              .fontSize(Tokens.typeSize('buttonPrimary', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.onAction)
          }
          .padding({ left: Tokens.page, right: Tokens.page })
        }
        .backgroundColor(Colors.action)
        .constraintSize({ minHeight: Tokens.touch })
        .enabled(!this.sending && this.prompt.trim().length > 0)
        .onClick(() => this.submit())
        .id('chat.ask_side.submit')
      }
      .width('100%')
    }
    .width('100%')
    .padding(Tokens.page)
    .backgroundColor(Colors.sheetBackground)
  }
}

@ComponentV2
export struct SideSessionPage {
  @Require @Param parentModel: ClientModel;
  @Require @Param parentRow: ResourceRow;
  @Require @Param sideRow: ResourceRow;
  @Require @Param sides: SideSessionsState;
  @Param splitMode: boolean = false;
  @Param active: boolean = true;
  @Event onSelectSide: (entry: ResourceRow) => void = () => {};
  @Event onClose: () => void = () => {};
  @Event onSentToParent: () => void = () => {};
  @Event onInsertToMain?: (text: string) => void;
  @Event onLink: (address: string) => void = (_address: string) => {};
  @Event onScopedLink?: (address: string, manager: string) => void;

  @Local private sideModel: ClientModel | undefined = undefined;
  @Local private replyDraft: string = '';
  @Local private sending: boolean = false;
  private currentSideKey: string = '';

  aboutToAppear(): void {
    this.mountSide(this.sideRow);
  }

  aboutToDisappear(): void {
    this.teardownSide();
  }

  @Monitor('sideRow')
  sideRowChanged(): void {
    if (this.sideRow && this.sideRow.key() !== this.currentSideKey) {
      this.mountSide(this.sideRow);
    }
  }

  private mountSide(target: ResourceRow): void {
    this.teardownSide();
    if (!target || (!target.id && !target.session)) return;
    this.currentSideKey = target.key();
    this.sideModel = this.parentModel.createSideOverlayModel(target);
  }

  private teardownSide(): void {
    if (this.sideModel) {
      this.parentModel.releaseSideOverlayModel(this.sideModel);
      this.sideModel = undefined;
    }
    this.currentSideKey = '';
  }

  private isReadOnlyAsideTools(): boolean {
    const data = this.sideRow.data();
    const isAsst = this.sideRow.kind === 'conversation' || Wire.bool(data, 'assistant');
    return (isAsst && Wire.text(data, 'origin').trim() === 'aside') ||
      Wire.bool(data, 'read_only', Wire.bool(data, 'readonly'));
  }

  private isNonWritableSession(): boolean {
    const data = this.sideRow.data();
    if (Wire.bool(data, 'read_only', Wire.bool(data, 'readonly'))) return true;
    const caps = Wire.object(data, 'capabilities');
    if (Wire.has(data, 'capabilities') && Wire.has(caps, 'send') && !Wire.bool(caps, 'send')) return true;
    return this.sideModel ? !this.sideModel.canCompose() : false;
  }

  private isMissing(): boolean {
    const sid = this.sideRow.session || this.sideRow.id;
    if (!sid) return true;
    const pool = this.sideRow.kind === 'conversation' ? this.parentModel.conversations : this.parentModel.sessions;
    return !pool.some((item: ResourceRow) => (item.session || item.id) === sid && (!item.machine || !this.sideRow.machine || item.machine === this.sideRow.machine)) &&
      this.sides.rows.every((entry: SideSessionRow) => entry.sessionId !== sid);
  }

  private openSideLink(address: string): void {
    if (this.onScopedLink) {
      this.onScopedLink(address, this.sideModel?.profile.manager || this.parentModel.profile.manager);
    } else {
      this.onLink(address);
    }
  }

  private sendToMainLabel(): string {
    const pid = this.parentRow.session || this.parentRow.id;
    const isMain = this.parentRow.kind === 'conversation' && pid === this.parentModel.mainId;
    if (isMain) return tr('side_send_to_main');
    if (this.parentRow.title) return tr('side_send_to_parent') + ' · ' + this.parentRow.title;
    return tr('side_send_to_parent');
  }

  private sendReplyToParent(text: string): void {
    if (!text.trim()) return;
    this.parentModel.quoteSideReplyToParent(this.parentRow, this.sideRow, text)
      .then((ok: boolean) => {
        if (ok) {
          Haptics.success();
          toastCenter.success(tr('side_sent_to_parent'));
          this.onSentToParent();
        } else {
          toastCenter.error(tr(this.parentModel.error || 'failed'));
        }
      })
      .catch(() => toastCenter.error(tr('failed')));
  }

  private sendFollowUp(): void {
    if (!this.sideModel || this.isNonWritableSession() || this.sending || !this.replyDraft.trim()) return;
    const text = this.replyDraft.trim();
    this.sending = true;
    this.sideModel.send(undefined, text)
      .then((ok: boolean) => {
        this.sending = false;
        if (ok) {
          this.replyDraft = '';
          Haptics.tap();
        }
      })
      .catch(() => {
        this.sending = false;
        toastCenter.error(tr('failed'));
      });
  }

  @Builder switcherMenu() {
    Menu() {
      ForEach(this.sides.rows, (entry: SideSessionRow) => {
        MenuItem({ content: entry.title })
          .selectIcon(true)
          .selected(entry.sessionId === (this.sideRow.session || this.sideRow.id))
          .onClick(() => this.onSelectSide(entry.row))
      }, (entry: SideSessionRow) => entry.key + ':' + entry.title + ':' + entry.state + ':' + (entry.sessionId === (this.sideRow.session || this.sideRow.id) ? '1' : '0'))
    }
  }

  build() {
    Column({ space: 0 }) {
      Row({ space: Tokens.gap }) {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(this.splitMode ? Symbols.collapse : $r('sys.symbol.xmark'))
            .fontSize('15vp')
            .fontColor([Colors.ink])
        }
        .attributeModifier(ButtonStyles.icon)
        .width(Tokens.touch)
        .height(Tokens.touch)
        .accessibilityText(tr('close'))
        .onClick(() => {
          Haptics.tap();
          this.onClose();
        })
        .id('chat.side.page.close')

        if (this.sides.rows.length > 1) {
          Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
            Row({ space: Tokens.spaceXs }) {
              Text(this.sideRow.title || tr('relation_side'))
                .fontSize(Tokens.typeSize('cardTitle', nativeEnvironment.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontWeight(FontWeight.Bold)
                .fontColor(Colors.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .flexShrink(1)
              SymbolGlyph(Symbols.down).fontSize('12vp').fontColor([Colors.secondary]).accessibilityLevel('no')
            }
          }
          .padding(0)
          .backgroundColor(Color.Transparent)
          .constraintSize({ minHeight: Tokens.touch })
          .layoutWeight(1)
          .bindMenu(this.switcherMenu)
          .id('chat.side.page.switcher')
        } else {
          Text(this.sideRow.title || tr('relation_side'))
            .fontSize(Tokens.typeSize('cardTitle', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
        }

        if (this.isReadOnlyAsideTools()) {
          Text(tr('read_only'))
            .fontSize(Tokens.typeSize('badge', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('badge'))
            .maxFontScale(Tokens.typeMaxScale('badge'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.secondary)
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
            .backgroundColor(Colors.subtle)
            .borderRadius(Tokens.radiusCapsule)
            .id('chat.side.page.readonly_badge')
        }
      }
      .width('100%')
      .padding({ left: Tokens.inset, right: Tokens.page, top: Tokens.gap, bottom: Tokens.gap })
      .border({ width: { bottom: Tokens.divider }, color: Colors.divider })

      if (this.isReadOnlyAsideTools()) {
        Row({ space: Tokens.gap }) {
          SymbolGlyph($r('sys.symbol.lock_shield')).fontSize('15vp').fontColor([Colors.secondary]).accessibilityLevel('no')
          Column({ space: 2 }) {
            Text(tr('side_read_only'))
              .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
            Text(tr('side_read_only_hint'))
              .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
          }
          .alignItems(HorizontalAlign.Start)
          .layoutWeight(1)
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.gap })
        .backgroundColor(Colors.subtle)
        .border({ width: { bottom: Tokens.divider }, color: Colors.divider })
        .id('chat.side.page.provenance')
      }

      if (this.isMissing() && (!this.sideModel || this.sideModel.messages.length === 0)) {
        Column({ space: Tokens.gap }) {
          SymbolGlyph(Symbols.persona).fontSize('32vp').fontColor([Colors.tertiary])
          Text(tr('side_gone_title'))
            .fontSize(Tokens.typeSize('cardTitle', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
          Text(tr('side_gone_message'))
            .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .padding(Tokens.section)
      } else if (this.sideModel) {
        Scroll() {
          Column({ space: Tokens.inset }) {
            if (this.sideModel.chatHistoryLoading && this.sideModel.messages.length === 0) {
              Row({ space: Tokens.gap }) {
                LoadingProgress().width(18).height(18).color(Colors.secondary)
                Text(tr('loading'))
                  .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.secondary)
              }
              .width('100%')
              .padding(Tokens.page)
            }

            ForEach(this.sideModel.messages, (msg: ChatMessage) => {
              Column({ space: Tokens.spaceXs }) {
                if (msg.role === 'user' && msg.text) {
                  Row() {
                    Text(msg.text)
                      .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('bodyUi'))
                      .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                      .fontColor(Colors.ink)
                      .padding(Tokens.inset)
                      .backgroundColor(Colors.selection)
                      .borderRadius(Tokens.radiusCard)
                      .constraintSize({ maxWidth: '88%' })
                      .copyOption(CopyOptions.LocalDevice)
                  }
                  .width('100%')
                  .justifyContent(FlexAlign.End)
                } else if (msg.role === 'assistant' && msg.text) {
                  Column({ space: Tokens.spaceS }) {
                    MarkdownText({
                      text: msg.text,
                      streaming: msg.running,
                      transcript: true,
                      agentTranscript: this.sideRow.kind === 'session' && !Wire.bool(this.sideRow.data(), 'assistant'),
                      ownMessage: false,
                      messageId: msg.id,
                      onLink: (address: string) => this.openSideLink(address)
                    })
                    if (!msg.running && msg.text.trim()) {
                      Flex({
                        wrap: FlexWrap.Wrap,
                        justifyContent: FlexAlign.Start,
                        alignItems: ItemAlign.Center,
                        alignContent: FlexAlign.Center,
                        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
                      }) {
                        if (this.onInsertToMain) {
                          Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
                            Row({ space: Tokens.spaceXs }) {
                              SymbolGlyph(Symbols.plus)
                                .fontSize('13vp')
                                .fontColor([Colors.ink])
                                .accessibilityLevel('no')
                              Text(tr('side_question_insert'))
                                .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                                .minFontScale(Tokens.typeMinScale('label'))
                                .maxFontScale(Tokens.typeMaxScale('label'))
                                .fontWeight(FontWeight.Medium)
                                .fontColor(Colors.ink)
                                .maxLines(1)
                                .textOverflow({ overflow: TextOverflow.Ellipsis })
                            }
                            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                            .backgroundColor(Colors.control)
                            .borderRadius(Tokens.radiusCapsule)
                          }
                          .padding(0)
                          .backgroundColor(Color.Transparent)
                          .constraintSize({ minHeight: Tokens.touch })
                          .accessibilityText(tr('side_question_insert'))
                          .onClick(() => { Haptics.tap(); this.onInsertToMain!(msg.text); })
                          .id('chat.side.insert_to_main.' + msg.id)
                        }
                        Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
                          Row({ space: Tokens.spaceXs }) {
                            SymbolGlyph($r('sys.symbol.arrowshape_turn_up_left'))
                              .fontSize('13vp')
                              .fontColor([Colors.link])
                              .accessibilityLevel('no')
                            Text(this.sendToMainLabel())
                              .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                              .minFontScale(Tokens.typeMinScale('label'))
                              .maxFontScale(Tokens.typeMaxScale('label'))
                              .fontWeight(FontWeight.Medium)
                              .fontColor(Colors.link)
                              .maxLines(1)
                              .textOverflow({ overflow: TextOverflow.Ellipsis })
                          }
                          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                          .backgroundColor(Colors.control)
                          .borderRadius(Tokens.radiusCapsule)
                        }
                        .padding(0)
                        .backgroundColor(Color.Transparent)
                        .constraintSize({ minHeight: Tokens.touch })
                        .onClick(() => this.sendReplyToParent(msg.text))
                        .id('chat.side.send_to_main.' + msg.id)
                      }
                      .width('100%')
                    }
                  }
                  .width('100%')
                  .alignItems(HorizontalAlign.Start)
                } else if (msg.role === 'work' && msg.running) {
                  Row({ space: Tokens.spaceXs }) {
                    WorkingArcSpinner({ diameter: 14, tint: Colors.working, surface: Color.Transparent, showCoreDot: false })
                    Text(tr('working'))
                      .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                  }
                }
              }
              .width('100%')
            }, (msg: ChatMessage) => msg.id + ':' + msg.role + ':' + String(msg.running) + ':' + msg.text)
          }
          .width('100%')
          .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.page, bottom: Tokens.section })
        }
        .width('100%')
        .layoutWeight(1)
        .align(Alignment.Top)

        if (!this.isNonWritableSession() && this.sideModel.selected.kind === 'session') {
          AgentPendingCards({
            model: this.sideModel,
            room: 220,
            keyboard: false,
            admission: () => this.active && !!this.sideModel && this.sideModel.canSend(),
            onLink: (address: string) => this.onLink(address),
            onScopedLink: (address: string, manager: string) => {
              if (this.onScopedLink) {
                this.onScopedLink(address, manager || this.sideModel?.profile.manager || this.parentModel.profile.manager);
              } else {
                this.onLink(address);
              }
            }
          }).padding({ left: Tokens.gap, right: Tokens.gap })
        }

        if (!this.isNonWritableSession() && this.sideModel.canCompose()) {
          Row({ space: Tokens.gap }) {
            TextInput({ text: this.replyDraft, placeholder: tr('side_chat_placeholder') })
              .layoutWeight(1)
              .constraintSize({ minHeight: Tokens.touch })
              .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(Tokens.radiusCapsule)
              .padding({ left: Tokens.page, right: Tokens.page })
              .enabled(!this.sending)
              .onChange((v: string) => this.replyDraft = v)
              .onSubmit(() => this.sendFollowUp())
              .id('chat.side.composer.input')

            Button({ type: ButtonType.Circle }) {
              SymbolGlyph(Symbols.send).fontSize('17vp').fontColor([Colors.onAction])
            }
            .width(Tokens.touch)
            .height(Tokens.touch)
            .backgroundColor(Colors.action)
            .enabled(!this.sending && this.replyDraft.trim().length > 0)
            .accessibilityText(tr('send'))
            .onClick(() => this.sendFollowUp())
            .id('chat.side.composer.send')
          }
          .width('100%')
          .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.page })
          .border({ width: { top: Tokens.divider }, color: Colors.divider })
          .backgroundColor(Colors.surface)
        }
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.canvas)
  }
}
