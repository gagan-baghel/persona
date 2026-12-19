import { LengthMetrics } from '@kit.ArkUI';
import { util } from '@kit.ArkTS';
import { fileIo, picker } from '@kit.CoreFileKit';
import {
  autonomyAuditErrorKey,
  buildAutopullIdleDirectionsPayload,
  classifyAutonomyAuditError,
  isAutopullIdleDirectionsSupported,
  resolveAutopullIdleDirections
} from '../core/AutonomyAudit';
import {
  assistantProfilePathForManager,
  buildRepositorySavePayload,
  buildSkillImportInstallPayload,
  buildSkillImportPreviewPayload,
  buildSkillImportRefOpPayload,
  type CLISkillCatalogResult,
  type CLISkillItem,
  MAX_SKILL_IMPORT_ZIP_BYTES,
  managerHeader,
  parseCLISkillCatalogResponse,
  parseRepositoryCatalogResponse,
  parseRepositoryPreviewResponse,
  parseRepositoryProvidersResponse,
  parseSharedSkillImportResult,
  parseSharedSkillsInventoryResponse,
  type RepositoryCatalogItem,
  type RepositoryCatalogState,
  type RepositoryPreviewResult,
  type RepositoryProviderInfo,
  repositoryVerificationBadgeKey,
  type SharedSkillImportResult,
  type SharedSkillItem,
  type SharedSkillsInventoryResult,
  type SkillSourceBucket
} from '../core/LabsSettings';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill, type PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneSettingsRow, PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { HubRepository, segment } from '../models/HubRepository';
import { machineOnline } from '../models/MachineDashboard';
import { settingsV2StateStore } from '../models/SettingsV2State';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, SessionLauncher, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { HttpFailure } from '../platform/HubTransport';
import { AgentCommunicationScopesCard } from './AgentCommunicationScopesCard';
import { AutonomyAuditSheet } from './AutonomyAuditSheet';
import { PersonaEmptyState } from './PersonaEmptyState';

interface ArchivePayload {
  base64: string;
  name: string;
  tooLarge: boolean;
}

function readArchiveBase64(uri: string, maxBytes: number): ArchivePayload {
  const decoded = decodeURIComponent(uri);
  const parts = decoded.split(/[\\/]/);
  const name = parts[parts.length - 1] || 'skill.zip';
  const file = fileIo.openSync(uri, fileIo.OpenMode.READ_ONLY);
  try {
    const stat = fileIo.statSync(file.fd);
    if (stat.size <= 0) {
      throw new Error('chat_attachment_file_read_failed');
    }
    if (stat.size > maxBytes) {
      return { base64: '', name, tooLarge: true };
    }
    const buf = new ArrayBuffer(stat.size);
    const read = fileIo.readSync(file.fd, buf);
    const slice = read === stat.size ? buf : buf.slice(0, read);
    const base64 = new util.Base64Helper().encodeToStringSync(new Uint8Array(slice));
    return { base64, name, tooLarge: false };
  } finally {
    try {
      fileIo.closeSync(file);
    } catch (_) {}
  }
}

function skillBucketLabelKey(bucket: SkillSourceBucket): string {
  switch (bucket) {
    case 'workspace': return 'skills_source_workspace';
    case 'user': return 'skills_source_user';
    case 'builtin': return 'skills_source_builtin';
    case 'extension': return 'skills_source_extension';
    default: return 'skills_source_other';
  }
}

function repoToneForStatus(statusKey: string): PersonaStatusTone {
  if (statusKey === 'repos_verified') return 'teal';
  if (statusKey === 'repos_unverified') return 'needs';
  return 'neutral';
}

function repoTitleOf(item: RepositoryCatalogItem): string {
  return item.name || item.path || item.canonical_url || item.id;
}

function repoKey(item: RepositoryCatalogItem, index: number): string {
  return item.id + ':' + item.verification_status + ':' + item.task_workflow + ':' + String(item.aliases.length) + ':' + String(index);
}

@ComponentV2
export struct RepositoriesSettingsPage {
  @Require @Param model: ClientModel;
  @Param elevated: boolean = false;

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private loading: boolean = false;
  @Local private saving: boolean = false;
  @Local private error: string = '';
  @Local private catalog: RepositoryCatalogState | undefined = undefined;
  @Local private providers: RepositoryProviderInfo[] = [];

  @Local private undoItem: RepositoryCatalogItem | undefined = undefined;
  @Local private undoReceipt: string = '';
  @Local private undoBusy: boolean = false;

  @Local private editorOpen: boolean = false;
  @Local private editingId: string = '';
  @Local private draftUrl: string = '';
  @Local private draftProvider: string = 'auto';
  @Local private draftName: string = '';
  @Local private draftAliases: string = '';
  @Local private draftPurpose: string = '';
  @Local private draftWorkflow: 'isolated' | 'shared_branch' = 'isolated';
  @Local private draftSaveAsReference: boolean = false;
  @Local private previewBusy: boolean = false;
  @Local private previewError: string = '';
  @Local private previewResult: RepositoryPreviewResult | undefined = undefined;
  @Local private saveError: string = '';

  private mounted: boolean = false;
  private loadSeq: number = 0;
  private activeTextInputs: Set<string> = new Set<string>();

  private setTextFieldFocused(fieldKey: string, focused: boolean): void {
    const hadFocus = this.activeTextInputs.size > 0;
    if (focused) this.activeTextInputs.add(fieldKey);
    else this.activeTextInputs.delete(fieldKey);
    const hasFocus = this.activeTextInputs.size > 0;
    if (!hadFocus && hasFocus) this.env.enterTextInput();
    else if (hadFocus && !hasFocus) this.env.leaveTextInput();
  }

  private clearTextInputsFocus(): void {
    if (this.activeTextInputs.size > 0) {
      this.activeTextInputs.clear();
      this.env.leaveTextInput();
    }
  }

  aboutToAppear(): void {
    this.mounted = true;
    void this.loadCatalog();
  }

  aboutToDisappear(): void {
    this.clearTextInputsFocus();
    this.mounted = false;
    this.loadSeq++;
  }

  @Monitor('model', 'model.connected', 'model.demo', 'model.profile', 'model.rosterDefaultId')
  onModelChanged(): void {
    void this.loadCatalog();
  }

  private activeManager(): string {
    return (this.model.profile.manager || this.model.rosterDefaultId || '').trim();
  }

  private async loadCatalog(): Promise<void> {
    if (!this.mounted || !this.model.connected || this.model.demo) return;
    let repo: HubRepository;
    try {
      repo = this.model.repo();
    } catch (_) {
      return;
    }
    const seq = ++this.loadSeq;
    const manager = this.activeManager();
    const headers = managerHeader(manager);
    this.loading = true;
    this.error = '';
    try {
      const catRaw = await repo.call(
        '/api/v1/assistant/repositories?include_references=true',
        'GET',
        undefined,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        headers
      );
      let providersRaw: Record<string, Object> | undefined = undefined;
      try {
        providersRaw = await repo.call(
          '/api/v1/assistant/repositories/providers',
          'GET',
          undefined,
          '',
          undefined,
          false,
          undefined,
          false,
          undefined,
          headers
        );
      } catch (_) {}
      if (!this.mounted || seq !== this.loadSeq) return;
      this.catalog = parseRepositoryCatalogResponse(catRaw);
      this.providers = providersRaw ? parseRepositoryProvidersResponse(providersRaw) : [];
    } catch (err) {
      if (!this.mounted || seq !== this.loadSeq) return;
      this.error = trError(err instanceof Error ? err.message : String(err));
    } finally {
      if (this.mounted && seq === this.loadSeq) {
        this.loading = false;
      }
    }
  }

  private openAdd(): void {
    this.editingId = '';
    this.draftUrl = '';
    this.draftProvider = 'auto';
    this.draftName = '';
    this.draftAliases = '';
    this.draftPurpose = '';
    this.draftWorkflow = 'isolated';
    this.draftSaveAsReference = false;
    this.previewBusy = false;
    this.previewError = '';
    this.previewResult = undefined;
    this.saveError = '';
    this.editorOpen = true;
  }

  private openEdit(item: RepositoryCatalogItem): void {
    this.editingId = item.id;
    this.draftUrl = item.canonical_url || item.clone_url || item.path;
    this.draftProvider = item.provider || 'auto';
    this.draftName = item.name;
    this.draftAliases = item.aliases.join(', ');
    this.draftPurpose = item.purpose;
    this.draftWorkflow = item.task_workflow === 'shared_branch' ? 'shared_branch' : 'isolated';
    this.draftSaveAsReference = item.provider === 'reference' || item.verification_status === 'reference';
    this.previewBusy = false;
    this.previewError = '';
    this.previewResult = undefined;
    this.saveError = '';
    this.editorOpen = true;
  }

  private async runPreview(): Promise<void> {
    const cleanUrl = this.draftUrl.trim();
    if (!cleanUrl || this.previewBusy || !this.model.connected || this.model.demo) return;
    const manager = this.activeManager();
    this.previewBusy = true;
    this.previewError = '';
    try {
      const body: Record<string, Object> = {};
      body['url'] = cleanUrl;
      if (this.draftProvider && this.draftProvider !== 'auto' && this.draftProvider !== 'reference') {
        body['provider'] = this.draftProvider;
      }
      const res = await this.model.repo().call(
        '/api/v1/assistant/repositories/preview',
        'POST',
        body,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        managerHeader(manager)
      );
      if (!this.mounted) return;
      this.previewResult = parseRepositoryPreviewResponse(res);
    } catch (err) {
      if (!this.mounted) return;
      this.previewResult = undefined;
      this.previewError = trError(err instanceof Error ? err.message : String(err));
    } finally {
      if (this.mounted) this.previewBusy = false;
    }
  }

  private async saveEditor(): Promise<void> {
    const cleanUrl = this.draftUrl.trim();
    if (!cleanUrl || this.saving || !this.model.connected || this.model.demo) return;
    const manager = this.activeManager();
    const isEditing = !!this.editingId;
    const body = buildRepositorySavePayload({
      url: cleanUrl,
      provider: this.draftProvider === 'auto' ? '' : this.draftProvider,
      name: this.draftName,
      aliases: this.draftAliases,
      purpose: this.draftPurpose,
      workflow: this.draftWorkflow,
      saveAsReference: !isEditing && this.draftSaveAsReference,
      isEditing
    });
    this.saving = true;
    this.saveError = '';
    try {
      const path = isEditing
        ? '/api/v1/assistant/repositories/' + segment(this.editingId)
        : '/api/v1/assistant/repositories';
      const method = isEditing ? 'PUT' : 'POST';
      await this.model.repo().call(
        path,
        method,
        body,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        managerHeader(manager)
      );
      if (!this.mounted) return;
      this.editorOpen = false;
      toastCenter.success(tr('saved'));
      await this.loadCatalog();
    } catch (err) {
      if (!this.mounted) return;
      this.saveError = trError(err instanceof Error ? err.message : String(err));
    } finally {
      if (this.mounted) this.saving = false;
    }
  }

  private confirmRemove(item: RepositoryCatalogItem): void {
    this.getUIContext().showAlertDialog({
      title: tr('repos_delete_confirm'),
      message: repoTitleOf(item),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('delete'),
        fontColor: Colors.danger,
        action: () => {
          void this.performRemove(item);
        }
      }
    });
  }

  private async performRemove(item: RepositoryCatalogItem): Promise<void> {
    if (!this.model.connected || this.model.demo) return;
    const manager = this.activeManager();
    this.saving = true;
    this.error = '';
    try {
      const res = await this.model.repo().call(
        '/api/v1/assistant/repositories/' + segment(item.id),
        'DELETE',
        {},
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        managerHeader(manager)
      );
      if (!this.mounted) return;
      const receipt = Wire.text(res, 'receipt');
      if (receipt) {
        this.undoItem = item;
        this.undoReceipt = receipt;
      }
      await this.loadCatalog();
    } catch (err) {
      if (!this.mounted) return;
      this.error = trError(err instanceof Error ? err.message : String(err));
    } finally {
      if (this.mounted) this.saving = false;
    }
  }

  private async restoreDeleted(): Promise<void> {
    const item = this.undoItem;
    const receipt = this.undoReceipt;
    if (!item || !receipt || this.undoBusy || !this.model.connected || this.model.demo) return;
    const manager = this.activeManager();
    this.undoBusy = true;
    try {
      const body: Record<string, Object> = {};
      body['receipt'] = receipt;
      await this.model.repo().call(
        '/api/v1/assistant/repositories/' + segment(item.id) + '/restore',
        'POST',
        body,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        managerHeader(manager)
      );
      if (!this.mounted) return;
      this.undoItem = undefined;
      this.undoReceipt = '';
      await this.loadCatalog();
    } catch (err) {
      if (!this.mounted) return;
      this.error = trError(err instanceof Error ? err.message : String(err));
    } finally {
      if (this.mounted) this.undoBusy = false;
    }
  }

  @Builder
  private editorSheetBuilder() {
    Column({ space: Tokens.spaceM }) {
      PersonaSheetHeader({
        title: this.editingId ? tr('repos_edit') : tr('repos_add'),
        closeIdentity: 'settings.repositories.editor.close',
        onClose: () => {
          this.clearTextInputsFocus();
          this.editorOpen = false;
        }
      })

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          if (this.saveError) {
            Text(this.saveError)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.danger)
              .padding(Tokens.spaceM)
              .width('100%')
              .backgroundColor(Colors.dangerWash)
              .borderRadius(Tokens.radiusCard)
          }

          Column({ space: Tokens.spaceXs }) {
            PersonaSectionLabel({ text: tr('repos_url_label') })
            Row({ space: Tokens.spaceS }) {
              TextInput({ text: this.draftUrl, placeholder: tr('repos_url_placeholder') })
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .onFocus(() => { this.setTextFieldFocused('repo_url', true); })
                .onBlur(() => { this.setTextFieldFocused('repo_url', false); })
                .onChange((v: string) => {
                  this.draftUrl = v;
                  this.previewResult = undefined;
                  this.previewError = '';
                })
                .layoutWeight(1)
                .backgroundColor(Colors.card(true))
                .borderRadius(Tokens.radiusControl)
                .id('settings.repositories.url_input')
              Button(this.previewBusy ? tr('loading') : tr('repos_preview'), { type: ButtonType.Capsule })
                .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .constraintSize({ minHeight: Tokens.controlBar })
                .enabled(!this.previewBusy && !!this.draftUrl.trim())
                .accessibilityText(tr('repos_preview'))
                .onClick(() => {
                  Haptics.tap();
                  void this.runPreview();
                })
                .id('settings.repositories.preview')
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)
          }

          if (this.previewError) {
            Text(this.previewError)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.danger)
              .width('100%')
          } else if (this.previewResult) {
            Column({ space: Tokens.spaceXs }) {
              Text(this.previewResult.name || this.previewResult.canonical_url)
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
              if (this.previewResult.provider_name || this.previewResult.canonical_url) {
                Text([this.previewResult.provider_name, this.previewResult.canonical_url].filter((v: string) => !!v).join(' · '))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
              }
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.tealWash)
            .borderRadius(Tokens.radiusCard)
          }

          Column({ space: Tokens.spaceXs }) {
            PersonaSectionLabel({ text: tr('repos_provider_label') })
            Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
              Button(tr('repos_provider_auto'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.controlBar })
                .backgroundColor(this.draftProvider === 'auto' ? Colors.selectedFilterFill : Colors.control)
                .fontColor(this.draftProvider === 'auto' ? Colors.selectedFilterInk : Colors.ink)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .onClick(() => {
                  Haptics.tap();
                  this.draftProvider = 'auto';
                  this.draftSaveAsReference = false;
                })
              ForEach(this.providers, (prov: RepositoryProviderInfo) => {
                Button(prov.name, { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .backgroundColor(this.draftProvider === prov.id ? Colors.selectedFilterFill : Colors.control)
                  .fontColor(this.draftProvider === prov.id ? Colors.selectedFilterInk : Colors.ink)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .onClick(() => {
                    Haptics.tap();
                    this.draftProvider = prov.id;
                    this.draftSaveAsReference = false;
                  })
              }, (prov: RepositoryProviderInfo) => prov.id + ':' + prov.name)
              if (this.catalog?.supports_repository_references) {
                Button(tr('repos_provider_reference'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .backgroundColor(this.draftProvider === 'reference' ? Colors.selectedFilterFill : Colors.control)
                  .fontColor(this.draftProvider === 'reference' ? Colors.selectedFilterInk : Colors.ink)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .onClick(() => {
                    Haptics.tap();
                    this.draftProvider = 'reference';
                    this.draftSaveAsReference = true;
                  })
              }
            }
            .width('100%')
          }

          if (!this.editingId && this.catalog?.supports_repository_references) {
            Row({ space: Tokens.spaceS }) {
              Text(tr('repos_save_reference'))
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
              Toggle({ type: ToggleType.Switch, isOn: this.draftSaveAsReference })
                .selectedColor(Colors.action)
                .accessibilityText(tr('repos_save_reference'))
                .onChange((on: boolean) => {
                  Haptics.tap();
                  this.draftSaveAsReference = on;
                  if (on) this.draftProvider = 'reference';
                  else if (this.draftProvider === 'reference') this.draftProvider = 'auto';
                })
            }
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
            .backgroundColor(Colors.card(true))
            .borderRadius(Tokens.radiusCard)
          }

          Column({ space: Tokens.spaceXs }) {
            PersonaSectionLabel({ text: tr('repos_name_label') })
            TextInput({ text: this.draftName })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .onFocus(() => { this.setTextFieldFocused('repo_name', true); })
              .onBlur(() => { this.setTextFieldFocused('repo_name', false); })
              .onChange((v: string) => { this.draftName = v; })
              .backgroundColor(Colors.card(true))
              .borderRadius(Tokens.radiusControl)
          }

          Column({ space: Tokens.spaceXs }) {
            PersonaSectionLabel({ text: tr('repos_aliases_label') })
            TextInput({ text: this.draftAliases })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .onFocus(() => { this.setTextFieldFocused('repo_aliases', true); })
              .onBlur(() => { this.setTextFieldFocused('repo_aliases', false); })
              .onChange((v: string) => { this.draftAliases = v; })
              .backgroundColor(Colors.card(true))
              .borderRadius(Tokens.radiusControl)
          }

          Column({ space: Tokens.spaceXs }) {
            PersonaSectionLabel({ text: tr('repos_purpose_label') })
            TextInput({ text: this.draftPurpose })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .onFocus(() => { this.setTextFieldFocused('repo_purpose', true); })
              .onBlur(() => { this.setTextFieldFocused('repo_purpose', false); })
              .onChange((v: string) => { this.draftPurpose = v; })
              .backgroundColor(Colors.card(true))
              .borderRadius(Tokens.radiusControl)
          }

          Column({ space: Tokens.spaceXs }) {
            PersonaSectionLabel({ text: tr('repos_workflow_label') })
            Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
              Button(tr('repos_workflow_isolated'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.controlBar })
                .backgroundColor(this.draftWorkflow === 'isolated' ? Colors.selectedFilterFill : Colors.control)
                .fontColor(this.draftWorkflow === 'isolated' ? Colors.selectedFilterInk : Colors.ink)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .onClick(() => {
                  Haptics.tap();
                  this.draftWorkflow = 'isolated';
                })
              Button(tr('repos_workflow_shared_branch'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.controlBar })
                .backgroundColor(this.draftWorkflow === 'shared_branch' ? Colors.selectedFilterFill : Colors.control)
                .fontColor(this.draftWorkflow === 'shared_branch' ? Colors.selectedFilterInk : Colors.ink)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .onClick(() => {
                  Haptics.tap();
                  this.draftWorkflow = 'shared_branch';
                })
            }
            .width('100%')
          }

          Button(this.saving ? tr('saving') : tr('repos_save'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.primaryFor(this.env.isCompactSlab))
            .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonPrimary'))
            .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
            .width('100%')
            .constraintSize({ minHeight: Tokens.controlBar })
            .enabled(!this.saving && !!this.draftUrl.trim())
            .accessibilityText(tr('repos_save'))
            .onClick(() => {
              Haptics.tap();
              void this.saveEditor();
            })
            .id('settings.repositories.save')
        }
        .width('100%')
        .padding({ left: PhoneStyle.page, right: PhoneStyle.page, bottom: Tokens.spaceXl })
      }
      .layoutWeight(1)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
  }

  build() {
    Stack() {
      List({ space: Tokens.spaceM }) {
        ListItem() {
          Text(tr('settings_v2_hint_repositories'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .width('100%')
        }

        if (this.undoItem && this.undoReceipt) {
          ListItem() {
            Row({ space: Tokens.spaceS }) {
              Text(tr('repos_undo_removed').replace('{name}', repoTitleOf(this.undoItem)))
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
              Button(tr('repos_restore'), { type: ButtonType.Capsule })
                .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .constraintSize({ minHeight: Tokens.controlBar })
                .enabled(!this.undoBusy)
                .accessibilityText(tr('repos_restore'))
                .onClick(() => {
                  Haptics.tap();
                  void this.restoreDeleted();
                })
                .id('settings.repositories.undo')
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.workingWash)
            .borderRadius(Tokens.radiusCard)
          }
        }

        if (this.error) {
          ListItem() {
            Text(this.error)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.danger)
              .padding(Tokens.spaceM)
              .width('100%')
              .backgroundColor(Colors.dangerWash)
              .borderRadius(Tokens.radiusCard)
          }
        }

        ListItem() {
          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, justifyContent: FlexAlign.SpaceBetween }) {
            PersonaSectionLabel({ text: tr('repos_title') })
            Button(tr('repos_add'), { type: ButtonType.Capsule })
              .attributeModifier(ButtonStyles.primaryFor(this.env.isCompactSlab))
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .constraintSize({ minHeight: Tokens.controlBar })
              .enabled(!this.saving && this.model.connected && !this.model.demo)
              .accessibilityText(tr('repos_add'))
              .onClick(() => {
                Haptics.tap();
                this.openAdd();
              })
              .id('settings.repositories.add')
          }
          .width('100%')
        }

        if (this.loading && !this.catalog) {
          ListItem() {
            Text(tr('loading'))
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.secondary)
              .padding(Tokens.spaceL)
              .width('100%')
          }
        } else if (!this.catalog || this.catalog.repositories.length === 0) {
          ListItem() {
            PersonaEmptyState({
              symbol: $r('sys.symbol.code'),
              title: tr('repos_empty_title'),
              message: tr('repos_empty_body'),
              actionLabel: tr('repos_add'),
              actionIdentity: 'settings.repositories.empty.add',
              onAction: () => this.openAdd()
            })
          }
        } else {
          ForEach(this.catalog.repositories, (item: RepositoryCatalogItem) => {
            ListItem() {
              Column({ space: Tokens.spaceXs }) {
                Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, justifyContent: FlexAlign.SpaceBetween }) {
                  Text(repoTitleOf(item))
                    .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('cardTitle'))
                    .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.ink)
                    .flexShrink(1)
                    .margin({ right: Tokens.spaceS })
                  if (repositoryVerificationBadgeKey(item)) {
                    PersonaStatusPill({
                      tone: repoToneForStatus(repositoryVerificationBadgeKey(item)),
                      label: tr(repositoryVerificationBadgeKey(item))
                    })
                  }
                }
                .width('100%')

                if (item.canonical_url || item.provider_name) {
                  Text([item.provider_name, item.canonical_url].filter((v: string) => !!v).join(' · '))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                    .width('100%')
                }

                if (item.purpose) {
                  Text(item.purpose)
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.ink)
                    .width('100%')
                }

                if (item.aliases.length > 0) {
                  Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
                    ForEach(item.aliases, (alias: string) => {
                      Text(alias)
                        .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('badge'))
                        .maxFontScale(Tokens.typeMaxScale('badge'))
                        .fontColor(Colors.secondary)
                        .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
                        .backgroundColor(Colors.control)
                        .borderRadius(Tokens.radiusCapsule)
                    }, (alias: string) => item.id + ':alias:' + alias)
                  }
                  .width('100%')
                }

                Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, justifyContent: FlexAlign.SpaceBetween }) {
                  Text(item.task_workflow === 'shared_branch' ? tr('repos_workflow_shared_branch') : tr('repos_workflow_isolated'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                  Row({ space: Tokens.spaceS }) {
                    Button(tr('edit'), { type: ButtonType.Capsule })
                      .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
                      .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                      .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                      .constraintSize({ minHeight: Tokens.controlBar })
                      .accessibilityText(tr('edit') + ' ' + repoTitleOf(item))
                      .onClick(() => {
                        Haptics.tap();
                        this.openEdit(item);
                      })
                      .id('settings.repositories.edit.' + item.id)
                    Button(tr('delete'), { type: ButtonType.Normal })
                      .buttonStyle(ButtonStyleMode.TEXTUAL)
                      .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                      .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                      .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
                      .fontColor(Colors.danger)
                      .accessibilityText(tr('delete') + ' ' + repoTitleOf(item))
                      .onClick(() => {
                        Haptics.tap();
                        this.confirmRemove(item);
                      })
                      .id('settings.repositories.delete.' + item.id)
                  }
                }
                .width('100%')
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.card(this.elevated))
              .borderRadius(PhoneStyle.cardRadius)
              .border({
                width: PhoneStyle.surfaceEdgeWidth(0.5),
                color: PhoneStyle.cardBorder(this.env.dark),
                radius: PhoneStyle.cardRadius
              })
            }
          }, (item: RepositoryCatalogItem, index: number) => repoKey(item, index))
        }

        if (this.providers.length > 0) {
          ListItem() {
            Column({ space: Tokens.spaceXs }) {
              PersonaSectionLabel({ text: tr('repos_sources_section') })
              Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
                ForEach(this.providers, (prov: RepositoryProviderInfo) => {
                  PersonaStatusPill({
                    tone: prov.state === 'configured' || prov.builtin ? 'teal' : 'neutral',
                    label: prov.name
                  })
                }, (prov: RepositoryProviderInfo) => 'source:' + prov.id + ':' + prov.state)
              }
              .width('100%')
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.card(this.elevated))
            .borderRadius(PhoneStyle.cardRadius)
          }
        }
      }
      .cachedCount(6)
      .width('100%')
      .height('100%')
      .padding({ left: PhoneStyle.page, right: PhoneStyle.page, top: Tokens.spaceM, bottom: Tokens.spaceXl })
      .backgroundColor(Colors.listGroup(this.elevated))
      .id('settings.repositories')

      Column().width(0).height(0).bindSheet($$this.editorOpen, this.editorSheetBuilder(), {
        height: SheetSize.LARGE,
        showClose: false,
        dragBar: true,
        backgroundColor: Colors.sheetBackground,
        onDisappear: () => {
          this.clearTextInputsFocus();
          this.editorOpen = false;
        }
      })
    }
    .width('100%')
    .height('100%')
  }
}

@ComponentV2
export struct SkillsSettingsPage {
  @Require @Param model: ClientModel;
  @Param elevated: boolean = false;
  @Event onOpenSavedPrompts: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private selectedMachineId: string = '';
  @Local private selectedLauncher: string = 'claude';
  @Local private availableLaunchers: string[] = ['claude', 'codex', 'agy'];
  @Local private loadingCli: boolean = false;
  @Local private loadingShared: boolean = false;
  @Local private cliError: string = '';
  @Local private sharedError: string = '';
  @Local private cliCatalog: CLISkillCatalogResult | undefined = undefined;
  @Local private sharedInventory: SharedSkillsInventoryResult | undefined = undefined;

  @Local private importOpen: boolean = false;
  @Local private importBusy: boolean = false;
  @Local private importError: string = '';
  @Local private pickedArchiveName: string = '';
  @Local private pendingImportArchiveBase64: string = '';
  @Local private importResult: SharedSkillImportResult | undefined = undefined;

  private mounted: boolean = false;
  private loadSeq: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
    this.ensureDefaultMachine();
    void this.loadAll();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.pendingImportArchiveBase64 = '';
    this.loadSeq++;
  }

  @Monitor('model', 'model.connected', 'model.demo', 'model.profile', 'model.rosterDefaultId', 'model.machines')
  onModelChanged(): void {
    this.ensureDefaultMachine();
    void this.loadAll();
  }

  private activeManager(): string {
    return (this.model.profile.manager || this.model.rosterDefaultId || '').trim();
  }

  private onlineMachines(): ResourceRow[] {
    const profileId = this.model.profile.id;
    const manager = this.activeManager();
    return this.model.machines.filter((m: ResourceRow) => {
      if (!machineOnline(m)) return false;
      if (m.group && profileId && m.group !== profileId) return false;
      if (m.manager && manager && m.manager !== manager) return false;
      return true;
    });
  }

  private ensureDefaultMachine(): void {
    const pool = this.onlineMachines();
    if (pool.length === 0) {
      this.selectedMachineId = '';
      return;
    }
    if (!this.selectedMachineId || !pool.some((m: ResourceRow) => m.id === this.selectedMachineId)) {
      this.selectedMachineId = pool[0].id;
    }
  }

  private async loadAll(): Promise<void> {
    if (!this.mounted || !this.model.connected || this.model.demo) return;
    this.ensureDefaultMachine();
    const machineId = this.selectedMachineId;
    let repo: HubRepository;
    try {
      repo = this.model.repo();
    } catch (_) {
      return;
    }
    const seq = ++this.loadSeq;
    const manager = this.activeManager();
    const headers = managerHeader(manager);
    this.loadingCli = !!machineId;
    this.loadingShared = true;
    this.cliError = '';
    this.sharedError = '';

    if (machineId) {
      try {
        const launchers: SessionLauncher[] = await repo.sessionLaunchers(machineId);
        if (this.mounted && seq === this.loadSeq && launchers.length > 0) {
          const names = launchers.map((l: SessionLauncher) => l.name).filter((n: string) => !!n);
          if (names.length > 0) {
            this.availableLaunchers = names;
            if (!names.includes(this.selectedLauncher)) {
              this.selectedLauncher = names[0];
            }
          }
        }
      } catch (_) {}

      try {
        const cliRaw = await repo.call(
          '/api/v1/assistant/skills?machine_id=' + segment(machineId) + '&launcher=' + segment(this.selectedLauncher),
          'GET',
          undefined,
          '',
          undefined,
          false,
          undefined,
          false,
          undefined,
          headers
        );
        if (this.mounted && seq === this.loadSeq) {
          this.cliCatalog = parseCLISkillCatalogResponse(cliRaw);
        }
      } catch (err) {
        if (this.mounted && seq === this.loadSeq) {
          this.cliError = trError(err instanceof Error ? err.message : String(err));
        }
      } finally {
        if (this.mounted && seq === this.loadSeq) {
          this.loadingCli = false;
        }
      }
    } else {
      this.cliCatalog = undefined;
    }

    try {
      const sharedRaw = await repo.call(
        '/api/v1/skills',
        'GET',
        undefined,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        headers
      );
      if (this.mounted && seq === this.loadSeq) {
        this.sharedInventory = parseSharedSkillsInventoryResponse(sharedRaw);
      }
    } catch (err) {
      if (this.mounted && seq === this.loadSeq) {
        this.sharedError = trError(err instanceof Error ? err.message : String(err));
      }
    } finally {
      if (this.mounted && seq === this.loadSeq) {
        this.loadingShared = false;
      }
    }
  }

  private async pickAndPreviewZip(): Promise<void> {
    if (this.importBusy || !this.model.connected || this.model.demo) return;
    this.importError = '';
    const selectOptions = new picker.DocumentSelectOptions();
    selectOptions.maxSelectNumber = 1;
    let uris: string[] = [];
    try {
      uris = await new picker.DocumentViewPicker().select(selectOptions);
    } catch (err) {
      this.importError = trError(err instanceof Error ? err.message : String(err));
      return;
    }
    if (!uris || uris.length === 0) return;
    let payload: ArchivePayload;
    try {
      payload = readArchiveBase64(uris[0], MAX_SKILL_IMPORT_ZIP_BYTES);
    } catch (err) {
      this.importError = trError(err instanceof Error ? err.message : String(err));
      return;
    }
    if (payload.tooLarge) {
      this.importError = tr('skills_import_too_large');
      return;
    }
    this.pendingImportArchiveBase64 = payload.base64;
    this.pickedArchiveName = payload.name;
    this.importResult = undefined;
    this.importBusy = true;
    try {
      const body = buildSkillImportPreviewPayload(payload.base64);
      const res = await this.model.repo().call(
        '/api/v1/skills/import',
        'POST',
        body,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        managerHeader(this.activeManager())
      );
      if (!this.mounted) return;
      this.importResult = parseSharedSkillImportResult(res);
    } catch (err) {
      if (!this.mounted) return;
      this.pendingImportArchiveBase64 = '';
      this.importError = trError(err instanceof Error ? err.message : String(err));
    } finally {
      if (this.mounted) this.importBusy = false;
    }
  }

  private async runImportOp(op: 'install' | 'cancel' | 'undo'): Promise<void> {
    const res = this.importResult;
    if (!res || !res.reference || this.importBusy || !this.model.connected || this.model.demo) return;
    if (op === 'install' && !this.pendingImportArchiveBase64) {
      this.importError = trError('skill_import_changed');
      return;
    }
    this.importBusy = true;
    this.importError = '';
    try {
      const body = op === 'install'
        ? buildSkillImportInstallPayload(res.reference, this.pendingImportArchiveBase64, res.environment)
        : buildSkillImportRefOpPayload(op, res.reference, res.environment);
      const raw = await this.model.repo().call(
        '/api/v1/skills/import',
        'POST',
        body,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        managerHeader(this.activeManager())
      );
      if (!this.mounted) return;
      const parsed = parseSharedSkillImportResult(raw);
      if (op === 'cancel') {
        this.pendingImportArchiveBase64 = '';
        this.importResult = undefined;
        this.pickedArchiveName = '';
        this.importOpen = false;
      } else if (op === 'undo') {
        this.pendingImportArchiveBase64 = '';
        this.importResult = undefined;
        this.pickedArchiveName = '';
        toastCenter.info(tr('skills_import_undone'));
        await this.loadAll();
      } else {
        this.pendingImportArchiveBase64 = '';
        this.importResult = parsed;
        toastCenter.success(tr('skills_import_done').replace('{dest}', parsed?.destination || parsed?.name || ''));
        await this.loadAll();
      }
    } catch (err) {
      if (!this.mounted) return;
      this.importError = trError(err instanceof Error ? err.message : String(err));
    } finally {
      if (this.mounted) this.importBusy = false;
    }
  }

  @Builder
  private importSheetBuilder() {
    Column({ space: Tokens.spaceM }) {
      PersonaSheetHeader({
        title: tr('skills_import_title'),
        closeIdentity: 'settings.skills.import.close',
        onClose: () => {
          this.importOpen = false;
        }
      })

      Column({ space: Tokens.spaceM }) {
        if (this.importError) {
          Text(this.importError)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
            .padding(Tokens.spaceM)
            .width('100%')
            .backgroundColor(Colors.dangerWash)
            .borderRadius(Tokens.radiusCard)
        }

        Button(this.importBusy ? tr('loading') : tr('skills_import_pick_zip'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlBar })
          .enabled(!this.importBusy)
          .accessibilityText(tr('skills_import_pick_zip'))
          .onClick(() => {
            Haptics.tap();
            void this.pickAndPreviewZip();
          })
          .id('settings.skills.import.pick')

        if (this.pickedArchiveName) {
          Text(this.pickedArchiveName)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .width('100%')
        }

        if (this.importResult) {
          Column({ space: Tokens.spaceXs }) {
            Text(this.importResult.name || this.pickedArchiveName)
              .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('cardTitle'))
              .maxFontScale(Tokens.typeMaxScale('cardTitle'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
            if (this.importResult.description) {
              Text(this.importResult.description)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
            }
            if (this.importResult.destination) {
              Text(this.importResult.destination)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
            }
            if (this.importResult.recovery) {
              Text(this.importResult.recovery)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.needs)
            }
          }
          .width('100%')
          .padding(Tokens.spaceM)
          .backgroundColor(Colors.card(true))
          .borderRadius(Tokens.radiusCard)

          if (this.importResult.status === 'installed' || this.importResult.status === 'replaced') {
            Button(tr('skills_import_undo'), { type: ButtonType.Capsule })
              .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlBar })
              .enabled(!this.importBusy)
              .onClick(() => {
                Haptics.tap();
                void this.runImportOp('undo');
              })
              .id('settings.skills.import.undo')
          } else {
            Row({ space: Tokens.spaceS }) {
              Button(tr('cancel'), { type: ButtonType.Capsule })
                .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .layoutWeight(1)
                .constraintSize({ minHeight: Tokens.controlBar })
                .enabled(!this.importBusy)
                .onClick(() => {
                  Haptics.tap();
                  void this.runImportOp('cancel');
                })
              Button(tr('skills_import_preview_install'), { type: ButtonType.Capsule })
                .attributeModifier(ButtonStyles.primaryFor(this.env.isCompactSlab))
                .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonPrimary'))
                .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
                .layoutWeight(1)
                .constraintSize({ minHeight: Tokens.controlBar })
                .enabled(!this.importBusy)
                .onClick(() => {
                  Haptics.tap();
                  void this.runImportOp('install');
                })
                .id('settings.skills.import.confirm')
            }
            .width('100%')
          }
        }
      }
      .width('100%')
      .padding({ left: PhoneStyle.page, right: PhoneStyle.page, bottom: Tokens.spaceXl })
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
  }

  build() {
    Stack() {
      List({ space: Tokens.spaceM }) {
        ListItem() {
          Text(tr('settings_v2_hint_skills'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .width('100%')
        }

        ListItem() {
          Column() {
            PhoneSettingsRow({
              elevated: this.elevated,
              label: tr('skills_saved_prompts_row'),
              symbol: $r('sys.symbol.doc_plaintext'),
              tint: Colors.ai,
              identity: 'settings.skills.saved_prompts',
              last: true,
              action: () => this.onOpenSavedPrompts()
            })
          }
          .width('100%')
          .clip(true)
          .backgroundColor(Colors.card(this.elevated))
          .borderRadius(PhoneStyle.cardRadius)
        }

        if (this.onlineMachines().length === 0) {
          ListItem() {
            PersonaEmptyState({
              symbol: $r('sys.symbol.wand_and_stars'),
              title: tr('skills_cli_section'),
              message: tr('skills_offline_empty'),
              compact: true
            })
          }
        } else {
          ListItem() {
            Column({ space: Tokens.spaceS }) {
              if (this.onlineMachines().length > 1) {
                Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
                  ForEach(this.onlineMachines(), (m: ResourceRow) => {
                    Button(m.title || m.id, { type: ButtonType.Capsule })
                      .constraintSize({ minHeight: Tokens.controlBar })
                      .backgroundColor(this.selectedMachineId === m.id ? Colors.selectedFilterFill : Colors.control)
                      .fontColor(this.selectedMachineId === m.id ? Colors.selectedFilterInk : Colors.ink)
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                      .onClick(() => {
                        Haptics.tap();
                        this.selectedMachineId = m.id;
                        void this.loadAll();
                      })
                  }, (m: ResourceRow) => 'skills.machine:' + m.id)
                }
                .width('100%')
              }

              PersonaSectionLabel({ text: tr('skills_launcher_label') })
              Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
                ForEach(this.availableLaunchers, (launcher: string) => {
                  Button(launcher, { type: ButtonType.Capsule })
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .backgroundColor(this.selectedLauncher === launcher ? Colors.selectedFilterFill : Colors.control)
                    .fontColor(this.selectedLauncher === launcher ? Colors.selectedFilterInk : Colors.ink)
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                    .onClick(() => {
                      Haptics.tap();
                      this.selectedLauncher = launcher;
                      void this.loadAll();
                    })
                }, (launcher: string) => 'skills.launcher:' + launcher)
              }
              .width('100%')
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.card(this.elevated))
            .borderRadius(PhoneStyle.cardRadius)
          }

          ListItem() {
            Column({ space: Tokens.spaceS }) {
              PersonaSectionLabel({
                text: tr('skills_cli_section'),
                trailing: this.cliCatalog ? String(this.cliCatalog.skills.length) : ''
              })
              if (this.cliError) {
                Text(this.cliError)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.danger)
                  .width('100%')
              } else if (this.loadingCli && !this.cliCatalog) {
                Text(tr('loading'))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontColor(Colors.secondary)
              } else {
                if (this.cliCatalog && !this.cliCatalog.complete) {
                  Text(tr('skills_incomplete_warning'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.needs)
                    .width('100%')
                }
                if (!this.cliCatalog || this.cliCatalog.skills.length === 0) {
                  Text(tr('empty'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                } else {
                  ForEach(this.cliCatalog.skills, (skill: CLISkillItem, ix: number) => {
                    Column({ space: Tokens.spaceXxs }) {
                      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, justifyContent: FlexAlign.SpaceBetween }) {
                        Text(skill.name)
                          .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('bodyUi'))
                          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                          .fontWeight(FontWeight.Medium)
                          .fontColor(Colors.ink)
                        PersonaStatusPill({
                          tone: skill.bucket === 'workspace' ? 'ai' : 'neutral',
                          label: tr(skillBucketLabelKey(skill.bucket))
                        })
                      }
                      .width('100%')
                      if (skill.description) {
                        Text(skill.description)
                          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('caption'))
                          .maxFontScale(Tokens.typeMaxScale('caption'))
                          .fontColor(Colors.secondary)
                          .width('100%')
                      }
                      if (skill.location) {
                        Text(skill.location)
                          .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('badge'))
                          .maxFontScale(Tokens.typeMaxScale('badge'))
                          .fontColor(Colors.tertiary)
                          .width('100%')
                      }
                    }
                    .width('100%')
                    .padding({ top: Tokens.spaceS, bottom: Tokens.spaceS })
                    .border({
                      width: ix < (this.cliCatalog?.skills.length || 0) - 1 ? { bottom: 0.5 } : 0,
                      color: Colors.divider
                    })
                  }, (skill: CLISkillItem, ix: number) => skill.id + ':' + skill.bucket + ':' + String(ix))
                }
              }
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.card(this.elevated))
            .borderRadius(PhoneStyle.cardRadius)
          }
        }

        ListItem() {
            Column({ space: Tokens.spaceS }) {
              Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, justifyContent: FlexAlign.SpaceBetween }) {
                PersonaSectionLabel({
                  text: tr('skills_shared_section'),
                  trailing: this.sharedInventory ? String(this.sharedInventory.skills.length) : ''
                })
                Button(tr('skills_import_zip'), { type: ButtonType.Capsule })
                  .attributeModifier(ButtonStyles.secondaryFor(this.env.isCompactSlab))
                  .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .accessibilityText(tr('skills_import_zip'))
                  .onClick(() => {
                    Haptics.tap();
                    this.importError = '';
                    this.importOpen = true;
                  })
                  .id('settings.skills.import')
              }
              .width('100%')

              if (this.sharedError) {
                Text(this.sharedError)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.danger)
                  .width('100%')
              } else if (this.loadingShared && !this.sharedInventory) {
                Text(tr('loading'))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontColor(Colors.secondary)
              } else if (!this.sharedInventory || this.sharedInventory.skills.length === 0) {
                Text(tr('empty'))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
              } else {
                ForEach(this.sharedInventory.skills, (skill: SharedSkillItem, ix: number) => {
                  Column({ space: Tokens.spaceXxs }) {
                    Text(skill.name)
                      .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('bodyUi'))
                      .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                      .fontWeight(FontWeight.Medium)
                      .fontColor(Colors.ink)
                      .width('100%')
                    if (skill.description) {
                      Text(skill.description)
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .fontColor(Colors.secondary)
                        .width('100%')
                    }
                  }
                  .width('100%')
                  .padding({ top: Tokens.spaceS, bottom: Tokens.spaceS })
                  .border({
                    width: ix < (this.sharedInventory?.skills.length || 0) - 1 ? { bottom: 0.5 } : 0,
                    color: Colors.divider
                  })
                }, (skill: SharedSkillItem, ix: number) => 'shared:' + skill.id + ':' + String(ix))
              }

              Text(tr('skills_shared_footer'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
                .width('100%')
            }
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.card(this.elevated))
            .borderRadius(PhoneStyle.cardRadius)
        }
      }
      .cachedCount(5)
      .width('100%')
      .height('100%')
      .padding({ left: PhoneStyle.page, right: PhoneStyle.page, top: Tokens.spaceM, bottom: Tokens.spaceXl })
      .backgroundColor(Colors.listGroup(this.elevated))
      .id('settings.skills')

      Column().width(0).height(0).bindSheet($$this.importOpen, this.importSheetBuilder(), {
        height: SheetSize.MEDIUM,
        showClose: false,
        dragBar: true,
        backgroundColor: Colors.sheetBackground
      })
    }
    .width('100%')
    .height('100%')
  }
}

@ComponentV2
export struct OutboundSafetySettingsSection {
  @Require @Param model: ClientModel;
  @Param elevated: boolean = false;

  build() {
    AgentCommunicationScopesCard({
      model: this.model,
      elevated: this.elevated
    })
  }
}

@ComponentV2
export struct AutonomyAutomationSettingsSection {
  @Require @Param model: ClientModel;
  @Param elevated: boolean = false;

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private autopullIdleDirections: boolean = false;
  @Local private autopullSupported: boolean = false;
  @Local private autopullCanWrite: boolean = true;
  @Local private autopullSaving: boolean = false;
  @Local private autopullError: string = '';
  @Local private auditOpen: boolean = false;

  private mounted: boolean = false;
  private loadSeq: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
    void this.loadProfile();
  }

  aboutToDisappear(): void {
    this.mounted = false;
  }

  @Monitor('model', 'model.connected', 'model.profile', 'model.assistantSettingsRevision')
  onScopeChanged(): void {
    void this.loadProfile();
  }

  private activeManager(): string {
    return (this.model.profile.manager || this.model.rosterDefaultId || '').trim();
  }

  private async loadProfile(): Promise<void> {
    if (!this.mounted || !this.model.connected || this.model.demo) {
      return;
    }
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const manager = this.activeManager();
    const seq = ++this.loadSeq;
    try {
      const res = await owner.repo().call(
        assistantProfilePathForManager(manager),
        'GET',
        undefined,
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        managerHeader(manager)
      );
      if (!this.mounted || seq !== this.loadSeq || owner !== this.model || !owner.owns(generation, scope)) return;
      this.autopullSupported = isAutopullIdleDirectionsSupported(res);
      this.autopullCanWrite = res['read_only'] !== true && res['can_write'] !== false;
      this.autopullIdleDirections = resolveAutopullIdleDirections(res);
      this.autopullError = '';
    } catch (_) {
      // Older hubs without profile fields gracefully hide unsupported toggles while keeping audit sheet usable.
    }
  }

  private canEditAutopull(): boolean {
    return this.autopullCanWrite && !this.autopullSaving && this.model.connected && !this.model.demo;
  }

  private async setAutopullIdleDirections(nextValue: boolean): Promise<void> {
    if (!this.canEditAutopull()) return;
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const scope = owner.scope();
    const manager = this.activeManager();
    const prev = this.autopullIdleDirections;
    this.autopullSaving = true;
    this.autopullError = '';
    this.autopullIdleDirections = nextValue;
    try {
      const res = await owner.repo().call(
        assistantProfilePathForManager(manager),
        'PUT',
        buildAutopullIdleDirectionsPayload(nextValue),
        '',
        undefined,
        false,
        undefined,
        false,
        undefined,
        managerHeader(manager)
      );
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      this.autopullIdleDirections = resolveAutopullIdleDirections(res, nextValue);
      settingsV2StateStore.ingestAssistantRecord(owner, res);
      owner.refreshAssistantSettings().catch(() => undefined);
      Haptics.success();
      toastCenter.success(tr('saved'));
    } catch (err) {
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      Haptics.error();
      this.autopullIdleDirections = prev;
      if (err instanceof HttpFailure) {
        const kind = classifyAutonomyAuditError(err.status, err.code || '', err.rawBody || '');
        const key = autonomyAuditErrorKey(kind);
        if (kind !== 'failed' && key) {
          this.autopullError = tr(key);
        } else if (err.userMessage) {
          this.autopullError = err.userMessage;
        } else {
          const translated = err.code ? trError(err.code) : '';
          this.autopullError = translated && translated !== tr('failed') ? translated : tr('autonomy_error_failed');
        }
      } else {
        this.autopullError = trError(err instanceof Error ? err.message : String(err));
      }
    } finally {
      if (this.mounted) {
        this.autopullSaving = false;
      }
    }
  }

  @Builder auditSheetBuilder() {
    AutonomyAuditSheet({
      model: this.model,
      managerOverride: this.activeManager(),
      onClose: () => { this.auditOpen = false; }
    })
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      if (this.model.connected && !this.model.demo) {
        DiscoveredLaunchersSection({ model: this.model, elevated: this.elevated })
      }
      PersonaSectionLabel({ text: tr('autonomy_audit_title') })

      Column({ space: 0 }) {
        if (this.autopullSupported) {
          Row({ space: Tokens.spaceM }) {
            Column({ space: 2 }) {
              Text(tr('model_led_setting_autopull_idle_directions'))
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
                .width('100%')
              Text(tr('autonomy_autopull_hint'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor(Colors.secondary)
                .width('100%')
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)

            Toggle({ type: ToggleType.Switch, isOn: this.autopullIdleDirections })
              .selectedColor(Colors.action)
              .enabled(this.canEditAutopull())
              .accessibilityText(tr('model_led_setting_autopull_idle_directions'))
              .onChange((checked: boolean) => {
                if (checked !== this.autopullIdleDirections) {
                  void this.setAutopullIdleDirections(checked);
                }
              })
              .id('settings_v2.autonomy.autopull_idle_directions')
          }
          .width('100%')
          .constraintSize({ minHeight: Tokens.touch })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })

          Divider().color(Colors.divider).strokeWidth(Tokens.divider)
        }

        PhoneSettingsRow({
          elevated: this.elevated,
          label: tr('autonomy_audit_title'),
          detail: tr('autonomy_audit_entry_hint'),
          symbol: Symbols.waiting,
          tint: Colors.link,
          identity: 'settings_v2.autonomy.audit',
          last: true,
          action: () => {
            Haptics.selection();
            this.auditOpen = true;
          }
        })
      }
      .width('100%')
      .clip(true)
      .backgroundColor(Colors.card(this.elevated))
      .borderRadius(PhoneStyle.cardRadius)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.cardBorder(this.env.dark),
        radius: PhoneStyle.cardRadius
      })
      .shadow(PhoneStyle.cardElevation(this.env.dark))

      if (this.autopullError) {
        Text(this.autopullError)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.danger)
          .width('100%')
      }

      Column().width(0).height(0).bindSheet($$this.auditOpen, this.auditSheetBuilder(), {
        height: SheetSize.LARGE,
        showClose: false,
        dragBar: true,
        backgroundColor: Colors.sheetBackground
      })
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }
}


@ComponentV2
export struct DiscoveredLaunchersSection {
  @Require @Param model: ClientModel;
  @Param elevated: boolean = false;
  @Local private tools: Record<string, Object>[] = [];
  @Local private loading: boolean = false;
  @Local private saving: boolean = false;
  @Local private unsupported: boolean = false;
  @Local private error: string = '';
  @Local private pendingChanges: Map<string, boolean> = new Map<string, boolean>();
  private mounted: boolean = false;
  private epoch: number = 0;
  private readSeq: number = 0;

  aboutToAppear(): void { this.mounted = true; this.reset(); }
  aboutToDisappear(): void { this.mounted = false; this.epoch++; }

  @Monitor('model', 'model.profile', 'model.connected', 'model.rosterDefaultId', 'model.demo')
  reset(): void {
    this.epoch++;
    this.tools = [];
    this.pendingChanges = new Map<string, boolean>();
    this.error = '';
    this.loading = false;
    this.saving = false;
    this.unsupported = false;
    if (this.mounted && this.model.connected && !this.model.demo) void this.read();
  }

  private manager(): string { return this.model.profile.manager || this.model.rosterDefaultId || ''; }

  private admission(): () => boolean {
    const owner = this.model, manager = this.manager(), epoch = this.epoch;
    const generation = owner.connectionGeneration(), scope = owner.scope();
    return (): boolean => this.mounted && epoch === this.epoch && owner === this.model && owner.connected &&
      !owner.demo && manager === this.manager() && owner.owns(generation, scope);
  }

  private toolKey(row: Record<string, Object>): string {
    return [Wire.text(row, 'machine'), Wire.text(row, 'source'), Wire.text(row, 'launcher')]
      .map((part: string) => encodeURIComponent(part)).join('|');
  }

  private title(row: Record<string, Object>): string {
    const display = Wire.text(row, 'display_name');
    const launcher = Wire.text(row, 'launcher');
    return display && display !== launcher ? display + ' (' + launcher + ')' : launcher;
  }

  private location(row: Record<string, Object>): string {
    const machine = Wire.text(row, 'machine_name');
    const machineId = Wire.text(row, 'machine');
    const source = Wire.text(row, 'source');
    return (machine && machine !== machineId ? machine + ' (' + machineId + ')' : machineId) + ' · ' + source;
  }

  private applyInventory(result: Record<string, Object>): void {
    if (!Array.isArray(result['tools'])) throw new Error('failed');
    this.tools = Wire.rows(result, 'tools').filter((row: Record<string, Object>) =>
      !!Wire.text(row, 'machine') && !!Wire.text(row, 'source') && !!Wire.text(row, 'launcher') &&
      typeof row['enabled'] === 'boolean');
    const unresolved = new Map<string, boolean>();
    for (const row of this.tools) {
      const key = this.toolKey(row), requested = this.pendingChanges.get(key);
      if (requested !== undefined && Wire.bool(row, 'enabled') !== requested) unresolved.set(key, requested);
    }
    this.pendingChanges = unresolved;
  }

  private async read(): Promise<void> {
    const current = this.admission(), seq = ++this.readSeq;
    if (!current()) return;
    this.loading = true;
    this.error = '';
    try {
      const result = await this.model.repo().call('/api/v1/execution/discovered', 'GET', undefined, '', current,
        false, undefined, false, undefined, managerHeader(this.manager()));
      if (current() && seq === this.readSeq) this.applyInventory(result);
    } catch (err) {
      if (!current() || seq !== this.readSeq) return;
      this.unsupported = err instanceof HttpFailure && err.status === 404;
      if (!this.unsupported) this.error = 'failed';
    } finally {
      if (current() && seq === this.readSeq) this.loading = false;
    }
  }

  private canChange(row: Record<string, Object>): boolean {
    return !this.saving && !this.loading && !this.pendingChanges.has(this.toolKey(row)) &&
      (!this.error || this.error === 'pending_action') && !Wire.bool(row, 'hidden');
  }

  private markPending(key: string, enabled: boolean): void {
    const changes = new Map<string, boolean>(this.pendingChanges);
    changes.set(key, enabled);
    this.pendingChanges = changes;
  }

  private confirm(row: Record<string, Object>): void {
    const current = this.admission(), next = !Wire.bool(row, 'enabled'), key = this.toolKey(row);
    if (!current() || !this.canChange(row)) return;
    this.getUIContext().showAlertDialog({
      title: tr(next ? 'wave44b_enable_tool' : 'wave44b_disable_tool').replace('{tool}', this.title(row)),
      message: this.location(row),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: { value: tr('confirm'), action: () => {
        if (current() && this.tools.some((tool: Record<string, Object>) =>
          this.toolKey(tool) === key && this.canChange(tool) && Wire.bool(tool, 'enabled') !== next)) {
          void this.save(row, next, current);
        }
      } }
    });
  }

  private async save(row: Record<string, Object>, enabled: boolean, current: () => boolean): Promise<void> {
    const key = this.toolKey(row);
    this.saving = true;
    this.error = '';
    try {
      const body = Wire.payload(['machine', 'source', 'launcher', 'enabled'],
        [Wire.text(row, 'machine'), Wire.text(row, 'source'), Wire.text(row, 'launcher'), enabled]);
      const result = await this.model.repo().call('/api/v1/execution/discovered', 'PUT', body, '', current,
        false, undefined, false, undefined, managerHeader(this.manager()));
      if (!current()) return;
      this.markPending(key, enabled);
      if (Array.isArray(result['tools'])) this.applyInventory(result);
      if (this.pendingChanges.has(key)) await this.read();
    } catch (err) {
      if (!current()) return;
      if (err instanceof HttpFailure && err.code === 'pending_action') {
        // A previous PUT owns this path. No request was sent for this tool.
        this.error = 'pending_action';
      } else if (err instanceof HttpFailure && (err.status === 202 || err.resultUnknown)) {
        this.markPending(key, enabled);
        await this.read();
      } else {
        this.error = 'failed';
      }
    } finally {
      if (current()) this.saving = false;
    }
  }

  build() {
    if (!this.unsupported) {
      Column({ space: Tokens.spaceS }) {
        PersonaSectionLabel({ text: tr('wave44b_discovered_title') })
        if (this.loading || this.saving) LoadingProgress().width(Tokens.touch).height(Tokens.touch)
        ForEach(this.tools, (row: Record<string, Object>) => {
          Row({ space: Tokens.spaceS }) {
            Column({ space: Tokens.spaceXxs }) {
              Text(this.title(row))
                .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
              Text(this.location(row))
                .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
            }.layoutWeight(1).alignItems(HorizontalAlign.Start)
            Toggle({ type: ToggleType.Switch, isOn: Wire.bool(row, 'enabled') })
              .selectedColor(Colors.action).hitTestBehavior(HitTestMode.None).focusable(false).accessibilityLevel('no')
          }.width('100%').constraintSize({ minHeight: Tokens.touch }).focusable(true)
            .accessibilityGroup(true).accessibilityRole(AccessibilityRoleType.SWITCH)
            .accessibilityText(this.title(row) + ' · ' + this.location(row)).accessibilityChecked(Wire.bool(row, 'enabled'))
            .enabled(this.canChange(row))
            .onClick(() => this.confirm(row))
        }, (row: Record<string, Object>) => [this.toolKey(row), this.title(row), this.location(row), String(row['hidden']), String(row['enabled'])].join('\u0000'))
        if (this.error || this.pendingChanges.size > 0 || (!this.loading && !this.tools.length)) {
          Text(tr(this.error || (this.pendingChanges.size > 0 ? 'wave44b_discovered_pending' : 'wave44b_discovered_empty')))
            .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(this.error ? Colors.danger : Colors.secondary)
        }
        if (this.error || this.pendingChanges.size > 0) {
          Button(tr('agent_comm_pending_retry'), { buttonStyle: ButtonStyleMode.TEXTUAL })
            .fontSize(Tokens.typeSize('buttonSecondary', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .constraintSize({ minHeight: Tokens.touch }).accessibilityText(tr('agent_comm_pending_retry'))
            .enabled(!this.loading && !this.saving).onClick(() => { void this.read(); })
        }
      }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceM)
        .backgroundColor(Colors.card(this.elevated)).borderRadius(PhoneStyle.cardRadius)
        .id('settings.discovered_launchers')
    }
  }
}
