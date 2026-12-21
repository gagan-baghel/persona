import { QuestionOptionPreview } from './QuestionOptionPreview';
import { accessibility } from '@kit.AccessibilityKit';
import { ColorMetrics, FrameCallback, LengthMetrics } from '@kit.ArkUI';
import type { AnimatorResult } from '@kit.ArkUI';
import type { NarrationInspectionStep, ToolInspectionStep } from '../core/Domain';
import { shouldAnimateLoop } from '../core/MotionTokens';
import type {
  ApprovalStepperAnswers,
  ApprovalStepperChoice,
  ApprovalStepperQuestion,
  OdometerStepFormat,
  PixelLoaderPattern
} from '../core/VisualCraft';
import {
  APPROVAL_AUTO_ADVANCE_DELAY_MS,
  canSubmitAllApprovalSteps,
  computePixelGridOpacities,
  DELIBERATE_TAP_DRAG_THRESHOLD_VP,
  formatLiveElapsedTenths,
  formatOdometerStep,
  hasApprovalStepAnswer,
  isDeliberateTap,
  setApprovalCustomText,
  shouldAutoAdvanceApprovalStep,
  toggleApprovalChoice
} from '../core/VisualCraft';
import {
  accessibleToolState,
  recordedAction,
  workStatusFailed,
  workTarget,
  workToolStatus
} from '../core/WorkPresentation';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { PhoneOutlineIcon } from '../design/PhoneOutlineIcon';
import { CraftDualShadowUnderlay, CraftSpecularTopRim, PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ToolGlyph } from '../design/ToolGlyph';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { AssistantPickTag } from './DelegateViews';
import { WorkingArcSpinner } from './StatusMotionMarks';

class BeautifulShimmerFrame extends FrameCallback {
  private callback: () => void;
  constructor(callback: () => void) { super(); this.callback = callback; }
  onFrame(_time: number): void { this.callback(); }
}

interface ResolvedRgb {
  readonly r: number;
  readonly g: number;
  readonly b: number;
}

function resolveRgb(color: ResourceColor, dark: boolean): ResolvedRgb {
  try {
    const metrics = ColorMetrics.resourceColor(color);
    return {
      r: Math.max(0, Math.min(255, Math.round(metrics.red))),
      g: Math.max(0, Math.min(255, Math.round(metrics.green))),
      b: Math.max(0, Math.min(255, Math.round(metrics.blue)))
    };
  } catch (_) {
    return dark ? { r: 242, g: 242, b: 247 } : { r: 28, g: 28, b: 30 };
  }
}

/**
 * 3x3 Canvas pixel-grid loader matching iOS `PixelLoader` (LoadingState.swift):
 * 'drive' and 'dots' run a rightward chevron wavefront; 'orbit' laps around the perimeter.
 * Pauses off-screen, in background, and freezes dim under Reduce Motion.
 */
@ComponentV2
export struct PixelLoader {
  @Param pattern: PixelLoaderPattern = 'drive';
  @Param tint: ResourceColor = Colors.ink;
  @Param cellSize: number = 4;
  @Param cellGap: number = 1.5;
  @Param active: boolean = true;
  @Param identity: string = 'bui.pixel_loader';
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private visible: boolean = false;
  @Local private reduced: boolean = false;
  @Local private mounted: boolean = false;
  private canvasReady: boolean = false;
  private startMs: number = Date.now();
  private animator: AnimatorResult | undefined = undefined;
  private settings: RenderingContextSettings = new RenderingContextSettings(true);
  private ctx: CanvasRenderingContext2D = new CanvasRenderingContext2D(this.settings);
  private cachedTint: ResourceColor | undefined = undefined;
  private cachedDark: boolean = false;
  private cachedRgb: ResolvedRgb | undefined = undefined;
  private readonly reducedChanged = (value: boolean): void => { this.reduced = value; };

  @Computed get safeCell(): number {
    return Number.isFinite(this.cellSize) && this.cellSize > 0 ? this.cellSize : 4;
  }

  @Computed get safeGap(): number {
    return Number.isFinite(this.cellGap) && this.cellGap >= 0 ? this.cellGap : 0;
  }

  @Computed get sideVp(): number {
    return this.safeCell * 3 + this.safeGap * 2;
  }

  @Computed get animates(): boolean {
    return this.mounted && this.active && shouldAnimateLoop(this.visible, this.env.foreground, this.reduced);
  }

  aboutToAppear(): void {
    this.mounted = true;
    this.reduced = this.env.reduceMotion;
    try { accessibility.onAnimationReduceStateChange(this.reducedChanged); } catch (_) {}
    this.startMs = Date.now();
    this.syncAnimator();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    try { accessibility.offAnimationReduceStateChange(this.reducedChanged); } catch (_) {}
    this.stopAnimator();
  }

  @Monitor('mounted', 'animates', 'pattern', 'env.dark', 'reduced', 'tint')
  syncAnimator(): void {
    if (!this.mounted || !this.animates) {
      this.stopAnimator();
      this.drawFrame();
      return;
    }
    if (this.animator) return;
    try {
      const animator = this.getUIContext().createAnimator({
        duration: 1000,
        easing: 'linear',
        delay: 0,
        fill: 'none',
        direction: 'normal',
        iterations: -1,
        begin: 0,
        end: 1
      });
      animator.setExpectedFrameRateRange({ min: 15, max: 60, expected: 30 });
      animator.onFrame = (): void => {
        if (this.animator === animator) this.drawFrame();
      };
      this.animator = animator;
      animator.play();
    } catch (_) {
      this.drawFrame();
    }
  }

  private stopAnimator(): void {
    const existing = this.animator;
    this.animator = undefined;
    try { existing?.cancel(); } catch (_) {}
  }

  private resolvedInk(): ResolvedRgb {
    if (!this.cachedRgb || this.cachedTint !== this.tint || this.cachedDark !== this.env.dark) {
      this.cachedTint = this.tint;
      this.cachedDark = this.env.dark;
      this.cachedRgb = resolveRgb(this.tint, this.env.dark);
    }
    return this.cachedRgb;
  }

  private drawFrame(): void {
    const cell = this.safeCell;
    const gap = this.safeGap;
    const side = this.sideVp;
    if (!this.canvasReady || !Number.isFinite(side) || side <= 0 || !Number.isFinite(cell) || cell <= 0) return;
    const elapsedSec = (Date.now() - this.startMs) / 1000;
    const opacities = computePixelGridOpacities(this.pattern, elapsedSec, this.reduced || !this.active);
    const rgb = this.resolvedInk();
    const round = this.pattern === 'dots';

    this.ctx.clearRect(0, 0, side + 2, side + 2);
    for (let index = 0; index < 9; index++) {
      const col = index % 3;
      const row = Math.floor(index / 3);
      const x = col * (cell + gap);
      const y = row * (cell + gap);
      const alpha = opacities[index];
      this.ctx.fillStyle = 'rgba(' + String(rgb.r) + ',' + String(rgb.g) + ',' + String(rgb.b) + ',' + alpha.toFixed(3) + ')';
      if (round) {
        this.ctx.beginPath();
        this.ctx.arc(x + cell / 2, y + cell / 2, cell / 2, 0, Math.PI * 2);
        this.ctx.fill();
      } else {
        this.ctx.fillRect(x, y, cell, cell);
      }
    }
  }

  build() {
    Canvas(this.ctx)
      .width(this.sideVp)
      .height(this.sideVp)
      .onReady(() => {
        this.canvasReady = true;
        this.drawFrame();
        this.syncAnimator();
      })
      .onVisibleAreaChange([0], (shown: boolean, ratio: number) => {
        const next = shown && ratio > 0;
        if (next !== this.visible) this.visible = next;
      })
      .hitTestBehavior(HitTestMode.None)
      .accessibilityLevel('no')
      .id(this.identity)
  }
}

/**
 * Live 0.1s tabular elapsed timer matching iOS `LoadingState` (`0.0s`, `12.3s`, `2m 5.0s`).
 */
@ComponentV2
export struct BeautifulElapsedTimer {
  @Param startedAt: number = 0;
  @Param active: boolean = true;
  @Param identity: string = 'bui.elapsed_timer';
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private visible: boolean = false;
  @Local private nowMs: number = Date.now();
  @Local private originMs: number = Date.now();
  private timer: number = -1;

  aboutToAppear(): void {
    this.originMs = this.startedAt > 0 ? this.startedAt : Date.now();
    this.nowMs = Date.now();
    this.syncTimer();
  }

  aboutToDisappear(): void {
    this.stopTimer();
  }

  @Monitor('startedAt')
  originChanged(): void {
    if (this.startedAt > 0) this.originMs = this.startedAt;
    this.nowMs = Date.now();
  }

  @Monitor('active', 'visible', 'env.foreground')
  syncTimer(): void {
    const runs = this.active && this.visible && this.env.foreground;
    if (!runs) {
      this.stopTimer();
      return;
    }
    if (this.timer !== -1) return;
    this.nowMs = Date.now();
    this.timer = setInterval(() => {
      this.nowMs = Date.now();
    }, 100);
  }

  private stopTimer(): void {
    if (this.timer !== -1) {
      clearInterval(this.timer);
      this.timer = -1;
    }
  }

  @Computed get formatted(): string {
    return formatLiveElapsedTenths(Math.max(0, this.nowMs - this.originMs));
  }

  build() {
    Text(this.formatted)
      .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('label'))
      .maxFontScale(Tokens.typeMaxScale('label'))
      .fontFamily('monospace')
      .fontFeature(Tokens.tabularNumerals)
      .fontColor(Colors.secondary)
      .maxLines(1)
      .accessibilityText(tr('craft_bui_elapsed_a11y').replace('{time}', this.formatted))
      .onVisibleAreaChange([0], (shown: boolean, ratio: number) => {
        const next = shown && ratio > 0;
        if (next !== this.visible) this.visible = next;
      })
      .id(this.identity)
  }
}

/**
 * Trailing PixelLoader (omitted when workHeader already draws an animated arc) + live 0.1s tabular timer
 * paired with BeautifulSendStatus.
 */
@ComponentV2
export struct BeautifulSendStatusAccessory {
  @Param workHeader: boolean = false;
  @Param showLoader: boolean = true;
  @Param startedAt: number = 0;
  @Param active: boolean = true;

  build() {
    Row({ space: Tokens.spaceS }) {
      if (this.showLoader && !this.workHeader) {
        PixelLoader({
          pattern: 'drive',
          tint: Colors.ink,
          active: this.active,
          identity: 'bui.send.pixel_loader'
        })
      }
      BeautifulElapsedTimer({
        startedAt: this.startedAt,
        active: this.active,
        identity: 'bui.send.elapsed'
      })
    }
    .alignItems(VerticalAlign.Center)
    .padding({ right: Tokens.page })
    .id('bui.send.accessory')
  }
}

/**
 * Collapsible vertical reasoning/thinking rail matching iOS `ThinkingState`:
 * sparkle header with shimmer while working, animated rotating chevron, vertical 1vp guide rail,
 * staggered entry rows with spinning arc on active step and muted checks on completed steps.
 */
@ComponentV2
export struct BeautifulThinkingRail {
  @Require @Param steps: readonly NarrationInspectionStep[];
  @Param working: boolean = false;
  @Param expanded: boolean = false;
  @Param identity: string = 'bui.thinking_rail';
  @Event onToggle: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private reduced: boolean = false;
  @Local private visible: boolean = false;
  @Local private mounted: boolean = false;
  @Local private sweeping: boolean = false;
  @Local private headerWidth: number = 0;
  @Local private headerHeight: number = 0;
  @Local private headerPressed: boolean = false;
  private shimmerGen: number = 0;
  private readonly reducedChanged = (value: boolean): void => { this.reduced = value; };

  aboutToAppear(): void {
    this.mounted = true;
    this.reduced = this.env.reduceMotion;
    try { accessibility.onAnimationReduceStateChange(this.reducedChanged); } catch (_) {}
    this.syncShimmer();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.shimmerGen++;
    this.sweeping = false;
    try { accessibility.offAnimationReduceStateChange(this.reducedChanged); } catch (_) {}
  }

  @Computed get shimmerRuns(): boolean {
    return this.mounted && this.working && shouldAnimateLoop(this.visible, this.env.foreground, this.reduced) && this.headerWidth > 0;
  }

  @Monitor('mounted', 'shimmerRuns', 'headerWidth')
  syncShimmer(): void {
    const gen = ++this.shimmerGen;
    this.sweeping = false;
    if (!this.mounted || !this.shimmerRuns) return;
    try {
      this.getUIContext().postFrameCallback(new BeautifulShimmerFrame(() => {
        if (gen === this.shimmerGen && this.mounted && this.shimmerRuns) this.sweeping = true;
      }));
    } catch (_) {}
  }

  @Computed get headerLabel(): string {
    if (this.working) return tr('craft_bui_thinking_working');
    if (this.steps.length > 1) {
      return tr('craft_bui_thinking_done') + ' · ' + tr('craft_bui_thinking_steps_count').replace('{count}', String(this.steps.length));
    }
    return tr('craft_bui_thinking_done');
  }

  @Builder shimmerBand() {
    if (this.shimmerRuns && this.headerHeight > 0) {
      Stack({ alignContent: Alignment.TopStart }) {
        Row()
          .width(this.headerWidth * 2)
          .height(this.headerHeight)
          .linearGradient({
            angle: 90,
            colors: [
              [Color.Transparent, 0.35],
              [$r('sys.color.font_primary'), 0.5],
              [Color.Transparent, 0.65]
            ]
          })
          .translate({ x: (this.sweeping ? 0.5 : -1.5) * this.headerWidth })
          .animation(this.sweeping ? { duration: 1400, curve: Curve.Linear, iterations: -1, playMode: PlayMode.Normal } : undefined)
        Text(this.headerLabel)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .width(this.headerWidth)
          .height(this.headerHeight)
          .fontColor(Color.White)
          .blendMode(BlendMode.DST_IN, BlendApplyType.OFFSCREEN)
      }
      .width(this.headerWidth)
      .height(this.headerHeight)
      .clip(true)
      .blendMode(BlendMode.SRC_OVER, BlendApplyType.OFFSCREEN)
      .hitTestBehavior(HitTestMode.None)
      .accessibilityLevel('no-hide-descendants')
    }
  }

  @Builder thinkingLine(step: NarrationInspectionStep, index: number) {
    Row({ space: Tokens.spaceS }) {
      if (this.working && index === this.steps.length - 1) {
        WorkingArcSpinner({ diameter: 13, tint: Colors.ai, surface: Color.Transparent, showCoreDot: false })
      } else {
        SymbolGlyph(Symbols.check)
          .fontSize('12vp')
          .fontColor([Colors.tertiary])
          .width(14)
          .accessibilityLevel('no')
      }
      Text((step.item.text || '').trim())
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.secondary)
        .layoutWeight(1)
    }
    .width('100%')
    .alignItems(VerticalAlign.Top)
    .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
    .transition(Motion.slideFade(this.reduced, 6))
    .id(this.identity + '.step.' + step.id)
  }

  build() {
    if (this.steps.length > 0) {
      Column({ space: Tokens.spaceXs }) {
        Button({ type: ButtonType.Normal }) {
          Row({ space: Tokens.spaceS }) {
            PhoneOutlineIcon({
              name: 'beautifulSparkle',
              iconScale: 14 / 24,
              color: this.working ? Colors.ai : Colors.secondary
            })
            Text(this.headerLabel)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.secondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .onAreaChange((_old: Area, area: Area) => {
                const w = Number(area.width);
                const h = Number(area.height);
                if (w > 0 && Math.abs(w - this.headerWidth) > 0.5) this.headerWidth = w;
                if (h > 0 && Math.abs(h - this.headerHeight) > 0.5) this.headerHeight = h;
              })
              .overlay(this.shimmerBand(), { align: Alignment.TopStart })
            SymbolGlyph(Symbols.down)
              .fontSize('12vp')
              .fontColor([Colors.tertiary])
              .rotate({ angle: this.expanded ? 180 : 0 })
              .animation(Motion.state(this.reduced))
              .accessibilityLevel('no')
          }
          .alignItems(VerticalAlign.Center)
          .padding({ left: Tokens.spaceSm, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .constraintSize({ minHeight: Tokens.controlBar })
        }
        .padding(0)
        .backgroundColor(this.headerPressed ? Colors.pressOverlay : Color.Transparent)
        .borderRadius(Tokens.radiusControl)
        .scale(ButtonStyles.springScale(this.headerPressed))
        .animation(Motion.release(this.reduced))
        .onTouch((event: TouchEvent) => {
          ButtonStyles.handlePressTouch(event, (pressed: boolean) => { this.headerPressed = pressed; });
        })
        .accessibilityText(this.headerLabel)
        .accessibilityStateDescription(tr(this.expanded ? 'work_expanded' : 'work_collapsed'))
        .onClick(() => {
          Haptics.tap();
          this.onToggle();
        })
        .id(this.identity + '.header')

        if (this.expanded) {
          Column({ space: Tokens.spaceXs }) {
            ForEach(
              this.steps.slice(),
              (step: NarrationInspectionStep, index: number) => {
                this.thinkingLine(step, index)
              },
              (step: NarrationInspectionStep, index: number) =>
                step.id + ':' + String(index) + ':' + (step.item.text || '') + ':' + String(this.working)
            )
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
          .padding({ left: 14, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .margin({ left: 10 })
          .border({ width: { left: 1 }, color: Colors.beautifulCardRing })
          .transition(Motion.slideFade(this.reduced, -6))
          .id(this.identity + '.trace')
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .onVisibleAreaChange([0], (shown: boolean, ratio: number) => {
        const next = shown && ratio > 0;
        if (next !== this.visible) this.visible = next;
      })
      .id(this.identity)
    }
  }
}

/**
 * Grouped horizontal wrapping tool-call pill runs matching iOS `ToolChipGroup`:
 * status dot (running amber / ok green / error red), verb + monospaced target,
 * overflow `+N` badge when more than 12 tools exist, and tap-to-inspect opening ToolDetailSheet.
 */
@ComponentV2
export struct BeautifulToolChipGroup {
  @Require @Param tools: readonly ToolInspectionStep[];
  @Param live: boolean = false;
  @Param awaitingStepIds: readonly string[] = [];
  @Param expanded: boolean = false;
  @Param identity: string = 'bui.tool_chip_group';
  @Event onInspect: (step: ToolInspectionStep) => void = (_step: ToolInspectionStep) => {};
  @Event onToggleExpand: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private pressedChipId: string = '';

  private stepStatus(step: ToolInspectionStep): string {
    return workToolStatus(step, this.live, this.awaitingStepIds.includes(step.id));
  }

  @Computed get anyRunning(): boolean {
    return this.tools.some((step: ToolInspectionStep) => this.stepStatus(step) === 'working');
  }

  @Computed get overflowCount(): number {
    return Math.max(0, this.tools.length - 12);
  }

  private dotColor(step: ToolInspectionStep): ResourceColor {
    const status = this.stepStatus(step);
    if (status === 'working' || status === 'work_awaiting_approval') return Colors.working;
    if (workStatusFailed(status) || status === 'work_denied') return Colors.danger;
    if (status === 'work_no_result') return Colors.secondary;
    return Colors.positive;
  }

  private chipFailed(step: ToolInspectionStep): boolean {
    const status = this.stepStatus(step);
    return workStatusFailed(status) || status === 'work_denied';
  }

  private chipAwaiting(step: ToolInspectionStep): boolean {
    return this.stepStatus(step) === 'work_awaiting_approval';
  }

  @Builder toolPill(step: ToolInspectionStep) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: 5 }) {
        if (this.chipAwaiting(step)) {
          ToolGlyph({ name: 'wait', glyphSize: 12, ink: Colors.working })
        } else {
          Circle()
            .width(6)
            .height(6)
            .fill(this.dotColor(step))
            .flexShrink(0)
        }
        Text(recordedAction(step, tr))
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontWeight(FontWeight.Medium)
          .fontColor(this.chipFailed(step) ? Colors.danger : Colors.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        if (workTarget(step.use)) {
          Text(workTarget(step.use))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontFamily('monospace')
            .fontColor(Colors.secondary)
            .maxLines(1)
            .ellipsisMode(EllipsisMode.CENTER)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .constraintSize({ maxWidth: 148 })
        }
      }
      .alignItems(VerticalAlign.Center)
      .padding({ left: 8, right: 8, top: 5, bottom: 5 })
      .constraintSize({ minHeight: 28 })
    }
    .padding(0)
    .backgroundColor(this.chipFailed(step) ? Colors.dangerWash : Colors.beautifulControl)
    .borderRadius(Tokens.radiusBadge + 2)
    .border({
      width: 1,
      color: this.chipFailed(step) ? Colors.danger : this.chipAwaiting(step) ? Colors.working : Colors.beautifulCardRing,
      radius: Tokens.radiusBadge + 2
    })
    .responseRegion(ButtonStyles.barTouchRegion(28))
    .scale(ButtonStyles.springScale(this.pressedChipId === step.id))
    .animation(Motion.release(this.env.reduceMotion))
    .onTouch((event: TouchEvent) => {
      ButtonStyles.handlePressTouch(event, (pressed: boolean) => {
        this.pressedChipId = pressed ? step.id : '';
      });
    })
    .accessibilityText([recordedAction(step, tr), workTarget(step.use), accessibleToolState(this.stepStatus(step), tr)].filter((part: string) => part.length > 0).join(' · '))
    .onClick(() => {
      Haptics.tap();
      this.onInspect(step);
    })
    .id(this.identity + '.chip.' + step.id)
  }

  build() {
    if (this.tools.length > 0) {
      Row({ space: Tokens.spaceS }) {
        Button({ type: ButtonType.Circle }) {
          if (this.anyRunning) {
            WorkingArcSpinner({ diameter: 14, tint: Colors.working, surface: Color.Transparent, showCoreDot: false })
          } else {
            SymbolGlyph(Symbols.down)
              .fontSize('12vp')
              .fontColor([Colors.secondary])
              .rotate({ angle: this.expanded ? 0 : -90 })
              .animation(Motion.state(this.env.reduceMotion))
              .accessibilityLevel('no')
          }
        }
        .width(28)
        .height(28)
        .padding(0)
        .backgroundColor(Color.Transparent)
        .responseRegion(ButtonStyles.touchRegion(28))
        .accessibilityText(this.anyRunning
          ? tr('craft_bui_tools_running')
          : tr('craft_bui_tools_count').replace('{count}', String(this.tools.length)))
        .accessibilityStateDescription(tr(this.expanded ? 'work_expanded' : 'work_collapsed'))
        .onClick(() => {
          Haptics.tap();
          this.onToggleExpand();
        })
        .id(this.identity + '.toggle')

        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(6), cross: LengthMetrics.vp(6) }
        }) {
          ForEach(
            this.tools.slice(0, 12),
            (step: ToolInspectionStep) => {
              this.toolPill(step)
            },
            (step: ToolInspectionStep) =>
              step.id + ':' + workToolStatus(step, this.live) + ':' + workTarget(step.use) + ':' + String(step.results.length) + ':' + String(step.failed)
          )
          if (this.overflowCount > 0) {
            Button({ type: ButtonType.Normal }) {
              Text('+' + String(this.overflowCount))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontFeature(Tokens.tabularNumerals)
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.secondary)
                .padding({ left: 8, right: 8, top: 5, bottom: 5 })
                .constraintSize({ minHeight: 28 })
            }
            .padding(0)
            .backgroundColor(Colors.beautifulControl)
            .borderRadius(Tokens.radiusBadge + 2)
            .border({ width: 1, color: Colors.beautifulCardRing, radius: Tokens.radiusBadge + 2 })
            .responseRegion(ButtonStyles.barTouchRegion(28))
            .accessibilityText(tr('craft_bui_tools_count').replace('{count}', String(this.tools.length)))
            .onClick(() => {
              Haptics.tap();
              this.onToggleExpand();
            })
            .id(this.identity + '.overflow')
          }
        }
        .layoutWeight(1)
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)
      .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
      .id(this.identity)
    }
  }
}

/**
 * Reactive choice row for BeautifulApprovalCard so radio/checkbox morph animations
 * transition in place instead of remounting when `selected` changes.
 */
@ComponentV2
struct BeautifulApprovalChoiceRow {
  @Require @Param questionKey: string;
  @Require @Param multiSelect: boolean;
  @Require @Param choice: ApprovalStepperChoice;
  @Require @Param selected: boolean;
  @Require @Param interactive: boolean;
  @Event onPick: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private pressed: boolean = false;

  @Builder selectionIndicator() {
    Stack({ alignContent: Alignment.Center }) {
      if (this.multiSelect) {
        Rect()
          .width(16)
          .height(16)
          .radius(5)
          .fill(this.selected ? Colors.ink : Color.Transparent)
          .stroke(this.selected ? Colors.ink : Colors.secondary)
          .strokeWidth(1.5)
          .animation(Motion.state(this.env.reduceMotion))
        if (this.selected) {
          SymbolGlyph(Symbols.check)
            .fontSize('10vp')
            .fontColor([Colors.canvas])
            .accessibilityLevel('no')
        }
      } else {
        Circle()
          .width(16)
          .height(16)
          .fill(this.selected ? Colors.ink : Color.Transparent)
          .stroke(this.selected ? Colors.ink : Colors.secondary)
          .strokeWidth(1.5)
          .animation(Motion.state(this.env.reduceMotion))
        Circle()
          .width(6)
          .height(6)
          .fill(Colors.canvas)
          .scale({ x: this.selected ? 1 : 0, y: this.selected ? 1 : 0 })
          .animation(Motion.state(this.env.reduceMotion))
      }
    }
    .width(18)
    .height(18)
    .flexShrink(0)
  }

  build() {
    Button({ type: ButtonType.Normal }) {
      Row({ space: Tokens.spaceS }) {
        this.selectionIndicator()
        Column({ space: Tokens.spaceXxs }) {
          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
            Text(this.choice.label)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontWeight(this.selected ? FontWeight.Medium : FontWeight.Normal)
              .fontColor(this.choice.enabled === false ? Colors.tertiary : this.selected ? Colors.ink : Colors.secondary)
              .margin({ right: Tokens.spaceSm })
            if (this.choice.tag) {
              AssistantPickTag()
            }
          }
          .width('100%')

          if (this.choice.detail) {
            Text(this.choice.detail)
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .lineHeight(Tokens.typeLineHeightVp('label', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary)
              .width('100%')
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.controlBar })
      .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceSm, bottom: Tokens.spaceSm })
      .alignItems(this.choice.detail ? VerticalAlign.Top : VerticalAlign.Center)
    }
    .width('100%')
    .padding(0)
    .backgroundColor(this.pressed
      ? Colors.pressOverlay
      : this.selected
        ? Colors.beautifulControl
        : Color.Transparent)
    .borderRadius(Tokens.radiusControl)
    .scale(ButtonStyles.springScale(this.pressed))
    .animation(Motion.release(this.env.reduceMotion))
    .enabled(this.interactive && this.choice.enabled !== false)
    .onTouch((event: TouchEvent) => {
      ButtonStyles.handlePressTouch(event, (down: boolean) => { this.pressed = down; });
    })
    .accessibilitySelected(this.selected)
    .accessibilityText(this.choice.label + (this.choice.detail ? ' · ' + this.choice.detail : ''))
    .onClick(() => this.onPick())
    .id('interaction.question.' + this.questionKey + '.' + this.choice.label)
  }
}

/**
 * Interactive multi-question stepper card matching iOS `ApprovalCard.swift`:
 * rolling odometer (`1 / N`), animated radio/checkbox morphs, auto-advance on single-choice,
 * and deliberate-tap scroll-vs-tap guard.
 */
@ComponentV2
export struct BeautifulApprovalCard {
  @Require @Param questions: readonly ApprovalStepperQuestion[];
  @Require @Param answers: ApprovalStepperAnswers;
  @Param canRespond: boolean = true;
  @Param busy: boolean = false;
  @Param autoAdvance: boolean = true;
  @Param canSkip: boolean = false;
  @Param skipLabel: string = '';
  @Param sendLabel: string = '';
  @Param drawsSurface: boolean = true;
  @Param identity: string = 'bui.approval_card';
  @Event onAnswersChange: (next: ApprovalStepperAnswers) => void = (_next: ApprovalStepperAnswers) => {};
  @Event onSubmit: (answers: ApprovalStepperAnswers) => void = (_answers: ApprovalStepperAnswers) => {};
  @Event onSkip: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private stepIndex: number = 0;
  @Local private prevStepIndex: number = 0;
  @Local private primaryPressed: boolean = false;
  @Local private skipPressed: boolean = false;
  private mounted: boolean = false;
  private autoAdvanceTimer: number = -1;
  private autoAdvanceGen: number = 0;
  private dragDownX: number = 0;
  private dragDownY: number = 0;
  private dragMaxDistance: number = 0;
  private isDragging: boolean = false;
  private lastDragEndMs: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.cancelAutoAdvance();
  }

  @Monitor('identity')
  requestIdentityChanged(): void {
    this.cancelAutoAdvance();
    this.stepIndex = 0;
    this.prevStepIndex = 0;
    this.dragMaxDistance = 0;
    this.isDragging = false;
  }

  private cancelAutoAdvance(): void {
    this.autoAdvanceGen++;
    if (this.autoAdvanceTimer !== -1) {
      clearTimeout(this.autoAdvanceTimer);
      this.autoAdvanceTimer = -1;
    }
  }

  @Computed get activeQuestion(): ApprovalStepperQuestion | undefined {
    if (!this.questions.length) return undefined;
    const clamped = Math.max(0, Math.min(this.questions.length - 1, this.stepIndex));
    return this.questions[clamped];
  }

  @Computed get isLast(): boolean {
    return this.stepIndex >= this.questions.length - 1;
  }

  @Computed get odometer(): OdometerStepFormat {
    return formatOdometerStep(this.stepIndex, Math.max(1, this.questions.length), this.prevStepIndex);
  }

  private currentHasAnswer(): boolean {
    const q = this.activeQuestion;
    return q ? hasApprovalStepAnswer(this.answers, q.key) : false;
  }

  private canAdvanceOrSend(): boolean {
    if (!this.canRespond || this.busy) return false;
    if (this.isLast) return canSubmitAllApprovalSteps(this.questions, this.answers);
    return this.currentHasAnswer();
  }

  private trackCardTouch(event: TouchEvent): void {
    const touch = event.changedTouches[0] || event.touches[0];
    if (!touch) return;
    if (event.type === TouchType.Down) {
      this.dragDownX = touch.windowX;
      this.dragDownY = touch.windowY;
      this.dragMaxDistance = 0;
      this.isDragging = false;
    } else if (event.type === TouchType.Move) {
      const dx = touch.windowX - this.dragDownX;
      const dy = touch.windowY - this.dragDownY;
      const dist = Math.hypot(dx, dy);
      if (dist > this.dragMaxDistance) this.dragMaxDistance = dist;
      if (dist >= DELIBERATE_TAP_DRAG_THRESHOLD_VP) {
        this.isDragging = true;
      }
    } else if (event.type === TouchType.Up || event.type === TouchType.Cancel) {
      if (this.isDragging || this.dragMaxDistance >= DELIBERATE_TAP_DRAG_THRESHOLD_VP) {
        this.lastDragEndMs = Date.now();
      }
      this.isDragging = false;
      this.dragMaxDistance = 0;
    }
  }

  private deliberateTapAllowed(): boolean {
    const sinceDragEnd = this.lastDragEndMs > 0 ? Date.now() - this.lastDragEndMs : 10000;
    return isDeliberateTap(this.dragMaxDistance, this.isDragging, sinceDragEnd);
  }

  private goToStep(next: number): void {
    this.cancelAutoAdvance();
    const clamped = Math.max(0, Math.min(this.questions.length - 1, next));
    if (clamped === this.stepIndex) return;
    Haptics.tick();
    Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
      this.prevStepIndex = this.stepIndex;
      this.stepIndex = clamped;
    });
  }

  private advanceWith(currentAnswers: ApprovalStepperAnswers): void {
    if (!this.canRespond || this.busy) return;
    if (this.isLast) {
      if (!canSubmitAllApprovalSteps(this.questions, currentAnswers)) return;
      this.cancelAutoAdvance();
      Haptics.impactMedium();
      this.onSubmit(currentAnswers);
      return;
    }
    this.goToStep(this.stepIndex + 1);
  }

  private pickChoice(question: ApprovalStepperQuestion, choice: ApprovalStepperChoice): void {
    if (!this.canRespond || this.busy || choice.enabled === false) return;
    if (!this.deliberateTapAllowed()) return;
    this.cancelAutoAdvance();
    Haptics.selection();
    const updated = toggleApprovalChoice(this.answers, question, choice.label);
    this.onAnswersChange(updated);

    if (shouldAutoAdvanceApprovalStep(question, this.autoAdvance)) {
      const targetIndex = this.stepIndex;
      const targetIdentity = this.identity;
      const gen = this.autoAdvanceGen;
      this.autoAdvanceTimer = setTimeout(() => {
        this.autoAdvanceTimer = -1;
        if (!this.mounted || gen !== this.autoAdvanceGen || this.identity !== targetIdentity) return;
        if (this.stepIndex !== targetIndex || !this.canRespond || this.busy) return;
        this.advanceWith(updated);
      }, APPROVAL_AUTO_ADVANCE_DELAY_MS);
    }
  }

  private updateCustomText(question: ApprovalStepperQuestion, value: string): void {
    if (!this.canRespond || this.busy) return;
    this.cancelAutoAdvance();
    const updated = setApprovalCustomText(this.answers, question, value);
    this.onAnswersChange(updated);
  }

  private isChoiceSelected(question: ApprovalStepperQuestion, label: string): boolean {
    const picked = this.answers.picks[question.key];
    return Array.isArray(picked) && picked.includes(label);
  }

  @Builder questionBody(question: ApprovalStepperQuestion) {
    Column({ space: Tokens.spaceS }) {
      if (question.eyebrow) {
        Text(question.eyebrow)
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.secondary)
          .width('100%')
      }
      Text(question.prompt)
        .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('cardTitle'))
        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
        .fontWeight(600)
        .fontColor(Colors.ink)
        .width('100%')
        .id(this.identity + '.title')

      Column({ space: Tokens.spaceXs }) {
        ForEach(
          question.choices.slice(),
          (choice: ApprovalStepperChoice, index: number) => {
            BeautifulApprovalChoiceRow({
              questionKey: question.key,
              multiSelect: question.multiSelect,
              choice: choice,
              selected: this.isChoiceSelected(question, choice.label),
              interactive: this.canRespond && !this.busy,
              onPick: () => this.pickChoice(question, choice)
            })
            if (choice.preview) {
              QuestionOptionPreview({
                preview: choice.preview, label: choice.label,
                identity: this.identity + '.preview.' + String(this.stepIndex) + '.' + String(index)
              })
            }
          },
          (choice: ApprovalStepperChoice, index: number) => String(index) + ':' + choice.key
        )

        if (question.allowsCustom) {
          TextInput({
            text: this.answers.custom[question.key] || '',
            placeholder: tr('craft_bui_approval_custom_placeholder')
          })
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlBar })
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .placeholderFont({ size: Tokens.cappedFontVp('secondary', this.env.fontScale, this.env.isCompactSlab) })
            .fontColor(Colors.ink)
            .placeholderColor(Colors.secondary)
            .backgroundColor(Colors.beautifulControl)
            .borderRadius(Tokens.radiusControl)
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .enabled(this.canRespond && !this.busy)
            .enterKeyType(this.isLast ? EnterKeyType.Send : EnterKeyType.Next)
            .onChange((value: string) => this.updateCustomText(question, value))
            .onSubmit(() => {
              if (this.currentHasAnswer()) this.advanceWith(this.answers);
            })
            .id('interaction.question.' + question.key + '.other')
        }
      }
      .width('100%')
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .transition(Motion.slideFade(this.env.reduceMotion, this.odometer.direction === 'down' ? -10 : 10))
  }

  @Builder footerBar() {
    Flex({
      wrap: FlexWrap.Wrap,
      justifyContent: this.questions.length > 1 ? FlexAlign.SpaceBetween : FlexAlign.End,
      alignItems: ItemAlign.Center,
      alignContent: FlexAlign.Center,
      space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
    }) {
      if (this.questions.length > 1) {
        Row({ space: Tokens.spaceXs }) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.up)
              .fontSize('13vp')
              .fontColor([this.stepIndex > 0 ? Colors.ink : Colors.tertiary])
              .accessibilityLevel('no')
          }
          .width(32)
          .height(32)
          .padding(0)
          .backgroundColor(Color.Transparent)
          .responseRegion(ButtonStyles.touchRegion(32))
          .enabled(this.canRespond && !this.busy && this.stepIndex > 0)
          .opacity(this.stepIndex > 0 ? 1 : 0.35)
          .accessibilityText(tr('craft_bui_approval_prev'))
          .onClick(() => this.goToStep(this.stepIndex - 1))
          .id(this.identity + '.previous')

          Text(this.odometer.label)
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontFeature(Tokens.tabularNumerals)
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.secondary)
            .transition(Motion.slideFade(this.env.reduceMotion, this.odometer.direction === 'down' ? -6 : 6))
            .accessibilityText(tr('craft_bui_approval_step_progress')
              .replace('{current}', String(this.odometer.current))
              .replace('{total}', String(this.odometer.total)))
            .id(this.identity + '.odometer')

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.down)
              .fontSize('13vp')
              .fontColor([!this.isLast ? Colors.ink : Colors.tertiary])
              .accessibilityLevel('no')
          }
          .width(32)
          .height(32)
          .padding(0)
          .backgroundColor(Color.Transparent)
          .responseRegion(ButtonStyles.touchRegion(32))
          .enabled(this.canRespond && !this.busy && !this.isLast)
          .opacity(!this.isLast ? 1 : 0.35)
          .accessibilityText(tr('craft_bui_approval_next'))
          .onClick(() => this.goToStep(this.stepIndex + 1))
          .id(this.identity + '.next')
        }
        .alignItems(VerticalAlign.Center)
      }

      Row({ space: Tokens.spaceS }) {
        if (this.canSkip) {
          Button({ type: ButtonType.Capsule }) {
            Text(this.skipLabel || tr('craft_bui_approval_skip'))
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .backgroundColor(Colors.beautifulControl)
          .scale(ButtonStyles.springScale(this.skipPressed))
          .animation(Motion.release(this.env.reduceMotion))
          .enabled(this.canRespond && !this.busy)
          .onTouch((event: TouchEvent) => {
            ButtonStyles.handlePressTouch(event, (pressed: boolean) => { this.skipPressed = pressed; });
          })
          .onClick(() => {
            this.cancelAutoAdvance();
            Haptics.tap();
            this.onSkip();
          })
          .id(this.identity + '.skip')
        }

        Button({ type: ButtonType.Capsule }) {
          Row({ space: Tokens.spaceSm }) {
            if (this.busy && this.isLast) {
              WorkingArcSpinner({ diameter: 12, tint: Colors.onAction, surface: Color.Transparent, showCoreDot: false })
            }
            Text(this.isLast ? (this.sendLabel || tr('craft_bui_approval_send')) : tr('craft_bui_approval_continue'))
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.onAction)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .alignItems(VerticalAlign.Center)
        }
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
        .backgroundColor(Colors.action)
        .border({
          width: { top: 1 },
          color: Colors.beautifulCapsuleSpecular,
          radius: Tokens.radiusCapsule
        })
        .opacity(this.canAdvanceOrSend() ? 1 : 0.45)
        .scale(ButtonStyles.springScale(this.primaryPressed))
        .animation(Motion.release(this.env.reduceMotion))
        .enabled(this.canAdvanceOrSend())
        .onTouch((event: TouchEvent) => {
          ButtonStyles.handlePressTouch(event, (pressed: boolean) => { this.primaryPressed = pressed; });
        })
        .onClick(() => this.advanceWith(this.answers))
        .id(this.isLast ? 'interaction.submit' : this.identity + '.continue')
      }
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .padding({ top: Tokens.spaceS })
  }

  @Builder cardDualShadowUnderlay() {
    if (this.drawsSurface) {
      CraftDualShadowUnderlay({
        radius: Tokens.radiusCard,
        fillColor: Colors.beautifulSurface,
        tier: 'card'
      })
    }
  }

  @Builder cardSpecularTopRim() {
    if (this.drawsSurface) {
      CraftSpecularTopRim({ radius: Tokens.radiusCard, forceVisible: true })
    }
  }

  build() {
    if (this.activeQuestion) {
      Column({ space: Tokens.spaceM }) {
        // ArkUI passes the builder's question by value. Replace that binding on a new card or page.
        ForEach([this.activeQuestion!], (question: ApprovalStepperQuestion) => {
          this.questionBody(question)
        }, (_question: ApprovalStepperQuestion) => this.identity + '.' + String(this.stepIndex))
        Divider().color(Colors.beautifulCardRing).strokeWidth(0.5)
        this.footerBar()
      }
      .width('100%')
      .padding(this.drawsSurface ? 14 : 0)
      .backgroundColor(this.drawsSurface ? Colors.beautifulSurface : Color.Transparent)
      .background(this.cardDualShadowUnderlay)
      .overlay(this.cardSpecularTopRim(), { align: Alignment.Top })
      .borderRadius(this.drawsSurface ? Tokens.radiusCard : 0)
      .border(this.drawsSurface ? {
        width: 1,
        color: Colors.beautifulCardRing,
        radius: Tokens.radiusCard
      } : { width: 0, color: Color.Transparent })
      .shadow(this.drawsSurface ? PhoneStyle.cardElevation(this.env.dark) : { radius: 0, color: Color.Transparent })
      .onTouch((event: TouchEvent) => this.trackCardTouch(event))
      .id(this.identity)
    }
  }
}
