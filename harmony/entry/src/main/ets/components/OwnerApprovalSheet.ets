import { Colors } from '../design/Colors';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import {
  assistantSettingsPath,
  buildOwnerApprovalPhrasesPayload,
  buildOwnerApprovalSwitchPayload,
  isApprovalPhrasesDirty,
  OWNER_APPROVAL_MAX_PHRASES,
  OwnerApprovalConfig,
  parseApprovalPhrasesText,
  parseOwnerApprovalConfig,
  phrasesEqual,
  reconcileApprovalPhraseDraft,
  validateApprovalPhrases,
  verifyOwnerApprovalPhrasesResponse,
  verifyOwnerApprovalSwitchResponse
} from '../core/PushIntercepts';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct OwnerApprovalSheet {
  @Require @Param model: ClientModel;
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private config: OwnerApprovalConfig | undefined = undefined;
  @Local private supported: boolean = true;
  @Local private loading: boolean = true;
  @Local private saving: boolean = false;
  @Local private phraseText: string = '';
  @Local private phrasesDirty: boolean = false;
  @Local private failureMessage: string = '';

  private mounted: boolean = false;
  private revision: number = 0;
  private saveSeq: number = 0;
  private lastScope: string = '';
  private lastSavedPhrases: string[] = [];

  aboutToAppear(): void {
    this.mounted = true;
    this.saving = false;
    this.phrasesDirty = false;
    this.lastSavedPhrases = [];
    this.lastScope = this.model.scope();
    void this.loadSettings();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.revision++;
    this.saveSeq++;
  }

  @Monitor('model', 'model.connected', 'model.profile')
  onModelChanged(): void {
    const scope = this.model.scope();
    this.saveSeq++;
    this.saving = false;
    if (scope !== this.lastScope) {
      this.lastScope = scope;
      this.config = undefined;
      this.phrasesDirty = false;
      this.lastSavedPhrases = [];
      this.phraseText = '';
      this.failureMessage = '';
    }
    void this.loadSettings();
  }

  @Computed get parsedPhrases(): string[] {
    return parseApprovalPhrasesText(this.phraseText);
  }

  private phrasesValidationError(): string {
    const check = validateApprovalPhrases(this.parsedPhrases);
    return check.valid ? '' : tr(check.errorKey);
  }

  private isPhrasesChanged(): boolean {
    if (!this.config) return false;
    return !phrasesEqual(this.parsedPhrases, this.config.owner_reply_approval_phrases);
  }

  private resetPhrasesDraft(): void {
    Haptics.selection();
    this.phraseText = this.lastSavedPhrases.join('\n');
    this.phrasesDirty = false;
    this.failureMessage = '';
  }

  private async loadSettings(): Promise<void> {
    const owner = this.model;
    const rev = ++this.revision;
    if (!owner.connected && !owner.demo) {
      this.loading = false;
      this.failureMessage = tr('offline');
      return;
    }
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const current = (): boolean => this.mounted && rev === this.revision && owner === this.model && owner.owns(generation, scope);
    this.loading = true;
    this.failureMessage = '';
    try {
      const res = await owner.repo().call(assistantSettingsPath());
      if (!current()) return;
      const parsed = parseOwnerApprovalConfig(res);
      if (!parsed.supported) {
        this.supported = false;
        this.config = undefined;
        return;
      }
      this.supported = true;
      this.config = parsed;
      this.lastSavedPhrases = parsed.owner_reply_approval_phrases.slice();
      this.phraseText = reconcileApprovalPhraseDraft(this.phraseText, this.phrasesDirty, this.lastSavedPhrases);
    } catch (err) {
      if (!current()) return;
      this.failureMessage = trError((err as Error).message || 'failed');
    } finally {
      if (this.mounted && rev === this.revision) this.loading = false;
    }
  }

  private async saveSwitch(field: 'reply' | 'persistent', on: boolean): Promise<void> {
    const owner = this.model;
    const before = this.config;
    if (this.saving || !before || !before.supported) return;
    const currentValue = field === 'reply' ? before.owner_reply_approval : before.persistent_owner_action_cards;
    if (currentValue === on) return;

    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const seq = ++this.saveSeq;
    const admit = (): boolean => this.mounted && seq === this.saveSeq && owner === this.model && owner.owns(generation, scope);
    this.saving = true;
    this.failureMessage = '';
    this.config = {
      supported: true,
      manager: before.manager,
      owner_reply_approval: field === 'reply' ? on : before.owner_reply_approval,
      persistent_owner_action_cards: field === 'persistent' ? on : before.persistent_owner_action_cards,
      owner_reply_approval_phrases: before.owner_reply_approval_phrases.slice()
    };

    try {
      const answeredRaw = await owner.repo().call(
        assistantSettingsPath(),
        'PUT',
        buildOwnerApprovalSwitchPayload(field, on),
        '',
        admit
      );
      if (!admit()) return;
      const answered = parseOwnerApprovalConfig(answeredRaw);
      if (!verifyOwnerApprovalSwitchResponse(answered, before.manager, field, on)) {
        throw new Error('owner_approval_not_confirmed');
      }
      const persistedRaw = await owner.repo().call(assistantSettingsPath());
      if (!admit()) return;
      const persisted = parseOwnerApprovalConfig(persistedRaw);
      if (!verifyOwnerApprovalSwitchResponse(persisted, before.manager, field, on)) {
        throw new Error('owner_approval_not_confirmed');
      }
      this.config = persisted;
      this.lastSavedPhrases = persisted.owner_reply_approval_phrases.slice();
      this.phraseText = reconcileApprovalPhraseDraft(this.phraseText, this.phrasesDirty, this.lastSavedPhrases);
      Haptics.success();
    } catch (err) {
      if (!admit()) return;
      this.config = before;
      this.failureMessage = trError((err as Error).message || 'failed');
      Haptics.error();
      toastCenter.error(this.failureMessage);
    } finally {
      if (this.mounted && seq === this.saveSeq) this.saving = false;
    }
  }

  private async savePhrases(): Promise<void> {
    const owner = this.model;
    const before = this.config;
    if (this.saving || !before || !before.supported) return;
    const wanted = this.parsedPhrases;
    const check = validateApprovalPhrases(wanted);
    if (!check.valid) {
      this.failureMessage = tr(check.errorKey);
      Haptics.error();
      return;
    }

    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const seq = ++this.saveSeq;
    const admit = (): boolean => this.mounted && seq === this.saveSeq && owner === this.model && owner.owns(generation, scope);
    this.saving = true;
    this.failureMessage = '';

    try {
      const answeredRaw = await owner.repo().call(
        assistantSettingsPath(),
        'PUT',
        buildOwnerApprovalPhrasesPayload(check.phrases),
        '',
        admit
      );
      if (!admit()) return;
      const answered = parseOwnerApprovalConfig(answeredRaw);
      if (!verifyOwnerApprovalPhrasesResponse(answered, before.manager, check.phrases)) {
        throw new Error('owner_approval_phrases_not_confirmed');
      }
      const persistedRaw = await owner.repo().call(assistantSettingsPath());
      if (!admit()) return;
      const persisted = parseOwnerApprovalConfig(persistedRaw);
      if (!verifyOwnerApprovalPhrasesResponse(persisted, before.manager, check.phrases)) {
        throw new Error('owner_approval_phrases_not_confirmed');
      }
      this.config = persisted;
      this.lastSavedPhrases = persisted.owner_reply_approval_phrases.slice();
      this.phrasesDirty = false;
      this.phraseText = persisted.owner_reply_approval_phrases.join('\n');
      Haptics.success();
      toastCenter.success(tr('owner_approval_saved_toast'));
    } catch (err) {
      if (!admit()) return;
      this.config = before;
      this.failureMessage = trError((err as Error).message || 'failed');
      Haptics.error();
      toastCenter.error(this.failureMessage);
    } finally {
      if (this.mounted && seq === this.saveSeq) this.saving = false;
    }
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('owner_approval_title'),
        closeIdentity: 'owner.approval.close',
        showDivider: true,
        onClose: () => this.onClose()
      })

      if (this.loading && !this.config) {
        Column() {
          LoadingProgress().width(32).height(32).color(Colors.link)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      } else if (!this.supported) {
        Column({ space: Tokens.spaceS }) {
          SymbolGlyph($r('sys.symbol.checkmark_shield')).fontSize('26vp').fontColor([Colors.secondary])
            .symbolEffect(new HierarchicalSymbolEffect(EffectFillStyle.ITERATIVE), !this.env.reduceMotion)
          Text(tr('owner_approval_unsupported_title'))
            .fontSize(Tokens.typeSize('navTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('navTitle'))
            .maxFontScale(Tokens.typeMaxScale('navTitle'))
            .fontWeight(600)
            .fontColor(Colors.ink)
            .textAlign(TextAlign.Center)
          Text(tr('owner_approval_unsupported_message'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)
            .constraintSize({ maxWidth: 320 })
        }
        .width('100%')
        .layoutWeight(1)
        .padding(Tokens.spaceXl)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
        .id('owner.approval.unsupported')
      } else if (this.config) {
        Scroll() {
          Column({ space: Tokens.spaceM }) {
            Column() {
              Row({ space: Tokens.spaceM }) {
                Text(tr('owner_approval_reply_toggle'))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.ink)
                  .layoutWeight(1)
                Toggle({ type: ToggleType.Switch, isOn: this.config.owner_reply_approval })
                  .selectedColor(Colors.positive)
                  .enabled(!this.saving)
                  .onChange((val: boolean) => { void this.saveSwitch('reply', val); })
                  .id('owner.approval.reply_toggle')
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlTouch })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })

              Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })

              Row({ space: Tokens.spaceM }) {
                Text(tr('owner_approval_persistent_toggle'))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor(Colors.ink)
                  .layoutWeight(1)
                Toggle({ type: ToggleType.Switch, isOn: this.config.persistent_owner_action_cards })
                  .selectedColor(Colors.positive)
                  .enabled(!this.saving)
                  .onChange((val: boolean) => { void this.saveSwitch('persistent', val); })
                  .id('owner.approval.persistent_toggle')
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlTouch })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })
            }
            .width('100%')
            .backgroundColor(Colors.sheetCard)
            .borderRadius(PhoneStyle.cardRadius)
            .border({
              width: PhoneStyle.surfaceEdgeWidth(0.5),
              color: PhoneStyle.cardBorder(this.env.dark),
              radius: PhoneStyle.cardRadius
            })
            .shadow(PhoneStyle.cardElevation(this.env.dark))
            .clip(true)

            Text(tr('owner_approval_toggle_footer'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary)
              .width('100%')
              .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })

            Column({ space: Tokens.spaceXs }) {
              Row() {
                PersonaSectionLabel({ text: tr('owner_approval_phrases_header') }).layoutWeight(1)
                PersonaStatusPill({
                  tone: this.phrasesValidationError() ? 'danger' : 'neutral',
                  label: String(this.parsedPhrases.length) + ' / ' + String(OWNER_APPROVAL_MAX_PHRASES)
                })
              }
              .width('100%')
              .alignItems(VerticalAlign.Center)

              TextArea({
                text: this.phraseText,
                placeholder: tr('owner_approval_phrases_placeholder')
              })
                .width('100%')
                .constraintSize({ minHeight: 120 })
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
                .fontColor(Colors.ink)
                .backgroundColor(Colors.sheetCard)
                .borderRadius(PhoneStyle.cardRadius)
                .border({
                  width: PhoneStyle.surfaceEdgeWidth(0.5),
                  color: PhoneStyle.cardBorder(this.env.dark),
                  radius: PhoneStyle.cardRadius
                })
                .shadow(PhoneStyle.cardElevation(this.env.dark))
                .padding(Tokens.spaceM)
                .enabled(!this.saving)
                .onChange((val: string) => {
                  this.phraseText = val;
                  this.phrasesDirty = isApprovalPhrasesDirty(val, this.lastSavedPhrases);
                })
                .id('owner.approval.phrases')

              Text(tr('owner_approval_phrases_footer'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
                .width('100%')
                .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
            }
            .width('100%')

            if (this.phrasesValidationError() || this.failureMessage) {
              Text(this.phrasesValidationError() || this.failureMessage)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.danger)
                .width('100%')
                .padding(Tokens.spaceM)
                .backgroundColor(Colors.dangerWash)
                .borderRadius(PhoneStyle.cardRadius)
                .id('owner.approval.error')
            }

            Row({ space: Tokens.spaceS }) {
              if (this.phrasesDirty) {
                Button(tr('discard'), { type: ButtonType.Capsule })
                  .constraintSize({ minWidth: 96, minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
                  .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.secondary)
                  .backgroundColor(Colors.control)
                  .enabled(!this.saving)
                  .onClick(() => this.resetPhrasesDraft())
                  .id('owner.approval.reset')
              }
              Button(tr('owner_approval_save_phrases'), { type: ButtonType.Capsule })
                .buttonStyle(!this.saving && this.isPhrasesChanged() && !this.phrasesValidationError() ? ButtonStyleMode.EMPHASIZED : ButtonStyleMode.NORMAL)
                .layoutWeight(1)
                .constraintSize({ minHeight: Tokens.controlBar })
                .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                .fontWeight(FontWeight.Medium)
                .fontColor(!this.saving && this.isPhrasesChanged() && !this.phrasesValidationError() ? Colors.onAction : Colors.secondary)
                .backgroundColor(!this.saving && this.isPhrasesChanged() && !this.phrasesValidationError() ? Colors.action : Colors.control)
                .border({
                  width: !this.saving && this.isPhrasesChanged() && !this.phrasesValidationError() ? 0 : Tokens.divider,
                  color: !this.saving && this.isPhrasesChanged() && !this.phrasesValidationError() ? Color.Transparent : Colors.divider,
                  radius: Tokens.radiusCapsule
                })
                .stateStyles({
                  normal: { .opacity(1) },
                  disabled: { .opacity(1) }
                })
                .enabled(!this.saving && this.isPhrasesChanged() && !this.phrasesValidationError())
                .onClick(() => { void this.savePhrases(); })
                .id('owner.approval.save')
            }
            .width('100%')
          }
          .width('100%')
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceXl })
        }
        .width('100%')
        .layoutWeight(1)
        .align(Alignment.TopStart)
      } else {
        Column({ space: Tokens.spaceS }) {
          Text(this.failureMessage || tr('failed'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.danger)
          Button(tr('retry'), { type: ButtonType.Capsule })
            .constraintSize({ minWidth: 96, minHeight: Tokens.controlBar })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontColor(Colors.link)
            .backgroundColor(Colors.needsWash)
            .onClick(() => { void this.loadSettings(); })
            .id('owner.approval.retry')
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('owner.approval.sheet')
  }
}
