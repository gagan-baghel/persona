import { Colors } from '../design/Colors';
import { Tokens } from '../design/Tokens';
import { PhoneStyle } from '../design/PhoneStyle';
import { PhoneOutlineIcon } from '../design/PhoneOutlineIcon';
import { tr } from '../design/Strings';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { isPairingAddress } from '../core/WireCompatibility';
import { PhonePairPreview } from './PhonePairPreview';

@ComponentV2
export struct PhonePairingForm {
  @Param password: boolean = false;
  @Param manual: boolean = false;
  @Param address: string = '';
  @Param code: string = '';
  @Param error: string = '';
  @Param busy: boolean = false;
  @Param accessExpanded: boolean = false;
  @Param accessID: string = '';
  @Param accessSecret: string = '';
  @Param sshLabel: string = '';
  @Param sshPolicy: string = '';
  @Event onAddress: (value: string) => void = () => {};
  @Event onCode: (value: string) => void = () => {};
  @Event onPassword: (value: boolean) => void = () => {};
  @Event onManual: () => void = () => {};
  @Event onSystemScan: () => void = () => {};
  @Event onPhoto: () => void = () => {};
  @Event onScanned: (value: string) => void = () => {};
  @Event onAccessExpanded: (expanded: boolean) => void = () => {};
  @Event onAccessID: (value: string) => void = () => {};
  @Event onAccessSecret: (value: string) => void = () => {};
  @Event onSsh: () => void = () => {};
  @Event onClose: () => void = () => {};
  @Event onConnect: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  private typeMetric(regular: number, large: number): number {
    return PhoneStyle.formSize(regular, large, this.env.fontScale);
  }

  private tint(): ResourceColor {
    return Colors.needsMark;
  }

  private ready(): boolean {
    return !this.busy && !!this.address.trim() &&
      (this.password || !!this.code.trim() || isPairingAddress(this.address.trim()));
  }

  @Builder
  header() {
    Stack() {
      Text(tr('phone_pair_title'))
        .fontSize(Tokens.typeSize('navTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('navTitle'))
        .maxFontScale(Tokens.typeMaxScale('navTitle'))
        .fontWeight(600)
        .fontColor(Colors.ink).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
      Row() {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.xmark')).fontSize(Tokens.cappedFontVp('navTitle', this.env.fontScale, this.env.isCompactSlab)).fontColor([Colors.ink])
        }.width(44).height(44).backgroundColor(Colors.sheetControl)
          .border({ width: 0.5, color: Colors.pairControlRim }).accessibilityText(tr('close'))
          .onClick(() => this.onClose()).id('pair.close')
        Blank()
        Stack() {
          Button(tr('connect'), { type: ButtonType.Capsule }).constraintSize({ minHeight: Tokens.controlBar }).padding({ left: 16, right: 16, top: 8, bottom: 8 })
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .fontWeight(600)
            .fontColor(this.ready() ? Color.White : $r('app.color.project_card_secondary'))
            .backgroundColor(Color.Transparent).enabled(this.ready())
            .onClick(() => this.onConnect()).id('pair.verify')
        }.borderRadius(22).backgroundColor(this.ready() ? this.tint() : Colors.sheetControl)
          .border({ width: 0.5, color: Colors.pairControlRim })
      }.width('100%')
    }.width('100%').constraintSize({ minHeight: 76 }).padding({ left: 16, right: 16, top: 8, bottom: 8 })
  }

  @Builder
  segment(isPassword: boolean) {
    Button(tr(isPassword ? 'phone_pair_password' : 'phone_pair_token'), { type: ButtonType.Capsule })
      .layoutWeight(1).constraintSize({ minHeight: 32 }).padding({ left: 6, right: 6, top: 5, bottom: 5 })
      .responseRegion({ x: 0, y: -6, width: '100%', height: Tokens.controlBar })
      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption'))
      .maxFontScale(Tokens.typeMaxScale('caption'))
      .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
      .fontWeight(this.password === isPassword ? 600 : 400).fontColor(Colors.ink)
      .backgroundColor(this.password === isPassword ? Colors.pairSegmentActive : Color.Transparent)
      .accessibilitySelected(this.password === isPassword)
      .onClick(() => this.onPassword(isPassword)).id(isPassword ? 'pair.mode.password' : 'pair.mode.token')
  }

  @Builder
  method() {
    Column() {
      Row() {
        this.segment(true)
        this.segment(false)
      }.constraintSize({ minHeight: 32 }).borderRadius(16).backgroundColor(Colors.pairSegmentTrack)
    }.width('100%').padding({ left: 20, right: 20, top: 15, bottom: 14 })
      .borderRadius(24).backgroundColor(Colors.sheetCard)
      .margin({ bottom: 18 })
  }

  @Builder
  sectionHeading(value: string) {
    Text(value)
      .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('bodyUi'))
      .maxFontScale(Tokens.typeMaxScale('bodyUi'))
      .fontWeight(FontWeight.Medium)
      .fontColor($r('app.color.project_card_secondary')).constraintSize({ minHeight: this.typeMetric(40.33, 47.67) })
      .width('100%').padding({ left: 20, right: 20, top: 6, bottom: 6 }).textAlign(TextAlign.Start)
  }

  @Builder
  footer(value: string) {
    Text(value)
      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption'))
      .maxFontScale(Tokens.typeMaxScale('caption'))
      .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
      .fontColor($r('app.color.project_card_secondary')).width('100%')
      .padding({ left: 20, right: 20, top: this.typeMetric(6.5, 7.5), bottom: this.typeMetric(7.17, 7.5) })
  }

  @Builder
  rowSymbol(identity: string, symbol: Resource) {
    Stack() {
      if (identity === 'pair.ssh') {
        PhoneOutlineIcon({ name: 'networkShield', iconScale: this.typeMetric(22, 28) / 25, color: this.tint() })
      } else if (identity === 'pair.other') {
        Row({ space: this.typeMetric(3, 4) }) {
          ForEach([0, 1, 2], (_dot: number) => {
            Circle().width(this.typeMetric(3.3, 4.3)).height(this.typeMetric(3.3, 4.3)).fill(this.tint())
          }, (index: number) => String(index))
        }
      } else {
        SymbolGlyph(symbol).fontSize(this.typeMetric(22, 28) + 'vp').fontColor([this.tint()])
      }
    }.width(this.typeMetric(28, 35)).accessibilityLevel('no')
  }

  @Builder
  actionRow(title: string, symbol: Resource, id: string, action: () => void) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: 12 }) {
        this.rowSymbol(id, symbol)
        Text(title)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(this.tint()).maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis }).layoutWeight(1)
      }.width('100%')
    }.width('100%').constraintSize({ minHeight: this.typeMetric(52.33, 59.33) }).padding({ left: 20, right: 20, top: 8, bottom: 8 })
      .borderRadius(20).backgroundColor(Colors.sheetCard).enabled(!this.busy)
      .accessibilityText(title).onClick(action).id(id)
  }

  @Builder
  settingsRow(title: string, symbol: Resource, key: string, trailing: string, expanded: boolean, tap: () => void) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: 12 }) {
        this.rowSymbol(key, symbol)
        Text(title)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .fontColor(Colors.ink).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).layoutWeight(1)
        if (trailing) {
          Text(trailing)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.secondary)
            .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).constraintSize({ maxWidth: '33%' })
        }
        SymbolGlyph(expanded ? $r('sys.symbol.chevron_down') : $r('sys.symbol.chevron_right')).fontSize(this.typeMetric(12, 15) + 'vp')
          .fontColor([Colors.secondary]).accessibilityLevel('no')
      }.width('100%')
    }.constraintSize({ minHeight: this.typeMetric(52.33, 59.33) }).width('100%').padding({ left: 20, right: 20, top: 8, bottom: 8 }).backgroundColor(Color.Transparent)
      .accessibilityText(trailing ? title + ' ' + trailing : title).onClick(tap).id(key)
  }

  @Builder
  accessSection() {
    Column() {
      Column() {
        this.settingsRow(tr('phone_pair_access'), $r('sys.symbol.person_shield'), 'pair.access', '', this.accessExpanded,
          () => this.onAccessExpanded(!this.accessExpanded))
        if (this.accessExpanded) {
          Divider().color($r('app.color.persona_divider')).margin({ left: 20, right: 20 })
          TextInput({ text: this.accessID, placeholder: tr('phone_pair_access_id') })
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .constraintSize({ minHeight: this.typeMetric(52, 60) }).padding({ left: 20, right: 20 })
            .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) }).placeholderColor($r('app.color.project_card_tertiary'))
            .backgroundColor(Color.Transparent).onChange((value: string) => this.onAccessID(value)).id('pair.access.id')
          Divider().color($r('app.color.persona_divider')).margin({ left: 20, right: 20 })
          TextInput({ text: this.accessSecret, placeholder: tr('phone_pair_access_secret') })
            .type(InputType.Password).showPasswordIcon(false)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) }).placeholderColor($r('app.color.project_card_tertiary'))
            .constraintSize({ minHeight: this.typeMetric(52, 60) }).padding({ left: 20, right: 20 }).backgroundColor(Color.Transparent)
            .onChange((value: string) => this.onAccessSecret(value)).id('pair.access.secret')
        }
      }.width('100%').borderRadius(20).clip(true).backgroundColor(Colors.sheetCard)
      this.footer(tr('phone_pair_access_info'))
    }.margin({ top: 17.67 })
  }

  @Builder
  sshSection() {
    Column() {
      Column() {
        this.settingsRow(tr('phone_pair_ssh'), $r('sys.symbol.key'), 'pair.ssh', this.sshLabel, false, () => this.onSsh())
      }.width('100%').borderRadius(20).clip(true).backgroundColor(Colors.sheetCard)
      this.footer(tr(!this.sshLabel ? 'phone_pair_ssh_info' : this.sshPolicy === 'fallback' ? 'phone_pair_ssh_fallback_parent' :
        this.sshPolicy === 'always' ? 'phone_pair_ssh_always_parent' : 'phone_pair_ssh_configured'))
    }.margin({ top: 17.67 })
  }

  @Builder
  addressFields() {
    Column() {
      this.sectionHeading(tr(this.password ? 'phone_pair_password' : 'phone_pair_manual'))
      Column() {
        TextInput({ text: this.address, placeholder: tr(this.password ? 'phone_pair_https' : 'phone_pair_address') })
          .type(InputType.URL)
          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .constraintSize({ minHeight: this.typeMetric(52.16, 59.16) }).padding(0)
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) }).placeholderColor($r('app.color.project_card_tertiary'))
          .backgroundColor(Color.Transparent).onChange((value: string) => this.onAddress(value)).id('pair.address')
        if (!this.password) {
          Divider().color($r('app.color.persona_divider'))
          TextInput({ text: this.code, placeholder: tr('phone_pair_code') })
            .type(InputType.Password).showPasswordIcon(false)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) }).placeholderColor($r('app.color.project_card_tertiary'))
            .constraintSize({ minHeight: this.typeMetric(52.16, 59.16) }).padding(0).backgroundColor(Color.Transparent)
            .onChange((value: string) => this.onCode(value)).id('pair.code')
        }
      }.padding({ left: 20, right: 20 }).width('100%').borderRadius(20).backgroundColor(Colors.sheetCard)
      if (this.password) { this.footer(tr('phone_pair_password_info')) }
    }.width('100%').margin({ bottom: this.password ? 0 : 17.67 })
  }

  build() {
    Column() {
      this.header()
      Scroll() {
        Column() {
          this.method()
          if (this.error) {
            Row({ space: 10 }) {
              SymbolGlyph($r('sys.symbol.exclamationmark_circle_fill'))
                .fontSize('18vp')
                .fontColor([Colors.danger])
                .accessibilityLevel('no')
              Text(this.error)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.danger)
                .layoutWeight(1)
            }
            .width('100%')
            .padding({ left: 16, right: 16, top: 12, bottom: 12 })
            .margin({ bottom: 16 })
            .borderRadius(16)
            .backgroundColor(Colors.dangerWash)
            .alignItems(VerticalAlign.Center)
            .id('pair.error')
          }
          if (this.password || this.manual) {
            this.addressFields()
            if (!this.password) {
              this.sshSection()
              Column() {
                this.sectionHeading(tr('phone_pair_command'))
                Text('personad hub pair')
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontFamily('monospace')
                  .textSelectable(TextSelectableMode.SELECTABLE_UNFOCUSABLE).fontColor(Colors.ink)
                  .padding({ left: 20, right: 20, top: 12, bottom: 12 }).width('100%').constraintSize({ minHeight: this.typeMetric(52.33, 59.33) })
                  .borderRadius(20).backgroundColor(Colors.sheetCard).id('pair.command')
                this.footer(tr('phone_pair_command_info'))
              }
            }
          } else {
            PhonePairPreview({ active: !this.busy, onCode: (value: string) => this.onScanned(value) })
            Column({ space: 12 }) {
              this.actionRow(tr('phone_pair_system_scan'), $r('sys.symbol.qrcode'), 'pair.systemScan', () => this.onSystemScan())
              this.actionRow(tr('phone_pair_photo'), $r('sys.symbol.picture_on_square'), 'pair.choosePhoto', () => this.onPhoto())
            }.margin({ top: 17.67, bottom: 18 })
            Column() {
              this.actionRow(tr('welcome_action_other'), $r('sys.symbol.ellipsis_circle'), 'pair.other', () => this.onManual())
              this.footer(tr('phone_pair_other_info'))
            }.margin({ top: 17.67 })
          }
          if (!this.password) { this.accessSection() }
        }.width('100%').padding({ left: 16, right: 16, top: 29, bottom: 32 })
      }.width('100%').layoutWeight(1).align(Alignment.Top).scrollBar(BarState.Auto)
    }.width('100%').height('100%').backgroundColor(Colors.sheetBackground)
  }
}
