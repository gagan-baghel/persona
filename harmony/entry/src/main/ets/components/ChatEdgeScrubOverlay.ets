import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { PersonaStatusPill, PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import {
  EDGE_SCRUB_BAND_VP,
  EDGE_SCRUB_SLOP_VP,
  EDGE_TICK_GAP_MAX,
  EDGE_TICK_GAP_MIN,
  EdgeScrubColumn,
  EdgeScrubMark,
  edgeScrubIndexAt,
  edgeScrubYOf,
  fitEdgeScrubColumn
} from '../core/EdgeScrub';
import {
  fitHighlightEdgeScrubIndices,
  hapticTierForHighlight,
  HighlightEdgeScrubGeometry,
  highlightGeometryForTurn,
  highlightMarkLabelKey,
  HighlightMark,
  highlightOriginLabelKey,
  HighlightShape,
  normalizeHighlightMarks
} from '../core/TimelineHighlights';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Haptics } from '../platform/Haptics';
import type { EffectiveHandSide } from '../core/HandPreference';

/**
 * Reactive single tick row for timeline-highlighted edge scrubbing so width, height,
 * opacity, tint, micro-shape, and P0+star dot update smoothly as `pickedIndex` moves.
 */
@ComponentV2
struct HighlightTickRow {
  @Require @Param mark: EdgeScrubMark;
  @Require @Param tickIndex: number;
  @Require @Param slotPos: number;
  @Require @Param pickedIndex: number;
  @Require @Param activeLineIndex: number;
  @Require @Param side: EffectiveHandSide;
  @Require @Param tickY: number;
  @Require @Param reduceMotion: boolean;

  private isPicked(): boolean {
    return this.tickIndex === this.pickedIndex;
  }

  private isCurrent(): boolean {
    return this.activeLineIndex >= 0 && this.mark.lineIndex === this.activeLineIndex;
  }

  private geom(): HighlightEdgeScrubGeometry {
    return highlightGeometryForTurn(this.mark, this.isPicked(), this.isCurrent());
  }

  private colorForMark(mark: HighlightMark | null, isPicked: boolean): ResourceColor {
    if (mark === 'needs_you') return Colors.workingMark;
    if (mark === 'starred') return Colors.working;
    if (mark === 'decision') return Colors.link;
    if (mark === 'conclusion') return Colors.unreadMark;
    return isPicked ? Colors.link : Colors.tertiary;
  }

  private dashWidth(totalWidth: number): number {
    return Math.max(2, Math.floor((totalWidth - 4) / 3));
  }

  private tailDashWidth(totalWidth: number): number {
    const part = this.dashWidth(totalWidth);
    return Math.max(2, totalWidth - 4 - 2 * part);
  }

  @Builder microShapeGlyph(shape: HighlightShape, tint: ResourceColor) {
    if (shape === 'diamond') {
      Rect()
        .width(5)
        .height(5)
        .fill(tint)
        .rotate({ angle: 45 })
    } else if (shape === 'diamond-open') {
      Rect()
        .width(5)
        .height(5)
        .fill(Color.Transparent)
        .stroke(tint)
        .strokeWidth(1.4)
        .rotate({ angle: 45 })
    } else if (shape === 'star') {
      SymbolGlyph($r('sys.symbol.star_fill'))
        .fontSize('8vp')
        .fontColor([tint])
        .accessibilityLevel('no')
    } else {
      Rect()
        .width(5)
        .height(5)
        .radius(1)
        .fill(tint)
    }
  }

  @Builder renderBar(g: HighlightEdgeScrubGeometry, tint: ResourceColor) {
    Row({ space: 3 }) {
      if (this.side === 'right' && g.starOverlay) {
        Circle()
          .width(3)
          .height(3)
          .fill(Colors.working)
      }
      if (this.side === 'right' && g.shape) {
        this.microShapeGlyph(g.shape, tint)
      }

      if (g.dashed) {
        Row({ space: 2 }) {
          Row()
            .width(this.dashWidth(g.width))
            .height(g.height)
            .borderRadius(2)
            .backgroundColor(tint)
          Row()
            .width(this.dashWidth(g.width))
            .height(g.height)
            .borderRadius(2)
            .backgroundColor(tint)
          Row()
            .width(this.tailDashWidth(g.width))
            .height(g.height)
            .borderRadius(2)
            .backgroundColor(tint)
        }
        .width(g.width)
        .height(g.height)
        .opacity(g.opacity)
      } else {
        Row()
          .width(g.width)
          .height(g.height)
          .borderRadius(2)
          .backgroundColor(tint)
          .opacity(g.opacity)
      }

      if (this.side === 'left' && g.shape) {
        this.microShapeGlyph(g.shape, tint)
      }
      if (this.side === 'left' && g.starOverlay) {
        Circle()
          .width(3)
          .height(3)
          .fill(Colors.working)
      }
    }
    .alignItems(VerticalAlign.Center)
    .position({ x: this.side === 'left' ? 0 : '100%', y: this.tickY - 2 })
    .translate({ x: this.side === 'left' ? 6 : -(g.width + 14) })
    .animation(Motion.state(this.reduceMotion))
  }

  build() {
    this.renderBar(this.geom(), this.colorForMark(this.geom().primary, this.isPicked()))
  }
}

/**
 * Edge conversation scrubber overlay matching iOS `ChatEdgeScrub.swift` (#1666)
 * and adapting to active one-handed reach preference.
 * When `timelineHighlightsEnabled` is false, preserves the baseline uniform gray scrubber;
 * when true, renders 4-way semantic highlight marks, geometric micro-shapes, dashed non-user
 * ticks, P0+star dots, differentiated haptics, and an enriched preview card.
 */
@ComponentV2
export struct ChatEdgeScrubOverlay {
  @Require @Param marks: EdgeScrubMark[];
  @Param viewportHeight: number = 0;
  @Param side: EffectiveHandSide = 'right';
  @Param timelineHighlightsEnabled: boolean = false;
  @Param activeLineIndex: number = -1;
  @Event onJump: (mark: EdgeScrubMark) => void = () => {};
  @Event onPreviewMark: (mark: EdgeScrubMark) => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private active: boolean = false;
  @Local private pickedIndex: number = -1;
  @Local private column: EdgeScrubColumn | undefined = undefined;
  @Local private visibleMarkIndices: number[] = [];
  private holdTimer: number = -1;
  private startY: number = 0;
  private startX: number = 0;
  private startIndex: number = -1;
  private movedEnough: boolean = false;

  aboutToDisappear(): void {
    this.cancelHold();
  }

  private cancelHold(): void {
    if (this.holdTimer !== -1) {
      clearTimeout(this.holdTimer);
      this.holdTimer = -1;
    }
  }

  private slotIndexAt(y: number): number {
    if (!this.column) return -1;
    if (this.timelineHighlightsEnabled && this.visibleMarkIndices.length > 0) {
      if (this.visibleMarkIndices.length <= 1 || this.column.gap <= 0) {
        return this.visibleMarkIndices[0];
      }
      const rel = Math.round((y - this.column.top) / this.column.gap);
      const clamped = Math.max(0, Math.min(this.visibleMarkIndices.length - 1, rel));
      return this.visibleMarkIndices[clamped];
    }
    return edgeScrubIndexAt(this.column, y);
  }

  private yOfMarkIndex(markIdx: number, slotPos: number): number {
    if (!this.column) return 0;
    if (this.timelineHighlightsEnabled && this.visibleMarkIndices.length > 0) {
      return this.column.top + this.column.gap * slotPos;
    }
    return edgeScrubYOf(this.column, markIdx);
  }

  private beginScrub(y: number): void {
    if (this.timelineHighlightsEnabled) {
      const topMargin = 24;
      const bottomMargin = 40;
      const room = this.viewportHeight - topMargin - bottomMargin;
      if (this.marks.length <= 0 || room <= 0) return;
      const activeIdx = this.marks.findIndex((m: EdgeScrubMark) => m.lineIndex === this.activeLineIndex);
      const indices = fitHighlightEdgeScrubIndices(this.marks, this.viewportHeight, topMargin, bottomMargin, activeIdx);
      if (indices.length === 0) return;
      const count = indices.length;
      const gap = count > 1 ? Math.min(EDGE_TICK_GAP_MAX, room / (count - 1)) : 0;
      const span = gap * (count - 1);
      const col: EdgeScrubColumn = {
        first: indices[0],
        count: count,
        gap: gap,
        top: topMargin + (room - span) / 2
      };
      this.visibleMarkIndices = indices;
      this.column = col;
      const idx = this.slotIndexAt(y);
      this.pickedIndex = idx;
      this.startIndex = idx;
      this.movedEnough = false;
      Haptics.tap();
      if (idx >= 0 && idx < this.marks.length) {
        this.onPreviewMark(this.marks[idx]);
      }
      Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
        this.active = true;
      });
      return;
    }

    const col = fitEdgeScrubColumn(this.marks.length, this.viewportHeight, 24, 40);
    if (!col) return;
    this.visibleMarkIndices = [];
    const idx = edgeScrubIndexAt(col, y);
    this.column = col;
    this.pickedIndex = idx;
    this.startIndex = idx;
    this.movedEnough = false;
    Haptics.tap();
    Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
      this.active = true;
    });
  }

  private emitScrubHaptic(mark: EdgeScrubMark | undefined): void {
    if (!this.timelineHighlightsEnabled || !mark) {
      Haptics.selection();
      return;
    }
    const tier = hapticTierForHighlight(mark.marks);
    if (tier === 'impactMedium') Haptics.impactMedium();
    else if (tier === 'impactLight') Haptics.impactLight();
    else if (tier === 'selection') Haptics.selection();
    else Haptics.tick();
  }

  private updateScrub(y: number): void {
    if (!this.active || !this.column) return;
    const idx = this.slotIndexAt(y);
    if (idx !== this.startIndex && Math.abs(y - this.startY) > EDGE_SCRUB_SLOP_VP) {
      this.movedEnough = true;
    }
    if (idx !== this.pickedIndex) {
      this.pickedIndex = idx;
      const picked = idx >= 0 && idx < this.marks.length ? this.marks[idx] : undefined;
      this.emitScrubHaptic(picked);
      if (this.timelineHighlightsEnabled && picked) {
        this.onPreviewMark(picked);
      }
    }
  }

  private endScrub(commit: boolean): void {
    this.cancelHold();
    const shouldJump = commit && this.active && this.movedEnough && this.pickedIndex >= 0 && this.pickedIndex < this.marks.length;
    const chosen = shouldJump ? this.marks[this.pickedIndex] : undefined;
    Motion.run(this.getUIContext(), Motion.conceal(this.env.reduceMotion), () => {
      this.active = false;
    });
    this.column = undefined;
    this.visibleMarkIndices = [];
    this.pickedIndex = -1;
    this.movedEnough = false;
    if (chosen) this.onJump(chosen);
  }

  private activeIndices(): number[] {
    if (!this.column) return [];
    if (this.timelineHighlightsEnabled && this.visibleMarkIndices.length > 0) {
      return this.visibleMarkIndices;
    }
    const list: number[] = [];
    for (let i = 0; i < this.column.count; i++) list.push(this.column.first + i);
    return list;
  }

  private pickedSlotY(): number {
    if (!this.column) return 0;
    if (this.timelineHighlightsEnabled && this.visibleMarkIndices.length > 0) {
      const slotPos = this.visibleMarkIndices.indexOf(this.pickedIndex);
      if (slotPos >= 0) return this.column.top + this.column.gap * slotPos;
    }
    return edgeScrubYOf(this.column, this.pickedIndex);
  }

  private pillToneForMark(mark: HighlightMark): PersonaStatusTone {
    if (mark === 'needs_you') return 'working';
    if (mark === 'starred') return 'working';
    if (mark === 'decision') return 'needs';
    return 'unread';
  }

  @Builder enrichedPreviewCard(
    mark: EdgeScrubMark,
    normalizedMarks: HighlightMark[],
    originKey: string | null,
    changedFiles: number
  ) {
    Column({ space: Tokens.spaceXs }) {
      if (originKey || normalizedMarks.length > 0 || changedFiles > 0) {
        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
        }) {
          if (originKey) {
            PersonaStatusPill({
              tone: 'teal',
              label: tr(originKey)
            })
          }
          ForEach(normalizedMarks, (hm: HighlightMark) => {
            PersonaStatusPill({
              tone: this.pillToneForMark(hm),
              label: tr(highlightMarkLabelKey(hm)),
              symbol: hm === 'starred' ? $r('sys.symbol.star_fill') : undefined,
              showDot: hm !== 'starred'
            })
          }, (hm: HighlightMark) => hm)
          if (changedFiles > 0) {
            PersonaStatusPill({
              tone: 'neutral',
              label: tr('important_turns_changed_files').replace('{count}', String(changedFiles))
            })
          }
        }
        .width('100%')
      }

      Text(mark.preview)
        .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
        .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.ink)
        .maxLines(2)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .width('100%')

      if (mark.answerExcerpt) {
        Text(mark.answerExcerpt)
          .fontSize(Tokens.cappedFontVp('label', this.env.fontScale, this.env.isCompactSlab))
          .lineHeight(Tokens.typeLineHeightVp('label', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .width('100%')
      }
    }
    .alignItems(HorizontalAlign.Start)
    .constraintSize({ maxWidth: 236 })
    .padding({ left: 12, right: 12, top: 8, bottom: 8 })
    .backgroundColor(Colors.surface)
    .borderRadius(14)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.divider, radius: 14 })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .position({
      x: this.side === 'left' ? 0 : '100%',
      y: Math.max(12, Math.min(this.viewportHeight - 96, this.pickedSlotY() - 24))
    })
    .translate({ x: this.side === 'left' ? 36 : -270 })
    .id('chat.edgeScrub.preview')
  }

  build() {
    if (this.marks.length >= 2 && this.viewportHeight > 120) {
      Stack({ alignContent: this.side === 'left' ? Alignment.TopStart : Alignment.TopEnd }) {
        // Narrow invisible edge hold strip (never steals normal scrolls or horizontal swipes)
        Row()
          .width(EDGE_SCRUB_BAND_VP)
          .height('100%')
          .backgroundColor(Color.Transparent)
          .onTouch((event: TouchEvent) => {
            const touch = event.touches[0];
            if (!touch) return;
            if (event.type === TouchType.Down) {
              this.cancelHold();
              this.startX = touch.x;
              this.startY = touch.y;
              const y = touch.y;
              this.holdTimer = setTimeout(() => {
                this.holdTimer = -1;
                this.beginScrub(y);
              }, 260);
            } else if (event.type === TouchType.Move) {
              if (!this.active) {
                if (Math.hypot(touch.x - this.startX, touch.y - this.startY) > EDGE_SCRUB_SLOP_VP) {
                  this.cancelHold();
                }
              } else {
                this.updateScrub(touch.y);
              }
            } else if (event.type === TouchType.Up) {
              this.endScrub(true);
            } else if (event.type === TouchType.Cancel) {
              this.endScrub(false);
            }
          })
          .id('chat.edgeScrub.band')

        if (this.active && this.column) {
          Stack({ alignContent: this.side === 'left' ? Alignment.TopStart : Alignment.TopEnd }) {
            if (this.timelineHighlightsEnabled) {
              ForEach(this.activeIndices(), (idx: number, slotPos: number) => {
                HighlightTickRow({
                  mark: this.marks[idx],
                  tickIndex: idx,
                  slotPos: slotPos,
                  pickedIndex: this.pickedIndex,
                  activeLineIndex: this.activeLineIndex,
                  side: this.side,
                  tickY: this.yOfMarkIndex(idx, slotPos),
                  reduceMotion: this.env.reduceMotion
                })
              }, (idx: number) => 'hl:' + String(idx))
            } else {
              ForEach(this.activeIndices(), (idx: number) => {
                Row()
                  .width(idx === this.pickedIndex ? 18 : 9)
                  .height(3)
                  .borderRadius(2)
                  .backgroundColor(idx === this.pickedIndex ? Colors.link : Colors.tertiary)
                  .position({ x: this.side === 'left' ? 0 : '100%', y: edgeScrubYOf(this.column!, idx) })
                  .translate({ x: this.side === 'left' ? 6 : (idx === this.pickedIndex ? -24 : -15) })
                  .animation(Motion.state(this.env.reduceMotion))
              }, (idx: number) => String(idx))
            }

            if (this.pickedIndex >= 0 && this.pickedIndex < this.marks.length) {
              if (this.timelineHighlightsEnabled) {
                this.enrichedPreviewCard(
                  this.marks[this.pickedIndex],
                  normalizeHighlightMarks(this.marks[this.pickedIndex].marks),
                  highlightOriginLabelKey(this.marks[this.pickedIndex].origin),
                  typeof this.marks[this.pickedIndex].changedFiles === 'number' && this.marks[this.pickedIndex].changedFiles! > 0
                    ? this.marks[this.pickedIndex].changedFiles!
                    : 0
                )
              } else {
                Text(this.marks[this.pickedIndex].preview)
                  .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                  .maxLines(2)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .constraintSize({ maxWidth: 230 })
                  .padding({ left: 12, right: 12, top: 8, bottom: 8 })
                  .backgroundColor(Colors.surface)
                  .borderRadius(14)
                  .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.divider, radius: 14 })
                  .shadow(PhoneStyle.cardElevation(this.env.dark))
                  .position({
                    x: this.side === 'left' ? 0 : '100%',
                    y: Math.max(12, Math.min(this.viewportHeight - 64, edgeScrubYOf(this.column!, this.pickedIndex) - 18))
                  })
                  .translate({ x: this.side === 'left' ? 34 : -264 })
                  .id('chat.edgeScrub.preview')
              }
            }
          }
          .width('100%')
          .height('100%')
          .hitTestBehavior(HitTestMode.None)
          .transition(Motion.fadeScale(this.env.reduceMotion, 0.96))
          .id('chat.edgeScrub')
        }
      }
      .width('100%')
      .height('100%')
      .hitTestBehavior(HitTestMode.Transparent)
    }
  }
}
