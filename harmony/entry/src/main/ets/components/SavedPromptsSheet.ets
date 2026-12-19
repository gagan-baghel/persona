import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { NavigationMark, PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import {
  BUILT_IN_QUICK_TEMPLATES,
  filterSavedPrompts,
  nextUniqueSavedPromptName,
  SAVED_PROMPT_NAME_MAX,
  SAVED_PROMPT_TEXT_MAX,
  SAVED_PROMPTS_MAX,
  SavedPrompt,
  savedPromptPreview,
  SavedPromptTemplate,
  SavedPromptValidation,
  validateSavedPromptName,
  validateSavedPromptText
} from '../core/SavedPrompts';
import { ClientModel } from '../models/ClientModel';
import { savedPromptsFor, SavedPromptsStore } from '../models/SavedPromptsStore';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct SavedPromptsSheet {
  @Require @Param model: ClientModel;
  @Param leadingMark: NavigationMark = 'navigationClose';
  @Param canInsertToChat: boolean = false;
  @Event onInsertPrompt: (text: string) => void = () => {};
  @Event onClose: () => void = () => {};

  private get store(): SavedPromptsStore { return savedPromptsFor(this.model); }
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private query: string = '';
  @Local private pullRefreshing: boolean = false;
  @Local private editing: boolean = false;
  @Local private editingId: string = '';
  @Local private draftName: string = '';
  @Local private draftText: string = '';
  @Local private editorTriedSave: boolean = false;
  @Local private saving: boolean = false;

  private searchController: TextInputController = new TextInputController();
  private mounted: boolean = false;

  aboutToAppear(): void {
    this.mounted = true;
    this.store.configure(this.model);
    void this.store.refresh(this.model);
  }

  aboutToDisappear(): void {
    this.mounted = false;
  }

  @Monitor('model', 'model.connected', 'model.demo', 'model.profile')
  onModelChanged(): void {
    this.store.configure(this.model);
  }

  @Computed get insertAllowed(): boolean {
    return this.canInsertToChat || this.model.isChat();
  }

  @Computed get filteredPrompts(): SavedPrompt[] {
    return filterSavedPrompts(this.store.promptsFor(this.model), this.query);
  }

  @Computed get filteredTemplates(): SavedPromptTemplate[] {
    const clean = this.query.trim().toLowerCase();
    if (!clean) return BUILT_IN_QUICK_TEMPLATES.slice();
    const terms = clean.split(/\s+/).filter((term: string) => !!term);
    if (terms.length === 0) return BUILT_IN_QUICK_TEMPLATES.slice();
    return BUILT_IN_QUICK_TEMPLATES.filter((tpl: SavedPromptTemplate) => {
      const fields = [
        ('/' + tpl.name).toLowerCase(),
        tpl.name.toLowerCase(),
        tr(tpl.titleKey).toLowerCase(),
        tr(tpl.textKey).toLowerCase()
      ];
      return terms.every((term: string) => fields.some((field: string) => field.includes(term)));
    });
  }

  @Computed get nameValidation(): SavedPromptValidation {
    return validateSavedPromptName(this.draftName, this.store.prompts, this.editingId);
  }

  @Computed get textValidation(): SavedPromptValidation {
    return validateSavedPromptText(this.draftText);
  }

  private async handlePullRefresh(): Promise<void> {
    this.pullRefreshing = true;
    try {
      await this.store.refresh(this.model);
    } finally {
      if (this.mounted) {
        this.pullRefreshing = false;
      }
    }
  }

  private openEditor(prompt?: SavedPrompt): void {
    this.searchController.stopEditing();
    this.store.error = '';
    this.editorTriedSave = false;
    this.editingId = prompt ? prompt.id : '';
    this.draftName = prompt ? prompt.name : '';
    this.draftText = prompt ? prompt.text : '';
    this.editing = true;
  }

  private closeEditor(): void {
    if (this.saving) return;
    this.store.error = '';
    this.editorTriedSave = false;
    this.editing = false;
    this.editingId = '';
    this.draftName = '';
    this.draftText = '';
  }

  private async submitEditor(): Promise<void> {
    if (this.saving) return;
    this.editorTriedSave = true;
    if (!this.nameValidation.valid || !this.textValidation.valid) {
      Haptics.error();
      return;
    }
    this.saving = true;
    try {
      const ok = await this.store.save(
        this.model,
        this.editingId || undefined,
        this.draftName,
        this.draftText
      );
      if (ok && this.mounted) {
        this.editing = false;
        this.editingId = '';
        this.draftName = '';
        this.draftText = '';
        this.editorTriedSave = false;
      }
    } finally {
      if (this.mounted) {
        this.saving = false;
      }
    }
  }

  private insertPrompt(text: string): void {
    this.searchController.stopEditing();
    const ok = this.store.insertIntoDraft(this.model, text);
    if (ok) {
      this.onInsertPrompt(text);
    }
  }

  private async saveTemplateCopy(tpl: SavedPromptTemplate): Promise<void> {
    const uniqueName = nextUniqueSavedPromptName(tpl.name, this.store.prompts);
    const ok = await this.store.save(this.model, undefined, uniqueName, tr(tpl.textKey));
    if (!ok && this.mounted) {
      toastCenter.error(
        this.store.error || tr('saved_prompts_save_failed').replace('{error}', tr('failed'))
      );
    }
  }

  private confirmDelete(prompt: SavedPrompt): void {
    Haptics.attention();
    this.getUIContext().showAlertDialog({
      title: tr('saved_prompts_delete_title').replace('{name}', prompt.name),
      message: tr('saved_prompts_delete_detail'),
      primaryButton: {
        value: tr('cancel'),
        action: () => {}
      },
      secondaryButton: {
        value: tr('delete'),
        fontColor: Colors.danger,
        action: () => {
          void this.store.remove(this.model, prompt.id);
        }
      }
    });
  }

  private promptIndex(id: string): number {
    return this.store.prompts.findIndex((item: SavedPrompt) => item.id === id);
  }

  @Builder promptMenu(prompt: SavedPrompt) {
    Menu() {
      MenuItem({ content: tr('saved_prompts_edit') })
        .enabled(!this.store.isPending(prompt.id))
        .onClick(() => this.openEditor(prompt))
        .id('saved_prompts.menu.edit.' + prompt.id)

      if (this.promptIndex(prompt.id) > 0) {
        MenuItem({ content: tr('saved_prompts_up') })
          .enabled(!this.store.isPending(prompt.id))
          .onClick(() => { void this.store.move(this.model, prompt.id, -1); })
          .id('saved_prompts.menu.up.' + prompt.id)
      }

      if (this.promptIndex(prompt.id) >= 0 && this.promptIndex(prompt.id) < this.store.prompts.length - 1) {
        MenuItem({ content: tr('saved_prompts_down') })
          .enabled(!this.store.isPending(prompt.id))
          .onClick(() => { void this.store.move(this.model, prompt.id, 1); })
          .id('saved_prompts.menu.down.' + prompt.id)
      }

      MenuItem({ content: tr('copy') })
        .onClick(() => { this.store.copyPromptText(prompt.text); })
        .id('saved_prompts.menu.copy.' + prompt.id)

      MenuItem({ content: tr('delete') })
        .enabled(!this.store.isPending(prompt.id))
        .onClick(() => this.confirmDelete(prompt))
        .id('saved_prompts.menu.delete.' + prompt.id)
    }
  }

  @Builder swipeDeleteAction(prompt: SavedPrompt) {
    Row() {
      Button(tr('delete'), { type: ButtonType.Normal })
        .constraintSize({ minWidth: 72, minHeight: Tokens.controlBar })
        .height('100%')
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
        .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('buttonSecondary'))
        .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.onAction)
        .backgroundColor(Colors.danger)
        .borderRadius(PhoneStyle.cardRadius)
        .onClick(() => this.confirmDelete(prompt))
        .id('saved_prompts.swipe.delete.' + prompt.id)
    }
    .padding({ left: Tokens.spaceS })
    .height('100%')
    .alignItems(VerticalAlign.Center)
  }

  @Builder searchBar() {
    Row({ space: Tokens.spaceS }) {
      SymbolGlyph(Symbols.search)
        .fontSize(Tokens.cappedFontVp('secondary', this.env.fontScale, this.env.isCompactSlab))
        .fontColor([Colors.secondary])
        .flexShrink(0)
      TextInput({
        text: this.query,
        controller: this.searchController,
        placeholder: tr('saved_prompts_search_placeholder')
      })
        .layoutWeight(1)
        .constraintSize({ minHeight: Tokens.controlBar - Tokens.spaceSm })
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .placeholderFont({ size: Tokens.cappedFontVp('secondary', this.env.fontScale, this.env.isCompactSlab) })
        .fontColor(Colors.ink)
        .placeholderColor(Colors.secondary)
        .backgroundColor(Color.Transparent)
        .padding({ left: 0, right: 0 })
        .onChange((value: string) => {
          this.query = value;
        })
        .id('saved_prompts.search')
      if (this.query.length > 0) {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.xmark'))
            .fontSize(Tokens.cappedFontVp('badge', this.env.fontScale, this.env.isCompactSlab))
            .fontColor([Colors.secondary])
        }
        .width(28)
        .height(28)
        .padding(0)
        .backgroundColor(Colors.sheetControl)
        .responseRegion(ButtonStyles.touchRegion(28))
        .accessibilityText(tr('clear'))
        .onClick(() => {
          Haptics.tap();
          this.query = '';
        })
        .id('saved_prompts.search.clear')
      }
    }
    .width('100%')
    .padding({ left: Tokens.spaceM, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
    .backgroundColor(Colors.sheetCard)
    .borderRadius(Tokens.radiusSheetCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: this.env.dark ? Colors.hairlineGlass : PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusSheetCard
    })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .alignItems(VerticalAlign.Center)
  }

  @Builder statusStrip() {
    Row({ space: Tokens.spaceS }) {
      PersonaStatusPill({
        tone: this.store.mode === 'hub' ? 'teal' : 'neutral',
        label: tr(this.store.mode === 'hub' ? 'saved_prompts_synced' : 'saved_prompts_on_device'),
        showDot: true,
        identity: 'saved_prompts.mode'
      })
      Blank()
      Text(
        tr('saved_prompts_count_format')
          .replace('{count}', String(this.store.prompts.length))
          .replace('{max}', String(SAVED_PROMPTS_MAX))
      )
        .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .lineHeight(Tokens.typeLineHeightVp('label', this.env.fontScale, this.env.isCompactSlab))
        .fontFeature(Tokens.tabularNumerals)
        .fontColor(Colors.secondary)
        .id('saved_prompts.count')
    }
    .width('100%')
    .alignItems(VerticalAlign.Center)
  }

  @Builder promptCard(prompt: SavedPrompt) {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        Text('/' + prompt.name)
          .fontSize(Tokens.typeSize('inlineCode', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('inlineCode'))
          .maxFontScale(Tokens.typeMaxScale('codeBlock'))
          .lineHeight(Tokens.typeLineHeightVp('codeBlock', this.env.fontScale, this.env.isCompactSlab))
          .fontFamily('monospace')
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.link)
          .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .backgroundColor(Colors.selection)
          .borderRadius(Tokens.radiusControl)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .constraintSize({ maxWidth: '60%' })
          .onClick(() => this.openEditor(prompt))

        Blank()

        Button(tr(this.insertAllowed ? 'saved_prompts_insert' : 'copy'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.controlCompact })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.onAction)
          .backgroundColor(Colors.action)
          .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
          .onClick(() => this.insertPrompt(prompt.text))
          .id('saved_prompts.insert.' + prompt.id)

        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.ellipsis_circle'))
            .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
            .fontColor([Colors.secondary])
        }
        .width(Tokens.controlCompact)
        .height(Tokens.controlCompact)
        .padding(0)
        .backgroundColor(Colors.control)
        .responseRegion(ButtonStyles.touchRegion(Tokens.controlCompact))
        .accessibilityText(tr('saved_prompts_actions').replace('{name}', prompt.name))
        .bindMenu(this.promptMenu(prompt))
        .id('saved_prompts.more.' + prompt.id)
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      Text(savedPromptPreview(prompt.text))
        .width('100%')
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.secondary)
        .maxLines(2)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .onClick(() => this.openEditor(prompt))
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: this.env.dark ? Colors.hairlineGlass : PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .id('saved_prompts.row.' + prompt.id)
  }

  @Builder templateCard(tpl: SavedPromptTemplate) {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        Text('/' + tpl.name)
          .fontSize(Tokens.typeSize('codeBlock', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('codeBlock'))
          .maxFontScale(Tokens.typeMaxScale('codeBlock'))
          .lineHeight(Tokens.typeLineHeightVp('codeBlock', this.env.fontScale, this.env.isCompactSlab))
          .fontFamily('monospace')
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ai)
          .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs + 1, bottom: Tokens.spaceXxs + 1 })
          .backgroundColor(Colors.aiWash)
          .borderRadius(Tokens.radiusControl)
          .maxLines(1)
          .flexShrink(0)

        Text(tr(tpl.titleKey))
          .layoutWeight(1)
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
          .fontWeight(600)
          .fontColor(Colors.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      Text(tr(tpl.textKey))
        .width('100%')
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.secondary)
        .maxLines(2)
        .textOverflow({ overflow: TextOverflow.Ellipsis })

      Row({ space: Tokens.spaceS }) {
        Button(tr(this.insertAllowed ? 'saved_prompts_insert' : 'copy'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.controlCompact })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.onAction)
          .backgroundColor(Colors.action)
          .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
          .onClick(() => this.insertPrompt(tr(tpl.textKey)))
          .id('saved_prompts.template.insert.' + tpl.id)

        Button(tr('saved_prompts_save_copy'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.controlCompact })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.link)
          .backgroundColor(Colors.control)
          .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
          .onClick(() => { void this.saveTemplateCopy(tpl); })
          .id('saved_prompts.template.save.' + tpl.id)
      }
      .width('100%')
      .justifyContent(FlexAlign.End)
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: this.env.dark ? Colors.hairlineGlass : PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .id('saved_prompts.template.' + tpl.id)
  }

  @Builder emptyPromptsCard() {
    Column({ space: Tokens.spaceS }) {
      Text(tr(this.query.trim() ? 'saved_prompts_search_empty' : 'saved_prompts_empty_title'))
        .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('cardTitle'))
        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
        .fontWeight(600)
        .fontColor(Colors.ink)
        .textAlign(TextAlign.Center)

      Text(tr('saved_prompts_empty_message'))
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.secondary)
        .textAlign(TextAlign.Center)

      if (!this.query.trim()) {
        Button(tr('saved_prompts_new'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.onAction)
          .backgroundColor(Colors.action)
          .margin({ top: Tokens.spaceXs })
          .onClick(() => this.openEditor())
          .id('saved_prompts.empty.add')
      }
    }
    .width('100%')
    .padding(Tokens.spaceXl)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: this.env.dark ? Colors.hairlineGlass : PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .alignItems(HorizontalAlign.Center)
    .id('saved_prompts.empty')
  }

  @Builder browseView() {
    Column({ space: Tokens.spaceM }) {
      PersonaSheetHeader({
        title: tr('saved_prompts_title'),
        leadingMark: this.leadingMark,
        closeIdentity: 'saved_prompts.close',
        trailingLabel: tr('saved_prompts_new'),
        trailingIdentity: 'saved_prompts.add',
        onClose: () => this.onClose(),
        onTrailing: () => this.openEditor()
      })

      Column({ space: Tokens.spaceM }) {
        this.searchBar()
        this.statusStrip()
      }
      .width('100%')
      .padding({ left: Tokens.spaceL, right: Tokens.spaceL })

      if (this.store.state === 'loading' && this.store.prompts.length === 0) {
        Column() {
          LoadingProgress().width(32).height(32).color(Colors.link)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      } else {
        Refresh({ refreshing: $$this.pullRefreshing }) {
          List({ space: Tokens.spaceM }) {
            ListItem() {
              PersonaSectionLabel({
                text: tr('saved_prompts_my_prompts'),
                trailing: String(this.filteredPrompts.length)
              })
            }

            if (this.filteredPrompts.length === 0) {
              ListItem() {
                this.emptyPromptsCard()
              }
            } else {
              ForEach(this.filteredPrompts, (prompt: SavedPrompt) => {
                ListItem() {
                  this.promptCard(prompt)
                }
                .swipeAction({
                  end: {
                    builder: () => { this.swipeDeleteAction(prompt); }
                  },
                  edgeEffect: SwipeEdgeEffect.None
                })
              }, (prompt: SavedPrompt) => prompt.id + ':' + prompt.name + ':' + prompt.text)
            }

            if (this.filteredTemplates.length > 0) {
              ListItem() {
                PersonaSectionLabel({
                  text: tr('saved_prompts_quick_templates'),
                  trailing: String(this.filteredTemplates.length)
                })
              }

              ForEach(this.filteredTemplates, (tpl: SavedPromptTemplate) => {
                ListItem() {
                  this.templateCard(tpl)
                }
              }, (tpl: SavedPromptTemplate) => tpl.id)
            }
          }
          .cachedCount(5)
          .width('100%')
          .height('100%')
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceXl })
          .scrollBar(BarState.Auto)
        }
        .width('100%')
        .layoutWeight(1)
        .onRefreshing(() => {
          void this.handlePullRefresh();
        })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('saved_prompts.sheet')
  }

  @Builder editorView() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr(this.editingId ? 'saved_prompts_edit' : 'saved_prompts_new'),
        leadingMark: 'navigationBack',
        closeLabel: tr('cancel'),
        closeIdentity: 'saved_prompts.editor.back',
        trailingLabel: tr('save'),
        trailingIdentity: 'saved_prompts.editor.save',
        showDivider: true,
        onClose: () => this.closeEditor(),
        onTrailing: () => { void this.submitEditor(); }
      })

      Scroll() {
        Column({ space: Tokens.spaceL }) {
          if (this.store.error) {
            Row({ space: Tokens.spaceS }) {
              SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill'))
                .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
                .fontColor([Colors.danger])
                .flexShrink(0)
              Text(tr('saved_prompts_save_failed').replace('{error}', this.store.error))
                .layoutWeight(1)
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.danger)
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.dangerWash)
            .borderRadius(PhoneStyle.cardRadius)
            .alignItems(VerticalAlign.Center)
            .id('saved_prompts.editor.error')
          }

          Column({ space: Tokens.spaceS }) {
            Text(tr('saved_prompts_name'))
              .fontSize(Tokens.typeSize('sectionHeader', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('sectionHeader'))
              .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
              .lineHeight(Tokens.typeLineHeightVp('sectionHeader', this.env.fontScale, this.env.isCompactSlab))
              .fontWeight(600)
              .fontColor(Colors.secondary)
              .width('100%')

            Row({ space: Tokens.spaceXs }) {
              Text('/')
                .fontSize(Tokens.typeSize('inlineCode', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('inlineCode'))
                .maxFontScale(Tokens.typeMaxScale('codeBlock'))
                .fontFamily('monospace')
                .fontWeight(FontWeight.Bold)
                .fontColor(Colors.link)
              TextInput({
                text: this.draftName,
                placeholder: tr('saved_prompts_name_placeholder')
              })
                .layoutWeight(1)
                .constraintSize({ minHeight: Tokens.controlBar })
                .fontFamily('monospace')
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .placeholderFont({
                  size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab),
                  family: 'monospace'
                })
                .placeholderColor(Colors.secondary)
                .fontColor(Colors.ink)
                .backgroundColor(Color.Transparent)
                .padding({ left: 0, right: 0 })
                .enabled(!this.saving)
                .onChange((value: string) => {
                  this.draftName = value;
                  if (this.store.error) this.store.error = '';
                })
                .id('saved_prompts.editor.name')
            }
            .width('100%')
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.sheetCard)
            .borderRadius(PhoneStyle.cardRadius)
            .border({
              width: PhoneStyle.surfaceEdgeWidth(0.5),
              color: (this.editorTriedSave || this.draftName.length > 0) && !this.nameValidation.valid
                ? Colors.danger
                : this.env.dark ? Colors.hairlineGlass : PhoneStyle.cardBorder(this.env.dark),
              radius: PhoneStyle.cardRadius
            })
            .shadow(PhoneStyle.cardElevation(this.env.dark))
            .alignItems(VerticalAlign.Center)

            Text(
              (this.editorTriedSave || this.draftName.length > 0) && !this.nameValidation.valid
                ? tr(this.nameValidation.errorKey)
                    .replace('{name}', this.nameValidation.value)
                    .replace('{max}', String(SAVED_PROMPT_NAME_MAX))
                : tr('saved_prompts_name_hint')
            )
              .width('100%')
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(
                (this.editorTriedSave || this.draftName.length > 0) && !this.nameValidation.valid
                  ? Colors.danger
                  : Colors.secondary
              )
              .id('saved_prompts.editor.name_hint')
          }
          .width('100%')

          Column({ space: Tokens.spaceS }) {
            Row({ space: Tokens.spaceS }) {
              Text(tr('saved_prompts_text'))
                .layoutWeight(1)
                .fontSize(Tokens.typeSize('sectionHeader', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('sectionHeader'))
                .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
                .lineHeight(Tokens.typeLineHeightVp('sectionHeader', this.env.fontScale, this.env.isCompactSlab))
                .fontWeight(600)
                .fontColor(Colors.secondary)

              if (this.textValidation.length > Math.floor(SAVED_PROMPT_TEXT_MAX * 0.8)) {
                Text(
                  tr('saved_prompts_text_count')
                    .replace('{count}', String(this.textValidation.length))
                    .replace('{max}', String(SAVED_PROMPT_TEXT_MAX))
                )
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.textValidation.length > SAVED_PROMPT_TEXT_MAX ? Colors.danger : Colors.working)
                  .id('saved_prompts.editor.text_count')
              }
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)

            TextArea({
              text: this.draftText,
              placeholder: tr('saved_prompts_text_placeholder')
            })
              .width('100%')
              .constraintSize({ minHeight: 140 })
              .padding(Tokens.spaceM)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab) })
              .placeholderColor(Colors.secondary)
              .fontColor(Colors.ink)
              .backgroundColor(Colors.sheetCard)
              .borderRadius(PhoneStyle.cardRadius)
              .border({
                width: PhoneStyle.surfaceEdgeWidth(0.5),
                color: (this.editorTriedSave || this.draftText.length > 0) && !this.textValidation.valid
                  ? Colors.danger
                  : this.env.dark ? Colors.hairlineGlass : PhoneStyle.cardBorder(this.env.dark),
                radius: PhoneStyle.cardRadius
              })
              .shadow(PhoneStyle.cardElevation(this.env.dark))
              .enabled(!this.saving)
              .onChange((value: string) => {
                this.draftText = value;
                if (this.store.error) this.store.error = '';
              })
              .id('saved_prompts.editor.text')

            Text(
              tr('saved_prompts_text_rule').replace('{max}', String(SAVED_PROMPT_TEXT_MAX))
            )
              .width('100%')
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(
                (this.editorTriedSave || this.draftText.length > 0) && !this.textValidation.valid
                  ? Colors.danger
                  : Colors.secondary
              )
              .id('saved_prompts.editor.text_hint')
          }
          .width('100%')
        }
        .width('100%')
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceXl })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.TopStart)
      .scrollBar(BarState.Auto)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('saved_prompts.editor')
  }

  build() {
    if (this.editing) {
      this.editorView()
    } else {
      this.browseView()
    }
  }
}
