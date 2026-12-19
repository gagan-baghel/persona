/**
 * Pure TypeScript Switch-All Models contract matching `schema/wire/model-switch-all.schema.json`
 * (#33671, #33740, #33872). Zero ArkUI imports and ArkTS-strict compliant.
 */

export type ModelSwitchSourceGroup = 'launcher' | 'managed' | 'api';

export type ModelSwitchSourceHealth = 'ok' | 'limited' | 'down' | 'unknown';

export type ModelSwitchTargetKind = 'default' | 'override' | 'routine' | 'preset' | 'conversation' | 'unknown';

export type ModelSwitchSkipCode =
  | 'already_matches'
  | 'incompatible'
  | 'read_only'
  | 'triage_in_use'
  | 'launcher_required'
  | 'invalid_model'
  | 'no_active_profile'
  | 'balanced_kept'
  | 'background_kept'
  | 'keeps_its_agent'
  | 'pinned_direction'
  | 'pinned_conversation'
  | 'unknown';

export interface ModelSwitchSourceModel {
  readonly id: string;
  readonly name: string;
  readonly efforts: readonly string[];
  readonly defaultEffort: string;
}

export interface ModelSwitchSource {
  readonly provider: string;
  readonly name: string;
  readonly group: ModelSwitchSourceGroup;
  readonly agent: string;
  readonly health: ModelSwitchSourceHealth;
  readonly healthNote: string;
  readonly models: readonly ModelSwitchSourceModel[];
  readonly quotaLeftPercent?: number;
  readonly defaultModel?: string;
  readonly machines?: readonly string[];
}

export interface ModelInheritanceCounts {
  readonly total: number;
  readonly byRootAssistant: number;
  readonly byRootAgentNew: number;
  readonly byRootKb: number;
  readonly plugins: number;
}

export interface ModelInheritanceCatalogMeta {
  readonly layoutVersion: number;
  readonly overridesRevision: string;
  readonly overrideWrites: boolean;
  readonly switchAll: boolean;
  readonly counts: ModelInheritanceCounts;
}

export interface ModelSwitchBinding {
  readonly provider: string;
  readonly providerName: string;
  readonly model: string;
  readonly effort: string;
}

export interface ModelSwitchChange {
  readonly kind: ModelSwitchTargetKind;
  readonly id: string;
  readonly name: string;
  readonly before: ModelSwitchBinding;
  readonly after: ModelSwitchBinding;
  readonly afterCandidates: readonly ModelSwitchBinding[];
  readonly balanced: boolean;
}

export type ModelConversationRole = 'main' | 'supervisor' | 'other' | 'unknown';
export type ModelPickSource = 'app' | 'start' | 'tier' | 'switch' | 'chat' | 'last_good' | 'unknown';

export interface ModelConversationPick {
  readonly sessionId: string;
  readonly machineId: string;
  readonly title: string;
  readonly current: ModelSwitchBinding;
  readonly role: ModelConversationRole;
  readonly source: ModelPickSource;
  readonly pickedAt: string;
  readonly launcherChange: boolean;
  readonly otherEngine: boolean;
  readonly pinned: boolean;
}

export interface ModelRoutinePick {
  readonly taskId: string;
  readonly title: string;
  readonly current: ModelSwitchBinding;
}

export interface ModelConversationPicks {
  readonly conversations: readonly ModelConversationPick[];
  readonly routines: readonly ModelRoutinePick[];
}

export interface ModelDirectionPin {
  readonly directionId: string;
  readonly provider: string;
  readonly model: string;
  readonly effort: string;
  readonly updatedAt: string;
}

export interface ModelDirectionLead {
  readonly directionId: string;
  readonly title: string;
  readonly pinned: boolean;
}

export interface ModelDirectionPins {
  readonly pins: readonly ModelDirectionPin[];
  readonly leads: readonly ModelDirectionLead[];
  readonly hasLeadsField: boolean;
}

export interface PinnedTargetCounts {
  readonly directions: number;
  readonly conversations: number;
}

export interface DetailedPartitionedModelSwitchSkips {
  readonly backgroundKept: readonly ModelSwitchSkippedEntry[];
  readonly pinnedSkips: readonly ModelSwitchSkippedEntry[];
  readonly otherSkips: readonly ModelSwitchSkippedEntry[];
}

export type ModelSwitchTiersMode = 'keep_balanced' | 'all';

export interface ModelSwitchSourcesSnapshot {
  readonly sources: readonly ModelSwitchSource[];
  readonly balanced: boolean;
  readonly backgroundOptIn: boolean;
}

export interface ModelSwitchSourceTarget {
  readonly provider: string;
  readonly model?: string;
  readonly effort?: string;
}

export interface BuildModelSwitchAllRequestOptions {
  readonly provider: string;
  readonly expectedRevision: string;
  readonly dryRun: boolean;
  readonly model?: string;
  readonly effort?: string;
  readonly sources?: readonly ModelSwitchSourceTarget[];
  readonly backgroundOptIn: boolean;
  readonly includeBackground?: boolean;
  readonly includeOverrides?: boolean;
  readonly includeTiers?: boolean;
  readonly tiersOnly?: boolean;
  readonly tiersMode?: ModelSwitchTiersMode;
  readonly followDefaults?: boolean;
  readonly clearRoutineOverrides?: boolean;
}

export interface ModelSwitchSkippedEntry {
  readonly kind: ModelSwitchTargetKind;
  readonly id: string;
  readonly name: string;
  readonly code: ModelSwitchSkipCode;
  readonly reason: string;
}

export interface PartitionedModelSwitchSkips {
  readonly keptByDefault: readonly ModelSwitchSkippedEntry[];
  readonly otherSkips: readonly ModelSwitchSkippedEntry[];
}

export interface ModelSwitchAllSummary {
  readonly dryRun: boolean;
  readonly applied: boolean;
  readonly revision: string;
  readonly changesCount: number;
  readonly skipped: readonly ModelSwitchSkippedEntry[];
  readonly undoReceipt: string;
  readonly changes?: readonly ModelSwitchChange[];
  readonly conversations?: readonly ModelConversationPick[];
  readonly willCreateProfile?: boolean;
  readonly createdProfile?: boolean;
  readonly activeProfileName?: string;
}

function asRecord(value: Object | undefined | null): Record<string, Object> | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return value as Record<string, Object>;
}

function readText(raw: Record<string, Object> | undefined, key: string): string {
  if (!raw) return '';
  const value = raw[key];
  return typeof value === 'string' ? value.trim() : '';
}

function readStrings(raw: Record<string, Object> | undefined, key: string): string[] {
  if (!raw || !Array.isArray(raw[key])) return [];
  const items = raw[key] as Object[];
  const out: string[] = [];
  for (let i = 0; i < items.length; i += 1) {
    if (typeof items[i] === 'string') {
      const s = (items[i] as string).trim();
      if (s) out.push(s);
    }
  }
  return out;
}

const KNOWN_GROUPS: readonly ModelSwitchSourceGroup[] = ['launcher', 'managed', 'api'];
const KNOWN_HEALTHS: readonly ModelSwitchSourceHealth[] = ['ok', 'limited', 'down', 'unknown'];
const KNOWN_KINDS: readonly ModelSwitchTargetKind[] = ['default', 'override', 'routine', 'preset', 'conversation'];
const KNOWN_SKIP_CODES: readonly ModelSwitchSkipCode[] = [
  'already_matches',
  'incompatible',
  'read_only',
  'triage_in_use',
  'launcher_required',
  'invalid_model',
  'no_active_profile',
  'balanced_kept',
  'background_kept',
  'keeps_its_agent',
  'pinned_direction',
  'pinned_conversation'
];

export function decodeModelSwitchSkipCode(raw: string): ModelSwitchSkipCode {
  const clean = (raw || '').trim();
  for (let i = 0; i < KNOWN_SKIP_CODES.length; i += 1) {
    if (KNOWN_SKIP_CODES[i] === clean) return KNOWN_SKIP_CODES[i];
  }
  return 'unknown';
}

function decodeGroup(raw: string): ModelSwitchSourceGroup {
  for (let i = 0; i < KNOWN_GROUPS.length; i += 1) {
    if (KNOWN_GROUPS[i] === raw) return KNOWN_GROUPS[i];
  }
  return 'api';
}

function decodeHealth(raw: string): ModelSwitchSourceHealth {
  for (let i = 0; i < KNOWN_HEALTHS.length; i += 1) {
    if (KNOWN_HEALTHS[i] === raw) return KNOWN_HEALTHS[i];
  }
  return 'unknown';
}

function decodeTargetKind(raw: string): ModelSwitchTargetKind {
  for (let i = 0; i < KNOWN_KINDS.length; i += 1) {
    if (KNOWN_KINDS[i] === raw) return KNOWN_KINDS[i];
  }
  return 'unknown';
}

function readFiniteInt(raw: Record<string, Object> | undefined, key: string): number | undefined {
  if (!raw) return undefined;
  const value = raw[key];
  return typeof value === 'number' && Number.isFinite(value) ? Math.floor(value) : undefined;
}

const KNOWN_ROLES: readonly ModelConversationRole[] = ['main', 'supervisor', 'other'];
const KNOWN_PICK_SOURCES: readonly ModelPickSource[] = ['app', 'start', 'tier', 'switch', 'chat', 'last_good'];

function decodeRole(raw: string): ModelConversationRole {
  for (let i = 0; i < KNOWN_ROLES.length; i += 1) {
    if (KNOWN_ROLES[i] === raw) return KNOWN_ROLES[i];
  }
  return 'unknown';
}

function decodePickSource(raw: string): ModelPickSource {
  for (let i = 0; i < KNOWN_PICK_SOURCES.length; i += 1) {
    if (KNOWN_PICK_SOURCES[i] === raw) return KNOWN_PICK_SOURCES[i];
  }
  return 'unknown';
}

function parseBinding(raw: Object | undefined | null): ModelSwitchBinding {
  const rec = asRecord(raw);
  return {
    provider: readText(rec, 'provider'),
    providerName: readText(rec, 'provider_name'),
    model: readText(rec, 'model'),
    effort: readText(rec, 'effort')
  };
}

function parseConversationPick(raw: Object | undefined | null): ModelConversationPick | null {
  const rec = asRecord(raw);
  if (!rec) return null;
  const sessionId = readText(rec, 'session_id');
  const machineId = readText(rec, 'machine_id');
  if (!sessionId || !machineId) return null;
  return {
    sessionId: sessionId,
    machineId: machineId,
    title: readText(rec, 'title'),
    current: parseBinding(rec['current']),
    role: decodeRole(readText(rec, 'role')),
    source: decodePickSource(readText(rec, 'source')),
    pickedAt: readText(rec, 'picked_at'),
    launcherChange: rec['launcher_change'] === true,
    otherEngine: rec['other_engine'] === true,
    pinned: rec['pinned'] === true
  };
}

/** Parses `inheritance` metadata attached to `GET /api/v1/model-config` (`model-inheritance.schema.json`). */
export function parseModelInheritanceCatalog(raw: Object | undefined | null): ModelInheritanceCatalogMeta | null {
  const rec = asRecord(raw);
  if (!rec) return null;
  const layoutVersion = readFiniteInt(rec, 'layout_version');
  const overridesRevision = readText(rec, 'overrides_revision');
  const countsRec = asRecord(rec['counts']);
  if (layoutVersion !== 1 || !overridesRevision || !countsRec) return null;
  const byRoot = asRecord(countsRec['by_root']);
  return {
    layoutVersion: layoutVersion,
    overridesRevision: overridesRevision,
    overrideWrites: rec['override_writes'] === true,
    switchAll: rec['switch_all'] === true,
    counts: {
      total: Math.max(0, readFiniteInt(countsRec, 'total') ?? 0),
      byRootAssistant: Math.max(0, readFiniteInt(byRoot, 'assistant') ?? 0),
      byRootAgentNew: Math.max(0, readFiniteInt(byRoot, 'agent.new') ?? 0),
      byRootKb: Math.max(0, readFiniteInt(byRoot, 'kb') ?? 0),
      plugins: Math.max(0, readFiniteInt(countsRec, 'plugins') ?? 0)
    }
  };
}

export function parseModelSwitchSources(raw: Object | undefined | null): ModelSwitchSourcesSnapshot {
  const rec = asRecord(raw);
  const sources: ModelSwitchSource[] = [];
  if (rec && Array.isArray(rec['sources'])) {
    const rows = rec['sources'] as Object[];
    for (let i = 0; i < rows.length; i += 1) {
      const s = asRecord(rows[i]);
      if (!s) continue;
      const provider = readText(s, 'provider');
      if (!provider) continue;
      const models: ModelSwitchSourceModel[] = [];
      if (Array.isArray(s['models'])) {
        const rawModels = s['models'] as Object[];
        for (let j = 0; j < rawModels.length; j += 1) {
          const m = asRecord(rawModels[j]);
          if (!m) continue;
          const id = readText(m, 'id');
          if (!id) continue;
          models.push({
            id: id,
            name: readText(m, 'name') || id,
            efforts: readStrings(m, 'efforts'),
            defaultEffort: readText(m, 'default_effort')
          });
        }
      }
      const quotaLeft = readFiniteInt(s, 'quota_left_percent');
      const defaultModel = readText(s, 'default_model');
      const machines = readStrings(s, 'machines');
      sources.push({
        provider: provider,
        name: readText(s, 'name') || provider,
        group: decodeGroup(readText(s, 'group')),
        agent: readText(s, 'agent'),
        health: decodeHealth(readText(s, 'health')),
        healthNote: readText(s, 'health_note'),
        models: models,
        quotaLeftPercent: quotaLeft,
        defaultModel: defaultModel || undefined,
        machines: machines.length > 0 ? machines : undefined
      });
    }
  }
  return {
    sources: sources,
    balanced: rec?.['balanced'] === true,
    backgroundOptIn: rec?.['background_opt_in'] === true
  };
}

export function buildModelSwitchAllRequest(opts: BuildModelSwitchAllRequestOptions): Record<string, Object> {
  const body: Record<string, Object> = {
    provider: opts.provider.trim(),
    expected_revision: opts.expectedRevision.trim(),
    dry_run: opts.dryRun === true
  };
  if (opts.model && opts.model.trim()) {
    body['model'] = opts.model.trim();
  }
  if (opts.effort && opts.effort.trim()) {
    body['effort'] = opts.effort.trim();
  }
  if (opts.sources && opts.sources.length >= 2) {
    const encodedSources: Record<string, Object>[] = [];
    for (let i = 0; i < opts.sources.length; i += 1) {
      const target = opts.sources[i];
      const entry: Record<string, Object> = { provider: target.provider.trim() };
      if (target.model && target.model.trim()) entry['model'] = target.model.trim();
      if (target.effort && target.effort.trim()) entry['effort'] = target.effort.trim();
      encodedSources.push(entry);
    }
    body['sources'] = encodedSources;
  }
  // Only include `include_background: true` when the selected manager explicitly supports `background_opt_in` (#33740).
  if (opts.backgroundOptIn === true && opts.includeBackground === true) {
    body['include_background'] = true;
  }
  if (opts.includeOverrides === true) {
    body['include_overrides'] = true;
  }
  if (opts.includeTiers === true) {
    body['include_tiers'] = true;
  }
  if (opts.tiersOnly === true) {
    body['tiers_only'] = true;
  }
  if (opts.tiersMode === 'keep_balanced' || opts.tiersMode === 'all') {
    body['tiers_mode'] = opts.tiersMode;
  }
  if (opts.followDefaults === true) {
    body['follow_defaults'] = true;
  }
  if (opts.clearRoutineOverrides === true) {
    body['clear_routine_overrides'] = true;
  }
  return body;
}

/**
 * Legacy hubs that omit `background_opt_in` switch `kb` background purposes during Switch all models;
 * require explicit confirmation before dispatching unless `tiers_only` (#33872).
 */
export function requiresLegacyBackgroundSwitchConfirm(
  sources: ModelSwitchSourcesSnapshot,
  tiersOnly: boolean = false
): boolean {
  return !sources.backgroundOptIn && !tiersOnly;
}

export function partitionModelSwitchSkips(skipped: readonly ModelSwitchSkippedEntry[]): PartitionedModelSwitchSkips {
  const keptByDefault: ModelSwitchSkippedEntry[] = [];
  const otherSkips: ModelSwitchSkippedEntry[] = [];
  for (let i = 0; i < skipped.length; i += 1) {
    const entry = skipped[i];
    if (entry.code === 'background_kept') {
      keptByDefault.push(entry);
    } else {
      otherSkips.push(entry);
    }
  }
  return { keptByDefault: keptByDefault, otherSkips: otherSkips };
}

export function parseModelSwitchAllResult(raw: Object | undefined | null): ModelSwitchAllSummary {
  const rec = asRecord(raw);
  const skipped: ModelSwitchSkippedEntry[] = [];
  if (rec && Array.isArray(rec['skipped'])) {
    const rawSkipped = rec['skipped'] as Object[];
    for (let i = 0; i < rawSkipped.length; i += 1) {
      const item = asRecord(rawSkipped[i]);
      if (!item) continue;
      const id = readText(item, 'id');
      if (!id) continue;
      skipped.push({
        kind: decodeTargetKind(readText(item, 'kind')),
        id: id,
        name: readText(item, 'name') || id,
        code: decodeModelSwitchSkipCode(readText(item, 'code')),
        reason: readText(item, 'reason')
      });
    }
  }
  const changes: ModelSwitchChange[] = [];
  if (rec && Array.isArray(rec['changes'])) {
    const rawChanges = rec['changes'] as Object[];
    for (let i = 0; i < rawChanges.length; i += 1) {
      const item = asRecord(rawChanges[i]);
      if (!item) continue;
      const id = readText(item, 'id');
      if (!id) continue;
      const afterCandidates: ModelSwitchBinding[] = [];
      if (Array.isArray(item['after_candidates'])) {
        const rawCands = item['after_candidates'] as Object[];
        for (let j = 0; j < rawCands.length; j += 1) {
          afterCandidates.push(parseBinding(rawCands[j]));
        }
      }
      changes.push({
        kind: decodeTargetKind(readText(item, 'kind')),
        id: id,
        name: readText(item, 'name') || id,
        before: parseBinding(item['before']),
        after: parseBinding(item['after']),
        afterCandidates: afterCandidates,
        balanced: item['balanced'] === true
      });
    }
  }
  const conversations: ModelConversationPick[] = [];
  if (rec && Array.isArray(rec['conversations'])) {
    const rawConvs = rec['conversations'] as Object[];
    for (let i = 0; i < rawConvs.length; i += 1) {
      const pick = parseConversationPick(rawConvs[i]);
      if (pick) conversations.push(pick);
    }
  }
  const changesCount = rec && Array.isArray(rec['changes']) ? (rec['changes'] as Object[]).length : 0;
  return {
    dryRun: rec?.['dry_run'] === true,
    applied: rec?.['applied'] === true,
    revision: readText(rec, 'revision'),
    changesCount: changesCount,
    skipped: skipped,
    undoReceipt: readText(rec, 'undo_receipt'),
    changes: changes,
    conversations: conversations,
    willCreateProfile: rec?.['will_create_profile'] === true,
    createdProfile: rec?.['created_profile'] === true,
    activeProfileName: readText(rec, 'active_profile_name') || undefined
  };
}

export function parseModelDirectionPins(raw: Object | undefined | null): ModelDirectionPins {
  const rec = asRecord(raw);
  const pins: ModelDirectionPin[] = [];
  if (rec && Array.isArray(rec['pins'])) {
    const rawPins = rec['pins'] as Object[];
    for (let i = 0; i < rawPins.length; i += 1) {
      const item = asRecord(rawPins[i]);
      if (!item) continue;
      const directionId = readText(item, 'direction_id');
      const provider = readText(item, 'provider');
      if (!directionId || !provider) continue;
      pins.push({
        directionId: directionId,
        provider: provider,
        model: readText(item, 'model'),
        effort: readText(item, 'effort'),
        updatedAt: readText(item, 'updated_at')
      });
    }
  }
  const hasLeadsField = Boolean(rec && Array.isArray(rec['leads']));
  const leads: ModelDirectionLead[] = [];
  if (hasLeadsField && rec) {
    const rawLeads = rec['leads'] as Object[];
    for (let i = 0; i < rawLeads.length; i += 1) {
      const item = asRecord(rawLeads[i]);
      if (!item) continue;
      const directionId = readText(item, 'direction_id');
      if (!directionId) continue;
      leads.push({
        directionId: directionId,
        title: readText(item, 'title') || directionId.slice(0, 8),
        pinned: item['pinned'] === true
      });
    }
  }
  return { pins: pins, leads: leads, hasLeadsField: hasLeadsField };
}

export function parseModelConversationPicks(raw: Object | undefined | null): ModelConversationPicks {
  const rec = asRecord(raw);
  const conversations: ModelConversationPick[] = [];
  if (rec && Array.isArray(rec['conversations'])) {
    const rawConvs = rec['conversations'] as Object[];
    for (let i = 0; i < rawConvs.length; i += 1) {
      const pick = parseConversationPick(rawConvs[i]);
      if (pick) conversations.push(pick);
    }
  }
  const routines: ModelRoutinePick[] = [];
  if (rec && Array.isArray(rec['routines'])) {
    const rawRoutines = rec['routines'] as Object[];
    for (let i = 0; i < rawRoutines.length; i += 1) {
      const item = asRecord(rawRoutines[i]);
      if (!item) continue;
      const taskId = readText(item, 'task_id');
      if (!taskId) continue;
      routines.push({
        taskId: taskId,
        title: readText(item, 'title'),
        current: parseBinding(item['current'])
      });
    }
  }
  return { conversations: conversations, routines: routines };
}

/** Body for `PUT /api/v1/model-config/direction-pins/{direction}` (`additionalProperties: false`). */
export function buildModelDirectionPinRequest(
  provider: string,
  model: string = '',
  effort: string = ''
): Record<string, Object> {
  const body: Record<string, Object> = { provider: provider.trim() };
  if (model.trim()) body['model'] = model.trim();
  if (effort.trim()) body['effort'] = effort.trim();
  return body;
}

/** Body for `POST /api/v1/model-config/overrides/restore` (`model-inheritance.schema.json`). */
export function buildModelOverrideRestoreRequest(undoReceipt: string): Record<string, Object> | null {
  const clean = (undoReceipt || '').trim();
  if (!clean) return null;
  return { undo_receipt: clean };
}

/** Balanced pool requires 2–3 distinct known sources with at least 2 launcher or managed sources. */
export function isBalancedSelectionValid(
  sources: readonly ModelSwitchSource[],
  picks: readonly ModelSwitchSourceTarget[]
): boolean {
  if (picks.length < 2 || picks.length > 3) return false;
  const byProvider: Map<string, ModelSwitchSource> = new Map<string, ModelSwitchSource>();
  for (let i = 0; i < sources.length; i += 1) {
    byProvider.set(sources[i].provider, sources[i]);
  }
  const seen: Map<string, boolean> = new Map<string, boolean>();
  let pacedEligible = 0;
  for (let i = 0; i < picks.length; i += 1) {
    const provider = picks[i].provider.trim();
    if (!provider || seen.has(provider)) return false;
    const source = byProvider.get(provider);
    if (!source) return false;
    seen.set(provider, true);
    if (source.group === 'launcher' || source.group === 'managed') {
      pacedEligible += 1;
    }
  }
  return pacedEligible >= 2;
}

/** Counts active pinned direction leads and pinned ordinary conversations (excluding pinned leads). */
export function countPinnedTargets(
  pins: ModelDirectionPins | null,
  picks: ModelConversationPicks | null
): PinnedTargetCounts {
  const activeLeads: Map<string, boolean> | null = pins && pins.hasLeadsField ? new Map<string, boolean>() : null;
  if (activeLeads !== null && pins) {
    for (let i = 0; i < pins.leads.length; i += 1) {
      activeLeads.set(pins.leads[i].directionId, true);
    }
  }
  const pinnedLeadIds: Map<string, boolean> = new Map<string, boolean>();
  if (pins) {
    for (let i = 0; i < pins.pins.length; i += 1) {
      const id = pins.pins[i].directionId;
      if (activeLeads === null || activeLeads.has(id)) {
        pinnedLeadIds.set(id, true);
      }
    }
  }
  let convCount = 0;
  const countedConvs: Map<string, boolean> = new Map<string, boolean>();
  if (picks) {
    for (let i = 0; i < picks.conversations.length; i += 1) {
      const pick = picks.conversations[i];
      const convKey = encodeURIComponent(pick.machineId) + ':' + encodeURIComponent(pick.sessionId);
      if (pick.pinned && !pinnedLeadIds.has(pick.sessionId) && !countedConvs.has(convKey)) {
        countedConvs.set(convKey, true);
        convCount += 1;
      }
    }
  }
  return { directions: pinnedLeadIds.size, conversations: convCount };
}

export function partitionModelSwitchSkipsDetailed(
  skipped: readonly ModelSwitchSkippedEntry[]
): DetailedPartitionedModelSwitchSkips {
  const backgroundKept: ModelSwitchSkippedEntry[] = [];
  const pinnedSkips: ModelSwitchSkippedEntry[] = [];
  const otherSkips: ModelSwitchSkippedEntry[] = [];
  for (let i = 0; i < skipped.length; i += 1) {
    const entry = skipped[i];
    if (entry.code === 'background_kept') {
      backgroundKept.push(entry);
    } else if (entry.code === 'pinned_direction' || entry.code === 'pinned_conversation') {
      pinnedSkips.push(entry);
    } else {
      otherSkips.push(entry);
    }
  }
  return { backgroundKept: backgroundKept, pinnedSkips: pinnedSkips, otherSkips: otherSkips };
}

export function canApplyModelSwitchResult(
  preview: ModelSwitchAllSummary | null,
  canPreview: boolean,
  needsLegacyConfirm: boolean,
  legacyConfirmed: boolean,
  busy: string
): boolean {
  if (busy !== '' || !canPreview || preview === null) return false;
  if (needsLegacyConfirm && !legacyConfirmed) return false;
  const convCount = preview.conversations ? preview.conversations.length : 0;
  return preview.changesCount > 0 || convCount > 0 || preview.willCreateProfile === true;
}

export function parseModelSwitchUndoReceipt(raw: Object | undefined | null): string {
  const rec = asRecord(raw);
  return readText(rec, 'undo_receipt');
}

export function isSwitchAllUndoAvailable(receipt: string, applied: boolean): boolean {
  return applied && receipt.trim().length > 0;
}
