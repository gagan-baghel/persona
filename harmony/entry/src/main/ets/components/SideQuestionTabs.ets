import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { IconActions } from '../design/IconActions';
import { Symbols } from '../design/Symbols';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import {
  SideQuestionTabsStore,
  SideSessionRow,
  SideSessionsState,
  sideQuestionTabsStore
} from '../models/SideSessions';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import {
  formatSideQuestionPrompt,
  isAside,
  validateSidePrompt
} from '../core/SideChat';
import type {
  SideQuestionDraftState,
  SideQuestionQuote,
  SideQuestionTab
} from '../core/SideChat';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct SideQuestionTabsBar {
  @Require @Param parentModel: ClientModel;
  @Require @Param parentRow: ResourceRow;
  @Require @Param sides: SideSessionsState;
  @Param activeSideRow: ResourceRow | undefined = undefined;
  @Param activeTabId: string = '';
  @Param tabsStore: SideQuestionTabsStore = sideQuestionTabsStore;
  @Event onSelectSide: (row: ResourceRow) => void = () => {};
  @Event onSelectTab: (tabId: string) => void = () => {};
  @Event onClearSideRow: () => void = () => {};
  @Event onPromoted: (row: ResourceRow) => void = () => {};
  @Event onCloseAll: () => void = () => {};
  @Event onLink: (address: string) => void = () => {};

  @Local private historyOpen: boolean = false;
  @Local private sendingDraft: boolean = false;
  @Local private promoting: boolean = false;
  @Local private draftErrorKey: string = '';
  @Local private env: NativeEnvironment = nativeEnvironment;

  private openTabs(): readonly SideQuestionTab[] {
    return this.tabsStore.tabsFor(this.parentModel, this.parentRow);
  }

  private savedDrafts(): readonly SideQuestionTab[] {
    return this.tabsStore.draftsFor(this.parentModel, this.parentRow);
  }

  private activeDraft(): SideQuestionDraftState | undefined {
    const tab = this.openTabs().find((t: SideQuestionTab) => t.id === this.activeTabId);
    if (!tab || !tab.isDraft) return undefined;
    return this.tabsStore.draftState(tab.id);
  }

  private liveRowForTab(tabId: string): ResourceRow | undefined {
    const fromSides = this.sides.rows.find((entry: SideSessionRow) => entry.sessionId === tabId)?.row;
    if (fromSides) return fromSides;
    const pool = this.parentModel.sessions.concat(this.parentModel.conversations);
    return pool.find((item: ResourceRow) => (item.session || item.id) === tabId);
  }

  private tabTitle(tab: SideQuestionTab): string {
    if (tab.isDraft) return tr('side_question_new');
    const row = this.liveRowForTab(tab.id);
    if (row) {
      const t = row.title || Wire.text(row.data(), 'title');
      if (t.trim()) return t.trim();
    }
    return tr('side_question_action');
  }

  @Monitor('sides.rows', 'parentModel.sessions', 'parentModel.conversations', 'activeTabId')
  syncUnresolvedLiveTab(): void {
    if (!this.activeTabId || this.activeTabId.startsWith('draft:') || this.activeSideRow) return;
    const row = this.liveRowForTab(this.activeTabId);
    if (row) this.onSelectSide(row);
  }

  private selectTab(tab: SideQuestionTab): void {
    Haptics.tap();
    this.historyOpen = false;
    this.onSelectTab(tab.id);
    if (!tab.isDraft) {
      const row = this.liveRowForTab(tab.id);
      if (row) this.onSelectSide(row);
      else this.onClearSideRow();
    }
  }

  private closeTab(tabId: string): void {
    Haptics.tap();
    const nextId = this.tabsStore.closeTab(this.parentModel, this.parentRow, tabId);
    if (tabId === this.activeTabId) {
      if (!nextId) {
        this.onSelectTab('');
        this.onClearSideRow();
        return;
      }
      this.onSelectTab(nextId);
      const nextTab = this.openTabs().find((t: SideQuestionTab) => t.id === nextId);
      if (nextTab && !nextTab.isDraft) {
        const row = this.liveRowForTab(nextTab.id);
        if (row) this.onSelectSide(row);
        else this.onClearSideRow();
      }
    }
  }

  private createDraftTab(): void {
    if (!this.parentModel.canAskOnTheSide(this.parentRow)) return;
    Haptics.tap();
    this.historyOpen = false;
    this.draftErrorKey = '';
    const newId = this.tabsStore.openNewDraftTab(this.parentModel, this.parentRow);
    this.onSelectTab(newId);
  }

  private reopenDraft(tab: SideQuestionTab): void {
    Haptics.tap();
    this.historyOpen = false;
    this.tabsStore.reopenDraft(this.parentModel, this.parentRow, tab);
    this.onSelectTab(tab.id);
  }

  private reopenLiveSide(entry: SideSessionRow): void {
    Haptics.tap();
    this.historyOpen = false;
    const id = this.tabsStore.rememberLiveTab(this.parentModel, this.parentRow, entry.row);
    this.onSelectTab(id);
    this.onSelectSide(entry.row);
  }

  private async submitDraft(draft: SideQuestionDraftState): Promise<void> {
    if (this.sendingDraft) return;
    const prompt = formatSideQuestionPrompt(draft.question, draft.quotes);
    const check = validateSidePrompt(prompt);
    if (!check.valid) {
      this.draftErrorKey = check.errorKey;
      return;
    }
    this.sendingDraft = true;
    this.draftErrorKey = '';
    try {
      const created = await this.parentModel.askOnTheSide(this.parentRow, check.trimmed);
      const createdId = created.session || created.id;
      if (createdId) {
        this.tabsStore.replaceDraftWithSession(this.parentModel, this.parentRow, draft.id, createdId);
        this.onSelectSide(created);
        this.onSelectTab(createdId);
      }
      Haptics.success();
    } catch (err) {
      Haptics.error();
      const msg = (err as Error)?.message || 'side_chat_failed';
      this.draftErrorKey = msg;
    } finally {
      this.sendingDraft = false;
    }
  }

  private canPromoteActiveSide(): boolean {
    const row = this.activeSideRow;
    if (!row || this.promoting || this.activeDraft()) return false;
    const state = row.state || Wire.text(row.data(), 'state') || 'idle';
    return state !== 'working';
  }

  private isReadOnlyAsideActive(): boolean {
    const row = this.activeSideRow;
    if (!row || this.activeDraft()) return false;
    const data = row.data();
    return isAside(row.kind === 'conversation' || Wire.bool(data, 'assistant'), Wire.text(data, 'origin'));
  }

  private confirmPromote(): void {
    const row = this.activeSideRow;
    if (!row || !this.canPromoteActiveSide()) return;
    Haptics.tap();
    this.getUIContext().showAlertDialog({
      title: tr('side_question_promote'),
      message: tr('side_question_promote_confirm'),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('side_question_promote'),
        action: () => {
          void this.performPromote(row);
        }
      }
    });
  }

  private async performPromote(row: ResourceRow): Promise<void> {
    this.promoting = true;
    try {
      const promoted = await this.parentModel.promoteSideQuestion(row);
      const oldId = row.session || row.id;
      if (oldId) {
        this.tabsStore.closeTab(this.parentModel, this.parentRow, oldId);
      }
      Haptics.success();
      this.onPromoted(promoted);
    } catch (err) {
      Haptics.error();
      const detail = (err as Error)?.message || tr('failed');
      toastCenter.error(tr('side_question_promote_failed').replace('{error}', detail));
    } finally {
      this.promoting = false;
    }
  }

  @Builder tabPill(tab: SideQuestionTab) {
    Row({ space: Tokens.spaceXs }) {
      Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
        Text(this.tabTitle(tab))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(tab.id === this.activeTabId ? FontWeight.Medium : FontWeight.Normal)
          .fontColor(tab.id === this.activeTabId ? Colors.link : Colors.secondary)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .constraintSize({ maxWidth: 160 })
      }
      .constraintSize({ minHeight: Tokens.touch })
      .padding({ left: Tokens.spaceS, right: Tokens.spaceXs })
      .backgroundColor(Color.Transparent)
      .onClick(() => this.selectTab(tab))
      .id('chat.side.tab.' + tab.id)

      Button({ type: ButtonType.Circle }) {
        SymbolGlyph($r('sys.symbol.xmark'))
          .fontSize('12vp')
          .fontColor([Colors.tertiary])
      }
      .width(24)
      .height(24)
      .padding(0)
      .backgroundColor(Color.Transparent)
      .responseRegion(ButtonStyles.touchRegion(24))
      .accessibilityText(tr('side_question_close_tab'))
      .bindTips(tr('side_question_close_tab'))
      .onClick(() => this.closeTab(tab.id))
      .id('chat.side.tab.close.' + tab.id)
    }
    .padding({ right: Tokens.spaceXs })
    .borderRadius(Tokens.radiusControl)
    .backgroundColor(tab.id === this.activeTabId ? Colors.aiWash : Colors.control)
    .border({ width: Tokens.hairline, color: tab.id === this.activeTabId ? Colors.link : Colors.divider })
    .alignItems(VerticalAlign.Center)
  }

  @Builder quotePreviewCard(draft: SideQuestionDraftState, quote: SideQuestionQuote, index: number) {
    Row({ space: Tokens.spaceS }) {
      Rect().width(3).height(32).fill(Colors.ai).borderRadius(Tokens.radiusCapsule)
      Column({ space: 2 }) {
        if (quote.sourceUrl) {
          Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
            Text(quote.sourceLabel || quote.from || quote.sourceUrl)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.link)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .padding(0)
          .backgroundColor(Color.Transparent)
          .constraintSize({ minHeight: Tokens.touch })
          .accessibilityText(quote.sourceLabel || quote.from || quote.sourceUrl)
          .onClick(() => { if (quote.sourceUrl) this.onLink(quote.sourceUrl); })
        } else if (quote.from) {
          Text(quote.from)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .maxLines(1)
        }
        Text(quote.text)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.ink)
          .maxLines(3)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      Button({ type: ButtonType.Circle }) {
        SymbolGlyph(IconActions.symbol('remove')).fontSize('13vp').fontColor([Colors.secondary])
      }
      .width(24)
      .height(24)
      .padding(0)
      .backgroundColor(Color.Transparent)
      .responseRegion(ButtonStyles.touchRegion(24))
      .accessibilityText(tr('remove'))
      .onClick(() => this.tabsStore.removeDraftQuote(draft.id, index))
    }
    .width('100%')
    .padding(Tokens.spaceS)
    .borderRadius(Tokens.radiusControl)
    .backgroundColor(Colors.sheetCard)
    .border({ width: Tokens.hairline, color: Colors.divider })
  }

  @Builder draftComposer(draft: SideQuestionDraftState) {
    Column({ space: Tokens.gap }) {
      Text(tr('side_question_new'))
        .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('cardTitle'))
        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .fontWeight(FontWeight.Bold)
        .fontColor(Colors.ink)
      Text(tr('side_question_hint') + ' ' + tr('side_question_text_only'))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.secondary)

      ForEach(draft.quotes.slice(), (q: SideQuestionQuote, index: number) => {
        this.quotePreviewCard(draft, q, index)
      }, (q: SideQuestionQuote) => q.id || (draft.id + ':quote:' + q.text))

      TextArea({ text: draft.question, placeholder: tr('side_question_btw') })
        .width('100%')
        .constraintSize({ minHeight: 96 })
        .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyReading'))
        .maxFontScale(Tokens.typeMaxScale('bodyReading'))
        .fontColor(Colors.ink)
        .backgroundColor(Colors.control)
        .borderRadius(Tokens.radiusControl)
        .padding(Tokens.inset)
        .onChange((val: string) => {
          this.tabsStore.updateDraftQuestion(draft.id, val);
        })
        .id('chat.side.draft.input')

      if (this.draftErrorKey) {
        Text(tr(this.draftErrorKey))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
      }

      Row({ space: Tokens.spaceS }) {
        Blank().layoutWeight(1)
        Button(tr('send'), { type: ButtonType.Capsule })
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.onAction)
          .backgroundColor(Colors.action)
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
          .enabled(!this.sendingDraft && (draft.question.trim().length > 0 || draft.quotes.length > 0))
          .onClick(() => { void this.submitDraft(draft); })
          .id('chat.side.draft.send')
      }
      .width('100%')
    }
    .width('100%')
    .padding(Tokens.page)
    .alignItems(HorizontalAlign.Start)
    .id('chat.side.draft.composer')
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      Row({ space: Tokens.spaceXs }) {
        Scroll() {
          Row({ space: Tokens.spaceXs }) {
            ForEach(this.openTabs().slice(), (tab: SideQuestionTab) => {
              this.tabPill(tab)
            }, (tab: SideQuestionTab) => tab.id + ':' + (tab.isDraft ? 'd' : 's'))
          }
        }
        .layoutWeight(1)
        .scrollable(ScrollDirection.Horizontal)
        .scrollBar(BarState.Off)
        .accessibilityText(tr('side_question_tabs'))
        .id('chat.side.tabs')

        if (this.parentModel.canAskOnTheSide(this.parentRow)) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph($r('sys.symbol.plus')).fontSize('15vp').fontColor([Colors.ink])
          }
          .attributeModifier(ButtonStyles.icon)
          .width(Tokens.touch)
          .height(Tokens.touch)
          .accessibilityText(tr('side_question_new'))
          .bindTips(tr('side_question_new'))
          .onClick(() => this.createDraftTab())
          .id('chat.side.tabs.new')
        }

        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.list_bullet')).fontSize('15vp').fontColor([Colors.ink])
        }
        .attributeModifier(ButtonStyles.icon)
        .width(Tokens.touch)
        .height(Tokens.touch)
        .accessibilityText(tr('side_question_history'))
        .bindTips(tr('side_question_history'))
        .onClick(() => { Haptics.tap(); this.historyOpen = !this.historyOpen; })
        .id('chat.side.tabs.history')

        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.xmark')).fontSize('15vp').fontColor([Colors.ink])
        }
        .attributeModifier(ButtonStyles.icon)
        .width(Tokens.touch)
        .height(Tokens.touch)
        .accessibilityText(tr('close'))
        .onClick(() => { Haptics.tap(); this.onCloseAll(); })
        .id('chat.side.tabs.close_pane')
      }
      .width('100%')
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs })
      .alignItems(VerticalAlign.Center)

      if (!this.activeDraft() && this.activeSideRow) {
        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
        }) {
          if (this.isReadOnlyAsideActive()) {
            Text(tr('side_question_read_only_default'))
              .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('badge'))
              .maxFontScale(Tokens.typeMaxScale('badge'))
              .fontColor(Colors.secondary)
              .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
              .borderRadius(Tokens.radiusCapsule)
              .backgroundColor(Colors.control)
              .bindTips(tr('side_question_read_only_hint'))
              .id('chat.side.readonly_badge')
          }
          if (this.canPromoteActiveSide()) {
            Button(tr('side_question_promote'), { type: ButtonType.Capsule })
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.link)
              .backgroundColor(Colors.aiWash)
              .constraintSize({ minHeight: Tokens.touch })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .onClick(() => this.confirmPromote())
              .id('chat.side.promote')
          }
        }
        .width('100%')
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
      }

      if (this.historyOpen) {
        Column({ space: Tokens.spaceXs }) {
          ForEach(this.savedDrafts().slice(), (draftTab: SideQuestionTab, index: number) => {
            Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
              Text(tr('side_question_new'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.link)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .width('100%')
                .textAlign(TextAlign.Start)
            }
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .borderRadius(Tokens.radiusControl)
            .backgroundColor(Colors.sheetCard)
            .onClick(() => this.reopenDraft(draftTab))
            .id('chat.side.history.draft.' + draftTab.id)
          }, (draftTab: SideQuestionTab) => draftTab.id)

          ForEach(this.sides.rows, (entry: SideSessionRow) => {
            Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
              Text(entry.title)
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.ink)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .width('100%')
                .textAlign(TextAlign.Start)
            }
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .borderRadius(Tokens.radiusControl)
            .backgroundColor(Colors.sheetCard)
            .onClick(() => this.reopenLiveSide(entry))
            .id('chat.side.history.row.' + entry.sessionId)
          }, (entry: SideSessionRow) => entry.key + ':' + entry.title)

          if (this.sides.rows.length === 0 && this.savedDrafts().length === 0) {
            Text(tr('side_no_sessions'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .padding(Tokens.spaceM)
          }
        }
        .width('100%')
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM, bottom: Tokens.spaceXs })
        .backgroundColor(Colors.grouped)
        .border({ width: { bottom: Tokens.hairline }, color: Colors.divider })
        .id('chat.side.history_drawer')
      }

      if (this.activeDraft()) {
        this.draftComposer(this.activeDraft()!)
      } else if (!this.activeSideRow && !!this.activeTabId) {
        Row({ space: Tokens.spaceS }) {
          LoadingProgress().width(18).height(18).color(Colors.secondary)
          Text(tr('loading'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }
        .width('100%')
        .padding(Tokens.section)
        .justifyContent(FlexAlign.Center)
        .alignItems(VerticalAlign.Center)
        .id('chat.side.loading')
      } else if (!this.activeSideRow) {
        Column({ space: Tokens.gap }) {
          Text(tr('side_question_empty'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)
          if (this.parentModel.canAskOnTheSide(this.parentRow)) {
            Button(tr('side_question_new'), { type: ButtonType.Capsule })
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.link)
              .backgroundColor(Colors.aiWash)
              .constraintSize({ minHeight: Tokens.touch })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
              .onClick(() => this.createDraftTab())
              .id('chat.side.empty.new')
          }
        }
        .width('100%')
        .padding(Tokens.section)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      }
    }
    .width('100%')
  }
}

@ComponentV2
export struct ComposerQuoteBarRow {
  @Require @Param quoteRef: Record<string, Object>;
  @Param sending: boolean = false;
  @Param canAskSide: boolean = false;
  @Param beautifulStyle: boolean = false;
  @Param quoteRemoveSize: number = Tokens.touch;
  @Param compactSlab: boolean = false;
  @Event onAskSide: () => void = () => {};
  @Event onRemove: () => void = () => {};

  build() {
    Row({ space: Tokens.gap }) {
      Rect().width(3).height(28).fill(Colors.ai).borderRadius(Tokens.radiusCapsule)
      Column({ space: 2 }) {
        Text(tr(Wire.text(this.quoteRef, 'part') === 'selection' ? 'chat_lift_quote_part' : 'chat_lift_quote_whole')
          .replace('{author}', Wire.text(this.quoteRef, 'title')))
          .fontSize(Tokens.typeSize('caption', this.compactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary).maxLines(1)
        Text(Wire.text(this.quoteRef, 'text'))
          .fontSize(Tokens.typeSize('secondary', this.compactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.ink)
          .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis }).id('chat.context.quote.text')
      }.layoutWeight(1).alignItems(HorizontalAlign.Start)
      if (this.canAskSide) {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(Symbols.persona).fontSize(Tokens.symbolFont).fontColor([Colors.link])
        }.width(this.quoteRemoveSize).height(this.quoteRemoveSize).padding(0).backgroundColor(Color.Transparent)
          .accessibilityText(tr('side_question_action')).bindTips(tr('side_question_action'))
          .enabled(!this.sending).onClick(() => this.onAskSide()).id('chat.context.quote.ask_side')
      }
      Button({ type: ButtonType.Normal }) {
        SymbolGlyph(IconActions.symbol('remove')).fontSize(Tokens.symbolFont).fontColor([Colors.secondary])
      }.width(this.quoteRemoveSize).height(this.quoteRemoveSize).padding(0)
        .buttonStyle(ButtonStyleMode.TEXTUAL).backgroundColor(Color.Transparent)
        .accessibilityText(tr('chat_lift_remove_quote')).enabled(!this.sending)
        .id('chat.context.quote.remove').onClick(() => this.onRemove())
    }.width('100%').padding({ left: Tokens.inset, right: Tokens.fine, top: 3, bottom: 3 })
      .backgroundColor(this.beautifulStyle ? Colors.beautifulControl : Colors.control)
      .borderRadius(Tokens.inset).id('chat.context.quote')
  }
}
