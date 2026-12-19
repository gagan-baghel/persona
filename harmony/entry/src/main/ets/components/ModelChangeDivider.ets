import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { nativeEnvironment } from '../platform/NativeEnvironment';
import type { EngineSwitchContext } from '../core/EngineSwitch';
import { replyModelName } from '../core/EngineSwitch';
import { otherEngineName } from '../core/AssistantModelSwitchLogic';
import type { ClientModel } from '../models/ClientModel';
import { CompactHandoffPanel } from './CompactHandoffPanel';

@ComponentV2
export struct ModelChangeDivider {
  @Require @Param rawFrom: string;
  @Require @Param rawTo: string;
  @Param identity: string = '';
  @Param reason: string = '';
  @Param standaloneRefusal: boolean = false;

  private fromLabel(): string {
    return replyModelName(this.rawFrom) || this.rawFrom;
  }

  private toLabel(): string {
    return replyModelName(this.rawTo) || this.rawTo;
  }

  private compactLabel(): string {
    if (this.standaloneRefusal || (!this.rawFrom && !this.rawTo && this.reason)) {
      return this.reason || tr('model_refusal_standalone_line');
    }
    const base = tr('model_change_divider')
      .replace('{from}', this.fromLabel())
      .replace('{to}', this.toLabel());
    return this.reason ? base + ' · ' + this.reason : base;
  }

  private spokenLabel(): string {
    if (this.standaloneRefusal || (!this.rawFrom && !this.rawTo && this.reason)) {
      return this.reason || tr('model_refusal_standalone_line');
    }
    const base = tr('chat_model_change')
      .replace('{from}', this.fromLabel())
      .replace('{to}', this.toLabel());
    return this.reason ? base + ' · ' + this.reason : base;
  }

  build() {
    Row({ space: Tokens.gap }) {
      Row().layoutWeight(1).constraintSize({ minWidth: Tokens.spaceL }).height(Tokens.divider).backgroundColor(Colors.divider)
      Row() {
        Text(this.compactLabel())
          .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(this.reason ? Colors.working : Colors.secondary)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .textAlign(TextAlign.Center)
      }
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
      .backgroundColor(Colors.subtle)
      .border({ width: Tokens.divider, color: Colors.divider, radius: Tokens.radiusCapsule })
      .constraintSize({ maxWidth: '82%' })
      .id(this.identity ? 'chat.model_change.pill.' + this.identity : 'chat.model_change.pill')
      Row().layoutWeight(1).constraintSize({ minWidth: Tokens.spaceL }).height(Tokens.divider).backgroundColor(Colors.divider)
    }
    .width('100%')
    .alignItems(VerticalAlign.Center)
    .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.gap })
    .accessibilityGroup(true)
    .accessibilityText(this.spokenLabel())
    .id(this.identity ? 'chat.model_change.' + this.identity : 'chat.model_change')
  }
}

@ComponentV2
export struct EngineSwitchDivider {
  @Require @Param engineSwitch: EngineSwitchContext;
  @Param identity: string = '';
  @Param model: ClientModel | undefined = undefined;
  @Param current: () => boolean = () => false;
  @Param canAct: boolean = false;
  @Local private expanded: boolean = false;

  private fromName(): string {
    return otherEngineName(this.engineSwitch.from);
  }

  private toName(): string {
    return otherEngineName(this.engineSwitch.to);
  }

  private titleText(): string {
    const from = this.engineSwitch.fromTier ? '@' + this.engineSwitch.fromTier.replace(/^@/, '') : this.fromName();
    const to = this.engineSwitch.toTier ? '@' + this.engineSwitch.toTier.replace(/^@/, '') : this.toName();
    if (this.engineSwitch.handoffId) return from + ' → ' + to;
    return tr('engine_switched_divider')
      .replace('{from}', from)
      .replace('{to}', to);
  }

  private modelLabel(): string {
    return this.engineSwitch.model && !this.engineSwitch.handoffId ? replyModelName(this.engineSwitch.model) : '';
  }

  private badgeText(): string {
    if (this.engineSwitch.handoffId) return tr('collab_handoff_label');
    return tr(this.engineSwitch.resumed ? 'engine_switched_resumed' : 'engine_switched_continued');
  }

  private hasHandoff(): boolean {
    return this.engineSwitch.text.trim().length > 0 || !!this.engineSwitch.handoffId;
  }

  @Builder pillContent() {
    Flex({
      wrap: FlexWrap.Wrap,
      alignItems: ItemAlign.Center,
      alignContent: FlexAlign.Center,
      justifyContent: FlexAlign.Center,
      space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXxs) }
    }) {
      SymbolGlyph($r('sys.symbol.arrow_left_arrow_right'))
        .fontSize('12vp')
        .fontColor([Colors.secondary])
        .accessibilityLevel('no')
      Text(this.titleText())
        .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.ink)
        .maxLines(2)
      if (this.modelLabel()) {
        Text('·')
          .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.tertiary)
        Text(this.modelLabel())
          .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .maxLines(1)
      }
      Text('·')
        .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.tertiary)
      Text(this.badgeText())
        .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .fontColor(Colors.link)
        .maxLines(1)
      if (this.hasHandoff()) {
        SymbolGlyph(this.expanded ? $r('sys.symbol.chevron_down') : $r('sys.symbol.chevron_right'))
          .fontSize('11vp')
          .fontColor([Colors.secondary])
          .accessibilityLevel('no')
      }
    }
    .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
    .backgroundColor(Colors.sheetCard)
    .border({ width: Tokens.divider, color: Colors.divider, radius: Tokens.radiusCapsule })
    .constraintSize({ maxWidth: '88%' })
  }

  build() {
    Column({ space: Tokens.gap }) {
      Row({ space: Tokens.gap }) {
        Row().layoutWeight(1).constraintSize({ minWidth: Tokens.spaceS }).height(Tokens.divider).backgroundColor(Colors.divider)
        if (this.hasHandoff()) {
          Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
            this.pillContent()
          }
          .backgroundColor(Color.Transparent)
          .padding(0)
          .constraintSize({ minHeight: Tokens.touch })
          .accessibilityText(this.titleText() + ' · ' + tr('engine_handoff_view'))
          .onClick(() => {
            Haptics.selection();
            this.expanded = !this.expanded;
          })
          .id(this.identity ? 'chat.engine_switch.' + this.identity : 'chat.engine_switch')
        } else {
          this.pillContent()
        }
        Row().layoutWeight(1).constraintSize({ minWidth: Tokens.spaceS }).height(Tokens.divider).backgroundColor(Colors.divider)
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      if (this.expanded && this.engineSwitch.handoffId && this.model && this.current()) {
        CompactHandoffPanel({ model: this.model, engineSwitch: this.engineSwitch, current: this.current, canAct: this.canAct })
      } else if (this.expanded && this.hasHandoff() && !this.engineSwitch.handoffId) {
        Column({ space: Tokens.spaceXs }) {
          Text(tr('engine_handoff_title').replace('{engine}', this.toName()))
            .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.secondary)
            .width('100%')
          Text(this.engineSwitch.text)
            .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink)
            .copyOption(CopyOptions.LocalDevice)
            .wordBreak(WordBreak.BREAK_WORD)
            .width('100%')
        }
        .width('100%')
        .padding(Tokens.inset)
        .backgroundColor(Colors.subtle)
        .border({ width: Tokens.divider, color: Colors.divider, radius: Tokens.radiusControl })
        .alignItems(HorizontalAlign.Start)
        .id(this.identity ? 'chat.engine_handoff.' + this.identity : 'chat.engine_handoff')
      }
    }
    .width('100%')
    .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.gap, bottom: Tokens.gap })
  }
}
