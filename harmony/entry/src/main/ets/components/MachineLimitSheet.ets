import { Colors } from '../design/Colors';
import { PersonaSectionLabel, PersonaSheetHeader } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import type { MachineLimitSheetModel, MachineProblem } from '../core/MachineProblems';
import {
  buildMachineLimitSheetModel,
  formatOfLimit,
  formatProblemCount,
  resolveLiveMachineProblem
} from '../core/MachineProblems';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct MachineLimitSheet {
  @Require @Param machineName: string;
  @Require @Param kind: 'processes' | 'open_files';
  @Require @Param fallbackProblem: MachineProblem;
  @Param liveSample: Record<string, Object> | undefined = undefined;
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;

  @Computed get isCompact(): boolean {
    return this.env.isCompactSlab;
  }

  @Computed get activeProblem(): MachineProblem {
    return resolveLiveMachineProblem(this.liveSample, this.kind, this.fallbackProblem);
  }

  @Computed get sheetModel(): MachineLimitSheetModel {
    return buildMachineLimitSheetModel(this.activeProblem);
  }

  private levelTint(isCritical: boolean): ResourceColor {
    return isCritical ? Colors.danger : Colors.working;
  }

  private levelAccessibilityText(m: MachineLimitSheetModel): string {
    const title = tr(m.titleKey);
    const key = m.isCritical ? 'machine_limit_critical_prefix' : 'machine_limit_warning_prefix';
    return tr(key).split('{title}').join(title);
  }

  private culpritNote(m: MachineLimitSheetModel): string {
    return tr('machine_limit_culprit')
      .split('{culprit}').join(m.culprit)
      .split('{count}').join(formatProblemCount(m.culpritCount));
  }

  private whatToDoText(m: MachineLimitSheetModel): string {
    const raw = tr(m.whatToDoKey);
    return m.hasCulprit ? raw.split('{culprit}').join(m.culprit) : raw;
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: this.machineName || tr('machine'),
        subtitle: tr(this.sheetModel.titleKey),
        closeIdentity: 'machine.limit.close',
        showDivider: true,
        onClose: () => this.onClose()
      })

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          PersonaSectionLabel({ text: tr('machine_limit_part_what') })

          Column({ space: Tokens.spaceS }) {
            Row({ space: Tokens.spaceSm }) {
              SymbolGlyph(
                this.sheetModel.isCritical
                  ? $r('sys.symbol.exclamationmark_circle_fill')
                  : $r('sys.symbol.exclamationmark_triangle_fill')
              )
                .fontSize('18vp')
                .fontColor([this.levelTint(this.sheetModel.isCritical)])
              Text(tr(this.sheetModel.titleKey))
                .fontSize(Tokens.typeSize('cardTitle', this.isCompact))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontWeight(FontWeight.Bold)
                .fontColor(Colors.ink)
                .layoutWeight(1)
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)
            .accessibilityGroup(true)
            .accessibilityText(this.levelAccessibilityText(this.sheetModel))

            Row({ space: Tokens.spaceS }) {
              Text(tr(this.sheetModel.figureLabelKey))
                .fontSize(Tokens.typeSize('secondary', this.isCompact))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.secondary)
                .layoutWeight(1)
              Text(formatOfLimit(this.sheetModel.used, this.sheetModel.limit, tr('machine_of_limit')))
                .fontSize(Tokens.typeSize('bodyUi', this.isCompact))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontFeature(Tokens.tabularNumerals)
                .fontWeight(FontWeight.Bold)
                .fontColor(Colors.ink)
                .id('machine.limit.count')
            }.width('100%').alignItems(VerticalAlign.Center)

            Progress({
              value: Math.round(this.sheetModel.share * 1000),
              total: 1000,
              type: ProgressType.Linear
            })
              .width('100%')
              .height(6)
              .style({ strokeWidth: 6 })
              .color(this.levelTint(this.sheetModel.isCritical))
              .backgroundColor(Colors.control)
              .accessibilityLevel('no')

            if (this.sheetModel.hasCulprit) {
              Text(this.culpritNote(this.sheetModel))
                .fontSize(Tokens.typeSize('secondary', this.isCompact))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.secondary)
                .width('100%')
                .id('machine.limit.culprit')
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.sheetCard)
          .borderRadius(PhoneStyle.cardRadius)
          .border({
            width: PhoneStyle.surfaceEdgeWidth(0.5),
            color: PhoneStyle.cardBorder(this.env.dark),
            radius: PhoneStyle.cardRadius
          })

          PersonaSectionLabel({ text: tr('machine_limit_part_why') })

          Column({ space: Tokens.spaceS }) {
            Text(tr(this.sheetModel.whyKey))
              .fontSize(Tokens.typeSize('secondary', this.isCompact))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
              .width('100%')
              .id('machine.limit.why')

            if (this.sheetModel.blocksNewAgents) {
              Row({ space: Tokens.spaceS }) {
                SymbolGlyph($r('sys.symbol.exclamationmark_circle_fill'))
                  .fontSize('15vp')
                  .fontColor([Colors.danger])
                  .accessibilityLevel('no')
                Text(tr(this.sheetModel.refusedKey))
                  .fontSize(Tokens.typeSize('secondary', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.danger)
                  .layoutWeight(1)
                  .id('machine.limit.refused')
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.dangerWash)
              .borderRadius(Tokens.radiusControl)
              .accessibilityGroup(true)
              .accessibilityText(tr(this.sheetModel.refusedKey))
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.sheetCard)
          .borderRadius(PhoneStyle.cardRadius)
          .border({
            width: PhoneStyle.surfaceEdgeWidth(0.5),
            color: PhoneStyle.cardBorder(this.env.dark),
            radius: PhoneStyle.cardRadius
          })

          PersonaSectionLabel({ text: tr('machine_limit_part_do') })

          Column({ space: Tokens.spaceS }) {
            Text(this.whatToDoText(this.sheetModel))
              .fontSize(Tokens.typeSize('secondary', this.isCompact))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.ink)
              .width('100%')
              .id('machine.limit.do')
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.sheetCard)
          .borderRadius(PhoneStyle.cardRadius)
          .border({
            width: PhoneStyle.surfaceEdgeWidth(0.5),
            color: PhoneStyle.cardBorder(this.env.dark),
            radius: PhoneStyle.cardRadius
          })
        }
        .width('100%')
        .alignItems(HorizontalAlign.Start)
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceM, bottom: Tokens.spaceXl })
      }
      .layoutWeight(1)
      .width('100%')
      .scrollBar(BarState.Off)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('machine.limit.' + this.sheetModel.kind)
  }
}
