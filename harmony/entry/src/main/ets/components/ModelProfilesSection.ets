import { Colors } from '../design/Colors';
import { ButtonStyles, SelectStyles } from '../design/Controls';
import { modelProviderOptionLabels } from '../core/ModelProviderLabels';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneSectionTitle, PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { tr, trError } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import {
  buildCaptureInput,
  candidateProvidersForPurpose,
  cloneProfileDraft,
  computeApplyDrift,
  DescribedProfileChange,
  describeProfileChange,
  draftToSaveInput,
  hubSupportsPermissionMode,
  isDraftDirty,
  LauncherFieldEntry,
  launcherFieldLabel,
  launcherModelsEntries,
  MAX_PROFILES,
  MAX_TIERS,
  ModelProfile,
  ModelProfileBinding,
  ModelProfileDraft,
  ModelProfileLauncherModels,
  ModelProfilePurposeDraft,
  ModelProfilesCatalog,
  ModelProfileTier,
  ModelProfileTierDraft,
  ModelProfileUndo,
  ModelProviderInfo,
  ModelPurposeInfo,
  NewProfileValidation,
  parseModelProfilesCatalog,
  PERMISSION_MODES,
  ProfileApplyDrift,
  profileDisplayName,
  profileEffortOptions,
  profilePurposeEffortOptions,
  profileToDraft,
  purposeLabel,
  purposeSummary,
  shouldConfirmApply,
  showsPurposePermissionMode,
  showsTierPermissionMode,
  sortedPurposesOfProfile,
  SortedPurposeEntry,
  suggestProfileId,
  TIER_SPEEDS,
  tierPolicyTags,
  tierRunsSummary,
  trimOrUndefined,
  validateNewProfile,
  validateProfileDraft
} from '../core/ModelProfiles';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { HttpFailure } from '../platform/HubTransport';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

function profilePath(id: string): string {
  return '/api/v1/model-profiles/' + encodeURIComponent(id);
}

interface LauncherChoiceOption {
  id: string;
  title: string;
}

function toPurposeInfoList(rows: Record<string, Object>[]): ModelPurposeInfo[] {
  return rows.map((row: Record<string, Object>): ModelPurposeInfo => {
    const effRec = Wire.object(row, 'effective');
    const eff: ModelProfileBinding | undefined = Object.keys(effRec).length > 0 ? {
      provider: Wire.text(effRec, 'provider') || undefined,
      model: Wire.text(effRec, 'model') || undefined,
      effort: Wire.text(effRec, 'effort') || undefined,
      permission_mode: Wire.text(effRec, 'permission_mode') || undefined
    } : undefined;
    const fields = Array.isArray(row['fields']) ? Wire.strings(row, 'fields') : undefined;
    const providerIds = Array.isArray(row['provider_ids']) ? Wire.strings(row, 'provider_ids') : undefined;
    return {
      id: Wire.text(row, 'id'),
      name: Wire.text(row, 'name', Wire.text(row, 'id')),
      kind: Wire.text(row, 'kind') || undefined,
      fields: fields,
      provider_ids: providerIds,
      effective: eff
    };
  }).filter((p: ModelPurposeInfo): boolean => !!p.id);
}

function toProviderInfoList(rows: Record<string, Object>[]): ModelProviderInfo[] {
  return rows.map((row: Record<string, Object>): ModelProviderInfo => ({
    id: Wire.text(row, 'id'),
    name: Wire.text(row, 'name', Wire.text(row, 'id')),
    kind: Wire.text(row, 'kind') || undefined,
    agent: Wire.text(row, 'agent') || undefined,
    source: Wire.text(row, 'source') || undefined,
    api: Wire.text(row, 'api') || undefined,
    model: Wire.text(row, 'model') || undefined,
    hidden: Wire.bool(row, 'hidden')
  })).filter((p: ModelProviderInfo): boolean => !!p.id);
}

function isStatus(err: Object, code: number): boolean {
  if (err instanceof HttpFailure) return err.status === code;
  const rec = err as Record<string, Object>;
  return typeof rec['status'] === 'number' && rec['status'] === code;
}

function errorText(err: Object): string {
  if (err instanceof HttpFailure) {
    if (err.userMessage) return err.userMessage;
    if (err.code) return trError(err.code);
  }
  const e = err as Error;
  return e && e.message ? e.message : tr('failed');
}

function profileEffortLabel(effort: string): string {
  if (effort === 'minimal') return tr('session_effort_minimal');
  if (effort === 'ultra') return tr('session_effort_ultra');
  return effort || tr('mp_follow_default');
}

@ComponentV2
export struct ModelProfilesSection {
  @Require @Param model: ClientModel;
  @Param purposes: Record<string, Object>[] = [];
  @Param providers: Record<string, Object>[] = [];
  @Param refreshRevision: number = 0;
  @Event onCatalogChanged: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private catalog: ModelProfilesCatalog | undefined = undefined;
  @Local private loading: boolean = false;
  @Local private unsupported: boolean = false;
  @Local private loadError: string = '';
  @Local private actionError: string = '';
  @Local private conflict: boolean = false;
  @Local private busyAction: string = '';
  @Local private syncKey: number = 0;
  @Local private selectedProfileId: string = '';
  @Local private detailSheetOpen: boolean = false;
  @Local private createSheetOpen: boolean = false;

  private loadSerial: number = 0;
  private activeOwnerKey: string = '';

  aboutToAppear(): void {
    this.syncAndLoad(true);
  }

  @Monitor('model.connected', 'model.demo', 'model.profile', 'refreshRevision')
  ownerOrRevisionChanged(): void {
    this.syncAndLoad(false);
  }

  private ownerKey(): string {
    return JSON.stringify([this.model.scope(), this.model.profile.id, this.model.profile.manager, this.model.demo]);
  }

  private syncAndLoad(force: boolean): void {
    const key = this.ownerKey();
    if (key !== this.activeOwnerKey) {
      this.activeOwnerKey = key;
      this.catalog = undefined;
      this.unsupported = false;
      this.loadError = '';
      this.actionError = '';
      this.conflict = false;
      this.detailSheetOpen = false;
      this.createSheetOpen = false;
      this.selectedProfileId = '';
      this.loadCatalog().catch(() => undefined);
      return;
    }
    if (force || this.catalog === undefined) {
      this.loadCatalog().catch(() => undefined);
    }
  }

  private async loadCatalog(): Promise<ModelProfilesCatalog | undefined> {
    const owner = this.model;
    if (!owner.connected && !owner.demo) return undefined;
    const key = this.ownerKey();
    const scope = owner.scope();
    const generation = owner.connectionGeneration();
    const serial = ++this.loadSerial;
    if (this.catalog === undefined) this.loading = true;
    this.loadError = '';
    try {
      const raw = await owner.repo().call('/api/v1/model-profiles');
      if (serial !== this.loadSerial || key !== this.ownerKey() || !owner.owns(generation, scope)) return undefined;
      const parsed = parseModelProfilesCatalog(raw);
      this.catalog = parsed;
      this.unsupported = false;
      this.loadError = '';
      this.conflict = false;
      this.syncKey++;
      return parsed;
    } catch (err) {
      if (serial !== this.loadSerial || key !== this.ownerKey() || !owner.owns(generation, scope)) return undefined;
      if (isStatus(err as Object, 404)) {
        this.catalog = undefined;
        this.unsupported = true;
        this.loadError = '';
      } else {
        this.loadError = errorText(err as Object);
      }
      return undefined;
    } finally {
      if (serial === this.loadSerial) this.loading = false;
    }
  }

  private activeProfile(): ModelProfile | undefined {
    if (!this.catalog || !this.catalog.active) return undefined;
    return this.catalog.profiles.find((p: ModelProfile): boolean => p.id === this.catalog!.active);
  }

  private selectedProfile(): ModelProfile | undefined {
    if (!this.catalog || !this.selectedProfileId) return undefined;
    return this.catalog.profiles.find((p: ModelProfile): boolean => p.id === this.selectedProfileId);
  }

  private clearErrors(): void {
    this.loadError = '';
    this.actionError = '';
    this.conflict = false;
  }

  private async applyProfile(id: string): Promise<boolean> {
    if (this.busyAction) return false;
    const owner = this.model, scope = owner.scope(), generation = owner.connectionGeneration();
    this.busyAction = 'apply';
    this.actionError = '';
    this.conflict = false;
    try {
      const raw = await owner.repo().call(profilePath(id) + '/apply', 'POST', {});
      if (!owner.owns(generation, scope)) return false;
      this.catalog = parseModelProfilesCatalog(raw);
      this.syncKey++;
      Haptics.success();
      toastCenter.success(tr('mp_applied_toast'));
      this.onCatalogChanged();
      return true;
    } catch (err) {
      if (owner.owns(generation, scope)) {
        this.actionError = errorText(err as Object);
        Haptics.error();
      }
      return false;
    } finally {
      this.busyAction = '';
    }
  }

  private async rollbackProfile(): Promise<boolean> {
    if (this.busyAction) return false;
    const owner = this.model, scope = owner.scope(), generation = owner.connectionGeneration();
    this.busyAction = 'rollback';
    this.actionError = '';
    this.conflict = false;
    try {
      const raw = await owner.repo().call('/api/v1/model-profiles/rollback', 'POST', {});
      if (!owner.owns(generation, scope)) return false;
      this.catalog = parseModelProfilesCatalog(raw);
      this.syncKey++;
      Haptics.success();
      toastCenter.success(tr('mp_applied_toast'));
      this.onCatalogChanged();
      return true;
    } catch (err) {
      if (owner.owns(generation, scope)) {
        this.actionError = errorText(err as Object);
        Haptics.error();
      }
      return false;
    } finally {
      this.busyAction = '';
    }
  }

  private async deactivateProfile(): Promise<boolean> {
    if (this.busyAction) return false;
    const owner = this.model, scope = owner.scope(), generation = owner.connectionGeneration();
    this.busyAction = 'deactivate';
    this.actionError = '';
    this.conflict = false;
    try {
      const raw = await owner.repo().call('/api/v1/model-profiles/deactivate', 'POST', {});
      if (!owner.owns(generation, scope)) return false;
      this.catalog = parseModelProfilesCatalog(raw);
      this.syncKey++;
      Haptics.success();
      toastCenter.success(tr('mp_deactivated_toast'));
      this.onCatalogChanged();
      return true;
    } catch (err) {
      if (owner.owns(generation, scope)) {
        this.actionError = errorText(err as Object);
        Haptics.error();
      }
      return false;
    } finally {
      this.busyAction = '';
    }
  }

  private async saveProfile(id: string, input: Record<string, Object>, actionName: string = 'save'): Promise<boolean> {
    if (this.busyAction) return false;
    const owner = this.model, scope = owner.scope(), generation = owner.connectionGeneration();
    this.busyAction = actionName;
    this.actionError = '';
    this.conflict = false;
    try {
      const raw = await owner.repo().call(profilePath(id), 'PUT', input);
      if (!owner.owns(generation, scope)) return false;
      this.catalog = parseModelProfilesCatalog(raw);
      this.syncKey++;
      this.onCatalogChanged();
      return true;
    } catch (err) {
      if (owner.owns(generation, scope)) {
        if (isStatus(err as Object, 409)) {
          this.conflict = true;
          this.actionError = tr('mp_conflict');
        } else {
          this.actionError = errorText(err as Object);
        }
        Haptics.error();
      }
      return false;
    } finally {
      this.busyAction = '';
    }
  }

  private async captureProfile(profile: ModelProfile, revision?: number): Promise<boolean> {
    const rev = revision !== undefined ? revision : (this.catalog?.revision ?? 0);
    const input = buildCaptureInput(rev, profileDisplayName(profile), profile.description);
    const ok = await this.saveProfile(profile.id, input, 'capture');
    if (ok) {
      Haptics.success();
      toastCenter.success(tr('mp_captured_toast'));
    }
    return ok;
  }

  private async captureActiveAndApply(active: ModelProfile, target: ModelProfile): Promise<boolean> {
    if (this.busyAction) return false;
    const rev = this.catalog?.revision ?? 0;
    const capInput = buildCaptureInput(rev, profileDisplayName(active), active.description);
    const captured = await this.saveProfile(active.id, capInput, 'captureAndApply');
    if (!captured) return false;
    return this.applyProfile(target.id);
  }

  private async saveAndApply(id: string, input: Record<string, Object>): Promise<boolean> {
    const saved = await this.saveProfile(id, input, 'saveAndApply');
    if (!saved) return false;
    return this.applyProfile(id);
  }

  private async createProfile(id: string, name: string, description: string): Promise<boolean> {
    const rev = this.catalog?.revision ?? 0;
    const input = buildCaptureInput(rev, name, description);
    const ok = await this.saveProfile(id, input, 'create');
    if (ok) {
      Haptics.success();
      toastCenter.success(tr('mp_created_toast'));
    }
    return ok;
  }

  private async deleteProfile(id: string): Promise<boolean> {
    if (this.busyAction) return false;
    const owner = this.model, scope = owner.scope(), generation = owner.connectionGeneration();
    const rev = this.catalog?.revision;
    const path = rev !== undefined ? profilePath(id) + '?revision=' + String(rev) : profilePath(id);
    this.busyAction = 'delete';
    this.actionError = '';
    this.conflict = false;
    try {
      const raw = await owner.repo().call(path, 'DELETE', {});
      if (!owner.owns(generation, scope)) return false;
      this.catalog = parseModelProfilesCatalog(raw);
      this.syncKey++;
      Haptics.success();
      toastCenter.success(tr('mp_deleted_toast'));
      this.onCatalogChanged();
      return true;
    } catch (err) {
      if (owner.owns(generation, scope)) {
        if (isStatus(err as Object, 409)) {
          this.conflict = true;
          this.actionError = tr('mp_conflict');
        } else {
          this.actionError = errorText(err as Object);
        }
        Haptics.error();
      }
      return false;
    } finally {
      this.busyAction = '';
    }
  }

  private changeSummary(profile: ModelProfile): string {
    if (profile.changes.length === 0) return tr('mp_matches_current');
    return tr('mp_changes_count').replace('{count}', String(profile.changes.length));
  }

  private rollbackTargetName(undo: ModelProfileUndo, profiles: readonly ModelProfile[]): string {
    const to = trimOrUndefined(undo.to);
    if (!to) return tr('mp_custom');
    const found = profiles.find((p: ModelProfile): boolean => p.id === to);
    return found ? profileDisplayName(found) : to;
  }

  private sectionFooterText(catalog: ModelProfilesCatalog): string {
    const base = tr('mp_footer');
    if (!trimOrUndefined(catalog.active)) {
      return base + ' ' + tr('mp_footer_inactive');
    }
    return base;
  }

  @Builder private detailSheetBuilder() {
    ModelProfileSheet({
      profile: this.selectedProfile(),
      activeProfile: this.activeProfile(),
      revision: this.catalog?.revision ?? 0,
      syncKey: this.syncKey,
      purposes: toPurposeInfoList(this.purposes),
      providers: toProviderInfoList(this.providers),
      busyAction: this.busyAction,
      actionError: this.actionError,
      conflict: this.conflict,
      onClearErrors: () => { this.clearErrors(); },
      onReload: () => { this.clearErrors(); this.loadCatalog().catch(() => undefined); },
      onApplyDirect: async (id: string): Promise<void> => {
        if (await this.applyProfile(id)) this.detailSheetOpen = false;
      },
      onCapture: async (p: ModelProfile, rev?: number): Promise<boolean> => {
        return this.captureProfile(p, rev);
      },
      onCaptureAndApply: async (active: ModelProfile, target: ModelProfile): Promise<void> => {
        if (await this.captureActiveAndApply(active, target)) this.detailSheetOpen = false;
      },
      onSave: async (id: string, input: Record<string, Object>): Promise<boolean> => {
        const ok = await this.saveProfile(id, input, 'save');
        if (ok) {
          Haptics.success();
          toastCenter.success(tr('mp_saved_toast'));
        }
        return ok;
      },
      onSaveAndApply: async (id: string, input: Record<string, Object>): Promise<void> => {
        if (await this.saveAndApply(id, input)) this.detailSheetOpen = false;
      },
      onDeactivate: async (): Promise<void> => {
        if (await this.deactivateProfile()) this.detailSheetOpen = false;
      },
      onDelete: async (id: string): Promise<void> => {
        if (await this.deleteProfile(id)) this.detailSheetOpen = false;
      },
      onClose: () => {
        if (!this.busyAction) {
          this.clearErrors();
          this.detailSheetOpen = false;
        }
      }
    })
  }

  @Builder private createSheetBuilder() {
    CreateModelProfileSheet({
      existingIds: (this.catalog?.profiles || []).map((p: ModelProfile): string => p.id),
      busy: !!this.busyAction,
      actionError: this.actionError,
      conflict: this.conflict,
      onReload: () => { this.clearErrors(); this.loadCatalog().catch(() => undefined); },
      onCreate: async (id: string, name: string, description: string): Promise<void> => {
        if (await this.createProfile(id, name, description)) {
          this.createSheetOpen = false;
        }
      },
      onClose: () => {
        if (!this.busyAction) {
          this.clearErrors();
          this.createSheetOpen = false;
        }
      }
    })
  }

  build() {
    if (!this.unsupported) {
      Column() {
      Column({ space: Tokens.spaceS }) {
        if (this.catalog) {
          PhoneSectionTitle({ text: tr('mp_section_title') })
          Column({ space: 0 }) {
            ForEach(this.catalog.profiles.slice(), (profile: ModelProfile, index: number) => {
              Button({ type: ButtonType.Normal }) {
                Row({ space: Tokens.spaceM }) {
                  Column({ space: Tokens.spaceXxs }) {
                    Row({ space: Tokens.spaceS }) {
                      Text(profileDisplayName(profile))
                        .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('cardTitle'))
                        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                        .fontWeight(FontWeight.Medium)
                        .fontColor(Colors.ink)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                      if (profile.active) {
                        PersonaStatusPill({ tone: 'unread', label: tr('mp_active_badge') })
                      }
                    }.width('100%').alignItems(VerticalAlign.Center)

                    if (trimOrUndefined(profile.description)) {
                      Text(trimOrUndefined(profile.description)!)
                        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .fontColor(Colors.secondary)
                        .maxLines(2)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                    }

                    Text(this.changeSummary(profile))
                      .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('label'))
                      .maxFontScale(Tokens.typeMaxScale('label'))
                      .fontFeature(Tokens.tabularNumerals)
                      .fontColor(profile.active && profile.changes.length > 0 ? Colors.needs : Colors.secondary)
                      .maxLines(1)
                  }
                  .alignItems(HorizontalAlign.Start)
                  .layoutWeight(1)

                  SymbolGlyph(Symbols.expand)
                    .fontSize('14vp')
                    .fontColor([Colors.secondary])
                    .accessibilityLevel('no')
                }
                .width('100%')
                .constraintSize({ minHeight: Tokens.touch })
                .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceM })
              }
              .buttonStyle(ButtonStyleMode.TEXTUAL)
              .backgroundColor(Color.Transparent)
              .width('100%')
              .enabled(!this.busyAction)
              .onClick(() => {
                Haptics.tap();
                this.clearErrors();
                this.selectedProfileId = profile.id;
                this.detailSheetOpen = true;
              })
              .id('model-profile-row-' + profile.id)

              if (index < this.catalog!.profiles.length - 1 || this.catalog!.rollback || this.activeProfile() || this.catalog!.profiles.length < MAX_PROFILES) {
                Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              }
            }, (profile: ModelProfile) => profile.id + ':' + (profile.active ? '1' : '0') + ':' + String(profile.changes.length))

            if (this.catalog.rollback) {
              Row({ space: Tokens.spaceM }) {
                Column({ space: Tokens.spaceXxs }) {
                  Text(tr('mp_rollback'))
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontColor(Colors.ink)
                  Text(this.rollbackTargetName(this.catalog.rollback, this.catalog.profiles))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                }.alignItems(HorizontalAlign.Start).layoutWeight(1)

                Button(this.busyAction === 'rollback' ? '...' : tr('mp_rollback'), { type: ButtonType.Capsule })
                  .attributeModifier(ButtonStyles.secondary)
                  .enabled(!this.busyAction)
                  .onClick(() => {
                    Haptics.tap();
                    this.clearErrors();
                    this.rollbackProfile().catch(() => undefined);
                  })
                  .id('model-profile-rollback')
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.touch })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })

              if (this.activeProfile() || this.catalog.profiles.length < MAX_PROFILES) {
                Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              }
            }

            if (this.activeProfile()) {
              Button({ type: ButtonType.Normal }) {
                Row({ space: Tokens.spaceM }) {
                  SymbolGlyph($r('sys.symbol.stop_circle'))
                    .fontSize('18vp')
                    .fontColor([Colors.secondary])
                  Text(this.busyAction === 'deactivate' ? '...' : tr('mp_deactivate'))
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontColor(Colors.ink)
                    .layoutWeight(1)
                }
                .width('100%')
                .constraintSize({ minHeight: Tokens.touch })
                .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })
              }
              .buttonStyle(ButtonStyleMode.TEXTUAL)
              .backgroundColor(Color.Transparent)
              .width('100%')
              .enabled(!this.busyAction)
              .onClick(() => {
                Haptics.tap();
                this.clearErrors();
                this.deactivateProfile().catch(() => undefined);
              })
              .id('model-profile-deactivate')

              if (this.catalog.profiles.length < MAX_PROFILES) {
                Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: Tokens.spaceL })
              }
            }

            if (this.catalog.profiles.length < MAX_PROFILES) {
              Button({ type: ButtonType.Normal }) {
                Row({ space: Tokens.spaceM }) {
                  SymbolGlyph(Symbols.plus)
                    .fontSize('18vp')
                    .fontColor([Colors.link])
                  Text(tr('mp_new_scheme'))
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontColor(Colors.link)
                    .layoutWeight(1)
                }
                .width('100%')
                .constraintSize({ minHeight: Tokens.touch })
                .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceS })
              }
              .buttonStyle(ButtonStyleMode.TEXTUAL)
              .backgroundColor(Color.Transparent)
              .width('100%')
              .enabled(!this.busyAction)
              .onClick(() => {
                Haptics.tap();
                this.clearErrors();
                this.createSheetOpen = true;
              })
              .id('model-profile-new-button')
            }
          }
          .width('100%')
          .backgroundColor(Colors.card(false))
          .borderRadius(PhoneStyle.cardRadius)
          .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
          .shadow(PhoneStyle.cardElevation(this.env.dark))
          .clip(true)

          Text(this.sectionFooterText(this.catalog))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS, bottom: Tokens.spaceS })
        } else if (this.loadError) {
          PhoneSectionTitle({ text: tr('mp_section_title') })
          Column({ space: Tokens.spaceS }) {
            Button(tr('retry'), { buttonStyle: ButtonStyleMode.TEXTUAL })
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .constraintSize({ minHeight: Tokens.controlBar })
              .onClick(() => {
                Haptics.tap();
                this.loadCatalog().catch(() => undefined);
              })
              .id('model-profiles-retry')
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
          .padding(Tokens.spaceL)
          .backgroundColor(Colors.card(false))
          .borderRadius(PhoneStyle.cardRadius)
        } else if (this.loading) {
          PhoneSectionTitle({ text: tr('mp_section_title') })
          LoadingProgress().width(Tokens.touch).height(Tokens.touch)
        }
        if ((this.actionError && !this.detailSheetOpen && !this.createSheetOpen) || (!this.catalog && this.loadError)) {
          Text(this.catalog ? this.actionError : this.loadError)
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.danger)
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
            .id('model-profiles-action-error')
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .bindSheet($$this.detailSheetOpen, this.detailSheetBuilder(), {
        height: SheetSize.LARGE,
        showClose: false,
        onWillDismiss: (dismiss: DismissSheetAction) => {
          if (!this.busyAction) {
            this.clearErrors();
            dismiss.dismiss();
          }
        }
      })
      }
      .width('100%')
      .bindSheet($$this.createSheetOpen, this.createSheetBuilder(), {
        height: SheetSize.MEDIUM,
        showClose: false,
        onWillDismiss: (dismiss: DismissSheetAction) => {
          if (!this.busyAction) {
            this.clearErrors();
            dismiss.dismiss();
          }
        }
      })
    }
  }
}

@ComponentV2
export struct ModelProfileSheet {
  @Param profile: ModelProfile | undefined = undefined;
  @Param activeProfile: ModelProfile | undefined = undefined;
  @Param revision: number = 0;
  @Param syncKey: number = 0;
  @Param purposes: ModelPurposeInfo[] = [];
  @Param providers: ModelProviderInfo[] = [];
  @Param busyAction: string = '';
  @Param actionError: string = '';
  @Param conflict: boolean = false;
  @Event onClearErrors: () => void = () => {};
  @Event onReload: () => void = () => {};
  @Event onApplyDirect: (id: string) => Promise<void> = async () => {};
  @Event onCapture: (p: ModelProfile, rev?: number) => Promise<boolean> = async () => false;
  @Event onCaptureAndApply: (active: ModelProfile, target: ModelProfile) => Promise<void> = async () => {};
  @Event onSave: (id: string, input: Record<string, Object>) => Promise<boolean> = async () => false;
  @Event onSaveAndApply: (id: string, input: Record<string, Object>) => Promise<void> = async () => {};
  @Event onDeactivate: () => Promise<void> = async () => {};
  @Event onDelete: (id: string) => Promise<void> = async () => {};
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private mode: 'detail' | 'confirm' | 'edit' = 'detail';
  @Local private confirmingDelete: boolean = false;
  @Local private editRevision: number = 0;
  @Local private draft: ModelProfileDraft = {
    name: '',
    description: '',
    purposeOrder: [],
    purposes: {},
    launchers: {},
    tiers: []
  };
  @Local private initialDraft: ModelProfileDraft = {
    name: '',
    description: '',
    purposeOrder: [],
    purposes: {},
    launchers: {},
    tiers: []
  };
  @Local private draftTick: number = 0;
  private syncedToken: string = '';
  private tierCounter: number = 0;

  @Monitor('profile', 'revision', 'syncKey')
  syncDraftWhenReloaded(): void {
    if (this.mode === 'edit' && this.profile) {
      const token = `${this.profile.id}:${this.revision}:${this.syncKey}`;
      if (token !== this.syncedToken) {
        this.loadEditDraft(this.profile);
      }
    }
  }

  private loadEditDraft(p: ModelProfile): void {
    this.editRevision = this.revision;
    const purposeIds = this.purposes.map((item: ModelPurposeInfo): string => item.id);
    this.initialDraft = profileToDraft(p, purposeIds);
    this.draft = profileToDraft(p, purposeIds);
    this.syncedToken = `${p.id}:${this.editRevision}:${this.syncKey}`;
    this.draftTick++;
  }

  private mutatePurpose(purposeId: string, updater: (entry: ModelProfilePurposeDraft) => void): void {
    const nextPurposes: Record<string, ModelProfilePurposeDraft> = {};
    for (const k of Object.keys(this.draft.purposes)) {
      const src = this.draft.purposes[k];
      nextPurposes[k] = {
        included: src.included,
        provider: src.provider,
        model: src.model,
        effort: src.effort,
        permissionMode: src.permissionMode,
        orchestrator: src.orchestrator
      };
    }
    const current = nextPurposes[purposeId] || {
      included: false,
      provider: '',
      model: '',
      effort: '',
      permissionMode: ''
    };
    updater(current);
    nextPurposes[purposeId] = current;
    this.draft = cloneProfileDraft(this.draft, { purposes: nextPurposes });
    this.draftTick++;
  }

  private mutateTier(tierId: string, updater: (tier: ModelProfileTierDraft) => void): void {
    const nextTiers = this.draft.tiers.map((t: ModelProfileTierDraft): ModelProfileTierDraft => {
      const copy: ModelProfileTierDraft = {
        id: t.id,
        originalName: t.originalName,
        originalModel: t.originalModel,
        name: t.name,
        launcher: t.launcher,
        model: t.model,
        effort: t.effort,
        permissionMode: t.permissionMode,
        speed: t.speed,
        description: t.description,
        orchestrator: t.orchestrator
      };
      if (copy.id === tierId) updater(copy);
      return copy;
    });
    this.draft = cloneProfileDraft(this.draft, { tiers: nextTiers });
    this.draftTick++;
  }

  private currentProblems(): string[] {
    const _tick = this.draftTick;
    return validateProfileDraft(this.draft, this.providers, this.purposes);
  }

  private canSaveEdit(): boolean {
    const _tick = this.draftTick;
    return !this.busyAction && !this.conflict && this.currentProblems().length === 0 && isDraftDirty(this.draft, this.initialDraft);
  }

  private tierLauncherOptions(current: string): LauncherChoiceOption[] {
    const list: LauncherChoiceOption[] = this.providers
      .filter((p: ModelProviderInfo): boolean => p.kind === 'launcher' && p.id.startsWith('launcher.') && p.hidden !== true)
      .map((p: ModelProviderInfo): LauncherChoiceOption => ({
        id: p.id.slice('launcher.'.length),
        title: p.name
      }));
    if (!list.some((o: LauncherChoiceOption): boolean => o.id === 'claude')) {
      list.push({ id: 'claude', title: 'Claude Code' });
    }
    const trimmed = current.trim();
    if (trimmed && !list.some((o: LauncherChoiceOption): boolean => o.id === trimmed)) {
      list.push({ id: trimmed, title: trimmed });
    }
    return list;
  }

  private selectOptions(values: string[]): SelectOption[] {
    return values.map((v: string): SelectOption => ({ value: v }));
  }

  private purposeProviderCandidates(purposeId: string): ModelProviderInfo[] {
    return candidateProvidersForPurpose(purposeId, this.purposes, this.providers, this.draft.purposes[purposeId].provider);
  }

  private purposeProviderOptions(purposeId: string): SelectOption[] {
    const labels = modelProviderOptionLabels(this.purposeProviderCandidates(purposeId), tr('model_provider_hidden'));
    return this.selectOptions([tr('mp_follow_default')].concat(Array.from(labels.values())));
  }

  private purposeProviderValue(purposeId: string): string {
    const id = this.draft.purposes[purposeId].provider;
    if (!id) return tr('mp_follow_default');
    return modelProviderOptionLabels(this.purposeProviderCandidates(purposeId), tr('model_provider_hidden')).get(id) || id;
  }

  @Builder private effortSelect(levels: string[], current: string, onChange: (effort: string) => void) {
    Select(this.selectOptions([tr('mp_follow_default')].concat(levels.map(profileEffortLabel))))
      .attributeModifier(SelectStyles.inline)
      .value(profileEffortLabel(current))
      .onSelect((idx: number) => { onChange(idx <= 0 ? '' : (levels[idx - 1] || '')); })
  }

  private sheetTitle(): string {
    if (!this.profile) return tr('mp_not_found');
    if (this.mode === 'confirm') return tr('mp_apply_confirm_title');
    if (this.mode === 'edit') return tr('mp_edit') + ' · ' + profileDisplayName(this.profile);
    return profileDisplayName(this.profile);
  }

  @Builder private errorBanner(errorId: string) {
    if (this.actionError) {
      Column({ space: Tokens.spaceS }) {
        Text(this.actionError)
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.danger)
          .id(errorId)
        if (this.conflict) {
          Button(tr('mp_reload'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.secondary)
            .width('100%')
            .enabled(!this.busyAction)
            .onClick(() => {
              Haptics.tap();
              this.onReload();
            })
            .id('model-profile-reload-button')
        }
      }.width('100%').alignItems(HorizontalAlign.Start)
    }
  }

  @Builder private detailBody(profile: ModelProfile) {
    Scroll() {
      Column({ space: Tokens.spaceM }) {
        // Overview & Drift
        Column({ space: Tokens.spaceS }) {
          if (trimOrUndefined(profile.description)) {
            Text(trimOrUndefined(profile.description)!)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
          }
          Row({ space: Tokens.spaceS }) {
            Text(profile.changes.length === 0 ? tr('mp_matches_current') : tr('mp_changes_count').replace('{count}', String(profile.changes.length)))
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .layoutWeight(1)
            if (profile.active) {
              PersonaStatusPill({ tone: 'unread', label: tr('mp_active_badge') })
            }
          }.width('100%')

          if (profile.changes.length > 0) {
            Column({ space: Tokens.spaceXs }) {
              ForEach(profile.changes.slice(), (ch: string) => {
                Column({ space: 2 }) {
                  Text(describeProfileChange(ch, profile, this.purposes, this.providers).label)
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.ink)
                  if (describeProfileChange(ch, profile, this.purposes, this.providers).target) {
                    Text(describeProfileChange(ch, profile, this.purposes, this.providers).target!)
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                  }
                }.alignItems(HorizontalAlign.Start).width('100%')
              }, (ch: string) => ch)
            }.width('100%').padding({ top: Tokens.spaceXs })
          }
        }
        .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)

        // Capture current live configuration
        Column({ space: Tokens.spaceS }) {
          Text(profile.active && profile.changes.length > 0 ? tr('mp_capture_drift_hint') : tr('mp_capture_hint'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(profile.active && profile.changes.length > 0 ? Colors.needs : Colors.secondary)
          Button(this.busyAction === 'capture' ? '...' : tr('mp_capture_button'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.secondary)
            .width('100%')
            .enabled(!this.busyAction)
            .onClick(() => {
              Haptics.tap();
              this.onCapture(profile).catch(() => undefined);
            })
            .id('model-profile-capture-button')
        }
        .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)

        // Agent Presets (Tiers)
        PersonaSectionLabel({ text: tr('mp_agent_presets') })
        Column({ space: Tokens.spaceS }) {
          if (Object.keys(profile.tiers).length === 0) {
            Text(tr('mp_no_tiers'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
          } else {
            ForEach(Object.keys(profile.tiers).sort(), (tierName: string) => {
              Column({ space: 2 }) {
                Text(tierName)
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                Text(tierRunsSummary(profile.tiers[tierName], this.providers, profile.tiers_resolved[tierName]))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                if (tierPolicyTags(profile.tiers[tierName]).length) {
                  Flex({ wrap: FlexWrap.Wrap }) {
                    ForEach(tierPolicyTags(profile.tiers[tierName]), (tag: string) => {
                      Text(tr('mp_tier_policy_' + tag))
                        .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                        .minFontScale(Tokens.typeMinScale('label'))
                        .maxFontScale(Tokens.typeMaxScale('label'))
                        .fontColor(Colors.secondary)
                        .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: 1, bottom: 1 })
                        .backgroundColor(Colors.control)
                        .borderRadius(Tokens.radiusBadge)
                    }, (tag: string) => tierName + ':' + tag)
                  }.width('100%')
                }
                if (trimOrUndefined(profile.tiers[tierName].description)) {
                  Text(trimOrUndefined(profile.tiers[tierName].description)!)
                    .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.secondary)
                }
              }.width('100%').alignItems(HorizontalAlign.Start).padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            }, (tierName: string) => tierName)
          }
        }
        .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)

        // Purpose Bindings
        PersonaSectionLabel({ text: tr('mp_purpose_bindings') })
        Column({ space: Tokens.spaceS }) {
          if (sortedPurposesOfProfile(profile).length === 0) {
            Text(tr('mp_no_purposes'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
          } else {
            ForEach(sortedPurposesOfProfile(profile), (entry: SortedPurposeEntry) => {
              Column({ space: 2 }) {
                Text(purposeLabel(entry.id, this.purposes))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontColor(Colors.ink)
                Text(purposeSummary(entry.binding, this.providers, profile.purposes_resolved[entry.id]))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
              }.width('100%').alignItems(HorizontalAlign.Start).padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            }, (entry: SortedPurposeEntry) => entry.id)
          }
        }
        .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)

        // Launcher Overrides
        PersonaSectionLabel({ text: tr('mp_launcher_overrides') })
        Column({ space: Tokens.spaceS }) {
          if (Object.keys(profile.launchers).length === 0) {
            Text(tr('mp_no_launchers'))
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
          } else {
            ForEach(Object.keys(profile.launchers).sort(), (launcherName: string) => {
              Column({ space: 2 }) {
                Text(launcherName)
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontColor(Colors.ink)
                ForEach(launcherModelsEntries(profile.launchers[launcherName]), (f: LauncherFieldEntry) => {
                  Text(launcherFieldLabel(f.field) + ': ' + (f.value === '' ? tr('mp_clear_default') : f.value))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                }, (f: LauncherFieldEntry) => f.field)
              }.width('100%').alignItems(HorizontalAlign.Start).padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            }, (launcherName: string) => launcherName)
          }
        }
        .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
        .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
      }.width('100%').padding(Tokens.spaceL)
    }.layoutWeight(1).width('100%')

    // Pinned detail footer
    Column({ space: Tokens.spaceS }) {
      this.errorBanner('model-profile-action-error')
      Row({ space: Tokens.spaceS }) {
        Button(tr('mp_edit'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.secondary)
          .layoutWeight(1)
          .enabled(!this.busyAction)
          .onClick(() => {
            Haptics.tap();
            this.onClearErrors();
            this.confirmingDelete = false;
            this.editRevision = this.revision;
            this.loadEditDraft(profile);
            this.mode = 'edit';
          })
          .id('model-profile-edit-button')

        Button(this.busyAction === 'apply' ? '...' : tr('mp_apply'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.primary)
          .layoutWeight(1)
          .enabled(!this.busyAction)
          .onClick(() => {
            Haptics.tap();
            this.onClearErrors();
            if (shouldConfirmApply(profile, this.activeProfile)) {
              this.mode = 'confirm';
            } else {
              this.onApplyDirect(profile.id).catch(() => undefined);
            }
          })
          .id('model-profile-apply-button')
      }.width('100%')

      Row({ space: Tokens.spaceS }) {
        if (profile.active) {
          Button(this.busyAction === 'deactivate' ? '...' : tr('mp_deactivate'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.secondary)
            .layoutWeight(1)
            .enabled(!this.busyAction)
            .onClick(() => {
              Haptics.tap();
              this.onDeactivate().catch(() => undefined);
            })
            .id('model-profile-detail-deactivate')
        }
        if (!this.confirmingDelete) {
          Button(tr('mp_delete'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.secondary)
            .fontColor(Colors.danger)
            .layoutWeight(1)
            .enabled(!this.busyAction)
            .onClick(() => {
              Haptics.tap();
              this.confirmingDelete = true;
            })
            .id('model-profile-detail-delete')
        } else {
          Button(this.busyAction === 'delete' ? '...' : tr('mp_delete'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.primary)
            .backgroundColor(Colors.danger)
            .layoutWeight(1)
            .enabled(!this.busyAction)
            .onClick(() => {
              Haptics.tap();
              this.confirmingDelete = false;
              this.onDelete(profile.id).catch(() => undefined);
            })
            .id('model-profile-delete-confirm')
          Button(tr('cancel'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.secondary)
            .layoutWeight(1)
            .enabled(!this.busyAction)
            .onClick(() => {
              Haptics.tap();
              this.confirmingDelete = false;
            })
        }
      }.width('100%')
    }
    .width('100%')
    .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceL })
    .backgroundColor(Colors.sheetBackground)
    .border({ width: { top: Tokens.divider }, color: Colors.divider })
  }

  @Builder private confirmApplyBody(profile: ModelProfile) {
    Column({ space: Tokens.spaceM }) {
      Scroll() {
        Column({ space: Tokens.spaceM }) {
          if (computeApplyDrift(profile, this.activeProfile).targetChanges.length > 0) {
            PersonaSectionLabel({ text: tr('mp_apply_changes_header') })
            Column({ space: Tokens.spaceS }) {
              ForEach(computeApplyDrift(profile, this.activeProfile).targetChanges.slice(), (ch: string) => {
                Column({ space: 2 }) {
                  Text(describeProfileChange(ch, profile, this.purposes, this.providers).label)
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.ink)
                  if (describeProfileChange(ch, profile, this.purposes, this.providers).target) {
                    Text(describeProfileChange(ch, profile, this.purposes, this.providers).target!)
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                  }
                }.width('100%').alignItems(HorizontalAlign.Start)
              }, (ch: string) => ch)
            }
            .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
            .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
          }

          if (computeApplyDrift(profile, this.activeProfile).canCaptureActiveFirst && this.activeProfile && computeApplyDrift(profile, this.activeProfile).hasActiveDrift) {
            Column({ space: Tokens.spaceS }) {
              Text(tr('mp_apply_active_drift'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.needs)
              ForEach(computeApplyDrift(profile, this.activeProfile).activeDrift.slice(), (ch: string) => {
                Text(describeProfileChange(ch, undefined, this.purposes, this.providers).label)
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
              }, (ch: string) => ch)
            }
            .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
            .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
          }
        }.width('100%').padding(Tokens.spaceL)
      }.layoutWeight(1).width('100%')

      Column({ space: Tokens.spaceS }) {
        this.errorBanner('model-profile-confirm-error')
        if (computeApplyDrift(profile, this.activeProfile).canCaptureActiveFirst && this.activeProfile) {
          Button(this.busyAction === 'captureAndApply' ? '...' : tr('mp_capture_and_apply'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.primary)
            .width('100%')
            .enabled(!this.busyAction)
            .onClick(() => {
              Haptics.tap();
              this.onCaptureAndApply(this.activeProfile!, profile).catch(() => undefined);
            })
            .id('model-profile-capture-and-apply')
        }
        Button(this.busyAction === 'apply' ? '...' : tr('mp_apply_direct'), { type: ButtonType.Capsule })
          .attributeModifier(
            computeApplyDrift(profile, this.activeProfile).canCaptureActiveFirst && computeApplyDrift(profile, this.activeProfile).hasActiveDrift
              ? ButtonStyles.secondary
              : ButtonStyles.primary
          )
          .width('100%')
          .enabled(!this.busyAction)
          .onClick(() => {
            Haptics.tap();
            this.onApplyDirect(profile.id).catch(() => undefined);
          })
          .id('model-profile-apply-direct')

        Button(tr('cancel'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.secondary)
          .width('100%')
          .enabled(!this.busyAction)
          .onClick(() => {
            Haptics.tap();
            this.onClearErrors();
            this.mode = 'detail';
          })
          .id('model-profile-confirm-cancel')
      }
      .width('100%')
      .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceL })
      .backgroundColor(Colors.sheetBackground)
      .border({ width: { top: Tokens.divider }, color: Colors.divider })
    }
    .layoutWeight(1)
    .width('100%')
    .id('model-profile-apply-confirm')
  }

  @Builder private editBody(profile: ModelProfile) {
    Column({ space: 0 }) {
      Scroll() {
        Column({ space: Tokens.spaceM }) {
          PersonaSectionLabel({ text: tr('mp_details') })
          Column({ space: Tokens.spaceS }) {
            TextInput({ text: this.draft.name, placeholder: tr('mp_name') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusControl)
              .constraintSize({ minHeight: Tokens.controlTouch })
              .enabled(!this.busyAction)
              .onChange((v: string) => {
                this.draft = cloneProfileDraft(this.draft, { name: v });
                this.draftTick++;
              })
              .id('model-profile-name-field')

            TextInput({ text: this.draft.description, placeholder: tr('mp_description') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink)
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusControl)
              .constraintSize({ minHeight: Tokens.controlTouch })
              .enabled(!this.busyAction)
              .onChange((v: string) => {
                this.draft = cloneProfileDraft(this.draft, { description: v });
                this.draftTick++;
              })
              .id('model-profile-description-field')
          }
          .width('100%').padding(Tokens.spaceL).backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)

          PersonaSectionLabel({ text: tr('mp_purpose_bindings') })
          Column({ space: Tokens.spaceS }) {
            ForEach(this.draft.purposeOrder, (purposeId: string) => {
              Column({ space: Tokens.spaceXs }) {
                Row({ space: Tokens.spaceS }) {
                  Column({ space: 2 }) {
                    Text(purposeLabel(purposeId, this.purposes))
                      .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('bodyUi'))
                      .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                      .fontColor(Colors.ink)
                    Text(this.draft.purposes[purposeId]?.included ? tr('mp_updated_on_switch') : tr('mp_left_unchanged'))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                  }.alignItems(HorizontalAlign.Start).layoutWeight(1)

                  Toggle({ type: ToggleType.Switch, isOn: this.draft.purposes[purposeId]?.included === true })
                    .selectedColor(Colors.action)
                    .enabled(!this.busyAction)
                    .onChange((checked: boolean) => {
                      Haptics.selection();
                      this.mutatePurpose(purposeId, (entry: ModelProfilePurposeDraft) => {
                        entry.included = checked;
                      });
                    })
                    .id('model-profile-purpose-toggle-' + purposeId)
                }.width('100%').constraintSize({ minHeight: Tokens.touch })

                if (this.draft.purposes[purposeId]?.included) {
                  Column({ space: Tokens.spaceXs }) {
                    Select(this.purposeProviderOptions(purposeId))
                      .attributeModifier(SelectStyles.inline)
                      .width('100%')
                      .constraintSize({ minHeight: Tokens.controlTouch })
                      .responseRegion({ width: '100%', height: '100%' })
                      .optionWidth(OptionWidthMode.FIT_TRIGGER)
                      .accessibilityText(tr('model_provider') + ' · ' + this.purposeProviderValue(purposeId))
                      .value(this.purposeProviderValue(purposeId))
                      .onSelect((idx: number) => {
                        const candidates = this.purposeProviderCandidates(purposeId);
                        const nextProvider = idx <= 0 ? '' : (candidates[idx - 1]?.id || '');
                        this.mutatePurpose(purposeId, (entry: ModelProfilePurposeDraft) => {
                          entry.provider = nextProvider;
                        });
                      })

                    TextInput({ text: this.draft.purposes[purposeId].model, placeholder: tr('mp_tier_model') })
                      .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('secondary'))
                      .maxFontScale(Tokens.typeMaxScale('secondary'))
                      .fontFamily('monospace')
                      .backgroundColor(Colors.control)
                      .borderRadius(Tokens.radiusControl)
                      .constraintSize({ minHeight: Tokens.controlTouch })
                      .onChange((v: string) => {
                        this.mutatePurpose(purposeId, (entry: ModelProfilePurposeDraft) => {
                          entry.model = v;
                        });
                      })

                    this.effortSelect(
                      profilePurposeEffortOptions(
                        purposeId,
                        this.draft.purposes[purposeId],
                        this.purposes.find((p: ModelPurposeInfo): boolean => p.id === purposeId),
                        this.providers
                      ),
                      this.draft.purposes[purposeId].effort,
                      (effort: string): void => {
                        this.mutatePurpose(purposeId, (entry: ModelProfilePurposeDraft) => { entry.effort = effort; });
                      }
                    )

                    if (showsPurposePermissionMode(
                      purposeId,
                      this.draft.purposes[purposeId].permissionMode,
                      this.purposes.find((p: ModelPurposeInfo): boolean => p.id === purposeId),
                      hubSupportsPermissionMode(this.purposes)
                    )) {
                      Select(this.selectOptions([tr('mp_follow_default')].concat(PERMISSION_MODES.slice())))
                        .attributeModifier(SelectStyles.inline)
                        .value(this.draft.purposes[purposeId].permissionMode || tr('mp_follow_default'))
                        .onSelect((idx: number) => {
                          const nextMode = idx <= 0 ? '' : (PERMISSION_MODES[idx - 1] || '');
                          this.mutatePurpose(purposeId, (entry: ModelProfilePurposeDraft) => {
                            entry.permissionMode = nextMode;
                          });
                        })
                    }
                  }.width('100%').padding({ bottom: Tokens.spaceS })
                }
                Divider().strokeWidth(Tokens.divider).color(Colors.divider)
              }.width('100%')
            }, (purposeId: string) => purposeId)
          }
          .width('100%').padding(Tokens.spaceL).backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)

          PersonaSectionLabel({ text: tr('mp_agent_presets') + ' (' + String(this.draft.tiers.length) + '/' + String(MAX_TIERS) + ')' })
          Column({ space: Tokens.spaceS }) {
            ForEach(this.draft.tiers, (tier: ModelProfileTierDraft) => {
              Column({ space: Tokens.spaceXs }) {
                TextInput({ text: tier.name, placeholder: tr('mp_tier_name_placeholder') })
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontFamily('monospace')
                  .backgroundColor(Colors.control)
                  .borderRadius(Tokens.radiusControl)
                  .constraintSize({ minHeight: Tokens.controlTouch })
                  .onChange((v: string) => {
                    this.mutateTier(tier.id, (t: ModelProfileTierDraft) => { t.name = v; });
                  })

                Select(this.tierLauncherOptions(tier.launcher).map((o: LauncherChoiceOption): SelectOption => ({ value: o.title })))
                  .attributeModifier(SelectStyles.inline)
                  .value(this.tierLauncherOptions(tier.launcher).find((o: LauncherChoiceOption): boolean => o.id === tier.launcher)?.title || tier.launcher)
                  .onSelect((idx: number) => {
                    const opts = this.tierLauncherOptions(tier.launcher);
                    if (idx >= 0 && idx < opts.length) {
                      this.mutateTier(tier.id, (t: ModelProfileTierDraft) => { t.launcher = opts[idx].id; });
                    }
                  })

                TextInput({ text: tier.model, placeholder: tr('mp_tier_model') })
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontFamily('monospace')
                  .backgroundColor(Colors.control)
                  .borderRadius(Tokens.radiusControl)
                  .constraintSize({ minHeight: Tokens.controlTouch })
                  .onChange((v: string) => {
                    this.mutateTier(tier.id, (t: ModelProfileTierDraft) => { t.model = v; });
                  })

                Row({ space: Tokens.spaceS }) {
                  this.effortSelect(
                    profileEffortOptions(`launcher.${tier.launcher}`, this.providers, tier.effort),
                    tier.effort,
                    (effort: string): void => { this.mutateTier(tier.id, (t: ModelProfileTierDraft) => { t.effort = effort; }); }
                  )

                  Select(TIER_SPEEDS.map((sp: string): SelectOption => ({
                    value: sp === 'fast' ? tr('mp_speed_fast') : sp === 'ultrafast' ? tr('mp_speed_ultrafast') : tr('mp_speed_standard')
                  })))
                    .attributeModifier(SelectStyles.inline)
                    .value(tier.speed === 'fast' ? tr('mp_speed_fast') : tier.speed === 'ultrafast' ? tr('mp_speed_ultrafast') : tr('mp_speed_standard'))
                    .onSelect((idx: number) => {
                      const sp = TIER_SPEEDS[idx] || '';
                      this.mutateTier(tier.id, (t: ModelProfileTierDraft) => { t.speed = sp; });
                    })
                }.width('100%')

                if (showsTierPermissionMode(tier.permissionMode, hubSupportsPermissionMode(this.purposes))) {
                  Select(this.selectOptions([tr('mp_follow_default')].concat(PERMISSION_MODES.slice())))
                    .attributeModifier(SelectStyles.inline)
                    .value(tier.permissionMode || tr('mp_follow_default'))
                    .onSelect((idx: number) => {
                      const nextMode = idx <= 0 ? '' : (PERMISSION_MODES[idx - 1] || '');
                      this.mutateTier(tier.id, (t: ModelProfileTierDraft) => { t.permissionMode = nextMode; });
                    })
                }

                TextInput({ text: tier.description, placeholder: tr('mp_tier_when_to_use') })
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .backgroundColor(Colors.control)
                  .borderRadius(Tokens.radiusControl)
                  .constraintSize({ minHeight: Tokens.controlTouch })
                  .onChange((v: string) => {
                    this.mutateTier(tier.id, (t: ModelProfileTierDraft) => { t.description = v; });
                  })

                Button(tr('mp_remove_tier'), { buttonStyle: ButtonStyleMode.TEXTUAL })
                  .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                  .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                  .fontColor(Colors.danger)
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .onClick(() => {
                    Haptics.tap();
                    const nextTiers = this.draft.tiers.filter((t: ModelProfileTierDraft): boolean => t.id !== tier.id);
                    this.draft = cloneProfileDraft(this.draft, { tiers: nextTiers });
                    this.draftTick++;
                  })
                Divider().strokeWidth(Tokens.divider).color(Colors.divider)
              }.width('100%').alignItems(HorizontalAlign.Start)
            }, (tier: ModelProfileTierDraft) => tier.id)

            Button(tr('mp_add_tier'), { type: ButtonType.Capsule })
              .attributeModifier(ButtonStyles.secondary)
              .width('100%')
              .enabled(!this.busyAction && this.draft.tiers.length < MAX_TIERS)
              .onClick(() => {
                Haptics.tap();
                if (this.draft.tiers.length >= MAX_TIERS) return;
                this.tierCounter++;
                const opts = this.tierLauncherOptions('');
                const nextTier: ModelProfileTierDraft = {
                  id: 'new-tier-' + String(this.tierCounter),
                  name: '',
                  launcher: opts[0]?.id || 'claude',
                  model: '',
                  effort: '',
                  permissionMode: '',
                  speed: '',
                  description: ''
                };
                const nextTiers = this.draft.tiers.concat([nextTier]);
                this.draft = cloneProfileDraft(this.draft, { tiers: nextTiers });
                this.draftTick++;
              })
              .id('model-profile-add-tier')
          }
          .width('100%').padding(Tokens.spaceL).backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        }.width('100%').padding(Tokens.spaceL)
      }.layoutWeight(1).width('100%')

      // Save bar
      Column({ space: Tokens.spaceS }) {
        if (this.currentProblems().length > 0) {
          Column({ space: 2 }) {
            ForEach(this.currentProblems(), (problem: string) => {
              Text(problem)
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.danger)
            }, (problem: string) => problem)
          }.width('100%').alignItems(HorizontalAlign.Start)
        }
        this.errorBanner('model-profile-save-error')

        if (profile.active) {
          Button(this.busyAction === 'saveAndApply' ? '...' : tr('mp_save_and_apply'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.primary)
            .width('100%')
            .enabled(this.canSaveEdit())
            .onClick(() => {
              Haptics.tap();
              if (!this.canSaveEdit()) return;
              const payload = draftToSaveInput(this.draft, this.editRevision);
              this.onSaveAndApply(profile.id, payload).catch(() => undefined);
            })
            .id('model-profile-save-and-apply-button')
        }

        Button(this.busyAction === 'save' ? '...' : (profile.active ? tr('mp_save_template') : tr('mp_save')), { type: ButtonType.Capsule })
          .attributeModifier(profile.active ? ButtonStyles.secondary : ButtonStyles.primary)
          .width('100%')
          .enabled(this.canSaveEdit())
          .onClick(() => {
            Haptics.tap();
            if (!this.canSaveEdit()) return;
            const payload = draftToSaveInput(this.draft, this.editRevision);
            this.onSave(profile.id, payload).then((ok: boolean) => {
              if (ok) {
                this.editRevision = this.revision;
                this.mode = 'detail';
              }
            }).catch(() => undefined);
          })
          .id('model-profile-save-button')
      }
      .width('100%')
      .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceL })
      .backgroundColor(Colors.sheetBackground)
      .border({ width: { top: Tokens.divider }, color: Colors.divider })
    }
    .layoutWeight(1)
    .width('100%')
    .id('model-profile-editor')
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: this.sheetTitle(),
        leadingMark: this.mode === 'detail' ? 'navigationClose' : 'navigationBack',
        showDivider: true,
        onClose: () => {
          if (this.busyAction) return;
          this.onClearErrors();
          if (this.mode !== 'detail') {
            this.mode = 'detail';
          } else {
            this.onClose();
          }
        }
      })

      if (!this.profile) {
        Column({ space: Tokens.spaceM }) {
          Text(tr('mp_not_found'))
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.secondary)
        }.layoutWeight(1).width('100%').justifyContent(FlexAlign.Center)
      } else if (this.mode === 'confirm') {
        this.confirmApplyBody(this.profile)
      } else if (this.mode === 'edit') {
        this.editBody(this.profile)
      } else {
        this.detailBody(this.profile)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
  }
}

@ComponentV2
export struct CreateModelProfileSheet {
  @Param existingIds: string[] = [];
  @Param busy: boolean = false;
  @Param actionError: string = '';
  @Param conflict: boolean = false;
  @Event onReload: () => void = () => {};
  @Event onCreate: (id: string, name: string, description: string) => Promise<void> = async () => {};
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private name: string = '';
  @Local private profileId: string = '';
  @Local private idTouched: boolean = false;
  @Local private description: string = '';

  private validation(): NewProfileValidation {
    return validateNewProfile(this.name, this.profileId, this.description, this.existingIds);
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('mp_new_scheme'),
        leadingMark: 'navigationClose',
        showDivider: true,
        onClose: () => {
          if (!this.busy) this.onClose();
        }
      })

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          Text(tr('mp_create_hint'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)

          Column({ space: Tokens.spaceS }) {
            TextInput({ text: this.name, placeholder: tr('mp_name') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusControl)
              .constraintSize({ minHeight: Tokens.controlTouch })
              .enabled(!this.busy)
              .onChange((v: string) => {
                this.name = v;
                if (!this.idTouched) {
                  this.profileId = suggestProfileId(v, this.existingIds);
                }
              })
              .id('create-profile-name-field')
            if (this.validation().nameError && this.name.length > 0) {
              Text(this.validation().nameError!)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.danger)
            }

            TextInput({ text: this.profileId, placeholder: tr('mp_id') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontFamily('monospace')
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusControl)
              .constraintSize({ minHeight: Tokens.controlTouch })
              .enabled(!this.busy)
              .onChange((v: string) => {
                this.profileId = v;
                const suggested = suggestProfileId(this.name, this.existingIds);
                if (v !== suggested) this.idTouched = true;
              })
              .id('create-profile-id-field')
            if (this.validation().idError && (this.profileId.length > 0 || this.name.length > 0)) {
              Text(this.validation().idError!)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.danger)
            }

            TextInput({ text: this.description, placeholder: tr('mp_description') })
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusControl)
              .constraintSize({ minHeight: Tokens.controlTouch })
              .enabled(!this.busy)
              .onChange((v: string) => {
                this.description = v;
              })
              .id('create-profile-description-field')
            if (this.validation().descriptionError) {
              Text(this.validation().descriptionError!)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.danger)
            }
          }
          .width('100%').padding(Tokens.spaceL).backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        }.width('100%').padding(Tokens.spaceL)
      }.layoutWeight(1).width('100%')

      Column({ space: Tokens.spaceS }) {
        if (this.actionError) {
          Text(this.actionError)
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.danger)
            .id('create-profile-error')
          if (this.conflict) {
            Button(tr('mp_reload'), { type: ButtonType.Capsule })
              .attributeModifier(ButtonStyles.secondary)
              .width('100%')
              .enabled(!this.busy)
              .onClick(() => {
                Haptics.tap();
                this.onReload();
              })
          }
        }
        Button(this.busy ? '...' : tr('mp_create_submit'), { type: ButtonType.Capsule })
          .attributeModifier(ButtonStyles.primary)
          .width('100%')
          .enabled(!this.busy && this.validation().ok)
          .onClick(() => {
            Haptics.tap();
            const v = this.validation();
            if (!v.ok) return;
            this.onCreate(v.id, v.name, v.description).catch(() => undefined);
          })
          .id('create-profile-submit-button')
      }
      .width('100%')
      .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceL })
      .backgroundColor(Colors.sheetBackground)
      .border({ width: { top: Tokens.divider }, color: Colors.divider })
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
  }
}
