import { AssistantChatStateMark, AssistantChatTitle, assistantSourceSymbol } from './AssistantChatMarks';
import { DirectionMembershipSheet } from './DirectionMembershipSheet';
import { isDirectionLeader } from '../core/ConversationPins';
import { AllChatActions, ChatActionTarget, ChatDirection } from '../models/AllChatActions';
import { LengthMetrics, SymbolGlyphModifier } from '@kit.ArkUI';
import { KeyCode } from '@kit.InputKit';
import { i18n } from '@kit.LocalizationKit';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr, trError } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { AdminSnapshot, AdminWorkspace } from '../models/AdminWorkspace';
import { AllChatGroup, allChatDetail, assistantChatSource, assistantChatSourceKey,
  assistantChatState, sidebarConversationTitle, SidebarTaskHistory } from '../models/AssistantRecentChats';
import { orthogonalAllAssistantChatGroups } from '../models/OrthogonalSidebarChats';
import { ClientModel } from '../models/ClientModel';
import { CONVERSATION_ORDER_UNSUPPORTED } from '../core/ConversationOrder';
import { toastCenter } from '../models/ToastCenter';
import { BoundRow, reconcileBoundRows } from '../models/RowBinding';
import { ResourceRow, Wire } from '../models/Wire';
import {
  clearBatchItems,
  computeBatchEligibility,
  createBatchSelectionState,
  enterBatchSelection,
  exitBatchSelection,
  isBatchItemSelected,
  reconcileBatchSelection,
  selectAllBatchItems,
  toggleBatchItem
} from '../core/BatchSelection';
import type { BatchDomainItemMeta, BatchSelectionState } from '../core/BatchSelection';
import { BatchSelectionBar } from './BatchSelectionBar';
import type { BatchActionDescriptor } from './BatchSelectionBar';
import { PersonaEmptyState } from './PersonaEmptyState';
import { PersonaSkeleton } from './PersonaSkeleton';

@ComponentV2
export struct PhoneAllChats {
  @Require @Param model: ClientModel;
  @Require @Param showDirectionBadges: boolean;
  @Require @Param history: SidebarTaskHistory;
  @Param keyboardCommand: string = '';
  @Param keyboardSeq: number = 0;
  @Event onClose: () => void = () => {};
  @Event onOpen: (row: ResourceRow) => void = () => {};
  @Local actions: AllChatActions = new AllChatActions();
  private noticeTimer: number = -1;
  @Local filter: string = 'all';
  @Local groups: AllChatGroup[] = [];
  @Local rows: BoundRow<ResourceRow>[] = [];
  @Local options: AdminWorkspace = new AdminWorkspace();
  @Local clock: number = Date.now();
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private paneWidth: number = 0;
  @Local private pressedRowKey: string = '';
  @Local private batchSelection: BatchSelectionState = createBatchSelectionState();
  @Local private batchBusy: boolean = false;
  @Local private reordering: boolean = false;
  @Local private orderSnapRev: number = 0;
  @Local private shiftHeld: boolean = false;
  @Local private focusedRowIndex: number = -1;
  @Local private directionSheetTarget: ChatActionTarget | undefined = undefined;
  private timer: number = -1;

  @Computed get isCompact(): boolean { return this.env.isCompactSlab || Tokens.isCompactWidth(this.paneWidth); }
  private owner: ClientModel | undefined = undefined;
  private scope: string = '';
  private generation: number = -1;
  private list: Scroller = new Scroller();

  aboutToAppear(): void {
    this.synchronize();
    this.timer = setInterval(() => { this.clock = Date.now(); }, 60000);
  }
  aboutToDisappear(): void { clearInterval(this.timer);clearTimeout(this.noticeTimer);this.actions.close();this.options.hide(); }
  @Monitor('model', 'model.profile', 'model.connected', 'model.conversations', 'model.features', 'model.mainId',
    'model.mainMachineId', 'model.sidebarConfig', 'model.conversationOrder', 'actions.hidden', 'history.revision') synchronize(): void {
    const scope = this.model.scope(), generation = this.model.connectionGeneration();
    const rebound = this.owner !== this.model || this.scope !== scope || this.generation !== generation;
    if (rebound) { this.filter = 'all'; this.reordering = false; this.directionSheetTarget = undefined; this.options.hide(); }
    const previous = this.owner, previousScope = this.scope;
    this.owner = this.model; this.scope = scope; this.generation = generation;
    this.actions.bind(this.model);
    const conversations=this.actions.hidden.length ? this.model.conversations.filter((r:ResourceRow) =>
      !this.actions.hidden.includes(new ChatActionTarget(this.model,r).key)) : this.model.conversations;
    const sidebarCfg = Wire.parse(this.model.sidebarConfig);
    this.groups = orthogonalAllAssistantChatGroups(conversations, this.model.mainId, this.model.mainMachineId,
      this.model.profile.id, this.model.profile.manager, this.model.features.includes('conversation_origin'),
      this.history.known(scope), this.model.conversationOrder, Wire.strings(sidebarCfg, 'leaders'),
      this.actions.supportsOrthogonalPins(this.model));
    this.bindRows(previous, previousScope);
    if (this.model.connected && !this.model.demo && !this.options.showsConversationOptions(this.model)) {
      this.options.open(this.model, 'conversation_options', true).catch(() => undefined);
    }
    this.history.refresh(this.model, true).catch(() => undefined);
  }
  private bindRows(previous: ClientModel | undefined, previousScope: string): void {
    const selected = this.groups.find((group: AllChatGroup) => group.id === this.filter);
    this.rows = reconcileBoundRows(this.rows, selected?.rows || [], (r: ResourceRow) => r.key(),
      previous, this.model, previousScope, this.scope);
    this.batchSelection = reconcileBatchSelection(this.batchSelection, this.visibleChatIds());
  }
  private visibleChatIds(): string[] {
    return this.rows.map((binding: BoundRow<ResourceRow>) => binding.key);
  }
  private shownSessionIds(): string[] {
    return this.rows.map((binding: BoundRow<ResourceRow>): string => binding.value.session || binding.value.id);
  }
  private isBackgroundSupervisorRow(row: ResourceRow): boolean {
    const bg = Wire.text(Wire.parse(this.model.sidebarConfig), 'background_supervisor');
    return !!bg && (row.session || row.id) === bg;
  }
  private reportOrderFailure(): void {
    Haptics.error();
    const msg = this.model.error === CONVERSATION_ORDER_UNSUPPORTED
      ? tr('conversation_order_unsupported')
      : tr('conversation_order_save_failed').replace('{error}', trError(this.model.error || 'failed'));
    toastCenter.error(msg);
  }
  private async stepRowOrder(row: ResourceRow, step: -1 | 1): Promise<void> {
    if (this.isBackgroundSupervisorRow(row)) return;
    const id = row.session || row.id;
    Haptics.selection();
    const ok = await this.model.stepConversation(id, step, this.shownSessionIds());
    if (!ok) {
      this.orderSnapRev++;
      this.reportOrderFailure();
    }
  }
  private async handleDragMove(from: number, to: number): Promise<void> {
    if (this.batchSelection.active) return;
    const fromRow = this.rows[from]?.value;
    const toRow = this.rows[to]?.value;
    if (!fromRow || !toRow || this.isBackgroundSupervisorRow(fromRow) || this.isBackgroundSupervisorRow(toRow)) {
      this.orderSnapRev++;
      this.bindRows(this.model, this.scope);
      return;
    }
    Haptics.selection();
    const ok = await this.model.moveConversation(this.shownSessionIds(), from, to);
    if (!ok) {
      this.orderSnapRev++;
      this.bindRows(this.model, this.scope);
      this.reportOrderFailure();
    }
  }
  private async resetOrderToActivityTime(): Promise<void> {
    Haptics.tap();
    const before = await this.model.resetConversationOrder();
    if (!before) {
      this.reportOrderFailure();
      return;
    }
    toastCenter.success(tr('conversation_order_reset_done'), tr('undo'), () => {
      if (this.model.conversationOrder.length > 0) {
        toastCenter.info(tr('conversation_order_undo_stale'));
        return;
      }
      this.model.saveConversationOrder(before).then((restored: boolean) => {
        if (!restored) this.reportOrderFailure();
      }).catch(() => {
        this.reportOrderFailure();
      });
    });
  }
  private focusedChatKey(): string {
    if (this.focusedRowIndex < 0 || this.focusedRowIndex >= this.rows.length) return '';
    return this.rows[this.focusedRowIndex].key;
  }
  private toggleChatBatchMode(): void {
    Haptics.selection();
    if (this.batchSelection.active) {
      this.batchSelection = exitBatchSelection();
      this.shiftHeld = false;
    } else {
      this.reordering = false;
      this.batchSelection = enterBatchSelection();
    }
  }
  private toggleReorderMode(): void {
    Haptics.selection();
    if (!this.reordering) {
      this.batchSelection = exitBatchSelection();
      this.shiftHeld = false;
    }
    this.reordering = !this.reordering;
  }
  private shiftFromClick(event?: ClickEvent): boolean {
    let fromClick = false;
    try {
      fromClick = event?.getModifierKeyState ? (event.getModifierKeyState(['Shift']) === true) : false;
    } catch (_) {
      fromClick = false;
    }
    return fromClick || this.shiftHeld;
  }
  private toggleChatSelected(key: string, event?: ClickEvent): void {
    Haptics.selection();
    this.batchSelection = toggleBatchItem(this.batchSelection, key, this.visibleChatIds(), this.shiftFromClick(event));
  }
  private chatSeenTarget(row: ResourceRow): [string, string] {
    const data = row.data();
    const machine = row.machine || Wire.text(data, 'machine_id');
    const session = row.session || Wire.text(data, 'session_id') || row.id;
    return [machine, session];
  }
  private canMarkChatSeen(row: ResourceRow): boolean {
    if (!this.model.connected) return false;
    const pair = this.chatSeenTarget(row);
    if (!pair[0] || !pair[1]) return false;
    const state = assistantChatState(row);
    return state === 'unread' || state === 'needs_you' || row.state === 'unread' || Wire.bool(row.data(), 'unread');
  }
  private async markConversationRowSeen(row: ResourceRow): Promise<boolean> {
    if (!this.model.connected) return false;
    const pair = this.chatSeenTarget(row);
    const machine = pair[0], session = pair[1];
    if (!machine || !session) return false;
    const path = '/api/v1/sessions/' + encodeURIComponent(machine) + '/' + encodeURIComponent(session) + '/seen';
    if (this.model.operationBlocked(path)) return false;
    const generation = this.model.connectionGeneration(), scope = this.model.scope();
    try {
      await this.model.repo().call(
        path,
        'POST',
        Wire.payload([], []),
        '',
        (): boolean => this.model.owns(generation, scope) && this.model.connected
      );
      return this.model.owns(generation, scope);
    } catch (_) {
      return false;
    }
  }
  private selectedChatBindings(): BoundRow<ResourceRow>[] {
    const picked = new Set<string>(this.batchSelection.selectedIds);
    return this.rows.filter((binding: BoundRow<ResourceRow>) => picked.has(binding.key));
  }
  private chatBatchActions(): BatchActionDescriptor[] {
    const meta: BatchDomainItemMeta[] = this.rows.map((binding: BoundRow<ResourceRow>): BatchDomainItemMeta => {
      const target = new ChatActionTarget(this.model, binding.value);
      return {
        id: binding.key,
        unread: this.canMarkChatSeen(binding.value),
        canMarkSeen: this.canMarkChatSeen(binding.value),
        canArchive: this.actions.canChangeChat(target)
      };
    });
    const eligibility = computeBatchEligibility('chats', this.batchSelection.selectedIds, meta);
    return [
      {
        id: 'mark_seen',
        label: tr('batch_action_mark_seen'),
        symbol: Symbols.check,
        enabled: eligibility.canMarkSeen,
        primary: true
      },
      {
        id: 'archive',
        label: tr('batch_action_archive'),
        symbol: $r('sys.symbol.archivebox'),
        enabled: eligibility.canArchive,
        destructive: true
      }
    ];
  }
  private async runChatsBatchMarkSeen(): Promise<void> {
    const targets = this.selectedChatBindings().filter((binding: BoundRow<ResourceRow>) => this.canMarkChatSeen(binding.value));
    if (!targets.length || this.batchBusy) return;
    this.batchBusy = true;
    let marked = 0;
    let failed = 0;
    try {
      for (const binding of targets) {
        const ok = await this.markConversationRowSeen(binding.value);
        if (ok) marked++;
        else failed++;
      }
      if (marked > 0) {
        Haptics.success();
        toastCenter.success(tr('batch_toast_chats_seen').replace('{count}', String(marked)));
        this.batchSelection = exitBatchSelection();
        this.shiftHeld = false;
        this.model.refresh().catch(() => {});
      }
      if (failed > 0 && marked === 0) {
        Haptics.error();
        toastCenter.error(tr(this.model.connected ? 'failed' : 'offline'));
      }
    } finally {
      this.batchBusy = false;
    }
  }
  private confirmChatsBatchArchive(): void {
    const targets = this.selectedChatBindings().filter((binding: BoundRow<ResourceRow>) =>
      this.actions.canChangeChat(new ChatActionTarget(this.model, binding.value))
    );
    if (!targets.length || this.batchBusy) return;
    this.getUIContext().showAlertDialog({
      title: tr('batch_confirm_archive_chats_title').replace('{count}', String(targets.length)),
      message: tr('batch_confirm_archive_chats_message'),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('batch_action_archive'),
        fontColor: Colors.danger,
        action: () => {
          void this.runChatsBatchArchive(targets);
        }
      }
    });
  }
  private async runChatsBatchArchive(targets: BoundRow<ResourceRow>[]): Promise<void> {
    if (!targets.length || this.batchBusy) return;
    this.batchBusy = true;
    let archived = 0;
    try {
      for (const binding of targets) {
        const target = new ChatActionTarget(this.model, binding.value);
        if (!this.actions.canChangeChat(target)) continue;
        this.actions.clearNotice();
        await this.actions.archive(target);
        if (this.actions.notice === 'phone_chat_archived' && !this.actions.failure) archived++;
      }
      if (archived > 0) {
        Haptics.success();
        toastCenter.success(tr('batch_toast_chats_archived').replace('{count}', String(archived)));
        this.batchSelection = exitBatchSelection();
        this.shiftHeld = false;
      }
    } finally {
      this.batchBusy = false;
    }
  }
  private handleChatBatchAction(actionId: string): void {
    if (actionId === 'mark_seen') {
      void this.runChatsBatchMarkSeen();
    } else if (actionId === 'archive') {
      this.confirmChatsBatchArchive();
    }
  }
  @Monitor('keyboardSeq')
  onChatKeyboardCommand(): void {
    if (!this.keyboardCommand) return;
    if (this.keyboardCommand === 'next' && this.rows.length > 0) {
      this.focusedRowIndex = (this.focusedRowIndex + 1) % this.rows.length;
      Haptics.tick();
    } else if (this.keyboardCommand === 'prev' && this.rows.length > 0) {
      this.focusedRowIndex = this.focusedRowIndex <= 0 ? this.rows.length - 1 : this.focusedRowIndex - 1;
      Haptics.tick();
    } else if (this.keyboardCommand === 'done' && this.focusedRowIndex >= 0 && this.rows[this.focusedRowIndex]) {
      const row = this.rows[this.focusedRowIndex].value;
      if (this.canMarkChatSeen(row)) {
        void this.markConversationRowSeen(row).then((ok: boolean) => {
          if (ok) {
            Haptics.success();
            toastCenter.success(tr('batch_toast_chats_seen').replace('{count}', '1'));
            this.model.refresh().catch(() => {});
          } else {
            Haptics.error();
            toastCenter.error(tr(this.model.connected ? 'failed' : 'offline'));
          }
        });
      }
    } else if (this.keyboardCommand === 'primary' && this.focusedRowIndex >= 0 && this.rows[this.focusedRowIndex]) {
      Haptics.selection();
      this.onOpen(this.rows[this.focusedRowIndex].value);
    } else if (this.keyboardCommand === 'select_all' && this.rows.length > 0) {
      Haptics.selection();
      this.batchSelection = selectAllBatchItems(this.visibleChatIds());
    } else if (this.keyboardCommand === 'escape' && this.batchSelection.active) {
      this.batchSelection = exitBatchSelection();
      this.shiftHeld = false;
    }
  }
  private handleChatsListKey(event: KeyEvent): void {
    if (event.keyCode === KeyCode.KEYCODE_SHIFT_LEFT || event.keyCode === KeyCode.KEYCODE_SHIFT_RIGHT) {
      this.shiftHeld = event.type === KeyType.Down;
      return;
    }
    if (event.type !== KeyType.Down) return;
    let ctrlOrMeta = event.metaKey > 0;
    if (!ctrlOrMeta) {
      try {
        ctrlOrMeta = event.getModifierKeyState ? (event.getModifierKeyState(['Ctrl']) === true) : false;
      } catch (_) {
        ctrlOrMeta = false;
      }
    }
    if (ctrlOrMeta && event.keyCode === KeyCode.KEYCODE_A && !this.env.hasActiveTextInput) {
      this.batchSelection = selectAllBatchItems(this.visibleChatIds());
      Haptics.selection();
      event.stopPropagation();
    } else if (event.keyCode === KeyCode.KEYCODE_ESCAPE && this.batchSelection.active) {
      this.batchSelection = exitBatchSelection();
      this.shiftHeld = false;
      event.stopPropagation();
    }
  }
  private choose(key: string): void {
    if (!this.groups.some((g: AllChatGroup) => g.id === key)) return;
    this.filter = key;
    this.bindRows(this.owner, this.scope);
    this.list.scrollEdge(Edge.Top);
  }
  private hasOptions(): boolean {
    return this.model.connected && !this.model.demo && this.options.showsConversationOptions(this.model) &&
      typeof this.options.assistantData['recent_task_chats'] === 'boolean';
  }
  private source(row: ResourceRow): string { return assistantChatSource(row, this.history.known(this.scope)); }
  private detail(row: ResourceRow): string {
    return allChatDetail(row, this.source(row), this.filter,
      this.model.language === 'default' ? i18n.System.getSystemLanguage() : this.model.language, this.clock, tr);
  }
  private spoken(row: ResourceRow): string {
    const src = this.source(row);
    return [sidebarConversationTitle(row,tr), this.filter !== 'all' && src ? tr(assistantChatSourceKey(src,true)) : '',
      this.detail(row)].filter((s:string) => !!s).join(tr('phone_sidebar_label_separator'));
  }
  private filterName(key: string): string {
    return tr(key === 'all' ? 'all' : key === 'mine' ? 'phone_all_chats_mine' :
      key === 'directions' ? 'phone_all_chats_directions_only' : assistantChatSourceKey(key));
  }
  @Builder displayMenu(snapshot: AdminSnapshot) {
    Menu() {
      MenuItemGroup({header:tr('phone_sidebar_recent_heading')}) {
        MenuItem({content:tr('phone_sidebar_show_scheduled')}).selectIcon(true).selected(Wire.bool(this.options.assistantData,'recent_task_chats'))
          .enabled(!this.options.saving && !this.model.operationBlocked('/api/v1/assistant'))
          .onClick(() => {
            if (this.hasOptions() && this.options.admits(snapshot,'/api/v1/assistant')) {
              this.options.setRecentTaskChats(snapshot,!Wire.bool(this.options.assistantData,'recent_task_chats')).catch(() => undefined);
            }
          }).id('phone_search.recent_task_chats')
      }
    }
  }
  @Builder heading() {
    Column({ space: Tokens.spaceS }) {
      Row() {
        Button({type:ButtonType.Circle}) { SymbolGlyph($r('sys.symbol.xmark')).fontSize('18vp').fontColor([Colors.ink]) }
          .width(40).height(40).padding(0).backgroundColor(Colors.surface)
          .border({width:PhoneStyle.surfaceEdgeWidth(0.5),color:PhoneStyle.cardBorder(this.env.dark),radius:20})
          .shadow(PhoneStyle.floatingElevation(this.env.dark))
          .responseRegion(ButtonStyles.touchRegion(40)).accessibilityText(tr('close')).id('all_chats.close').onClick(() => { Haptics.tap(); this.onClose(); })
        Blank().layoutWeight(1)
        if (this.rows.length > 1 && !this.batchSelection.active) Button({ type: ButtonType.Capsule }) {
          Text(tr(this.reordering ? 'conversation_order_reorder_done' : 'conversation_order_reorder'))
            .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(this.reordering ? Colors.onAction : Colors.link)
            .maxLines(1)
        }
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .margin({ right: Tokens.spaceXs })
        .backgroundColor(this.reordering ? Colors.action : Colors.surface)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCapsule })
        .shadow(PhoneStyle.floatingElevation(this.env.dark))
        .accessibilityText(tr(this.reordering ? 'conversation_order_reorder_done' : 'conversation_order_reorder'))
        .onClick(() => this.toggleReorderMode())
        .id('all_chats.toolbar.reorder')
        Button({ type: ButtonType.Capsule }) {
          Text(tr(this.batchSelection.active ? 'done' : 'batch_select_toggle'))
            .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(this.batchSelection.active ? Colors.onAction : Colors.link)
            .maxLines(1)
        }
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .margin({ right: this.hasOptions() ? Tokens.spaceXs : 0 })
        .backgroundColor(this.batchSelection.active ? Colors.action : Colors.surface)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCapsule })
        .shadow(PhoneStyle.floatingElevation(this.env.dark))
        .accessibilityText(tr('batch_select_toggle'))
        .onClick(() => this.toggleChatBatchMode())
        .id('all_chats.toolbar.select')
        if (this.hasOptions()) Button({type:ButtonType.Circle}) {
          Row({space:3}) {
            ForEach([0,1,2],(dot:number) => { Circle().width(3.5).height(3.5).fill(Colors.link) },(dot:number) => String(dot))
          }
        }.width(40).height(40).padding(0).backgroundColor(Colors.surface)
          .border({width:PhoneStyle.surfaceEdgeWidth(0.5),color:PhoneStyle.cardBorder(this.env.dark),radius:20})
          .shadow(PhoneStyle.floatingElevation(this.env.dark))
          .responseRegion(ButtonStyles.touchRegion(40)).accessibilityText(tr('phone_all_chats_display_options'))
          .bindMenu(this.displayMenu(this.options.capture('/api/v1/assistant'))).id('phone_search.display_options')
      }.width('100%').padding({left:Tokens.page,right:Tokens.page})
      // Keep the title out of the variable-width selection and reorder controls.
      Row({ space: Tokens.spaceS }) {
        Text(tr('flow_all_chats'))
          .fontSize(Tokens.typeSize('navTitle', this.isCompact))
          .minFontScale(Tokens.typeMinScale('navTitle')).maxFontScale(Tokens.typeMaxScale('navTitle'))
          .fontWeight(FontWeight.Medium).fontColor(Colors.ink).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
          .flexShrink(1)
        if (this.model.allChatsTotal()) {
          Text(this.model.allChatsTotal())
            .fontSize(Tokens.typeSize('secondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontFeature(Tokens.tabularNumerals).fontColor(Colors.secondary).maxLines(1)
            .accessibilityText(tr('phone_all_chats_total').replace('{count}', this.model.allChatsTotal()))
            .id('all_chats.total')
        }
      }.width('100%').justifyContent(FlexAlign.Center).padding({ left: 56, right: 56 })
    }.width('100%').constraintSize({minHeight:54}).margin({top:16})
  }
  @Builder filters() {
    Flex({wrap:FlexWrap.Wrap,alignItems:ItemAlign.Center,alignContent:FlexAlign.Center,space:{main:LengthMetrics.vp(6),cross:LengthMetrics.vp(6)}}) {
      ForEach(this.groups,(g: AllChatGroup) => {
        Button({type:ButtonType.Capsule}) {
          Row({space:4}) {
            SymbolGlyph(assistantSourceSymbol(g.id)).fontSize(Tokens.interfaceFontVp(13,this.env.fontScale)).fontColor([this.filter === g.id ? Colors.link : Colors.secondary])
            Text(this.filterName(g.id) + ' ' + String(g.rows.length)).fontSize(Tokens.typeSize('caption', this.isCompact)).minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontFeature(Tokens.tabularNumerals)
              .fontWeight(FontWeight.Medium).fontColor(this.filter === g.id ? Colors.link : Colors.secondary).maxLines(1)
          }
        }.constraintSize({minHeight:Tokens.controlCompact}).padding({left:12,right:12,top:4,bottom:4})
          .backgroundColor(this.filter === g.id ? Colors.selection : Colors.control)
          .border({width:PhoneStyle.surfaceEdgeWidth(0.5),color:this.filter === g.id ? Colors.needs : Colors.hairlineGlass,radius:Tokens.radiusCapsule})
          .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
          .accessibilityText(tr('phone_all_chats_filter_count').replace('{name}',this.filterName(g.id)).replace('{count}',String(g.rows.length)))
          .accessibilitySelected(this.filter === g.id).onClick(() => { Haptics.selection(); this.choose(g.id); }).id('all_chats.filter.'+g.id)
      },(g: AllChatGroup) => g.id+':'+String(g.rows.length))
    }.width('100%').padding({left:Tokens.page,right:Tokens.page,top:19,bottom:19}).id('all_chats.filters')
  }
  @Builder chat(binding: BoundRow<ResourceRow>) {
    Row({space:Tokens.inset}) {
      if (this.batchSelection.active) {
        Stack() {
          Circle()
            .width(22)
            .height(22)
            .fill(isBatchItemSelected(this.batchSelection, binding.key) ? Colors.action : Color.Transparent)
            .stroke(isBatchItemSelected(this.batchSelection, binding.key) ? Colors.action : Colors.secondary)
            .strokeWidth(1.5)
          if (isBatchItemSelected(this.batchSelection, binding.key)) {
            SymbolGlyph(Symbols.check).fontSize('12vp').fontColor([Colors.onAction])
          }
        }
        .width(24)
        .height(24)
        .flexShrink(0)
        .id('all_chats.row.check.' + (binding.value.session || binding.value.id))
      }
      Column({space:3}) {
        AssistantChatTitle({title:sidebarConversationTitle(binding.value,tr),source:this.source(binding.value),
          showDirectionBadges: this.showDirectionBadges,
          isDirection:isDirectionLeader(Wire.parse(this.model.sidebarConfig), binding.value.session || binding.value.id),
          identity:'all_chats.mark.'+(binding.value.session || binding.value.id)}).width('100%')
        if (this.detail(binding.value)) Text(this.detail(binding.value)).fontSize(Tokens.typeSize('caption', this.isCompact)).minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption',this.env.fontScale,this.isCompact)).fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary).maxLines(1).textOverflow({overflow:TextOverflow.Ellipsis})
      }.layoutWeight(1).alignItems(HorizontalAlign.Start)
      AssistantChatStateMark({state:assistantChatState(binding.value),identity:'all_chats.mark.'+(binding.value.session || binding.value.id)})
      if (this.reordering && !this.batchSelection.active && !this.isBackgroundSupervisorRow(binding.value)) {
        Row({ space: Tokens.spaceXs }) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.up)
              .fontSize(Tokens.interfaceFontVp(13, this.env.fontScale))
              .fontColor([this.shownSessionIds().indexOf(binding.value.session || binding.value.id) > 0 ? Colors.ink : Colors.tertiary])
          }
          .width(30).height(30).padding(0).backgroundColor(Colors.control)
          .responseRegion({ x: -7, y: -7, width: 44, height: 44 })
          .enabled(this.shownSessionIds().indexOf(binding.value.session || binding.value.id) > 0)
          .accessibilityText(tr('conversation_order_move_up'))
          .onClick(() => { this.stepRowOrder(binding.value, -1).catch(() => {}); })
          .id('all_chats.reorder.up.' + (binding.value.session || binding.value.id))

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.down)
              .fontSize(Tokens.interfaceFontVp(13, this.env.fontScale))
              .fontColor([this.shownSessionIds().indexOf(binding.value.session || binding.value.id) >= 0 &&
                this.shownSessionIds().indexOf(binding.value.session || binding.value.id) < this.rows.length - 1 ? Colors.ink : Colors.tertiary])
          }
          .width(30).height(30).padding(0).backgroundColor(Colors.control)
          .responseRegion({ x: -7, y: -7, width: 44, height: 44 })
          .enabled(this.shownSessionIds().indexOf(binding.value.session || binding.value.id) >= 0 &&
            this.shownSessionIds().indexOf(binding.value.session || binding.value.id) < this.rows.length - 1)
          .accessibilityText(tr('conversation_order_move_down'))
          .onClick(() => { this.stepRowOrder(binding.value, 1).catch(() => {}); })
          .id('all_chats.reorder.down.' + (binding.value.session || binding.value.id))
        }
        .flexShrink(0)
      }
    }.width('100%').constraintSize({minHeight:PhoneStyle.formSize(74,89,this.env.fontScale)}).padding({left:20,right:16,top:8,bottom:8}).alignItems(VerticalAlign.Center)
      .backgroundColor(
        this.pressedRowKey === binding.key
          ? Colors.pressOverlay
          : isBatchItemSelected(this.batchSelection, binding.key)
            ? Colors.selection
            : this.focusedChatKey() === binding.key
              ? Colors.needsWash
              : Color.Transparent
      )
      .animation(Motion.press(this.env.reduceMotion))
      .onTouch((event: TouchEvent) => {
        if (event.type === TouchType.Down) this.pressedRowKey = binding.key;
        else if (event.type === TouchType.Up || event.type === TouchType.Cancel) {
          if (this.pressedRowKey === binding.key) this.pressedRowKey = '';
        }
      })
      .accessibilityGroup(true).accessibilityText(this.spoken(binding.value)).onClick((event: ClickEvent) => {
        if (this.batchSelection.active) {
          this.toggleChatSelected(binding.key, event);
          return;
        }
        Haptics.tap();
        const row=binding.value;
        if (this.model.owns(this.generation,this.scope) && this.model.conversations.includes(row)) this.onOpen(row);
      }).id('all_chats.row.'+(binding.value.session || binding.value.id))
  }
  @Monitor('actions.notice') noticeChanged(): void {
    clearTimeout(this.noticeTimer);
    if (this.actions.notice) this.noticeTimer=setTimeout(() => this.actions.clearNotice(),7500);
  }
  private showConfirm(title: string, message: string, confirmLabel: string, onConfirm: () => void, destructive: boolean = false): void {
    const confirmButton: AlertDialogButtonBaseOptions = destructive
      ? { value: confirmLabel, fontColor: Colors.danger, action: onConfirm }
      : { value: confirmLabel, action: onConfirm };
    if (this.env.fontScale <= Tokens.interfaceFontMaxScale && !destructive) {
      this.getUIContext().showAlertDialog({ title, message, width: 250, alignment: DialogAlignment.Center, autoCancel: true, confirm: confirmButton });
    } else {
      this.getUIContext().showAlertDialog({ title, message, primaryButton: { value: tr('cancel'), action: () => {} }, secondaryButton: confirmButton });
    }
  }
  private confirmMakeDirection(target: ChatActionTarget): void {
    const row = this.actions.row(target);
    if (!row || !this.actions.canMakeDirection(target)) return;
    if (this.actions.supportsOrthogonalPins(target.client)) {
      this.directionSheetTarget = target;
      return;
    }
    this.showConfirm(tr('phone_chat_pin_title'), tr('phone_chat_pin_message'), tr('phone_chat_make_direction'),
      () => { this.actions.makeDirection(target).catch(() => {}); });
  }
  private confirmEndDirection(target: ChatActionTarget): void {
    const row = this.actions.row(target);
    if (!row || !this.actions.canEndDirection(target)) return;
    if (this.actions.supportsOrthogonalPins(target.client)) {
      this.directionSheetTarget = target;
      return;
    }
    const message = tr('phone_chat_unpin_message').replace('{name}', sidebarConversationTitle(row, tr)) +
      (this.actions.hasFiling() ? '\n' + tr('phone_chat_unpin_filing') : '');
    this.showConfirm(tr('phone_chat_unpin_title'), message, tr('phone_chat_end_direction'),
      () => { this.actions.endDirection(target).catch(() => {}); });
  }
  private confirmEndDirectionAndPin(target: ChatActionTarget): void {
    const row = this.actions.row(target);
    if (!row || !this.actions.canEndDirectionAndPin(target)) return;
    this.showConfirm(tr('phone_chat_convert_to_pin_title'), tr('phone_chat_convert_to_pin_message'), tr('phone_chat_convert_to_pin_confirm'),
      () => { this.actions.endDirectionAndPin(target).catch(() => {}); });
  }
  private triggerArchive(target: ChatActionTarget): void {
    const row = this.actions.row(target);
    if (!row || !this.actions.canChangeChat(target)) return;
    if (this.actions.isDirection(target)) {
      this.showConfirm(
        tr('phone_chat_archive_direction_title'),
        tr('phone_chat_archive_direction_message').replace('{name}', sidebarConversationTitle(row, tr)),
        tr('archive'),
        () => { this.actions.archive(target).catch(() => {}); },
        true
      );
      return;
    }
    this.actions.archive(target).catch(() => {});
  }
  @Builder moveMenu(target: ChatActionTarget) {
    Menu() {
      ForEach(this.actions.choices(target),(choice:ChatDirection) => {
        MenuItem({content:choice.name || tr('phone_new_chat_title')}).onClick(() => { this.actions.file(target,choice).catch(() => {}); })
          .id('all_chats.move.'+choice.id)
      },(choice:ChatDirection) => choice.id)
      MenuItem({content:tr('phone_chat_own')}).onClick(() => { this.actions.file(target,undefined).catch(() => {}); }).id('all_chats.move.own')
    }
  }
  @Builder rowMenu(bindingKey: string, target: ChatActionTarget) {
    Menu() {
      MenuItem({ content: tr('batch_select_row'), symbolStartIcon: new SymbolGlyphModifier(Symbols.check) })
        .onClick(() => {
          Haptics.selection();
          if (!this.batchSelection.active) this.batchSelection = enterBatchSelection(bindingKey);
          else this.toggleChatSelected(bindingKey);
        })
        .id('all_chats.action.select')
      if (this.actions.canPinConversation(target)) MenuItem({
        content: tr('phone_chat_pin_ordinary'),
        symbolStartIcon: new SymbolGlyphModifier($r('sys.symbol.pin'))
      }).onClick(() => { Haptics.selection(); this.actions.pinConversation(target).catch(() => {}); }).id('all_chats.action.pin_ordinary')
      if (this.actions.canUnpinConversation(target)) MenuItem({
        content: tr('phone_chat_unpin_ordinary'),
        symbolStartIcon: new SymbolGlyphModifier($r('sys.symbol.pin'))
      }).onClick(() => { Haptics.selection(); this.actions.unpinConversation(target).catch(() => {}); }).id('all_chats.action.unpin_ordinary')
      if (this.actions.canMakeDirection(target)) MenuItem({
        content: tr(this.actions.supportsOrthogonalPins(target.client) ? 'phone_chat_direction_settings' : 'phone_chat_make_direction'),
        symbolStartIcon: new SymbolGlyphModifier($r('sys.symbol.compass'))
      }).onClick(() => { Haptics.selection(); this.confirmMakeDirection(target); }).id('all_chats.action.make_direction')
      if (this.actions.canEndDirectionAndPin(target)) MenuItem({
        content: tr('phone_chat_convert_to_pin'),
        symbolStartIcon: new SymbolGlyphModifier($r('sys.symbol.pin'))
      }).onClick(() => { Haptics.selection(); this.confirmEndDirectionAndPin(target); }).id('all_chats.action.convert_to_pin')
      if (this.actions.canEndDirection(target)) MenuItem({
        content: tr(this.actions.supportsOrthogonalPins(target.client) ? 'phone_chat_direction_settings' : 'phone_chat_end_direction'),
        symbolStartIcon: new SymbolGlyphModifier($r('sys.symbol.compass'))
      }).onClick(() => { Haptics.selection(); this.confirmEndDirection(target); }).id('all_chats.action.end_direction')
      if (this.actions.legacyMoveChoices(target).length) MenuItem({content:tr('phone_chat_move'),builder:() => {this.moveMenu(target);}})
        .id('all_chats.action.move')
      if (this.actions.canChangeChat(target)) MenuItem({content:tr('archive'),symbolStartIcon:new SymbolGlyphModifier($r('sys.symbol.archivebox'))})
        .onClick(() => { Haptics.selection(); this.triggerArchive(target); }).id('all_chats.action.archive')
      if ((this.rows.length > 1 || this.model.conversationOrder.length > 0) && this.actions.row(target) &&
          !this.isBackgroundSupervisorRow(this.actions.row(target)!)) {
        MenuItemGroup() {
          if (this.rows.length > 1) {
            MenuItem({ content: tr('conversation_order_move_up'), symbolStartIcon: new SymbolGlyphModifier(Symbols.up) })
              .enabled(this.shownSessionIds().indexOf(target.session) > 0)
              .onClick(() => {
                const row = this.actions.row(target);
                if (row) this.stepRowOrder(row, -1).catch(() => {});
              })
              .id('all_chats.action.move_up')
            MenuItem({ content: tr('conversation_order_move_down'), symbolStartIcon: new SymbolGlyphModifier(Symbols.down) })
              .enabled(this.shownSessionIds().indexOf(target.session) >= 0 && this.shownSessionIds().indexOf(target.session) < this.rows.length - 1)
              .onClick(() => {
                const row = this.actions.row(target);
                if (row) this.stepRowOrder(row, 1).catch(() => {});
              })
              .id('all_chats.action.move_down')
          }
          if (this.model.conversationOrder.length > 0) {
            MenuItem({ content: tr('conversation_order_reset'), symbolStartIcon: new SymbolGlyphModifier($r('sys.symbol.clock')) })
              .onClick(() => { this.resetOrderToActivityTime().catch(() => {}); })
              .id('all_chats.action.reset_order')
          }
        }
      }
    }.width(250).subMenuExpandingMode(SubMenuExpandingMode.EMBEDDED_EXPAND)
  }
  @Builder swipeArchive(target: ChatActionTarget) {
    Button({type:ButtonType.Normal}) {
      Column({space:4}) {
        SymbolGlyph($r('sys.symbol.archivebox')).fontSize('20vp').fontColor([Colors.onAction])
        Text(tr('archive')).fontSize(Tokens.typeSize('caption', this.isCompact)).minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.onAction)
      }
    }.width(78).height('100%').padding(0).backgroundColor(Colors.action).accessibilityText(tr('archive'))
      .onClick(() => { Haptics.selection(); this.triggerArchive(target); }).id('all_chats.swipe.archive')
  }
  @Builder itemBody(binding: BoundRow<ResourceRow>) {
    Column() { this.chat(binding); Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({left:20,right:16}) }.width('100%')
  }
  @Builder listItem(binding: BoundRow<ResourceRow>,target: ChatActionTarget) {
    if (this.actions.canChangeChat(target) && !this.batchSelection.active) {
      ListItem() { this.itemBody(binding) }
        .swipeAction({end:{builder:() => {this.swipeArchive(target);},actionAreaDistance:80,onAction:() => {this.triggerArchive(target);}}})
        .bindContextMenu(this.rowMenu(binding.key, target),ResponseType.LongPress,{preview:MenuPreviewMode.IMAGE,placement:Placement.BottomLeft})
    } else {
      ListItem() { this.itemBody(binding) }
        .bindContextMenu(this.rowMenu(binding.key, target),ResponseType.LongPress,{preview:MenuPreviewMode.IMAGE,placement:Placement.BottomLeft})
    }
  }
  @Builder notice() {
    Row({space:8}) {
      Text(this.actions.notice==='from_hub' ? this.actions.detail : tr(this.actions.notice).replace('{name}',this.actions.detail)).fontSize(Tokens.typeSize('secondary', this.isCompact)).minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary',this.env.fontScale,this.isCompact))
        .fontColor(this.actions.failure ? Colors.danger : Colors.ink).flexShrink(1).id('all_chats.feedback')
      if (this.actions.undo) Button(tr('phone_chat_undo')).constraintSize({minHeight:38}).fontSize(Tokens.typeSize('buttonSecondary', this.isCompact)).minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary')).fontColor(Colors.link).backgroundColor(Color.Transparent)
        .responseRegion(ButtonStyles.barTouchRegion(38))
        .onClick(() => { Haptics.tap(); this.actions.undoMove().catch(() => {}); }).id('all_chats.action.undo')
    }.padding({left:16,right:16,top:9,bottom:9}).margin({left:16,right:16,bottom:16})
      .backgroundColor(Colors.toastSurface)
      .border({width:PhoneStyle.surfaceEdgeWidth(0.5),color:PhoneStyle.floatingBorder(this.env.dark),radius:Tokens.radiusSheetCard})
      .borderRadius(Tokens.radiusSheetCard)
      .shadow(PhoneStyle.floatingElevation(this.env.dark))
  }
  @Builder directionMembershipSheetBuilder() {
    if (this.directionSheetTarget) {
      DirectionMembershipSheet({
        actions: this.actions,
        target: this.directionSheetTarget,
        onClose: () => { this.directionSheetTarget = undefined; }
      })
    }
  }
  build() {
    Stack({alignContent:Alignment.Bottom}) {
    Column() {
      this.heading()
      List({scroller:this.list}) {
        if (this.hasOptions() && this.options.error) ListItem() {
          Text(trError(this.options.error)).fontSize(Tokens.typeSize('secondary', this.isCompact)).minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary',this.env.fontScale,this.isCompact)).fontColor(Colors.danger).width('100%')
            .padding({left:Tokens.page,right:Tokens.page}).id('phone_search.options_error')
        }
        ListItem() { this.filters() }
        ForEach(this.rows,(binding:BoundRow<ResourceRow>) => {
          this.listItem(binding,new ChatActionTarget(this.model,binding.value))
        },(binding:BoundRow<ResourceRow>) => binding.key + ':' + (this.batchSelection.active ? 's' : 'n') + ':' + (this.reordering ? 'r' : 'v') + ':' + (isBatchItemSelected(this.batchSelection, binding.key) ? '1' : '0') + ':' + (this.focusedChatKey() === binding.key ? 'f' : '0') + ':' + String(this.orderSnapRev))
          .onMove(this.batchSelection.active ? undefined : (from: number, to: number): void => {
            this.handleDragMove(from, to).catch(() => {});
          })
        if (!this.rows.length && !this.model.ready) {
          ListItem() {
            Column() {
              PersonaSkeleton({ variant: 'list_row', rows: 4, identity: 'all_chats.skeleton' })
            }.width('100%').padding({ left: Tokens.page, right: Tokens.page })
          }
        } else if (!this.rows.length) {
          ListItem() {
            PersonaEmptyState({
              symbol: Symbols.persona,
              title: this.filter === 'all' ? tr('phone_all_chats_empty') : tr('craft_empty_chats_title'),
              message: this.filter === 'all' ? tr('phone_all_chats_empty_detail') : tr('craft_empty_chats_hint'),
              actionLabel: this.filter !== 'all' ? tr('craft_empty_chats_show_all') : '',
              identity: 'all_chats.empty',
              onAction: () => { this.choose('all'); }
            })
          }
        }
      }.width('100%').layoutWeight(1).cachedCount(5).padding({ bottom: this.batchSelection.active ? 132 : 0 })
    }.width('100%').height('100%').backgroundColor(Colors.canvas)
      if (this.batchSelection.active) {
        Column() {
          BatchSelectionBar({
            selectedCount: this.batchSelection.selectedIds.length,
            totalCount: this.visibleChatIds().length,
            busy: this.batchBusy,
            actions: this.chatBatchActions(),
            barIdentity: 'all_chats.batch.bar',
            onSelectAll: () => { this.batchSelection = selectAllBatchItems(this.visibleChatIds()); },
            onClearAll: () => { this.batchSelection = clearBatchItems(this.batchSelection); },
            onCancel: () => { this.batchSelection = exitBatchSelection(); this.shiftHeld = false; },
            onAction: (actionId: string) => { this.handleChatBatchAction(actionId); }
          })
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, bottom: this.actions.notice ? 76 : Tokens.spaceM })
        .alignItems(HorizontalAlign.Center)
      }
      if (this.actions.notice) this.notice()
    }.width('100%').height('100%')
      .onAreaChange((_old: Area, area: Area) => {
        const w = Number(area.width);
        if (Number.isFinite(w) && w > 0 && Math.abs(w - this.paneWidth) > 0.5) this.paneWidth = w;
      })
      .onBlur(() => { this.shiftHeld = false; })
      .onKeyEvent((event: KeyEvent) => this.handleChatsListKey(event))
      .bindSheet(this.directionSheetTarget !== undefined, this.directionMembershipSheetBuilder(), {
        height: SheetSize.MEDIUM,
        dragBar: true,
        showClose: false,
        backgroundColor: Colors.sheetBackground,
        onWillDismiss: (d: DismissSheetAction) => { this.directionSheetTarget = undefined; d.dismiss(); },
        onDisappear: () => { this.directionSheetTarget = undefined; }
      })
      .id('shell.all_chats')
  }
}
