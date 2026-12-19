import { i18n } from '@kit.LocalizationKit';
import { LengthMetrics } from '@kit.ArkUI';
import { clientLocale } from '../core/ClientLocale';
import { interactionIsDelegated } from '../models/InteractionDecision';
import { briefWaitDuration } from '../core/PhoneBrief';
import { phoneWhenText } from '../core/PhoneDate';
import { isMeaningfulTime, parseTimeMs } from '../core/TimeRule';
import {
  NeedsYouTimePart,
  NeedsYouTimeStrings,
  NeedsYouTimeTone,
  formatNeedsYouTimeLine,
  isValidWaitIso
} from '../core/NeedsYouTime';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { AssistantFeedModel } from '../models/AssistantFeed';
import { BriefOpenButton, BriefRowActions } from './BriefRowActions';
import { CardLinksView } from './CardLinksView';
import type { CardDeliverableLink } from '../core/CardLinks';
import { extractBriefRowDeliverables } from '../core/CardLinks';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import {
  AcceptVerificationItem,
  acceptAllItems,
  acceptVerificationErrorKey,
  isAcceptAllEligibleCount,
  summarizeAcceptVerificationCounts,
  VerificationCandidate
} from '../core/AcceptVerifications';
import {
  parseVerifyDrawerEnabled,
  subscribeVerifyDrawerChange,
  VERIFY_DRAWER_STORAGE_KEY
} from '../core/LabsSettings';
import { VerifyDrawerSheet } from './VerifyDrawerSheet';

const STAGES: string[] = ['plan', 'develop', 'review', 'merge', 'deploy', 'verify'];
const TODAY_SECTION_LIMIT: number = 3;

interface TodayDigestEntry {
  kind: string;
  row: Record<string, Object>;
}

@ComponentV2
export struct AssistantBriefCard {
  @Require @Param model: ClientModel;
  @Require @Param feed: AssistantFeedModel;
  @Require @Param item: Record<string, Object>;
  @Param active: boolean = false;
  @Event onOpen: (row: ResourceRow) => void = () => {};
  @Event onOpenTriage: () => void = () => {};
  @Event onOpenRunningTray: () => void = () => {};
  @Event onPreparePrompt: (promptText: string) => void = (_promptText: string) => {};
  @Event onLink: (address: string) => void = (_address: string) => {};

  private rowDeliverables(row: Record<string, Object>): CardDeliverableLink[] {
    return extractBriefRowDeliverables(row, Wire.text(row, 'id'));
  }
  @Local pastOpen: boolean = false;
  @Local stageWidth: number = 0;
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private needsTimeNow: number = Date.now();
  @Local private verifyDrawerEnabled: boolean = false;
  @Local private verifyDrawerOpen: boolean = false;
  @Local private verifyDrawerRow: Record<string, Object> | undefined = undefined;
  private lastItemId: string = '';
  private needsTickTimer: number = -1;
  private unsubscribeVerifyDrawer: (() => void) | undefined;

  aboutToAppear(): void {
    this.lastItemId = Wire.text(this.item, 'id');
    this.needsTimeNow = Date.now();
    this.needsTickTimer = setInterval(() => { this.needsTimeNow = Date.now(); }, 60000);
    this.unsubscribeVerifyDrawer = subscribeVerifyDrawerChange((enabled: boolean) => {
      this.verifyDrawerEnabled = enabled;
    });
    this.refreshVerifyDrawerPref();
  }

  aboutToDisappear(): void {
    if (this.needsTickTimer !== -1) {
      clearInterval(this.needsTickTimer);
      this.needsTickTimer = -1;
    }
    if (this.unsubscribeVerifyDrawer) {
      this.unsubscribeVerifyDrawer();
      this.unsubscribeVerifyDrawer = undefined;
    }
  }

  @Monitor('active', 'model.profile')
  onVerifyDrawerScopeChanged(): void {
    this.refreshVerifyDrawerPref();
  }

  private refreshVerifyDrawerPref(): void {
    if (!this.model?.profile?.id || typeof this.model.captureView !== 'function') return;
    this.model.captureView(VERIFY_DRAWER_STORAGE_KEY).read().then((raw: string) => {
      this.verifyDrawerEnabled = parseVerifyDrawerEnabled(raw);
    }).catch(() => {});
  }

  private openVerifyDrawer(row: Record<string, Object>): void {
    Haptics.selection();
    this.verifyDrawerRow = row;
    this.verifyDrawerOpen = true;
  }

  @Builder verifyDrawerSheetBuilder() {
    if (this.verifyDrawerRow) {
      VerifyDrawerSheet({
        model: this.model,
        feed: this.feed,
        item: this.item,
        row: this.verifyDrawerRow,
        active: this.owned(),
        showsOpen: !!this.destination('accept', this.verifyDrawerRow),
        onLink: (address: string) => this.onLink(address),
        onOpen: () => {
          if (this.verifyDrawerRow) this.openRow('accept', this.verifyDrawerRow);
        },
        onClose: () => {
          this.verifyDrawerOpen = false;
        }
      })
    }
  }

  @Monitor('item') onItemChanged(): void {
    const nextId = Wire.text(this.item, 'id');
    if (nextId !== this.lastItemId) {
      this.lastItemId = nextId;
      this.pastOpen = false;
    }
  }

  @Computed get body(): Record<string, Object> { return Wire.object(this.item, 'body'); }
  @Computed get isTodayCard(): boolean { return Wire.text(this.item, 'kind') === 'today'; }
  @Computed get hasPastRows(): boolean { return this.rows('failed').length + this.rows('done').length > 0; }
  @Computed get stageNamesFit(): boolean {
    if (this.stageWidth <= 0) return true;
    const ui = this.getUIContext();
    const font = Tokens.interfaceFontVp(13, nativeEnvironment.fontScale);
    return STAGES.every((stage: string) => ui.px2vp(ui.getMeasureUtils().measureText({
      textContent: tr('session_brief_stage_' + stage), fontSize: font, fontWeight: FontWeight.Medium
    })) <= this.stageWidth / STAGES.length);
  }

  @Computed get setupRows(): Record<string, Object>[] {
    const seen = new Set<string>();
    return this.rows('setup').filter((line: Record<string, Object>) => {
      const id = Wire.text(line, 'id');
      if (!id || !Wire.text(line, 'text').trim() || seen.has(id)) return false;
      seen.add(id);
      return true;
    });
  }

  private owned(): boolean {
    const conversation = Wire.text(this.item, 'conversation'), manager = Wire.text(this.item, 'manager');
    return this.active && this.model.connected && this.model.selected.kind === 'conversation' &&
      (!conversation || conversation === this.model.selected.id) && (!manager || manager === this.model.profile.manager);
  }

  private destination(section: string, row: Record<string, Object>): ResourceRow | undefined {
    if (!this.owned()) return undefined;
    const id = Wire.text(row, 'id');
    if (!id) return undefined;
    if (section === 'waiting' || section === 'later') {
      const machine = Wire.text(row, 'machine_id'), session = Wire.text(row, 'session_id');
      if (!machine || !session) return section === 'waiting' ? this.model.briefWaitingSession(id) : undefined;
      return this.model.sessions.find((agent: ResourceRow) => agent.machine === machine && (agent.session || agent.id) === session &&
        agent.manager === this.model.profile.manager && (!agent.group || agent.group === this.model.profile.id));
    }
    if (!['accept', 'progress', 'done'].includes(section)) return undefined;
    const todo = new ResourceRow(id, Wire.text(row, 'title'), 'todo');
    todo.group = this.model.profile.id;
    todo.manager = this.model.profile.manager;
    return todo;
  }

  private rows(section: string): Record<string, Object>[] { return Wire.rows(this.body, section); }

  private count(section: string): number {
    return Math.max(this.rows(section).length, Wire.number(this.body, section + '_total'));
  }

  private stageText(key: string, stage: string): string {
    return tr(key).replace('{step}', String(STAGES.indexOf(stage) + 1)).replace('{total}', String(STAGES.length))
      .replace('{name}', tr('session_brief_stage_' + stage));
  }

  private shownStage(row: Record<string, Object>): string {
    return Wire.text(row, 'stage_kind') === 'general' ? '' : Wire.text(row, 'stage').trim();
  }

  private pastTitle(): string {
    return tr('session_brief_past').replace('{hours}', String(Wire.number(this.body, 'hours', 12)))
      .replace('{done}', String(this.count('done'))).replace('{failed}', String(this.count('failed')));
  }

  private language(): string {
    return this.model.language && this.model.language !== 'default' ? this.model.language : i18n.System.getSystemLanguage();
  }

  private needsTimeStrings(): NeedsYouTimeStrings {
    return {
      justNow: tr('agent_time_just_now'),
      minutesAgo: tr('needs_time_minutes_ago'),
      hoursAgo: tr('needs_time_hours_ago'),
      askedPrefix: tr('needs_time_asked'),
      dueAt: tr('needs_time_due'),
      leftUnderMin: tr('needs_time_left_under_min'),
      leftSpan: tr('needs_time_left_span'),
      justOverdue: tr('needs_time_just_overdue'),
      overdueSpan: tr('needs_time_overdue_span'),
      stillWaiting: tr('needs_time_still_waiting'),
      unitMinutes: tr('needs_time_unit_minutes'),
      unitHours: tr('needs_time_unit_hours'),
      unitDays: tr('needs_time_unit_days')
    };
  }

  private briefDeadlineInfo(row: Record<string, Object>): NeedsYouTimePart {
    const ask = Wire.object(row, 'ask');
    const delivery = Wire.text(ask, 'delivery') || Wire.text(row, 'delivery');
    const chosen = Wire.text(ask, 'chosen') || Wire.text(row, 'chosen');
    const blocked = delivery === 'blocked' && !!chosen.trim();
    const deadline = blocked ? undefined : (Wire.text(row, 'deadline') || Wire.text(row, 'deadline_at') || undefined);
    const askedAt = Wire.text(row, 'asked_at') || Wire.text(row, 'created_at') || undefined;
    if (!isValidWaitIso(deadline) && !isValidWaitIso(askedAt)) {
      const empty: NeedsYouTimePart = { text: '', tone: 'normal' };
      return empty;
    }
    return formatNeedsYouTimeLine({
      since: askedAt,
      asked: Boolean(Wire.text(row, 'asked_at')),
      deadline,
      holds: blocked || Wire.bool(row, 'holds', false) || Wire.text(row, 'default') === 'never'
    }, this.needsTimeNow, this.needsTimeStrings());
  }

  private briefDeadlineTint(tone: NeedsYouTimeTone): ResourceColor {
    if (tone === 'overdue') return Colors.danger;
    if (tone === 'soon') return Colors.working;
    return Colors.secondary;
  }

  private meta(row: Record<string, Object>): string {
    const wait = briefWaitDuration(Wire.number(row, 'waited_s'), this.language(),
      tr('session_brief_days'), tr('session_brief_hours'), tr('session_brief_minutes'));
    const parts = [tr('session_brief_waited').replace('{value}', wait)];
    if (Wire.bool(row, 'nudged')) parts.push(tr('session_brief_nudged'));
    const from = Wire.text(row, 'from').trim();
    if (from) parts.push(from);
    return parts.join(' · ');
  }

  private pastDetail(section: string, row: Record<string, Object>): string {
    const at = Date.parse(Wire.text(row, 'at'));
    const time = Number.isFinite(at) ? new Date(at).toLocaleTimeString(clientLocale(this.language()), {
      hour: '2-digit', minute: '2-digit', hour12: false }) : '';
    if (section === 'done') return time;
    const why = Wire.text(row, 'why').trim();
    if (!time) return why;
    const state = Wire.text(row, 'kind') === 'routine' ? (Wire.bool(row, 'skipped') ? 'skipped' : 'run_failed') : 'start_failed';
    const summary = tr('session_brief_' + state).replace('{value}', time);
    return why ? summary + ' — ' + why : summary;
  }

  private stepAccessibility(name: string, stage: string, index: number): string {
    const current = STAGES.indexOf(stage);
    const state = index < current ? 'done' : index === current ? 'current' : 'ahead';
    return tr('session_brief_stage_' + state).replace('{value}', tr('session_brief_stage_' + name))
      .replace('{step}', String(index + 1)).replace('{total}', String(STAGES.length));
  }

  private briefTodoAsks(row: Record<string, Object>, rawTodo: Record<string, Object>): number {
    let asks = Array.isArray(row['asks'])
      ? (row['asks'] as Object[]).length
      : Wire.number(row, 'asks', 0);
    asks += Array.isArray(rawTodo['asks'])
      ? (rawTodo['asks'] as Object[]).length
      : Wire.number(rawTodo, 'asks', 0);
    const id = Wire.text(rawTodo, 'id');
    const agents = Wire.rows(rawTodo, 'agents').filter((a: Record<string, Object>) =>
      !Wire.text(a, 'released_at') && !Wire.text(a, 'dismissed_at')
    );
    const decisions = this.model.pendingDecisions.length
      ? this.model.pendingDecisions
      : this.model.decision ? [this.model.decision] : [];
    for (const d of decisions) {
      if (interactionIsDelegated(d)) continue;
      const parsed = Wire.parse(d.raw);
      const matchesId = id && (Wire.text(Wire.object(parsed, 'todo'), 'id') === id || Wire.text(parsed, 'todo_id') === id);
      const matchesAgent = agents.some((a: Record<string, Object>) =>
        Wire.text(a, 'machine_id') === d.machine && Wire.text(a, 'session_id') === d.session
      );
      if (matchesId || matchesAgent) asks++;
    }
    if (asks === 0 && agents.length > 0) {
      const hasAskingSession = this.model.sessions.some((s: ResourceRow) =>
        s.manager === this.feed.owner &&
        s.state === 'needs_you' &&
        agents.some((a: Record<string, Object>) =>
          Wire.text(a, 'machine_id') === s.machine && Wire.text(a, 'session_id') === (s.session || s.id)
        )
      );
      if (hasAskingSession) asks++;
    }
    return asks;
  }

  private briefScope(): string {
    return JSON.stringify([this.model.scope(), this.model.connectionGeneration(), this.feed.conversationId]);
  }

  private briefAcceptAllCandidates(): AcceptVerificationItem[] {
    if (!this.owned() || !this.model.mainId || this.feed.conversationId !== this.model.mainId) return [];
    const candidates: VerificationCandidate[] = [];
    for (const row of this.rows('accept')) {
      if (this.feed.briefOutcome('accept', row) === 'completed') continue;
      const id = Wire.text(row, 'id');
      const rawTodo = this.feed.directoryTodos.find((t: Record<string, Object>) => Wire.text(t, 'id') === id);
      if (rawTodo) {
        candidates.push({ todo: rawTodo, asks: this.briefTodoAsks(row, rawTodo) });
      }
    }
    return acceptAllItems(candidates);
  }

  private promptBriefAcceptAll(items: AcceptVerificationItem[]): void {
    if (!this.owned() || !items.length || this.feed.acceptingVerifications) return;
    Haptics.tap();
    const count = items.length;
    const scope = this.briefScope();
    const titleKey = count === 1 ? 'accept_all_title_one' : 'accept_all_title_other';
    this.getUIContext().showAlertDialog({
      title: tr(titleKey).replace('{count}', String(count)),
      message: tr('accept_all_message'),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('accept_all_confirm'),
        action: () => {
          if (!this.owned() || this.briefScope() !== scope) return;
          void this.executeBriefAcceptAll(items);
        }
      }
    });
  }

  private async executeBriefAcceptAll(items: AcceptVerificationItem[]): Promise<void> {
    const scope = this.briefScope();
    try {
      const reply = await this.feed.acceptVerifications(items);
      if (!reply || !this.owned() || this.briefScope() !== scope) return;
      const summary = summarizeAcceptVerificationCounts(
        reply.accepted,
        reply.handled,
        reply.skipped,
        reply.failed,
        reply.detailCode || ''
      );
      if (summary.kind === 'success') {
        Haptics.success();
        toastCenter.success(tr(summary.messageKey).replace('{count}', String(summary.acceptedCount)));
      } else if (summary.kind === 'partial') {
        Haptics.warning();
        toastCenter.info(
          tr(summary.messageKey)
            .replace('{count}', String(summary.acceptedCount))
            .replace('{left}', String(summary.leftCount))
        );
      } else {
        Haptics.error();
        toastCenter.error(tr(summary.messageKey));
      }
    } catch (error) {
      if (!this.owned() || this.briefScope() !== scope) return;
      Haptics.error();
      const rec = error as Object as Record<string, Object>;
      const status = typeof rec['status'] === 'number' ? rec['status'] as number : 0;
      const code = typeof rec['code'] === 'string' ? rec['code'] as string : '';
      toastCenter.error(tr(acceptVerificationErrorKey(status, code)));
    }
  }

  @Builder note(value: string) {
    Text(value)
      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption'))
      .maxFontScale(Tokens.typeMaxScale('caption'))
      .fontFeature(Tokens.tabularNumerals)
      .fontColor(Colors.secondary)
      .wordBreak(WordBreak.BREAK_WORD)
  }

  @Builder more(count: number) {
    if (count > 0) this.note(tr('session_brief_more').replace('{count}', String(count)))
  }

  @Builder heading(label: string, empty: boolean = false) {
    Row({ space: 6 }) {
      Text(label)
        .fontSize(Tokens.typeSize('sectionHeader', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('sectionHeader'))
        .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
        .fontFeature(Tokens.tabularNumerals)
        .fontWeight(empty ? FontWeight.Normal : 600)
        .fontColor(empty ? Colors.tertiary : Colors.secondary)
    }.padding({ top: 4 }).accessibilityGroup(true)
  }

  private cardTimestampLabel(): string {
    const raw = Wire.text(this.item, 'at') || Wire.text(this.item, 'created_at');
    return phoneWhenText(raw, this.needsTimeNow, this.language());
  }

  private todayClockTime(raw: string): string {
    const ms = parseTimeMs(raw);
    if (!isMeaningfulTime(ms, this.needsTimeNow, true)) return '';
    return new Date(ms).toLocaleTimeString(clientLocale(this.language()), {
      hour: '2-digit',
      minute: '2-digit',
      hour12: false
    });
  }

  private todayNeedEntries(): TodayDigestEntry[] {
    const out: TodayDigestEntry[] = [];
    for (const r of this.rows('waiting')) out.push({ kind: 'waiting', row: r });
    for (const r of this.rows('pending_review')) out.push({ kind: 'review', row: r });
    return out;
  }

  private todayPastEntries(): TodayDigestEntry[] {
    const out: TodayDigestEntry[] = [];
    for (const r of this.rows('failed')) out.push({ kind: 'failed', row: r });
    for (const r of this.rows('done')) out.push({ kind: 'done', row: r });
    return out;
  }

  private todayAtMePreview(): string {
    const chats = this.rows('at_me').slice(0, 2);
    const lines: string[] = [];
    for (const chat of chats) {
      const name = Wire.text(chat, 'name').trim();
      const preview = Wire.text(chat, 'preview').trim();
      if (name && preview) lines.push(name + ': ' + preview);
      else if (name || preview) lines.push(name || preview);
    }
    return lines.join('\n');
  }

  private openTodoId(row: Record<string, Object>): void {
    if (!this.owned()) return;
    const id = Wire.text(row, 'id');
    if (!id) return;
    const todo = new ResourceRow(id, Wire.text(row, 'title'), 'todo');
    todo.group = this.model.profile.id;
    todo.manager = this.model.profile.manager;
    this.onOpen(todo);
  }

  private todayWaitingDetail(row: Record<string, Object>): string {
    const explicitAsk = Wire.text(row, 'ask').trim();
    if (explicitAsk) return explicitAsk;
    const id = Wire.text(row, 'id');
    if (!id) return '';
    const decisions = this.model.pendingDecisions.length
      ? this.model.pendingDecisions
      : (this.model.decision ? [this.model.decision] : []);
    for (const d of decisions) {
      if (interactionIsDelegated(d)) continue;
      const parsed = Wire.parse(d.raw);
      const todoId = Wire.text(Wire.object(parsed, 'todo'), 'id') || Wire.text(parsed, 'todo_id');
      if (todoId === id) {
        const prompt = (Wire.text(parsed, 'question') || d.prompt || Wire.text(parsed, 'title')).trim();
        if (prompt) return prompt;
      }
    }
    return '';
  }

  @Builder stageDot(index: number, current: number) {
    Stack() {
      Row() {
        Divider().strokeWidth(1).color(index === 0 ? Color.Transparent : index <= current ? Colors.positive : Colors.divider).layoutWeight(1)
        Divider().strokeWidth(1).color(index === STAGES.length - 1 ? Color.Transparent : index < current ? Colors.positive : Colors.divider).layoutWeight(1)
      }.width('100%')
      Circle().width(PhoneStyle.formSize(16, 21, this.env.fontScale)).aspectRatio(1)
        .fill(index < current ? Colors.positive : index === current ? Colors.link : Colors.surface)
        .stroke(index > current ? Colors.divider : Color.Transparent).strokeWidth(1)
      if (index < current) SymbolGlyph(Symbols.check).fontSize('12vp').fontColor([Colors.onAction])
      if (index === current) Circle().width(PhoneStyle.formSize(18, 24, this.env.fontScale)).aspectRatio(1)
        .fill(Color.Transparent).stroke(Colors.link).strokeWidth(1).opacity(0.35)
    }.width('100%').height(PhoneStyle.formSize(18, 24, this.env.fontScale))
  }

  @Builder stages(stage: string) {
    Column({ space: 4 }) {
      Row() {
        ForEach(STAGES, (name: string, index: number) => {
          Column({ space: 4 }) {
            this.stageDot(index, STAGES.indexOf(stage))
            if (this.stageNamesFit) Text(tr('session_brief_stage_' + name))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(name === stage ? Colors.link : index < STAGES.indexOf(stage) ? Colors.ink : Colors.secondary)
              .fontWeight(name === stage ? 600 : FontWeight.Normal).textAlign(TextAlign.Center).maxLines(1)
          }.layoutWeight(1).accessibilityGroup(!this.stageNamesFit)
            .accessibilityText(this.stageNamesFit ? '' : this.stepAccessibility(name, stage, index))
            .id('assistant.brief.stage.' + stage + '.' + name)
        }, (name: string) => name)
      }.width('100%')
      if (!this.stageNamesFit) Text(this.stageText('session_brief_stage_summary', stage))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontFeature(Tokens.tabularNumerals)
        .fontWeight(600).fontColor(Colors.link)
    }.width('100%').onAreaChange((_: Area, area: Area) => { this.stageWidth = Number(area.width); })
      .alignItems(HorizontalAlign.Start).accessibilityGroup(this.stageNamesFit)
      .accessibilityText(this.stageNamesFit ? this.stageText('session_brief_stage_accessibility', stage) : '')
      .id('assistant.brief.stage.' + stage)
  }

  private openRow(section: string, row: Record<string, Object>): void {
    const target = this.destination(section, row);
    if (target) this.onOpen(target);
  }

  @Builder title(row: Record<string, Object>) {
    Text(Wire.text(row, 'title') || Wire.text(row, 'why'))
      .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('secondary'))
      .maxFontScale(Tokens.typeMaxScale('secondary'))
      .fontWeight(FontWeight.Medium)
      .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
      .fontColor(Colors.ink).wordBreak(WordBreak.BREAK_WORD)
  }

  @Builder pastRow(section: string, row: Record<string, Object>) {
    Row({space: 8}) {
      SymbolGlyph(section === 'done' ? $r('sys.symbol.checkmark_circle_fill') : $r('sys.symbol.exclamationmark_circle_fill'))
        .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab)).fontColor([section === 'done' ? Colors.positive : Colors.danger])
      Column({space: 2}) {
        this.title(row)
        if (this.pastDetail(section, row)) this.note(this.pastDetail(section, row))
      }.alignItems(HorizontalAlign.Start).layoutWeight(1)
      if (this.destination(section, row)) SymbolGlyph(Symbols.expand).fontSize('12vp').fontColor([Colors.tertiary])
    }.width('100%').padding({top: 2, bottom: 2}).accessibilityGroup(true)
      .onClick(this.destination(section, row) ? () => { this.openRow(section, row); } : undefined)
      .id('assistant.brief.' + section + '.' + Wire.text(row, 'id'))
  }

  @Builder itemRow(section: string, row: Record<string, Object>) {
    Column({ space: 4 }) {
      Row({ space: 12 }) {
        Column({space: 2}) {
          this.title(row)
          if (section === 'waiting') this.note(this.meta(row))
          if (section === 'waiting' && this.briefDeadlineInfo(row).text) {
            Text(this.briefDeadlineInfo(row).text)
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(this.briefDeadlineTint(this.briefDeadlineInfo(row).tone))
          }
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)
        if ((section === 'waiting' || section === 'progress') && this.destination(section, row)) {
          BriefOpenButton({title: Wire.text(row, 'title'), identity: 'assistant.brief.' + section + '.' + Wire.text(row, 'id'),
            onOpen: () => this.openRow(section, row)})
        }
      }.width('100%')
      if (section === 'accept' && this.verifyDrawerEnabled) {
        Button(tr('verify_drawer_open_action'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: 32 })
          .responseRegion({ x: 0, y: -6, width: '100%', height: Tokens.controlBar })
          .padding({ left: 12, right: 12 })
          .backgroundColor(Colors.control)
          .fontColor(Colors.link)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .accessibilityText(tr('verify_drawer_open_action') + ' ' + Wire.text(row, 'title'))
          .onClick(() => { this.openVerifyDrawer(row); })
          .id('assistant.brief.verify_drawer.' + Wire.text(row, 'id'))
      }
      if (section === 'accept' && Wire.text(row, 'verdict')) {
        Text(Wire.text(row, 'verdict'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.ink)
      }
      if (section === 'accept' && Wire.text(row, 'detail')) this.note(Wire.text(row, 'detail'))
      if (section === 'accept' && this.rowDeliverables(row).length > 0) {
        CardLinksView({
          links: this.rowDeliverables(row),
          todoId: Wire.text(row, 'id'),
          idPrefix: 'assistant.brief.link.' + Wire.text(row, 'id', section),
          compact: true,
          onLink: (address: string) => this.onLink(address)
        })
      }
      if (section === 'accept' && Wire.text(row, 'recommend')) {
        this.note(tr('session_brief_recommended').replace('{value}', Wire.text(row, 'recommend')))
      }
      if (section === 'later' || section === 'accept') {
        this.note(this.meta(row))
        if (this.briefDeadlineInfo(row).text) {
          Text(this.briefDeadlineInfo(row).text)
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(this.briefDeadlineTint(this.briefDeadlineInfo(row).tone))
        }
        Flex({
          direction: FlexDirection.Row,
          wrap: FlexWrap.Wrap,
          justifyContent: FlexAlign.End,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(8), cross: LengthMetrics.vp(6) }
        }) {
          if (section === 'accept' && this.owned() && !this.feed.briefOutcome(section, row)) {
            Button(tr('card_action_verify_return'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: Tokens.controlTouch })
              .padding({ left: 12, right: 12 })
              .backgroundColor(Colors.control)
              .fontColor(Colors.link)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .accessibilityText(tr('card_action_verify_return') + ' ' + Wire.text(row, 'title'))
              .onClick(() => { this.openVerifyDrawer(row); })
              .id('assistant.brief.return.' + Wire.text(row, 'id'))
          }
          BriefRowActions({feed: this.feed, item: this.item, row: row, section: section, active: this.owned(),
            showsOpen: !!this.destination(section, row), onOpen: () => this.openRow(section, row)})
        }.width('100%')
      }
      if (section === 'progress' && STAGES.includes(this.shownStage(row))) this.stages(this.shownStage(row))
      else if (section === 'progress' && this.shownStage(row)) this.note(this.shownStage(row))
    }.width('100%').alignItems(HorizontalAlign.Start).padding({top: 4, bottom: 4})
  }

  @Builder section(section: string) {
    Column({ space: 4 }) {
      Flex({
        wrap: FlexWrap.Wrap,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        justifyContent: FlexAlign.SpaceBetween,
        space: { main: LengthMetrics.vp(8), cross: LengthMetrics.vp(6) }
      }) {
        Row() {
          this.heading(
            tr('session_brief_' + section + '_count').replace('{count}', String(this.count(section))),
            this.count(section) === 0
          )
        }
        .flexShrink(1)
        if (section === 'accept' && isAcceptAllEligibleCount(this.briefAcceptAllCandidates().length)) {
          Button(tr('accept_all_button').replace('{count}', String(this.briefAcceptAllCandidates().length)), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlTouch })
            .padding({ left: 10, right: 10 })
            .backgroundColor(Colors.action)
            .fontColor(Colors.onAction)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .accessibilityText(tr('accept_all_button').replace('{count}', String(this.briefAcceptAllCandidates().length)))
            .enabled(!this.feed.acceptingVerifications && this.model.connected)
            .onClick(() => { this.promptBriefAcceptAll(this.briefAcceptAllCandidates()); })
            .id('assistant.brief.accept_all')
        }
      }
      .width('100%')
      ForEach(this.rows(section), (row: Record<string, Object>) => {
        if (section !== 'accept' || this.feed.briefOutcome(section, row) !== 'completed') this.itemRow(section, row)
      },
        (row: Record<string, Object>, index: number) => section + ':' + String(index) + ':' + Wire.text(row, 'id') + ':' + Wire.text(row, 'title') + ':' + Wire.text(row, 'verdict') + ':' + Wire.text(row, 'detail') +
          (section === 'accept' ? ':' + Wire.text(row, 'group') + ':' + Wire.text(row, 'manager') + ':' + Wire.text(row, 'asked_at') : ''))
      this.more(this.count(section) - this.rows(section).length)
    }.width('100%').alignItems(HorizontalAlign.Start).id('assistant.brief.' + section)
  }

  @Builder past() {
    Column({ space: 4 }) {
      if (this.hasPastRows) {
        Row({ space: 8 }) {
          this.heading(this.pastTitle(), false)
          Blank()
          SymbolGlyph(this.pastOpen ? Symbols.up : Symbols.down).fontSize(Tokens.interfaceFontVp(14, nativeEnvironment.fontScale)).fontColor([Colors.tertiary])
        }.width('100%').constraintSize({ minHeight: Tokens.controlTouch }).accessibilityGroup(true).accessibilityRole(AccessibilityRoleType.BUTTON)
          .accessibilityDescription(tr(this.pastOpen ? 'control_expanded' : 'control_collapsed'))
          .onClick(() => { this.pastOpen = !this.pastOpen; }).id('assistant.brief.past')
      } else {
        this.heading(this.pastTitle(), true)
      }
      if (this.hasPastRows && this.pastOpen) {
        ForEach(this.rows('failed'), (row: Record<string, Object>) => { this.pastRow('failed', row) },
          (row: Record<string, Object>, index: number) => String(index) + ':' + Wire.text(row, 'id') + ':' + Wire.text(row, 'title') + ':' + Wire.text(row, 'detail'))
        ForEach(this.rows('done'), (row: Record<string, Object>) => { this.pastRow('done', row) },
          (row: Record<string, Object>, index: number) => String(index) + ':' + Wire.text(row, 'id') + ':' + Wire.text(row, 'title') + ':' + Wire.text(row, 'detail'))
        this.more(this.count('failed') + this.count('done') - this.rows('failed').length - this.rows('done').length)
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder setup() {
    Column({ space: 4 }) {
      this.heading(tr('session_brief_setup'), false)
      this.note(tr('session_brief_setup_note'))
      ForEach(this.setupRows, (line: Record<string, Object>) => {
        Row({ space: 12 }) {
          Text(Wire.text(line, 'text'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink).layoutWeight(1)
          if (['triage_decide', 'triage_auto_continue', 'triage_wake'].includes(Wire.text(line, 'id')) && this.owned()) {
            Button(tr('open_settings'), {type: ButtonType.Capsule})
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .labelStyle({maxLines: 1, overflow: TextOverflow.Ellipsis})
              .constraintSize({minHeight: Tokens.controlTouch})
              .fontWeight(600).padding({left: 12, right: 12}).backgroundColor(Colors.control).fontColor(Colors.link)
              .accessibilityText(tr('open_settings') + ' ' + Wire.text(line, 'text'))
              .onClick(() => { if (this.owned()) this.onOpenTriage(); }).id('assistant.brief.setup.' + Wire.text(line, 'id'))
          }
        }.width('100%').padding({top: 4, bottom: 4})
      }, (line: Record<string, Object>, index: number) => Wire.text(line, 'id') + ':' + String(index))
    }.width('100%').alignItems(HorizontalAlign.Start).id('assistant.brief.setup')
  }

  @Builder todayDigestRow(dotColor: ResourceColor, icon: Resource | undefined, iconColor: ResourceColor, titleText: string, detailText: string, timeText: string, showsChevron: boolean, rowId: string, onTap: (() => void) | undefined) {
    Row({ space: 10 }) {
      if (icon !== undefined) {
        SymbolGlyph(icon)
          .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
          .fontColor([iconColor])
      } else {
        Circle().width(8).height(8).fill(dotColor)
      }
      Column({ space: 2 }) {
        Text(titleText)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontWeight(FontWeight.Medium)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .fontColor(Colors.ink)
        if (detailText) {
          Text(detailText)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .fontColor(Colors.secondary)
        }
      }.alignItems(HorizontalAlign.Start).layoutWeight(1)
      if (timeText) {
        Text(timeText)
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.tertiary)
      }
      if (showsChevron) {
        SymbolGlyph(Symbols.expand).fontSize('12vp').fontColor([Colors.tertiary])
      }
    }
    .width('100%')
    .constraintSize({ minHeight: Tokens.controlTouch })
    .padding({ top: 4, bottom: 4 })
    .accessibilityGroup(true)
    .onClick(onTap)
    .id(rowId)
  }

  @Builder todayBody() {
    if (
      this.todayNeedEntries().length === 0 &&
      this.rows('done').length === 0 &&
      Math.max(Wire.number(this.body, 'failed_total', 0), this.rows('failed').length) === 0 &&
      Wire.number(this.body, 'working', 0) <= 0 &&
      this.rows('meetings').length === 0 &&
      this.rows('at_me').length === 0
    ) {
      this.note(tr('card_action_today_empty'))
    } else {
      Column({ space: 8 }) {
        if (this.todayNeedEntries().length > 0) {
          Column({ space: 2 }) {
            this.heading(
              tr('card_action_section_count')
                .replace('{title}', tr('card_action_today_needs_you'))
                .replace('{count}', String(this.todayNeedEntries().length)),
              false
            )
            ForEach(
              this.todayNeedEntries().slice(0, TODAY_SECTION_LIMIT),
              (entry: TodayDigestEntry) => {
                this.todayDigestRow(
                  entry.kind === 'review' ? Colors.working : Colors.needs,
                  undefined,
                  Colors.secondary,
                  Wire.text(entry.row, 'title'),
                  entry.kind === 'review' ? tr('card_action_today_review_detail') : this.todayWaitingDetail(entry.row),
                  this.todayClockTime(Wire.text(entry.row, 'at')),
                  this.owned(),
                  'assistant.today.' + entry.kind + '.' + Wire.text(entry.row, 'id'),
                  this.owned() ? () => { Haptics.tap(); this.openTodoId(entry.row); } : undefined
                )
              },
              (entry: TodayDigestEntry, index: number) => 'today:need:' + entry.kind + ':' + Wire.text(entry.row, 'id') + ':' + String(index)
            )
            if (this.todayNeedEntries().length > TODAY_SECTION_LIMIT) {
              this.note(tr('card_action_more_count').replace('{count}', String(this.todayNeedEntries().length - TODAY_SECTION_LIMIT)))
            }
          }.width('100%').alignItems(HorizontalAlign.Start).id('assistant.today.needs')
        }
        if (this.rows('done').length > 0 || Math.max(Wire.number(this.body, 'failed_total', 0), this.rows('failed').length) > 0) {
          Column({ space: 2 }) {
            this.heading(
              tr('card_action_section_count')
                .replace('{title}', tr('card_action_today_since_last_night'))
                .replace('{count}', String(this.rows('done').length + Math.max(Wire.number(this.body, 'failed_total', 0), this.rows('failed').length))),
              false
            )
            ForEach(
              this.todayPastEntries().slice(0, TODAY_SECTION_LIMIT),
              (entry: TodayDigestEntry) => {
                this.todayDigestRow(
                  Colors.positive,
                  entry.kind === 'done' ? $r('sys.symbol.checkmark_circle_fill') : $r('sys.symbol.exclamationmark_circle_fill'),
                  entry.kind === 'done' ? Colors.positive : Colors.danger,
                  Wire.text(entry.row, 'title'),
                  entry.kind === 'failed' ? this.pastDetail('failed', entry.row) : '',
                  this.todayClockTime(Wire.text(entry.row, 'at')),
                  this.owned(),
                  'assistant.today.' + entry.kind + '.' + Wire.text(entry.row, 'id'),
                  this.owned() ? () => {
                    Haptics.tap();
                    if (entry.kind === 'failed' && Wire.text(entry.row, 'kind') === 'routine') {
                      const machineId = Wire.text(entry.row, 'machine_id');
                      const sessionId = Wire.text(entry.row, 'session_id');
                      if (machineId && sessionId) {
                        const listed = this.model.sessions.find((s: ResourceRow) =>
                          s.machine === machineId && (s.session || s.id) === sessionId
                        );
                        if (listed) {
                          this.onOpen(listed);
                          return;
                        }
                      }
                      const linkedTodoId = Wire.text(entry.row, 'todo_id');
                      if (linkedTodoId || this.feed.directoryTodos.some((t: Record<string, Object>) => Wire.text(t, 'id') === Wire.text(entry.row, 'id'))) {
                        const todoRow = linkedTodoId
                          ? Wire.payload(['id', 'title'], [linkedTodoId, Wire.text(entry.row, 'title')])
                          : entry.row;
                        this.openTodoId(todoRow);
                        return;
                      }
                      this.onLink('persona://open?dest=todos');
                    } else {
                      this.openTodoId(entry.row);
                    }
                  } : undefined
                )
              },
              (entry: TodayDigestEntry, index: number) => 'today:past:' + entry.kind + ':' + Wire.text(entry.row, 'id') + ':' + String(index)
            )
            if ((this.rows('done').length + Math.max(Wire.number(this.body, 'failed_total', 0), this.rows('failed').length)) > Math.min(this.todayPastEntries().length, TODAY_SECTION_LIMIT)) {
              this.note(tr('card_action_more_count').replace('{count}', String((this.rows('done').length + Math.max(Wire.number(this.body, 'failed_total', 0), this.rows('failed').length)) - Math.min(this.todayPastEntries().length, TODAY_SECTION_LIMIT))))
            }
          }.width('100%').alignItems(HorizontalAlign.Start).id('assistant.today.past')
        }
        if (Wire.number(this.body, 'working', 0) > 0 || this.rows('meetings').length > 0) {
          Column({ space: 2 }) {
            this.heading(tr('card_action_today_title'), false)
            if (Wire.number(this.body, 'working', 0) > 0) {
              this.todayDigestRow(
                Colors.working,
                undefined,
                Colors.working,
                tr('card_action_today_tasks_in_progress').replace('{count}', String(Wire.number(this.body, 'working', 0))),
                '',
                '',
                true,
                'assistant.today.working',
                () => { Haptics.tap(); this.onOpenRunningTray(); }
              )
            }
            ForEach(
              this.rows('meetings').slice(0, TODAY_SECTION_LIMIT),
              (meeting: Record<string, Object>, index: number) => {
                Row({ space: 10 }) {
                  SymbolGlyph($r('sys.symbol.clock'))
                    .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
                    .fontColor([Colors.link])
                  Column({ space: 2 }) {
                    Text(Wire.text(meeting, 'title'))
                      .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('secondary'))
                      .maxFontScale(Tokens.typeMaxScale('secondary'))
                      .fontWeight(FontWeight.Medium)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .fontColor(Colors.ink)
                    if (this.todayClockTime(Wire.text(meeting, 'start'))) {
                      this.note(this.todayClockTime(Wire.text(meeting, 'start')))
                    }
                  }.alignItems(HorizontalAlign.Start).layoutWeight(1)
                  Button(tr('card_action_today_prepare'), { type: ButtonType.Capsule })
                    .constraintSize({ minHeight: Tokens.controlTouch })
                    .padding({ left: 12, right: 12 })
                    .backgroundColor(Colors.control)
                    .fontColor(Colors.link)
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .accessibilityText(tr('card_action_today_prepare') + ' ' + Wire.text(meeting, 'title'))
                    .onClick(() => {
                      Haptics.tap();
                      const clock = this.todayClockTime(Wire.text(meeting, 'start'));
                      this.onPreparePrompt(
                        tr('card_action_today_prepare_prompt')
                          .replace('{title}', Wire.text(meeting, 'title'))
                          .replace('{time}', clock)
                      );
                    })
                    .id('assistant.today.prepare.' + String(index))
                }.width('100%').constraintSize({ minHeight: Tokens.controlTouch }).padding({ top: 4, bottom: 4 })
              },
              (meeting: Record<string, Object>, index: number) => 'today:meeting:' + Wire.text(meeting, 'start') + ':' + String(index)
            )
          }.width('100%').alignItems(HorizontalAlign.Start).id('assistant.today.today')
        }
        if (this.rows('at_me').length > 0) {
          Column({ space: 4 }) {
            this.heading(tr('card_action_today_messages'), false)
            Row({ space: 10 }) {
              SymbolGlyph(Symbols.persona)
                .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor([Colors.link])
              Column({ space: 2 }) {
                Text(
                  Wire.number(this.body, 'unread', 0) > 0
                    ? tr('card_action_today_at_me_unread')
                        .replace('{count}', String(this.rows('at_me').length))
                        .replace('{unread}', String(Wire.number(this.body, 'unread', 0)))
                    : tr('card_action_today_at_me').replace('{count}', String(this.rows('at_me').length))
                )
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                if (this.todayAtMePreview()) this.note(this.todayAtMePreview())
              }.alignItems(HorizontalAlign.Start).layoutWeight(1)
              Button(tr('card_action_today_go_through'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.controlTouch })
                .padding({ left: 12, right: 12 })
                .backgroundColor(Colors.control)
                .fontColor(Colors.link)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .accessibilityText(tr('card_action_today_go_through'))
                .onClick(() => {
                  Haptics.tap();
                  this.onPreparePrompt(tr('card_action_today_go_through_prompt'));
                })
                .id('assistant.today.go_through')
            }.width('100%').constraintSize({ minHeight: Tokens.controlTouch }).padding({ top: 4, bottom: 4 })
          }.width('100%').alignItems(HorizontalAlign.Start).id('assistant.today.messages')
        }
      }.width('100%').alignItems(HorizontalAlign.Start)
    }
  }

  build() {
    Column({ space: 8 }) {
      Row({ space: 8 }) {
        SymbolGlyph($r('sys.symbol.sun_max_fill')).fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab)).fontColor([Colors.secondary])
        Text(this.isTodayCard ? tr('card_action_today_title') : (Wire.text(this.body, 'title') || tr('assistant_detail_brief')))
          .fontSize(Tokens.typeSize('sectionHeader', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('sectionHeader'))
          .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .fontWeight(600)
          .fontColor(Colors.secondary)
          .layoutWeight(1)
        if (this.cardTimestampLabel()) {
          Text(this.cardTimestampLabel())
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.tertiary)
        }
      }.width('100%')
      if (this.isTodayCard) {
        this.todayBody()
      } else {
        if (Wire.bool(this.body, 'waiting_unknown')) {
          this.heading(tr('session_brief_waiting_unknown'), false)
          this.note(tr('session_brief_waiting_note'))
        } else { this.section('waiting') }
        Divider().color(Colors.divider)
        this.past()
        Divider().color(Colors.divider)
        this.section('accept')
        if (this.count('later')) { Divider().color(Colors.divider); this.section('later') }
        if (this.count('progress')) { Divider().color(Colors.divider); this.section('progress') }
        if (this.setupRows.length) { Divider().color(Colors.divider); this.setup() }
      }
    }.width('100%').alignItems(HorizontalAlign.Start).padding(PhoneStyle.page).backgroundColor(Colors.surface)
      .border({width: Tokens.divider, color: Colors.divider, radius: Tokens.card}).borderRadius(Tokens.card).id(this.isTodayCard ? 'assistant.today.card' : 'assistant.brief.card')
      .bindSheet($$this.verifyDrawerOpen, this.verifyDrawerSheetBuilder(), {
        height: SheetSize.LARGE,
        showClose: false,
        dragBar: true,
        backgroundColor: Colors.sheetBackground,
        onDisappear: () => {
          this.verifyDrawerOpen = false;
        }
      })
  }
}
