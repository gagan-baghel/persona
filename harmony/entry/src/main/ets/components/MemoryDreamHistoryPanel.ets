import { parseMemoryDreamSource } from '../core/MemoryDreaming';
import { buildEditDiffContent } from '../core/PermissionDiff';
import type { PermissionDiffLine } from '../core/PermissionDiff';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSheetHeader, PersonaStatusPill, PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { MemoryDreamHistory } from '../models/MemoryDreamHistory';
import { parseMemoryDreamKind, parseMemoryDreamPhase, parseMemoryDreamReason, parseMemoryDreamState, parseMemoryDreamUndo } from '../models/MemoryDreamWire';
import type { MemoryDreamChange, MemoryDreamCurrent, MemoryDreamRun, MemoryDreamSource } from '../models/MemoryDreamWire';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

function word(key: string): string { return tr('memory_history_' + key); }

function runName(run: MemoryDreamRun): string {
  const kind = parseMemoryDreamKind(run.kind);
  return word(typeof kind === 'string' ? kind : 'unknown');
}

function reasonWord(raw: string | undefined): string {
  if (!raw) return '';
  const reason = parseMemoryDreamReason(raw);
  return word(typeof reason === 'string' ? 'reason_' + reason : 'reason_unknown');
}

function displayTime(raw: string | undefined): string {
  const date = Date.parse(raw || '');
  return Number.isFinite(date) ? new Date(date).toLocaleString() : '';
}

@ComponentV2
export struct MemoryDreamHistoryPanel {
  @Require @Param model: ClientModel;
  @Param active: boolean = false;
  @Param saving: boolean = false;
  @Param canWrite: boolean = false;
  @Event onMemoryChanged: () => void = () => {};
  @Event onSource: (href: string) => void = (_href: string) => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private history: MemoryDreamHistory = new MemoryDreamHistory();
  @Local private earlierOpen: boolean = false;
  @Local private detailsOpen: boolean = false;
  @Local private selected: string = '';
  @Local private settlingUndo: string = '';
  @Local private beforeLines: PermissionDiffLine[] = [];
  @Local private afterLines: PermissionDiffLine[] = [];

  aboutToAppear(): void { this.sync(); }
  aboutToDisappear(): void { this.history.hide(); this.closeReview(); }
  @Monitor('active') activeChanged(): void { this.sync(); }
  @Monitor('model') modelChanged(): void { this.closeReview(); this.sync(); }
  @Monitor('model.profile') profileChanged(): void { this.closeReview(); this.sync(); }
  @Monitor('model.connected') connectionChanged(): void { this.sync(); }
  @Monitor('saving') preferenceSaved(): void { if (this.active && !this.saving) void this.history.load(); }
  @Monitor('history.data') historyChanged(): void {
    if (this.history.run(this.selected)?.change?.source_deleted === true) this.clearDiff();
    if (!this.active || !this.settlingUndo) return;
    const state = this.history.run(this.settlingUndo)?.change?.undo;
    if (state === 'undone') this.onMemoryChanged();
    if (state === 'undone' || state === 'conflict' || state === 'expired') this.settlingUndo = '';
  }

  private closeReview(): void {
    this.detailsOpen = false;
    this.earlierOpen = false;
    this.settlingUndo = '';
    this.clearDiff();
  }

  private clearDiff(): void {
    this.beforeLines = [];
    this.afterLines = [];
  }

  private sync(): void {
    if (this.active) {
      this.history.show(this.model);
    } else {
      this.history.hide();
      this.closeReview();
    }
  }

  private currentDetail(current: MemoryDreamCurrent): string {
    const next = displayTime(current.next_at);
    return [reasonWord(current.reason), next ? word('next_check').replace('{when}', next) : ''].filter(value => !!value).join(' ');
  }

  private currentLabel(current: MemoryDreamCurrent): string {
    const state = parseMemoryDreamPhase(current.state);
    return word(typeof state === 'string' ? state : 'unknown');
  }

  private runDetail(run: MemoryDreamRun): string {
    const note = run.change?.source_deleted === true ? word('source_deleted') :
      run.change?.summary || reasonWord(run.reason) || (run.state === 'no_change' ? word('no_change_detail') : runName(run));
    return [displayTime(run.finished_at || run.started_at), note].filter(value => !!value).join(' · ');
  }

  private runLabel(run: MemoryDreamRun): string {
    const state = parseMemoryDreamState(run.state);
    return word(typeof state === 'string' ? state : 'unknown');
  }

  private tone(run: MemoryDreamRun): PersonaStatusTone {
    return run.state === 'failed' ? 'danger' : run.state === 'changed' ? 'teal' : 'neutral';
  }

  private earlierRuns(): MemoryDreamRun[] {
    return this.history.data?.history.filter((run: MemoryDreamRun) => run.id !== this.history.data?.last?.id) || [];
  }

  private open(run: MemoryDreamRun): void {
    if (!run.change) return;
    if (run.change.source_deleted === true) {
      this.clearDiff();
    } else {
      const lines = buildEditDiffContent(run.change.before || '', run.change.after || '').lines;
      this.beforeLines = lines.filter((line: PermissionDiffLine) => line.kind === 'context' || line.kind === 'remove');
      this.afterLines = lines.filter((line: PermissionDiffLine) => line.kind === 'context' || line.kind === 'add');
    }
    this.selected = run.id;
    this.history.undoFailed = false;
    this.detailsOpen = true;
  }

  private confirmUndo(): void {
    if (!this.active || !this.canWrite || !this.selected || this.history.undoing) return;
    this.settlingUndo = this.selected;
    void this.history.undo(this.selected);
  }

  private sources(change: MemoryDreamChange): MemoryDreamSource[] {
    return (change.sources || []).filter((source: MemoryDreamSource) => !!parseMemoryDreamSource(source.href));
  }

  private undoNotice(change: MemoryDreamChange): string {
    if (this.history.undoing) return word('undoing');
    const undo = parseMemoryDreamUndo(change.undo);
    return undo === 'available' ? '' : word(typeof undo === 'string' ? 'undo_' + undo : 'unknown');
  }

  @Builder private rowTitle(label: string) {
    Text(label).fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
      .fontWeight(FontWeight.Medium).fontColor(Colors.ink).layoutWeight(1);
  }

  @Builder private detailText(label: string) {
    if (label) {
      Text(label).fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.secondary).width('100%');
    }
  }

  @Builder private runContent(label: string, run: MemoryDreamRun) {
    Column({ space: Tokens.fine }) {
      Row({ space: Tokens.gap }) {
        this.rowTitle(label)
        PersonaStatusPill({ label: this.runLabel(run), tone: this.tone(run) })
      }.width('100%')
      this.detailText(this.runDetail(run))
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder private runRow(label: string, run: MemoryDreamRun) {
    if (run.change) {
      Button({ type: ButtonType.Normal }) {
        this.runContent(label, run)
      }.buttonStyle(ButtonStyleMode.TEXTUAL).constraintSize({ minHeight: Tokens.touch })
        .width('100%').padding(0).onClick(() => this.open(run)).id('assistant.memory.history.review.' + run.id)
    } else {
      this.runContent(label, run)
    }
  }

  @Builder private version(title: string, lines: PermissionDiffLine[]) {
    Column({ space: Tokens.fine }) {
      Row() { this.rowTitle(title) }.width('100%')
      if (lines.length === 0) this.detailText(word('empty'))
      ForEach(lines, (line: PermissionDiffLine) => {
        Text(line.text || ' ').fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink).width('100%')
          .backgroundColor(line.kind === 'remove' ? Colors.diffRemovedBackground :
            line.kind === 'add' ? Colors.diffAddedBackground : Colors.surface);
      }, (_line: PermissionDiffLine, index: number): string => String(index))
    }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.inset)
      .backgroundColor(Colors.surface).borderRadius(Tokens.radiusCard)
  }

  @Builder private changeReview(change: MemoryDreamChange) {
    Column({ space: Tokens.gap }) {
      if (change.source_deleted === true) {
        this.detailText(word('source_deleted'))
      } else {
        this.detailText(change.summary || '')
        this.version(word('before'), this.beforeLines)
        this.version(word('after'), this.afterLines)
      }
      if (this.sources(change).length > 0) {
        Row() { this.rowTitle(word('sources')) }.width('100%')
        ForEach(this.sources(change), (source: MemoryDreamSource, index: number) => {
          Button(source.label || word(source.kind === 'message' ? 'source_message' : 'source_conversation').replace('{index}', String(index + 1)))
            .attributeModifier(ButtonStyles.quiet).enabled(!this.history.undoing)
            .onClick(() => { this.detailsOpen = false; this.onSource(source.href); })
            .id('assistant.memory.history.source.' + String(index));
        }, (source: MemoryDreamSource): string => source.href)
      }
      this.detailText(this.undoNotice(change))
      if (this.history.undoFailed) this.detailText(word('undo_failed'))
      if (this.canWrite && change.undo === 'available') {
        Button(word('undo')).attributeModifier(ButtonStyles.secondary)
          .enabled(!this.history.undoing).onClick(() => this.confirmUndo()).id('assistant.memory.history.undo');
      }
    }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.page)
  }

  @Builder private runSheet(run: MemoryDreamRun | undefined) {
    Column({ space: Tokens.gap }) {
      PersonaSheetHeader({ title: run ? runName(run) : word('history'), closeIdentity: 'assistant.memory.history.close',
        showDivider: true, onClose: () => { this.detailsOpen = false; } })
      if (run && run.change) {
        Scroll() { this.changeReview(run.change) }.layoutWeight(1).width('100%')
      }
    }.width('100%').height('100%').backgroundColor(Colors.grouped)
  }

  build(): void {
    Column({ space: Tokens.gap }) {
      if (this.history.data) {
        Column({ space: Tokens.fine }) {
          Row({ space: Tokens.gap }) {
            this.rowTitle(word('current'))
            PersonaStatusPill({ label: this.currentLabel(this.history.data.current),
              tone: this.history.data.current.state === 'running' ? 'working' : 'neutral' })
          }.width('100%')
          this.detailText(this.currentDetail(this.history.data.current))
        }.width('100%').alignItems(HorizontalAlign.Start).id('assistant.memory.history.current')
        Divider().color(Colors.divider)
        if (this.history.data.last) {
          this.runRow(word('last'), this.history.data.last)
        } else {
          Row() { this.rowTitle(word('last')) }.width('100%')
          this.detailText(word('never'))
        }
        if (this.earlierRuns().length > 0) {
          Button(word(this.earlierOpen ? 'hide_history' : 'history')).attributeModifier(ButtonStyles.quiet)
            .onClick(() => { this.earlierOpen = !this.earlierOpen; }).id('assistant.memory.history.expand')
          if (this.earlierOpen) {
            ForEach(this.earlierRuns(), (run: MemoryDreamRun) => {
              this.runRow(runName(run), run)
            }, (run: MemoryDreamRun): string => run.id)
          }
        }
      }
      if (this.history.loadFailed) {
        this.detailText(word('load_failed'))
        Button(word('retry')).attributeModifier(ButtonStyles.quiet).onClick(() => { void this.history.load(); })
          .id('assistant.memory.history.retry')
      }
    }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
      .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
      .visibility(this.history.data || this.history.loadFailed ? Visibility.Visible : Visibility.None)
      .bindSheet($$this.detailsOpen, this.runSheet(this.history.run(this.selected)), {
        height: SheetSize.LARGE, showClose: false, dragBar: true, backgroundColor: Colors.sheetBackground
      })
  }
}
