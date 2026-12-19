import { LengthMetrics } from '@kit.ArkUI';
import { trimScheduleTag } from '../core/ScheduleTags';
import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ManagementModel } from '../models/ManagementModel';
import { nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct ScheduleTagBadges {
  @Require @Param tags: string[];

  build() {
    Flex({
      wrap: FlexWrap.Wrap,
      space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
    }) {
      ForEach(this.tags, (tag: string) => {
        Text(tag)
          .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.link)
          .wordBreak(WordBreak.BREAK_ALL)
          .constraintSize({ maxWidth: '100%' })
          .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs, left: Tokens.spaceS, right: Tokens.spaceS })
          .backgroundColor(Colors.selection)
          .borderRadius(Tokens.radiusControl)
      }, (tag: string) => tag)
    }.width('100%')
  }
}

@ComponentV2
export struct ScheduleTagFilter {
  @Require @Param management: ManagementModel;

  @Builder
  private option(tag: string) {
    Button({ type: ButtonType.Capsule, buttonStyle: ButtonStyleMode.TEXTUAL }) {
      Text(tag || tr('schedule_tags_all'))
        .fontSize(Tokens.typeSize('buttonSecondary', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('buttonSecondary'))
        .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
        .fontColor(this.management.scheduleTag === tag ? Colors.selectedFilterInk : Colors.ink)
        .fontWeight(this.management.scheduleTag === tag ? FontWeight.Medium : FontWeight.Regular)
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
    }
    .backgroundColor(this.management.scheduleTag === tag ? Colors.selectedFilterFill : Colors.surface)
    .padding({ left: Tokens.inset, right: Tokens.inset })
    .constraintSize({ minHeight: Tokens.touch, minWidth: Tokens.touch, maxWidth: 236 })
    .accessibilitySelected(this.management.scheduleTag === tag)
    .accessibilityText(tag || tr('schedule_tags_all'))
    .onClick(() => this.management.selectScheduleTag(tag))
    .id(tag ? 'schedule.tags.option' : 'schedule.tags.all')
  }

  build() {
    Row({ space: Tokens.spaceS }) {
      this.option('')
      Scroll() {
        Row({ space: Tokens.spaceS }) {
          ForEach(this.management.scheduleTagOptions, (tag: string) => {
            this.option(tag)
          }, (tag: string) => tag)
        }
      }.scrollable(ScrollDirection.Horizontal).scrollBar(BarState.Off).layoutWeight(1)
    }.width('100%')
  }
}

@ComponentV2
export struct ScheduleTagEditor {
  @Require @Param management: ManagementModel;

  build() {
    Column({ space: Tokens.spaceS }) {
      Text(tr('tags'))
        .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontColor(Colors.ink)
      if (this.management.scheduleDraft.tags.length) {
        Flex({
          wrap: FlexWrap.Wrap,
          space: { main: LengthMetrics.vp(Tokens.spaceSm), cross: LengthMetrics.vp(Tokens.spaceSm) }
        }) {
          ForEach(this.management.scheduleDraft.tags, (tag: string) => {
            Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
              Row({ space: Tokens.spaceSm }) {
                Text(tag)
                  .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.link)
                  .wordBreak(WordBreak.BREAK_ALL)
                  .flexShrink(1)
                SymbolGlyph($r('sys.symbol.xmark')).fontSize('12vp').fontColor([Colors.link]).accessibilityLevel('no')
              }
            }
            .padding({ left: Tokens.inset, right: Tokens.inset, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.selection)
            .borderRadius(Tokens.radiusControl)
            .constraintSize({ minHeight: Tokens.touch, maxWidth: '100%' })
            .enabled(!this.management.saving)
            .accessibilityText(tr('remove') + ' ' + tag)
            .onClick(() => this.management.scheduleDraft.removeTag(tag))
            .id('schedule.tags.remove')
          }, (tag: string) => tag)
        }.width('100%')
      }
      Row({ space: Tokens.gap }) {
        TextInput({ text: this.management.scheduleDraft.tagInput, placeholder: tr('schedule_tag_input') })
          .layoutWeight(1)
          .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', nativeEnvironment.fontScale, nativeEnvironment.isCompactSlab) })
          .constraintSize({ minHeight: Tokens.controlTouch })
          .enabled(!this.management.saving)
          .accessibilityText(tr('schedule_tag_input'))
          .onChange((value: string) => this.management.changeSchedule('tagInput', value))
          .onSubmit(() => { if (!this.management.saving) this.management.scheduleDraft.addTag(); })
          .id('schedule.tags.input')
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(Symbols.plus).fontSize(Tokens.symbolFont).fontColor([Colors.link])
        }
        .width(Tokens.touch)
        .height(Tokens.touch)
        .backgroundColor(Colors.selection)
        .enabled(!this.management.saving && !!trimScheduleTag(this.management.scheduleDraft.tagInput) &&
          !this.management.scheduleDraft.tagError())
        .accessibilityText(tr('schedule_tag_add'))
        .onClick(() => this.management.scheduleDraft.addTag())
        .id('schedule.tags.add')
      }.width('100%')
      if (this.management.scheduleDraft.tagError()) {
        Text(tr(this.management.scheduleDraft.tagError()))
          .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
          .id('schedule.tags.error')
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }
}
