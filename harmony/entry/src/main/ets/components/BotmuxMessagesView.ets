import { LengthMetrics } from '@kit.ArkUI';
import { i18n } from '@kit.LocalizationKit';
import {
  formatBotmuxTimestamp,
  isBotmuxInbound,
  needsBotmuxReplyPlaceholder
} from '../core/BotmuxPresentation';
import type {
  BotmuxDisplayMode,
  BotmuxExternalTrigger,
  BotmuxMessage
} from '../core/BotmuxPresentation';
import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { MarkdownText } from './MarkdownText';

@ComponentV2
export struct BotmuxExternalTriggerBanner {
  @Require @Param trigger: BotmuxExternalTrigger;
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Column({ space: Tokens.spaceXxs }) {
      Row({ space: Tokens.spaceS }) {
        SymbolGlyph($r('sys.symbol.exclamationmark_circle'))
          .fontSize('14vp')
          .fontColor([Colors.working])
        Text(tr('botmux_external_trigger_banner'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .wordBreak(WordBreak.BREAK_WORD)
          .layoutWeight(1)
      }.width('100%').alignItems(VerticalAlign.Top)
      if (this.trigger.reason) {
        Text(tr('botmux_external_trigger_reason').replace('{reason}', this.trigger.reason))
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .wordBreak(WordBreak.BREAK_WORD)
          .width('100%')
      }
    }
    .width('100%')
    .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
    .backgroundColor(Colors.workingWash)
    .borderRadius(Tokens.radiusControl)
    .id('botmux.external.trigger')
  }
}

@ComponentV2
export struct BotmuxModeBar {
  @Require @Param mode: BotmuxDisplayMode;
  @Event onChangeMode: (next: BotmuxDisplayMode) => void = (_next: BotmuxDisplayMode): void => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, justifyContent: FlexAlign.End, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
      Button(tr('botmux_mode_decoded'), { type: ButtonType.Capsule })
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontWeight(this.mode === 'decode' ? FontWeight.Medium : FontWeight.Normal)
        .fontColor(this.mode === 'decode' ? Colors.link : Colors.secondary)
        .backgroundColor(this.mode === 'decode' ? Colors.selection : Colors.control)
        .onClick((): void => {
          Haptics.selection();
          this.onChangeMode('decode');
        })
        .id('botmux.mode.decode')
      Button(tr('botmux_mode_original'), { type: ButtonType.Capsule })
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontWeight(this.mode === 'all' ? FontWeight.Medium : FontWeight.Normal)
        .fontColor(this.mode === 'all' ? Colors.link : Colors.secondary)
        .backgroundColor(this.mode === 'all' ? Colors.selection : Colors.control)
        .onClick((): void => {
          Haptics.selection();
          this.onChangeMode('all');
        })
        .id('botmux.mode.all')
    }
    .width('100%')
    .id('botmux.mode.bar')
  }
}

@ComponentV2
export struct BotmuxMessagesView {
  @Require @Param itemId: string;
  @Require @Param role: string;
  @Require @Param rawText: string;
  @Require @Param botmux: BotmuxMessage;
  @Param at: string | number = 0;
  @Param locale: string = '';
  @Param clipped: boolean = false;
  @Param workspaceRoot: string = '';
  @Event onReadOriginal: () => Promise<string> = async (): Promise<string> => '';
  @Event onOpenFile: (path: string) => void = (_path: string): void => {};
  @Event onLink: (url: string) => void = (_url: string): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private rawOpen: boolean = false;
  @Local private fullText: string = '';
  @Local private loadingFull: boolean = false;
  @Local private fullError: string = '';

  @Monitor('itemId')
  itemChanged(): void {
    this.resetDisclosureState();
  }

  aboutToReuse(): void {
    this.resetDisclosureState();
  }

  private resetDisclosureState(): void {
    this.rawOpen = false;
    this.fullText = '';
    this.loadingFull = false;
    this.fullError = '';
  }

  private buildTags(): string[] {
    const m = this.botmux;
    const tags: string[] = [];
    if (m.kind === 'trigger') {
      tags.push(m.source ? tr('botmux_via_source').replace('{source}', m.source) : tr('botmux_triggered'));
    } else if (m.kind === 'reply') {
      tags.push(tr(m.final ? 'botmux_final_reply' : 'botmux_sent_reply'));
    }
    if (m.sender) {
      tags.push(m.sender_type === 'bot' ? tr('botmux_bot_sender').replace('{sender}', m.sender) : m.sender);
    }
    if (m.quoted) tags.push(tr('botmux_quoted'));
    if (m.topic_context) tags.push(tr('botmux_topic_context'));
    if (m.thread) tags.push(tr('botmux_in_topic'));
    if (m.attachments > 0) tags.push(tr('botmux_attachments_count').replace('{count}', String(m.attachments)));
    for (const mention of m.mentions) {
      tags.push('@' + mention);
    }
    if (m.voice) tags.push(tr('botmux_voice'));
    if (m.truncated) tags.push(tr('botmux_truncated'));
    return tags;
  }

  private async loadRawIfClipped(): Promise<void> {
    if (!this.clipped || this.fullText || this.loadingFull) return;
    const reqItemId = this.itemId;
    this.loadingFull = true;
    this.fullError = '';
    try {
      const loaded = await this.onReadOriginal();
      if (this.itemId !== reqItemId) return;
      if (loaded) this.fullText = loaded;
    } catch (_) {
      if (this.itemId !== reqItemId) return;
      this.fullError = tr('failed');
    } finally {
      if (this.itemId === reqItemId) this.loadingFull = false;
    }
  }

  @Computed get showPlaceholder(): boolean {
    return needsBotmuxReplyPlaceholder(this.botmux);
  }

  private displayTime(): string {
    const loc = this.locale || i18n.System.getSystemLanguage();
    return formatBotmuxTimestamp(this.at, Date.now(), loc);
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      if (this.displayTime()) {
        Text(this.displayTime())
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary)
          .id('botmux.time.' + this.itemId)
      }
      if (this.buildTags().length > 0) {
        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          justifyContent: this.role === 'user' ? FlexAlign.End : FlexAlign.Start,
          space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
        }) {
          ForEach(this.buildTags(), (label: string) => {
            Text(label)
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusCapsule)
          }, (label: string, idx: number) => this.itemId + ':tag:' + String(idx) + ':' + label)
        }.width('100%')
      }

      if (this.role === 'user' || isBotmuxInbound(this.botmux)) {
        if (this.botmux.text.trim()) {
          Column() {
            MarkdownText({
              text: this.botmux.text,
              transcript: true,
              agentTranscript: true,
              ownMessage: this.role === 'user',
              fitContent: true,
              messageId: this.itemId + ':decoded',
              workspaceRoot: this.workspaceRoot,
              onOpenFile: (path: string): void => this.onOpenFile(path),
              onLink: (address: string): void => this.onLink(address)
            })
          }
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
          .backgroundColor(this.role === 'user' ? Colors.messageSurfaceOwn : Colors.surface)
          .borderRadius(Tokens.radiusBubble)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusBubble })
        }
        if (this.rawText.trim()) {
          Column({ space: Tokens.spaceXs }) {
            Button({ type: ButtonType.Normal }) {
              Row({ space: Tokens.spaceXs }) {
                Text(tr('botmux_original_disclosure'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                SymbolGlyph(Symbols.down)
                  .fontSize('11vp')
                  .fontColor([Colors.secondary])
                  .rotate({ angle: this.rawOpen ? 0 : -90 })
                  .animation(Motion.state(this.env.reduceMotion))
              }
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
            }
            .backgroundColor(Color.Transparent)
            .padding(0)
            .onClick((): void => {
              Haptics.tap();
              this.rawOpen = !this.rawOpen;
              if (this.rawOpen) void this.loadRawIfClipped();
            })
            .id('botmux.original.' + this.itemId)

            if (this.rawOpen) {
              Column({ space: Tokens.spaceXs }) {
                Text(this.fullText || this.rawText)
                  .fontFamily('monospace')
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.ink)
                  .wordBreak(WordBreak.BREAK_WORD)
                  .copyOption(CopyOptions.LocalDevice)
                  .width('100%')
                if (this.loadingFull) {
                  LoadingProgress().width(14).height(14).color(Colors.secondary)
                } else if (this.fullError) {
                  Button(tr('retry'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.link)
                    .onClick((): void => { void this.loadRawIfClipped(); })
                }
              }
              .width('100%')
              .padding(Tokens.spaceS)
              .backgroundColor(Colors.codeCanvas)
              .borderRadius(Tokens.radiusControl)
            }
          }.alignItems(this.role === 'user' ? HorizontalAlign.End : HorizontalAlign.Start)
        }
      } else if (this.showPlaceholder) {
        Text(tr('botmux_card_sent'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .id('botmux.card.sent.' + this.itemId)
      } else if (this.botmux.text.trim()) {
        MarkdownText({
          text: this.botmux.text,
          transcript: true,
          agentTranscript: true,
          messageId: this.itemId + ':botmux-reply',
          workspaceRoot: this.workspaceRoot,
          onOpenFile: (path: string): void => this.onOpenFile(path),
          onLink: (address: string): void => this.onLink(address)
        })
      }
    }
    .width('100%')
    .alignItems(this.role === 'user' ? HorizontalAlign.End : HorizontalAlign.Start)
    .id('botmux.message.' + this.itemId)
  }
}
