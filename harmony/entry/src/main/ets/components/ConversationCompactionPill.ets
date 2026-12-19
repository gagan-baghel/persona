import { ClientModel } from '../models/ClientModel';
import { Wire } from '../models/Wire';
import {
  COMPACTION_DONE_SHOWN_MS,
  CompactionRunState,
  compactionSignature,
  ComposerCompactionNotice,
  parseCompactionRun,
  resolveComposerCompactionNotice
} from '../core/ComposerCompaction';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct ConversationCompactionPill {
  @Param @Require model: ClientModel;
  @Param active: boolean = true;
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private notice: ComposerCompactionNotice | null = null;
  private mounted: boolean = false;
  private scopeKey: string = '';
  private signatureCache: string = '';
  private seenState: CompactionRunState | undefined = undefined;
  private dismissedFailed: Map<string, string> = new Map();
  private fadedDoneKeys: Set<string> = new Set();
  private doneTimer: number = -1;

  aboutToAppear(): void {
    this.mounted = true;
    this.syncTracker();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.clearDoneTimer();
  }

  private clearDoneTimer(): void {
    if (this.doneTimer !== -1) {
      clearTimeout(this.doneTimer);
      this.doneTimer = -1;
    }
  }

  private setNoticeAnimated(next: ComposerCompactionNotice | null): void {
    const prevKey = this.notice ? this.notice.kind + '|' + this.notice.key + '|' + this.notice.error : '';
    const nextKey = next ? next.kind + '|' + next.key + '|' + next.error : '';
    if (prevKey === nextKey) return;
    const apply = (): void => {
      this.notice = next;
    };
    if (this.mounted) {
      try {
        Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), apply);
        return;
      } catch (_) {}
    }
    apply();
  }

  private scheduleDoneFade(scopeKey: string, doneKey: string): void {
    this.clearDoneTimer();
    this.doneTimer = setTimeout(() => {
      this.doneTimer = -1;
      this.fadedDoneKeys.add(scopeKey + '|' + doneKey);
      if (this.scopeKey === scopeKey && this.notice?.kind === 'done' && this.notice.key === doneKey) {
        this.setNoticeAnimated(null);
      }
    }, COMPACTION_DONE_SHOWN_MS);
  }

  private dismissFailedNotice(failedKey: string): void {
    if (!this.scopeKey || this.notice === null || this.notice.key !== failedKey) return;
    this.dismissedFailed.set(this.scopeKey, failedKey);
    this.setNoticeAnimated(null);
  }

  @Monitor('active', 'model.selected', 'model.conversations', 'model.sessions', 'model.messages', 'model.connected')
  private syncTracker(): void {
    const scopeKey = this.model.scope() + '|' + this.model.target();
    if (this.scopeKey !== scopeKey) {
      this.scopeKey = scopeKey;
      this.signatureCache = '';
      this.seenState = undefined;
      this.clearDoneTimer();
    }
    const selected = this.model.selected;
    const row = selected.kind === 'conversation'
      ? (this.model.revisionConversationRow(selected) ?? selected)
      : this.model.revisionSessionRow(selected);
    const data = row ? row.data() : undefined;
    const eligible = selected.kind === 'conversation' ||
      (!!data && (Wire.bool(data, 'assistant') || Object.keys(Wire.object(data, 'compaction')).length > 0 || Object.keys(Wire.object(data, 'compaction_run')).length > 0));
    if (!eligible || !this.active) {
      this.clearDoneTimer();
      this.setNoticeAnimated(null);
      return;
    }
    const run = parseCompactionRun(data);
    const inFlight = typeof this.model.hasCompactionInFlight === 'function' ? this.model.hasCompactionInFlight() : false;
    const sig = compactionSignature(run, inFlight);
    if (sig === this.signatureCache && this.notice !== null) {
      return;
    }
    let next = resolveComposerCompactionNotice({
      run,
      previousState: this.seenState,
      nowMs: Date.now(),
      dismissedFailedKey: this.dismissedFailed.get(scopeKey),
      inFlight,
      unknownErrorLabel: tr('compaction_unknown_error')
    });
    if (next?.kind === 'done' && this.fadedDoneKeys.has(scopeKey + '|' + next.key)) {
      next = null;
    }
    this.signatureCache = sig;
    this.seenState = inFlight ? 'running' : run?.state;
    if (next?.kind === 'done') {
      if (this.notice?.kind !== 'done' || this.notice.key !== next.key) {
        this.scheduleDoneFade(scopeKey, next.key);
      }
    } else {
      this.clearDoneTimer();
    }
    this.setNoticeAnimated(next);
  }

  @Builder private failedNotice(failedError: string, failedKey: string) {
    Row({ space: Tokens.spaceS }) {
      SymbolGlyph($r('sys.symbol.exclamationmark_circle_fill'))
        .fontSize('14vp')
        .fontColor([Colors.danger])
        .accessibilityLevel('no')
      Text(tr('composer_compaction_failed').replace('{error}', () => failedError))
        .layoutWeight(1)
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.ink)
        .maxLines(3)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
      Button({ type: ButtonType.Circle, buttonStyle: ButtonStyleMode.TEXTUAL }) {
        SymbolGlyph($r('sys.symbol.xmark'))
          .fontSize('12vp')
          .fontColor([Colors.secondary])
          .accessibilityLevel('no')
      }
      .width(24)
      .height(24)
      .padding(0)
      .backgroundColor(Color.Transparent)
      .responseRegion(ButtonStyles.touchRegion(24))
      .accessibilityText(tr('close'))
      .onClick(() => this.dismissFailedNotice(failedKey))
      .id('chat.compaction.close')
    }
    .width('100%')
    .constraintSize({ maxWidth: 360 })
    .alignItems(VerticalAlign.Center)
    .padding({ left: Tokens.spaceM, right: Tokens.spaceS, top: Tokens.spaceS, bottom: Tokens.spaceS })
    .backgroundColor(Colors.dangerWash)
    .borderRadius(Tokens.radiusCard)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.dangerWash, radius: Tokens.radiusCard })
  }

  build() {
    if (this.notice !== null) {
      Row() {
        if (this.notice.kind === 'running') {
          Row({ space: Tokens.spaceXs }) {
            LoadingProgress().width(14).height(14).color(Colors.secondary)
            Text(tr('composer_compaction_running'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.secondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .alignItems(VerticalAlign.Center)
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: 6, bottom: 6 })
          .backgroundColor(Colors.chip)
          .borderRadius(Tokens.radiusCapsule)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: Tokens.radiusCapsule })
        } else if (this.notice.kind === 'done') {
          Row({ space: Tokens.spaceXs }) {
            SymbolGlyph($r('sys.symbol.checkmark_circle_fill'))
              .fontSize('14vp')
              .fontColor([Colors.positive])
              .accessibilityLevel('no')
            Text(tr('composer_compaction_done'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .alignItems(VerticalAlign.Center)
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: 6, bottom: 6 })
          .backgroundColor(Colors.positiveWash)
          .borderRadius(Tokens.radiusCapsule)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.positiveWash, radius: Tokens.radiusCapsule })
        } else {
          this.failedNotice(this.notice.error, this.notice.key)
        }
      }
      .width('100%')
      .justifyContent(FlexAlign.Center)
      .padding({ left: Tokens.inset, right: Tokens.inset })
      .transition(Motion.slideFade(this.env.reduceMotion, 6))
      .animation(Motion.state(this.env.reduceMotion))
      .accessibilityGroup(this.notice.kind !== 'failed')
      .id('chat.compaction')
    }
  }
}
