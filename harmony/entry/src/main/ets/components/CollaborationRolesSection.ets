import {
  canAddCollaborationRole,
  canDeleteCollaborationRole,
  CollaborationRole,
  CollaborationRoleDraft,
  CollaborationRoleKind,
  collaborationRoleDraft,
  collaborationRoleProblem,
  fallbackDiversityIssue,
  isDispatchRole,
  MAX_ROLE_CANDIDATES,
  readonlyCandidates,
  roleDelegationMode,
  roleFallbackPolicy,
  roleHandle,
  SUPERVISE_ROLE
} from '../core/CollaborationRoles';
import { otherEngineName } from '../core/AssistantModelSwitchLogic';
import {
  groupRoleSources,
  launcherId,
  modelProviderAgent,
  modelProviderInfos,
  roleLauncherSources,
  roleSourceLabels
} from '../core/ModelProviderLabels';
import {
  ModelProfileTierCandidate,
  ModelProviderInfo,
  PERMISSION_MODES,
  profileEffortOptions,
  TIER_SPEEDS
} from '../core/ModelProfiles';
import { Colors } from '../design/Colors';
import { ButtonStyles, SelectStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneSectionTitle, PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

type RoleBindingField = 'agent' | 'source';
type RoleToggleField = 'default' | 'inherit' | 'readonly';

interface RolePickerOption {
  readonly id: string;
  readonly label: string;
}

@ObservedV2
class RoleCandidateEditor {
  readonly key: number;
  private readonly original: ModelProfileTierCandidate;
  private bindingChanged: boolean = false;
  @Trace launcher: string;
  @Trace model: string;
  @Trace effort: string;
  @Trace speed: string;
  @Trace permissionMode: string;

  constructor(key: number, candidate: ModelProfileTierCandidate) {
    this.key = key;
    this.original = candidate;
    this.launcher = candidate.launcher;
    this.model = candidate.model || '';
    this.effort = candidate.effort || '';
    this.speed = candidate.speed || '';
    this.permissionMode = candidate.permission_mode || '';
  }

  changeLauncher(launcher: string): void {
    if (launcher === this.launcher) return;
    this.bindingChanged = true;
    this.launcher = launcher;
    this.model = '';
    this.effort = '';
    this.speed = '';
    this.permissionMode = '';
  }

  toCandidate(): ModelProfileTierCandidate {
    const previous = this.bindingChanged ? undefined : this.original;
    return {
      launcher: this.launcher,
      model: this.model,
      effort: this.effort,
      speed: this.speed,
      permission_mode: this.permissionMode,
      runtime: previous?.runtime,
      channel: previous?.channel,
      orchestrator: this.model === (previous?.model || '') ? previous?.orchestrator : undefined
    };
  }
}

@ComponentV2
export struct CollaborationRolesSection {
  @Require @Param model: ClientModel;
  @Param active: boolean = true;
  @Param providers: Record<string, Object>[] = [];
  @Event onChanged: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private editorOpen: boolean = false;
  @Local private role: CollaborationRole | undefined = undefined;
  @Local private revision: number = 0;
  @Local private handle: string = '';
  @Local private displayName: string = '';
  @Local private description: string = '';
  @Local private prompt: string = '';
  @Local private inherit: boolean = false;
  @Local private configuredDefault: boolean | undefined = undefined;
  @Local private makeDefault: boolean = false;
  @Local private candidates: RoleCandidateEditor[] = [];
  @Local private fallbacksOpen: boolean = false;
  @Local private candidatePolicy: string = 'pace';
  @Local private delegationMode: string = 'prefer';
  @Local private readOnlyRole: boolean = false;
  @Local private attemptedWrite: boolean = false;
  @Local private validation: string = '';
  private nextCandidateKey: number = 0;
  private editorScope: string = '';
  private editorGeneration: number = -1;
  private editorSequence: number = 0;

  aboutToAppear(): void {
    if (this.active) void this.model.loadCollaborationRoles();
  }

  @Monitor('active', 'model.profile', 'model.connected', 'model.collaborationRolesEnabled', 'model.viewerRole')
  stateChanged(): void {
    if (!this.active || !this.model.collaborationRolesEnabledFor('') || !this.model.owns(this.editorGeneration, this.editorScope)) {
      this.editorOpen = false;
    }
    if (this.active) void this.model.loadCollaborationRoles();
  }

  private currentEditor(): boolean {
    return this.active && this.editorOpen && this.model.collaborationRolesEnabledFor('') &&
      this.model.owns(this.editorGeneration, this.editorScope);
  }

  private editorAvailable(): boolean {
    return this.active && this.model.collaborationRolesEnabledFor('') && !this.model.collaborationRoleWriting &&
      !(this.model.collaborationRoleLoading && this.model.collaborationRoleError === 'collaboration_role_conflict');
  }

  private open(roleId: string = ''): void {
    const catalog = this.model.collaborationRoleCatalog;
    if (!catalog || !this.editorAvailable()) return;
    const role = catalog.roles.find((row: CollaborationRole): boolean => row.id === roleId);
    if (roleId ? (!role || role.kind === 'unknown') : !canAddCollaborationRole(catalog)) return;
    const draft = collaborationRoleDraft(role);
    this.editorSequence++;
    this.editorScope = this.model.scope();
    this.editorGeneration = this.model.connectionGeneration();
    this.role = role;
    this.revision = catalog.revision;
    this.handle = draft.handle;
    this.displayName = draft.displayName;
    this.description = draft.description;
    this.prompt = draft.prompt;
    this.inherit = draft.inherit;
    this.configuredDefault = this.model.collaborationRoleDispatchSupported() ? catalog.defaultRole === roleId : undefined;
    this.makeDefault = this.configuredDefault === true;
    this.candidates = draft.candidates.map((candidate: ModelProfileTierCandidate): RoleCandidateEditor =>
      new RoleCandidateEditor(++this.nextCandidateKey, candidate));
    this.candidatePolicy = draft.candidatePolicy;
    this.delegationMode = draft.delegationMode;
    this.readOnlyRole = draft.readonly;
    if (this.readOnlyRole && this.candidates.length) this.candidates[0].permissionMode = 'plan';
    this.fallbacksOpen = false;
    this.validation = '';
    this.attemptedWrite = false;
    this.editorOpen = true;
    Haptics.tap();
  }

  private addFallback(): void {
    if (this.candidates.length >= MAX_ROLE_CANDIDATES) return;
    this.candidates = this.candidates.concat([new RoleCandidateEditor(++this.nextCandidateKey, { launcher: '' })]);
    this.fallbacksOpen = true;
  }

  private moveFallback(item: RoleCandidateEditor, offset: number): void {
    if (!this.currentEditor() || this.model.collaborationRoleWriting) return;
    const from = this.candidates.indexOf(item);
    const to = from + offset;
    if (from < 1 || to < 1 || to >= this.candidates.length) return;
    const next = this.candidates.slice();
    next[from] = this.candidates[to];
    next[to] = item;
    this.candidates = next;
  }

  private canRename(): boolean {
    return !this.role || canDeleteCollaborationRole(this.role);
  }

  private roleEditorDraft(): CollaborationRoleDraft {
    const candidates = this.candidates.map((item: RoleCandidateEditor): ModelProfileTierCandidate => item.toCandidate());
    return {
      handle: this.handle,
      displayName: this.displayName,
      description: this.description,
      prompt: this.prompt,
      inherit: this.inherit,
      candidates: this.readOnlyRole ? readonlyCandidates(candidates) : candidates,
      candidatePolicy: this.candidatePolicy,
      delegationMode: this.delegationMode,
      readonly: this.readOnlyRole
    };
  }

  private canSetDefault(): boolean {
    return this.configuredDefault !== undefined && this.model.collaborationRoleDispatchSupported() &&
      (!this.role || isDispatchRole(this.role) && !this.role.builtIn) && roleHandle(this.handle) !== SUPERVISE_ROLE;
  }

  private async save(): Promise<void> {
    const catalog = this.model.collaborationRoleCatalog;
    if (!catalog || !this.currentEditor() || this.model.collaborationRoleWriting) return;
    const draft = this.roleEditorDraft();
    const previousId = this.role?.id || '';
    this.validation = collaborationRoleProblem(draft, catalog, previousId);
    if (this.validation) return;
    this.attemptedWrite = true;
    const sequence = this.editorSequence;
    const makeDefault = this.canSetDefault() && this.makeDefault !== this.configuredDefault ? this.makeDefault : undefined;
    const saved = await this.model.saveCollaborationRole(roleHandle(draft.handle), {
      revision: this.revision, previousId: previousId, displayName: draft.displayName,
      description: draft.description, prompt: draft.prompt, inherit: draft.inherit, candidates: draft.candidates,
      candidatePolicy: draft.candidatePolicy, delegationMode: draft.delegationMode, readonly: draft.readonly,
      system: this.role?.kind === 'system', makeDefault: makeDefault
    });
    this.finishWrite(sequence, saved, 'collaboration_role_saved');
  }

  private confirmDelete(): void {
    const role = this.role;
    if (!role || !canDeleteCollaborationRole(role) || !this.currentEditor() || this.model.collaborationRoleWriting) return;
    const revision = this.revision;
    const sequence = this.editorSequence;
    this.getUIContext().showAlertDialog({
      title: tr('collaboration_role_delete_title'),
      message: tr('collaboration_role_delete_body').replace('{handle}', '@' + role.id),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: { value: tr('delete'), fontColor: Colors.danger, action: () => {
        if (!this.currentEditor() || this.editorSequence !== sequence || this.model.collaborationRoleWriting) return;
        this.validation = '';
        this.attemptedWrite = true;
        this.model.deleteCollaborationRole(role.id, revision).then((deleted: boolean): void => {
          this.finishWrite(sequence, deleted, 'collaboration_role_deleted');
        });
      } }
    });
  }

  private finishWrite(sequence: number, done: boolean, message: string): void {
    if (!done || this.editorSequence !== sequence || !this.currentEditor()) return;
    this.editorOpen = false;
    Haptics.success();
    toastCenter.success(tr(message));
    this.onChanged();
  }

  @Computed private get roleProviders(): ModelProviderInfo[] {
    return modelProviderInfos(this.providers);
  }

  private selectedProviderId(item: RoleCandidateEditor): string {
    return item.launcher ? 'launcher.' + item.launcher : '';
  }

  private agentGroups(item: RoleCandidateEditor): Map<string, ModelProviderInfo[]> {
    return groupRoleSources(roleLauncherSources(this.roleProviders, this.selectedProviderId(item)));
  }

  private selectedAgent(item: RoleCandidateEditor): string {
    const id = this.selectedProviderId(item);
    const provider = roleLauncherSources(this.roleProviders, id).find((row: ModelProviderInfo): boolean => row.id === id);
    return provider ? modelProviderAgent(provider) : '';
  }

  private agentOptions(item: RoleCandidateEditor): RolePickerOption[] {
    return Array.from(this.agentGroups(item).keys()).map((agent: string): RolePickerOption => ({
      id: agent, label: otherEngineName(agent)
    }));
  }

  private sourceOptions(item: RoleCandidateEditor): RolePickerOption[] {
    const sources = this.agentGroups(item).get(this.selectedAgent(item)) || [];
    const labels = roleSourceLabels(sources, tr('collaboration_role_native_source'));
    return sources.map((provider: ModelProviderInfo): RolePickerOption => ({
      id: provider.id, label: labels.get(provider.id) || provider.name
    }));
  }

  private bindingOptions(item: RoleCandidateEditor, field: RoleBindingField): RolePickerOption[] {
    return field === 'agent' ? this.agentOptions(item) : this.sourceOptions(item);
  }

  private bindingSelection(item: RoleCandidateEditor, field: RoleBindingField): string {
    return field === 'agent' ? this.selectedAgent(item) : this.selectedProviderId(item);
  }

  private bindingPlaceholder(field: RoleBindingField): string {
    return tr(field === 'agent' ? 'collaboration_role_choose_agent' : 'collaboration_role_choose_source');
  }

  private bindingSelectOptions(item: RoleCandidateEditor, field: RoleBindingField): SelectOption[] {
    const choices = this.bindingOptions(item, field);
    return choices.length ? choices.map((option: RolePickerOption): SelectOption => ({ value: option.label })) :
      [{ value: this.bindingPlaceholder(field) }];
  }

  private bindingIndex(item: RoleCandidateEditor, field: RoleBindingField): number {
    const id = this.bindingSelection(item, field);
    return this.bindingOptions(item, field).findIndex((option: RolePickerOption): boolean => option.id === id);
  }

  private bindingValue(item: RoleCandidateEditor, field: RoleBindingField): string {
    const id = this.bindingSelection(item, field);
    return this.bindingOptions(item, field).find((option: RolePickerOption): boolean => option.id === id)?.label ||
      this.bindingPlaceholder(field);
  }

  private selectBinding(item: RoleCandidateEditor, field: RoleBindingField, index: number, label: string): void {
    if (!this.currentEditor() || this.model.collaborationRoleWriting || !this.candidates.includes(item)) return;
    const choice = this.bindingOptions(item, field)[index];
    if (!choice || choice.label !== label || choice.id === this.bindingSelection(item, field)) return;
    const sourceId = field === 'source' ? choice.id : this.agentGroups(item).get(choice.id)?.[0]?.id;
    if (sourceId) item.changeLauncher(launcherId(sourceId));
  }

  private roleSummary(role: CollaborationRole): string {
    if (role.inherited) return tr('collaboration_role_inherited_setup');
    return this.bindingSummary(role.candidates?.[0] ?? role, role) || tr('phone_model_unset');
  }

  private fallbackSummary(role: CollaborationRole): string {
    if (role.inherited || !role.candidates || role.candidates.length < 2) return '';
    const chain = role.candidates.slice(1).map((candidate: ModelProfileTierCandidate): string =>
      this.bindingSummary(candidate) || tr('phone_model_unset')).join(' → ');
    return tr('collaboration_role_fallback_summary').replace('{chain}', () => chain);
  }

  private bindingSummary(primary: ModelProfileTierCandidate, role?: CollaborationRole): string {
    const id = role?.resolvedProviderId || (primary.launcher ? 'launcher.' + primary.launcher : '');
    const sources = roleLauncherSources(this.roleProviders, id, role?.resolvedProvider || launcherId(id));
    const provider = sources.find((entry: ModelProviderInfo): boolean => entry.id === id);
    const agent = provider ? modelProviderAgent(provider) : primary.runtime || '';
    const peers = groupRoleSources(sources).get(agent) || [];
    const source = provider ? roleSourceLabels(peers, tr('collaboration_role_native_source')).get(id) : undefined;
    const model = role?.resolvedModel || primary.model || provider?.model;
    return [agent ? otherEngineName(agent) : '', source || role?.resolvedProvider || primary.channel || primary.launcher, model]
      .filter((value: string | undefined): boolean => Boolean(value)).join(' · ');
  }

  private speedName(speed: string): string {
    return tr(speed === 'fast' ? 'mp_speed_fast' : speed === 'ultrafast' ? 'mp_speed_ultrafast' : 'mp_speed_standard');
  }

  private policyVisible(): boolean {
    return !this.inherit && this.role?.kind !== 'system';
  }

  private permissionName(mode: string): string {
    return PERMISSION_MODES.includes(mode) ? tr('assistant_feed_permission_' + mode) : mode;
  }

  private primaryPermission(): string {
    return this.candidates.length ? this.candidates[0].permissionMode : '';
  }

  private displayedPermission(): string {
    return this.readOnlyRole ? 'plan' : this.primaryPermission();
  }

  private permissionOptions(): SelectOption[] {
    const options: SelectOption[] = [{ value: tr('collaboration_role_permission_default') }];
    for (const mode of PERMISSION_MODES) options.push({ value: this.permissionName(mode) });
    return options;
  }

  private choosePermission(index: number): void {
    if (!this.currentEditor() || this.model.collaborationRoleWriting || this.readOnlyRole || !this.candidates.length) return;
    this.candidates[0].permissionMode = index <= 0 ? '' : (PERMISSION_MODES[index - 1] || '');
  }

  private choosePolicyFallback(index: number): void {
    if (!this.currentEditor() || this.model.collaborationRoleWriting) return;
    this.candidatePolicy = index === 1 ? 'ordered' : 'pace';
  }

  private chooseDelegation(index: number): void {
    if (!this.currentEditor() || this.model.collaborationRoleWriting) return;
    this.delegationMode = index === 1 ? 'always' : 'prefer';
  }

  private diversityIssue(): string {
    return fallbackDiversityIssue(this.candidates.map((item: RoleCandidateEditor): ModelProfileTierCandidate =>
      item.toCandidate())) || '';
  }

  private dismissEditor(): void {
    if (!this.model.collaborationRoleWriting) this.editorOpen = false;
  }

  @Builder input(label: string, value: string, editable: boolean, change: (value: string) => void) {
    TextInput({ text: value, placeholder: label })
      .accessibilityText(label)
      .width('100%')
      .enabled(editable && !this.model.collaborationRoleWriting)
      .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('bodyUi'))
      .maxFontScale(Tokens.typeMaxScale('bodyUi'))
      .fontColor(Colors.ink).placeholderColor(Colors.secondary).caretColor(Colors.action)
      .backgroundColor(Colors.control)
      .borderRadius(Tokens.radiusControl)
      .constraintSize({ minHeight: Tokens.controlTouch })
      .onChange(change)
  }

  @Builder bindingPicker(item: RoleCandidateEditor, field: RoleBindingField, identity: string) {
    Column() {
      PersonaSectionLabel({ text: tr(field) })
      Select(this.bindingSelectOptions(item, field))
        .attributeModifier(SelectStyles.inline)
        .width('100%').constraintSize({ minHeight: Tokens.controlTouch })
        .responseRegion({ width: '100%', height: '100%' })
        .optionWidth(OptionWidthMode.FIT_TRIGGER)
        .selected(this.bindingIndex(item, field))
        .value(this.bindingValue(item, field))
        .accessibilityText(tr(field))
        .enabled(!this.model.collaborationRoleWriting && this.bindingOptions(item, field).length > 0)
        .onSelect((index: number, label: string): void => { this.selectBinding(item, field, index, label); })
        .id(identity + '-' + field)
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder candidateEditor(item: RoleCandidateEditor, identity: string) {
    this.bindingPicker(item, 'agent', identity)
    this.bindingPicker(item, 'source', identity)
    this.input(tr('mp_tier_model'), item.model, true, (value: string): void => { item.model = value; })
    Select([tr('mp_follow_default')].concat(profileEffortOptions(this.selectedProviderId(item), this.roleProviders, item.effort))
      .map((effort: string): SelectOption => ({ value: tr(effort) })))
      .attributeModifier(SelectStyles.inline)
      .width('100%').constraintSize({ minHeight: Tokens.controlTouch })
      .responseRegion({ width: '100%', height: '100%' })
      .value(item.effort ? tr(item.effort) : tr('mp_follow_default'))
      .accessibilityText(tr('mp_tier_effort'))
      .enabled(!this.model.collaborationRoleWriting)
      .onSelect((index: number): void => {
        item.effort = profileEffortOptions(this.selectedProviderId(item), this.roleProviders, item.effort)[index - 1] || '';
      })
    Select(TIER_SPEEDS.map((speed: string): SelectOption => ({ value: this.speedName(speed) })))
      .attributeModifier(SelectStyles.inline)
      .width('100%').constraintSize({ minHeight: Tokens.controlTouch })
      .responseRegion({ width: '100%', height: '100%' })
      .value(this.speedName(item.speed))
      .accessibilityText(tr('mp_tier_speed'))
      .enabled(!this.model.collaborationRoleWriting)
      .onSelect((index: number): void => { item.speed = TIER_SPEEDS[index] || ''; })
  }

  private toggleValue(field: RoleToggleField): boolean {
    if (field === 'default') return this.makeDefault;
    if (field === 'readonly') return this.readOnlyRole;
    return this.inherit;
  }

  private changeToggle(field: RoleToggleField): void {
    if (!this.currentEditor() || this.model.collaborationRoleWriting) return;
    if (field === 'default') {
      if (this.canSetDefault()) this.makeDefault = !this.makeDefault;
    } else if (field === 'readonly') {
      this.readOnlyRole = !this.readOnlyRole;
      if (this.readOnlyRole && this.candidates.length) this.candidates[0].permissionMode = 'plan';
    } else if (this.role?.id === SUPERVISE_ROLE) {
      this.inherit = !this.inherit;
    }
  }

  @Builder toggleRow(field: RoleToggleField, label: string) {
    Row({ space: Tokens.spaceS }) {
      Text(label)
        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontColor(Colors.ink)
        .layoutWeight(1)
      Toggle({ type: ToggleType.Switch, isOn: this.toggleValue(field) })
        .selectedColor(Colors.positive)
        .hitTestBehavior(HitTestMode.None).accessibilityLevel('no')
    }
    .width('100%').constraintSize({ minHeight: Tokens.controlTouch })
    .accessibilityGroup(true).accessibilityRole(AccessibilityRoleType.SWITCH)
    .accessibilityText(label).accessibilityChecked(this.toggleValue(field))
    .enabled(!this.model.collaborationRoleWriting)
    .focusable(true)
    .onClick((): void => { this.changeToggle(field); })
    .id('collaboration-role-' + field)
  }

  @Builder execution() {
    PersonaSectionLabel({ text: tr('collaboration_role_execution') })
    if (this.role?.id === SUPERVISE_ROLE) {
      this.toggleRow('inherit', tr('collaboration_role_inherit'))
    }
    if (!this.inherit && this.candidates.length) {
      if (this.candidates.length > 1) {
        PersonaSectionLabel({ text: tr('collaboration_role_primary_setup') })
      }
      this.candidateEditor(this.candidates[0], 'collaboration-role-primary')
      if (this.candidates.length > 1) {
        this.secondaryText(tr('collaboration_role_fallback_hint_ordered'))
        Button(tr(this.fallbacksOpen ? 'collaboration_role_hide_fallbacks' : 'collaboration_role_show_fallbacks'),
          { buttonStyle: ButtonStyleMode.TEXTUAL })
          .attributeModifier(ButtonStyles.quiet)
          .accessibilityDescription(tr(this.fallbacksOpen ? 'control_expanded' : 'control_collapsed'))
          .onClick((): void => { this.fallbacksOpen = !this.fallbacksOpen; })
      }
      if (this.fallbacksOpen) {
        ForEach(this.candidates.slice(1), (item: RoleCandidateEditor, index: number) => {
          Column({ space: Tokens.spaceS }) {
            PersonaSectionLabel({ text: tr('collaboration_role_fallback').replace('{index}', String(index + 1)) })
            this.candidateEditor(item, 'collaboration-role-fallback-' + String(index + 1))
            if (index > 0) {
              Button(tr('collaboration_role_move_up'), { buttonStyle: ButtonStyleMode.TEXTUAL })
                .attributeModifier(ButtonStyles.quiet)
                .enabled(!this.model.collaborationRoleWriting)
                .onClick((): void => { this.moveFallback(item, -1); })
            }
            if (index < this.candidates.length - 2) {
              Button(tr('collaboration_role_move_down'), { buttonStyle: ButtonStyleMode.TEXTUAL })
                .attributeModifier(ButtonStyles.quiet)
                .enabled(!this.model.collaborationRoleWriting)
                .onClick((): void => { this.moveFallback(item, 1); })
            }
            Button(tr('remove'), { buttonStyle: ButtonStyleMode.TEXTUAL })
              .attributeModifier(ButtonStyles.quiet)
              .enabled(!this.model.collaborationRoleWriting)
              .onClick((): void => {
                this.candidates = this.candidates.filter((candidate: RoleCandidateEditor): boolean => candidate.key !== item.key);
              })
          }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceS)
            .backgroundColor(Colors.card(false)).borderRadius(Tokens.radiusControl)
        }, (item: RoleCandidateEditor, index: number): string => String(item.key) + ':' + String(index))
      }
      Button(tr('collaboration_role_add_fallback'), { buttonStyle: ButtonStyleMode.TEXTUAL })
        .attributeModifier(ButtonStyles.quiet)
        .enabled(!this.model.collaborationRoleWriting && this.candidates.length < MAX_ROLE_CANDIDATES)
        .onClick((): void => { this.addFallback(); })
      if (this.candidates.length > 1 && this.diversityIssue()) {
        this.secondaryText(tr(this.diversityIssue() === 'source'
          ? 'collaboration_role_fallback_diversity_source' : 'collaboration_role_fallback_diversity_model'))
      }
    }
  }

  @Builder policy() {
    if (this.policyVisible()) {
      PersonaSectionLabel({ text: tr('collaboration_role_policy') })
      Column({ space: Tokens.spaceS }) {
        if (this.candidates.length > 1) {
          Column({ space: Tokens.spaceXs }) {
            this.secondaryText(tr('collaboration_role_fallback_strategy'))
            Select([
              { value: tr('collaboration_role_fallback_strategy_pace') },
              { value: tr('collaboration_role_fallback_strategy_ordered') }
            ])
              .attributeModifier(SelectStyles.inline)
              .width('100%').constraintSize({ minHeight: Tokens.controlTouch })
              .responseRegion({ width: '100%', height: '100%' })
              .value(tr(this.candidatePolicy === 'ordered'
                ? 'collaboration_role_fallback_strategy_ordered' : 'collaboration_role_fallback_strategy_pace'))
              .accessibilityText(tr('collaboration_role_fallback_strategy'))
              .enabled(!this.model.collaborationRoleWriting)
              .onSelect((index: number): void => { this.choosePolicyFallback(index); })
              .id('collaboration-role-fallback-strategy')
            this.secondaryText(tr(this.candidatePolicy === 'ordered'
              ? 'collaboration_role_fallback_strategy_ordered_hint' : 'collaboration_role_fallback_strategy_pace_hint'))
          }.width('100%').alignItems(HorizontalAlign.Start)
        }
        Column({ space: Tokens.spaceXs }) {
          this.secondaryText(tr('collaboration_role_delegation'))
          Select([
            { value: tr('collaboration_role_delegation_prefer') },
            { value: tr('collaboration_role_delegation_always') }
          ])
            .attributeModifier(SelectStyles.inline)
            .width('100%').constraintSize({ minHeight: Tokens.controlTouch })
            .responseRegion({ width: '100%', height: '100%' })
            .value(tr(this.delegationMode === 'always'
              ? 'collaboration_role_delegation_always' : 'collaboration_role_delegation_prefer'))
            .accessibilityText(tr('collaboration_role_delegation'))
            .enabled(!this.model.collaborationRoleWriting)
            .onSelect((index: number): void => { this.chooseDelegation(index); })
            .id('collaboration-role-delegation')
          if (this.delegationMode === 'always') {
            this.secondaryText(tr('collaboration_role_delegation_always_hint'))
          }
        }.width('100%').alignItems(HorizontalAlign.Start)
        Column({ space: Tokens.spaceXs }) {
          this.toggleRow('readonly', tr('collaboration_role_readonly'))
          this.secondaryText(tr('collaboration_role_readonly_hint'))
        }.width('100%').alignItems(HorizontalAlign.Start)
        Column({ space: Tokens.spaceXs }) {
          this.secondaryText(tr('collaboration_role_permission'))
          Select(this.permissionOptions())
            .attributeModifier(SelectStyles.inline)
            .width('100%').constraintSize({ minHeight: Tokens.controlTouch })
            .responseRegion({ width: '100%', height: '100%' })
            .value(this.displayedPermission() ? this.permissionName(this.displayedPermission())
              : tr('collaboration_role_permission_default'))
            .accessibilityText(tr('collaboration_role_permission'))
            .enabled(!this.model.collaborationRoleWriting && !this.readOnlyRole)
            .onSelect((index: number): void => { this.choosePermission(index); })
            .id('collaboration-role-permission')
          if (this.readOnlyRole) {
            this.secondaryText(tr('collaboration_role_readonly_permission_hint'))
          }
        }.width('100%').alignItems(HorizontalAlign.Start)
      }
      .width('100%')
      .padding(Tokens.spaceS)
      .backgroundColor(Colors.control)
      .borderRadius(Tokens.radiusControl)
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder editor() {
    Column() {
      PersonaSheetHeader({
        title: tr(this.role ? 'collaboration_role_edit' : 'collaboration_role_add'),
        onClose: (): void => { this.dismissEditor(); }
      })
      Scroll() {
        Column({ space: Tokens.spaceS }) {
          if (this.role?.kind === 'system') {
            this.secondaryText(tr('collaboration_role_system_notice'))
          }
          PersonaSectionLabel({ text: tr('collaboration_role_identity') })
          this.input(tr('collaboration_role_handle'), this.handle, this.canRename(),
            (value: string): void => { this.handle = value; })
          this.input(tr('collaboration_role_display_name'), this.displayName, true,
            (value: string): void => { this.displayName = value; })

          PersonaSectionLabel({ text: tr('collaboration_role_description') })
          this.input(tr('collaboration_role_description'), this.description, true,
            (value: string): void => { this.description = value; })

          if (this.canSetDefault()) {
            this.toggleRow('default', tr('collaboration_role_make_default'))
          }

          this.execution()

          this.policy()

          PersonaSectionLabel({ text: tr('collaboration_role_prompt') })
          TextArea({ text: this.prompt, placeholder: tr('collaboration_role_prompt') })
            .accessibilityText(tr('collaboration_role_prompt'))
            .width('100%')
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.ink).placeholderColor(Colors.secondary).caretColor(Colors.action)
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusControl)
            .constraintSize({ minHeight: Tokens.controlTouch })
            .enabled(!this.model.collaborationRoleWriting)
            .onChange((value: string): void => { this.prompt = value; })

          if (this.validation || (this.attemptedWrite && this.model.collaborationRoleError)) {
            this.error(trError(this.validation || this.model.collaborationRoleError))
          }
          if (this.model.collaborationRoleWriting) {
            LoadingProgress().width(Tokens.controlTouch).height(Tokens.controlTouch)
          }
          Button(tr('save'), { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.primary)
            .width('100%')
            .enabled(!this.model.collaborationRoleWriting &&
              !(this.attemptedWrite && this.model.collaborationRoleError === 'collaboration_role_conflict'))
            .onClick((): void => { void this.save(); })
            .id('collaboration-role-save')
          if (this.role && canDeleteCollaborationRole(this.role)) {
            Button(tr('delete'), { buttonStyle: ButtonStyleMode.TEXTUAL })
              .attributeModifier(ButtonStyles.quiet)
              .fontColor(Colors.danger)
              .enabled(!this.model.collaborationRoleWriting &&
                !(this.attemptedWrite && this.model.collaborationRoleError === 'collaboration_role_conflict'))
              .onClick((): void => { this.confirmDelete(); })
              .id('collaboration-role-delete')
          }
        }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceL)
      }.layoutWeight(1).width('100%')
    }.width('100%').backgroundColor(Colors.surface).id('collaboration-role-editor')
  }

  @Builder error(message: string) {
    Text(message)
      .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('secondary'))
      .maxFontScale(Tokens.typeMaxScale('secondary'))
      .fontColor(Colors.danger)
  }

  private isEffectiveDefault(role: CollaborationRole): boolean {
    return isDispatchRole(role) && this.model.collaborationRoleDispatchSupported() &&
      this.model.collaborationRoleCatalog?.effectiveDefaultRole === role.id;
  }

  @Builder roleRow(role: CollaborationRole) {
    Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
      Column({ space: Tokens.spaceXs }) {
        Text('@' + role.id + (role.displayName && role.displayName !== role.id ? ' · ' + role.displayName : ''))
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontColor(Colors.link)
          .fontWeight(FontWeight.Medium)
        if (role.kind === 'system') {
          PersonaStatusPill({
            tone: 'neutral',
            label: tr('collaboration_role_system_badge'),
            identity: 'collaboration-role-system-' + role.id
          })
        }
        if (this.isEffectiveDefault(role)) {
          PersonaStatusPill({
            tone: 'neutral',
            label: tr('collaboration_role_default_badge'),
            identity: 'collaboration-role-effective-default-' + role.id
          })
        }
        if (role.kind === 'worker' && (role.readonly === true || roleDelegationMode(role) === 'always' ||
          ((role.candidates?.length ?? 0) > 1 && roleFallbackPolicy(role) === 'ordered'))) {
          Flex({ wrap: FlexWrap.Wrap }) {
            if (role.readonly === true) {
              PersonaStatusPill({
                tone: 'neutral',
                label: tr('collaboration_role_readonly_badge'),
                identity: 'collaboration-role-readonly-' + role.id
              })
            }
            if (roleDelegationMode(role) === 'always') {
              PersonaStatusPill({
                tone: 'neutral',
                label: tr('collaboration_role_always_badge'),
                identity: 'collaboration-role-always-' + role.id
              })
            }
            if ((role.candidates?.length ?? 0) > 1 && roleFallbackPolicy(role) === 'ordered') {
              PersonaStatusPill({
                tone: 'neutral',
                label: tr('collaboration_role_ordered_badge'),
                identity: 'collaboration-role-ordered-' + role.id
              })
            }
          }.width('100%')
        }
        if (role.description) {
          Text(role.description)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        this.secondaryText(this.roleSummary(role))
        if (this.fallbackSummary(role)) {
          this.secondaryText(this.fallbackSummary(role))
        }
      }.alignItems(HorizontalAlign.Start).width('100%').padding(Tokens.spaceS)
    }
    .width('100%').constraintSize({ minHeight: Tokens.controlTouch })
    .backgroundColor(Color.Transparent)
    .enabled(role.kind !== 'unknown' && this.editorAvailable())
    .onClick((): void => { this.open(role.id); })
    .id('collaboration-role-' + role.id)
  }

  private rolesOfKind(kind: CollaborationRoleKind): CollaborationRole[] {
    return (this.model.collaborationRoleCatalog?.roles || []).filter((role: CollaborationRole): boolean => role.kind === kind);
  }

  @Builder secondaryText(text: string) {
    Text(text)
      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption'))
      .maxFontScale(Tokens.typeMaxScale('caption'))
      .fontColor(Colors.secondary)
      .wordBreak(WordBreak.BREAK_WORD)
  }

  @Builder roleGroup(kind: CollaborationRoleKind) {
    Column({ space: Tokens.spaceXs }) {
      PersonaSectionLabel({ text: tr('collaboration_role_' + kind + '_heading') })
      if (kind !== 'unknown') {
        this.secondaryText(tr('collaboration_role_' + kind + '_description'))
      }
      ForEach(this.rolesOfKind(kind), (role: CollaborationRole) => {
        this.roleRow(role)
      }, (role: CollaborationRole): string => role.id + ':' + String(this.model.collaborationRoleCatalog?.revision || 0))
      if (kind === 'worker' && this.model.collaborationRoleCatalog) {
        Button(tr('collaboration_role_add'), { buttonStyle: ButtonStyleMode.TEXTUAL })
          .attributeModifier(ButtonStyles.quiet)
          .enabled(canAddCollaborationRole(this.model.collaborationRoleCatalog) && this.editorAvailable())
          .onClick((): void => { this.open(); })
          .id('collaboration-role-add')
        if (!canAddCollaborationRole(this.model.collaborationRoleCatalog)) {
          this.secondaryText(tr('collaboration_role_limit'))
        }
      }
    }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceXs)
      .id('collaboration-role-group-' + kind)
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      PhoneSectionTitle({ text: tr('collaboration_roles_title') })
      Column({ space: Tokens.spaceXs }) {
        if (this.model.collaborationRoleCatalog) {
          this.roleGroup('worker')
          Divider().color(Colors.divider)
          this.roleGroup('system')
          if (this.rolesOfKind('unknown').length) {
            Divider().color(Colors.divider)
            this.roleGroup('unknown')
          }
        }
        if (this.model.collaborationRoleLoading) {
          LoadingProgress().width(Tokens.controlTouch).height(Tokens.controlTouch)
        }
        if (!this.editorOpen && this.model.collaborationRoleError && !this.model.collaborationRoleCatalog) {
          this.error(trError(this.model.collaborationRoleError))
          Button(tr('retry'), { buttonStyle: ButtonStyleMode.TEXTUAL })
            .attributeModifier(ButtonStyles.quiet)
            .onClick((): void => { void this.model.loadCollaborationRoles(true); })
        }
      }
      .width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceS)
      .backgroundColor(Colors.card(false)).borderRadius(PhoneStyle.cardRadius)
    }
    .width('100%').alignItems(HorizontalAlign.Start)
    .id('collaboration-roles-card')
    .bindSheet($$this.editorOpen, this.editor(), {
      height: SheetSize.LARGE,
      showClose: false,
      onWillDismiss: (dismiss: DismissSheetAction): void => {
        if (!this.model.collaborationRoleWriting) dismiss.dismiss();
      }
    })
  }
}
