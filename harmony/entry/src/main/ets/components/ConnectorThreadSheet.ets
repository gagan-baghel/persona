import { LengthMetrics } from '@kit.ArkUI';
import { pasteboard } from '@kit.BasicServicesKit';
import {
  computeThreadRunLayouts,
  formatThreadClockTime,
  formatThreadReference,
  isGitHubThreadKind,
  ThreadChat,
  ThreadLabel,
  ThreadMessage,
  threadMessageSummary,
  ThreadRunLayout
} from '../core/ConnectorThread';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { IconActions } from '../design/IconActions';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill, PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { InboxWorkspace } from '../models/InboxWorkspace';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { MarkdownText } from './MarkdownText';
import { OutboundSenderPicker } from './OutboundSenderPicker';

/**
 * Full connector conversation / GitHub PR & Issue thread sheet aligned with
 * `ConnectorThreadModels.swift`, `GitHubThreadView.swift`, and `ThreadComposer.swift`.
 */
@ComponentV2
export struct ConnectorThreadSheet {
  @Require @Param workspace: InboxWorkspace;
  @Param sourceTitle: string = '';
  @Event onLink: (address: string) => void = (_address: string) => {};
  @Event onClose: () => void = () => {};

  @Local private replyText: string = '';
  @Local private quotedMessage: ThreadMessage | undefined = undefined;
  @Local private env: NativeEnvironment = nativeEnvironment;

  aboutToAppear(): void {
    this.workspace.setConnectorThreadOpen(true);
    void this.workspace.loadConnectorThread();
  }

  aboutToDisappear(): void {
    this.workspace.setConnectorThreadOpen(false);
  }

  private headerTitle(): string {
    const chat = this.workspace.connectorThreadChat;
    if (chat && isGitHubThreadKind(chat.kind)) {
      return this.sourceTitle || 'GitHub';
    }
    return (chat?.name || '').trim() || this.sourceTitle || tr('connector_thread_title');
  }

  private headerSubtitle(): string {
    const chat = this.workspace.connectorThreadChat;
    if (!chat) return this.sourceTitle;
    if (isGitHubThreadKind(chat.kind)) {
      return formatThreadReference(chat.id || this.workspace.connectorThreadId());
    }
    const source = this.sourceTitle || this.workspace.connectorSourceId();
    if (chat.kind === 'group') {
      return chat.members > 0
        ? tr('connector_thread_group_members').replace('{source}', source).replace('{count}', String(chat.members))
        : tr('connector_thread_group').replace('{source}', source);
    }
    if (chat.kind === 'channel') {
      return chat.members > 0
        ? tr('connector_thread_channel_members').replace('{source}', source).replace('{count}', String(chat.members))
        : tr('connector_thread_channel').replace('{source}', source);
    }
    return source;
  }

  private gitHubStateTone(state: string): PersonaStatusTone {
    if (state === 'merged') return 'ai';
    if (state === 'closed') return 'danger';
    if (state === 'draft') return 'neutral';
    return 'unread';
  }

  private gitHubStateLabel(state: string): string {
    if (state === 'merged') return tr('connector_thread_state_merged');
    if (state === 'closed') return tr('connector_thread_state_closed');
    if (state === 'draft') return tr('connector_thread_state_draft');
    return tr('connector_thread_state_open');
  }

  private reviewDetailText(message: ThreadMessage): string {
    if (message.kind === 'review') {
      if (message.review === 'approved') return tr('connector_thread_review_approved');
      if (message.review === 'changes_requested') return tr('connector_thread_review_changes_requested');
      if (message.review === 'dismissed') return tr('connector_thread_review_dismissed');
      return tr('connector_thread_review_reviewed');
    }
    if (message.kind === 'code') return message.code?.path || '';
    return '';
  }

  private reviewTone(message: ThreadMessage): PersonaStatusTone {
    if (message.review === 'approved') return 'unread';
    if (message.review === 'changes_requested') return 'working';
    return 'neutral';
  }

  private checkTone(state: string): PersonaStatusTone {
    if (state === 'success') return 'unread';
    if (state === 'failure') return 'danger';
    if (state === 'pending') return 'working';
    return 'neutral';
  }

  private copyMessageText(message: ThreadMessage): void {
    const summary = threadMessageSummary(message);
    if (!summary) return;
    try {
      pasteboard.getSystemPasteboard().setDataSync(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, summary)
      );
      Haptics.success();
      toastCenter.success(tr('copied'));
    } catch (_) {
      Haptics.error();
      toastCenter.error(tr('failed'));
    }
  }

  private async submitReply(): Promise<void> {
    const text = this.replyText.trim();
    const senderState = this.workspace.outboundSenderState();
    if (!text || this.workspace.connectorThreadSending || this.workspace.connectorThreadWriteState === 'unknown' ||
      this.workspace.hasUncertainConnectorReply() || !senderState.canSend) return;
    const sent = await this.workspace.replyConnectorThread(text, this.quotedMessage);
    if (sent) {
      this.replyText = '';
      this.quotedMessage = undefined;
      this.workspace.setConnectorThreadReplyTo('');
      Haptics.success();
    } else {
      Haptics.error();
    }
  }

  @Builder gitHubHeaderCard(chat: ThreadChat) {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        PersonaStatusPill({
          tone: this.gitHubStateTone(chat.state),
          label: this.gitHubStateLabel(chat.state),
          showDot: true,
          identity: 'connector.thread.github.state'
        })
        Text(formatThreadReference(chat.id || this.workspace.connectorThreadId()))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      if (chat.name) {
        Text(chat.name)
          .fontSize(Tokens.typeSize('pageTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('pageTitle'))
          .maxFontScale(Tokens.typeMaxScale('pageTitle'))
          .fontWeight(600)
          .fontColor(Colors.ink)
          .width('100%')
      }

      if (chat.author && chat.author.name) {
        Text(chat.author.name)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .width('100%')
      }

      if (chat.branch && (chat.branch.head || chat.branch.base)) {
        Text(chat.branch.head + ' → ' + chat.branch.base)
          .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('codeBlock'))
          .maxFontScale(Tokens.typeMaxScale('codeBlock'))
          .fontFamily('monospace')
          .fontColor(Colors.secondary)
          .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .backgroundColor(Colors.codeSurface)
          .borderRadius(Tokens.radiusBadge)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }

      if (chat.labels.length > 0) {
        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
          ForEach(chat.labels, (label: ThreadLabel) => {
            Row() {
              PersonaStatusPill({
                tone: 'ai',
                label: label.name
              })
            }
            .margin({ right: Tokens.spaceXs, bottom: Tokens.spaceXs })
          }, (label: ThreadLabel) => label.name)
        }
        .width('100%')
      }

      if (chat.url) {
        Button(tr('connector_thread_open_github'), { type: ButtonType.Normal })
          .buttonStyle(ButtonStyleMode.TEXTUAL)
          .constraintSize({ minHeight: Tokens.controlBar })
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.link)
          .padding({ left: 0, right: Tokens.spaceS })
          .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
          .onClick(() => {
            Haptics.tap();
            this.onLink(chat.url);
          })
          .id('connector.thread.open_external')
      }
    }
    .width('100%')
    .padding(Tokens.spaceL)
    .alignItems(HorizontalAlign.Start)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: Colors.hairlineGlass,
      radius: Tokens.radiusCard
    })
  }

  @Builder gitHubDescriptionCard(chat: ThreadChat) {
    Column({ space: Tokens.spaceS }) {
      PersonaSectionLabel({ text: tr('connector_thread_description') })
      if (chat.body) {
        MarkdownText({ text: chat.body, chatReply: true, onLink: (address: string) => this.onLink(address) })
      } else {
        Text(tr('connector_thread_no_description'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .width('100%')
      }
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .alignItems(HorizontalAlign.Start)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: Colors.hairlineGlass,
      radius: Tokens.radiusCard
    })
  }

  @Builder messageActionRow(message: ThreadMessage, canReply: boolean) {
    Row({ space: Tokens.spaceS }) {
      if (canReply && !message.event) {
        Button({ type: ButtonType.Normal }) {
          Row({ space: Tokens.spaceXs }) {
            SymbolGlyph($r('sys.symbol.arrowshape_turn_up_left'))
              .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor([Colors.link])
            Text(tr('connector_thread_quote_reply'))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.link)
          }
        }
        .buttonStyle(ButtonStyleMode.TEXTUAL)
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
        .backgroundColor(Color.Transparent)
        .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
        .onClick(() => {
          Haptics.selection();
          this.quotedMessage = message;
          const isGitHub = this.workspace.connectorThreadChat ? isGitHubThreadKind(this.workspace.connectorThreadChat.kind) : false;
          this.workspace.setConnectorThreadReplyTo(isGitHub ? '' : message.id);
        })
        .id('connector.thread.quote.' + message.id)
      }

      if (threadMessageSummary(message)) {
        Button({ type: ButtonType.Normal }) {
          Row({ space: Tokens.spaceXs }) {
            SymbolGlyph(IconActions.symbol('copy'))
              .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor([Colors.secondary])
            Text(tr('copy'))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
          }
        }
        .buttonStyle(ButtonStyleMode.TEXTUAL)
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
        .backgroundColor(Color.Transparent)
        .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
        .onClick(() => this.copyMessageText(message))
        .id('connector.thread.copy.' + message.id)
      }
    }
    .alignItems(VerticalAlign.Center)
  }

  @Builder gitHubMessageEntry(message: ThreadMessage, canReply: boolean) {
    if (message.event) {
      Row({ space: Tokens.spaceS }) {
        Circle()
          .width(Tokens.spaceSm)
          .height(Tokens.spaceSm)
          .fill(Colors.secondary)
        Text((message.text || '') + (formatThreadClockTime(message.atMs) ? ' · ' + formatThreadClockTime(message.atMs) : ''))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary)
          .layoutWeight(1)
      }
      .width('100%')
      .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
      .id('connector.thread.entry.' + message.id)
    } else if (message.kind === 'check' && message.check) {
      Row({ space: Tokens.spaceS }) {
        PersonaStatusPill({
          tone: this.checkTone(message.check.state),
          label: message.check.state || 'pending',
          showDot: true
        })
        Text(message.check.name)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.ink)
          .layoutWeight(1)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        if (message.check.url) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(IconActions.symbol('open'))
              .fontSize(Tokens.symbolFont)
              .fontColor([Colors.link])
          }
          .attributeModifier(ButtonStyles.icon)
          .accessibilityText(tr('open'))
          .onClick(() => {
            if (message.check?.url) this.onLink(message.check.url);
          })
        }
      }
      .width('100%')
      .padding(Tokens.spaceM)
      .backgroundColor(Colors.sheetCard)
      .borderRadius(Tokens.radiusCard)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: Colors.hairlineGlass,
        radius: Tokens.radiusCard
      })
      .id('connector.thread.entry.' + message.id)
    } else {
      Column({ space: Tokens.spaceS }) {
        Row({ space: Tokens.spaceS }) {
          Text(message.sender.name || tr('unknown'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(600)
            .fontColor(Colors.ink)
            .layoutWeight(1)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          if (this.reviewDetailText(message)) {
            PersonaStatusPill({
              tone: this.reviewTone(message),
              label: this.reviewDetailText(message)
            })
          }
          if (formatThreadClockTime(message.atMs)) {
            Text(formatThreadClockTime(message.atMs))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary)
          }
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)

        if (message.code) {
          Column({ space: Tokens.spaceXs }) {
            Text(message.code.line > 0 ? `${message.code.path}:${message.code.line}` : message.code.path)
              .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('codeBlock'))
              .maxFontScale(Tokens.typeMaxScale('codeBlock'))
              .fontFeature(Tokens.tabularNumerals)
              .fontFamily('monospace')
              .fontColor(Colors.secondary)
              .width('100%')
            if (message.code.hunk) {
              Text(message.code.hunk)
                .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('codeBlock'))
                .maxFontScale(Tokens.typeMaxScale('codeBlock'))
                .fontFamily('monospace')
                .fontColor(Colors.ink)
                .width('100%')
            }
          }
          .width('100%')
          .padding(Tokens.spaceS)
          .backgroundColor(Colors.codeSurface)
          .borderRadius(Tokens.radiusBadge)
        }

        if (message.replyTo) {
          Column({ space: Tokens.spaceXxs }) {
            if (message.replyTo.from) {
              Text(message.replyTo.from)
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.link)
            }
            if (message.replyTo.text) {
              Text(message.replyTo.text)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
                .maxLines(2)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
          }
          .width('100%')
          .padding(Tokens.spaceS)
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
        }

        if (message.text) {
          MarkdownText({ text: message.text, chatReply: true, onLink: (address: string) => this.onLink(address) })
        }

        this.messageActionRow(message, canReply)
      }
      .width('100%')
      .padding(Tokens.spaceM)
      .alignItems(HorizontalAlign.Start)
      .backgroundColor(Colors.sheetCard)
      .borderRadius(Tokens.radiusCard)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: Colors.hairlineGlass,
        radius: Tokens.radiusCard
      })
      .id('connector.thread.entry.' + message.id)
    }
  }

  @Builder chatBubbleEntry(message: ThreadMessage, layout: ThreadRunLayout, canReply: boolean) {
    if (message.event) {
      Row() {
        Text(message.text)
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .textAlign(TextAlign.Center)
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusCapsule)
      }
      .width('100%')
      .justifyContent(FlexAlign.Center)
      .id('connector.thread.entry.' + message.id)
    } else {
      Column({ space: Tokens.spaceXxs }) {
        if (!message.mine && !layout.continues && message.sender.name) {
          Text(message.sender.name)
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.secondary)
            .padding({ left: Tokens.spaceS })
        }

        Column({ space: Tokens.spaceXs }) {
          if (message.replyTo) {
            Column({ space: Tokens.spaceXxs }) {
              if (message.replyTo.from) {
                Text(message.replyTo.from)
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(message.mine ? Colors.onAction : Colors.link)
              }
              if (message.replyTo.text) {
                Text(message.replyTo.text)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(message.mine ? Colors.onActionWash : Colors.secondary)
                  .maxLines(2)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
            }
            .width('100%')
            .padding(Tokens.spaceS)
            .backgroundColor(message.mine ? Colors.onActionWash : Colors.control)
            .borderRadius(Tokens.radiusControl)
          }

          Text(threadMessageSummary(message))
            .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyReading'))
            .maxFontScale(Tokens.typeMaxScale('bodyReading'))
            .lineSpacing(LengthMetrics.vp(4))
            .fontColor(message.mine ? Colors.onAction : Colors.ink)
            .copyOption(CopyOptions.LocalDevice)

          Row({ space: Tokens.spaceS }) {
            if (message.edited) {
              Text(tr('connector_thread_edited'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(message.mine ? Colors.onActionWash : Colors.secondary)
            }
            if (formatThreadClockTime(message.atMs)) {
              Text(formatThreadClockTime(message.atMs))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(message.mine ? Colors.onActionWash : Colors.secondary)
            }
          }
          .alignSelf(ItemAlign.End)
        }
        .constraintSize({ maxWidth: '82%' })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
        .backgroundColor(message.mine ? Colors.action : Colors.sheetCard)
        .borderRadius(Tokens.radiusBubble)
        .border({
          width: message.mine ? 0 : PhoneStyle.surfaceEdgeWidth(0.5),
          color: message.mine ? Color.Transparent : Colors.hairlineGlass,
          radius: Tokens.radiusBubble
        })

        this.messageActionRow(message, canReply)
      }
      .width('100%')
      .alignItems(message.mine ? HorizontalAlign.End : HorizontalAlign.Start)
      .id('connector.thread.entry.' + message.id)
    }
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: this.headerTitle(),
        subtitle: this.headerSubtitle(),
        closeIdentity: 'connector.thread.close',
        showDivider: true,
        onClose: () => this.onClose()
      })

      if (this.workspace.connectorThreadError) {
        Text(trError(this.workspace.connectorThreadError))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
          .width('100%')
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })
          .backgroundColor(Colors.dangerWash)
          .id('connector.thread.error')
      }

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          if (this.workspace.connectorThreadLoading && !this.workspace.connectorThreadLoaded) {
            Row() {
              LoadingProgress().width(Tokens.controlBar).height(Tokens.controlBar)
            }
            .width('100%')
            .justifyContent(FlexAlign.Center)
            .padding(Tokens.spaceXl)
          } else if (this.workspace.connectorThreadUnavailable) {
            Text(tr('connector_thread_unavailable'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
              .width('100%')
              .padding(Tokens.spaceL)
          } else {
            if (this.workspace.connectorThreadChat && isGitHubThreadKind(this.workspace.connectorThreadChat.kind)) {
              this.gitHubHeaderCard(this.workspace.connectorThreadChat)
              this.gitHubDescriptionCard(this.workspace.connectorThreadChat)
            } else if (this.workspace.connectorThreadChat) {
              Row({ space: Tokens.spaceS }) {
                PersonaStatusPill({
                  tone: 'teal',
                  label: this.headerSubtitle() || this.sourceTitle || 'Thread'
                })
              }
              .width('100%')
            }

            if (this.workspace.connectorThreadBefore) {
              Button({ type: ButtonType.Capsule }) {
                Row({ space: Tokens.spaceXs }) {
                  if (this.workspace.connectorThreadLoadingOlder) {
                    LoadingProgress().width(15).height(15).color(Colors.link)
                  }
                  Text(tr('connector_thread_show_earlier'))
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.link)
                }
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlBar })
              .backgroundColor(Colors.control)
              .enabled(!this.workspace.connectorThreadLoadingOlder)
              .onClick(() => {
                Haptics.tap();
                void this.workspace.loadOlderConnectorThread();
              })
              .id('connector.thread.older')
            }

            ForEach(
              computeThreadRunLayouts(this.workspace.connectorThreadMessages),
              (layout: ThreadRunLayout, index: number) => {
                if (this.workspace.connectorThreadChat && isGitHubThreadKind(this.workspace.connectorThreadChat.kind)) {
                  this.gitHubMessageEntry(
                    this.workspace.connectorThreadMessages[index],
                    !!this.workspace.connectorThreadChat.reply
                  )
                } else {
                  this.chatBubbleEntry(
                    this.workspace.connectorThreadMessages[index],
                    layout,
                    !!this.workspace.connectorThreadChat?.reply
                  )
                }
              },
              (layout: ThreadRunLayout, index: number) =>
                `${this.workspace.connectorThreadMessages[index]?.id || String(index)}:${layout.separates ? 1 : 0}:${layout.continues ? 1 : 0}:${layout.endsRun ? 1 : 0}`
            )
          }
        }
        .width('100%')
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceL })
        .alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.TopStart)

      if (this.workspace.connectorThreadChat && this.workspace.connectorThreadChat.reply) {
        Column({ space: Tokens.spaceS }) {
          if (this.workspace.outboundSenderState().hasOptions || this.workspace.outboundSenderState().loading || this.workspace.outboundSenderState().loadFailed) {
            OutboundSenderPicker({
              state: this.workspace.outboundSenderState(),
              forApproval: false,
              disabled: this.workspace.connectorThreadSending || this.workspace.connectorThreadWriteState === 'unknown' || this.workspace.hasUncertainConnectorReply(),
              compact: this.env.isCompactSlab,
              canRetry: true,
              identityPrefix: 'connector.thread.sender',
              onSelect: (key: string) => this.workspace.selectOutboundSender(key),
              onRetry: () => { void this.workspace.syncOutboundSenders(true); }
            })
          }

          if (this.quotedMessage) {
            Row({ space: Tokens.spaceS }) {
              Column({ space: Tokens.spaceXxs }) {
                Text(tr('connector_thread_quoting').replace('{name}', this.quotedMessage.sender.name || tr('unknown')))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.link)
                Text(threadMessageSummary(this.quotedMessage))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Button({ type: ButtonType.Circle }) {
                SymbolGlyph(IconActions.symbol('close'))
                  .fontSize(Tokens.symbolFont)
                  .fontColor([Colors.secondary])
              }
              .attributeModifier(ButtonStyles.icon)
              .accessibilityText(tr('connector_thread_cancel_quote'))
              .onClick(() => {
                Haptics.tap();
                this.quotedMessage = undefined;
                this.workspace.setConnectorThreadReplyTo('');
              })
              .id('connector.thread.quote.cancel')
            }
            .width('100%')
            .padding({ left: Tokens.spaceM, right: Tokens.spaceXs, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusControl)
            .id('connector.thread.quote.banner')
          }

          Row({ space: Tokens.spaceS }) {
            TextArea({
              text: this.replyText,
              placeholder: isGitHubThreadKind(this.workspace.connectorThreadChat.kind)
                ? tr('connector_thread_comment_placeholder')
                : tr('connector_thread_reply_placeholder')
            })
              .layoutWeight(1)
              .constraintSize({ minHeight: Tokens.controlBar, maxHeight: Tokens.inputLines })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .backgroundColor(Colors.sheetControl)
              .borderRadius(Tokens.radiusBubble)
              .enabled(!this.workspace.connectorThreadSending)
              .onChange((value: string) => { this.replyText = value; })
              .id('connector.thread.input')

            Button({ type: ButtonType.Circle }) {
              if (this.workspace.connectorThreadSending) {
                LoadingProgress().width(Tokens.symbol).height(Tokens.symbol).color(Colors.onAction)
              } else {
                SymbolGlyph(Symbols.send)
                  .fontSize(Tokens.symbolFont)
                  .fontColor([Colors.onAction])
              }
            }
            .attributeModifier(ButtonStyles.iconPrimary)
            .accessibilityText(tr('send'))
            .enabled(
              !!this.replyText.trim() &&
              !this.workspace.connectorThreadSending &&
              this.workspace.connectorThreadWriteState !== 'unknown' &&
              !this.workspace.hasUncertainConnectorReply() &&
              this.workspace.outboundSenderState().canSend
            )
            .onClick(() => { void this.submitReply(); })
            .id('connector.thread.send')
          }
          .width('100%')
          .alignItems(VerticalAlign.Bottom)
        }
        .width('100%')
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceL })
        .backgroundColor(Colors.sheetCard)
        .border({
          width: { top: Tokens.divider },
          color: Colors.hairlineGlass
        })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('connector.thread.sheet')
  }
}
