import { LengthMetrics, SymbolGlyphModifier } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Tokens } from '../design/Tokens';
import { tr, trError } from '../design/Strings';
import { ReplyTranslationEntry } from '../models/ReplyTranslationStore';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Haptics } from '../platform/Haptics';

export interface MessageActionChoice {
  id: string;
  label: string;
  symbol?: Resource;
  enabled: boolean;
}

interface FooterActionRow {
  action: MessageActionChoice;
  key: string;
}

export function translationActionLabel(entry: ReplyTranslationEntry | undefined): string {
  if (entry && entry.running) return tr('reply_translate_stop');
  if (entry && entry.error && !entry.visible) return tr('reply_translate');
  if (entry && entry.shown) return tr('reply_translate_show_original');
  return tr('reply_translate');
}

@Builder
export function ReplyTranslationMenuOptions(entry: ReplyTranslationEntry, reading: boolean, onRead: () => void) {
  if (entry.switchable) {
    MenuItem({
      content: tr(entry.inPlace ? 'reply_translate_mode_bilingual' : 'reply_translate_mode_translation'),
      symbolStartIcon: new SymbolGlyphModifier($r('sys.symbol.textformat'))
    }).onClick(() => entry.setMode(entry.inPlace ? 'bilingual' : 'translation')).id('chat.message.translate_mode')
  }
  if (entry.hasSpeakableText) {
    MenuItem({
      content: tr(reading ? 'reply_translate_stop_reading' : 'reply_translate_read_aloud'),
      symbolStartIcon: new SymbolGlyphModifier($r('sys.symbol.speaker_wave_2'))
    }).onClick(onRead).id('chat.message.read_translation')
  }
}

@ComponentV2
export struct ConversationMessageFooter {
  @Require @Param messageID: string;
  @Require @Param actions: MessageActionChoice[];
  @Param translation: ReplyTranslationEntry | undefined = undefined;
  @Param readingTranslation: boolean = false;
  @Param usageLabel: string = '';
  @Event onActivate: (id: string) => void = () => {};
  @Event onReadTranslation: () => void = () => {};
  @Event onRetryTranslation: () => void = () => {};
  @Local private environment: NativeEnvironment = nativeEnvironment;

  @Computed get footerRows(): FooterActionRow[] {
    return this.actions.map((action: MessageActionChoice): FooterActionRow => ({ action, key: this.actionKey(action) }));
  }

  private actionKey(action: MessageActionChoice): string {
    const key = action.id + ':' + action.label + ':' + String(action.enabled);
    switch (action.id) {
      case 'core/message.turn-usage': return key + ':' + this.usageLabel;
      case 'core/message.translate':
        return key + ':' + translationActionLabel(this.translation) +
          ':' + String(this.translation?.running) + ':' + String(this.translation?.visible);
      case 'translation-mode': return key + ':' + String(this.translation?.inPlace);
      case 'translation-read': return key + ':' + String(this.readingTranslation);
      default: return key;
    }
  }

  private translationErrorText(codeOrMessage: string): string {
    const trimmed = (codeOrMessage || '').trim();
    if (!trimmed) return tr('reply_translate_failed');
    if (!/^[a-z0-9_]+$/.test(trimmed)) return trimmed;
    if (trimmed === 'model_busy') return tr('reply_translate_busy');
    if (trimmed === 'model_quota') return tr('reply_translate_quota');
    if (trimmed === 'model_refused') return tr('reply_translate_refused');
    if (trimmed === 'translation_gone') return tr('reply_translate_gone');
    if (trimmed === 'translation_failed') return tr('reply_translate_failed');
    const mapped = trError(trimmed);
    return mapped !== trimmed && mapped !== tr('failed') ? mapped : tr('reply_translate_failed');
  }
  @Builder translationModeMenu() {
    Menu() {
      MenuItem({ content: tr('reply_translate_mode_bilingual') })
        .selected(this.translation?.inPlace !== true)
        .selectIcon(true)
        .onClick(() => {
          Haptics.selection();
          this.translation?.setMode('bilingual');
        })
        .id('chat.translate.mode.bilingual')
      MenuItem({ content: tr('reply_translate_mode_translation') })
        .selected(this.translation?.inPlace === true)
        .selectIcon(true)
        .onClick(() => {
          Haptics.selection();
          this.translation?.setMode('translation');
        })
        .id('chat.translate.mode.translation')
    }
  }
  @Builder footerLabel(label: string, color: ResourceColor, weight: FontWeight = FontWeight.Normal) {
    Text(label).fontSize(Tokens.typeSize('label', this.environment.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('label')).maxFontScale(Tokens.typeMaxScale('label'))
      .fontColor(color).fontWeight(weight).maxLines(1)
  }
  @Builder messageShortcut(action: MessageActionChoice) {
    Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
      this.footerLabel(action.label, Colors.secondary)
    }.attributeModifier(ButtonStyles.quiet).constraintSize({ minHeight: Tokens.touch })
      .accessibilityText(action.label)
      .enabled(action.enabled)
      .onClick(() => this.onActivate(action.id))
      .id('chat.message.shortcut.' + action.id + '.' + this.messageID)
  }
  build() {
    Column({ space: Tokens.fine }) {
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
        ForEach(this.footerRows, (row: FooterActionRow) => {
          if (row.action.id === 'core/message.translate') {
            Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
              Row({ space: Tokens.spaceXs }) {
                if (this.translation && this.translation.running) LoadingProgress().width(13).height(13).color(Colors.secondary)
                else SymbolGlyph($r('sys.symbol.translate')).fontSize('13vp').fontColor([this.translation && this.translation.visible ? Colors.link : Colors.secondary]).accessibilityLevel('no')
                this.footerLabel(translationActionLabel(this.translation), this.translation && this.translation.visible && !this.translation.running ? Colors.link : Colors.secondary)
              }.padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                .backgroundColor(this.translation && (this.translation.running || this.translation.visible) ? Colors.selection : Colors.control).borderRadius(Tokens.radiusCapsule)
            }.constraintSize({ minHeight: Tokens.controlBar }).responseRegion(ButtonStyles.barTouchRegion(Tokens.controlBar))
              .backgroundColor(Color.Transparent).padding(0).accessibilityText(translationActionLabel(this.translation))
              .onClick(() => this.onActivate(row.action.id)).id('chat.translate.' + this.messageID)
          } else if (row.action.id === 'translation-mode' && this.translation) {
            Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
              Row({ space: 3 }) {
                this.footerLabel(tr(this.translation.inPlace ? 'reply_translate_mode_translation' : 'reply_translate_mode_bilingual'), Colors.secondary)
                SymbolGlyph($r('sys.symbol.chevron_down')).fontSize('11vp').fontColor([Colors.secondary]).accessibilityLevel('no')
              }.padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                .backgroundColor(Colors.control).borderRadius(Tokens.radiusCapsule)
            }.constraintSize({ minHeight: Tokens.controlBar }).responseRegion(ButtonStyles.barTouchRegion(Tokens.controlBar))
              .backgroundColor(Color.Transparent).padding(0).accessibilityText(tr('reply_translate_mode_menu'))
              .bindMenu(this.translationModeMenu).id('chat.translate.mode.' + this.messageID)
          } else if (row.action.id === 'translation-read' && this.translation) {
            Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
              Row({ space: Tokens.spaceXs }) {
                SymbolGlyph($r('sys.symbol.speaker_wave_2')).fontSize('13vp').fontColor([this.readingTranslation ? Colors.link : Colors.secondary]).accessibilityLevel('no')
                this.footerLabel(tr(this.readingTranslation ? 'reply_translate_stop_reading' : 'reply_translate_read_aloud'), this.readingTranslation ? Colors.link : Colors.secondary)
              }.padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                .backgroundColor(this.readingTranslation ? Colors.selection : Colors.control).borderRadius(Tokens.radiusCapsule)
            }.constraintSize({ minHeight: Tokens.controlBar }).backgroundColor(Color.Transparent).padding(0)
              .accessibilityText(tr(this.readingTranslation ? 'reply_translate_stop_reading' : 'reply_translate_read_aloud'))
              .onClick(() => this.onReadTranslation()).id('chat.translate.read.' + this.messageID)
          } else if (row.action.id === 'core/message.turn-usage') {
            Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
              Text(this.usageLabel).fontSize(Tokens.typeSize('label', this.environment.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label')).maxFontScale(Tokens.typeMaxScale('label'))
                .fontFeature(Tokens.tabularNumerals).fontColor(Colors.secondary)
                .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
                .backgroundColor(Colors.control).borderRadius(Tokens.radiusCapsule).maxLines(1)
            }.constraintSize({ minHeight: Tokens.controlBar }).responseRegion(ButtonStyles.touchRegion(Tokens.touch))
              .backgroundColor(Color.Transparent).padding(0).accessibilityText(this.usageLabel + ' · ' + tr('reply_cost_title'))
              .onClick(() => this.onActivate(row.action.id)).id('chat.reply.usage.' + this.messageID)
          } else {
            this.messageShortcut(row.action)
          }
        }, (row: FooterActionRow) => row.key)
      }.width('100%')
      if (this.translation && this.translation.notice) {
        Text(this.translationErrorText(this.translation.notice)).fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.secondary)
          .width('100%').id('chat.translate.notice.' + this.messageID)
      }
      if (this.translation && this.translation.shown && this.translation.nothingToTranslate) {
        Text(tr('reply_translate_nothing')).fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.secondary)
          .width('100%').id('chat.translate.nothing.' + this.messageID)
      }
      if (this.translation && this.translation.error) {
        Row({ space: Tokens.spaceS }) {
          Text(this.translationErrorText(this.translation.error))
            .fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
            .layoutWeight(1)
          Button(tr('retry'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
            .fontSize(Tokens.typeSize('label', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.link)
            .constraintSize({ minHeight: Tokens.controlBar })
            .accessibilityText(tr('retry'))
            .onClick(() => this.onRetryTranslation())
            .id('chat.translate.retry.' + this.messageID)
        }.width('100%').alignItems(VerticalAlign.Center).id('chat.translate.error.' + this.messageID)
      }
    }.width('100%').alignItems(HorizontalAlign.Start).padding({ top: Tokens.spaceM })
  }
}
