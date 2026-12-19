import { ContextBucket, ContextInspection, ContextSource } from '../core/ContextInspector';
import { contextAmount } from '../core/ModelDisplay';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

function bucketColor(index: number): ResourceColor {
  if (index === 0) return Colors.ai;
  if (index === 1) return Colors.working;
  if (index === 2) return Colors.teal;
  return Colors.link;
}

@ComponentV2
export struct ContextInspectorSheet {
  @Require @Param view: ContextInspection;
  @Event onClose: () => void = () => {};
  @Event onJump: (source: ContextSource) => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private category: number = -1;
  @Local private selected: ContextSource = new ContextSource('', 'other');
  @Local private content: string = '';
  @Local private clipped: boolean = false;

  private choose(index: number): void {
    this.clearDetail();
    this.category = index;
  }

  private clearDetail(): void {
    this.selected = new ContextSource('', 'other');
    this.content = '';
    this.clipped = false;
  }

  private show(source: ContextSource): void {
    if (!source.hasPayload()) return;
    const preview = source.preview();
    this.content = preview.text;
    this.clipped = preview.truncated;
    this.selected = source;
  }

  @Monitor('view') reset(): void { this.choose(-1); }
  aboutToDisappear(): void { this.clearDetail(); }

  private name(index: number): string {
    return index === 0 ? tr('ci_rules') : index === 1 ? tr('ci_tools') :
      index === 2 ? tr('ci_context') : tr('ci_turns');
  }

  private sourceName(source: ContextSource): string {
    const label = source.title || tr('ci_source_' + source.kind);
    return source.number ? label + ' ' + String(source.number) : label;
  }

  private amount(count: number | null): string {
    return count === null ? tr('ci_unknown') : tr('ci_tokens').replace('{n}', contextAmount(count));
  }

  private portion(bucket: ContextBucket): string {
    if (bucket.tokens === null || !this.view.occupied) return this.amount(bucket.tokens);
    const percent = bucket.tokens / this.view.occupied * 100;
    const share = percent > 0 && percent < 1 ? '<1' : String(Math.round(percent));
    return contextAmount(bucket.tokens) + ' · ' + share + '%';
  }

  private markerPosition(): string {
    return Math.min(99, (this.view.threshold || 0) * 100 / Math.max(1, this.view.window)) + '%';
  }

  private headroom(): string {
    const parts: string[] = [];
    if (this.view.free !== null) parts.push(tr('ci_free').replace('{n}', contextAmount(this.view.free)));
    if (this.view.threshold) parts.push(tr('ci_threshold').replace('{n}', contextAmount(this.view.threshold)));
    return parts.join(' · ');
  }

  @Builder heading(label: string) {
    Text(label).fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle'))
      .fontWeight(FontWeight.Medium).fontColor(Colors.ink).width('100%')
  }

  @Builder note(label: string) {
    Text(label).fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
      .fontColor(Colors.secondary).width('100%')
  }

  @Builder disclosure() {
    SymbolGlyph(Symbols.expand).fontSize('13vp').fontColor([Colors.secondary]).accessibilityLevel('no')
  }

  @Builder categoryRow(bucket: ContextBucket, index: number) {
    Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
      Row({ space: Tokens.gap }) {
        Circle().width(10).height(10).fill(bucketColor(index))
        Text(this.name(index)).fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink).layoutWeight(1)
        Text(this.portion(bucket)).fontSize(Tokens.meta)
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontFeature(Tokens.tabularNumerals).fontColor(Colors.secondary)
        this.disclosure()
      }.width('100%').padding({ top: Tokens.gap, bottom: Tokens.gap })
    }.backgroundColor(Color.Transparent).padding(0).width('100%').constraintSize({ minHeight: Tokens.touch })
      .accessibilityText(this.name(index) + ' · ' + this.amount(bucket.tokens))
      .id('context.category.' + index).onClick(() => this.choose(index))
  }

  @Builder shareBar() {
    Stack({ alignContent: Alignment.Start }) {
      Row() {
        ForEach(this.view.buckets, (b: ContextBucket, i: number) => {
          if ((b.tokens || 0) > 0) {
            Button({ type: ButtonType.Normal }) {
              Column().height(16).width('100%')
            }.backgroundColor(bucketColor(i)).height(16).layoutWeight(b.tokens || 0).borderRadius(0).padding(0)
              .responseRegion(ButtonStyles.barTouchRegion(16)).accessibilityText(this.name(i) + ' · ' + this.portion(b))
              .id('context.share.' + i).onClick(() => this.choose(i))
          }
        }, (b: ContextBucket) => b.key)
        if (this.view.window > this.view.occupied) {
          Blank().layoutWeight(this.view.window - this.view.occupied).height(16)
        }
      }.width('100%').height(16).backgroundColor(Colors.control).borderRadius(Tokens.radiusBadge).clip(true)
      if (this.view.threshold && this.view.window >= this.view.occupied && this.view.threshold <= this.view.window) {
        Column().width(2).height(24).backgroundColor(Colors.ink).position({ x: this.markerPosition(), y: 0 })
          .hitTestBehavior(HitTestMode.None).accessibilityLevel('no')
      }
    }.width('100%').height(24).margin({ top: Tokens.gap })
  }

  @Builder sourceRow(source: ContextSource, prefix: string) {
    if (source.hasPayload()) {
      Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
        Row({ space: Tokens.gap }) {
          Column({ space: Tokens.spaceXs }) {
            Text(this.sourceName(source)).fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink).maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
            if (source.title) {
              Text(tr('ci_source_' + source.kind)).fontSize(Tokens.caption)
                .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.secondary)
            }
          }.alignItems(HorizontalAlign.Start).layoutWeight(1)
          if (source.kind !== 'tools') {
            Text(this.amount(source.tokens)).fontSize(Tokens.caption).fontColor(Colors.secondary)
              .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
              .fontFeature(Tokens.tabularNumerals)
          }
          this.disclosure()
        }.width('100%').padding({ top: Tokens.gap, bottom: Tokens.gap })
      }.width('100%').padding({ left: Tokens.inset, right: Tokens.inset }).backgroundColor(Colors.sheetCard)
        .constraintSize({ minHeight: Tokens.touch }).borderRadius(Tokens.radiusControl)
        .accessibilityText(this.sourceName(source) + ' · ' + this.amount(source.tokens))
        .id('context.' + prefix + '.' + source.key).onClick(() => this.show(source))
    } else {
      Column({ space: Tokens.fine }) {
        this.heading(this.sourceName(source))
        this.note(this.amount(source.tokens) + ' · ' + (source.kind === 'other' ? tr('ci_overflow') : tr('ci_no_payload')))
      }.width('100%').padding(Tokens.inset).borderRadius(Tokens.radiusControl).backgroundColor(Colors.sheetCard)
        .id('context.unavailable.' + source.key)
    }
  }

  @Builder overview() {
    Scroll() {
      Column({ space: Tokens.inset }) {
        Column({ space: Tokens.fine }) {
          this.heading(tr('ci_estimate'))
          if (this.view.occupied > 0) this.shareBar()
          if (this.headroom()) this.note(this.headroom())
          ForEach(this.view.buckets, (b: ContextBucket, i: number) => {
            this.categoryRow(b, i)
          }, (b: ContextBucket) => b.key)
        }.width('100%').padding(Tokens.inset).borderRadius(Tokens.radiusCard).backgroundColor(Colors.sheetCard)
        this.note(this.view.reported ? tr('ci_reported') : tr('ci_loaded'))
        if (this.view.partial || this.view.limited) this.note(tr('ci_partial'))
        if (this.view.top.length > 0) {
          this.heading(tr('ci_largest'))
          ForEach(this.view.top, (s: ContextSource) => {
            this.sourceRow(s, 'top')
          }, (s: ContextSource) => s.key)
        }
      }.width('100%').alignItems(HorizontalAlign.Start).padding({ bottom: Tokens.spaceXl })
    }.width('100%').layoutWeight(1).align(Alignment.TopStart).id('context.overview')
  }

  @Builder categoryTab(index: number) {
    Button(this.name(index), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
      .fontSize(Tokens.meta).minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
      .fontWeight(this.category === index ? FontWeight.Bold : FontWeight.Medium)
      .backgroundColor(this.category === index ? Colors.selectedFilterFill : Colors.sheetCard)
      .fontColor(this.category === index ? Colors.selectedFilterInk : Colors.ink)
      .borderRadius(Tokens.radiusControl).constraintSize({ minHeight: Tokens.touch }).padding(Tokens.gap)
      .layoutWeight(1).id('context.tab.' + index).onClick(() => this.choose(index))
  }

  @Builder categoryList(bucket: ContextBucket) {
    Scroll() {
      Column({ space: Tokens.gap }) {
        this.heading(this.name(this.category) + ' · ' + this.amount(bucket.tokens))
        this.note(tr('ci_estimate'))
        if (bucket.segments.length === 0) this.note(tr('ci_empty'))
        ForEach(bucket.segments, (s: ContextSource) => {
          this.sourceRow(s, 'source')
        }, (s: ContextSource) => s.key)
      }.width('100%').alignItems(HorizontalAlign.Start).padding({ bottom: Tokens.spaceXl })
    }.layoutWeight(1).width('100%').align(Alignment.TopStart).id('context.segments.' + bucket.key)
  }

  @Builder detail() {
    Column({ space: Tokens.gap }) {
      this.heading(this.sourceName(this.selected))
      if (this.selected.kind === 'tools') {
        this.note(tr('ci_observed'))
      } else {
        this.note(this.name(this.selected.bucket) + ' · ' + tr('ci_estimate') + ' · ' + this.amount(this.selected.tokens))
      }
      if (this.clipped) this.note(tr('ci_truncated'))
      Scroll() {
        Text(this.content).fontFamily('monospace')
          .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('codeBlock')).maxFontScale(Tokens.typeMaxScale('codeBlock'))
          .fontColor(Colors.ink).wordBreak(WordBreak.BREAK_ALL).width('100%').padding(Tokens.inset)
          .id('context.preview.text')
      }.width('100%').layoutWeight(1).borderRadius(Tokens.radiusCard).backgroundColor(Colors.sheetCard)
        .align(Alignment.TopStart).id('context.preview')
      if (this.selected.lineId && this.selected.itemId) {
        Button(tr('ci_jump'), { type: ButtonType.Capsule })
          .fontSize(Tokens.body).minFontScale(Tokens.typeMinScale('buttonPrimary')).maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .backgroundColor(Colors.action).fontColor(Colors.onAction)
          .width('100%').constraintSize({ minHeight: Tokens.touch })
          .id('context.jump').onClick(() => this.onJump(this.selected))
      } else {
        this.note(tr('ci_missing'))
      }
    }.width('100%').layoutWeight(1)
  }

  build() {
    Column({ space: Tokens.gap }) {
      Row({ space: Tokens.gap }) {
        if (this.category >= 0 || this.selected.key) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.collapse).fontSize('16vp').fontColor([Colors.ink])
          }.width(Tokens.touch).height(Tokens.touch).backgroundColor(Colors.sheetCard)
            .accessibilityText(tr('back')).id('context.back').onClick(() => {
              if (this.selected.key) this.clearDetail();
              else this.choose(-1);
            })
        }
        Text(this.selected.key ? tr('ci_preview') : tr('ci_title'))
          .fontSize(Tokens.typeSize('navTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('navTitle')).maxFontScale(Tokens.typeMaxScale('navTitle'))
          .fontColor(Colors.ink).fontWeight(FontWeight.Bold).layoutWeight(1)
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.xmark')).fontSize('15vp').fontColor([Colors.ink])
        }.width(Tokens.touch).height(Tokens.touch).backgroundColor(Colors.sheetCard)
          .accessibilityText(tr('close')).id('context.close').onClick(() => this.onClose())
      }.width('100%')
      if (this.selected.key) {
        this.detail()
      } else if (this.category >= 0) {
        Row({ space: Tokens.gap }) {
          this.categoryTab(0)
          this.categoryTab(1)
        }.width('100%')
        Row({ space: Tokens.gap }) {
          this.categoryTab(2)
          this.categoryTab(3)
        }.width('100%')
        ForEach(this.view.buckets.filter((_b: ContextBucket, i: number) => i === this.category), (b: ContextBucket) => {
          this.categoryList(b)
        }, (b: ContextBucket) => b.key)
      } else {
        this.overview()
      }
    }.width('100%').height('100%').padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.page })
      .backgroundColor(Colors.sheetBackground).id('context.inspector')
  }
}
