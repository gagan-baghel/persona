import {
  DEFAULT_TRANSLATION_TARGET,
  TRANSLATION_LANGUAGES,
  translationLanguageName
} from '../core/ReplyTranslation';
import type { ReplyTranslationMode, TranslationPrefsData } from '../core/ReplyTranslation';
import { Colors } from '../design/Colors';
import { SelectStyles } from '../design/Controls';
import { PhoneSectionTitle, PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { replyTranslationStore, ReplyTranslationStore } from '../models/ReplyTranslationStore';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct TranslationSettingsSheet {
  @Require @Param model: ClientModel;
  @Param active: boolean = true;
  @Event onOpenModel: (purposeId: string, defaultTitle: string, rowData: Record<string, Object>, managerId: string) => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private store: ReplyTranslationStore = replyTranslationStore;
  @Local private loading: boolean = false;
  @Local private translateEnabled: boolean = false;
  @Local private translateTarget: string = DEFAULT_TRANSLATION_TARGET;
  @Local private translateMail: boolean = true;
  @Local private replyMode: ReplyTranslationMode = 'bilingual';
  @Local private modelSummary: string = '';
  @Local private modelPurposeRow: Record<string, Object> = {};

  private mounted: boolean = false;
  private syncingDraft: boolean = false;
  private loadSeq: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
    this.loadAll();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.loadSeq++;
  }

  @Monitor('active')
  onActiveChanged(): void {
    if (this.active && this.mounted) this.loadAll();
  }

  @Monitor('model.profile', 'model.connected')
  onOwnerChanged(): void {
    if (this.active && this.mounted) this.loadAll();
  }

  private applyStoreDraft(): void {
    this.syncingDraft = true;
    try {
      this.translateEnabled = this.store.prefs.enabled;
      this.translateTarget = this.store.prefs.target;
      this.translateMail = this.store.prefs.mail;
      this.replyMode = this.store.replyMode;
    } finally {
      this.syncingDraft = false;
    }
  }

  private async loadAll(): Promise<void> {
    if (!this.mounted || !this.active) return;
    const owner = this.model;
    const seq = ++this.loadSeq;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    await owner.loadTranslationLocalPrefs();
    if (!this.mounted || seq !== this.loadSeq) return;
    this.applyStoreDraft();
    if (!owner.connected && !owner.demo) return;
    this.loading = true;
    try {
      await owner.fetchTranslatePrefs();
      if (!this.mounted || !this.active || this.model !== owner || !owner.owns(generation, scope) || seq !== this.loadSeq) return;
      this.applyStoreDraft();
    } catch (_) {
      // Offline/legacy hubs keep device-local fallback cleanly without breaking local Reply Display Mode.
    } finally {
      if (this.mounted && seq === this.loadSeq) this.loading = false;
    }
    this.loadModelSummary(owner, seq, generation, scope).catch(() => {});
  }

  private defaultManagerId(owner: ClientModel = this.model): string {
    if (owner.rosterDefaultId && !owner.demo) return owner.rosterDefaultId;
    return owner.profile.manager;
  }

  private async loadModelSummary(owner: ClientModel, seq: number, generation: number, scope: string): Promise<void> {
    if (!owner.connected && !owner.demo) return;
    try {
      const targetManager = this.defaultManagerId(owner);
      let modelOwner: ClientModel = owner;
      if (targetManager && targetManager !== owner.profile.manager && !owner.demo) {
        const ref = new ResourceRow('translate', tr('settings_translation_model'), 'settings_detail');
        ref.group = owner.profile.id;
        ref.manager = targetManager;
        modelOwner = await owner.viewFor(ref);
        if (!this.mounted || !this.active || this.model !== owner || !owner.owns(generation, scope) || seq !== this.loadSeq) return;
      }
      const detail = await modelOwner.repo().call('/api/v1/model-config/purposes/translate');
      if (!this.mounted || !this.active || this.model !== owner || !owner.owns(generation, scope) || seq !== this.loadSeq) return;
      const purpose = Wire.object(detail, 'purpose');
      this.modelPurposeRow = purpose;
      const effective = Wire.object(purpose, 'effective');
      const providers = Wire.rows(detail, 'providers');
      const providerId = Wire.text(effective, 'provider');
      const modelId = Wire.text(effective, 'model');
      const providerRow = providers.find((item: Record<string, Object>) => Wire.text(item, 'id') === providerId);
      const providerLabel = providerRow ? Wire.text(providerRow, 'name', providerId) : providerId;
      this.modelSummary = [providerLabel, modelId].filter((value: string) => !!value).join(' · ');
    } catch (_) {
      if (this.mounted && seq === this.loadSeq) {
        this.modelPurposeRow = {};
        this.modelSummary = '';
      }
    }
  }

  private defaultAssistantNote(): string {
    const listed = this.model.listedManagers().filter((row: ResourceRow) => !row.isInstallingManager());
    if (listed.length <= 1 || !this.model.rosterDefaultId || this.model.profile.manager === this.model.rosterDefaultId) return '';
    const defaultRow = listed.find((row: ResourceRow) => row.id === this.model.rosterDefaultId);
    const name = defaultRow ? (defaultRow.title || defaultRow.id) : '';
    return name ? tr('settings_translation_default_note').replace('{name}', name) : '';
  }

  private languageOptions(): SelectOption[] {
    return TRANSLATION_LANGUAGES.map((entry): SelectOption => ({ value: entry.name }));
  }

  private languageIndex(): number {
    const idx = TRANSLATION_LANGUAGES.findIndex((entry) => entry.code === this.translateTarget);
    return idx >= 0 ? idx : 0;
  }

  private replyModeOptions(): SelectOption[] {
    return [
      { value: tr('reply_translate_mode_bilingual') },
      { value: tr('reply_translate_mode_translation') }
    ];
  }

  private replyModeLabel(): string {
    return tr(this.replyMode === 'translation' ? 'reply_translate_mode_translation' : 'reply_translate_mode_bilingual');
  }

  private async commitPrefs(next: TranslationPrefsData): Promise<void> {
    this.syncingDraft = true;
    try {
      this.translateEnabled = next.enabled;
      this.translateTarget = next.target;
      this.translateMail = next.mail;
    } finally {
      this.syncingDraft = false;
    }
    const ok = await this.model.saveTranslatePrefs(next);
    if (!ok && this.mounted) {
      this.applyStoreDraft();
    }
  }

  private openModelEditor(): void {
    Haptics.tap();
    this.onOpenModel('translate', tr('settings_translation_model'), this.modelPurposeRow, this.defaultManagerId());
  }

  build() {
    List({ space: 12 }) {
      if (this.loading) {
        ListItem() {
          Row() {
            LoadingProgress().width(24).height(24)
          }.width('100%').justifyContent(FlexAlign.Center).padding({ top: 4, bottom: 4 })
        }
      }

      ListItem() {
        Column({ space: 6 }) {
          Column() {
            Row({ space: Tokens.inset }) {
              SymbolGlyph($r('sys.symbol.translate'))
                .fontSize('18vp')
                .fontColor([Colors.iconAccent])
                .accessibilityLevel('no')
              Text(tr('settings_translation_auto'))
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
              Toggle({ type: ToggleType.Switch, isOn: this.translateEnabled })
                .enabled(!this.store.savingPrefs)
                .accessibilityText(tr('settings_translation_auto'))
                .onChange((value: boolean) => {
                  if (this.syncingDraft || value === this.translateEnabled) return;
                  Haptics.selection();
                  this.commitPrefs({ enabled: value, target: this.translateTarget, mail: this.translateMail });
                })
                .id('settings.translation.enabled')
            }
            .width('100%')
            .constraintSize({ minHeight: 52 })
            .padding({ left: Tokens.page, right: Tokens.page })

            Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.page })

            Button({ type: ButtonType.Normal }) {
              Row({ space: Tokens.inset }) {
                Column({ space: 2 }) {
                  Text(tr('settings_translation_model'))
                    .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('cardTitle'))
                    .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                    .fontColor(Colors.ink)
                  Text(this.modelSummary || tr('settings_translation_default_model'))
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontColor(Colors.secondary)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                }.alignItems(HorizontalAlign.Start).layoutWeight(1)
                SymbolGlyph($r('sys.symbol.chevron_right'))
                  .fontSize('14vp')
                  .fontColor([Colors.secondary])
                  .accessibilityLevel('no')
              }.width('100%').constraintSize({ minHeight: 52 })
            }
            .buttonStyle(ButtonStyleMode.TEXTUAL)
            .backgroundColor(Color.Transparent)
            .width('100%')
            .padding({ left: Tokens.page, right: Tokens.page })
            .accessibilityText(tr('settings_translation_model'))
            .onClick(() => this.openModelEditor())
            .id('settings.translation.model')
          }
          .width('100%')
          .clip(true)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))

          Text(tr('settings_translation_footer'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .padding({ left: 6, right: 6, top: 2 })
            .width('100%')

          if (this.defaultAssistantNote()) {
            Text(this.defaultAssistantNote())
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary)
              .padding({ left: 6, right: 6 })
              .width('100%')
          }

          if (!this.model.connected && !this.model.demo) {
            Text(tr('settings_translation_offline_note'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary)
              .padding({ left: 6, right: 6 })
              .width('100%')
          }
        }.width('100%')
      }

      ListItem() {
        Column({ space: 6 }) {
          PhoneSectionTitle({ text: tr('settings_translation_replies_header') })
          Column() {
            Row({ space: Tokens.inset }) {
              Text(tr('settings_translation_reply_mode_label'))
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
              Select(this.replyModeOptions())
                .attributeModifier(SelectStyles.inline)
                .selected(this.replyMode === 'translation' ? 1 : 0)
                .value(this.replyModeLabel())
                .accessibilityText(tr('settings_translation_reply_mode_label'))
                .onSelect((index: number) => {
                  const next: ReplyTranslationMode = index === 1 ? 'translation' : 'bilingual';
                  if (next === this.replyMode) return;
                  Haptics.selection();
                  this.replyMode = next;
                  this.model.setReplyTranslationMode(next);
                })
                .id('settings.translation.replyMode')
            }
            .width('100%')
            .constraintSize({ minHeight: 52 })
            .padding({ left: Tokens.page, right: Tokens.page })
          }
          .width('100%')
          .clip(true)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))

          Text(tr('settings_translation_replies_footer'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .padding({ left: 6, right: 6, top: 2 })
            .width('100%')
        }.width('100%')
      }

      if (this.translateEnabled) {
        ListItem() {
          Column() {
            Row({ space: Tokens.inset }) {
              Text(tr('settings_translation_target_language'))
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
              Select(this.languageOptions())
                .attributeModifier(SelectStyles.inline)
                .selected(this.languageIndex())
                .value(translationLanguageName(this.translateTarget))
                .enabled(!this.store.savingPrefs)
                .accessibilityText(tr('settings_translation_target_language'))
                .onSelect((index: number) => {
                  const chosen = TRANSLATION_LANGUAGES[index];
                  if (!chosen || chosen.code === this.translateTarget) return;
                  Haptics.selection();
                  this.commitPrefs({ enabled: this.translateEnabled, target: chosen.code, mail: this.translateMail });
                })
                .id('settings.translation.target')
            }
            .width('100%')
            .constraintSize({ minHeight: 52 })
            .padding({ left: Tokens.page, right: Tokens.page })
          }
          .width('100%')
          .clip(true)
          .backgroundColor(Colors.surface)
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))
        }

        ListItem() {
          Column({ space: 6 }) {
            PhoneSectionTitle({ text: tr('settings_translation_what_header') })
            Column() {
              Row({ space: Tokens.inset }) {
                SymbolGlyph($r('sys.symbol.envelope'))
                  .fontSize('18vp')
                  .fontColor([Colors.iconAccent])
                  .accessibilityLevel('no')
                Text(tr('settings_translation_mail'))
                  .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('cardTitle'))
                  .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                  .fontColor(Colors.ink)
                  .layoutWeight(1)
                Toggle({ type: ToggleType.Switch, isOn: this.translateMail })
                  .enabled(!this.store.savingPrefs)
                  .accessibilityText(tr('settings_translation_mail'))
                  .onChange((value: boolean) => {
                    if (this.syncingDraft || value === this.translateMail) return;
                    Haptics.selection();
                    this.commitPrefs({ enabled: this.translateEnabled, target: this.translateTarget, mail: value });
                  })
                  .id('settings.translation.mail')
              }
              .width('100%')
              .constraintSize({ minHeight: 52 })
              .padding({ left: Tokens.page, right: Tokens.page })
            }
            .width('100%')
            .clip(true)
            .backgroundColor(Colors.surface)
            .borderRadius(PhoneStyle.cardRadius)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
            .shadow(PhoneStyle.cardElevation(this.env.dark))

            Text(tr('settings_translation_what_footer'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary)
              .padding({ left: 6, right: 6, top: 2 })
              .width('100%')
          }.width('100%')
        }
      }

      if (this.store.prefsError) {
        ListItem() {
          Row({ space: Tokens.gap }) {
            Text(trError(this.store.prefsError))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.danger)
              .layoutWeight(1)
            Button(tr('retry'), { buttonStyle: ButtonStyleMode.TEXTUAL })
              .constraintSize({ minHeight: Tokens.controlBar })
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .fontColor(Colors.link)
              .onClick(() => { Haptics.tap(); this.loadAll(); })
              .id('settings.translation.retry')
          }.width('100%').padding({ left: 6, right: 6 })
        }
      }
    }
    .width('100%')
    .height('100%')
    .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.inset, bottom: 24 })
    .backgroundColor(Colors.grouped)
  }
}
