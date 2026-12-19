import { IconActions } from '../design/IconActions';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { common } from '@kit.AbilityKit';
import { ComposeListItemV2, ContentItemV2 } from '@kit.ArkUI';
import { ClientModel } from '../models/ClientModel';
import { Decision, ResourceRow } from '../models/Wire';
import { DeviceFeatures, DevicePermissionRow, DeviceVoiceLine, DeviceVoiceRun, deviceFeatures } from '../models/DeviceFeatures';
import { InteractionDecisionForm } from './InteractionDecisionForm';
import { SpeechSetupSheet } from './SpeechSetupSheet';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { clipboardOfferWatcher, NativeClipboardOfferWatcher } from '../platform/NativeClipboardOffer';
import { PostPairingNetworkSheet } from './PostPairingNetworkSheet';
import { Symbols } from '../design/Symbols';
import { Haptics } from '../platform/Haptics';

@ComponentV2
export struct DevicePage {
  @Require @Param model: ClientModel;
  @Param page: string = 'phone';
  @Param active: boolean = true;
  @Event onLeave: (owner: ClientModel) => void = (_owner: ClientModel): void => {};
  @Event onLink: (address: string) => void = () => {};
  @Event onScopedLink?: (address: string, manager: string) => void;
  @Event onOpenVoiceSettings: (page: string, row: ResourceRow) => void = (_page: string, _row: ResourceRow): void => {};
  @Local device: DeviceFeatures = deviceFeatures;
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private clipboardOffer: NativeClipboardOfferWatcher = clipboardOfferWatcher;
  @Local private paneWidth: number = 0;
  @Local private networkSheetOpen: boolean = false;
  @Local private speechSetupOpen: boolean = false;

  private isCompact(): boolean {
    return this.env.isCompactSlab || Tokens.isCompactWidth(this.paneWidth);
  }

  private bindOwner(): void {
    if (!this.active) return;
    const host = this.getUIContext().getHostContext();
    if (host) {
      this.device.bind(this.model, host as common.UIAbilityContext, (title: string, message: string,
        approve: () => void, deny: () => void) => {
        this.getUIContext().showAlertDialog({
          title: title,
          message: message,
          primaryButton: { value: tr('cancel'), action: deny },
          secondaryButton: { value: tr('confirm'), action: approve }
        });
      });
    } else {
      this.device.status = 'permission_unavailable';
    }
    this.model.watchDecisions(this.page === 'voice');
  }

  aboutToAppear(): void {
    this.bindOwner();
    try { this.clipboardOffer.initialize(this.getUIContext().getHostContext()).catch(() => {}); } catch (_) {}
  }

  @Monitor('active') visibilityChanged(): void {
    if (this.active) this.bindOwner();
    else { this.model.watchDecisions(false); if (this.device.boundTo(this.model)) { this.onLeave(this.model); } }
  }

  aboutToDisappear(): void {
    this.model.watchDecisions(false);
    if (this.device.boundTo(this.model)) { this.onLeave(this.model); }
  }

  @Monitor('page') pageChanged(): void {
    this.model.watchDecisions(this.page === 'voice');
  }
  @Monitor('model.profile') profileChanged(): void {
    this.device.context(); this.model.watchDecisions(this.page === 'voice');
  }
  @Monitor('model.selected') targetChanged(): void {
    this.device.context(); this.model.watchDecisions(this.page === 'voice');
  }

  @Builder accessRow(row: DevicePermissionRow) {
    ListItem() {
      Row({ space: Tokens.gap }) {
        ComposeListItemV2({ contentItemV2: new ContentItemV2({ primaryText: tr(row.label) }) }).layoutWeight(1)
        Text(tr('permission_' + row.status))
          .fontSize(Tokens.typeSize('caption', this.isCompact()))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor($r('sys.color.font_secondary'))
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .constraintSize({ maxWidth: '40%' })
        if (row.canRequest()) {
          Button({ type: ButtonType.Circle }) { if (IconActions.busy(row.status === 'denied' ? 'open_settings' : 'allow')) LoadingProgress().width(Tokens.symbol).height(Tokens.symbol).color(Colors.link); else SymbolGlyph(IconActions.symbol(row.status === 'denied' ? 'open_settings' : 'allow')).fontSize(Tokens.symbolFont).fontColor([IconActions.color(row.status === 'denied' ? 'open_settings' : 'allow', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr(row.status === 'denied' ? 'open_settings' : 'allow')).bindTips(tr(row.status === 'denied' ? 'open_settings' : 'allow')).onClick(() => this.device.requestAccess(row.id)).id('device.permission.' + row.id)
        }
      }.width('100%').constraintSize({ minHeight: Tokens.touch }).padding({ right: Tokens.page }).alignItems(VerticalAlign.Center)
    }.width('100%')
  }

  @Builder voiceRunRow(run: DeviceVoiceRun) {
    ListItem() {
      Column({ space: Tokens.fine }) {
        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
          Text(run.task || tr('voice'))
            .fontSize(Tokens.typeSize('bodyUi', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.isCompact()))
            .fontWeight(FontWeight.Medium)
            .flexGrow(1)
            .margin({ right: Tokens.gap })
          Text(tr('voice_run_' + run.state))
            .fontSize(Tokens.typeSize('caption', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor($r('sys.color.font_secondary'))
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }.width('100%')
        if (run.code) Text(run.code)
          .fontSize(Tokens.typeSize('codeBlock', this.isCompact()))
          .minFontScale(Tokens.typeMinScale('codeBlock'))
          .maxFontScale(Tokens.typeMaxScale('codeBlock'))
          .lineHeight(Tokens.typeLineHeightVp('codeBlock', this.env.fontScale, this.isCompact()))
          .fontFamily('monospace')
          .fontFeature(Tokens.tabularNumerals)
          .fontColor($r('sys.color.font_secondary'))
          .width('100%')
        if (run.message) Text(run.message)
          .fontSize(Tokens.typeSize('secondary', this.isCompact()))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
          .width('100%')
        if (run.draft) {
          Text(tr('voice_run_unsent_draft'))
            .fontSize(Tokens.typeSize('caption', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.isCompact()))
            .fontColor($r('sys.color.font_secondary'))
            .width('100%')
          Text(run.draft)
            .fontSize(Tokens.typeSize('bodyReading', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('bodyReading'))
            .maxFontScale(Tokens.typeMaxScale('bodyReading'))
            .lineHeight(Tokens.typeLineHeightVp('bodyReading', this.env.fontScale, this.isCompact()))
            .width('100%')
        }
      }.alignItems(HorizontalAlign.Start)
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: Tokens.inset }).width('100%')
    }.id('voice.run.' + run.id)
  }

  @Builder pendingDecision(request: Decision) {
    ListItem() {
      InteractionDecisionForm({ model: this.model, request: request, onLink: (address: string) => this.onLink(address),
        onScopedLink: (address: string, manager: string) => { if (this.onScopedLink) { this.onScopedLink(address, manager); } else { this.onLink(address); } } })
    }.id('voice.decision.' + request.id)
  }

  @Builder phoneContent() {
    Column() {
      List() {
        ListItem() {
          Column({ space: Tokens.fine }) {
            Text(tr('status'))
              .fontSize(Tokens.typeSize('bodyUi', this.isCompact()))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .width('100%')
            Text(tr(this.device.status === 'connected' ? 'phone_tools_connected' : 'phone_tools_offline') +
              ' · ' + String(this.device.toolCount) + ' ' + tr('phone_tools_registered'))
              .fontSize(Tokens.typeSize('secondary', this.isCompact()))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor($r('sys.color.font_secondary'))
              .width('100%')
          }
          .alignItems(HorizontalAlign.Start)
          .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: Tokens.inset })
          .constraintSize({ minHeight: Tokens.touch })
          .width('100%')
        }
        ForEach(this.device.permissionRows(), (row: DevicePermissionRow) => {
          this.accessRow(row)
        }, (row: DevicePermissionRow) => row.id)
        ListItem() {
          Row({ space: Tokens.gap }) {
            Column({ space: 2 }) {
              Text(tr('clipboard_offer_setting_title'))
                .fontSize(Tokens.typeSize('bodyUi', this.isCompact()))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
              Text(tr('clipboard_offer_setting_subtitle'))
                .fontSize(Tokens.typeSize('caption', this.isCompact()))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor($r('sys.color.font_secondary'))
            }.layoutWeight(1).alignItems(HorizontalAlign.Start)
            Toggle({ type: ToggleType.Switch, isOn: this.clipboardOffer.enabled })
              .selectedColor(Colors.action)
              .onChange((isOn: boolean) => {
                if (isOn !== this.clipboardOffer.enabled) {
                  let ctx: common.Context | undefined = undefined;
                  try { ctx = this.getUIContext().getHostContext(); } catch (_) {}
                  this.clipboardOffer.setEnabled(ctx, isOn).catch(() => {});
                }
              })
              .id('device.clipboard_offer.toggle')
          }
          .width('100%')
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: Tokens.inset })
          .alignItems(VerticalAlign.Center)
        }.width('100%')
        ListItem() {
          Button({ type: ButtonType.Normal }) {
            Row({ space: Tokens.gap }) {
              SymbolGlyph($r('sys.symbol.qrcode')).fontSize('18vp').fontColor([Colors.link])
              Column({ space: 2 }) {
                Text(tr('net_pair_title'))
                  .fontSize(Tokens.typeSize('bodyUi', this.isCompact()))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                Text(tr('net_pair_entry_subtitle'))
                  .fontSize(Tokens.typeSize('caption', this.isCompact()))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor($r('sys.color.font_secondary'))
              }.layoutWeight(1).alignItems(HorizontalAlign.Start)
              SymbolGlyph(Symbols.expand).fontSize('13vp').fontColor([Colors.tertiary])
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.touch })
            .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: Tokens.inset })
            .alignItems(VerticalAlign.Center)
          }
          .width('100%')
          .padding(0)
          .backgroundColor(Color.Transparent)
          .onClick(() => { Haptics.selection(); this.networkSheetOpen = true; })
          .id('device.post_pairing_network')
        }.width('100%')
      }.width('100%').height('100%').padding({ bottom: Tokens.listTail })
    }.width('100%').height('100%')
  }

  @Builder voiceContent() {
    List() {
      ListItem() {
        Column({ space: Tokens.gap }) {
          Text(tr(this.device.voiceStatus))
            .fontSize(Tokens.typeSize('bodyUi', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.isCompact()))
            .width('100%')
          if (this.device.voiceActive) {
            Text((this.model.selected.title || this.model.selected.id))
              .fontSize(Tokens.typeSize('secondary', this.isCompact()))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor($r('sys.color.font_secondary'))
              .width('100%')
            Row({ space: Tokens.gap }) {
              Button({ type: ButtonType.Circle }) { if (IconActions.busy(this.device.voiceMuted ? 'voice_unmute' : 'voice_mute')) LoadingProgress().width(Tokens.symbol).height(Tokens.symbol).color(Colors.link); else SymbolGlyph(IconActions.symbol(this.device.voiceMuted ? 'voice_unmute' : 'voice_mute')).fontSize(Tokens.symbolFont).fontColor([IconActions.color(this.device.voiceMuted ? 'voice_unmute' : 'voice_mute', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr(this.device.voiceMuted ? 'voice_unmute' : 'voice_mute')).bindTips(tr(this.device.voiceMuted ? 'voice_unmute' : 'voice_mute')).onClick(() => this.device.setVoiceMuted(!this.device.voiceMuted)).id('voice.mute')
              Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('voice_interrupt')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('voice_interrupt', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('voice_interrupt')).bindTips(tr('voice_interrupt')).onClick(() => this.device.interrupt()).id('voice.interrupt')
              Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('voice_end')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('voice_end', false)]) }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('voice_end')).bindTips(tr('voice_end'))
                .onClick(() => this.device.endVoice().catch(() => undefined)).id('voice.end')
            }.width('100%')
          } else {
            Button({ type: ButtonType.Circle }) { SymbolGlyph(IconActions.symbol('voice_start')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('voice_start', true)]) }.attributeModifier(ButtonStyles.iconPrimary).accessibilityText(tr('voice_start')).bindTips(tr('voice_start')).enabled(this.device.canStartVoice() || (!this.model.demo && !!this.device.voiceCallsOffer))
              .onClick(() => {
                if (!this.device.canStartVoice() && !this.model.demo && this.device.voiceCallsOffer) {
                  Haptics.tap();
                  this.speechSetupOpen = true;
                  return;
                }
                this.device.startVoice().catch(() => undefined);
              }).id('voice.start')
          }
        }.alignItems(HorizontalAlign.Start).padding(Tokens.page).width('100%')
      }
      if (this.device.voiceToolLabel) ListItem() {
        Text(this.device.voiceToolLabel)
          .fontSize(Tokens.typeSize('secondary', this.isCompact()))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
          .fontFeature(Tokens.tabularNumerals)
          .width('100%')
          .padding(Tokens.page)
      }
      if (this.device.voiceNotice) {
        ListItem() {
          Text(this.device.voiceNotice)
            .fontSize(Tokens.typeSize('secondary', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
            .width('100%')
            .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: Tokens.inset })
        }.id('voice.notice')
      }
      if ((this.device.voiceStatus === 'voice_needs_setup' || !!this.device.voiceNotice) &&
        !this.device.canStartVoice() && !this.model.demo && this.device.voiceCallsOffer) {
        ListItem() {
          Button(tr('speech_setup_button').replace('{service}', this.device.voiceCallsOffer.name), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.action)
            .fontColor(Colors.onAction)
            .fontSize(Tokens.typeSize('caption', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .onClick(() => {
              Haptics.tap();
              this.speechSetupOpen = true;
            })
            .id('voice.speech_setup')
        }.padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.inset })
      } else if ((this.device.voiceStatus === 'voice_needs_setup' || !!this.device.voiceNotice) &&
        this.device.voiceSettingsDestination()) {
        ListItem() {
          Button(tr('open_settings'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.selection)
            .fontColor(Colors.link)
            .fontSize(Tokens.typeSize('caption', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .onClick(() => {
              Haptics.tap();
              const target = this.device.voiceSettingsDestination();
              if (target) this.onOpenVoiceSettings(target.page, target.row);
            })
            .id('voice.open_settings')
        }.padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.inset })
      }
      if (this.model.decision) this.pendingDecision(this.model.decision)
      ForEach(this.device.voiceRuns, (run: DeviceVoiceRun) => {
        this.voiceRunRow(run)
      }, (run: DeviceVoiceRun) => run.id)
      ForEach(this.device.voiceCaptions, (line: DeviceVoiceLine) => {
        ListItem() {
          Column({ space: Tokens.fine }) {
            Text(tr(line.role === 'user' ? 'voice_you' : 'voice_assistant'))
              .fontSize(Tokens.typeSize('caption', this.isCompact()))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.isCompact()))
              .fontColor($r('sys.color.font_secondary'))
              .width('100%')
            Text(line.text)
              .fontSize(Tokens.typeSize('bodyReading', this.isCompact()))
              .minFontScale(Tokens.typeMinScale('bodyReading'))
              .maxFontScale(Tokens.typeMaxScale('bodyReading'))
              .lineHeight(Tokens.typeLineHeightVp('bodyReading', this.env.fontScale, this.isCompact()))
              .fontFeature(Tokens.tabularNumerals)
              .width('100%')
          }.alignItems(HorizontalAlign.Start).padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: Tokens.inset }).width('100%')
        }.id('voice.caption.' + line.id)
      }, (line: DeviceVoiceLine) => line.id)
      if (this.device.voiceActive && !this.device.voiceCaptions.length) {
        ListItem() {
          Text(tr('voice_transcript_empty'))
            .fontSize(Tokens.typeSize('secondary', this.isCompact()))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact()))
            .fontColor($r('sys.color.font_secondary'))
            .padding(Tokens.page)
            .width('100%')
        }
      }
    }.width('100%').height('100%').padding({ bottom: Tokens.listTail })
  }

  @Builder networkSheetBuilder() {
    PostPairingNetworkSheet({
      model: this.model,
      onClose: () => { this.networkSheetOpen = false; }
    })
  }

  @Builder speechSetupSheetBuilder() {
    if (this.device.voiceCallsOffer) {
      SpeechSetupSheet({
        offer: this.device.voiceCallsOffer,
        onSubmit: async (key: string): Promise<void> => {
          await this.device.submitCallsSpeechSetup(key);
        },
        onDone: () => {
          this.speechSetupOpen = false;
        },
        onClose: () => {
          this.speechSetupOpen = false;
        },
        onOpenUrl: (address: string) => {
          this.onLink(address);
        }
      })
    }
  }

  build() {
    Column() {
      if (this.page === 'voice') this.voiceContent()
      else this.phoneContent()
      Column().width(0).height(0)
        .bindSheet($$this.networkSheetOpen, this.networkSheetBuilder(), {
          height: SheetSize.LARGE,
          showClose: false,
          backgroundColor: Colors.sheetBackground
        })
      Column().width(0).height(0)
        .bindSheet($$this.speechSetupOpen, this.speechSetupSheetBuilder(), {
          height: SheetSize.LARGE,
          preferType: SheetType.CENTER,
          dragBar: true,
          showClose: false,
          backgroundColor: Colors.sheetBackground,
          onDisappear: () => { this.speechSetupOpen = false; }
        })
    }.width('100%').height('100%')
      .onAreaChange((_old: Area, area: Area) => {
        const w = Number(area.width);
        if (Number.isFinite(w) && w > 0 && Math.abs(w - this.paneWidth) > 0.5) this.paneWidth = w;
      })
  }
}
