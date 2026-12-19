import { LengthMetrics } from '@kit.ArkUI';
import type { JsonObject } from '../core/Domain';
import {
  ResolvedStartDefaults,
  START_DEFAULTS_ENDPOINT,
  StartDefaultsPolicy,
  formatStartDefaultsSummary,
  parseStartDefaultsPolicy,
  resolveStartDefaults,
  startDefaultValueForPickerKind
} from '../core/StartDefaults';
import type { ClientModel } from '../models/ClientModel';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Tokens } from '../design/Tokens';
import { AgentLaunchChoices, LaunchChoice, typedAgentDirectory } from '../models/AgentLaunchChoices';
import { modelIDProblem } from '../models/ModelID';
import { Colors } from '../design/Colors';
import { Symbols } from '../design/Symbols';
import { PhoneNavigationIcon, PhoneSectionTitle, PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';

@ComponentV2
export struct AgentStartPicker {
  @Require @Param kind:string;
  @Require @Param choices:AgentLaunchChoices;
  @Param options: LaunchChoice[] = [];
  @Param selected:string = '';
  @Param heading:string = '';
  @Param manual:boolean = false;
  @Param directionId:string = '';
  @Param projectSlug:string = '';
  @Param model: ClientModel | undefined = undefined;
  @Param startDefaultsPolicy: StartDefaultsPolicy | undefined = undefined;
  @Param rawStartDefaults: JsonObject | undefined = undefined;
  @Local private loadedStartDefaultsPolicy: StartDefaultsPolicy | undefined = undefined;
  @Local query:string = '';
  @Local address:string = '';
  @Local typingModel:boolean = false;
  @Local typedModel:string = '';
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private paneWidth: number = 0;
  @Computed get isCompact(): boolean { return this.env.isCompactSlab || Tokens.isCompactWidth(this.paneWidth); }
  private confirmedModel:string = '';
  private startDefaultsMounted: boolean = false;
  private startDefaultsLoadSeq: number = 0;
  private startDefaultsScope: string = '';
  private startDefaultsPendingScope: string = '';
  private searchField:SearchController = new SearchController();
  private folderField:TextInputController = new TextInputController();
  @Event back:() => void = () => {};
  @Event choose:(id:string) => void = () => {};
  @Event browse:(path:string) => void = () => {};
  aboutToAppear():void {
    this.startDefaultsMounted = true;
    this.address = this.choices.path;
    void this.loadStartDefaultsIfNeeded();
  }
  aboutToDisappear():void {
    this.startDefaultsMounted = false;
    this.startDefaultsLoadSeq++;
    this.startDefaultsPendingScope = '';
  }
  @Monitor('choices.path','choices.loading') resolved():void {
    if (!this.choices.loading) this.address = this.choices.path;
  }
  @Computed get startDefaultsOwnerKey(): string {
    return this.model
      ? this.model.scope() + ':' + (this.model.connected ? '1' : '0') + ':' + String(this.model.connectionGeneration())
      : '';
  }
  @Monitor('startDefaultsOwnerKey', 'startDefaultsPolicy', 'rawStartDefaults')
  startDefaultsSourceChanged(): void {
    const currentScope = this.model ? this.model.scope() : '';
    if (this.startDefaultsScope && currentScope !== this.startDefaultsScope) {
      this.loadedStartDefaultsPolicy = undefined;
      this.startDefaultsScope = '';
      this.startDefaultsPendingScope = '';
      this.startDefaultsLoadSeq++;
    }
    void this.loadStartDefaultsIfNeeded();
  }
  private async loadStartDefaultsIfNeeded(): Promise<void> {
    if (!this.startDefaultsMounted || this.startDefaultsPolicy || this.rawStartDefaults) return;
    const client = this.model;
    if (!client || !client.connected || client.demo) return;
    const scope = client.scope();
    const generation = client.connectionGeneration();
    if (this.startDefaultsScope === scope && this.loadedStartDefaultsPolicy) return;
    if (this.startDefaultsPendingScope === scope) return;
    this.startDefaultsPendingScope = scope;
    const seq = ++this.startDefaultsLoadSeq;
    try {
      const raw = await client.repo().call(START_DEFAULTS_ENDPOINT);
      if (!this.startDefaultsMounted || this.startDefaultsLoadSeq !== seq || this.model !== client || !client.owns(generation, scope)) {
        return;
      }
      this.loadedStartDefaultsPolicy = parseStartDefaultsPolicy(raw as Object as JsonObject);
      this.startDefaultsScope = scope;
    } catch (_) {
      // Transient failures keep retry enabled without blocking picker usage.
    } finally {
      if (this.startDefaultsPendingScope === scope && this.startDefaultsLoadSeq === seq) {
        this.startDefaultsPendingScope = '';
      }
    }
  }
  private goToTypedFolder():void {
    const target = typedAgentDirectory(this.address,this.choices.path);
    if (!target) return;
    this.folderField.stopEditing();
    this.browse(target);
  }
  @Computed get filtered():LaunchChoice[] {
    const term = this.query.trim().toLowerCase();
    return this.options.filter((o:LaunchChoice) => !term || (this.kind !== 'model' || !!o.id) &&
      [o.title,o.detail,o.description,o.id].concat(o.aliases).some((word:string) => word.toLowerCase().includes(term)));
  }

  @Computed get effectiveStartDefaults(): ResolvedStartDefaults {
    const policy = this.startDefaultsPolicy ||
      (this.rawStartDefaults ? parseStartDefaultsPolicy(this.rawStartDefaults) : undefined) ||
      this.loadedStartDefaultsPolicy;
    return resolveStartDefaults(policy, {
      supervisor: '',
      role: 'worker',
      readonly: false,
      direction: this.directionId,
      project: this.projectSlug
    });
  }

  private isMatchedDefaultOption(choice: LaunchChoice): boolean {
    const matched = startDefaultValueForPickerKind(this.effectiveStartDefaults, this.kind);
    return !!matched && !!choice.id && choice.id === matched;
  }

  private resolvedScopeBanner(): string {
    const matched = startDefaultValueForPickerKind(this.effectiveStartDefaults, this.kind) ||
      formatStartDefaultsSummary(this.effectiveStartDefaults);
    if (!matched || this.effectiveStartDefaults.scope === 'none') return '';
    if (this.effectiveStartDefaults.scope === 'direction_project') {
      return tr('start_defaults_scope_direction_project').replace('{value}', matched);
    }
    if (this.effectiveStartDefaults.scope === 'direction') {
      return tr('start_defaults_scope_direction').replace('{value}', matched);
    }
    if (this.effectiveStartDefaults.scope === 'project') {
      return tr('start_defaults_scope_project').replace('{value}', matched);
    }
    return tr('start_defaults_scope_global').replace('{value}', matched);
  }
  private canTypeModel():boolean { return this.kind === 'model' && this.manual && !this.choices.locked; }
  private openTypedModel():void {
    if (!this.canTypeModel()) return;
    this.typedModel = this.selected && !this.choices.listsModel(this.selected) ? this.selected : '';
    this.confirmedModel = ''; this.typingModel = true;
  }
  private confirmTypedModel():void {
    const id=this.typedModel.trim();
    if (!this.typingModel || !this.canTypeModel() || modelIDProblem(id,tr)) return;
    this.confirmedModel = id; this.typingModel = false;
  }
  private finishTypedModel():void {
    const id=this.confirmedModel; this.confirmedModel = '';
    if (id && this.canTypeModel()) this.choose(id);
  }
  @Builder typedModelSheet() {
    Column({space:16}) {
      Row() {
        Button(tr('cancel'),{buttonStyle:ButtonStyleMode.TEXTUAL}).fontColor(Colors.link)
          .fontSize(Tokens.typeSize('buttonSecondary', this.isCompact)).minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary')).constraintSize({minHeight:Tokens.controlBar})
          .onClick(() => { this.typingModel = false; }).id('agent.typed_model.cancel')
        Text(tr('flow_typed_model_title')).layoutWeight(1).textAlign(TextAlign.Center)
          .fontColor(Colors.ink).fontSize(Tokens.typeSize('navTitle', this.isCompact)).minFontScale(Tokens.typeMinScale('navTitle')).maxFontScale(Tokens.typeMaxScale('navTitle')).fontWeight(600)
        Button(tr('flow_typed_model_use'),{buttonStyle:ButtonStyleMode.TEXTUAL}).fontColor(Colors.link)
          .fontSize(Tokens.typeSize('buttonSecondary', this.isCompact)).minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary')).constraintSize({minHeight:Tokens.controlBar})
          .fontWeight(600).enabled(this.canTypeModel() && !modelIDProblem(this.typedModel.trim(),tr))
          .onClick(() => this.confirmTypedModel()).id('agent.typed_model.use')
      }.width('100%')
      Scroll() {
        Column({space:8}) {
          TextInput({text:this.typedModel,placeholder:'vendor/model-name'})
            .fontFamily('monospace').fontSize(Tokens.interfaceFontVp(17,nativeEnvironment.fontScale))
            .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .constraintSize({minHeight:PhoneStyle.groupedRowHeight(nativeEnvironment.fontScale)}).padding({left:20,right:20})
            .fontColor(Colors.ink).backgroundColor(Colors.sheetCard).borderRadius(PhoneStyle.cardRadius)
            .accessibilityText(tr('model_id')).enterKeyType(EnterKeyType.Done).defaultFocus(true)
            .onChange((value:string) => { this.typedModel = value; }).onSubmit(() => this.confirmTypedModel()).id('agent.typed_model.field')
          if (this.typedModel.trim() && modelIDProblem(this.typedModel.trim(),tr)) {
            Text(modelIDProblem(this.typedModel.trim(),tr)).fontColor($r('app.color.persona_dock_warning')).id('agent.typed_model.problem')
              .fontSize(Tokens.typeSize('caption', this.isCompact)).minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).padding({left:20,right:20})
          } else {
            Text(tr('flow_model_id_rule')+'\n'+tr('flow_model_id_note')).fontColor(Colors.secondary)
              .fontSize(Tokens.typeSize('caption', this.isCompact)).minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).padding({left:20,right:20})
          }
        }.alignItems(HorizontalAlign.Start).width('100%')
      }.width('100%').layoutWeight(1).align(Alignment.TopStart)
    }.width('100%').height('100%').padding({left:16,right:16,top:12,bottom:12})
      .backgroundColor(Colors.sheetBackground).id('agent.typed_model')
  }
  private folderName():string {
    const path=this.choices.path.replace(/\/+$/,'');
    return path.split('/').pop() || this.choices.path;
  }
  @Builder divider(inset:number) { Divider().strokeWidth(0.5).color(Colors.divider).margin({left:inset}) }
  private optionHeight(choice: LaunchChoice, folder: boolean): number {
    const scale = nativeEnvironment.fontScale;
    if (this.kind !== 'model') return folder ? PhoneStyle.groupedRowHeight(scale) : 48;
    if (choice.description) return PhoneStyle.formSize(83, 105, scale);
    if (choice.detail || !choice.id && this.choices.defaultModelName()) return PhoneStyle.formSize(66.7, 81.3, scale);
    return PhoneStyle.groupedRowHeight(scale);
  }
  @Builder item(o:LaunchChoice,folder:boolean) {
    Row({space:11}) {
      if (this.kind !== 'model') SymbolGlyph(folder || this.kind === 'workspace' ? Symbols.folder : this.kind === 'launcher' ? Symbols.agent : Symbols.apps)
        .fontSize('18vp').fontColor([folder && o.detail !== 'Git' ? Colors.secondary : Colors.link])
      Column({space:this.kind === 'model' ? 2 : 3}) {
        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(6), cross: LengthMetrics.vp(4) }
        }) {
          Text(o.title).fontSize(17).maxFontScale(Tokens.interfaceScaleFor(17)).minFontScale(Tokens.typeMinScale('cardTitle')).fontWeight(folder ? FontWeight.Normal : FontWeight.Medium).fontColor(folder ? Colors.link : Colors.ink).maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis }).flexShrink(1)
          if ((this.kind === 'model' && o.isDefault && o.id) || this.isMatchedDefaultOption(o)) Text(tr('admin_default'))
            .fontSize(Tokens.typeSize('badge', this.isCompact)).minFontScale(Tokens.typeMinScale('badge')).maxFontScale(Tokens.typeMaxScale('badge'))
            .fontColor(Colors.link).padding({left:6,right:6,top:2,bottom:2})
            .backgroundColor(Colors.selection).borderRadius(Tokens.radiusCapsule)
            .flexShrink(0)
            .id('agent.model.default_badge')
        }.width('100%')
        if (o.detail || this.kind === 'model' && !o.id && this.choices.defaultModelName()) Text(o.detail || this.choices.defaultModelName()).fontFamily(this.kind === 'model' ? 'monospace' : 'sans-serif')
          .fontSize(Tokens.typeSize('label', this.isCompact)).minFontScale(Tokens.typeMinScale('label')).maxFontScale(Tokens.typeMaxScale('label')).fontColor(Colors.secondary).maxLines(2).textOverflow({overflow:TextOverflow.Ellipsis})
        if (!folder && o.description) Text(o.description).fontSize(Tokens.typeSize('label', this.isCompact)).minFontScale(Tokens.typeMinScale('label')).maxFontScale(Tokens.typeMaxScale('label')).fontColor(Colors.secondary).maxLines(2).textOverflow({overflow:TextOverflow.Ellipsis})
      }.layoutWeight(1).alignItems(HorizontalAlign.Start)
      if (!folder && o.id === this.selected) SymbolGlyph(Symbols.check).fontSize('18vp').fontColor([Colors.link])
    }.width('100%').constraintSize({minHeight:this.optionHeight(o,folder)}).padding({left:20,right:20,top:this.kind === 'model' ? 12 : 8,bottom:this.kind === 'model' ? 12 : 8})
      .backgroundColor(Colors.sheetCard).borderRadius(folder || this.kind === 'model' ? 0 : 10)
      .enabled(!o.disabled).opacity(o.disabled ? 0.65 : 1).onClick(() => { if (folder) this.browse(o.id); else this.choose(o.id); })
      .accessibilityGroup(true).accessibilitySelected(!folder && o.id === this.selected).id(folder ? 'agent.folder.item' : 'agent.option')
  }
  @Builder pickerSearch() {
    Search({value:this.query,placeholder:this.kind === 'model' && this.manual ? tr('flow_model_id_search') :
      tr(this.kind === 'workspace' ? 'flow_workspace_search' : 'search'),controller:this.searchField}).searchIcon({size:Tokens.interfaceFontVp(17,nativeEnvironment.fontScale)})
      .textFont({size:Tokens.interfaceFontVp(17,nativeEnvironment.fontScale)}).placeholderFont({size:Tokens.interfaceFontVp(17,nativeEnvironment.fontScale)})
      .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
      .constraintSize({minHeight:this.kind === 'model' ? 48 : PhoneStyle.formSize(44,58,nativeEnvironment.fontScale)})
      .onChange((v:string) => this.query = v).margin({left:this.kind === 'model' ? 28 : 14,right:this.kind === 'model' ? 28 : 14,bottom:this.kind === 'model' && !nativeEnvironment.keyboardHeightPx ? 28 : 8}).id('agent.picker.search')
  }
  @Builder chooseFolder() {
    Column() {
      Row({space:6}) {
        TextInput({text:this.address,placeholder:tr('flow_folder_search'),controller:this.folderField}).layoutWeight(1).height(PhoneStyle.groupedRowHeight(nativeEnvironment.fontScale)).fontSize(Tokens.interfaceFontVp(13,nativeEnvironment.fontScale))
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .placeholderFont({size:Tokens.interfaceFontVp(13,nativeEnvironment.fontScale)})
          .fontFamily('monospace').backgroundColor(Color.Transparent).padding(0)
          .enterKeyType(EnterKeyType.Go).onChange((v:string) => this.address = v)
          .onSubmit(() => this.goToTypedFolder()).id('agent.folder.address')
        if (this.address.trim() && typedAgentDirectory(this.address,this.choices.path) !== this.choices.path) Button(tr('open'),{buttonStyle:ButtonStyleMode.TEXTUAL})
          .fontSize(Tokens.typeSize('buttonSecondary', this.isCompact)).minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary')).constraintSize({minHeight:Tokens.controlBar}).onClick(() => this.goToTypedFolder()).id('agent.folder.go')
      }.width('100%').padding({left:20,right:20})
      this.divider(20)
      Button({type:ButtonType.Normal}) {
        Row({space:8}) {
          Stack() { SymbolGlyph(Symbols.check).fontSize('13vp').fontColor([Colors.onAction]) }.width(21).height(21).borderRadius(11).backgroundColor(Colors.action)
          Text(this.folderName() ? tr('flow_use_named_folder').replace('{name}',this.folderName()) : tr('flow_use_folder'))
            .fontSize(Tokens.typeSize('bodyUi', this.isCompact)).minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi')).fontWeight(FontWeight.Medium).fontColor(Colors.link).layoutWeight(1).textAlign(TextAlign.Start)
        }.width('100%').constraintSize({minHeight:PhoneStyle.groupedRowHeight(nativeEnvironment.fontScale)}).padding({top:7,bottom:7})
      }.width('100%').padding({left:14,right:14}).backgroundColor(Color.Transparent)
        .enabled(!this.choices.loading && !!this.choices.path)
        .onClick(() => this.choose(this.choices.path)).id('agent.folder.use')
    }.width('100%').backgroundColor(Colors.sheetCard).borderRadius(PhoneStyle.cardRadius).clip(true)
  }
  private groupItems(group:string):LaunchChoice[] {
    if (group === 'folder') return this.choices.directories;
    if (group === 'default' && !this.query.trim() && this.canTypeModel() && this.selected && !this.choices.listsModel(this.selected)) {
      return this.options.filter((o:LaunchChoice) => !o.id).concat(
        new LaunchChoice(this.selected,this.selected,tr('phone_start_typed_model_id').replace('{id}',this.selected)));
    }
    return this.filtered.filter((o:LaunchChoice) => group === 'default' ? !o.id : !!o.id);
  }
  @Builder optionGroup(group:string,folder:boolean) {
    Column() {
      if (folder && this.choices.parent && this.choices.parent !== this.choices.path) {
        Row({space:11}) {
          SymbolGlyph(Symbols.up).fontSize('17vp').fontColor([Colors.link])
          Text(tr('flow_folder_up')).fontSize(Tokens.typeSize('cardTitle', this.isCompact)).minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle')).fontColor(Colors.link)
        }.width('100%').constraintSize({minHeight:PhoneStyle.groupedRowHeight(nativeEnvironment.fontScale)}).padding({left:20,right:20}).accessibilityGroup(true)
          .onClick(() => this.browse(this.choices.parent)).id('agent.folder.up')
        if (this.choices.directories.length) this.divider(41)
      }
      ForEach(this.groupItems(group),(o:LaunchChoice,i:number) => {
        if (i) this.divider(folder ? 41 : 14)
        this.item(o,folder)
      },(o:LaunchChoice,i:number) => String(i) + ':' + o.id + ':' + o.title + ':' + o.detail + ':' + o.description + ':' + String(o.disabled))
    }.width('100%').backgroundColor(Colors.sheetCard).borderRadius(PhoneStyle.cardRadius).clip(true)
  }
  build() {
    Column() {
      Row({space:9}) {
        Button({type:ButtonType.Circle}) { PhoneNavigationIcon({mark:'navigationBack'}) }
          .width(PhoneStyle.bar).height(PhoneStyle.bar).padding(0).backgroundColor(Colors.sheetCard)
          .accessibilityText(tr('back')).onClick(() => this.back()).id('agent.picker.back')
        Text(this.kind === 'folder' && this.folderName() ? this.folderName() : this.heading).layoutWeight(1).textAlign(TextAlign.Center)
          .fontSize(Tokens.typeSize('navTitle', this.isCompact)).minFontScale(Tokens.typeMinScale('navTitle')).maxFontScale(Tokens.typeMaxScale('navTitle')).fontWeight(FontWeight.Bold).fontColor(Colors.ink).maxLines(1).textOverflow({overflow:TextOverflow.Ellipsis})
        Blank().width(PhoneStyle.bar)
      }.width('100%').padding({left:PhoneStyle.page,right:PhoneStyle.page,top:16,bottom:10})
      if (this.kind !== 'folder' && this.kind !== 'model' && (this.kind === 'workspace' || this.options.length > 5 || this.manual)) this.pickerSearch()
      List({space:this.kind === 'folder' ? 25 : this.kind === 'model' ? 9 : 3}) {
        if (this.kind === 'folder' && this.choices.path) ListItem() {
          Column({space:7}) {
            this.chooseFolder()
            Text(tr('flow_directory_address_hint')).fontSize(Tokens.typeSize('caption', this.isCompact)).minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.secondary).padding({left:16,right:16})
          }.alignItems(HorizontalAlign.Start).width('100%')
        }
        if (this.choices.loading && (this.kind === 'folder' || this.kind === 'model'))
          ListItem() { LoadingProgress().width(25).height(25).margin(12) }
        if (this.choices.error && (this.kind === 'folder' || this.kind === 'model')) ListItem() {
          Text(trError(this.choices.error)).fontSize(Tokens.typeSize('secondary', this.isCompact)).minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary')).fontColor(Colors.secondary).padding(12).id('agent.picker.error')
        }
        if (this.kind === 'folder') {
          if (this.choices.parent || this.choices.directories.length) ListItem() { this.optionGroup('folder',true) }
          if (this.choices.error && !this.choices.loading && !this.choices.path) ListItem() {
            Button(tr('retry'),{buttonStyle:ButtonStyleMode.TEXTUAL}).fontSize(Tokens.typeSize('buttonSecondary', this.isCompact)).minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary')).constraintSize({minHeight:Tokens.controlBar}).onClick(() => this.browse(this.choices.attemptedFolder)).id('agent.folder.retry')
          }
          if (this.choices.path && !this.choices.directories.length) ListItem() { Text(tr('flow_folder_empty')).fontSize(Tokens.typeSize('secondary', this.isCompact)).minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary')).fontColor(Colors.secondary).padding(14) }
        } else {
          if (this.resolvedScopeBanner()) ListItem() {
            Text(this.resolvedScopeBanner())
              .fontSize(Tokens.typeSize('caption', this.isCompact))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.link)
              .padding({ left: 16, right: 16, top: 6, bottom: 6 })
              .width('100%')
              .backgroundColor(Colors.selection)
              .borderRadius(Tokens.radiusControl)
              .id('agent.picker.start_defaults_banner')
          }
          if (this.choices.locked && this.kind === 'model') ListItem() { Text(this.choices.locked).fontSize(Tokens.typeSize('secondary', this.isCompact)).minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary')).fontColor(Colors.secondary).padding(12) }
          if (this.kind === 'model') {
            if (this.filtered.some((o:LaunchChoice) => !o.id)) ListItem() {
              Column({space:7}) {
                this.optionGroup('default',false)
                Text(tr('flow_model_default_hint')).fontSize(Tokens.typeSize('caption', this.isCompact)).minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.secondary).padding({left:16,right:16})
              }.width('100%').alignItems(HorizontalAlign.Start)
            }
            if (this.filtered.some((o:LaunchChoice) => !!o.id)) ListItem() {
              Column() {
                PhoneSectionTitle({text:tr('flow_model_count').replace('{count}',String(this.groupItems('models').length))})
                this.optionGroup('models',false)
              }.width('100%')
            }
          } else ForEach(this.filtered,(o:LaunchChoice) => { ListItem() { this.item(o,false) } },(o:LaunchChoice) => o.id + ':' + o.title + ':' + o.detail + ':' + String(o.disabled))
          if (this.kind === 'model' && this.manual && !this.query.trim() && !this.choices.locked) ListItem() {
            Column({space:7}) {
              Row({space:10}) {
                SymbolGlyph($r('sys.symbol.keyboard')).fontSize('18vp').fontColor([Colors.link])
                Text(tr(this.choices.hasCatalogModel() ? 'flow_other_model' : 'flow_enter_model_id'))
                  .fontSize(Tokens.typeSize('cardTitle', this.isCompact)).minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle')).fontColor(Colors.link)
              }.width('100%').constraintSize({minHeight:PhoneStyle.formSize(52.33,59.33,nativeEnvironment.fontScale)})
                .padding({left:20,right:20}).backgroundColor(Colors.sheetCard).borderRadius(PhoneStyle.cardRadius)
                .accessibilityGroup(true).onClick(() => this.openTypedModel()).id('agent.model.other')
              Text(tr('flow_model_manual_hint')).fontSize(Tokens.typeSize('caption', this.isCompact)).minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.secondary).padding({left:16,right:16})
            }.width('100%').alignItems(HorizontalAlign.Start).margin({top:26})
          }
          if (this.manual && this.query.trim() && !this.options.some((o:LaunchChoice) => o.id === this.query.trim()) && !this.choices.locked) {
            if (this.kind !== 'model') {
              ListItem() { this.item(new LaunchChoice(this.query.trim(),this.query.trim()),false) }
            } else if (!this.choices.listsModel(this.query.trim()) && !modelIDProblem(this.query.trim(),tr)) {
              ListItem() {
                this.item(new LaunchChoice(this.query.trim(),tr('flow_use_model_id').replace('{id}',this.query.trim()),'',false,tr('flow_unlisted_model_start')),false)
              }
            } else if (!this.filtered.length && modelIDProblem(this.query.trim(),tr)) {
              ListItem() {
                Text(modelIDProblem(this.query.trim(),tr)).fontSize(Tokens.typeSize('secondary', this.isCompact)).minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor($r('app.color.persona_dock_warning')).padding(12).id('agent.model.problem')
              }
            }
          }
          if (!this.filtered.length && !this.manual && !this.choices.loading) ListItem() { Text(tr('no_results')).fontSize(Tokens.typeSize('secondary', this.isCompact)).minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary')).fontColor(Colors.secondary).padding(12) }
        }
      }.width('100%').layoutWeight(1).padding({left:16,right:16,top:this.kind === 'model' || this.kind === 'folder' ? 35 : 7,bottom:10})
      if (this.kind === 'model' && (this.options.length > 5 || this.manual)) this.pickerSearch()
    }.width('100%').height('100%').backgroundColor(Colors.sheetBackground).id('agent.picker')
      .onAreaChange((_old: Area, area: Area) => {
        const w = Number(area.width);
        if (Number.isFinite(w) && w > 0 && Math.abs(w - this.paneWidth) > 0.5) this.paneWidth = w;
      })
      .bindSheet($$this.typingModel,this.typedModelSheet(),{height:SheetSize.MEDIUM,detents:[SheetSize.MEDIUM,SheetSize.LARGE],
        showClose:false,backgroundColor:Colors.sheetBackground,onDisappear:() => this.finishTypedModel()})
  }
}
