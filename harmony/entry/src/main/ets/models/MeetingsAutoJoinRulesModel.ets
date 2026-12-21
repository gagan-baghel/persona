/**
 * Hub state model for owner meeting auto-join rules
 * (`GET/PUT /api/v1/meetings/rules`, `schema/wire/meetings.schema.json`).
 */
import { HttpFailure } from '../platform/HubTransport';
import {
  decodeMeetingsErrorCode,
  isMeetingsJoinSupported,
  shouldHideMeetingsForError,
  type MeetingsErrorCodeValue
} from '../core/MeetingsBooking';
import {
  buildMeetingRuleSetPayload,
  hasUnknownMeetingRuleKind,
  KNOWN_MEETING_RULE_KINDS,
  MEETINGS_RULES_PATH,
  parseAuthoritativeMeetingRuleSets,
  parseMeetingRuleSetAck,
  sameCanonicalRuleKeywordList,
  validateMeetingRuleSet,
  withUpdatedRule,
  type MeetingRuleSetView,
  type MeetingRuleValidationError
} from '../core/MeetingsAutoJoinRules';
import type { ClientModel } from './ClientModel';

@ObservedV2
export class MeetingsAutoJoinRulesModel {
  @Trace hiddenByError: boolean = false;
  @Trace unsupported: boolean = false;
  @Trace ruleSets: MeetingRuleSetView[] = [];
  @Trace loading: boolean = false;
  @Trace savingProvider: string = '';
  @Trace errorText: string = '';
  @Trace lastErrorCode: MeetingsErrorCodeValue | '' = '';
  @Trace validationError: MeetingRuleValidationError = '';
  @Trace reconcileRequired: boolean = false;
  @Trace baselineCurrent: boolean = false;
  @Trace reconciledRevision: number = 0;
  @Trace dataRevision: number = 0;
  @Trace confirmedDataRevision: number = 0;
  @Trace resetEpoch: number = 0;
  @Trace providerRevisions: Record<string, number> = {};
  private confirmedSets: MeetingRuleSetView[] = [];
  private confirmedProviderRevisions: Record<string, number> = {};
  private revisionCounter: number = 0;
  private refreshSerial: number = 0;
  private saveSerial: number = 0;
  private mutationEpoch: number = 0;
  private ownerKey: string = '';
  private pendingRefreshAfterSave: boolean = false;
  private suspended: boolean = false;
  private preflightEpoch: number = 0;
  private pendingAmbiguousWrite: MeetingRuleSetView | null = null;

  isAvailable(model: ClientModel): boolean {
    return model.connected && !model.demo && isMeetingsJoinSupported(model.features) && !this.hiddenByError && !this.unsupported;
  }

  canMutate(): boolean {
    return this.savingProvider === '' && !this.loading && !this.reconcileRequired && this.baselineCurrent;
  }

  canMutateProvider(provider: string): boolean {
    if (!this.canMutate()) return false;
    const set = this.findSetForProvider(this.confirmedSets, provider);
    return set !== undefined && !hasUnknownMeetingRuleKind(set);
  }

  /**
   * Read-only view of confirmed rule sets. Note: `confirmedSets` is intentionally updated
   * atomically alongside `@Trace ruleSets`, `@Trace confirmedDataRevision`, and `@Trace providerRevisions`,
   * and reading `confirmedDataRevision` establishes ArkUI `@ObservedV2` tracking dependency.
   */
  confirmedRuleSets(): readonly MeetingRuleSetView[] {
    void this.confirmedDataRevision;
    return this.confirmedSets;
  }

  confirmedRuleSetForProvider(provider: string): MeetingRuleSetView | null {
    void this.confirmedDataRevision;
    for (let i = 0; i < this.confirmedSets.length; i += 1) {
      if (this.confirmedSets[i].provider === provider) {
        return this.confirmedSets[i];
      }
    }
    return null;
  }

  reportValidationError(err: MeetingRuleValidationError): void {
    this.validationError = err;
    this.lastErrorCode = 'invalid_request';
    this.errorText = '';
    this.dataRevision += 1;
  }

  revisionForProvider(provider: string): number {
    const rev = this.providerRevisions[provider];
    return typeof rev === 'number' ? rev : 0;
  }

  confirmedRevisionForProvider(provider: string): number {
    const rev = this.confirmedProviderRevisions[provider];
    return typeof rev === 'number' ? rev : 0;
  }

  bumpProviderUiRevision(provider: string): void {
    this.bumpProviderRevision(provider);
  }

  private bumpConfirmedProviderRevision(provider: string): void {
    const next: Record<string, number> = {};
    const keys = Object.keys(this.confirmedProviderRevisions);
    for (let i = 0; i < keys.length; i += 1) {
      next[keys[i]] = this.confirmedProviderRevisions[keys[i]];
    }
    this.revisionCounter += 1;
    next[provider] = this.revisionCounter;
    this.confirmedProviderRevisions = next;
  }

  clearValidationError(): void {
    if (this.validationError !== '') {
      this.validationError = '';
      if (this.lastErrorCode === 'invalid_request') {
        this.lastErrorCode = '';
        this.errorText = '';
      }
      this.dataRevision += 1;
    }
  }

  private bumpProviderRevision(provider: string): void {
    const next: Record<string, number> = {};
    const keys = Object.keys(this.providerRevisions);
    for (let i = 0; i < keys.length; i += 1) {
      next[keys[i]] = this.providerRevisions[keys[i]];
    }
    this.revisionCounter += 1;
    next[provider] = this.revisionCounter;
    this.providerRevisions = next;
    this.dataRevision += 1;
  }

  private bumpAllProviderRevisions(previousSets: readonly MeetingRuleSetView[], nextSets: readonly MeetingRuleSetView[]): void {
    const next: Record<string, number> = {};
    const keys = Object.keys(this.providerRevisions);
    for (let i = 0; i < keys.length; i += 1) {
      next[keys[i]] = this.providerRevisions[keys[i]];
    }
    const nextConfirmed: Record<string, number> = {};
    const confirmedKeys = Object.keys(this.confirmedProviderRevisions);
    for (let i = 0; i < confirmedKeys.length; i += 1) {
      nextConfirmed[confirmedKeys[i]] = this.confirmedProviderRevisions[confirmedKeys[i]];
    }
    const prevByProvider: Map<string, string> = new Map<string, string>();
    for (let i = 0; i < previousSets.length; i += 1) {
      prevByProvider.set(previousSets[i].provider, JSON.stringify(previousSets[i]));
    }
    let changed = previousSets.length !== nextSets.length;
    for (let i = 0; i < nextSets.length; i += 1) {
      const p = nextSets[i].provider;
      const serialized = JSON.stringify(nextSets[i]);
      const prevSerialized = prevByProvider.get(p);
      if (prevSerialized === undefined || prevSerialized !== serialized) {
        this.revisionCounter += 1;
        next[p] = this.revisionCounter;
        this.revisionCounter += 1;
        nextConfirmed[p] = this.revisionCounter;
        changed = true;
      } else {
        if (!Object.keys(next).includes(p)) {
          this.revisionCounter += 1;
          next[p] = this.revisionCounter;
        }
        if (!Object.keys(nextConfirmed).includes(p)) {
          this.revisionCounter += 1;
          nextConfirmed[p] = this.revisionCounter;
        }
      }
    }
    this.providerRevisions = next;
    this.confirmedProviderRevisions = nextConfirmed;
    if (changed) {
      this.dataRevision += 1;
      this.confirmedDataRevision += 1;
    }
  }

  private scopeOwnerKey(model: ClientModel): string {
    return String(model.connectionGeneration()) + '|' + model.scope();
  }

  reset(): void {
    this.refreshSerial += 1;
    this.saveSerial += 1;
    this.mutationEpoch += 1;
    this.preflightEpoch += 1;
    this.resetEpoch += 1;
    this.pendingRefreshAfterSave = false;
    this.pendingAmbiguousWrite = null;
    this.ownerKey = '';
    this.hiddenByError = false;
    this.unsupported = false;
    this.reconcileRequired = false;
    this.baselineCurrent = false;
    this.suspended = false;
    this.confirmedSets = [];
    this.confirmedProviderRevisions = {};
    this.ruleSets = [];
    this.loading = false;
    this.savingProvider = '';
    this.errorText = '';
    this.lastErrorCode = '';
    this.validationError = '';
    this.providerRevisions = {};
    this.dataRevision += 1;
    this.confirmedDataRevision += 1;
  }

  /**
   * Suspends presentation refreshes across a temporary same-owner page hide while
   * keeping in-flight rule PUT barriers and unresolved reconciliation latches intact.
   */
  suspendForHide(): boolean {
    this.refreshSerial += 1;
    this.preflightEpoch += 1;
    this.loading = false;
    if (this.savingProvider !== '' || this.reconcileRequired) {
      this.suspended = true;
      return true;
    }
    this.reset();
    return false;
  }

  resumeFromHide(): void {
    this.suspended = false;
  }

  private captureRefreshGuard(model: ClientModel): () => boolean {
    const seq = ++this.refreshSerial;
    const gen = model.connectionGeneration();
    const scope = model.scope();
    return (): boolean => this.refreshSerial === seq && model.owns(gen, scope);
  }

  private handleHttpError(error: Object): void {
    if (error instanceof HttpFailure) {
      const code = decodeMeetingsErrorCode(error.code || '');
      if (error.status === 403 || shouldHideMeetingsForError(code)) {
        this.refreshSerial += 1;
        this.loading = false;
        this.hiddenByError = true;
        this.unsupported = false;
        this.reconcileRequired = false;
        this.baselineCurrent = false;
        this.confirmedSets = [];
        this.ruleSets = [];
        this.pendingAmbiguousWrite = null;
        this.dataRevision += 1;
        this.confirmedDataRevision += 1;
        this.errorText = '';
        this.lastErrorCode = '';
        this.validationError = '';
        return;
      }
      if (error.status === 404 || error.status === 405 || error.status === 410 || error.status === 501) {
        // Older hub without /api/v1/meetings/rules (on GET or PUT) silently hides rules while keeping bookings active.
        this.refreshSerial += 1;
        this.loading = false;
        this.unsupported = true;
        this.hiddenByError = false;
        this.reconcileRequired = false;
        this.baselineCurrent = false;
        this.confirmedSets = [];
        this.ruleSets = [];
        this.pendingAmbiguousWrite = null;
        this.dataRevision += 1;
        this.confirmedDataRevision += 1;
        this.errorText = '';
        this.lastErrorCode = '';
        this.validationError = '';
        return;
      }
      this.lastErrorCode = code;
      this.errorText = error.userMessage || '';
    } else {
      this.lastErrorCode = 'unknown';
      this.errorText = '';
    }
  }

  async refresh(model: ClientModel, preserveError: boolean = false): Promise<void> {
    if (!model.connected || model.demo || !isMeetingsJoinSupported(model.features)) {
      this.reset();
      return;
    }
    const nextOwner = this.scopeOwnerKey(model);
    if (this.ownerKey && this.ownerKey !== nextOwner) {
      this.reset();
    }
    this.ownerKey = nextOwner;

    if (this.savingProvider !== '') {
      // Defer overlapping refresh until the active PUT settles so it reads authoritative post-save state.
      this.pendingRefreshAfterSave = true;
      return;
    }
    this.pendingRefreshAfterSave = false;

    const current = this.captureRefreshGuard(model);
    const seq = this.refreshSerial;
    const startEpoch = this.mutationEpoch;
    this.loading = true;
    if (!preserveError) {
      this.errorText = '';
      this.lastErrorCode = '';
      this.validationError = '';
    }
    try {
      const res = await model.repo().call(MEETINGS_RULES_PATH, 'GET', undefined, '', current);
      if (!current()) return;
      if (this.mutationEpoch !== startEpoch || this.savingProvider !== '') {
        // A save started or settled while this GET was in flight; discard stale snapshot.
        return;
      }
      const authoritative = parseAuthoritativeMeetingRuleSets(res);
      if (!authoritative) {
        // Never turn a partial/malformed GET snapshot into an editable all-off baseline.
        this.baselineCurrent = false;
        this.lastErrorCode = 'unknown';
        this.errorText = '';
        return;
      }
      const parsed = authoritative.sets.slice();
      const previous = this.confirmedSets.slice();
      const wasReconciling = this.reconcileRequired;
      const ambiguousWrite = this.pendingAmbiguousWrite;
      if (wasReconciling) {
        if (ambiguousWrite !== null) {
          const reconciledTarget = this.findSetForProvider(parsed, ambiguousWrite.provider);
          if (this.matchesSubmittedKnownRules(ambiguousWrite, reconciledTarget)) {
            this.lastErrorCode = '';
            this.errorText = '';
            this.validationError = '';
          } else {
            this.lastErrorCode = 'unknown';
            this.errorText = '';
            this.validationError = '';
          }
        }
        this.pendingAmbiguousWrite = null;
      }
      this.hiddenByError = false;
      this.unsupported = false;
      this.reconcileRequired = false;
      this.baselineCurrent = true;
      this.confirmedSets = parsed.slice();
      this.ruleSets = parsed;
      this.bumpAllProviderRevisions(previous, parsed);
      if (wasReconciling) {
        this.reconciledRevision += 1;
      }
    } catch (error) {
      if (!current()) return;
      if (this.mutationEpoch === startEpoch && this.savingProvider === '') {
        this.baselineCurrent = false;
        this.handleHttpError(error as Object);
      }
    } finally {
      if (this.refreshSerial === seq) this.loading = false;
    }
  }

  private matchesSubmittedKnownRules(submitted: MeetingRuleSetView, actual: MeetingRuleSetView | undefined): boolean {
    if (!actual || submitted.provider !== actual.provider) return false;
    if (hasUnknownMeetingRuleKind(submitted) || hasUnknownMeetingRuleKind(actual)) return false;
    if (submitted.includePrivate !== actual.includePrivate ||
      submitted.includeUnanswered !== actual.includeUnanswered ||
      !sameCanonicalRuleKeywordList(submitted.excludeKeywords, actual.excludeKeywords)) {
      return false;
    }
    const kinds: readonly string[] = KNOWN_MEETING_RULE_KINDS;
    for (let i = 0; i < kinds.length; i += 1) {
      const k = kinds[i];
      let subOn = false;
      let subWords: readonly string[] = [];
      let actOn = false;
      let actWords: readonly string[] = [];
      for (let j = 0; j < submitted.rules.length; j += 1) {
        if (submitted.rules[j].kind === k) {
          subOn = submitted.rules[j].on;
          subWords = submitted.rules[j].keywords;
          break;
        }
      }
      for (let j = 0; j < actual.rules.length; j += 1) {
        if (actual.rules[j].kind === k) {
          actOn = actual.rules[j].on;
          actWords = actual.rules[j].keywords;
          break;
        }
      }
      if (subOn !== actOn) {
        return false;
      }
      if (k === 'title' && !sameCanonicalRuleKeywordList(subWords, actWords)) {
        return false;
      }
    }
    return true;
  }

  private replaceInSets(sets: MeetingRuleSetView[], target: MeetingRuleSetView): MeetingRuleSetView[] {
    const next: MeetingRuleSetView[] = [];
    let replaced = false;
    for (let i = 0; i < sets.length; i += 1) {
      if (sets[i].provider === target.provider) {
        next.push(target);
        replaced = true;
      } else {
        next.push(sets[i]);
      }
    }
    if (!replaced) next.push(target);
    return next;
  }

  private resolveConfirmedSet(provider: string, expectedBaselineRevision: number): MeetingRuleSetView | null {
    if (this.confirmedRevisionForProvider(provider) !== expectedBaselineRevision) {
      return null;
    }
    for (let i = 0; i < this.confirmedSets.length; i += 1) {
      if (this.confirmedSets[i].provider === provider) {
        return this.confirmedSets[i];
      }
    }
    return null;
  }

  private findSetForProvider(sets: readonly MeetingRuleSetView[], provider: string): MeetingRuleSetView | undefined {
    for (let i = 0; i < sets.length; i += 1) {
      if (sets[i].provider === provider) {
        return sets[i];
      }
    }
    return undefined;
  }

  private settlePostSaveRefresh(model: ClientModel, shouldRefresh: boolean, preserveError: boolean): void {
    if (this.suspended) {
      this.pendingRefreshAfterSave = shouldRefresh;
    } else {
      this.pendingRefreshAfterSave = false;
      if (shouldRefresh && model.connected && !model.demo &&
        isMeetingsJoinSupported(model.features) && !this.unsupported && !this.hiddenByError) {
        void this.refresh(model, preserveError);
      }
    }
  }

  private adoptUnchangedOtherProviderSets(freshSets: readonly MeetingRuleSetView[], targetProvider: string): boolean {
    const previous = this.confirmedSets.slice();
    const freshByProvider: Map<string, MeetingRuleSetView> = new Map<string, MeetingRuleSetView>();
    for (let i = 0; i < freshSets.length; i += 1) {
      freshByProvider.set(freshSets[i].provider, freshSets[i]);
    }
    const nextConfirmed: MeetingRuleSetView[] = [];
    for (let i = 0; i < freshSets.length; i += 1) {
      const s = freshSets[i];
      if (s.provider !== targetProvider) {
        nextConfirmed.push(s);
      } else {
        const curTarget = this.findSetForProvider(this.confirmedSets, targetProvider);
        nextConfirmed.push(curTarget ? curTarget : s);
      }
    }
    const prevByProvider: Map<string, string> = new Map<string, string>();
    for (let i = 0; i < previous.length; i += 1) {
      if (previous[i].provider !== targetProvider) {
        prevByProvider.set(previous[i].provider, JSON.stringify(previous[i]));
      }
    }
    let otherChanged = false;
    for (let i = 0; i < freshSets.length; i += 1) {
      const s = freshSets[i];
      if (s.provider === targetProvider) continue;
      if (prevByProvider.get(s.provider) !== JSON.stringify(s)) {
        otherChanged = true;
        break;
      }
    }
    if (!otherChanged) {
      for (let i = 0; i < previous.length; i += 1) {
        if (previous[i].provider !== targetProvider && !freshByProvider.has(previous[i].provider)) {
          otherChanged = true;
          break;
        }
      }
    }
    if (otherChanged) {
      this.confirmedSets = nextConfirmed.slice();
      this.ruleSets = nextConfirmed;
      this.bumpAllProviderRevisions(previous, nextConfirmed);
    }
    return otherChanged;
  }

  /**
   * Preflight authoritative GET before PUT replacement narrows cross-client overwrite risk
   * (accepted residual GET-to-PUT race without server ETag/If-Match CAS).
   */
  private async saveFieldScopedRuleChange(
    model: ClientModel,
    provider: string,
    expectedBaselineRevision: number,
    applyFieldChange: (base: MeetingRuleSetView) => MeetingRuleSetView
  ): Promise<MeetingRuleSetView | null> {
    if (!this.isAvailable(model) || !this.canMutate()) {
      this.bumpProviderRevision(provider);
      return null;
    }
    const nextOwner = this.scopeOwnerKey(model);
    if (this.ownerKey && this.ownerKey !== nextOwner) {
      this.reset();
      return null;
    }
    this.ownerKey = nextOwner;
    const renderedBase = this.resolveConfirmedSet(provider, expectedBaselineRevision);
    if (!renderedBase) {
      this.bumpProviderRevision(provider);
      return null;
    }
    if (hasUnknownMeetingRuleKind(renderedBase)) {
      this.validationError = 'unsupported_rule_kind';
      this.lastErrorCode = '';
      this.errorText = '';
      this.bumpProviderRevision(provider);
      return null;
    }
    const previewNext = applyFieldChange(renderedBase);
    const previewErr = validateMeetingRuleSet(previewNext);
    if (previewErr !== '') {
      this.validationError = previewErr;
      this.lastErrorCode = previewErr === 'unsupported_rule_kind' ? '' : 'invalid_request';
      this.errorText = '';
      this.bumpProviderRevision(provider);
      return null;
    }
    if (!buildMeetingRuleSetPayload(previewNext)) {
      this.bumpProviderRevision(provider);
      return null;
    }

    this.mutationEpoch += 1;
    const saveSeq = ++this.saveSerial;
    const startPreflightEpoch = this.preflightEpoch;
    const gen = model.connectionGeneration();
    const scope = model.scope();
    const current = (): boolean => this.saveSerial === saveSeq && model.owns(gen, scope);
    this.savingProvider = provider;
    this.pendingAmbiguousWrite = null;
    this.errorText = '';
    this.lastErrorCode = '';
    this.validationError = '';
    let handedOffToPut = false;
    let preGetFailed = false;
    let abortedRulesChanged = false;
    let abortedPreflightLifecycle = false;
    let otherProvidersChanged = false;
    try {
      const freshRes = await model.repo().call(MEETINGS_RULES_PATH, 'GET', undefined, '', current);
      if (!current()) return null;
      if (this.suspended || this.preflightEpoch !== startPreflightEpoch) {
        // Hide or hide->restore happened before PUT dispatched; abort cleanly and revert visual toggle.
        this.bumpProviderRevision(provider);
        this.pendingRefreshAfterSave = true;
        abortedPreflightLifecycle = true;
        return null;
      }
      const authoritative = parseAuthoritativeMeetingRuleSets(freshRes);
      if (!authoritative) {
        this.mutationEpoch += 1;
        this.baselineCurrent = false;
        this.lastErrorCode = 'unknown';
        this.errorText = '';
        this.bumpProviderRevision(provider);
        preGetFailed = true;
        return null;
      }
      const freshTarget = this.findSetForProvider(authoritative.sets, provider);
      if (freshTarget && hasUnknownMeetingRuleKind(freshTarget)) {
        this.mutationEpoch += 1;
        const previous = this.confirmedSets.slice();
        const parsed = authoritative.sets.slice();
        this.hiddenByError = false;
        this.unsupported = false;
        this.reconcileRequired = false;
        this.baselineCurrent = true;
        this.confirmedSets = parsed.slice();
        this.ruleSets = parsed;
        this.validationError = 'unsupported_rule_kind';
        this.lastErrorCode = '';
        this.errorText = '';
        this.pendingRefreshAfterSave = false;
        abortedRulesChanged = true;
        if (this.saveSerial === saveSeq) this.savingProvider = '';
        this.bumpAllProviderRevisions(previous, parsed);
        this.reconciledRevision += 1;
        return null;
      }
      if (!freshTarget || !this.matchesSubmittedKnownRules(renderedBase, freshTarget)) {
        this.mutationEpoch += 1;
        const previous = this.confirmedSets.slice();
        const parsed = authoritative.sets.slice();
        this.hiddenByError = false;
        this.unsupported = false;
        this.reconcileRequired = false;
        this.baselineCurrent = true;
        this.confirmedSets = parsed.slice();
        this.ruleSets = parsed;
        this.validationError = 'rules_changed';
        this.lastErrorCode = '';
        this.errorText = '';
        this.pendingRefreshAfterSave = false;
        abortedRulesChanged = true;
        if (this.saveSerial === saveSeq) this.savingProvider = '';
        this.bumpAllProviderRevisions(previous, parsed);
        this.reconciledRevision += 1;
        return null;
      }
      otherProvidersChanged = this.adoptUnchangedOtherProviderSets(authoritative.sets, provider);
      const nextSet = applyFieldChange(freshTarget);
      const validationErr = validateMeetingRuleSet(nextSet);
      if (validationErr !== '') {
        this.validationError = validationErr;
        this.lastErrorCode = validationErr === 'unsupported_rule_kind' ? '' : 'invalid_request';
        this.errorText = '';
        this.bumpProviderRevision(provider);
        return null;
      }
      const body = buildMeetingRuleSetPayload(nextSet);
      if (!body) {
        this.bumpProviderRevision(provider);
        return null;
      }
      handedOffToPut = true;
      return await this.performPutRuleSet(model, nextSet, body, saveSeq, current, otherProvidersChanged);
    } catch (error) {
      if (!current()) return null;
      this.mutationEpoch += 1;
      this.baselineCurrent = false;
      this.bumpProviderRevision(provider);
      preGetFailed = true;
      this.handleHttpError(error as Object);
      return null;
    } finally {
      if (!handedOffToPut) {
        if (this.saveSerial === saveSeq) this.savingProvider = '';
        if (current() && otherProvidersChanged) {
          this.confirmedDataRevision += 1;
          this.reconciledRevision += 1;
        }
        if (current() && (this.pendingRefreshAfterSave || abortedPreflightLifecycle)) {
          this.settlePostSaveRefresh(model, true, preGetFailed || abortedRulesChanged);
        }
      }
    }
  }

  async setRuleEnabled(
    model: ClientModel,
    provider: string,
    expectedBaselineRevision: number,
    kind: string,
    on: boolean,
    keywordsOverride?: readonly string[]
  ): Promise<MeetingRuleSetView | null> {
    return await this.saveFieldScopedRuleChange(
      model,
      provider,
      expectedBaselineRevision,
      (baseSet: MeetingRuleSetView): MeetingRuleSetView => {
        let existingKeywords: readonly string[] = [];
        for (let i = 0; i < baseSet.rules.length; i += 1) {
          if (baseSet.rules[i].kind === kind) {
            existingKeywords = baseSet.rules[i].keywords;
            break;
          }
        }
        return withUpdatedRule(baseSet, kind, on, keywordsOverride !== undefined ? keywordsOverride : existingKeywords);
      }
    );
  }

  async setExclusionKeywords(
    model: ClientModel,
    provider: string,
    expectedBaselineRevision: number,
    excludeKeywords: readonly string[]
  ): Promise<MeetingRuleSetView | null> {
    return await this.saveFieldScopedRuleChange(
      model,
      provider,
      expectedBaselineRevision,
      (baseSet: MeetingRuleSetView): MeetingRuleSetView => ({
        provider: baseSet.provider,
        rules: baseSet.rules,
        excludeKeywords: excludeKeywords.slice(),
        includePrivate: baseSet.includePrivate,
        includeUnanswered: baseSet.includeUnanswered
      })
    );
  }

  async setExclusionFlag(
    model: ClientModel,
    provider: string,
    expectedBaselineRevision: number,
    field: 'private' | 'unanswered',
    skip: boolean
  ): Promise<MeetingRuleSetView | null> {
    return await this.saveFieldScopedRuleChange(
      model,
      provider,
      expectedBaselineRevision,
      (baseSet: MeetingRuleSetView): MeetingRuleSetView => ({
        provider: baseSet.provider,
        rules: baseSet.rules,
        excludeKeywords: baseSet.excludeKeywords,
        includePrivate: field === 'private' ? !skip : baseSet.includePrivate,
        includeUnanswered: field === 'unanswered' ? !skip : baseSet.includeUnanswered
      })
    );
  }

  async saveRuleSet(
    model: ClientModel,
    nextSet: MeetingRuleSetView,
    expectedBaselineRevision: number
  ): Promise<MeetingRuleSetView | null> {
    return await this.saveFieldScopedRuleChange(
      model,
      nextSet.provider,
      expectedBaselineRevision,
      (): MeetingRuleSetView => nextSet
    );
  }

  private async performPutRuleSet(
    model: ClientModel,
    nextSet: MeetingRuleSetView,
    body: Record<string, Object>,
    saveSeq: number,
    current: () => boolean,
    otherProvidersChanged: boolean = false
  ): Promise<MeetingRuleSetView | null> {
    // Optimistically update view from confirmed baseline; keep confirmedSets untouched until ACK.
    this.ruleSets = this.replaceInSets(this.confirmedSets, nextSet);
    this.bumpProviderRevision(nextSet.provider);
    let triggerFollowUpRefresh = false;
    let saveFailed = false;
    try {
      const res = await model.repo().call(MEETINGS_RULES_PATH, 'PUT', body, '', current);
      if (!current()) return null;
      this.mutationEpoch += 1;
      const saved = parseMeetingRuleSetAck(res, nextSet.provider);
      if (!saved || !this.matchesSubmittedKnownRules(nextSet, saved)) {
        this.ruleSets = this.confirmedSets.slice();
        this.lastErrorCode = 'unknown';
        this.errorText = '';
        this.reconcileRequired = true;
        this.baselineCurrent = false;
        this.pendingAmbiguousWrite = nextSet;
        this.bumpProviderRevision(nextSet.provider);
        triggerFollowUpRefresh = true;
        saveFailed = true;
        return null;
      }
      this.pendingAmbiguousWrite = null;
      this.hiddenByError = false;
      this.unsupported = false;
      this.reconcileRequired = false;
      this.baselineCurrent = true;
      this.confirmedSets = this.replaceInSets(this.confirmedSets, saved);
      this.ruleSets = this.confirmedSets.slice();
      if (this.saveSerial === saveSeq) this.savingProvider = '';
      this.bumpConfirmedProviderRevision(nextSet.provider);
      this.confirmedDataRevision += 1;
      this.bumpProviderRevision(nextSet.provider);
      return saved;
    } catch (error) {
      if (!current()) return null;
      this.mutationEpoch += 1;
      this.ruleSets = this.confirmedSets.slice();
      this.bumpProviderRevision(nextSet.provider);
      saveFailed = true;
      const ambiguous = error instanceof HttpFailure && (error.resultUnknown || error.resultPending);
      if (ambiguous) {
        this.reconcileRequired = true;
        this.baselineCurrent = false;
        this.pendingAmbiguousWrite = nextSet;
        triggerFollowUpRefresh = true;
      }
      this.handleHttpError(error as Object);
      return null;
    } finally {
      if (this.saveSerial === saveSeq) this.savingProvider = '';
      if (current() && saveFailed && otherProvidersChanged) {
        this.confirmedDataRevision += 1;
        if (!triggerFollowUpRefresh) {
          this.reconciledRevision += 1;
        }
      }
      if (current()) {
        this.settlePostSaveRefresh(model, triggerFollowUpRefresh || this.pendingRefreshAfterSave, saveFailed);
      }
    }
  }
}
