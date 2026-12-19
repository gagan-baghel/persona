import { secondaryAction, secondaryPlacementLayout } from '../core/SecondaryPlacements';
import type { UIPlacementFormFactor } from '../core/UIPlacementProjection';
import { SecondaryMore } from './SecondaryPlacementActions';
import { pasteboard } from '@kit.BasicServicesKit';
import { LengthMetrics } from '@kit.ArkUI';
import { i18n } from '@kit.LocalizationKit';
import type {
  HistoryAnswerPair,
  HistoryPrimaryLink,
  NotificationDeliveryBadge,
  NotificationFallbackBadge,
  UnifiedHistoryItem
} from '../core/AssistantNotifications';
import { clientLocale } from '../core/ClientLocale';
import type {
  HistoryDayGroup,
  HistoryDisplayRow,
  HistoryKindFilter,
  HistoryRoutineRunRow,
  HistorySemanticTone
} from '../core/InboxHistoryTab';
import {
  DEFAULT_HISTORY_FILTER,
  HISTORY_FILTER_OPTIONS,
  filterHistoryItems,
  findRunHoldingItemId,
  formatAnsweredViaText,
  formatOutcomeText,
  groupHistoryByDay,
  historyItemTone,
  historyKindLabelKey,
  historyRowTypeLabelKey,
  resolveFocusedHistoryItemId
} from '../core/InboxHistoryTab';
import { formatDayHeading, formatWhen, formatWhenExact } from '../core/TimeRule';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import type { PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { AssistantNotificationsStore, assistantNotificationsStore } from '../models/AssistantNotificationsStore';
import { ActiveRecordingsStore, activeRecordingsStore } from '../models/ActiveRecordingsStore';
import { toastCenter } from '../models/ToastCenter';
import { ClientModel } from '../models/ClientModel';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

const RELATIVE_TIME_TICK_MS = 15000;

@ComponentV2
export struct AssistantNotificationsPage {
  @Require @Param model: ClientModel;
  @Param placementFormFactor: UIPlacementFormFactor = 'compact';
  @Param embedded: boolean = false;
  @Param visible: boolean = true;
  @Param focusId: string = '';
  @Param focusSeq: number = 0;
  @Param externalRefreshSeq: number = 0;
  @Param waitingCardIds: string[] = [];
  @Event onOpenSession: (row: ResourceRow) => void = () => {};
  @Event onOpenTodo: (todoId: string) => void = () => {};
  @Event onOpenTaskRun: (taskId: string, runId?: string) => void = () => {};
  @Event onOpenLink: (url: string) => void = () => {};
  @Event onOpenSettings: () => void = () => {};
  @Event onOpenWeeklyReview: (reviewId?: string) => void = () => {};
  @Event onClose: () => void = () => {};

  @Local private store: AssistantNotificationsStore = assistantNotificationsStore;
  @Local private activeRecordings: ActiveRecordingsStore = activeRecordingsStore;
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private kindFilter: HistoryKindFilter = DEFAULT_HISTORY_FILTER;
  @Local private searchQuery: string = '';
  @Local private refreshing: boolean = false;
  @Local private pressedId: string = '';
  @Local private focusedEntryId: string = '';
  @Local private expandedRunIds: string[] = [];
  @Local private historyDays: HistoryDayGroup[] = [];
  @Local private totalFilteredCount: number = 0;
  @Local private detailsOpen: boolean = false;
  @Local private selectedItem: UnifiedHistoryItem | null = null;
  @Local private rawExpanded: boolean = true;
  @Local private copiedFeedback: boolean = false;
  @Local private tickerMs: number = Date.now();
  @Local private searchFocused: boolean = false;
  private listScroller: Scroller = new Scroller();
  private appliedFocusToken: string = '';
  private tickerId: number = -1;

  private isScreenActive(): boolean {
    return this.visible && this.env.foreground;
  }

  private syncLifecycleState(): void {
    const active = this.isScreenActive();
    this.store.setForeground(this.env.foreground);
    this.store.setVisible(this.visible);
    if (active) {
      this.tickerMs = Date.now();
      this.startTicker();
    } else {
      this.stopTicker();
    }
  }

  aboutToAppear(): void {
    this.tickerMs = Date.now();
    this.store.configure(this.model);
    this.store.setWaitingCardIds(this.waitingSet());
    this.activeRecordings.configure(this.model);
    if (this.isScreenActive()) {
      this.activeRecordings.refresh(this.model).catch(() => undefined);
    }
    this.recomputeView();
    this.syncFocusLanding();
    this.syncLifecycleState();
  }

  aboutToDisappear(): void {
    this.stopTicker();
    this.setSearchFocused(false);
    this.store.setVisible(false);
  }

  private startTicker(): void {
    if (this.tickerId !== -1 || !this.isScreenActive()) return;
    this.tickerId = setInterval(() => {
      if (this.isScreenActive()) {
        this.tickerMs = Date.now();
      }
    }, RELATIVE_TIME_TICK_MS);
  }

  private stopTicker(): void {
    if (this.tickerId !== -1) {
      clearInterval(this.tickerId);
      this.tickerId = -1;
    }
  }

  @Monitor('env.foreground', 'visible')
  onVisibilityChanged(): void {
    this.syncLifecycleState();
  }

  private setSearchFocused(focused: boolean): void {
    if (this.searchFocused === focused) return;
    this.searchFocused = focused;
    if (focused) this.env.enterTextInput();
    else this.env.leaveTextInput();
  }

  @Monitor('model', 'model.profile', 'model.connected', 'model.demo')
  onModelScopeChanged(): void {
    this.store.configure(this.model);
    this.store.setWaitingCardIds(this.waitingSet());
    this.activeRecordings.configure(this.model);
    this.recomputeView();
  }

  @Monitor('model.todos', 'model.machines', 'model.mainMachineId', 'model.conversations', 'model.sessions', 'model.language')
  onDestinationsChanged(): void {
    this.store.syncSnapshot(this.model);
    this.recomputeView();
  }

  @Monitor('waitingCardIds')
  onWaitingIdsChanged(): void {
    this.store.setWaitingCardIds(this.waitingSet());
    this.recomputeView();
  }

  @Monitor('store.historyItems', 'kindFilter', 'searchQuery', 'tickerMs')
  onHistoryProjectionChanged(): void {
    this.recomputeView();
    this.syncFocusLanding();
  }

  @Monitor('focusId', 'focusSeq')
  onFocusLandingChanged(): void {
    this.syncFocusLanding();
  }

  @Monitor('externalRefreshSeq')
  onExternalRefreshChanged(): void {
    if (this.embedded && this.externalRefreshSeq > 0) {
      void this.refreshList();
    }
  }

  private waitingSet(): Set<string> {
    const out = new Set<string>();
    for (let i = 0; i < this.waitingCardIds.length; i += 1) {
      const id = this.waitingCardIds[i];
      if (!id) continue;
      out.add(id);
      if (id.startsWith('ix:')) {
        out.add(id.slice(3));
      } else if (id.startsWith('todo:')) {
        out.add(id.slice('todo:'.length));
      } else if (id.startsWith('decision:')) {
        out.add(id.slice('decision:'.length));
      } else {
        out.add('ix:' + id);
        out.add('todo:' + id);
        out.add('decision:' + id);
      }
    }
    return out;
  }

  private activeLocale(): string {
    const lang = (this.model.language || '').trim();
    if (lang && lang !== 'default') {
      return clientLocale(lang);
    }
    try {
      return clientLocale(i18n.System.getSystemLanguage());
    } catch {
      return clientLocale('');
    }
  }

  private recomputeView(): void {
    const filtered = filterHistoryItems(this.store.historyItems, this.kindFilter, this.searchQuery, tr);
    this.totalFilteredCount = filtered.length;
    this.historyDays = groupHistoryByDay(filtered, this.tickerMs);
    if (this.detailsOpen && this.selectedItem) {
      const targetId = this.selectedItem.id;
      const fresh = this.store.historyItems.find((item: UnifiedHistoryItem) => item.id === targetId);
      if (fresh) {
        this.selectedItem = fresh;
      }
    }
  }

  private syncFocusLanding(): void {
    const cleanFocus = this.focusId.trim();
    if (!cleanFocus) {
      this.focusedEntryId = '';
      this.appliedFocusToken = '';
      return;
    }
    const token = String(this.focusSeq) + ':' + cleanFocus;
    const target = resolveFocusedHistoryItemId(this.store.historyItems, cleanFocus);
    if (!target || this.appliedFocusToken === token) return;
    this.appliedFocusToken = token;
    this.kindFilter = DEFAULT_HISTORY_FILTER;
    this.searchQuery = '';
    this.focusedEntryId = target;
    this.recomputeView();
    const holdingRunId = findRunHoldingItemId(this.historyDays, target);
    if (holdingRunId && !this.isRunExpanded(holdingRunId)) {
      this.expandedRunIds = this.expandedRunIds.concat([holdingRunId]);
    }
    const groupIdx = this.findDayGroupIndexForItem(target);
    if (groupIdx >= 0) {
      Promise.resolve().then(() => {
        try { this.listScroller.scrollToIndex(groupIdx, true, ScrollAlign.START); } catch (_) {}
      });
    }
  }

  private findDayGroupIndexForItem(targetId: string): number {
    for (let g = 0; g < this.historyDays.length; g += 1) {
      const rows = this.historyDays[g].rows;
      for (let r = 0; r < rows.length; r += 1) {
        const row = rows[r];
        if (row.kind === 'single' && row.item.id === targetId) return g;
        if (row.kind === 'run' && row.items.some((child: UnifiedHistoryItem) => child.id === targetId)) {
          return g;
        }
      }
    }
    return -1;
  }

  private isRunExpanded(runId: string): boolean {
    return this.expandedRunIds.includes(runId);
  }

  private toggleRunExpanded(runId: string): void {
    Haptics.selection();
    if (this.isRunExpanded(runId)) {
      this.expandedRunIds = this.expandedRunIds.filter((id: string) => id !== runId);
    } else {
      this.expandedRunIds = this.expandedRunIds.concat([runId]);
    }
  }

  private cardRim(): ResourceColor {
    return this.env.dark ? (Colors.styleEdge || Colors.hairlineGlass) : PhoneStyle.cardBorder(this.env.dark);
  }

  private hasActiveFilter(): boolean {
    return this.kindFilter !== 'all' || this.searchQuery.trim().length > 0;
  }

  private resetFilters(): void {
    Haptics.selection();
    this.kindFilter = DEFAULT_HISTORY_FILTER;
    this.searchQuery = '';
  }

  private resolvedTitle(item: UnifiedHistoryItem): string {
    return item.title || tr(item.untitledFallbackKey);
  }

  private resolvedSource(item: UnifiedHistoryItem): string {
    if (item.sourceIsMainChat) return tr('history_details_main_chat');
    return item.sourceLabel;
  }

  private tileBackground(tone: HistorySemanticTone): ResourceColor {
    if (tone === 'ok') return Colors.unreadWash;
    if (tone === 'failed') return Colors.dangerWash;
    if (tone === 'notice') return Colors.needsWash;
    return Colors.control;
  }

  private tileForeground(tone: HistorySemanticTone): ResourceColor {
    if (tone === 'ok') return Colors.unread;
    if (tone === 'failed') return Colors.danger;
    if (tone === 'notice') return Colors.needs;
    return Colors.secondary;
  }

  private itemSymbol(item: UnifiedHistoryItem): Resource {
    if (item.kind === 'routine_push') {
      return item.runStatus === 'failed'
        ? $r('sys.symbol.exclamationmark_circle')
        : Symbols.waiting;
    }
    if (item.kind === 'needs_user') {
      return $r('sys.symbol.list_checkmark');
    }
    if (item.kind === 'interaction') {
      if (item.outcomeKind === 'declined' || item.outcomeKind === 'expired') {
        return $r('sys.symbol.exclamationmark_circle');
      }
      return item.interactionKind === 'permission'
        ? $r('sys.symbol.lock_shield')
        : $r('sys.symbol.checkmark_circle');
    }
    if (item.held) {
      return Symbols.muted;
    }
    if (item.deliveryBadge?.tone === 'danger') {
      return $r('sys.symbol.exclamationmark_triangle');
    }
    return $r('sys.symbol.bell');
  }

  private openPrimaryLink(link: HistoryPrimaryLink | undefined, sourceIsMainChat: boolean = false): void {
    if (!link) return;
    Haptics.selection();
    if (link.kind === 'todo') {
      this.detailsOpen = false;
      this.onClose();
      this.onOpenTodo(link.todoId);
      return;
    }
    if (link.kind === 'task_run') {
      this.detailsOpen = false;
      this.onClose();
      this.onOpenTaskRun(link.taskId, link.runId);
      return;
    }
    if (link.kind === 'url') {
      this.detailsOpen = false;
      this.onClose();
      this.onOpenLink(link.url);
      return;
    }
    const targetGroup = this.model.profile.id;
    const targetManager = this.model.profile.manager;
    const targetMachine = link.machineId || this.model.mainMachineId || (this.model.machines[0]?.id ?? '');
    const pool = this.model.directorySessions.concat(this.model.sessions).concat(this.model.conversations);
    const existing = pool.find((r: ResourceRow) =>
      (!targetMachine || r.machine === targetMachine) &&
      (r.session || r.id) === link.sessionId &&
      (r.group === targetGroup || !r.group || (!!this.model.profile.hubId && r.group === this.model.profile.id)) &&
      (r.manager === targetManager || !r.manager)
    );
    if (existing) {
      this.detailsOpen = false;
      this.onClose();
      this.onOpenSession(existing);
      return;
    }
    const fallbackTitle = sourceIsMainChat
      ? tr('history_details_main_chat')
      : (link.label || tr('agent_untitled'));
    const row = ResourceRow.from(
      Wire.payload(['id', 'session_id', 'machine_id', 'manager', 'title'],
        [link.sessionId, link.sessionId, targetMachine, targetManager, fallbackTitle]),
      'session'
    );
    row.group = targetGroup;
    row.manager = targetManager;
    row.machine = targetMachine;
    row.session = link.sessionId;
    this.detailsOpen = false;
    this.onClose();
    this.onOpenSession(row);
  }

  private openLinkLabel(link: HistoryPrimaryLink, item: UnifiedHistoryItem): string {
    if (link.kind === 'todo') return tr('history_open_todo');
    if (link.kind === 'task_run') return tr('history_open_task');
    if (link.kind === 'url') return tr('history_open_link');
    return item.sourceIsMainChat || item.kind === 'interaction'
      ? tr('history_open_conversation')
      : tr('history_open_session');
  }

  private deliveryTone(badge: NotificationDeliveryBadge): PersonaStatusTone {
    if (badge.tone === 'danger') return 'danger';
    if (badge.tone === 'warning') return 'working';
    return 'neutral';
  }

  private fallbackTone(badge: NotificationFallbackBadge): PersonaStatusTone {
    if (badge.tone === 'positive') return 'teal';
    if (badge.tone === 'danger') return 'danger';
    return 'neutral';
  }

  private fallbackLabel(badge: NotificationFallbackBadge): string {
    const channelName = badge.channel.trim() || '-';
    return tr(badge.labelKey).replace('{channel}', channelName);
  }

  private runStatusTone(status: string): PersonaStatusTone {
    if (status === 'ok' || status === 'done') return 'teal';
    if (status === 'failed' || status === 'error') return 'danger';
    return 'neutral';
  }

  private runStatusLabel(status: string): string {
    if (status === 'ok' || status === 'done') return tr('notif_run_ok');
    if (status === 'failed' || status === 'error') return tr('notif_run_failed');
    if (status === 'skipped') return tr('notif_run_skipped');
    return status;
  }

  private isRecordingActiveForItem(item: UnifiedHistoryItem): boolean {
    if (!item.recordingId) return false;
    return this.activeRecordings.recordings.some((r) => r.id === item.recordingId);
  }

  private stopRecordingForItem(item: UnifiedHistoryItem): void {
    if (!item.recordingId) return;
    Haptics.attention();
    void this.activeRecordings.stopRecording(this.model, item.recordingId).then((state) => {
      if (!state && this.activeRecordings.lastError) {
        toastCenter.error(tr(this.activeRecordings.lastError));
      }
    });
  }

  private async refreshList(): Promise<void> {
    this.refreshing = true;
    try {
      await this.store.load(this.model);
    } finally {
      this.refreshing = false;
    }
  }

  private openDetails(item: UnifiedHistoryItem): void {
    Haptics.selection();
    this.selectedItem = item;
    this.rawExpanded = true;
    this.copiedFeedback = false;
    this.detailsOpen = true;
  }

  private onDetailsDisappear(): void {
    this.detailsOpen = false;
    this.selectedItem = null;
    this.rawExpanded = true;
    this.copiedFeedback = false;
  }

  private copyRawText(raw: string): void {
    if (!raw) return;
    Haptics.selection();
    try {
      pasteboard.getSystemPasteboard()
        .setData(pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, raw))
        .then(() => {
          this.copiedFeedback = true;
          toastCenter.info(tr('history_details_copied'));
        })
        .catch(() => {
          toastCenter.error(tr('failed'));
        });
    } catch {
      toastCenter.error(tr('failed'));
    }
  }

  private rowSecondaryLine(item: UnifiedHistoryItem): string {
    const parts: string[] = [];
    const outcome = formatOutcomeText(item.outcomeKind, item.outcomeInline, item.answers, tr);
    if (outcome) parts.push(outcome);
    if (item.summary) parts.push(item.summary);
    const via = formatAnsweredViaText(item.answeredVia, tr);
    if (via) parts.push(via);
    if (item.heldReasonKey) parts.push(tr(item.heldReasonKey));
    const source = this.resolvedSource(item);
    if (source) parts.push(source);
    return parts.join(' · ');
  }

  private itemAccessibleText(item: UnifiedHistoryItem): string {
    const parts: string[] = [tr(historyRowTypeLabelKey(item)), this.resolvedTitle(item)];
    const secondary = this.rowSecondaryLine(item);
    if (secondary) parts.push(secondary);
    const exact = formatWhenExact(item.at || item.timestampMs, this.activeLocale());
    if (exact) parts.push(exact);
    return parts.join(', ');
  }

  private runAccessibleText(run: HistoryRoutineRunRow): string {
    const title = run.taskTitle || tr('history_untitled_routine');
    const countLabel = tr('history_run_all_done').replace('{count}', String(run.items.length));
    const stateLabel = this.isRunExpanded(run.id) ? tr('control_expanded') : tr('control_collapsed');
    const exact = formatWhenExact(run.at || run.timestampMs, this.activeLocale());
    return [title, countLabel, stateLabel, exact].filter((s: string) => s.length > 0).join(', ');
  }

  private rowRenderKey(item: UnifiedHistoryItem, isToday: boolean): string {
    const whenVal = isToday ? formatWhen(item.at || item.timestampMs, this.tickerMs, this.activeLocale()) : '';
    return [
      item.id,
      item.title,
      item.summary,
      whenVal,
      item.outcomeKind || '',
      item.outcomeInline || '',
      item.held ? '1' : '0',
      item.runStatus,
      this.focusedEntryId === item.id ? '1' : '0',
      this.isRecordingActiveForItem(item) ? '1' : '0',
      item.recordingId && this.activeRecordings.isStopping(item.recordingId) ? '1' : '0',
      String(this.env.fontScale),
      this.env.isCompactSlab ? '1' : '0'
    ].join('\u001e');
  }

  private displayRowKey(row: HistoryDisplayRow, isToday: boolean): string {
    if (row.kind === 'single') {
      return 's:' + this.rowRenderKey(row.item, isToday);
    }
    const expanded = this.isRunExpanded(row.id) ? '1' : '0';
    const childKeys = expanded === '1'
      ? row.items.map((child: UnifiedHistoryItem) => this.rowRenderKey(child, isToday)).join('\u001f')
      : String(row.items.length);
    return `r:${row.id}:${expanded}:${childKeys}:${isToday ? formatWhen(row.at || row.timestampMs, this.tickerMs, this.activeLocale()) : ''}:${String(this.env.fontScale)}`;
  }

  private dayGroupRenderKey(group: HistoryDayGroup): string {
    const rowKeys = group.rows.map((row: HistoryDisplayRow) => this.displayRowKey(row, group.isToday)).join('|');
    return `${group.dayKey}:${group.isToday ? 't' : 'd'}:${this.kindFilter}:${this.searchQuery}:${rowKeys}`;
  }

  private stateBadgeLabel(item: UnifiedHistoryItem): string {
    if (item.outcomeKind === 'declined' || item.outcomeKind === 'expired' || item.outcomeKind === 'cancelled' || item.outcomeKind === 'dismissed') {
      return tr(`history_outcome_${item.outcomeKind}`);
    }
    if (item.stateKind === 'answered_by_assistant') return tr('history_state_answered_by_assistant');
    if (item.stateKind === 'answered') return tr('history_state_answered');
    if (item.held) return tr('history_badge_held');
    if (item.runStatus) return this.runStatusLabel(item.runStatus);
    if (item.outcomeKind) return tr(`history_outcome_${item.outcomeKind}`);
    return tr(historyRowTypeLabelKey(item));
  }

  private stateBadgeTone(item: UnifiedHistoryItem): PersonaStatusTone {
    const tone = historyItemTone(item);
    if (tone === 'failed') return 'danger';
    if (tone === 'ok') return 'teal';
    if (tone === 'notice') return 'needs';
    return 'neutral';
  }

  private shouldShowSummaryInDetails(item: UnifiedHistoryItem): boolean {
    if (!item.summary) return false;
    if (item.interactionKind === 'permission' && item.raw && item.raw.includes(item.summary)) {
      return false;
    }
    return true;
  }

  @Builder kindMenu() {
    Menu() {
      MenuItemGroup({ header: tr('history_filter_label') }) {
        ForEach(HISTORY_FILTER_OPTIONS.slice(), (option: HistoryKindFilter) => {
          MenuItem({ content: tr(historyKindLabelKey(option)) })
            .selected(this.kindFilter === option)
            .selectIcon(true)
            .onClick(() => {
              Haptics.selection();
              this.kindFilter = option;
            })
            .id('notifications.filter.' + option)
        }, (option: HistoryKindFilter) => option)
      }
    }
    .width(Tokens.popupWidth)
  }

  @Computed get historyRefreshPlacement(): string {
    return secondaryPlacementLayout(this.model.publicPlacementRead, this.placementFormFactor, 'inboxList')
      .visibility.get('core/inbox.history-refresh') ?? 'hidden';
  }

  @Builder filterBar() {
    Column({ space: Tokens.spaceXs }) {
      Row({ space: Tokens.spaceS }) {
        Button({ type: ButtonType.Capsule }) {
          Row({ space: Tokens.spaceXs }) {
            Text(tr(historyKindLabelKey(this.kindFilter)))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontWeight(this.kindFilter === 'all' ? FontWeight.Medium : FontWeight.Bold)
              .fontColor(this.kindFilter === 'all' ? Colors.ink : Colors.onAction)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            SymbolGlyph(Symbols.down)
              .fontSize('10vp')
              .fontColor([this.kindFilter === 'all' ? Colors.secondary : Colors.onAction])
              .accessibilityLevel('no')
          }
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .constraintSize({ minHeight: Tokens.controlBar })
          .alignItems(VerticalAlign.Center)
        }
        .backgroundColor(this.kindFilter === 'all' ? Colors.control : Colors.action)
        .padding(0)
        .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
        .accessibilityText(tr('history_filter_label') + ' · ' + tr(historyKindLabelKey(this.kindFilter)))
        .bindMenu(this.kindMenu)
        .id('notifications.filter.trigger')

        Search({ value: this.searchQuery, placeholder: tr('history_search_placeholder') })
          .layoutWeight(1)
          .constraintSize({ minHeight: Tokens.controlBar })
          .textFont({ size: Tokens.cappedFontVp('secondary', this.env.fontScale, this.env.isCompactSlab) })
          .placeholderFont({ size: Tokens.cappedFontVp('secondary', this.env.fontScale, this.env.isCompactSlab) })
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .backgroundColor(Colors.control)
          .onFocus(() => this.setSearchFocused(true))
          .onBlur(() => this.setSearchFocused(false))
          .onChange((value: string) => {
            this.searchQuery = value;
          })
          .id('notifications.search')

        if (this.embedded && this.store.state !== 'unsupported' && this.historyRefreshPlacement === 'pinned') {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.refresh)
              .fontSize('16vp')
              .fontColor([Colors.ink])
          }
          .width(Tokens.controlBar)
          .height(Tokens.controlBar)
          .padding(0)
          .backgroundColor(Colors.control)
          .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
          .accessibilityText(tr('inbox_history_refresh'))
          .bindTips(tr('inbox_history_refresh'))
          .enabled(!this.refreshing)
          .onClick(() => {
            Haptics.tap();
            void this.refreshList();
          })
          .id('notifications.center.refresh')
        }
        if (this.embedded && this.store.state !== 'unsupported' && this.historyRefreshPlacement === 'more') {
          SecondaryMore({
            items: [secondaryAction('core/inbox.history-refresh', tr('inbox_history_refresh'), !this.refreshing)],
            run: () => {
              if (this.historyRefreshPlacement === 'more' && !this.refreshing) {
                Haptics.tap();
                void this.refreshList();
              }
            }
          })
        }

        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(Symbols.gear)
            .fontSize('16vp')
            .fontColor([Colors.ink])
        }
        .width(Tokens.controlBar)
        .height(Tokens.controlBar)
        .padding(0)
        .backgroundColor(Colors.control)
        .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
        .accessibilityText(tr('notifications'))
        .bindTips(tr('notifications'))
        .onClick(() => {
          Haptics.tap();
          if (!this.embedded) this.onClose();
          this.onOpenSettings();
        })
        .id('notifications.center.settings')
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceSm, bottom: Tokens.spaceSm })
  }

  @Builder dayHeaderBuilder(group: HistoryDayGroup) {
    Row() {
      Text(
        group.isToday
          ? tr('history_day_today')
          : formatDayHeading(group.at || group.timestampMs, this.tickerMs, this.activeLocale(), tr('history_day_today'))
      )
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
        .fontWeight(600)
        .fontColor(Colors.secondary)
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
    }
    .width('100%')
    .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXxs, left: Tokens.spaceXs, right: Tokens.spaceXs })
    .id('notifications.day.' + group.dayKey)
  }

  @Builder iconTile(item: UnifiedHistoryItem, size: number = 34) {
    Stack({ alignContent: Alignment.Center }) {
      SymbolGlyph(this.itemSymbol(item))
        .fontSize(String(Math.round(size * 0.48)) + 'vp')
        .fontColor([this.tileForeground(historyItemTone(item))])
        .accessibilityLevel('no')
    }
    .width(size)
    .height(size)
    .borderRadius(Tokens.radiusControl)
    .backgroundColor(this.tileBackground(historyItemTone(item)))
  }

  @Builder historySingleCard(item: UnifiedHistoryItem, isToday: boolean, indented: boolean) {
    Column({ space: Tokens.spaceXs }) {
      Row({ space: Tokens.spaceM }) {
        this.iconTile(item, indented ? 28 : 34)

        Column({ space: Tokens.spaceXxs }) {
          if (this.env.fontScale >= 1.75) {
            Column({ space: Tokens.spaceXxs }) {
              Text(this.resolvedTitle(item))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontWeight(600)
                .fontColor(Colors.ink)
                .wordBreak(WordBreak.BREAK_WORD)
                .width('100%')

              if (isToday && formatWhen(item.at || item.timestampMs, this.tickerMs, this.activeLocale())) {
                Text(formatWhen(item.at || item.timestampMs, this.tickerMs, this.activeLocale()))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontColor(Colors.secondary)
                  .width('100%')
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          } else {
            Row({ space: Tokens.spaceS }) {
              Text(this.resolvedTitle(item))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontWeight(600)
                .fontColor(Colors.ink)
                .wordBreak(WordBreak.BREAK_WORD)
                .maxLines(2)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .layoutWeight(1)

              if (isToday && formatWhen(item.at || item.timestampMs, this.tickerMs, this.activeLocale())) {
                Text(formatWhen(item.at || item.timestampMs, this.tickerMs, this.activeLocale()))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontColor(Colors.secondary)
                  .maxLines(1)
                  .flexShrink(0)
              }
            }
            .width('100%')
            .alignItems(VerticalAlign.Top)
          }

          if (this.rowSecondaryLine(item)) {
            Text(this.rowSecondaryLine(item))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary)
              .wordBreak(WordBreak.BREAK_WORD)
              .maxLines(this.env.fontScale >= 1.5 ? 4 : 2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .width('100%')
          }

          if (item.deliveryBadge || item.fallbackBadge || item.held) {
            Flex({
              wrap: FlexWrap.Wrap,
              alignItems: ItemAlign.Center,
              alignContent: FlexAlign.Center,
              space: { main: LengthMetrics.vp(Tokens.spaceSm), cross: LengthMetrics.vp(Tokens.spaceXs) }
            }) {
              if (item.held) {
                PersonaStatusPill({ tone: 'neutral', label: tr('history_badge_held') })
              }
              if (item.deliveryBadge) {
                PersonaStatusPill({
                  tone: this.deliveryTone(item.deliveryBadge),
                  label: tr(item.deliveryBadge.labelKey)
                })
              }
              if (item.fallbackBadge) {
                PersonaStatusPill({
                  tone: this.fallbackTone(item.fallbackBadge),
                  label: this.fallbackLabel(item.fallbackBadge)
                })
              }
            }
            .width('100%')
            .padding({ top: Tokens.spaceXxs })
          }

          if (this.isRecordingActiveForItem(item)) {
            Row() {
              Button(
                item.recordingId && this.activeRecordings.isStopping(item.recordingId)
                  ? tr('supervision_meeting_stopping')
                  : tr('supervision_meeting_stop'),
                { type: ButtonType.Capsule }
              )
                .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.danger)
                .backgroundColor(Colors.dangerWash)
                .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
                .accessibilityText(
                  (item.recordingId && this.activeRecordings.isStopping(item.recordingId)
                    ? tr('supervision_meeting_stopping')
                    : tr('supervision_meeting_stop')) + ' · ' + this.resolvedTitle(item)
                )
                .enabled(!(item.recordingId && this.activeRecordings.isStopping(item.recordingId)))
                .onClick(() => this.stopRecordingForItem(item))
                .id('notifications.row.stop_recording.' + item.id)
            }
            .width('100%')
            .padding({ top: Tokens.spaceXs })
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)
    }
    .width('100%')
    .margin({ left: indented ? Tokens.spaceL : 0 })
    .padding(Tokens.spaceM)
    .backgroundColor(
      this.pressedId === item.id
        ? Colors.pressOverlay
        : this.focusedEntryId === item.id
          ? Colors.selection
          : Colors.surface
    )
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: this.focusedEntryId === item.id ? 1.5 : PhoneStyle.surfaceEdgeWidth(0.5),
      color: this.focusedEntryId === item.id ? Colors.link : this.cardRim(),
      radius: PhoneStyle.cardRadius
    })
    .accessibilityText(this.itemAccessibleText(item))
    .onTouch((ev: TouchEvent) => {
      if (ev.type === TouchType.Down) this.pressedId = item.id;
      else if (ev.type === TouchType.Up || ev.type === TouchType.Cancel) this.pressedId = '';
    })
    .onClick(() => this.openDetails(item))
    .id('notifications.row.' + item.id)
  }

  @Builder routineRunGroupView(run: HistoryRoutineRunRow, isToday: boolean) {
    Column({ space: Tokens.spaceXs }) {
      Row({ space: Tokens.spaceM }) {
        Stack({ alignContent: Alignment.Center }) {
          SymbolGlyph(Symbols.waiting)
            .fontSize('16vp')
            .fontColor([Colors.unread])
            .accessibilityLevel('no')
        }
        .width(34)
        .height(34)
        .borderRadius(Tokens.radiusControl)
        .backgroundColor(Colors.unreadWash)

        Column({ space: Tokens.spaceXxs }) {
          if (this.env.fontScale >= 1.75) {
            Column({ space: Tokens.spaceXxs }) {
              Text(run.taskTitle || tr('history_untitled_routine'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontWeight(600)
                .fontColor(Colors.ink)
                .wordBreak(WordBreak.BREAK_WORD)
                .width('100%')

              if (isToday && formatWhen(run.at || run.timestampMs, this.tickerMs, this.activeLocale())) {
                Text(formatWhen(run.at || run.timestampMs, this.tickerMs, this.activeLocale()))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontColor(Colors.secondary)
                  .width('100%')
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          } else {
            Row({ space: Tokens.spaceS }) {
              Text(run.taskTitle || tr('history_untitled_routine'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontWeight(600)
                .fontColor(Colors.ink)
                .wordBreak(WordBreak.BREAK_WORD)
                .maxLines(this.env.fontScale >= 1.5 ? 2 : 1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .layoutWeight(1)

              if (isToday && formatWhen(run.at || run.timestampMs, this.tickerMs, this.activeLocale())) {
                Text(formatWhen(run.at || run.timestampMs, this.tickerMs, this.activeLocale()))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontColor(Colors.secondary)
                  .maxLines(1)
                  .flexShrink(0)
              }
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)
          }

          Text(tr('history_run_all_done').replace('{count}', String(run.items.length)))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .wordBreak(WordBreak.BREAK_WORD)
            .maxLines(this.env.fontScale >= 1.5 ? 2 : 1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .width('100%')
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        SymbolGlyph(this.isRunExpanded(run.id) ? Symbols.down : Symbols.expand)
          .fontSize('14vp')
          .fontColor([Colors.secondary])
          .accessibilityLevel('no')
      }
      .width('100%')
      .padding(Tokens.spaceM)
      .backgroundColor(this.pressedId === run.id ? Colors.pressOverlay : Colors.surface)
      .borderRadius(PhoneStyle.cardRadius)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })
      .alignItems(VerticalAlign.Center)
      .accessibilityText(this.runAccessibleText(run))
      .onTouch((ev: TouchEvent) => {
        if (ev.type === TouchType.Down) this.pressedId = run.id;
        else if (ev.type === TouchType.Up || ev.type === TouchType.Cancel) this.pressedId = '';
      })
      .onClick(() => this.toggleRunExpanded(run.id))
      .id('notifications.run.' + run.id)

      if (this.isRunExpanded(run.id)) {
        Column({ space: Tokens.spaceXs }) {
          ForEach(run.items.slice(), (child: UnifiedHistoryItem) => {
            this.historySingleCard(child, isToday, true)
          }, (child: UnifiedHistoryItem) => this.rowRenderKey(child, isToday))
        }
        .width('100%')
      }
    }
    .width('100%')
  }

  @Builder detailsFactRow(label: string, value: string) {
    if (value) {
      if (this.env.fontScale >= 1.75) {
        Column({ space: Tokens.spaceXxs }) {
          Text(label)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .wordBreak(WordBreak.BREAK_WORD)
            .width('100%')
          Text(value)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.ink)
            .fontFeature(Tokens.tabularNumerals)
            .wordBreak(WordBreak.BREAK_WORD)
            .copyOption(CopyOptions.LocalDevice)
            .width('100%')
        }
        .width('100%')
        .padding({ top: Tokens.spaceS, bottom: Tokens.spaceS })
        .alignItems(HorizontalAlign.Start)
      } else {
        Row({ space: Tokens.spaceM }) {
          Text(label)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .constraintSize({ minWidth: 88, maxWidth: 132 })
          Text(value)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.ink)
            .fontFeature(Tokens.tabularNumerals)
            .wordBreak(WordBreak.BREAK_WORD)
            .copyOption(CopyOptions.LocalDevice)
            .layoutWeight(1)
        }
        .width('100%')
        .padding({ top: Tokens.spaceS, bottom: Tokens.spaceS })
        .alignItems(VerticalAlign.Top)
      }
    }
  }

  @Builder detailsSheetBuilder() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('history_details_title'),
        closeIdentity: 'notifications.details.close',
        showDivider: true,
        onClose: () => {
          this.detailsOpen = false;
        }
      })

      if (this.selectedItem) {
        Scroll() {
          Column({ space: Tokens.spaceM }) {
            // Title & status card
            Column({ space: Tokens.spaceS }) {
              Row({ space: Tokens.spaceM }) {
                this.iconTile(this.selectedItem, 40)
                Column({ space: Tokens.spaceXs }) {
                  Text(this.resolvedTitle(this.selectedItem))
                    .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('cardTitle'))
                    .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                    .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
                    .fontWeight(600)
                    .fontColor(Colors.ink)
                    .wordBreak(WordBreak.BREAK_WORD)
                    .copyOption(CopyOptions.LocalDevice)
                    .width('100%')
                  Flex({
                    wrap: FlexWrap.Wrap,
                    alignItems: ItemAlign.Center,
                    alignContent: FlexAlign.Center,
                    space: { main: LengthMetrics.vp(Tokens.spaceSm), cross: LengthMetrics.vp(Tokens.spaceXs) }
                  }) {
                    PersonaStatusPill({
                      tone: this.stateBadgeTone(this.selectedItem),
                      label: this.stateBadgeLabel(this.selectedItem)
                    })
                    if (this.selectedItem.held && this.selectedItem.heldReasonKey) {
                      PersonaStatusPill({ tone: 'neutral', label: tr(this.selectedItem.heldReasonKey) })
                    }
                    if (this.selectedItem.deliveryBadge) {
                      PersonaStatusPill({
                        tone: this.deliveryTone(this.selectedItem.deliveryBadge),
                        label: tr(this.selectedItem.deliveryBadge.labelKey)
                      })
                    }
                    if (this.selectedItem.fallbackBadge) {
                      PersonaStatusPill({
                        tone: this.fallbackTone(this.selectedItem.fallbackBadge),
                        label: this.fallbackLabel(this.selectedItem.fallbackBadge)
                      })
                    }
                  }
                  .width('100%')
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)
              }
              .width('100%')
              .alignItems(VerticalAlign.Top)

              if (this.shouldShowSummaryInDetails(this.selectedItem)) {
                Text(this.selectedItem.summary)
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.ink)
                  .wordBreak(WordBreak.BREAK_WORD)
                  .copyOption(CopyOptions.LocalDevice)
                  .width('100%')
              }

              ForEach(this.selectedItem.extraLines.slice(), (line: string, idx: number) => {
                Text(line)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.secondary)
                  .wordBreak(WordBreak.BREAK_WORD)
                  .copyOption(CopyOptions.LocalDevice)
                  .width('100%')
              }, (line: string, idx: number) => String(idx) + ':' + line)
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.surface)
            .borderRadius(PhoneStyle.cardRadius)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })

            // Paired question/answer rows for multi-question and single-question cards
            if (this.selectedItem.answers && this.selectedItem.answers.length > 0) {
              Column({ space: Tokens.spaceS }) {
                ForEach(this.selectedItem.answers.slice(), (pair: HistoryAnswerPair, idx: number) => {
                  Row({ space: Tokens.spaceS }) {
                    SymbolGlyph(Symbols.check)
                      .fontSize('14vp')
                      .fontColor([Colors.unread])
                      .margin({ top: 3 })
                      .accessibilityLevel('no')
                    Column({ space: Tokens.spaceXxs }) {
                      Text(pair.label)
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                        .fontColor(Colors.secondary)
                        .wordBreak(WordBreak.BREAK_WORD)
                      if (pair.answer) {
                        Text(pair.answer)
                          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('secondary'))
                          .maxFontScale(Tokens.typeMaxScale('secondary'))
                          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                          .fontWeight(FontWeight.Medium)
                          .fontColor(Colors.ink)
                          .wordBreak(WordBreak.BREAK_WORD)
                          .copyOption(CopyOptions.LocalDevice)
                      }
                    }
                    .layoutWeight(1)
                    .alignItems(HorizontalAlign.Start)
                  }
                  .width('100%')
                  .alignItems(VerticalAlign.Top)
                }, (pair: HistoryAnswerPair, idx: number) => String(idx) + ':' + pair.label)
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })
            }

            // Facts section (When, Where, From, Result)
            Column({ space: 0 }) {
              this.detailsFactRow(
                tr('history_details_when'),
                formatWhenExact(this.selectedItem.at || this.selectedItem.timestampMs, this.activeLocale())
              )
              if (formatAnsweredViaText(this.selectedItem.answeredVia, tr)) {
                Divider().strokeWidth(Tokens.divider).color(Colors.divider)
                this.detailsFactRow(
                  tr('history_details_where'),
                  formatAnsweredViaText(this.selectedItem.answeredVia, tr)
                )
              }
              if (this.resolvedSource(this.selectedItem)) {
                Divider().strokeWidth(Tokens.divider).color(Colors.divider)
                this.detailsFactRow(tr('history_details_from'), this.resolvedSource(this.selectedItem))
              }
              if (
                formatOutcomeText(
                  this.selectedItem.outcomeKind,
                  this.selectedItem.outcomeInline,
                  this.selectedItem.answers,
                  tr
                )
              ) {
                Divider().strokeWidth(Tokens.divider).color(Colors.divider)
                this.detailsFactRow(
                  tr('history_details_result'),
                  formatOutcomeText(
                    this.selectedItem.outcomeKind,
                    this.selectedItem.outcomeInline,
                    this.selectedItem.answers,
                    tr
                  )
                )
              }
            }
            .width('100%')
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.surface)
            .borderRadius(PhoneStyle.cardRadius)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })

            // Folded Original raw permission/tool block with Copy button
            if (this.selectedItem.raw) {
              Column({ space: Tokens.spaceS }) {
                Row({ space: Tokens.spaceS }) {
                  Button({ type: ButtonType.Normal }) {
                    Row({ space: Tokens.spaceS }) {
                      Text(tr('history_details_raw'))
                        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('secondary'))
                        .maxFontScale(Tokens.typeMaxScale('secondary'))
                        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                        .fontWeight(FontWeight.Medium)
                        .fontColor(Colors.ink)
                        .layoutWeight(1)
                        .textAlign(TextAlign.Start)
                      SymbolGlyph(this.rawExpanded ? Symbols.down : Symbols.expand)
                        .fontSize('14vp')
                        .fontColor([Colors.secondary])
                        .accessibilityLevel('no')
                    }
                    .width('100%')
                    .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                  }
                  .buttonStyle(ButtonStyleMode.TEXTUAL)
                  .layoutWeight(1)
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .accessibilityText(
                    tr('history_details_raw') + ' · ' +
                    (this.rawExpanded ? tr('control_expanded') : tr('control_collapsed'))
                  )
                  .onClick(() => {
                    Haptics.selection();
                    this.rawExpanded = !this.rawExpanded;
                  })
                  .id('notifications.details.raw_toggle')

                  if (this.rawExpanded) {
                    Button(
                      this.copiedFeedback ? tr('history_details_copied') : tr('history_details_copy'),
                      { type: ButtonType.Capsule }
                    )
                      .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                      .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('label'))
                      .maxFontScale(Tokens.typeMaxScale('label'))
                      .fontColor(this.copiedFeedback ? Colors.unread : Colors.link)
                      .backgroundColor(this.copiedFeedback ? Colors.unreadWash : Colors.control)
                      .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
                      .accessibilityText(
                        (this.copiedFeedback ? tr('history_details_copied') : tr('history_details_copy')) +
                        ' · ' + tr('history_details_raw')
                      )
                      .onClick(() => this.copyRawText(this.selectedItem?.raw ?? ''))
                      .id('notifications.details.copy')
                  }
                }
                .width('100%')
                .alignItems(VerticalAlign.Center)

                if (this.rawExpanded) {
                  Text(this.selectedItem.raw)
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                    .fontFamily('monospace')
                    .fontColor(Colors.ink)
                    .wordBreak(WordBreak.BREAK_WORD)
                    .copyOption(CopyOptions.LocalDevice)
                    .padding(Tokens.spaceS)
                    .width('100%')
                    .backgroundColor(Colors.grouped)
                    .borderRadius(Tokens.radiusBadge)
                }
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })
            }

            // Navigation actions (Open Conversation / Open To-do / Open Task / Open Link)
            if (this.selectedItem.link || this.selectedItem.secondaryLink || this.isRecordingActiveForItem(this.selectedItem)) {
              Flex({
                wrap: FlexWrap.Wrap,
                alignItems: ItemAlign.Center,
                alignContent: FlexAlign.Center,
                space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
              }) {
                if (this.selectedItem.link) {
                  Button(this.openLinkLabel(this.selectedItem.link, this.selectedItem), { type: ButtonType.Capsule })
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
                    .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                    .fontColor(Colors.onAction)
                    .backgroundColor(Colors.action)
                    .onClick(() => {
                      const item = this.selectedItem;
                      if (item && item.link) {
                        this.openPrimaryLink(item.link, item.sourceIsMainChat);
                      }
                    })
                    .id('notifications.details.primary_link')
                }
                if (this.selectedItem.secondaryLink) {
                  Button(this.openLinkLabel(this.selectedItem.secondaryLink, this.selectedItem), { type: ButtonType.Capsule })
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
                    .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                    .fontColor(Colors.ink)
                    .backgroundColor(Colors.control)
                    .onClick(() => {
                      const item = this.selectedItem;
                      if (item && item.secondaryLink) {
                        this.openPrimaryLink(item.secondaryLink, item.sourceIsMainChat);
                      }
                    })
                    .id('notifications.details.secondary_link')
                }
                if (this.isRecordingActiveForItem(this.selectedItem)) {
                  Button(
                    this.selectedItem.recordingId && this.activeRecordings.isStopping(this.selectedItem.recordingId)
                      ? tr('supervision_meeting_stopping')
                      : tr('supervision_meeting_stop'),
                    { type: ButtonType.Capsule }
                  )
                    .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
                    .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
                    .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                    .fontColor(Colors.danger)
                    .backgroundColor(Colors.dangerWash)
                    .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
                    .accessibilityText(
                      (this.selectedItem.recordingId && this.activeRecordings.isStopping(this.selectedItem.recordingId)
                        ? tr('supervision_meeting_stopping')
                        : tr('supervision_meeting_stop')) + ' · ' + this.resolvedTitle(this.selectedItem)
                    )
                    .enabled(!(this.selectedItem.recordingId && this.activeRecordings.isStopping(this.selectedItem.recordingId)))
                    .onClick(() => {
                      if (this.selectedItem) this.stopRecordingForItem(this.selectedItem);
                    })
                    .id('notifications.details.stop_recording')
                }
              }
              .width('100%')
            }
          }
          .width('100%')
          .padding(Tokens.spaceL)
        }
        .layoutWeight(1)
        .scrollBar(BarState.Auto)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('notifications.details.sheet')
  }

  private emptyTitleKey(): string {
    if (this.store.state === 'unsupported') return 'notif_unsupported_title';
    if (this.store.state === 'failed') return 'notif_load_failed';
    return 'history_empty_all_title';
  }

  private emptyBodyKey(): string {
    if (this.store.state === 'unsupported') return 'notif_unsupported_body';
    if (this.store.state === 'failed') return 'notif_load_failed_hint';
    if (this.hasActiveFilter()) return 'history_empty_filtered';
    return 'history_empty_all_body';
  }

  @Builder emptyStateView() {
    Column({ space: Tokens.spaceM }) {
      if (this.store.state === 'idle' || this.store.state === 'loading') {
        LoadingProgress().width(32).height(32).color(Colors.link)
      } else {
        Stack({ alignContent: Alignment.Center }) {
          SymbolGlyph(
            this.store.state === 'failed'
              ? $r('sys.symbol.exclamationmark_triangle')
              : $r('sys.symbol.bell')
          )
            .fontSize('26vp')
            .fontColor([this.store.state === 'failed' ? Colors.danger : Colors.secondary])
            .accessibilityLevel('no')
        }
        .width(56)
        .height(56)
        .borderRadius(Tokens.radiusPanel)
        .backgroundColor(this.store.state === 'failed' ? Colors.dangerWash : Colors.control)

        Text(tr(this.emptyTitleKey()))
          .fontSize(Tokens.typeSize('navTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('navTitle'))
          .maxFontScale(Tokens.typeMaxScale('navTitle'))
          .lineHeight(Tokens.typeLineHeightVp('navTitle', this.env.fontScale, this.env.isCompactSlab))
          .fontWeight(600)
          .fontColor(Colors.ink)
          .textAlign(TextAlign.Center)

        Text(this.store.state === 'failed' && this.store.errorMessage ? this.store.errorMessage : tr(this.emptyBodyKey()))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .textAlign(TextAlign.Center)
          .constraintSize({ maxWidth: 320 })

        if (this.store.state === 'failed') {
          Button(tr('retry'), { type: ButtonType.Capsule })
            .constraintSize({ minWidth: 120, minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .fontColor(Colors.onAction)
            .backgroundColor(Colors.action)
            .onClick(() => {
              Haptics.tap();
              void this.refreshList();
            })
            .id('notifications.error.retry')
        } else if (this.hasActiveFilter()) {
          Button(tr('history_clear_filters'), { type: ButtonType.Capsule })
            .constraintSize({ minWidth: 120, minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontColor(Colors.ink)
            .backgroundColor(Colors.control)
            .onClick(() => this.resetFilters())
            .id('notifications.filter.clear')
        }
      }
    }
    .width('100%')
    .layoutWeight(1)
    .padding(Tokens.spaceXl)
    .justifyContent(FlexAlign.Center)
    .alignItems(HorizontalAlign.Center)
    .id(
      this.store.state === 'unsupported'
        ? 'notifications.unsupported'
        : this.store.state === 'failed'
          ? 'notifications.error'
          : 'notifications.empty'
    )
  }

  build() {
    Column({ space: 0 }) {
      if (!this.embedded) {
        PersonaSheetHeader({
          title: tr('notif_center_title'),
          subtitle: tr('inbox_history_subtitle'),
          closeIdentity: 'notifications.center.close',
          trailingLabel: this.store.state !== 'unsupported' ? tr('refresh') : '',
          trailingIdentity: 'notifications.center.refresh',
          showDivider: true,
          onClose: () => this.onClose(),
          onTrailing: () => { void this.refreshList(); }
        })
      }

      this.filterBar()

      Row({ space: Tokens.spaceS }) {
        Button({ type: ButtonType.Normal }) {
          Row({ space: Tokens.spaceS }) {
            SymbolGlyph(Symbols.calendar)
              .fontSize('16vp')
              .fontColor([Colors.link])
              .accessibilityLevel('no')
            Text(tr('weekly_review_title'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .layoutWeight(1)
              .textAlign(TextAlign.Start)
            SymbolGlyph(Symbols.expand)
              .fontSize('14vp')
              .fontColor([Colors.secondary])
              .accessibilityLevel('no')
          }
          .width('100%')
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
        }
        .buttonStyle(ButtonStyleMode.TEXTUAL)
        .backgroundColor(Colors.surface)
        .borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: this.cardRim(), radius: PhoneStyle.cardRadius })
        .constraintSize({ minHeight: Tokens.touch })
        .width('100%')
        .onClick(() => {
          Haptics.tap();
          this.onOpenWeeklyReview('');
        })
        .id('notifications.weekly_review')
      }
      .width('100%')
      .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceS })

      if (this.store.fallbackMode) {
        Row({ space: Tokens.spaceS }) {
          SymbolGlyph($r('sys.symbol.info_circle'))
            .fontSize('14vp')
            .fontColor([Colors.needs])
            .accessibilityLevel('no')
          Text(tr('history_fallback_notice'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .layoutWeight(1)
        }
        .width('calc(100% - 32vp)')
        .padding(Tokens.spaceM)
        .margin({ bottom: Tokens.spaceS })
        .backgroundColor(Colors.needsWash)
        .borderRadius(PhoneStyle.cardRadius)
        .id('notifications.fallback_notice')
      }

      if (this.store.errorMessage && this.totalFilteredCount > 0) {
        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
        }) {
          Text(this.store.errorMessage)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.danger)
            .flexGrow(1)
            .flexShrink(1)
          Button(tr('retry'), { type: ButtonType.Normal })
            .buttonStyle(ButtonStyleMode.TEXTUAL)
            .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontColor(Colors.link)
            .onClick(() => {
              Haptics.tap();
              void this.refreshList();
            })
            .id('notifications.retry')
        }
        .width('calc(100% - 32vp)')
        .padding(Tokens.spaceM)
        .margin({ bottom: Tokens.spaceS })
        .backgroundColor(Colors.dangerWash)
        .borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.danger, radius: PhoneStyle.cardRadius })
      }

      if (this.totalFilteredCount === 0) {
        this.emptyStateView()
      } else {
        Refresh({ refreshing: $$this.refreshing }) {
          List({ space: Tokens.spaceM, scroller: this.listScroller }) {
            ForEach(this.historyDays, (group: HistoryDayGroup) => {
              ListItemGroup({ header: () => this.dayHeaderBuilder(group), space: Tokens.spaceS }) {
                ForEach(group.rows.slice(), (row: HistoryDisplayRow) => {
                  ListItem() {
                    if (row.kind === 'run') {
                      this.routineRunGroupView(row, group.isToday)
                    } else {
                      this.historySingleCard(row.item, group.isToday, false)
                    }
                  }
                }, (row: HistoryDisplayRow) => this.displayRowKey(row, group.isToday))
              }
            }, (group: HistoryDayGroup) => this.dayGroupRenderKey(group))
          }
          .cachedCount(5)
          .width('100%')
          .height('100%')
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceXs, bottom: Tokens.spaceXl })
          .scrollBar(BarState.Off)
          .edgeEffect(EdgeEffect.Spring, { alwaysEnabled: true })
        }
        .layoutWeight(1)
        .onRefreshing(() => {
          void this.refreshList();
        })
      }

      Column()
        .width(0)
        .height(0)
        .bindSheet($$this.detailsOpen, this.detailsSheetBuilder(), {
          height: SheetSize.LARGE,
          detents: [SheetSize.MEDIUM, SheetSize.LARGE],
          showClose: false,
          dragBar: true,
          backgroundColor: Colors.sheetBackground,
          onDisappear: () => this.onDetailsDisappear()
        })
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.embedded ? Colors.grouped : Colors.sheetBackground)
    .id(this.embedded ? 'inbox.history.panel' : 'notifications.center.sheet')
  }
}
