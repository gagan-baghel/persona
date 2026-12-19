import { accessibility } from '@kit.AccessibilityKit';
import { FrameCallback } from '@kit.ArkUI';
import { shouldAnimateLoop } from '../core/MotionTokens';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

export type PersonaSkeletonVariant = 'list_row' | 'chat_line' | 'metric_card' | 'rail_avatar';

class SkeletonMotionFrame extends FrameCallback {
  private callback: () => void;
  constructor(callback: () => void) { super(); this.callback = callback; }
  onFrame(_time: number): void { this.callback(); }
}

/**
 * Hardware-composited shimmer skeleton placeholder replacing raw LoadingProgress spinners
 * on initial empty loading states. Pauses off-screen, in background, and under Reduce Motion.
 */
@ComponentV2
export struct PersonaSkeleton {
  @Param variant: PersonaSkeletonVariant = 'list_row';
  @Param rows: number = 4;
  @Param cardSurface: ResourceColor = Colors.surface;
  @Param compact: boolean = false;
  @Param identity: string = 'persona.skeleton';
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private reduced: boolean = false;
  @Local private visible: boolean = false;
  @Local private mounted: boolean = false;
  @Local private sweeping: boolean = false;
  @Local private surfaceWidth: number = 320;
  private generation: number = 0;
  private readonly reducedChanged = (value: boolean): void => { this.reduced = value; };

  aboutToAppear(): void {
    this.mounted = true;
    this.reduced = this.env.reduceMotion;
    try { accessibility.onAnimationReduceStateChange(this.reducedChanged); } catch (_) {}
    this.syncSweep();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.generation++;
    this.sweeping = false;
    try { accessibility.offAnimationReduceStateChange(this.reducedChanged); } catch (_) {}
  }

  @Computed get animates(): boolean {
    return this.mounted && shouldAnimateLoop(this.visible, this.env.foreground, this.reduced) && this.surfaceWidth > 0;
  }

  @Monitor('mounted', 'animates', 'surfaceWidth')
  syncSweep(): void {
    const gen = ++this.generation;
    this.sweeping = false;
    if (!this.mounted || !this.animates) return;
    try {
      this.getUIContext().postFrameCallback(new SkeletonMotionFrame(() => {
        if (gen === this.generation && this.mounted && this.animates) this.sweeping = true;
      }));
    } catch (_) {}
  }

  private rowIndexes(): number[] {
    const count = Math.max(1, Math.min(8, Math.round(this.rows)));
    const out: number[] = [];
    for (let i = 0; i < count; i++) out.push(i);
    return out;
  }

  @Builder shimmerOverlay() {
    if (this.animates) {
      Row()
        .width(this.surfaceWidth * 1.6)
        .height('100%')
        .linearGradient({
          angle: 90,
          colors: [
            [Color.Transparent, 0.25],
            [Colors.skeletonShimmer, 0.5],
            [Color.Transparent, 0.75]
          ]
        })
        .translate({ x: (this.sweeping ? 0.85 : -0.95) * this.surfaceWidth })
        .animation(this.sweeping ? {
          duration: 1400,
          curve: Curve.Linear,
          iterations: -1,
          playMode: PlayMode.Normal
        } : undefined)
        .hitTestBehavior(HitTestMode.None)
        .accessibilityLevel('no')
    }
  }

  @Builder bar(widthValue: Length, heightValue: number, radius: number = 6) {
    Stack({ alignContent: Alignment.Start }) {
      Row()
        .width('100%')
        .height(heightValue)
        .borderRadius(radius)
        .backgroundColor(Colors.skeletonBase)
        .opacity(this.reduced ? 0.65 : 1)
      this.shimmerOverlay()
    }
    .width(widthValue)
    .height(heightValue)
    .borderRadius(radius)
    .clip(true)
  }

  @Builder listRowCard(index: number) {
    Row({ space: Tokens.spaceM }) {
      Stack({ alignContent: Alignment.Center }) {
        Row()
          .width(this.compact ? 32 : 40)
          .height(this.compact ? 32 : 40)
          .borderRadius(Tokens.radiusControl)
          .backgroundColor(Colors.skeletonBase)
          .opacity(this.reduced ? 0.65 : 1)
        this.shimmerOverlay()
      }
      .width(this.compact ? 32 : 40)
      .height(this.compact ? 32 : 40)
      .borderRadius(Tokens.radiusControl)
      .clip(true)
      .flexShrink(0)

      Column({ space: Tokens.spaceS }) {
        this.bar(index % 2 === 0 ? '64%' : '52%', 13, 6)
        this.bar(index % 2 === 0 ? '88%' : '76%', 10, 5)
        if (!this.compact) {
          this.bar('36%', 9, 4)
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .padding(this.compact ? Tokens.spaceM : 14)
    .backgroundColor(this.cardSurface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
  }

  @Builder chatLineRow(index: number) {
    Column({ space: Tokens.spaceS }) {
      if (index % 3 === 0) {
        Row() {
          Blank().layoutWeight(1)
          this.bar('58%', 34, Tokens.radiusBubble)
        }.width('100%')
      } else {
        Column({ space: Tokens.spaceSm }) {
          this.bar('86%', 12, 6)
          this.bar('72%', 12, 6)
          this.bar(index % 2 === 0 ? '48%' : '62%', 12, 6)
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
        .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
      }
    }
    .width('100%')
  }

  @Builder metricCardRow(index: number) {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        this.bar(10, 10, 5)
        this.bar(index % 2 === 0 ? '54%' : '44%', 12, 6)
        Blank().layoutWeight(1)
        this.bar(48, 18, Tokens.radiusCapsule)
      }.width('100%').alignItems(VerticalAlign.Center)
      this.bar('100%', 6, 3)
      this.bar(index % 2 === 0 ? '68%' : '58%', 10, 5)
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(this.cardSurface)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCard
    })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
  }

  @Builder railAvatarRow() {
    Row() {
      Stack({ alignContent: Alignment.Center }) {
        Row()
          .width(38)
          .height(38)
          .borderRadius(19)
          .backgroundColor(Colors.skeletonBase)
          .opacity(this.reduced ? 0.65 : 1)
        this.shimmerOverlay()
      }
      .width(38)
      .height(38)
      .borderRadius(19)
      .clip(true)
    }
    .width('100%')
    .justifyContent(FlexAlign.Center)
    .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
  }

  build() {
    Column({ space: this.compact ? Tokens.spaceS : 10 }) {
      ForEach(this.rowIndexes(), (index: number) => {
        if (this.variant === 'chat_line') {
          this.chatLineRow(index)
        } else if (this.variant === 'metric_card') {
          this.metricCardRow(index)
        } else if (this.variant === 'rail_avatar') {
          this.railAvatarRow()
        } else {
          this.listRowCard(index)
        }
      }, (index: number) => this.variant + ':' + String(index))
    }
    .width('100%')
    .padding(this.compact ? { top: Tokens.spaceXs, bottom: Tokens.spaceXs } : { top: Tokens.spaceS, bottom: Tokens.spaceS })
    .onAreaChange((_old: Area, area: Area) => {
      const w = Number(area.width);
      if (Number.isFinite(w) && w > 0 && Math.abs(w - this.surfaceWidth) > 2) {
        this.surfaceWidth = w;
      }
    })
    .onVisibleAreaChange([0], (shown: boolean, ratio: number) => {
      const next = shown && ratio > 0;
      if (next !== this.visible) this.visible = next;
    })
    .accessibilityGroup(true)
    .accessibilityText(tr('loading'))
    .hitTestBehavior(HitTestMode.None)
    .id(this.identity)
  }
}
