import { IconActions } from '../design/IconActions';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { ComposeListItemV2, ContentItemV2 } from '@kit.ArkUI';
import { ClientModel } from '../models/ClientModel';
import { InteractionHistoryEntry, InteractionHistoryModel, ReanswerSession } from '../models/InteractionHistory';
import { InteractionDecisionForm } from './InteractionDecisionForm';
import { ReanswerSheet } from './DelegateViews';
import type { DelegatedAnswer } from '../core/DelegateDecisions';
import { parseDelegatedHistory } from '../core/DelegateDecisions';
import { describeAnsweredBy, describeAnsweredVia } from '../core/SupervisionFleet';
import { Wire } from '../models/Wire';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct InteractionHistoryPage {
  @Require @Param model: ClientModel;
  @Param active: boolean = true;
  @Event onLink: (address: string) => void = (_address: string) => {};
  @Event onScopedLink?: (address: string, manager: string) => void;
  @Local history: InteractionHistoryModel = new InteractionHistoryModel();
  @Local inspectorOpen: boolean = false;
  @Local private reanswerOpen: boolean = false;
  @Local private reanswerTarget: ReanswerSession | undefined = undefined;
  @Local private env: NativeEnvironment = nativeEnvironment;
  private contextIdentity: string = '';

  aboutToAppear(): void { this.syncHistory(); }
  aboutToDisappear(): void { this.history.hide(); this.inspectorOpen = false; this.reanswerOpen = false; this.reanswerTarget = undefined; this.contextIdentity = ''; }

  @Monitor('active') activeChanged(): void { this.syncHistory(); }
  @Monitor('model.profile') profileChanged(): void { this.syncHistory(); }
  @Monitor('model.selected') selectedChanged(): void { this.syncHistory(); }
  @Monitor('model.connected') connectionChanged(): void { this.syncHistory(true); }

  // Presenting both sheets in one frame leaves the empty inspector behind the editor.
  private inspectorDismissed(): void {
    if (this.inspectorOpen || this.reanswerOpen) return;
    const selected = this.history.selectedId;
    this.history.selectedId = '';
    const session = this.reanswerTarget;
    if (!session) return;
    if (this.active && selected === session.answer.interactionId && session.matches(this.model) &&
      this.contextIdentity === this.history.identity(this.model)) {
      this.reanswerOpen = true;
    } else {
      this.reanswerTarget = undefined;
    }
  }

  private syncHistory(force: boolean = false): void {
    if (!this.active) {
      this.history.hide(); this.inspectorOpen = false; this.reanswerOpen = false; this.reanswerTarget = undefined; this.contextIdentity = '';
      return;
    }
    const identity = this.history.identity(this.model);
    if (!identity) {
      this.history.hide(true); this.inspectorOpen = false; this.reanswerOpen = false; this.reanswerTarget = undefined; this.contextIdentity = '';
      return;
    }
    if (identity !== this.contextIdentity) {
      this.contextIdentity = identity; this.inspectorOpen = false; this.reanswerOpen = false; this.reanswerTarget = undefined; this.history.selectedId = '';
    }
    this.history.open(this.model, true, force).catch(() => undefined);
  }

  private delegatedForEntry(entry: InteractionHistoryEntry): DelegatedAnswer | undefined {
    if (entry.status !== 'resolved' || entry.request.kind !== 'question' || entry.answeredBy !== 'assistant') return undefined;
    const rawParsed = Wire.parse(entry.request.raw);
    const ix = Wire.object(rawParsed, 'interaction');
    const inner = Object.keys(ix).length > 0 ? ix : rawParsed;
    const env = Wire.payload(
      ['id', 'status', 'machine_id', 'session_id', 'manager', 'reanswerable', 'interaction', 'resolution'],
      [
        entry.request.id,
        entry.status,
        this.model.selected.machine,
        this.model.selected.session || this.model.selected.id,
        entry.manager || this.model.profile.manager,
        entry.reanswerable,
        inner,
        Wire.payload(['answered_by', 'reason', 'answers'], [entry.answeredBy, entry.reason, entry.answers])
      ]
    );
    return parseDelegatedHistory([env], this.model.profile.id, entry.manager || this.model.profile.manager)[0];
  }

  private async submitReanswer(session: ReanswerSession, changed: Record<string, string>): Promise<void> {
    const current = (): boolean => this.active && this.reanswerOpen && this.reanswerTarget === session &&
      session.matches(this.model);
    if (!await session.submit(changed, current) || !current()) return;
    this.reanswerOpen = false;
    try {
      this.getUIContext().getPromptAction().showToast({ message: tr('delegate_sent_toast') });
    } catch (_) {}
    void this.history.refresh();
  }

  private provenanceText(entry: InteractionHistoryEntry): string {
    const parts: string[] = [];
    const bySpec = describeAnsweredBy(entry.answeredBy);
    if (bySpec) {
      const label = tr(bySpec.key);
      parts.push(bySpec.param ? label.replace('{who}', bySpec.param) : label);
    }
    const viaSpec = describeAnsweredVia(entry.answeredVia);
    if (viaSpec) {
      const base = tr(viaSpec.key);
      if (viaSpec.channelKey) parts.push(base.replace('{channel}', tr(viaSpec.channelKey)));
      else if (viaSpec.param !== undefined) parts.push(base.replace('{device}', viaSpec.param).replace('{extension}', viaSpec.param).replace('{channel}', viaSpec.param));
      else parts.push(base);
    }
    return parts.join(' · ');
  }

  private statusLabel(entry: InteractionHistoryEntry): string {
    let base = '';
    if (entry.status === 'pending') base = tr('pending');
    else if (entry.status === 'resolved') base = tr('completed');
    else if (entry.status === 'expired' || entry.status === 'cancelled' || entry.status === 'dismissed') base = tr('canceled');
    else base = entry.status || tr('result_unknown');
    const provenance = this.provenanceText(entry);
    return provenance ? base + ' · ' + provenance : base;
  }

  private summary(entry: InteractionHistoryEntry): string {
    const result = entry.outcome, lines: string[] = [];
    if (entry.request.kind === 'question') {
      const answers = Wire.object(result, 'answers');
      const source = Object.keys(answers).length > 0 ? answers : result;
      Object.keys(source).forEach((key: string) => {
        if (['answered_by', 'reason', 'answers'].includes(key)) return;
        const answer = Wire.text(source, key);
        if (answer) lines.push(key + ': ' + answer);
      });
      if (entry.reason) lines.push(entry.reason);
    } else if (entry.request.kind === 'plan') {
      if (result['approve'] === true) lines.push(tr('approve'));
      else if (result['approve'] === false) lines.push(tr('deny'));
      if (Wire.text(result, 'feedback')) lines.push(Wire.text(result, 'feedback'));
    } else if (entry.request.kind === 'permission') {
      if (result['allow'] === true) lines.push(tr('allow'));
      else if (result['allow'] === false) lines.push(tr('deny'));
    } else if (entry.request.kind === 'screen') {
      if (Wire.text(result, 'option_label')) lines.push(Wire.text(result, 'option_label'));
      if (Wire.strings(result, 'options_labels').length) lines.push(Wire.strings(result, 'options_labels').join(', '));
      if (Wire.text(result, 'text')) lines.push(Wire.text(result, 'text'));
    } else if (entry.request.kind === 'elicitation') {
      const action = Wire.text(result, 'action');
      if (action === 'accept') lines.push(tr('approve'));
      else if (action === 'decline') lines.push(tr('deny'));
      else if (action === 'cancel') lines.push(tr('canceled'));
    }
    return lines.length ? lines.join(' · ') : entry.request.prompt;
  }

  private openEntry(entry: InteractionHistoryEntry): void {
    if (!this.active || !entry.request.id || !this.history.rows.includes(entry)) return;
    this.history.selectedId = entry.request.id; this.inspectorOpen = true;
  }

  @Builder historyRow(entry: InteractionHistoryEntry) {
    ListItem() {
      ComposeListItemV2({ contentItemV2: new ContentItemV2({ primaryText: this.statusLabel(entry), secondaryText: this.summary(entry) }) })
    }.onClick(() => this.openEntry(entry)).id('interaction.history.' + entry.request.id)
  }

  @Builder reanswerEditor(session: ReanswerSession) {
    ReanswerSheet({
      answer: session.answer,
      reanswered: this.model.reansweredFor(session.answer.id),
      busy: session.busy,
      errorKey: session.error,
      onSubmit: (changed: Record<string, string>) => { void this.submitReanswer(session, changed); },
      onCancel: () => { if (this.reanswerTarget === session) this.reanswerOpen = false; }
    })
  }

  @Builder reanswerSheetContent() {
    if (this.reanswerTarget) this.reanswerEditor(this.reanswerTarget)
  }

  private entryKey(entry: InteractionHistoryEntry): string {
    const answerPairs = Object.keys(entry.answers).sort().map((k: string): string => k + '=' + entry.answers[k]).join('&');
    const viaKey = entry.answeredVia
      ? [entry.answeredVia.kind, entry.answeredVia.device || '', entry.answeredVia.extension || '', entry.answeredVia.channel || ''].join(':')
      : '';
    return [
      entry.request.id,
      entry.status,
      entry.answeredBy,
      viaKey,
      entry.reason,
      String(entry.reanswerable),
      answerPairs,
      entry.request.raw
    ].join('|');
  }

  @Builder inspector() {
    if (this.history.selectedId) {
      ForEach(this.history.rows.filter((entry: InteractionHistoryEntry) => entry.request.id === this.history.selectedId),
        (entry: InteractionHistoryEntry) => {
          Column({ space: Tokens.gap }) {
            InteractionDecisionForm({ model: this.model, request: entry.request, readOnly: true,
              onLink: (address: string) => this.onLink(address),
              onScopedLink: (address: string, manager: string) => {
                const raw = Wire.parse(entry.request.raw);
                const fallbackManager = Wire.text(Wire.object(raw, 'interaction'), 'manager') || Wire.text(raw, 'manager') || this.model.profile.manager;
                if (this.onScopedLink) this.onScopedLink(address, manager || fallbackManager);
                else this.onLink(address);
              } })
            if (this.delegatedForEntry(entry)?.reanswerable && this.model.canChangeDelegatedAnswer(this.delegatedForEntry(entry)!)) {
              Button(tr('delegate_change_answer'), { type: ButtonType.Capsule })
                .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: 16, right: 16 })
                .backgroundColor(Colors.action)
                .fontColor(Colors.onAction)
                .onClick(() => {
                  const delegated = this.delegatedForEntry(entry);
                  if (!delegated) return;
                  this.reanswerTarget = new ReanswerSession(this.model, delegated);
                  this.inspectorOpen = false;
                })
                .id('interaction.history.reanswer.' + entry.request.id)
            }
          }.width('100%').padding({ bottom: Tokens.page })
        }, (entry: InteractionHistoryEntry) => this.entryKey(entry))
    }
  }

  build() {
    Column() {
      Column() {
        if (this.history.error) {
          Row({ space: Tokens.gap }) {
            Text(tr(this.history.error))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor($r('app.color.persona_danger')).layoutWeight(1)
            Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('retry')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('retry', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('retry')).bindTips(tr('retry')).onClick(() => this.history.refresh())
          }.padding(Tokens.inset).width('100%')
        }
        List() {
          if (this.history.loading && !this.history.rows.length) ListItem() {
            LoadingProgress().height(Tokens.touch).width(Tokens.touch).padding(Tokens.page)
          }
          ForEach(this.history.rows, (entry: InteractionHistoryEntry) => this.historyRow(entry),
            (entry: InteractionHistoryEntry) => this.entryKey(entry))
          if (!this.history.rows.length && !this.history.loading && !this.history.error) ListItem() {
            Text(tr('empty'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor($r('sys.color.font_secondary')).padding(Tokens.page).width('100%')
          }.id('interaction.history.empty')
        }.width('100%').height('100%').padding({ bottom: Tokens.listTail })
      }.width('100%').layoutWeight(1)
        .bindSheet($$this.inspectorOpen, this.inspector(), {
          title: { title: tr('interaction_history') }, height: SheetSize.LARGE, showClose: true,
          onDisappear: () => this.inspectorDismissed()
        })

      Column().width(0).height(0)
        .bindSheet($$this.reanswerOpen, this.reanswerSheetContent(), {
          title: { title: tr('delegate_change_answer') },
          height: SheetSize.LARGE,
          showClose: true,
          onDisappear: () => {
            if (!this.reanswerOpen) this.reanswerTarget = undefined;
          }
        })
    }.width('100%').height('100%')
  }
}
