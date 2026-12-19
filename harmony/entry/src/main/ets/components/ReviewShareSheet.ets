import { common } from '@kit.AbilityKit';
import { uniformTypeDescriptor } from '@kit.ArkData';
import { pasteboard } from '@kit.BasicServicesKit';
import { systemShare } from '@kit.ShareKit';
import {
  REVIEW_EXPIRY_PRESETS_HOURS,
  canSubmitReviewCreate,
  defaultReviewTitle,
  extractLocalReviewAssetRefs,
  extractReviewTokenPath,
  isSafeExternalReviewUrl,
  validateReviewPasscode
} from '../core/ReviewShares';
import type { ReviewCreateResult, ReviewShareDraft } from '../core/ReviewShares';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import type { ClientModel } from '../models/ClientModel';
import { ReviewCenterStore, reviewCenterStore } from '../models/ReviewCenterStore';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { MarkdownText } from './MarkdownText';

@ComponentV2
export struct ReviewShareSheet {
  @Require @Param model: ClientModel;
  @Param store: ReviewCenterStore = reviewCenterStore;
  @Require @Param draft: ReviewShareDraft;
  @Param existingReviewId: string = '';
  @Event onClose: () => void = () => {};
  @Event onCreated: (result: ReviewCreateResult) => void = (_result: ReviewCreateResult): void => {};
  @Event onOpenReviewCenter: (snapshotId: string) => void = (_snapshotId: string): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private titleInput: string = '';
  @Local private passcodeInput: string = '';
  @Local private revealPasscode: boolean = false;
  @Local private expiresInHours: number = 168;
  @Local private confirmed: boolean = false;
  @Local private created: ReviewCreateResult | undefined = undefined;
  @Local private createdPasscode: string = '';
  @Local private revealCreatedPasscode: boolean = false;
  @Local private localAssetCount: number = 0;

  private alive: boolean = false;
  private releaseStore: (() => void) | undefined = undefined;

  aboutToAppear(): void {
    this.alive = true;
    this.releaseStore = this.store.attach(this.model);
    this.store.clearLastCreated();
    this.titleInput = (this.draft.title || '').trim() || defaultReviewTitle(this.draft.source_item_id || '', '');
    this.passcodeInput = '';
    this.revealPasscode = false;
    this.expiresInHours = 168;
    this.confirmed = false;
    this.created = undefined;
    this.createdPasscode = '';
    this.revealCreatedPasscode = false;
    this.localAssetCount = extractLocalReviewAssetRefs(this.draft.markdown).length;
  }

  aboutToDisappear(): void {
    this.alive = false;
    if (this.releaseStore) {
      this.releaseStore();
      this.releaseStore = undefined;
    }
  }

  @Monitor('model', 'model.connected', 'model.profile')
  syncReviewStore(): void {
    this.store.configure(this.model);
  }

  private expiryLabelKey(hours: number): string {
    if (hours === 24) return 'review_share_expiry_24h';
    if (hours === 72) return 'review_share_expiry_3d';
    if (hours === 168) return 'review_share_expiry_7d';
    if (hours === 720) return 'review_share_expiry_30d';
    return 'review_share_expiry_never';
  }

  private previewMarkdown(): string {
    const raw = (this.draft.markdown || '').trim();
    if (raw.length <= 1200) return raw;
    return raw.slice(0, 1200) + '\n\n…';
  }

  private copyPlainText(value: string, toastKey: string): void {
    const clean = (value || '').trim();
    if (!clean) return;
    try {
      pasteboard.getSystemPasteboard().setData(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, clean)
      ).then(() => {
        if (!this.alive) return;
        Haptics.success();
        toastCenter.success(tr(toastKey));
      }).catch(() => {});
    } catch (_) {}
  }

  private async shareLinkViaSystem(url: string): Promise<void> {
    const clean = (url || '').trim();
    if (!clean || !this.alive) return;
    const context = this.getUIContext().getHostContext() as common.UIAbilityContext | undefined;
    if (!context) {
      this.copyPlainText(clean, 'review_share_link_copied');
      return;
    }
    try {
      const record: systemShare.SharedRecord = {
        utd: uniformTypeDescriptor.UniformDataType.PLAIN_TEXT,
        content: clean
      };
      await new systemShare.ShareController(new systemShare.SharedData(record)).show(context, {});
      if (this.alive) Haptics.success();
    } catch (_) {
      if (this.alive) this.copyPlainText(clean, 'review_share_link_copied');
    }
  }

  private openExternalUrl(rawUrl: string): void {
    if (!isSafeExternalReviewUrl(rawUrl)) return;
    const host = this.getUIContext().getHostContext() as common.UIAbilityContext | undefined;
    host?.openLink(rawUrl).catch(() => {});
  }

  private async submit(): Promise<void> {
    if (this.store.mutating || !this.alive) return;
    const snapshotPasscode = this.passcodeInput;
    const result = await this.store.createShare(
      this.titleInput,
      this.draft,
      snapshotPasscode,
      this.expiresInHours,
      this.confirmed,
      this.model
    );
    if (!this.alive) return;
    if (result) {
      this.created = result;
      this.createdPasscode = snapshotPasscode;
      this.revealCreatedPasscode = false;
      Haptics.success();
      this.onCreated(result);
    }
  }

  @Builder createdView(result: ReviewCreateResult) {
    Column({ space: Tokens.spaceM }) {
      Column({ space: Tokens.spaceS }) {
        Row({ space: Tokens.spaceS }) {
          PersonaStatusPill({
            tone: 'unread',
            label: tr('review_share_status_active'),
            symbol: $r('sys.symbol.checkmark'),
            identity: 'review_share.created.status'
          })
          Text(result.review.title)
            .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(600)
            .fontColor(Colors.ink)
            .layoutWeight(1)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }.width('100%').alignItems(VerticalAlign.Center)

        Text(tr('review_share_link_created_once'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.needs)
          .width('100%')

        if (extractReviewTokenPath(result.public_url)) {
          Text(extractReviewTokenPath(result.public_url))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontFamily('monospace')
            .fontColor(Colors.link)
            .width('100%')
            .id('review_share.created.token_path')
        }

        Text(result.public_url)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFamily('monospace')
          .fontColor(Colors.ink)
          .copyOption(CopyOptions.LocalDevice)
          .wordBreak(WordBreak.BREAK_ALL)
          .width('100%')
          .padding(Tokens.spaceM)
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusControl)
          .id('review_share.created.url')

        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
          Button({ type: ButtonType.Capsule }) {
            Row({ space: Tokens.spaceXs }) {
              SymbolGlyph($r('sys.symbol.doc_text_on_doc_text')).fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab)).fontColor([Colors.onAction]).accessibilityLevel('no')
              Text(tr('review_share_copy_link'))
                .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.onAction)
            }
          }
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
          .backgroundColor(Colors.action)
          .margin({ right: Tokens.spaceS, bottom: Tokens.spaceS })
          .accessibilityText(tr('review_share_copy_link'))
          .onClick(() => this.copyPlainText(result.public_url, 'review_share_link_copied'))
          .id('review_share.created.copy')

          Button({ type: ButtonType.Capsule }) {
            Row({ space: Tokens.spaceXs }) {
              SymbolGlyph($r('sys.symbol.share')).fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab)).fontColor([Colors.link]).accessibilityLevel('no')
              Text(tr('review_share_system_share'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.link)
            }
          }
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .backgroundColor(Colors.control)
          .margin({ right: Tokens.spaceS, bottom: Tokens.spaceS })
          .accessibilityText(tr('review_share_system_share'))
          .onClick(() => { void this.shareLinkViaSystem(result.public_url); })
          .id('review_share.created.system_share')

          if (isSafeExternalReviewUrl(result.public_url)) {
            Button({ type: ButtonType.Capsule }) {
              Row({ space: Tokens.spaceXs }) {
                SymbolGlyph($r('sys.symbol.arrow_up_right')).fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab)).fontColor([Colors.link]).accessibilityLevel('no')
                Text(tr('review_share_open_link'))
                  .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.link)
              }
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .margin({ bottom: Tokens.spaceS })
            .accessibilityText(tr('review_share_open_link'))
            .onClick(() => this.openExternalUrl(result.public_url))
            .id('review_share.created.open')
          }
        }.width('100%')
      }
      .width('100%')
      .padding(Tokens.spaceL)
      .backgroundColor(Colors.surface)
      .borderRadius(Tokens.radiusCard)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCard })

      if (this.createdPasscode) {
        Column({ space: Tokens.spaceS }) {
          PersonaSectionLabel({ text: tr('review_share_passcode_label') })
          Row({ space: Tokens.spaceS }) {
            Text(this.revealCreatedPasscode ? this.createdPasscode : '••••••••')
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontFamily('monospace')
              .fontColor(Colors.ink)
              .layoutWeight(1)
              .copyOption(this.revealCreatedPasscode ? CopyOptions.LocalDevice : CopyOptions.None)
            Button({ type: ButtonType.Capsule }) {
              Text(tr(this.revealCreatedPasscode ? 'review_share_passcode_hide' : 'review_share_passcode_reveal'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.link)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .accessibilityText(tr(this.revealCreatedPasscode ? 'review_share_passcode_hide' : 'review_share_passcode_reveal'))
            .onClick(() => { this.revealCreatedPasscode = !this.revealCreatedPasscode; })
            .id('review_share.created.passcode_reveal')

            Button({ type: ButtonType.Capsule }) {
              Text(tr('review_share_passcode_copy'))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .fontColor(Colors.link)
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(Colors.control)
            .accessibilityText(tr('review_share_passcode_copy'))
            .onClick(() => this.copyPlainText(this.createdPasscode, 'review_share_passcode_copied'))
            .id('review_share.created.passcode_copy')
          }.width('100%').alignItems(VerticalAlign.Center)
        }
        .width('100%')
        .padding(Tokens.spaceL)
        .backgroundColor(Colors.surface)
        .borderRadius(Tokens.radiusCard)
      }

      Button({ type: ButtonType.Capsule }) {
        Text(tr('review_share_manage_invites_cta'))
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.link)
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.touch })
      .backgroundColor(Colors.control)
      .accessibilityText(tr('review_share_manage_invites_cta'))
      .onClick(() => {
        const id = result.review.id;
        this.onClose();
        this.onOpenReviewCenter(id);
      })
      .id('review_share.created.manage')
    }.width('100%')
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('review_share_sheet_title'),
        closeIdentity: 'review_share.close',
        onClose: (): void => this.onClose(),
        showDivider: true
      })

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          if (this.created) {
            this.createdView(this.created)
          } else {
            if (this.existingReviewId) {
              Row({ space: Tokens.spaceS }) {
                SymbolGlyph($r('sys.symbol.text_bubble_left_2')).fontSize(Tokens.cappedFontVp('cardTitle', this.env.fontScale, this.env.isCompactSlab)).fontColor([Colors.link]).accessibilityLevel('no')
                Text(tr('review_center_manage_reviews'))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.link)
                  .layoutWeight(1)
                SymbolGlyph($r('sys.symbol.chevron_right')).fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab)).fontColor([Colors.secondary]).accessibilityLevel('no')
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.touch })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .backgroundColor(Colors.surface)
              .borderRadius(Tokens.radiusCard)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCard })
              .accessibilityText(tr('review_center_manage_reviews'))
              .onClick(() => {
                const targetId = this.existingReviewId;
                this.onClose();
                this.onOpenReviewCenter(targetId);
              })
              .id('review_share.existing.manage')
            }

            Column({ space: Tokens.spaceXs }) {
              PersonaSectionLabel({ text: tr('review_share_title_label') })
              TextInput({ text: this.titleInput, placeholder: tr('review_share_title_placeholder') })
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
                .backgroundColor(Colors.surface)
                .borderRadius(Tokens.radiusControl)
                .constraintSize({ minHeight: Tokens.touch })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .onChange((val: string) => { this.titleInput = val; })
                .id('review_share.title')
            }.width('100%').alignItems(HorizontalAlign.Start)

            Column({ space: Tokens.spaceXs }) {
              PersonaSectionLabel({ text: tr('review_share_expiry_label') })
              Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
                ForEach(REVIEW_EXPIRY_PRESETS_HOURS.slice(), (hours: number) => {
                  Button({ type: ButtonType.Capsule }) {
                    Text(tr(this.expiryLabelKey(hours)))
                      .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                      .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.expiresInHours === hours ? Colors.selectedFilterInk : Colors.ink)
                  }
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(this.expiresInHours === hours ? Colors.selectedFilterFill : Colors.surface)
                  .margin({ right: Tokens.spaceS, bottom: Tokens.spaceS })
                  .accessibilityText(tr(this.expiryLabelKey(hours)))
                  .onClick(() => {
                    Haptics.tap();
                    this.expiresInHours = hours;
                  })
                  .id('review_share.expiry.' + String(hours))
                }, (hours: number) => String(hours))
              }.width('100%')
            }.width('100%').alignItems(HorizontalAlign.Start)

            Column({ space: Tokens.spaceXs }) {
              PersonaSectionLabel({ text: tr('review_share_passcode_label') })
              Row({ space: Tokens.spaceS }) {
                TextInput({ text: this.passcodeInput, placeholder: tr('review_share_passcode_placeholder') })
                  .type(this.revealPasscode ? InputType.Normal : InputType.Password)
                  .showPasswordIcon(false)
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontColor(Colors.ink)
                  .backgroundColor(Colors.surface)
                  .borderRadius(Tokens.radiusControl)
                  .constraintSize({ minHeight: Tokens.touch })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .layoutWeight(1)
                  .onChange((val: string) => { this.passcodeInput = val; })
                  .id('review_share.passcode')

                Button({ type: ButtonType.Capsule }) {
                  Text(tr(this.revealPasscode ? 'review_share_passcode_hide' : 'review_share_passcode_reveal'))
                    .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                    .fontColor(Colors.link)
                }
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .backgroundColor(Colors.surface)
                .accessibilityText(tr(this.revealPasscode ? 'review_share_passcode_hide' : 'review_share_passcode_reveal'))
                .onClick(() => { this.revealPasscode = !this.revealPasscode; })
                .id('review_share.passcode.toggle')
              }.width('100%').alignItems(VerticalAlign.Center)

              if (this.passcodeInput.length > 0 && !validateReviewPasscode(this.passcodeInput)) {
                Text(tr('review_share_passcode_hint'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.danger)
                  .width('100%')
              }
            }.width('100%').alignItems(HorizontalAlign.Start)

            if (this.localAssetCount > 0) {
              Row({ space: Tokens.spaceS }) {
                SymbolGlyph($r('sys.symbol.link')).fontSize(Tokens.cappedFontVp('secondary', this.env.fontScale, this.env.isCompactSlab)).fontColor([Colors.secondary]).accessibilityLevel('no')
                Text(tr('review_share_assets_detected').replace('{count}', String(this.localAssetCount)))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.secondary)
                  .layoutWeight(1)
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.surface)
              .borderRadius(Tokens.radiusControl)
            }

            Column({ space: Tokens.spaceXs }) {
              PersonaSectionLabel({ text: tr('review_share_preview_label') })
              Column() {
                MarkdownText({
                  text: this.previewMarkdown(),
                  chatReply: true,
                  compactHeadings: true,
                  onLink: (url: string) => this.openExternalUrl(url)
                })
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.surface)
              .borderRadius(Tokens.radiusCard)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCard })
            }.width('100%').alignItems(HorizontalAlign.Start)

            Row({ space: Tokens.spaceM }) {
              Checkbox({ name: 'review_share_confirm' })
                .select(this.confirmed)
                .selectedColor(Colors.action)
                .onChange((checked: boolean) => { this.confirmed = checked; })
                .id('review_share.confirm_checkbox')
              Text(tr('review_share_confirm_label'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.ink)
                .layoutWeight(1)
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.touch })
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.surface)
            .borderRadius(Tokens.radiusControl)
            .alignItems(VerticalAlign.Center)
            .accessibilityText(tr('review_share_confirm_label'))
            .onClick(() => {
              Haptics.tap();
              this.confirmed = !this.confirmed;
            })
            .id('review_share.confirm')

            if (this.store.mutationError) {
              Text(tr(this.store.mutationError))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.danger)
                .width('100%')
            }

            Button(tr(this.store.mutating ? 'review_share_creating_cta' : 'review_share_create_cta'), { type: ButtonType.Capsule })
              .attributeModifier(ButtonStyles.primaryFor(this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .width('100%')
              .accessibilityText(tr(this.store.mutating ? 'review_share_creating_cta' : 'review_share_create_cta'))
              .enabled(!this.store.mutating && canSubmitReviewCreate({
                title: this.titleInput,
                markdown: this.draft.markdown,
                passcode: this.passcodeInput,
                confirmed: this.confirmed
              }))
              .onClick(() => { void this.submit(); })
              .id('review_share.submit')
          }
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceM, bottom: Tokens.spaceXl })
        .alignItems(HorizontalAlign.Start)
      }
      .layoutWeight(1)
      .width('100%')
      .scrollable(ScrollDirection.Vertical)
      .scrollBar(BarState.Auto)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('sheet.review_share')
  }
}
