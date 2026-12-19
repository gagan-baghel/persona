import { LengthMetrics } from '@kit.ArkUI';
import {
  calendarEventsForDay,
  dayStartMs,
  formatIsoDayKey
} from '../core/TodoCalendarDayCard';
import type { CalendarSystemEvent } from '../core/TodoCalendarDayCard';
import { lunarFullDateLine } from '../core/TodoCalendarLunar';
import { Colors } from '../design/Colors';
import { PersonaSheetHeader } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { PhoneTodoDetailEditor } from '../models/PhoneTodoDetailEditor';
import { TodoWorkspace, TodoWorkspaceAgent, TodoWorkspaceItem } from '../models/TodoWorkspace';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { PhoneTodoDetailForm } from './PhoneTodoDetailForm';
import { NeedsYouPulseDot, WorkingArcSpinner } from './StatusMotionMarks';

@ComponentV2
export struct TodoCalendarDayCard {
  @Require @Param workspace: TodoWorkspace;
  @Require @Param model: ClientModel;
  @Require @Param dayMs: number;
  @Param locale: string = '';
  @Param clock: number = Date.now();
  @Param systemEvents: CalendarSystemEvent[] = [];
  @Param focusedId: string = '';

  @Event onShowDay: (dayMs: number) => void = () => {};
  @Event onClose: () => void = () => {};
  @Event onOpenAgent: (agentRow: ResourceRow) => void = () => {};
  @Event onOpenFullDetail: (todo: TodoWorkspaceItem) => void = () => {};
  @Event onLink: (address: string) => void = (_address: string) => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private detailTodoId: string = '';
  @Local private expandedEventId: string = '';
  @Local private quickAddOpen: boolean = false;
  @Local private quickAddTitle: string = '';
  @Local private quickAddSaving: boolean = false;
  @Local private editor: PhoneTodoDetailEditor = new PhoneTodoDetailEditor();
  private lastDayKey: string = '';
  private mounted: boolean = false;
  private detailOpenSeq: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
    this.lastDayKey = formatIsoDayKey(this.dayMs);
    this.syncDetailEditor();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.detailOpenSeq++;
  }

  @Monitor('dayMs')
  onDayChanged(): void {
    const nextKey = formatIsoDayKey(this.dayMs);
    if (nextKey !== this.lastDayKey) {
      this.lastDayKey = nextKey;
      this.detailOpenSeq++;
      this.detailTodoId = '';
      this.expandedEventId = '';
      this.quickAddOpen = false;
      this.quickAddTitle = '';
    }
  }

  @Monitor('workspace.items', 'workspace.selected', 'detailTodoId')
  onItemsOrDetailChanged(): void {
    this.syncDetailEditor();
  }

  private syncDetailEditor(): void {
    if (!this.detailTodoId) return;
    const item = this.workspace.items.find((t: TodoWorkspaceItem) => t.id === this.detailTodoId);
    if (item && this.workspace.selected.id === item.id) {
      this.editor.sync(this.workspace);
    }
  }

  private dayTodos(): TodoWorkspaceItem[] {
    const key = formatIsoDayKey(this.dayMs);
    const items = this.workspace.calendarRows().filter((item: TodoWorkspaceItem) =>
      Number.isFinite(item.due) && formatIsoDayKey(item.due) === key
    );
    items.sort((a: TodoWorkspaceItem, b: TodoWorkspaceItem) =>
      Number(!!a.dueAt) - Number(!!b.dueAt) ||
      a.due - b.due ||
      Number(a.isDone()) - Number(b.isDone()) ||
      a.title.localeCompare(b.title)
    );
    return items;
  }

  private dayEvents(): CalendarSystemEvent[] {
    return calendarEventsForDay(this.systemEvents, this.dayMs);
  }

  private activeDetailTodo(): TodoWorkspaceItem | undefined {
    if (!this.detailTodoId) return undefined;
    return this.workspace.items.find((item: TodoWorkspaceItem) => item.id === this.detailTodoId);
  }

  private dayTitle(): string {
    const date = new Date(dayStartMs(this.dayMs));
    const currentYear = new Date(this.clock).getFullYear();
    const sameYear = date.getFullYear() === currentYear;
    try {
      return sameYear
        ? date.toLocaleDateString(this.locale || undefined, { weekday: 'long', month: 'long', day: 'numeric' })
        : date.toLocaleDateString(this.locale || undefined, { year: 'numeric', month: 'long', day: 'numeric', weekday: 'long' });
    } catch (_) {
      return formatIsoDayKey(this.dayMs);
    }
  }

  private dayLunarSubtitle(): string {
    const date = new Date(dayStartMs(this.dayMs));
    return lunarFullDateLine(date.getFullYear(), date.getMonth() + 1, date.getDate(), this.locale);
  }

  private timeLabel(todo: TodoWorkspaceItem): string {
    if (!todo.dueAt || !Number.isFinite(Date.parse(todo.dueAt))) return tr('todo_calendar_all_day');
    try {
      return new Date(todo.due).toLocaleTimeString(this.locale || undefined, { hour: 'numeric', minute: '2-digit' });
    } catch (_) {
      return tr('todo_calendar_all_day');
    }
  }

  private eventTimeRange(ev: CalendarSystemEvent): string {
    if (ev.allDay) return tr('todo_calendar_all_day');
    try {
      const startText = new Date(ev.startMs).toLocaleTimeString(this.locale || undefined, { hour: 'numeric', minute: '2-digit' });
      const endText = ev.endMs > ev.startMs
        ? new Date(ev.endMs).toLocaleTimeString(this.locale || undefined, { hour: 'numeric', minute: '2-digit' })
        : '';
      return endText ? startText + ' – ' + endText : startText;
    } catch (_) {
      return tr('todo_calendar_all_day');
    }
  }

  private isOverdue(todo: TodoWorkspaceItem): boolean {
    return !todo.isDone() && Number.isFinite(todo.dueBy) && todo.dueBy < this.clock;
  }

  private todoStateLabel(todo: TodoWorkspaceItem): string {
    if (todo.startError) return tr('phone_todo_did_not_start');
    const st = this.workspace.state(todo);
    return tr(['needs_you', 'working'].includes(st) ? st : 'todo_state_' + st);
  }

  private todoStateColor(todo: TodoWorkspaceItem): ResourceColor {
    if (todo.startError) return Colors.danger;
    const st = this.workspace.state(todo);
    if (st === 'needs_you') return Colors.needs;
    if (st === 'working' || st === 'waiting') return Colors.working;
    if (st === 'checking') return Colors.unread;
    return Colors.secondary;
  }

  private leadAgentSummary(todo: TodoWorkspaceItem): string {
    const active = todo.activeAgents();
    if (!active.length) return '';
    const lead = active[0];
    const title = (lead.title || '').trim();
    if (!title || title === todo.title) {
      return active.length === 1 ? tr('project_agent_count_one') : tr('todo_detail_agents').replace('{n}', String(active.length));
    }
    return active.length > 1 ? title + ' +' + String(active.length - 1) : title;
  }

  private async toggleTodoDone(todo: TodoWorkspaceItem): Promise<void> {
    if (!this.model.connected || this.workspace.saving || todo.scheduleOnly) return;
    const nextDone = !todo.isDone() || !!todo.startError;
    if (nextDone) Haptics.success(); else Haptics.tap();
    const ok = await this.workspace.setDone(todo, nextDone, true);
    if (!ok) return;
    const msg = tr(nextDone ? 'todo_toggled_done_toast' : 'todo_toggled_open_toast').replace('{title}', todo.title);
    toastCenter.success(msg, tr('ks_undo'), () => {
      const latest = this.workspace.items.find((item: TodoWorkspaceItem) => item.id === todo.id && item.manager === todo.manager) || todo;
      void this.workspace.setDone(latest, !nextDone, true);
    });
  }

  private async openTodoInline(todo: TodoWorkspaceItem): Promise<void> {
    Haptics.selection();
    const seq = ++this.detailOpenSeq;
    const targetDayKey = formatIsoDayKey(this.dayMs);
    const targetId = todo.id;
    await this.workspace.openRow(todo);
    if (!this.mounted || seq !== this.detailOpenSeq || formatIsoDayKey(this.dayMs) !== targetDayKey) return;
    if (this.workspace.selected.id === targetId) {
      this.detailTodoId = targetId;
      this.editor.sync(this.workspace);
      await this.workspace.loadDetailProjects();
      if (!this.mounted || seq !== this.detailOpenSeq || formatIsoDayKey(this.dayMs) !== targetDayKey) return;
      if (this.workspace.selected.id === targetId && this.detailTodoId === targetId) {
        this.editor.sync(this.workspace);
      }
    }
  }

  private jumpToAgent(agent: TodoWorkspaceAgent): void {
    Haptics.tap();
    const sessionRow = this.workspace.agentSession(agent);
    // Close DayCard before opening Agent chat so no sheet stays behind the conversation push.
    this.detailOpenSeq++;
    this.detailTodoId = '';
    this.onClose();
    this.onOpenAgent(sessionRow);
  }

  private async submitQuickAdd(): Promise<void> {
    const trimmed = this.quickAddTitle.trim();
    if (!trimmed || this.quickAddSaving || !this.model.connected) return;
    this.quickAddSaving = true;
    Haptics.impactMedium();
    try {
      const dueDate = formatIsoDayKey(this.dayMs);
      const created = await this.workspace.createQuick(trimmed, dueDate, '');
      if (created) {
        this.quickAddTitle = '';
        this.quickAddOpen = false;
        Haptics.success();
      }
    } finally {
      this.quickAddSaving = false;
    }
  }

  @Builder todoStatusMenu() {
    Menu() {
      MenuItem({ content: tr(this.workspace.selected.isDone() ? 'reopen' : 'todo_complete') })
        .enabled(!this.workspace.selected.scheduleOnly)
        .onClick(() => {
          const item = this.activeDetailTodo();
          if (item) void this.toggleTodoDone(item);
        })
    }
  }

  @Builder quickAddBox() {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        Text(formatIsoDayKey(this.dayMs))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.link)
          .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
          .backgroundColor(Colors.accentWell)
          .borderRadius(Tokens.radiusCapsule)
          .id('todo.calendar.daycard.quickadd.date')
        Blank()
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.xmark')).fontSize('13vp').fontColor([Colors.secondary])
        }
          .width(Tokens.controlBar)
          .height(Tokens.controlBar)
          .backgroundColor(Color.Transparent)
          .accessibilityText(tr('cancel'))
          .onClick(() => {
            this.quickAddOpen = false;
            this.quickAddTitle = '';
          })
          .id('todo.calendar.daycard.quickadd.cancel')
      }
      .width('100%')

      Row({ space: Tokens.spaceS }) {
        TextInput({
          text: this.quickAddTitle,
          placeholder: tr('todo_calendar_quick_add_placeholder')
        })
          .layoutWeight(1)
          .constraintSize({ minHeight: Tokens.controlBar })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink)
          .enterKeyType(EnterKeyType.Done)
          .onChange((val: string) => { this.quickAddTitle = val; })
          .onSubmit(() => { void this.submitQuickAdd(); })
          .id('todo.calendar.daycard.quickadd.input')

        Button(tr('save'), { type: ButtonType.Capsule })
          .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .backgroundColor(Colors.action)
          .fontColor(Colors.onAction)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .enabled(!!this.quickAddTitle.trim() && !this.quickAddSaving && this.model.connected)
          .onClick(() => { void this.submitQuickAdd(); })
          .id('todo.calendar.daycard.quickadd.save')
      }
      .width('100%')
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
    .id('todo.calendar.daycard.quickadd')
  }

  @Builder todoDayRow(todo: TodoWorkspaceItem) {
    Row({ space: Tokens.spaceM }) {
      Button({ type: ButtonType.Normal }) {
        Stack() {
          if (todo.isDone() && !todo.startError) {
            SymbolGlyph(Symbols.check).fontSize('12vp').fontColor([Colors.onAction])
          }
        }
          .width(22)
          .height(22)
          .borderRadius(Tokens.radiusCapsule)
          .border({
            width: 1.5,
            color: todo.isDone() && !todo.startError ? Colors.positive : this.isOverdue(todo) ? Colors.danger : Colors.secondary,
            radius: Tokens.radiusCapsule
          })
          .backgroundColor(todo.isDone() && !todo.startError ? Colors.positive : Color.Transparent)
      }
        .width(Tokens.controlBar)
        .height(Tokens.controlBar)
        .padding(0)
        .backgroundColor(Color.Transparent)
        .enabled(this.model.connected && !this.workspace.saving && !todo.scheduleOnly)
        .accessibilityText(tr(todo.isDone() ? 'reopen' : 'todo_complete') + ' · ' + todo.title)
        .onClick(() => { void this.toggleTodoDone(todo); })
        .id('todo.calendar.daycard.tick.' + todo.id)

      Button({ type: ButtonType.Normal }) {
        Column({ space: Tokens.spaceXs }) {
          Row({ space: Tokens.spaceS }) {
            Text(todo.title)
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(FontWeight.Medium)
              .fontColor(todo.isDone() ? Colors.secondary : Colors.ink)
              .decoration({ type: todo.isDone() ? TextDecorationType.LineThrough : TextDecorationType.None })
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)
            Text(this.timeLabel(todo))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(this.isOverdue(todo) ? Colors.danger : Colors.secondary)
              .maxLines(1)
          }
          .width('100%')

          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(6), cross: LengthMetrics.vp(4) } }) {
            if (this.workspace.state(todo) === 'working') {
              WorkingArcSpinner({ diameter: 10, tint: Colors.workingMark, surface: Color.Transparent, showCoreDot: true })
            } else if (this.workspace.state(todo) === 'needs_you') {
              NeedsYouPulseDot({ dotSize: 6, tint: Colors.needsMark, surface: Colors.surface, bordered: false })
            } else {
              Circle().width(6).height(6).fill(this.todoStateColor(todo))
            }
            Text(this.todoStateLabel(todo))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontWeight(600)
              .fontColor(this.todoStateColor(todo))
            if (this.workspace.projectTitle(todo)) {
              Text('· ' + this.workspace.projectTitle(todo))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            if (this.leadAgentSummary(todo)) {
              Text('· ' + this.leadAgentSummary(todo))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
          }
          .width('100%')
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
      }
        .layoutWeight(1)
        .padding({ top: Tokens.spaceS, bottom: Tokens.spaceS })
        .backgroundColor(Color.Transparent)
        .onClick(() => { void this.openTodoInline(todo); })
        .id('todo.calendar.daycard.entry.' + todo.id)

      SymbolGlyph(Symbols.expand).fontSize('12vp').fontColor([Colors.tertiary]).accessibilityLevel('no')
    }
    .width('100%')
    .constraintSize({ minHeight: Tokens.controlBar })
    .padding({ left: Tokens.spaceM, right: Tokens.spaceL, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
    .backgroundColor(this.focusedId === todo.id ? Colors.accentWell : Color.Transparent)
  }

  @Builder systemEventRow(ev: CalendarSystemEvent) {
    Column({ space: Tokens.spaceXs }) {
      Button({ type: ButtonType.Normal }) {
        Row({ space: Tokens.spaceM }) {
          Stack() {
            Circle().width(10).height(10).fill(Colors.teal)
          }
            .width(Tokens.controlBar)
            .height(Tokens.controlBar)
            .accessibilityLevel('no')

          Column({ space: Tokens.spaceXxs }) {
            Row({ space: Tokens.spaceS }) {
              Text(ev.title)
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
                .maxLines(2)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .layoutWeight(1)
              Text(this.eventTimeRange(ev))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(Colors.secondary)
            }
            .width('100%')

            if (ev.calendarName) {
              Text(ev.calendarName)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          SymbolGlyph(this.expandedEventId === ev.id ? Symbols.down : Symbols.expand)
            .fontSize('12vp')
            .fontColor([Colors.tertiary])
            .accessibilityLevel('no')
        }
        .width('100%')
        .padding({ left: Tokens.spaceM, right: Tokens.spaceL, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
      }
        .width('100%')
        .padding(0)
        .backgroundColor(Color.Transparent)
        .onClick(() => {
          Haptics.selection();
          this.expandedEventId = this.expandedEventId === ev.id ? '' : ev.id;
        })
        .id('todo.calendar.daycard.event.' + ev.id)

      if (this.expandedEventId === ev.id) {
        Text(tr('todo_calendar_system_event_readonly'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .padding({ left: Tokens.controlBar + Tokens.spaceM + Tokens.spaceM, right: Tokens.spaceL, bottom: Tokens.spaceS })
          .id('todo.calendar.daycard.event.readonly.' + ev.id)
      }
    }
    .width('100%')
  }

  @Builder inlineDetailView(todo: TodoWorkspaceItem) {
    Scroll() {
      Column({ space: Tokens.spaceL }) {
        PhoneTodoDetailForm({
          workspace: this.workspace,
          editor: this.editor,
          locale: this.locale,
          now: this.clock,
          status: this.todoStateLabel(todo),
          tone: Colors.link,
          statusMenu: () => { this.todoStatusMenu(); },
          onOpenSubtask: (child: TodoWorkspaceItem) => {
            void this.openTodoInline(child);
          },
          onLink: (address: string) => { this.onLink(address); }
        })

        if (todo.activeAgents().length > 0) {
          Column({ space: Tokens.spaceS }) {
            Text(tr('todo_agents'))
              .fontSize(Tokens.typeSize('sectionHeader', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('sectionHeader'))
              .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
              .fontWeight(600)
              .fontColor(Colors.secondary)
            Column({ space: 0 }) {
              ForEach(todo.activeAgents(), (agent: TodoWorkspaceAgent, idx: number) => {
                if (idx > 0) Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
                Button({ type: ButtonType.Normal }) {
                  Row({ space: Tokens.spaceS }) {
                    Column({ space: Tokens.spaceXxs }) {
                      Text(agent.title || tr('agent'))
                        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('bodyUi'))
                        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                        .fontColor(Colors.ink)
                      Text(this.workspace.machineName(agent.machineId))
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .fontColor(Colors.secondary)
                    }
                    .layoutWeight(1)
                    .alignItems(HorizontalAlign.Start)
                    SymbolGlyph(Symbols.expand).fontSize('12vp').fontColor([Colors.tertiary]).accessibilityLevel('no')
                  }
                  .width('100%')
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })
                }
                  .width('100%')
                  .padding(0)
                  .backgroundColor(Color.Transparent)
                  .onClick(() => this.jumpToAgent(agent))
                  .id('todo.calendar.daycard.agent.' + agent.sessionId)
              }, (agent: TodoWorkspaceAgent, idx: number) => [
                agent.machineId,
                agent.sessionId,
                idx > 0 ? 'd' : 'f',
                agent.title,
                this.workspace.machineName(agent.machineId)
              ].join('|'))
            }
            .width('100%')
            .backgroundColor(Colors.surface)
            .borderRadius(PhoneStyle.cardRadius)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }

        Button(tr('todo_calendar_open_full_detail'), { type: ButtonType.Capsule })
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlBar })
          .backgroundColor(Colors.control)
          .fontColor(Colors.link)
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .onClick(() => {
            Haptics.tap();
            this.detailOpenSeq++;
            this.detailTodoId = '';
            this.onClose();
            this.onOpenFullDetail(todo);
          })
          .id('todo.calendar.daycard.open_full_detail')
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.spaceXl })
    }
    .layoutWeight(1)
    .width('100%')
    .align(Alignment.Top)
    .id('todo.calendar.daycard.detail')
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: this.activeDetailTodo()?.title || this.dayTitle(),
        subtitle: this.activeDetailTodo() ? '' : this.dayLunarSubtitle(),
        closeIdentity: this.activeDetailTodo() ? 'todo.calendar.daycard.back' : 'todo.calendar.daycard.close',
        closeLabel: this.activeDetailTodo() ? tr('back') : tr('close'),
        leadingMark: this.activeDetailTodo() ? 'navigationBack' : 'navigationClose',
        trailingLabel: this.activeDetailTodo() ? '' : tr('todo_calendar_show_day'),
        trailingIdentity: this.activeDetailTodo() ? '' : 'todo.calendar.daycard.show_day',
        showDivider: true,
        onClose: () => {
          this.detailOpenSeq++;
          if (this.activeDetailTodo()) {
            this.detailTodoId = '';
          } else {
            this.onClose();
          }
        },
        onTrailing: () => {
          this.detailOpenSeq++;
          this.detailTodoId = '';
          this.onShowDay(this.dayMs);
        }
      })

      if (this.activeDetailTodo()) {
        this.inlineDetailView(this.activeDetailTodo()!)
      } else {
        Column({ space: Tokens.spaceS }) {
          Row({ space: Tokens.spaceS }) {
            Blank()
            Button({ type: ButtonType.Capsule }) {
              Row({ space: Tokens.spaceXs }) {
                SymbolGlyph(Symbols.plus).fontSize('15vp').fontColor([Colors.link]).accessibilityLevel('no')
                Text(tr('create'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontWeight(600)
                  .fontColor(Colors.link)
              }
            }
              .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.control)
              .onClick(() => {
                Haptics.tap();
                this.quickAddOpen = !this.quickAddOpen;
              })
              .id('todo.calendar.daycard.add')
          }
          .width('100%')
          .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS })

          if (this.quickAddOpen) {
            Column() {
              this.quickAddBox()
            }
            .width('100%')
            .padding({ left: Tokens.page, right: Tokens.page })
          }

          Scroll() {
            Column({ space: Tokens.spaceM }) {
              if (!this.dayTodos().length && !this.dayEvents().length) {
                Text(tr('todo_calendar_day_empty'))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontColor(Colors.secondary)
                  .width('100%')
                  .textAlign(TextAlign.Center)
                  .padding({ top: Tokens.spaceXl, bottom: Tokens.spaceXl })
                  .id('todo.calendar.daycard.empty')
              } else {
                if (this.dayTodos().length > 0) {
                  Column({ space: 0 }) {
                    ForEach(this.dayTodos(), (item: TodoWorkspaceItem, idx: number) => {
                      if (idx > 0) Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.controlBar + Tokens.spaceM })
                      this.todoDayRow(item)
                    }, (item: TodoWorkspaceItem, idx: number) => [
                      item.id,
                      idx > 0 ? 'd' : 'f',
                      this.focusedId === item.id ? '1' : '0',
                      item.title,
                      String(item.isDone()),
                      item.startError,
                      this.workspace.state(item),
                      item.dueAt,
                      item.dueDate,
                      this.workspace.projectTitle(item),
                      this.leadAgentSummary(item),
                      item.updatedAt
                    ].join('|'))
                  }
                  .width('100%')
                  .backgroundColor(Colors.surface)
                  .borderRadius(PhoneStyle.cardRadius)
                  .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
                  .clip(true)
                }

                if (this.dayEvents().length > 0) {
                  Column({ space: Tokens.spaceXs }) {
                    Text(tr('todo_calendar_system_events'))
                      .fontSize(Tokens.typeSize('sectionHeader', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('sectionHeader'))
                      .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
                      .fontWeight(600)
                      .fontColor(Colors.secondary)
                      .padding({ left: Tokens.spaceXs })
                    Column({ space: 0 }) {
                      ForEach(this.dayEvents(), (ev: CalendarSystemEvent, idx: number) => {
                        if (idx > 0) Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.controlBar + Tokens.spaceM })
                        this.systemEventRow(ev)
                      }, (ev: CalendarSystemEvent, idx: number) => [
                        ev.id,
                        idx > 0 ? 'd' : 'f',
                        this.expandedEventId === ev.id ? '1' : '0',
                        ev.title,
                        ev.calendarName,
                        String(ev.startMs),
                        String(ev.endMs),
                        String(ev.allDay)
                      ].join('|'))
                    }
                    .width('100%')
                    .backgroundColor(Colors.surface)
                    .borderRadius(PhoneStyle.cardRadius)
                    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
                    .clip(true)
                  }
                  .width('100%')
                  .alignItems(HorizontalAlign.Start)
                }
              }
            }
            .width('100%')
            .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.spaceXl })
          }
          .layoutWeight(1)
          .width('100%')
          .align(Alignment.Top)
        }
        .layoutWeight(1)
        .width('100%')
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('todo.calendar.daycard')
  }
}
