import {
  buildReplyCostViewModel,
  ModelListPrice,
  ReplyCostViewModel,
  ReplyModelCostShare,
  ReplyTokenSegment,
  ReplyTokenSegmentKind,
  ReplyTokenUsage
} from '../core/ChatDiagnostics';
import { TokenFormat } from '../core/TokenFormat';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

function segmentColor(kind: ReplyTokenSegmentKind): ResourceColor {
  if (kind === 'cache_read') return Colors.positive;
  if (kind === 'cache_write') return Colors.working;
  if (kind === 'output') return Colors.ai;
  return Colors.link;
}

/**
 * Shared reply cost detail sheet (`6b5acba1b6` / `ReplyUsageCard.swift`).
 * Renders identically for Agent turns ("Token value this turn") and Persona replies
 * ("Estimated at list prices"), showing per-model share bars, cache-hit ring, stacked token bar,
 * 2x2 legend, latency/model facts, and low-cache tip.
 */
@ComponentV2
export struct ReplyCostSheet {
  @Require @Param usage: ReplyTokenUsage;
  @Param isPersonaReply: boolean = false;
  @Param fallbackModel: string = '';
  @Param durationMs: number = 0;
  @Param catalogPrices: Map<string, ModelListPrice | null> = new Map();
  @Param pricesRevision: number = 0;
  @Event onClose: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  private viewModel(): ReplyCostViewModel {
    const _rev = this.pricesRevision;
    void _rev;
    return buildReplyCostViewModel(this.usage, {
      isPersonaReply: this.isPersonaReply,
      fallbackModel: this.fallbackModel,
      durationMs: this.durationMs > 0 ? this.durationMs : undefined,
      catalogPrices: this.catalogPrices
    });
  }

  private legendRows(segments: readonly ReplyTokenSegment[]): ReplyTokenSegment[][] {
    const rows: ReplyTokenSegment[][] = [];
    for (let i = 0; i < segments.length; i += 2) {
      rows.push(segments.slice(i, i + 2));
    }
    return rows;
  }

  @Builder private costHeaderCard(vm: ReplyCostViewModel) {
    Column({ space: Tokens.spaceXs }) {
      Text(tr('reply_cost_title'))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.secondary)
      if (vm.totalCostLabel) {
        Text(vm.totalCostLabel)
          .fontSize(Tokens.typeSize('metricCompact', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('metricCompact'))
          .maxFontScale(Tokens.typeMaxScale('metricCompact'))
          .fontWeight(FontWeight.Bold)
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.ink)
          .id('reply.cost.value')
        Text(tr(vm.isEstimate ? 'reply_cost_estimated' : 'reply_cost_turn_value'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .id('reply.cost.kind_note')
      } else {
        Text(tr('reply_cost_unavailable'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .id('reply.cost.unavailable')
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(Tokens.inset)
    .backgroundColor(Colors.v35Card)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCard
    })
  }

  @Builder private modelSharesCard(models: readonly ReplyModelCostShare[]) {
    Column({ space: Tokens.spaceS }) {
      Text(tr('reply_cost_by_model'))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.secondary)
      ForEach(models.slice(), (entry: ReplyModelCostShare) => {
        Column({ space: 4 }) {
          Row({ space: Tokens.spaceS }) {
            Text(entry.displayName)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)
            Text(entry.costLabel)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary)
              .maxLines(1)
          }
          .width('100%')
          Stack({ alignContent: Alignment.Start }) {
            Row()
              .width('100%')
              .height(6)
              .backgroundColor(Colors.control)
              .borderRadius(3)
            Row()
              .width(String(Math.max(4, Math.round(entry.share * 100))) + '%')
              .height(6)
              .backgroundColor(Colors.link)
              .borderRadius(3)
          }
          .width('100%')
        }
        .width('100%')
      }, (entry: ReplyModelCostShare) => entry.model + ':' + entry.costLabel)
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(Tokens.inset)
    .backgroundColor(Colors.v35Card)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCard
    })
    .id('reply.cost.models')
  }

  @Builder private tokensBreakdownCard(vm: ReplyCostViewModel) {
    Column({ space: Tokens.spaceM }) {
      Row({ space: Tokens.spaceM }) {
        if (vm.hitRatePercent !== null) {
          Stack({ alignContent: Alignment.Center }) {
            Progress({
              value: Math.min(100, Math.max(0, vm.hitRatePercent)),
              total: 100,
              type: ProgressType.Ring
            })
              .width(48)
              .height(48)
              .color(Colors.positive)
              .backgroundColor(Colors.control)
              .style({ strokeWidth: 5 })
            Text(vm.hitRateLabel || (String(vm.hitRatePercent) + '%'))
              .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('badge'))
              .maxFontScale(Tokens.typeMaxScale('badge'))
              .fontWeight(FontWeight.Bold)
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.ink)
              .maxLines(1)
          }
          .width(48)
          .height(48)
          .id('reply.cost.cache_ring')
        }
        Column({ space: 2 }) {
          Text(tr('reply_cost_tokens_total').replace('{total}', vm.formattedTotalTokens))
            .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Bold)
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.ink)
          if (vm.hitRateLabel) {
            Text(tr('reply_cost_cache_hit') + ' · ' + vm.hitRateLabel)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary)
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      if (vm.segments.length > 0) {
        Row({ space: 2 }) {
          ForEach(vm.segments.slice(), (seg: ReplyTokenSegment) => {
            Row()
              .layoutWeight(Math.max(1, Math.round(seg.share * 1000)))
              .constraintSize({ minWidth: 3 })
              .height(8)
              .backgroundColor(segmentColor(seg.kind))
              .borderRadius(3)
          }, (seg: ReplyTokenSegment) => seg.kind + ':' + String(seg.count))
        }
        .width('100%')
        .height(8)
        .id('reply.cost.token_bar')

        Column({ space: Tokens.spaceS }) {
          ForEach(this.legendRows(vm.segments), (pair: ReplyTokenSegment[], rowIdx: number) => {
            Row({ space: Tokens.spaceS }) {
              ForEach(pair, (seg: ReplyTokenSegment) => {
                Row({ space: Tokens.spaceXs }) {
                  Circle()
                    .width(8)
                    .height(8)
                    .fill(segmentColor(seg.kind))
                  Text(tr(seg.labelKey))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                    .maxLines(1)
                    .layoutWeight(1)
                  Text(TokenFormat.count(seg.count))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontFeature(Tokens.tabularNumerals)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.ink)
                    .maxLines(1)
                }
                .layoutWeight(1)
                .alignItems(VerticalAlign.Center)
              }, (seg: ReplyTokenSegment) => seg.kind)
              if (pair.length === 1) {
                Blank().layoutWeight(1)
              }
            }
            .width('100%')
          }, (pair: ReplyTokenSegment[], idx: number) => String(idx) + ':' + pair.map((s: ReplyTokenSegment) => s.kind).join(','))
        }
        .width('100%')
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(Tokens.inset)
    .backgroundColor(Colors.v35Card)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCard
    })
    .id('reply.cost.tokens')
  }

  @Builder private factsCard(vm: ReplyCostViewModel) {
    Column({ space: Tokens.spaceS }) {
      if (vm.durationLabel) {
        Row({ space: Tokens.spaceS }) {
          SymbolGlyph($r('sys.symbol.clock'))
            .fontSize('14vp')
            .fontColor([Colors.secondary])
            .accessibilityLevel('no')
          Text(tr('reply_cost_time'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .layoutWeight(1)
          Text(vm.durationLabel)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontFeature(Tokens.tabularNumerals)
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
        .id('reply.cost.duration')
      }
      if (vm.singleModelLabel || (vm.modelCosts.length < 2 && vm.modelCount > 1)) {
        Row({ space: Tokens.spaceS }) {
          SymbolGlyph(Symbols.machine)
            .fontSize('14vp')
            .fontColor([Colors.secondary])
            .accessibilityLevel('no')
          Text(tr('reply_cost_model'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .layoutWeight(1)
          Text(vm.singleModelLabel || tr('reply_cost_models_count').replace('{count}', String(vm.modelCount)))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
        .id('reply.cost.model')
      }
      if (vm.lowCache) {
        Row({ space: Tokens.spaceXs }) {
          SymbolGlyph($r('sys.symbol.exclamationmark_triangle'))
            .fontSize('14vp')
            .fontColor([Colors.working])
            .accessibilityLevel('no')
          Text(tr('reply_cost_low_cache_tip'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.working)
            .layoutWeight(1)
        }
        .width('100%')
        .padding(Tokens.spaceS)
        .backgroundColor(Colors.workingWash)
        .borderRadius(Tokens.radiusControl)
        .alignItems(VerticalAlign.Top)
        .id('reply.cost.low_cache_tip')
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(Tokens.inset)
    .backgroundColor(Colors.v35Card)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCard
    })
  }

  build() {
    Column({ space: Tokens.spaceM }) {
      Row({ space: Tokens.spaceS }) {
        Text(tr('reply_cost_title'))
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Bold)
          .fontColor(Colors.ink)
          .layoutWeight(1)
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.xmark'))
            .fontSize('15vp')
            .fontColor([Colors.ink])
        }
        .attributeModifier(ButtonStyles.icon)
        .accessibilityText(tr('close'))
        .onClick(() => {
          Haptics.tap();
          this.onClose();
        })
        .id('reply.cost.close')
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.page })
      .alignItems(VerticalAlign.Center)

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          this.costHeaderCard(this.viewModel())
          if (this.viewModel().modelCosts.length >= 2) {
            this.modelSharesCard(this.viewModel().modelCosts)
          }
          if (this.viewModel().showTokens) {
            this.tokensBreakdownCard(this.viewModel())
          }
          if (
            this.viewModel().durationLabel ||
            this.viewModel().singleModelLabel ||
            (this.viewModel().modelCosts.length < 2 && this.viewModel().modelCount > 1) ||
            this.viewModel().lowCache
          ) {
            this.factsCard(this.viewModel())
          }
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.page })
      }
      .layoutWeight(1)
      .width('100%')
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('reply.cost.sheet')
  }
}
