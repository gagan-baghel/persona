import { IconActions } from '../design/IconActions';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { ChatMessage, ResourceRow, Wire } from '../models/Wire';
import { ClientModel } from '../models/ClientModel';
import { Colors } from '../design/Colors';
import { Symbols } from '../design/Symbols';
import { ButtonStyles } from '../design/Controls';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';

function mentionChipTitle(ref: Record<string, Object>): string {
  const title = Wire.text(ref, 'title');
  return Wire.text(ref, 'direction_id') ? tr('mention_direction_chip').replace('{title}', () => title) : title;
}

function mentionChipKey(ref: Record<string, Object>, index: number): string {
  return JSON.stringify([Wire.text(ref, 'kind'), Wire.text(ref, 'direction_id'), Wire.text(ref, 'manager'),
    Wire.text(ref, 'url'), Wire.text(ref, 'title'), Wire.text(ref, 'cwd'), Wire.text(ref, 'branch'), index]);
}

@ComponentV2
export struct MentionDraftChips {
  @Require @Param model: ClientModel;
  @Param sending: boolean = false;
  @Local private environment: NativeEnvironment = nativeEnvironment;

  build() {
    Column({ space: Tokens.gap }) {
      ForEach(this.model.draftMentionContexts(), (ref: Record<string, Object>, index: number) => {
        Row({ space: Tokens.gap }) {
          SymbolGlyph(Wire.text(ref, 'direction_id') ? Symbols.spaces : Wire.text(ref, 'kind') === 'workspace' ? Symbols.apps : Symbols.agents)
            .fontSize(Tokens.cappedFontVp('caption', this.environment.fontScale, this.environment.isCompactSlab))
            .fontColor([Wire.text(ref, 'kind') === 'workspace' ? Colors.ai : Colors.teal])
          Text(mentionChipTitle(ref))
            .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(IconActions.symbol('remove')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('remove', false)])
          }
          .attributeModifier(ButtonStyles.icon)
          .accessibilityText(tr('mention_remove_reference').replace('{title}', () => mentionChipTitle(ref)))
          .id('chat.context.remove.' + String(index))
          .bindTips(tr('remove'))
          .enabled(!this.sending)
          .onClick(() => this.model.removeMentionContext(ref))
        }
        .width('100%')
        .padding({ left: Tokens.inset, right: Tokens.fine, top: 3, bottom: 3 })
        .backgroundColor(this.model.style === 'beautiful' ? Colors.beautifulControl : Colors.control)
        .borderRadius(Tokens.inset)
        .id('chat.context.mention.' + String(index))
      }, (ref: Record<string, Object>, index: number) => mentionChipKey(ref, index))
    }.width('100%').visibility(this.model.draftMentionContexts().length ? Visibility.Visible : Visibility.None)
  }
}

@ComponentV2
export struct MentionHistorySources {
  @Require @Param model: ClientModel;
  @Require @Param message: ChatMessage;
  @Param active: boolean = true;
  @Event onOpen: (row: ResourceRow) => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  private open(ref: Record<string, Object>): void {
    if (!this.active || this.message.ownerTarget !== this.model.target()) return;
    const target = this.model.directionMentionTarget(ref);
    if (target) this.onOpen(target);
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      ForEach(this.model.sentDirectionReferences(this.message), (ref: Record<string, Object>, index: number) => {
        Button(mentionChipTitle(ref))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.link).backgroundColor(Colors.control)
          .constraintSize({ minHeight: Tokens.touch, maxWidth: '100%' })
          .enabled(this.active && !!this.model.directionMentionTarget(ref))
          .onClick(() => this.open(ref)).id('chat.source.direction.' + String(index))
      }, (ref: Record<string, Object>, index: number) => mentionChipKey(ref, index))
      if (this.model.sentOtherSourceTitle(this.message)) {
        Text(this.model.sentOtherSourceTitle(this.message))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary).width('100%')
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }
}
