import type { ClientModel } from './ClientModel';
import { Wire } from './Wire';
import { HttpFailure } from '../platform/HubTransport';
import {
  cloneInboxAutomationConfig,
  emptyInboxAutomationConfig,
  hasInboxAutomationChanges,
  INBOX_AUTOMATION_MAX_RULES,
  INBOX_AUTOMATION_MAX_SCRIPTS,
  INBOX_AUTOMATION_MAX_SOURCES,
  INBOX_AUTOMATION_PATH,
  INBOX_AUTOMATION_RULE_SOURCES,
  normalizeInboxAutomationConfig,
  parseInboxAutomationAudit,
  parseInboxAutomationConfigStrict,
  parseInboxAutomationReceipt,
  referencedScriptIds,
  validateAutomationRule,
  validateCommandSource,
  validateInboxAutomationConfigDetailed,
  validateWhitelistedScript
} from '../core/InboxAutomation';
import type {
  InboxAutomationAuditEntry,
  InboxAutomationConfig,
  InboxAutomationRule,
  InboxAutomationValidationProblem,
  InboxCommandSource,
  InboxWhitelistedScript
} from '../core/InboxAutomation';

const POLL_INTERVAL_MS: number = 2000;
const POLL_TIMEOUT_MS: number = 15 * 60 * 1000;

export type InboxAutomationApprovalStatus = '' | 'pending' | 'approved' | 'declined' | 'failed' | 'applied';
type LoadOutcome = 'ok' | 'failed' | 'superseded';

@ObservedV2
export class InboxAutomationModel {
  @Trace available: boolean = false;
  @Trace loading: boolean = false;
  @Trace submitting: boolean = false;
  @Trace reconciling: boolean = false;
  @Trace remoteConflict: boolean = false;
  @Trace approvalStatus: InboxAutomationApprovalStatus = '';
  @Trace error: string = '';
  @Trace validationError: string = '';
  @Trace validationProblem: InboxAutomationValidationProblem | null = null;
  @Trace committed: InboxAutomationConfig = emptyInboxAutomationConfig();
  @Trace draft: InboxAutomationConfig = emptyInboxAutomationConfig();
  @Trace audit: InboxAutomationAuditEntry[] = [];

  private model?: ClientModel;
  private generation: number = -1;
  private scope: string = '';
  private manager: string = '';
  private ownerKey: string = '';
  private loadedOwnerKey: string = '';
  private loadSerial: number = 0;
  private submitSerial: number = 0;
  private pendingApprovalId: string = '';
  private pendingSent: InboxAutomationConfig | null = null;
  private editBase: InboxAutomationConfig = emptyInboxAutomationConfig();
  private pollTimer: number = -1;

  private clearPoll(): void {
    if (this.pollTimer !== -1) {
      clearTimeout(this.pollTimer);
      this.pollTimer = -1;
    }
  }

  private effectiveManager(model: ClientModel): string {
    return (model.profile.manager || model.rosterDefaultId || '').trim();
  }

  private ownerKeyFor(model: ClientModel): string {
    return String(model.connectionGeneration()) + '|' + model.scope() + '|' + this.effectiveManager(model);
  }

  private matchesOwner(model: ClientModel): boolean {
    return !!this.model &&
      model === this.model &&
      model.connected &&
      !model.demo &&
      model.owns(this.generation, this.scope) &&
      this.effectiveManager(model) === this.manager;
  }

  private currentLoad(model: ClientModel, loadSeq: number): boolean {
    return loadSeq === this.loadSerial && this.matchesOwner(model);
  }

  private currentSubmit(model: ClientModel, subSeq: number): boolean {
    return subSeq === this.submitSerial && this.matchesOwner(model);
  }

  private resetValidation(): void {
    this.validationError = '';
    this.validationProblem = null;
  }

  private clearState(): void {
    this.loadSerial++;
    this.submitSerial++;
    this.clearPoll();
    this.model = undefined;
    this.generation = -1;
    this.scope = '';
    this.manager = '';
    this.ownerKey = '';
    this.loadedOwnerKey = '';
    this.pendingApprovalId = '';
    this.pendingSent = null;
    this.editBase = emptyInboxAutomationConfig();
    this.available = false;
    this.loading = false;
    this.submitting = false;
    this.reconciling = false;
    this.remoteConflict = false;
    this.approvalStatus = '';
    this.error = '';
    this.resetValidation();
    this.committed = emptyInboxAutomationConfig();
    this.draft = emptyInboxAutomationConfig();
    this.audit = [];
  }

  private clearUnsupportedSameOwner(): void {
    this.submitSerial++;
    this.clearPoll();
    this.pendingApprovalId = '';
    this.pendingSent = null;
    this.editBase = emptyInboxAutomationConfig();
    this.submitting = false;
    this.reconciling = false;
    this.remoteConflict = false;
    this.approvalStatus = '';
    this.available = false;
    this.loadedOwnerKey = '';
    this.committed = emptyInboxAutomationConfig();
    this.draft = emptyInboxAutomationConfig();
    this.audit = [];
    this.error = '';
    this.resetValidation();
  }

  close(): void {
    this.clearState();
  }

  private endpoint(approvalId: string = ''): string {
    // INBOX_AUTOMATION_PATH has no query string.
    const parts: string[] = [];
    if (this.manager) parts.push('manager=' + encodeURIComponent(this.manager));
    if (approvalId) parts.push('approval=' + encodeURIComponent(approvalId));
    return parts.length > 0 ? INBOX_AUTOMATION_PATH + '?' + parts.join('&') : INBOX_AUTOMATION_PATH;
  }

  async load(model: ClientModel, fromApprovalCompletion: boolean = false): Promise<boolean> {
    return (await this.loadInternal(model, fromApprovalCompletion)) === 'ok';
  }

  private async loadInternal(model: ClientModel, fromApprovalCompletion: boolean = false): Promise<LoadOutcome> {
    if (!model.connected || model.demo) {
      if (!this.model || model === this.model) {
        this.clearState();
      }
      return 'failed';
    }
    const nextKey = this.ownerKeyFor(model);
    const sameOwner = !!this.model && model === this.model && nextKey === this.ownerKey;
    if (!sameOwner) {
      // Synchronously clear previous owner's config, audit, and workflow before binding the new owner.
      this.clearState();
      this.model = model;
      this.generation = model.connectionGeneration();
      this.scope = model.scope();
      this.manager = this.effectiveManager(model);
      this.ownerKey = nextKey;
    }
    const loadSeq = ++this.loadSerial;
    const hadLoaded = this.available && this.loadedOwnerKey === nextKey;
    if (!fromApprovalCompletion) {
      this.error = '';
      this.resetValidation();
    }
    this.loading = true;
    try {
      const body = await model.repo().call(
        this.endpoint(),
        'GET',
        undefined,
        '',
        (): boolean => this.currentLoad(model, loadSeq)
      );
      if (!this.currentLoad(model, loadSeq)) return 'superseded';
      const rawConfig: Object | undefined = body && typeof body === 'object' && Wire.has(body, 'config')
        ? Wire.object(body, 'config') as Object
        : undefined;
      const rawAudit: Object | undefined = body && typeof body === 'object'
        ? (Wire.has(body, 'audit') ? (Wire.rows(body, 'audit') as Object) : (Wire.rows(body, 'entries') as Object))
        : undefined;
      const parsed = parseInboxAutomationConfigStrict(rawConfig);
      if (!parsed.ok) {
        if (!hadLoaded) {
          this.available = false;
          this.loadedOwnerKey = '';
          this.committed = emptyInboxAutomationConfig();
          this.draft = emptyInboxAutomationConfig();
          this.audit = [];
        }
        this.error = 'inbox_automation_load_failed';
        return 'failed';
      }
      const cfg = normalizeInboxAutomationConfig(parsed.config);
      this.committed = cloneInboxAutomationConfig(cfg);
      this.audit = parseInboxAutomationAudit(rawAudit);
      this.loadedOwnerKey = nextKey;
      this.available = true;
      // Compare against original editBase (not prevCommitted) so remote changes during a dirty draft raise a conflict instead of silently deleting remote additions.
      const draftDirty = hadLoaded && hasInboxAutomationChanges(this.editBase, this.draft);
      if (fromApprovalCompletion || !hadLoaded || (!this.submitting && !draftDirty)) {
        this.editBase = cloneInboxAutomationConfig(cfg);
        this.draft = cloneInboxAutomationConfig(cfg);
        this.remoteConflict = false;
        // Clear obsolete conflict/load errors once this current authoritative reload succeeds.
        this.error = '';
        this.resetValidation();
      } else {
        // Recompute conflict state whenever a dirty draft is kept so a reverted remote config clears the block.
        this.remoteConflict = hasInboxAutomationChanges(this.editBase, cfg);
        this.error = this.remoteConflict ? 'inbox_automation_remote_conflict' : '';
      }
      return 'ok';
    } catch (failure) {
      if (!this.currentLoad(model, loadSeq)) return 'superseded';
      if (failure instanceof HttpFailure && (failure.status === 404 || failure.status === 405)) {
        this.clearUnsupportedSameOwner();
      } else {
        this.error = 'inbox_automation_load_failed';
      }
      return 'failed';
    } finally {
      if (loadSeq === this.loadSerial) this.loading = false;
    }
  }

  canMutateDraft(): boolean {
    return this.available && !this.submitting && !this.loading && !this.reconciling;
  }

  canSubmitDraft(): boolean {
    return this.canMutateDraft() &&
      !this.remoteConflict &&
      validateInboxAutomationConfigDetailed(this.draft).length === 0 &&
      hasInboxAutomationChanges(this.committed, this.draft);
  }

  private setProblem(key: string, entity: 'config' | 'source' | 'script' | 'rule', id: string): void {
    this.validationProblem = { key: key, entity: entity, id: id };
    this.validationError = 'inbox_automation_err_' + key;
  }

  setEnabled(enabled: boolean): boolean {
    if (!this.canMutateDraft()) return false;
    const next = cloneInboxAutomationConfig(this.draft);
    next.enabled = enabled;
    this.draft = next;
    this.resetValidation();
    return true;
  }

  addSource(source: InboxCommandSource): boolean {
    if (!this.canMutateDraft()) return false;
    if (this.draft.sources.length >= INBOX_AUTOMATION_MAX_SOURCES) {
      this.setProblem('too_many_sources', 'config', '');
      return false;
    }
    const candidate: InboxCommandSource = {
      id: source.id,
      name: (source.name || '').trim(),
      enabled: source.enabled === true,
      command: source.command,
      args: source.args.slice(),
      interval_seconds: source.interval_seconds,
      timeout_seconds: source.timeout_seconds,
      format: source.format,
      tier: source.tier,
      tags: source.tags.slice()
    };
    const err = validateCommandSource(candidate);
    if (err) {
      this.setProblem(err, 'source', candidate.id || '?');
      return false;
    }
    if (INBOX_AUTOMATION_RULE_SOURCES.includes(candidate.id)) {
      this.setProblem('id_reserved', 'source', candidate.id);
      return false;
    }
    if (this.draft.sources.some((item: InboxCommandSource) => item.id === candidate.id)) {
      this.setProblem('duplicate_id', 'source', candidate.id);
      return false;
    }
    const next = cloneInboxAutomationConfig(this.draft);
    next.sources.push(candidate);
    this.draft = next;
    this.resetValidation();
    return true;
  }

  removeSource(id: string): boolean {
    if (!this.canMutateDraft()) return false;
    const next = cloneInboxAutomationConfig(this.draft);
    next.sources = next.sources.filter((item: InboxCommandSource) => item.id !== id);
    this.draft = next;
    this.resetValidation();
    return true;
  }

  addScript(script: InboxWhitelistedScript): boolean {
    if (!this.canMutateDraft()) return false;
    if (this.draft.scripts.length >= INBOX_AUTOMATION_MAX_SCRIPTS) {
      this.setProblem('too_many_scripts', 'config', '');
      return false;
    }
    const candidate: InboxWhitelistedScript = {
      id: script.id,
      name: (script.name || '').trim(),
      enabled: script.enabled === true,
      path: script.path,
      args: script.args.slice(),
      timeout_seconds: script.timeout_seconds
    };
    const err = validateWhitelistedScript(candidate);
    if (err) {
      this.setProblem(err, 'script', candidate.id || '?');
      return false;
    }
    if (this.draft.scripts.some((item: InboxWhitelistedScript) => item.id === candidate.id)) {
      this.setProblem('duplicate_id', 'script', candidate.id);
      return false;
    }
    const next = cloneInboxAutomationConfig(this.draft);
    next.scripts.push(candidate);
    this.draft = next;
    this.resetValidation();
    return true;
  }

  removeScript(id: string): boolean {
    if (!this.canMutateDraft()) return false;
    const refs = referencedScriptIds(this.draft.rules);
    if ((refs.get(id) ?? 0) > 0) {
      // Do not pollute persistent draft validationProblem for a rejected no-op deletion; UI shows a toast.
      return false;
    }
    const next = cloneInboxAutomationConfig(this.draft);
    next.scripts = next.scripts.filter((item: InboxWhitelistedScript) => item.id !== id);
    this.draft = next;
    this.resetValidation();
    return true;
  }

  addRule(rule: InboxAutomationRule): boolean {
    if (!this.canMutateDraft()) return false;
    if (this.draft.rules.length >= INBOX_AUTOMATION_MAX_RULES) {
      this.setProblem('too_many_rules', 'config', '');
      return false;
    }
    const candidate: InboxAutomationRule = {
      id: rule.id,
      name: (rule.name || '').trim(),
      source: rule.source,
      tag: rule.tag,
      value: rule.value,
      script_id: rule.script_id
    };
    const scriptIds = new Set<string>(this.draft.scripts.map((item: InboxWhitelistedScript) => item.id));
    const sourceIds = new Set<string>(this.draft.sources.map((item: InboxCommandSource) => item.id));
    const err = validateAutomationRule(candidate, scriptIds, sourceIds, true);
    if (err) {
      this.setProblem(err, 'rule', candidate.id || '?');
      return false;
    }
    if (this.draft.rules.some((item: InboxAutomationRule) => item.id === candidate.id)) {
      this.setProblem('duplicate_id', 'rule', candidate.id);
      return false;
    }
    const next = cloneInboxAutomationConfig(this.draft);
    next.rules.push(candidate);
    this.draft = next;
    this.resetValidation();
    return true;
  }

  removeRule(id: string): boolean {
    if (!this.canMutateDraft()) return false;
    const next = cloneInboxAutomationConfig(this.draft);
    next.rules = next.rules.filter((item: InboxAutomationRule) => item.id !== id);
    this.draft = next;
    this.resetValidation();
    return true;
  }

  resetDraft(): boolean {
    if (!this.canMutateDraft()) return false;
    this.draft = cloneInboxAutomationConfig(this.committed);
    this.editBase = cloneInboxAutomationConfig(this.committed);
    this.remoteConflict = false;
    this.resetValidation();
    this.error = '';
    return true;
  }

  private async reconcileAfterApproval(model: ClientModel, subSeq: number, sent: InboxAutomationConfig, status: InboxAutomationApprovalStatus): Promise<void> {
    this.pendingApprovalId = '';
    this.pendingSent = null;
    this.committed = cloneInboxAutomationConfig(sent);
    this.editBase = cloneInboxAutomationConfig(sent);
    this.draft = cloneInboxAutomationConfig(sent);
    this.remoteConflict = false;
    this.approvalStatus = status;
    this.submitting = false;
    this.reconciling = true;
    try {
      let outcome: LoadOutcome = 'failed';
      try {
        outcome = await this.loadInternal(model, true);
      } catch (_) {
        outcome = 'failed';
      }
      if (outcome === 'failed' && this.currentSubmit(model, subSeq)) {
        this.error = 'inbox_automation_load_failed';
      }
    } finally {
      if (subSeq === this.submitSerial) {
        this.reconciling = false;
      }
    }
  }

  async submit(model: ClientModel): Promise<InboxAutomationApprovalStatus> {
    if (!this.available || this.loading || this.submitting || this.reconciling || !model.connected || model.demo) {
      return '';
    }
    if (!this.effectiveManager(model) || !this.matchesOwner(model) || !this.loadedOwnerKey || this.loadedOwnerKey !== this.ownerKey) {
      this.error = 'inbox_automation_load_failed';
      return '';
    }
    if (this.remoteConflict) {
      this.error = 'inbox_automation_remote_conflict';
      return '';
    }
    // Validate raw draft BEFORE normalization so untrimmed paths/IDs cannot be silently masked.
    const rawProblems = validateInboxAutomationConfigDetailed(this.draft);
    if (rawProblems.length > 0) {
      this.validationProblem = rawProblems[0];
      this.validationError = 'inbox_automation_err_' + rawProblems[0].key;
      return '';
    }
    const sent = normalizeInboxAutomationConfig(this.draft);
    if (!hasInboxAutomationChanges(this.committed, sent)) {
      if (this.pendingApprovalId !== '' || this.approvalStatus === 'pending') {
        return this.approvalStatus;
      }
      this.error = '';
      this.resetValidation();
      this.approvalStatus = 'applied';
      return 'applied';
    }
    this.clearPoll();
    const subSeq = ++this.submitSerial;
    this.submitting = true;
    this.reconciling = false;
    this.error = '';
    this.resetValidation();
    this.approvalStatus = '';
    this.pendingApprovalId = '';
    this.pendingSent = cloneInboxAutomationConfig(sent);
    try {
      const payload: Record<string, Object> = { 'config': cloneInboxAutomationConfig(sent) as Object };
      const receipt = await model.repo().call(
        this.endpoint(),
        'POST',
        payload,
        '',
        (): boolean => this.currentSubmit(model, subSeq)
      );
      if (!this.currentSubmit(model, subSeq)) return '';
      const parsed = parseInboxAutomationReceipt(receipt, 'post');
      if (parsed.kind === 'pending') {
        this.approvalStatus = 'pending';
        this.pendingApprovalId = parsed.approvalId;
        this.schedulePoll(model, subSeq, parsed.approvalId, Date.now() + POLL_TIMEOUT_MS);
        return 'pending';
      }
      if (parsed.kind === 'unchanged') {
        await this.reconcileAfterApproval(model, subSeq, sent, 'applied');
        return 'applied';
      }
      if (parsed.kind === 'declined') {
        this.pendingApprovalId = '';
        this.pendingSent = null;
        this.approvalStatus = 'declined';
        this.submitting = false;
        return 'declined';
      }
      this.pendingApprovalId = '';
      this.pendingSent = null;
      this.approvalStatus = 'failed';
      this.error = 'failed';
      this.submitting = false;
      return 'failed';
    } catch (_) {
      if (subSeq === this.submitSerial) {
        this.pendingApprovalId = '';
        this.pendingSent = null;
        if (this.matchesOwner(model)) {
          this.error = 'failed';
          this.approvalStatus = 'failed';
        }
        this.submitting = false;
        this.reconciling = false;
      }
      return 'failed';
    }
  }

  private failApprovalTimeout(): void {
    this.clearPoll();
    this.pendingApprovalId = '';
    this.pendingSent = null;
    this.approvalStatus = 'failed';
    this.error = 'inbox_automation_approval_timeout';
    this.submitting = false;
    this.reconciling = false;
  }

  private schedulePoll(model: ClientModel, subSeq: number, approvalId: string, deadline: number): void {
    this.clearPoll();
    if (!this.currentSubmit(model, subSeq)) return;
    if (Date.now() > deadline) {
      this.failApprovalTimeout();
      return;
    }
    this.pollTimer = setTimeout((): void => {
      this.pollTimer = -1;
      void this.pollOnce(model, subSeq, approvalId, deadline);
    }, POLL_INTERVAL_MS);
  }

  private async pollOnce(model: ClientModel, subSeq: number, approvalId: string, deadline: number): Promise<void> {
    if (!this.currentSubmit(model, subSeq)) return;
    if (Date.now() > deadline) {
      this.failApprovalTimeout();
      return;
    }
    try {
      const body = await model.repo().call(
        this.endpoint(approvalId),
        'GET',
        undefined,
        '',
        (): boolean => this.currentSubmit(model, subSeq)
      );
      if (!this.currentSubmit(model, subSeq)) return;
      if (Date.now() > deadline) {
        this.failApprovalTimeout();
        return;
      }
      // Hub GET /assistant/inbox-automation?approval=<id> returns pending | approved | declined | failed.
      const parsed = parseInboxAutomationReceipt(body, 'poll');
      if (parsed.kind === 'pending') {
        this.schedulePoll(model, subSeq, approvalId, deadline);
        return;
      }
      if (parsed.kind === 'approved') {
        const sent = this.pendingSent ? cloneInboxAutomationConfig(this.pendingSent) : cloneInboxAutomationConfig(this.draft);
        await this.reconcileAfterApproval(model, subSeq, sent, 'approved');
        return;
      }
      if (parsed.kind === 'declined') {
        this.pendingApprovalId = '';
        this.pendingSent = null;
        this.approvalStatus = 'declined';
        this.submitting = false;
        return;
      }
      // Invalid or failed receipt terminates polling without modifying committed config.
      this.pendingApprovalId = '';
      this.pendingSent = null;
      this.approvalStatus = 'failed';
      this.error = 'failed';
      this.submitting = false;
    } catch (err) {
      if (!this.currentSubmit(model, subSeq)) {
        if (subSeq === this.submitSerial) {
          this.submitting = false;
          this.reconciling = false;
        }
        return;
      }
      if (err instanceof HttpFailure && err.status >= 400 && err.status < 500 && err.status !== 408 && err.status !== 429) {
        this.pendingApprovalId = '';
        this.pendingSent = null;
        this.submitting = false;
        this.reconciling = false;
        this.approvalStatus = 'failed';
        this.error = 'failed';
        return;
      }
      if (Date.now() > deadline) {
        this.failApprovalTimeout();
        return;
      }
      // Transient network, 408, 429, or 5xx error: keep polling until the deadline.
      this.schedulePoll(model, subSeq, approvalId, deadline);
    }
  }
}
