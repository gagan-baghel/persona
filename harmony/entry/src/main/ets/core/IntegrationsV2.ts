/**
 * Pure TypeScript core logic for the unified Capabilities Catalog (`/api/v1/assistant/capabilities`),
 * legacy Integrations projection (`/api/v1/assistant/integrations`), built-in module lifecycle controls,
 * and `expected_revision` optimistic concurrency conflict recovery for extension configs,
 * channels, and extension trust.
 *
 * Uses Harmony-local type names (`Harmony*`) so zero type names collide with
 * `schema/wire/integrations-projection.schema.json` or `schema/wire/capabilities-catalog.schema.json`.
 * Zero ArkUI imports so Node host tests and ArkTS can import directly.
 */

export const INTEGRATIONS_MANAGER_HEADER: string = 'X-Persona-Manager';
export const CAPABILITY_CATALOG_V1: string = 'capabilities_catalog_v1';

export type HarmonyIntegrationKind =
  | 'service'
  | 'extension'
  | 'channel'
  | 'connector'
  | 'push_source'
  | 'subscription';

export type HarmonyIntegrationOrigin =
  | 'builtin_service'
  | 'builtin_extension'
  | 'installed_extension'
  | 'configured_extension'
  | 'standalone_channel'
  | 'standalone_connector'
  | 'standalone_push_source'
  | 'standalone_subscription';

export type HarmonyIntegrationCapability = 'channels' | 'data' | 'tools';
export type HarmonyIntegrationFilterKey = 'all' | 'channels' | 'data' | 'tools';

export type HarmonyIntegrationState =
  | 'available'
  | 'module_off'
  | 'needs_setup'
  | 'disabled'
  | 'read_only'
  | 'unavailable';

export type HarmonyIntegrationReason =
  | 'read_failed'
  | 'not_connected'
  | 'runtime_error'
  | 'managed_elsewhere'
  | 'rate_limited'
  | 'incompatible';

export type HarmonyIntegrationSourceName =
  | 'extensions'
  | 'channels'
  | 'connectors'
  | 'subscriptions'
  | 'service';

export type HarmonyIntegrationRelationshipIssue =
  | 'ambiguous_owner'
  | 'owner_missing'
  | 'owner_unavailable'
  | 'owner_conflict';

export type HarmonyIntegrationAlertState =
  | 'failing'
  | 'needs_recipe'
  | 'rate_limited'
  | 'not_connected';

export type HarmonyIntegrationSectionKind =
  | 'connection'
  | 'conversation_and_push'
  | 'inbox_and_sync'
  | 'external_sources'
  | 'extension_configuration'
  | 'information_access'
  | 'lifecycle';

export type HarmonyIntegrationConfigGroup =
  | 'connection'
  | 'channel'
  | 'inbox'
  | 'advanced'
  | 'general';

export type HarmonyIntegrationSectionEdit = 'settings' | 'read_only';

export interface HarmonyIntegrationRef {
  readonly manager: string;
  readonly kind: HarmonyIntegrationKind;
  readonly id: string;
}

export interface HarmonyIntegrationAvailability {
  readonly state: HarmonyIntegrationState;
  readonly reason: string;
}

export interface HarmonyIntegrationCapAvailability {
  readonly capability: HarmonyIntegrationCapability;
  readonly availability: HarmonyIntegrationAvailability;
}

export interface HarmonyIntegrationSourceStatus {
  readonly source: HarmonyIntegrationSourceName;
  readonly ref?: HarmonyIntegrationRef;
  readonly module_feature: string;
  readonly availability: HarmonyIntegrationAvailability;
}

export interface HarmonyIntegrationSubAlert {
  readonly count: number;
  readonly state: HarmonyIntegrationAlertState;
  readonly label: string;
  readonly message: string;
}

export interface HarmonyIntegrationItem {
  readonly ref: HarmonyIntegrationRef;
  readonly name: string;
  readonly origin: HarmonyIntegrationOrigin;
  readonly capabilities: HarmonyIntegrationCapability[];
  readonly availability: HarmonyIntegrationAvailability;
  readonly capability_availability: HarmonyIntegrationCapAvailability[];
  readonly relationship_issue: string;
  readonly subscription_alert?: HarmonyIntegrationSubAlert;
  readonly extension_id?: string;
}

export interface LegacyHubConnector {
  readonly id: string;
  readonly name: string;
  readonly description: string;
  readonly connected: boolean;
  readonly configured: boolean;
  readonly extensionId: string;
  readonly manager: string;
  readonly hasInbox: boolean;
}

export interface HarmonyIntegrationCounts {
  readonly all: number;
  readonly channels: number;
  readonly data: number;
  readonly tools: number;
}

export interface HarmonyIntegrationCatalog {
  readonly items: HarmonyIntegrationItem[];
  readonly counts: HarmonyIntegrationCounts;
  readonly availability: HarmonyIntegrationSourceStatus[];
}

export interface HarmonyIntegrationSection {
  readonly kind: HarmonyIntegrationSectionKind;
  readonly ref: HarmonyIntegrationRef;
  readonly availability: HarmonyIntegrationAvailability;
  readonly edit: HarmonyIntegrationSectionEdit;
  readonly configuration_groups: HarmonyIntegrationConfigGroup[];
  readonly credentials_read_only: boolean;
}

export interface HarmonyIntegrationDetail {
  readonly item: HarmonyIntegrationItem;
  readonly sections: HarmonyIntegrationSection[];
  readonly availability: HarmonyIntegrationSourceStatus[];
}

export type HarmonyConflictResourceKind = 'extension_config' | 'channel' | 'extension_trust';

export interface HarmonySettingsConflict {
  readonly resourceKind: HarmonyConflictResourceKind;
  readonly resourceId: string;
  readonly code: string;
  readonly message: string;
  readonly currentRevision: string;
  readonly currentConfig?: Record<string, Object>;
  readonly currentTrust: string;
  readonly currentCategories: string[];
}

export interface HarmonyLegacyTargetRoute {
  readonly page: 'extension_detail' | 'channel_detail' | 'connector_detail' | 'phone_inbox_sources' | '';
  readonly id: string;
}

export const HARMONY_INTEGRATION_FILTERS: readonly HarmonyIntegrationFilterKey[] = [
  'all',
  'channels',
  'data',
  'tools'
];

const VALID_KINDS: readonly string[] = [
  'service', 'extension', 'channel', 'connector', 'push_source', 'subscription'
];
const VALID_ORIGINS: readonly string[] = [
  'builtin_service', 'builtin_extension', 'installed_extension', 'configured_extension',
  'standalone_channel', 'standalone_connector', 'standalone_push_source', 'standalone_subscription'
];
const VALID_CAPS: readonly string[] = ['channels', 'data', 'tools'];
const VALID_STATES: readonly string[] = [
  'available', 'module_off', 'needs_setup', 'disabled', 'read_only', 'unavailable'
];
const VALID_REASONS: readonly string[] = [
  'read_failed', 'not_connected', 'runtime_error', 'managed_elsewhere', 'rate_limited', 'incompatible'
];
const VALID_SOURCES: readonly string[] = [
  'extensions', 'channels', 'connectors', 'subscriptions', 'service'
];
const VALID_REL_ISSUES: readonly string[] = [
  'ambiguous_owner', 'owner_missing', 'owner_unavailable', 'owner_conflict'
];
const VALID_ALERT_STATES: readonly string[] = [
  'failing', 'needs_recipe', 'rate_limited', 'not_connected'
];
const VALID_SECTION_KINDS: readonly string[] = [
  'connection', 'conversation_and_push', 'inbox_and_sync', 'external_sources',
  'extension_configuration', 'information_access', 'lifecycle'
];
const VALID_CONFIG_GROUPS: readonly string[] = [
  'connection', 'channel', 'inbox', 'advanced', 'general'
];
const VALID_SECTION_EDITS: readonly string[] = ['settings', 'read_only'];

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = rec[key];
  return typeof value === 'string' ? value : fallback;
}

function num(rec: Record<string, Object>, key: string, fallback: number = 0): number {
  const value = rec[key];
  return typeof value === 'number' && Number.isFinite(value) ? Math.max(0, Math.floor(value)) : fallback;
}

function bool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const value = rec[key];
  return typeof value === 'boolean' ? value : fallback;
}

export function integrationsCatalogPath(): string {
  return '/api/v1/assistant/integrations';
}

export function integrationsDetailPath(kind: HarmonyIntegrationKind, id: string): string {
  return '/api/v1/assistant/integrations/' + encodeURIComponent(kind) + '/' + encodeURIComponent((id || '').trim());
}

function parseRef(raw: Object | undefined, expectedManager: string): HarmonyIntegrationRef | null {
  const rec = asRecord(raw);
  const manager = str(rec, 'manager').trim();
  const kind = str(rec, 'kind').trim();
  const id = str(rec, 'id').trim();
  if (!manager || !id || !VALID_KINDS.includes(kind)) return null;
  if (expectedManager && manager !== expectedManager) return null;
  return {
    manager,
    kind: kind as HarmonyIntegrationKind,
    id
  };
}

function parseAvailability(raw: Object | undefined): HarmonyIntegrationAvailability | null {
  const rec = asRecord(raw);
  const state = str(rec, 'state').trim();
  if (!VALID_STATES.includes(state)) return null;
  const rawReason = str(rec, 'reason').trim();
  const reason = VALID_REASONS.includes(rawReason) ? rawReason : rawReason;
  return {
    state: state as HarmonyIntegrationState,
    reason
  };
}

function parseSubAlert(raw: Object | undefined): HarmonyIntegrationSubAlert | undefined {
  const rec = asRecord(raw);
  const count = num(rec, 'count', 0);
  const state = str(rec, 'state').trim();
  if (count <= 0 || !VALID_ALERT_STATES.includes(state)) return undefined;
  return {
    count,
    state: state as HarmonyIntegrationAlertState,
    label: str(rec, 'label'),
    message: str(rec, 'message')
  };
}

function parseItem(raw: Object | undefined, expectedManager: string): HarmonyIntegrationItem | null {
  const rec = asRecord(raw);
  const ref = parseRef(rec['ref'], expectedManager);
  if (!ref) return null;
  const origin = str(rec, 'origin').trim();
  if (!VALID_ORIGINS.includes(origin)) return null;
  const name = str(rec, 'name');
  if (typeof rec['name'] !== 'string') return null;
  const availability = parseAvailability(rec['availability']);
  if (!availability) return null;
  if (!Array.isArray(rec['capabilities'])) return null;
  const capabilities: HarmonyIntegrationCapability[] = [];
  for (const cap of rec['capabilities'] as Object[]) {
    if (typeof cap === 'string' && VALID_CAPS.includes(cap) && !capabilities.includes(cap as HarmonyIntegrationCapability)) {
      capabilities.push(cap as HarmonyIntegrationCapability);
    }
  }
  const capAvailability: HarmonyIntegrationCapAvailability[] = [];
  if (Array.isArray(rec['capability_availability'])) {
    for (const entry of rec['capability_availability'] as Object[]) {
      const eRec = asRecord(entry);
      const cap = str(eRec, 'capability').trim();
      const av = parseAvailability(eRec['availability']);
      if (VALID_CAPS.includes(cap) && av) {
        capAvailability.push({
          capability: cap as HarmonyIntegrationCapability,
          availability: av
        });
      }
    }
  }
  const rawRel = str(rec, 'relationship_issue').trim();
  const relIssue = VALID_REL_ISSUES.includes(rawRel) ? rawRel : '';
  const extId = str(rec, 'extension_id').trim();
  return {
    ref,
    name,
    origin: origin as HarmonyIntegrationOrigin,
    capabilities,
    availability,
    capability_availability: capAvailability,
    relationship_issue: relIssue,
    subscription_alert: parseSubAlert(rec['subscription_alert']),
    extension_id: extId || undefined
  };
}

function parseSourceAvailabilityList(
  raw: Object | undefined,
  expectedManager: string
): HarmonyIntegrationSourceStatus[] | null {
  if (!Array.isArray(raw)) return null;
  const out: HarmonyIntegrationSourceStatus[] = [];
  for (const entry of raw as Object[]) {
    const rec = asRecord(entry);
    const source = str(rec, 'source').trim();
    const av = parseAvailability(rec['availability']);
    if (!VALID_SOURCES.includes(source) || !av) continue;
    let ref: HarmonyIntegrationRef | undefined = undefined;
    if (rec['ref'] !== undefined && rec['ref'] !== null) {
      const parsedRef = parseRef(rec['ref'], expectedManager);
      if (!parsedRef) return null;
      ref = parsedRef;
    }
    out.push({
      source: source as HarmonyIntegrationSourceName,
      ref,
      module_feature: str(rec, 'module_feature'),
      availability: av
    });
  }
  return out;
}

export function parseHarmonyIntegrationCatalog(
  raw: Record<string, Object>,
  expectedManager: string = ''
): HarmonyIntegrationCatalog | null {
  const cleanManager = (expectedManager || '').trim();
  if (!Array.isArray(raw['items'])) return null;
  const countsRec = asRecord(raw['counts']);
  if (typeof countsRec['all'] !== 'number') return null;
  const availability = parseSourceAvailabilityList(raw['availability'], cleanManager);
  if (availability === null) return null;

  const items: HarmonyIntegrationItem[] = [];
  for (const entry of raw['items'] as Object[]) {
    const rec = asRecord(entry);
    const refRec = asRecord(rec['ref']);
    const refManager = str(refRec, 'manager').trim();
    if (cleanManager && refManager && refManager !== cleanManager) {
      return null;
    }
    const parsed = parseItem(entry, cleanManager);
    if (parsed) items.push(parsed);
  }

  return {
    items,
    counts: {
      all: num(countsRec, 'all', items.length),
      channels: num(countsRec, 'channels', 0),
      data: num(countsRec, 'data', 0),
      tools: num(countsRec, 'tools', 0)
    },
    availability
  };
}

export function parseHarmonyIntegrationDetail(
  raw: Record<string, Object>,
  expectedManager: string = '',
  requestedKind: string = '',
  requestedId: string = ''
): HarmonyIntegrationDetail | null {
  const cleanManager = (expectedManager || '').trim();
  if (!Array.isArray(raw['sections'])) return null;
  const item = parseItem(raw['item'], cleanManager);
  if (!item) return null;
  const availability = parseSourceAvailabilityList(raw['availability'], cleanManager);
  if (availability === null) return null;

  const sections: HarmonyIntegrationSection[] = [];
  for (const entry of raw['sections'] as Object[]) {
    const rec = asRecord(entry);
    const kind = str(rec, 'kind').trim();
    const edit = str(rec, 'edit').trim();
    const ref = parseRef(rec['ref'], cleanManager);
    const av = parseAvailability(rec['availability']);
    if (!ref || !av || !VALID_SECTION_KINDS.includes(kind) || !VALID_SECTION_EDITS.includes(edit)) continue;
    const groups: HarmonyIntegrationConfigGroup[] = [];
    if (Array.isArray(rec['configuration_groups'])) {
      for (const g of rec['configuration_groups'] as Object[]) {
        if (typeof g === 'string' && VALID_CONFIG_GROUPS.includes(g) && !groups.includes(g as HarmonyIntegrationConfigGroup)) {
          groups.push(g as HarmonyIntegrationConfigGroup);
        }
      }
    }
    sections.push({
      kind: kind as HarmonyIntegrationSectionKind,
      ref,
      availability: av,
      edit: edit as HarmonyIntegrationSectionEdit,
      configuration_groups: groups,
      credentials_read_only: bool(rec, 'credentials_read_only', false)
    });
  }

  if (requestedKind && requestedId) {
    const matchesItem = item.ref.kind === requestedKind && item.ref.id === requestedId;
    const matchesSection = sections.some((s: HarmonyIntegrationSection) => s.ref.kind === requestedKind && s.ref.id === requestedId);
    if (!matchesItem && !matchesSection) return null;
  }

  return { item, sections, availability };
}

export function filterHarmonyIntegrationItems(
  items: readonly HarmonyIntegrationItem[],
  filter: HarmonyIntegrationFilterKey,
  query: string = ''
): HarmonyIntegrationItem[] {
  const q = (query || '').trim().toLowerCase();
  const out: HarmonyIntegrationItem[] = [];
  for (const item of items) {
    if (filter !== 'all' && !item.capabilities.includes(filter)) continue;
    if (q) {
      const hay = (item.name + ' ' + item.ref.id + ' ' + item.ref.kind + ' ' + item.origin + ' ' + item.capabilities.join(' ')).toLowerCase();
      if (!hay.includes(q)) continue;
    }
    out.push(item);
  }
  return out;
}

export function degradedHarmonyIntegrationSources(
  availability: readonly HarmonyIntegrationSourceStatus[]
): HarmonyIntegrationSourceStatus[] {
  return availability.filter((s: HarmonyIntegrationSourceStatus) => s.availability.state !== 'available');
}

export function countForIntegrationFilter(
  counts: HarmonyIntegrationCounts,
  filter: HarmonyIntegrationFilterKey
): number {
  switch (filter) {
    case 'channels': return counts.channels;
    case 'data': return counts.data;
    case 'tools': return counts.tools;
    default: return counts.all;
  }
}

export function countDeduplicatedIntegrations(
  items: readonly HarmonyIntegrationItem[],
  filter: HarmonyIntegrationFilterKey
): number {
  if (filter === 'all') return items.length;
  return items.filter((item: HarmonyIntegrationItem) => item.capabilities.includes(filter)).length;
}

export function integrationLegacyTargetForRef(ref: HarmonyIntegrationRef): HarmonyLegacyTargetRoute {
  if (ref.kind === 'extension') return { page: 'extension_detail', id: ref.id };
  if (ref.kind === 'channel') return { page: 'channel_detail', id: ref.id };
  if (ref.kind === 'connector') return { page: 'connector_detail', id: ref.id };
  if (ref.kind === 'subscription' || ref.kind === 'push_source') return { page: 'phone_inbox_sources', id: ref.id };
  return { page: '', id: ref.id };
}

export function integrationStateLabelKey(state: HarmonyIntegrationState): string {
  switch (state) {
    case 'available': return 'integrations_v2_state_available';
    case 'module_off': return 'integrations_v2_state_module_off';
    case 'needs_setup': return 'integrations_v2_state_needs_setup';
    case 'disabled': return 'integrations_v2_state_disabled';
    case 'read_only': return 'integrations_v2_state_read_only';
    default: return 'integrations_v2_state_unavailable';
  }
}

export function integrationSectionLabelKey(kind: HarmonyIntegrationSectionKind): string {
  switch (kind) {
    case 'connection': return 'integrations_v2_section_connection';
    case 'conversation_and_push': return 'integrations_v2_section_conversation_and_push';
    case 'inbox_and_sync': return 'integrations_v2_section_inbox_and_sync';
    case 'external_sources': return 'integrations_v2_section_external_sources';
    case 'extension_configuration': return 'integrations_v2_section_extension_configuration';
    case 'information_access': return 'integrations_v2_section_information_access';
    case 'lifecycle': return 'integrations_v2_section_lifecycle';
  }
}

export function isSettingsMovedConflict(status: number, code: string): boolean {
  if (status !== 409) return false;
  const clean = (code || '').trim();
  return clean === 'settings_moved' || clean === 'extension_trust_moved' || clean === 'configuration_conflict';
}

export function parseSettingsMovedConflict(
  resourceKind: HarmonyConflictResourceKind,
  resourceId: string,
  status: number,
  code: string,
  rawBody: string,
  fallbackMessage: string = ''
): HarmonySettingsConflict | null {
  if (!isSettingsMovedConflict(status, code)) return null;
  let parsed: Record<string, Object> = {};
  if (rawBody && rawBody.trim()) {
    try {
      const obj = JSON.parse(rawBody) as Object;
      if (obj && typeof obj === 'object' && !Array.isArray(obj)) {
        parsed = obj as Record<string, Object>;
      }
    } catch (_) {
      parsed = {};
    }
  }
  const current = asRecord(parsed['current']);
  const currentRevision = str(current, 'revision').trim();
  const rawConfig = current['config'];
  const currentConfig: Record<string, Object> | undefined =
    rawConfig && typeof rawConfig === 'object' && !Array.isArray(rawConfig)
      ? (rawConfig as Record<string, Object>)
      : undefined;
  const currentTrust = str(current, 'trust').trim();
  const currentCategories: string[] = [];
  if (Array.isArray(current['categories'])) {
    for (const item of current['categories'] as Object[]) {
      if (typeof item === 'string' && item.trim()) currentCategories.push(item.trim());
    }
  }
  const message = str(parsed, 'error') || str(parsed, 'message') || fallbackMessage;
  return {
    resourceKind,
    resourceId,
    code: (code || '').trim() || 'settings_moved',
    message,
    currentRevision,
    currentConfig,
    currentTrust,
    currentCategories
  };
}

export function buildExtensionConfigPutBody(
  config: Record<string, Object>,
  expectedRevision?: string
): Record<string, Object> {
  const body: Record<string, Object> = {};
  body['config'] = config;
  const rev = (expectedRevision || '').trim();
  if (rev) body['expected_revision'] = rev;
  return body;
}

export function buildChannelPutBody(
  fields: Record<string, Object>,
  expectedRevision?: string
): Record<string, Object> {
  const body: Record<string, Object> = {};
  const keys = Object.keys(fields);
  for (const key of keys) {
    body[key] = fields[key];
  }
  const rev = (expectedRevision || '').trim();
  if (rev) body['expected_revision'] = rev;
  return body;
}

export function buildExtensionTrustPutBodyWithRevision(
  trust: string,
  categories: readonly string[],
  expectedRevision?: string
): Record<string, Object> {
  const body: Record<string, Object> = {};
  body['trust'] = trust;
  body['categories'] = categories.slice();
  const rev = (expectedRevision || '').trim();
  if (rev) body['expected_revision'] = rev;
  return body;
}

/**
 * Resolves the hosting extension ID for a `/api/v1/connectors` item, falling back to
 * the connector's own `id` for older hubs that omit `extension_id` (#24928 / #25492).
 */
export function connectorHostingExtensionId(connector: {
  readonly id: string;
  readonly extensionId?: string;
  readonly extension_id?: string;
}): string {
  const explicit = (connector.extensionId || connector.extension_id || '').trim();
  return explicit || (connector.id || '').trim();
}

export function parseHubConnectorsResponse(
  raw: Record<string, Object> | undefined | null,
  expectedManager: string = ''
): LegacyHubConnector[] {
  if (!raw) return [];
  const list = Array.isArray(raw['connectors']) ? (raw['connectors'] as Object[]) : [];
  const cleanManager = (expectedManager || '').trim();
  const out: LegacyHubConnector[] = [];
  for (const entry of list) {
    const rec = asRecord(entry);
    const id = str(rec, 'id').trim();
    if (!id) continue;
    const manager = str(rec, 'manager').trim();
    if (cleanManager && manager && manager !== cleanManager) continue;
    out.push({
      id,
      name: str(rec, 'name') || id,
      description: str(rec, 'description'),
      connected: bool(rec, 'connected', false),
      configured: bool(rec, 'configured', false),
      extensionId: str(rec, 'extension_id').trim(),
      manager,
      hasInbox: rec['inbox'] !== undefined && rec['inbox'] !== null
    });
  }
  return out;
}

export function deduplicateStandaloneConnectors(
  connectors: readonly LegacyHubConnector[],
  installedExtensionIds: readonly string[]
): LegacyHubConnector[] {
  const installed = new Set<string>(
    installedExtensionIds.map((id: string) => (id || '').trim()).filter((id: string) => !!id)
  );
  return connectors.filter((c: LegacyHubConnector) => !installed.has(connectorHostingExtensionId(c)));
}

export function connectorsHostedByExtension(
  connectors: readonly LegacyHubConnector[],
  extensionId: string,
  declaredIds: readonly string[] = []
): LegacyHubConnector[] {
  const cleanExt = (extensionId || '').trim();
  if (!cleanExt) return [];
  const seen = new Set<string>();
  const out: LegacyHubConnector[] = [];
  for (const id of declaredIds) {
    const cleanId = (id || '').trim();
    if (!cleanId) continue;
    const match = connectors.find((c: LegacyHubConnector) =>
      c.id === cleanId &&
      (!c.extensionId || c.extensionId === cleanExt)
    );
    if (match && !seen.has(match.id)) {
      seen.add(match.id);
      out.push(match);
    }
  }
  for (const c of connectors) {
    if (connectorHostingExtensionId(c) === cleanExt && !seen.has(c.id)) {
      seen.add(c.id);
      out.push(c);
    }
  }
  return out;
}

export function deduplicateCatalogWithHostedConnectors(
  items: readonly HarmonyIntegrationItem[],
  installedExtensionIds: readonly string[]
): HarmonyIntegrationItem[] {
  const installed = new Set<string>(
    installedExtensionIds.map((id: string) => (id || '').trim()).filter((id: string) => !!id)
  );
  for (const item of items) {
    if (item.ref.kind === 'extension' && item.ref.id) installed.add(item.ref.id);
  }
  return items.filter((item: HarmonyIntegrationItem) => {
    if (item.ref.kind !== 'connector') return true;
    const hostId = (item.extension_id || '').trim() || item.ref.id;
    return !installed.has(hostId);
  });
}

// ============================================================================
// Pure Capabilities Catalog v1 (`/api/v1/assistant/capabilities`) & Module Lifecycle
// ============================================================================

export type HarmonyCapabilitySourceFilter = 'all' | 'installed' | 'builtin' | 'attention';

export const HARMONY_CAPABILITY_SOURCE_FILTERS: readonly HarmonyCapabilitySourceFilter[] = [
  'all',
  'installed',
  'builtin',
  'attention'
];

export type HarmonyCategoryIconToken =
  | 'channels'
  | 'archive'
  | 'apps'
  | 'skills'
  | 'recording'
  | 'model'
  | 'appearance'
  | 'machine'
  | 'diagnostics'
  | 'generic';

export interface HarmonyManagerCapabilitiesEntry {
  readonly id: string;
  readonly name?: string;
  readonly online?: boolean;
  readonly capabilities_catalog_v1?: boolean;
  readonly capabilities?: readonly string[];
}

export interface HarmonyCategoryMeta {
  readonly id: string;
  readonly label: string;
  readonly order: number;
  readonly count: number;
  readonly icon: string;
}

export interface HarmonyCapabilityRef {
  readonly manager: string;
  readonly kind: string;
  readonly id: string;
}

export interface HarmonyCapabilityAvailability {
  readonly state: string;
  readonly reason: string;
}

export interface HarmonyCapabilityModuleLifecycle {
  readonly module_id: string;
  readonly enabled: boolean;
  readonly loaded: boolean;
  readonly compiled: boolean;
  readonly restart_required: boolean;
  readonly hot_reload: boolean;
  readonly reason: string;
}

export interface HarmonyCapabilityContribution {
  readonly point: string;
  readonly count: number;
  readonly names: string[];
}

export interface HarmonyCapabilityItem {
  readonly ref: HarmonyCapabilityRef;
  readonly name: string;
  readonly description: string;
  readonly origin: string;
  readonly categories: string[];
  readonly tier: string;
  readonly availability: HarmonyCapabilityAvailability;
  readonly relationship_issue: string;
  readonly module_lifecycle?: HarmonyCapabilityModuleLifecycle;
  readonly contributions: HarmonyCapabilityContribution[];
}

export interface HarmonyCapabilityCatalog {
  readonly categories: HarmonyCategoryMeta[];
  readonly items: HarmonyCapabilityItem[];
  readonly total: number;
}

export interface HarmonyCapabilitySection {
  readonly kind: string;
  readonly ref: HarmonyCapabilityRef;
  readonly availability: HarmonyCapabilityAvailability;
  readonly edit: string;
  readonly credentials_edit: string;
}

export interface HarmonyCapabilityDetail {
  readonly item: HarmonyCapabilityItem;
  readonly sections: HarmonyCapabilitySection[];
}

export interface HarmonyCapabilitySourceCounts {
  readonly all: number;
  readonly installed: number;
  readonly builtin: number;
  readonly attention: number;
}

export interface HarmonyCapabilityPartition {
  readonly primary: HarmonyCapabilityItem[];
  readonly advanced: HarmonyCapabilityItem[];
}

export interface HarmonyAssistantModulesView {
  readonly enabled: string[];
  readonly disabled: string[];
  readonly opt_in: string[];
  readonly loaded: string[];
  readonly restart_required: boolean;
}

export interface HarmonyModuleToggleOutcome {
  readonly enabled: boolean;
  readonly loaded: boolean;
  readonly restartRequired: boolean;
  readonly appliedLive: boolean;
}

export const HARMONY_BUILTIN_MODULE_IDS: readonly string[] = [
  'briefing',
  'cache-monitor',
  'computer-use',
  'engines-extra',
  'execution-pools',
  'github',
  'health',
  'imessage',
  'knowledge-history',
  'lark',
  'mail',
  'office',
  'personal-todos',
  'phone-extra',
  'recording',
  'screen-share',
  'second-opinion',
  'task-workspace',
  'voice',
  'volc',
  'web-publishing',
  'weekly-review'
];

function stringArray(value: Object | undefined): string[] {
  if (!Array.isArray(value)) return [];
  const out: string[] = [];
  for (const entry of value as Object[]) {
    if (typeof entry === 'string') {
      const clean = entry.trim();
      if (clean) out.push(clean);
    }
  }
  return out;
}

/** Reads `capabilities_catalog_v1` from a raw manager roster record (boolean flag or `capabilities` array). */
export function managerCapabilitiesFlag(data: Record<string, Object> | undefined | null): boolean {
  if (!data) return false;
  if (data[CAPABILITY_CATALOG_V1] === true) return true;
  const caps = data['capabilities'];
  if (Array.isArray(caps)) {
    for (const cap of caps as Object[]) {
      if (typeof cap === 'string' && cap.trim() === CAPABILITY_CATALOG_V1) return true;
    }
  }
  return false;
}

/** Extracts a typed manager roster capability entry from a raw manager record. */
export function extractHarmonyManagerCapabilitiesEntry(
  id: string,
  data: Record<string, Object> | undefined | null
): HarmonyManagerCapabilitiesEntry {
  const rec = asRecord(data);
  const cleanId = (id || str(rec, 'id')).trim();
  const onlineVal = rec['online'];
  return {
    id: cleanId,
    name: str(rec, 'name').trim() || undefined,
    online: typeof onlineVal === 'boolean' ? onlineVal : undefined,
    capabilities_catalog_v1: managerCapabilitiesFlag(rec),
    capabilities: stringArray(rec['capabilities'])
  };
}

/**
 * Negotiates `capabilities_catalog_v1` strictly against the exact target Manager in the roster.
 * Never falls back to another Manager's capabilities.
 */
export function supportsHarmonyCapabilitiesCatalog(
  roster: readonly HarmonyManagerCapabilitiesEntry[],
  targetManager: string
): boolean {
  const target = (targetManager || '').trim();
  if (!target || !roster || roster.length === 0) return false;
  for (const entry of roster) {
    if ((entry.id || '').trim() !== target) continue;
    if (entry.online === false) return false;
    if (entry.capabilities_catalog_v1 === true) return true;
    if (entry.capabilities && entry.capabilities.includes(CAPABILITY_CATALOG_V1)) return true;
    return false;
  }
  return false;
}

export function capabilitiesCatalogPath(lang: string = ''): string {
  const cleanLang = (lang || '').trim();
  return cleanLang
    ? '/api/v1/assistant/capabilities?lang=' + encodeURIComponent(cleanLang)
    : '/api/v1/assistant/capabilities';
}

export function capabilitiesDetailPath(kind: string, id: string, lang: string = ''): string {
  const base = '/api/v1/assistant/capabilities/' +
    encodeURIComponent((kind || '').trim()) + '/' +
    encodeURIComponent((id || '').trim());
  const cleanLang = (lang || '').trim();
  return cleanLang ? base + '?lang=' + encodeURIComponent(cleanLang) : base;
}

export function assistantModulesPath(): string {
  return '/api/v1/assistant/modules';
}

export function managerRestartPath(managerId: string): string {
  return '/api/v1/managers/' + encodeURIComponent((managerId || '').trim()) + '/restart';
}

export function buildModuleSwitchPutBody(moduleId: string, enabled: boolean): Record<string, Object> {
  const body: Record<string, Object> = {};
  body['module'] = (moduleId || '').trim();
  body['state'] = enabled ? 'enabled' : 'disabled';
  return body;
}

export function parseHarmonyAssistantModulesView(
  raw: Record<string, Object> | undefined | null
): HarmonyAssistantModulesView | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const hasAny = Array.isArray(raw['enabled']) ||
    Array.isArray(raw['disabled']) ||
    Array.isArray(raw['opt_in']) ||
    Array.isArray(raw['loaded']) ||
    typeof raw['restart_required'] === 'boolean';
  if (!hasAny) return null;
  return {
    enabled: stringArray(raw['enabled']),
    disabled: stringArray(raw['disabled']),
    opt_in: stringArray(raw['opt_in']),
    loaded: stringArray(raw['loaded']),
    restart_required: raw['restart_required'] === true
  };
}

/**
 * Computes effective post-toggle lifecycle feedback from the server receipt and module metadata:
 * - Uncompiled modules (`compiled === false`) never prompt for restart.
 * - `hot_reload === true` modules apply live without restart prompt when `loaded` matches intent.
 * - `hot_reload === false` modules require restart when saved intent differs from running `loaded`.
 */
export function deriveModuleToggleOutcome(
  lifecycle: HarmonyCapabilityModuleLifecycle,
  requestedEnabled: boolean,
  receipt: HarmonyAssistantModulesView | null
): HarmonyModuleToggleOutcome {
  if (!lifecycle.compiled) {
    return {
      enabled: lifecycle.enabled,
      loaded: lifecycle.loaded,
      restartRequired: false,
      appliedLive: false
    };
  }
  const loadedNow = receipt
    ? receipt.loaded.includes(lifecycle.module_id)
    : (lifecycle.hot_reload ? requestedEnabled : lifecycle.loaded);
  const restartRequired = !lifecycle.hot_reload &&
    requestedEnabled !== loadedNow &&
    (receipt ? receipt.restart_required : true);
  const appliedLive = !restartRequired && loadedNow === requestedEnabled;
  return {
    enabled: requestedEnabled,
    loaded: loadedNow,
    restartRequired,
    appliedLive
  };
}

export function managerRestartErrorKey(status: number, code: string): string {
  const clean = (code || '').trim();
  if (clean === 'not_supervised') return 'capabilities_restart_err_not_supervised';
  if (clean === 'restart_unsupported') return 'capabilities_restart_err_restart_unsupported';
  if (clean === 'manager_quiesced') return 'capabilities_restart_err_quiesced';
  if (clean === 'assistant_offline') return 'capabilities_restart_err_offline';
  if (status === 404 && !clean) return 'capabilities_restart_err_restart_unsupported';
  return '';
}

function parseCapabilityRef(
  raw: Object | undefined,
  expectedManager: string
): HarmonyCapabilityRef | null {
  const rec = asRecord(raw);
  const manager = str(rec, 'manager').trim();
  const kind = str(rec, 'kind').trim();
  const id = str(rec, 'id').trim();
  if (!manager || !kind || !id) return null;
  if (expectedManager && manager !== expectedManager) return null;
  return { manager, kind, id };
}

function parseCapabilityAvailability(raw: Object | undefined): HarmonyCapabilityAvailability | null {
  const rec = asRecord(raw);
  const state = str(rec, 'state').trim();
  if (!state) return null;
  return { state, reason: str(rec, 'reason').trim() };
}

function parseCapabilityModuleLifecycle(raw: Object | undefined): HarmonyCapabilityModuleLifecycle | undefined {
  const rec = asRecord(raw);
  const moduleId = str(rec, 'module_id').trim();
  if (
    !moduleId ||
    typeof rec['enabled'] !== 'boolean' ||
    typeof rec['loaded'] !== 'boolean' ||
    typeof rec['compiled'] !== 'boolean' ||
    typeof rec['restart_required'] !== 'boolean' ||
    typeof rec['hot_reload'] !== 'boolean'
  ) {
    return undefined;
  }
  return {
    module_id: moduleId,
    enabled: rec['enabled'] as boolean,
    loaded: rec['loaded'] as boolean,
    compiled: rec['compiled'] as boolean,
    restart_required: rec['restart_required'] as boolean,
    hot_reload: rec['hot_reload'] as boolean,
    reason: str(rec, 'reason').trim()
  };
}

function parseCapabilityContributions(raw: Object | undefined): HarmonyCapabilityContribution[] {
  if (!Array.isArray(raw)) return [];
  const out: HarmonyCapabilityContribution[] = [];
  for (const entry of raw as Object[]) {
    const rec = asRecord(entry);
    const point = str(rec, 'point').trim();
    const rawCount = rec['count'];
    if (!point || typeof rawCount !== 'number' || !Number.isFinite(rawCount as number) || (rawCount as number) < 0) continue;
    const names = stringArray(rec['names']);
    out.push({
      point,
      count: Math.floor(rawCount as number),
      names
    });
  }
  return out;
}

function parseCapabilityCategoryList(raw: Object | undefined): string[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const entry of raw as Object[]) {
    if (typeof entry !== 'string') continue;
    const slug = entry.trim();
    if (!slug || seen.has(slug)) continue;
    seen.add(slug);
    out.push(slug);
  }
  return out;
}

function parseCategoryMetas(raw: Object | undefined): HarmonyCategoryMeta[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: HarmonyCategoryMeta[] = [];
  for (const entry of raw as Object[]) {
    const rec = asRecord(entry);
    const id = str(rec, 'id').trim();
    const label = str(rec, 'label').trim();
    const orderVal = rec['order'];
    const countVal = rec['count'];
    if (!id || !label || seen.has(id)) continue;
    if (typeof orderVal !== 'number' || !Number.isFinite(orderVal as number)) continue;
    if (typeof countVal !== 'number' || !Number.isFinite(countVal as number) || (countVal as number) < 0) continue;
    seen.add(id);
    out.push({
      id,
      label,
      order: orderVal as number,
      count: Math.floor(countVal as number),
      icon: str(rec, 'icon').trim()
    });
  }
  out.sort((a: HarmonyCategoryMeta, b: HarmonyCategoryMeta) => a.order - b.order);
  return out;
}

/**
 * Tolerant decoder for a single `/api/v1/assistant/capabilities` item.
 * Strictly enforces owning Manager isolation while preserving unknown `kind`, `origin`, `tier`,
 * `state`, `reason`, `relationship_issue`, and custom category slugs.
 */
export function parseHarmonyCapabilityItem(
  raw: Object | undefined,
  expectedManager: string = ''
): HarmonyCapabilityItem | null {
  const cleanManager = (expectedManager || '').trim();
  const rec = asRecord(raw);
  const ref = parseCapabilityRef(rec['ref'], cleanManager);
  if (!ref) return null;
  if (typeof rec['name'] !== 'string') return null;
  const availability = parseCapabilityAvailability(rec['availability']);
  if (!availability) return null;
  const origin = str(rec, 'origin').trim() || 'unknown';
  const tier = str(rec, 'tier').trim() || 'featured';
  return {
    ref,
    name: rec['name'] as string,
    description: str(rec, 'description').trim(),
    origin,
    categories: parseCapabilityCategoryList(rec['categories']),
    tier,
    availability,
    relationship_issue: str(rec, 'relationship_issue').trim(),
    module_lifecycle: parseCapabilityModuleLifecycle(rec['module_lifecycle']),
    contributions: parseCapabilityContributions(rec['contributions'])
  };
}

/**
 * Tolerant decoder for `GET /api/v1/assistant/capabilities`.
 * - Enforces exact Manager ownership on every item (rejects foreign-manager items with `null`).
 * - Tolerates unknown `kind`, `origin`, `tier`, custom categories/icons, optional unknown top-level
 *   fields (including source references with unknown `kind`), and all-modules-off catalogs.
 */
export function parseHarmonyCapabilityCatalog(
  raw: Record<string, Object> | undefined | null,
  expectedManager: string = ''
): HarmonyCapabilityCatalog | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  if (!Array.isArray(raw['items'])) return null;
  if (raw['categories'] !== undefined && !Array.isArray(raw['categories'])) return null;
  const cleanManager = (expectedManager || '').trim();

  // If a response carries an optional legacy-style availability array, verify manager ownership
  // without failing on unknown source ref kinds.
  if (Array.isArray(raw['availability'])) {
    for (const entry of raw['availability'] as Object[]) {
      const rec = asRecord(entry);
      if (rec['ref'] !== undefined && rec['ref'] !== null) {
        const refRec = asRecord(rec['ref']);
        const refManager = str(refRec, 'manager').trim();
        if (cleanManager && refManager && refManager !== cleanManager) return null;
      }
    }
  }

  const items: HarmonyCapabilityItem[] = [];
  for (const entry of raw['items'] as Object[]) {
    const parsed = parseHarmonyCapabilityItem(entry, cleanManager);
    if (!parsed) return null;
    items.push(parsed);
  }
  const categories = parseCategoryMetas(raw['categories']);
  const totalVal = raw['total'];
  const total = typeof totalVal === 'number' && Number.isSafeInteger(totalVal as number) && (totalVal as number) >= 0
    ? (totalVal as number)
    : items.length;
  return { categories, items, total };
}

/**
 * Tolerant decoder for `GET /api/v1/assistant/capabilities/{kind}/{id}`.
 * Strictly enforces owning Manager isolation and target resource identity (canonical or section ref),
 * while tolerating unknown `kind`, `origin`, `tier`, `section.kind`, and custom categories.
 */
export function parseHarmonyCapabilityDetail(
  raw: Record<string, Object> | undefined | null,
  expectedManager: string = '',
  requestedKind: string = '',
  requestedId: string = ''
): HarmonyCapabilityDetail | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  if (!Array.isArray(raw['sections'])) return null;
  const cleanManager = (expectedManager || '').trim();
  const item = parseHarmonyCapabilityItem(raw['item'], cleanManager);
  if (!item) return null;

  const sections: HarmonyCapabilitySection[] = [];
  for (const entry of raw['sections'] as Object[]) {
    const rec = asRecord(entry);
    const refRec = asRecord(rec['ref']);
    const refManager = str(refRec, 'manager').trim();
    if (cleanManager && refManager && refManager !== cleanManager) return null;
    const ref = parseCapabilityRef(rec['ref'], cleanManager);
    if (!ref) return null;
    const kind = str(rec, 'kind').trim();
    const edit = str(rec, 'edit').trim();
    const availability = parseCapabilityAvailability(rec['availability']);
    if (!kind || !edit || !availability) continue;
    sections.push({
      kind,
      ref,
      availability,
      edit,
      credentials_edit: str(rec, 'credentials_edit').trim()
    });
  }

  const cleanKind = (requestedKind || '').trim();
  const cleanId = (requestedId || '').trim();
  if (cleanKind && cleanId) {
    const matchesItem = item.ref.kind === cleanKind && item.ref.id === cleanId;
    const matchesSection = sections.some((s: HarmonyCapabilitySection) =>
      s.ref.kind === cleanKind && s.ref.id === cleanId
    );
    if (!matchesItem && !matchesSection) return null;
  }

  return { item, sections };
}

/** Maps server category icon tokens to semantic Harmony icon tokens, degrading unknown values to `'generic'`. */
export function resolveHarmonyCategoryIconToken(icon: string | undefined): HarmonyCategoryIconToken {
  const clean = (icon || '').trim();
  switch (clean) {
    case 'channels': return 'channels';
    case 'archive': return 'archive';
    case 'byApp': return 'apps';
    case 'skills': return 'skills';
    case 'recording': return 'recording';
    case 'model': return 'model';
    case 'lightMode': return 'appearance';
    case 'machine': return 'machine';
    case 'diagnostics': return 'diagnostics';
    default: return 'generic';
  }
}

/** Filters server categories to non-empty (`count > 0`) entries in stable server order. */
export function visibleCapabilityCategories(
  categories: readonly HarmonyCategoryMeta[]
): HarmonyCategoryMeta[] {
  const out: HarmonyCategoryMeta[] = [];
  for (const cat of categories) {
    if (cat.count > 0) out.push(cat);
  }
  out.sort((a: HarmonyCategoryMeta, b: HarmonyCategoryMeta) => a.order - b.order);
  return out;
}

export function isHarmonyInstalledCapability(item: HarmonyCapabilityItem): boolean {
  return item.origin === 'installed_extension' || item.origin === 'configured_extension';
}

export function isHarmonyBuiltinCapability(item: HarmonyCapabilityItem): boolean {
  if (
    item.origin === 'builtin_module' ||
    item.origin === 'builtin_service' ||
    item.origin === 'builtin_extension'
  ) {
    return true;
  }
  if (item.origin === 'standalone_connector' && item.module_lifecycle?.compiled === true) {
    return true;
  }
  if (item.ref.kind === 'channel' && item.ref.id === 'apps') {
    return true;
  }
  return false;
}

export function isHarmonyAttentionCapability(item: HarmonyCapabilityItem): boolean {
  return item.availability.state === 'unavailable' || item.relationship_issue !== '';
}

export function countHarmonyCapabilitySources(
  items: readonly HarmonyCapabilityItem[]
): HarmonyCapabilitySourceCounts {
  let installed = 0;
  let builtin = 0;
  let attention = 0;
  for (const item of items) {
    if (isHarmonyInstalledCapability(item)) installed++;
    if (isHarmonyBuiltinCapability(item)) builtin++;
    if (isHarmonyAttentionCapability(item)) attention++;
  }
  return { all: items.length, installed, builtin, attention };
}

/**
 * Default "All" view with no category filter and no search query folds `tier === 'advanced'`
 * built-in capabilities into a collapsible bottom group. Switching to Built-in, selecting a
 * category, or searching displays them inline.
 */
export function shouldCollapseAdvancedBuiltins(
  source: HarmonyCapabilitySourceFilter,
  categoryId: string,
  query: string
): boolean {
  return source === 'all' && !(categoryId || '').trim() && !(query || '').trim();
}

export function partitionHarmonyCapabilityItems(
  items: readonly HarmonyCapabilityItem[],
  collapseAdvanced: boolean
): HarmonyCapabilityPartition {
  if (!collapseAdvanced) {
    return { primary: items.slice(), advanced: [] };
  }
  const primary: HarmonyCapabilityItem[] = [];
  const advanced: HarmonyCapabilityItem[] = [];
  for (const item of items) {
    if (item.tier === 'advanced' && isHarmonyBuiltinCapability(item)) {
      advanced.push(item);
    } else {
      primary.push(item);
    }
  }
  return { primary, advanced };
}

export function filterHarmonyCapabilityItems(
  items: readonly HarmonyCapabilityItem[],
  source: HarmonyCapabilitySourceFilter,
  categoryId: string = '',
  query: string = '',
  categoryLabels: Record<string, string> = {},
  displayTitleFn?: (item: HarmonyCapabilityItem) => string,
  displayDescFn?: (item: HarmonyCapabilityItem) => string
): HarmonyCapabilityItem[] {
  const cleanCat = (categoryId || '').trim();
  const cleanQuery = (query || '').trim().toLowerCase();
  const tokens = cleanQuery ? cleanQuery.split(/\s+/).filter((t: string) => !!t) : [];
  const out: HarmonyCapabilityItem[] = [];

  for (const item of items) {
    if (source === 'installed' && !isHarmonyInstalledCapability(item)) continue;
    if (source === 'builtin' && !isHarmonyBuiltinCapability(item)) continue;
    if (source === 'attention' && !isHarmonyAttentionCapability(item)) continue;
    if (cleanCat && !item.categories.includes(cleanCat)) continue;
    if (tokens.length > 0) {
      const parts: string[] = [
        displayTitleFn ? displayTitleFn(item) : item.name,
        item.name,
        item.ref.id,
        item.ref.kind,
        item.origin,
        item.module_lifecycle ? item.module_lifecycle.module_id : '',
        displayDescFn ? displayDescFn(item) : item.description,
        item.description
      ];
      for (const slug of item.categories) {
        parts.push(slug);
        const label = categoryLabels[slug];
        if (label) parts.push(label);
      }
      const haystack = parts.join(' ').toLowerCase();
      let matched = true;
      for (const token of tokens) {
        if (!haystack.includes(token)) {
          matched = false;
          break;
        }
      }
      if (!matched) continue;
    }
    out.push(item);
  }
  return out;
}

function builtinModuleCopySlug(moduleId: string): string {
  switch ((moduleId || '').trim()) {
    case 'briefing': return 'briefing';
    case 'cache-monitor': return 'cache_monitor';
    case 'computer-use': return 'computer_use';
    case 'engines-extra': return 'engines_extra';
    case 'execution-pools': return 'execution_pools';
    case 'github': return 'github';
    case 'health': return 'health';
    case 'imessage': return 'imessage';
    case 'knowledge-history': return 'knowledge_history';
    case 'lark': return 'lark';
    case 'mail': return 'mail';
    case 'office': return 'office';
    case 'personal-todos': return 'personal_todos';
    case 'phone-extra': return 'phone_extra';
    case 'recording': return 'recording';
    case 'screen-share': return 'screen_share';
    case 'second-opinion': return 'second_opinion';
    case 'task-workspace': return 'task_workspace';
    case 'voice': return 'voice';
    case 'volc': return 'volc';
    case 'web-publishing': return 'web_publishing';
    case 'weekly-review': return 'weekly_review';
    default: return '';
  }
}

/** Returns the localized resource key for a built-in module's human-readable title, or `''` if unknown. */
export function builtinModuleTitleKey(moduleId: string | undefined): string {
  const slug = builtinModuleCopySlug(moduleId || '');
  return slug ? 'capabilities_module_' + slug + '_title' : '';
}

/** Returns the localized resource key for a built-in module's concise description, or `''` if unknown. */
export function builtinModuleDescKey(moduleId: string | undefined): string {
  const slug = builtinModuleCopySlug(moduleId || '');
  return slug ? 'capabilities_module_' + slug + '_desc' : '';
}

/**
 * Resolves the owning built-in module ID when an item is a built-in capability (built-in module,
 * built-in service, built-in extension, or compiled built-in connector). Official/third-party
 * installed extensions return `''` so their own server title/description and origin stay intact.
 */
export function builtinModuleIdForItem(item: HarmonyCapabilityItem): string {
  if (!isHarmonyBuiltinCapability(item)) return '';
  if (item.module_lifecycle && item.module_lifecycle.module_id) {
    return item.module_lifecycle.module_id;
  }
  if (item.ref.kind === 'builtin_module') return item.ref.id;
  return '';
}

export function capabilityStateLabelKey(state: string): string {
  switch (state) {
    case 'available': return 'integrations_v2_state_available';
    case 'module_off': return 'capabilities_badge_module_off';
    case 'needs_setup': return 'integrations_v2_state_needs_setup';
    case 'disabled': return 'integrations_v2_state_disabled';
    case 'read_only': return 'integrations_v2_state_read_only';
    case 'unavailable': return 'integrations_v2_state_unavailable';
    default: return 'integrations_v2_state_available';
  }
}

export function capabilitySectionLabelKey(kind: string): string {
  switch (kind) {
    case 'connection': return 'capabilities_section_connection';
    case 'routing': return 'capabilities_section_routing';
    case 'configuration': return 'capabilities_section_configuration';
    default: return '';
  }
}

export function capabilityContributionLabelKey(point: string): string {
  switch (point) {
    case 'mcp_tools': return 'capabilities_contrib_mcp_tools';
    case 'tools': return 'capabilities_contrib_tools';
    case 'hub_routes': return 'capabilities_contrib_hub_routes';
    case 'api': return 'capabilities_contrib_api';
    case 'shell_places': return 'capabilities_contrib_shell_places';
    case 'ui': return 'capabilities_contrib_ui';
    case 'background_jobs': return 'capabilities_contrib_background_jobs';
    case 'schedules': return 'capabilities_contrib_schedules';
    case 'skills': return 'capabilities_contrib_skills';
    case 'settings': return 'capabilities_contrib_settings';
    case 'prompt_sections': return 'capabilities_contrib_prompt_sections';
    case 'chat_card_kinds': return 'capabilities_contrib_chat_card_kinds';
    case 'composer_actions': return 'capabilities_contrib_composer_actions';
    case 'chat_accessories': return 'capabilities_contrib_chat_accessories';
    case 'channel':
    case 'channel_kinds': return 'capabilities_contrib_channels';
    case 'connectors': return 'capabilities_contrib_connectors';
    case 'node_programs': return 'capabilities_contrib_node_programs';
    case 'push_categories':
    case 'notification_categories': return 'capabilities_contrib_notifications';
    case 'db_migrations': return 'capabilities_contrib_storage';
    case 'i18n_namespaces': return 'capabilities_contrib_i18n';
    case 'frame_handlers': return 'capabilities_contrib_realtime';
    case 'transcription': return 'capabilities_contrib_transcription';
    case 'tts': return 'capabilities_contrib_tts';
    case 'voice': return 'capabilities_contrib_voice';
    case 'theme':
    case 'themes': return 'capabilities_contrib_themes';
    default: return '';
  }
}

/** Formats an unknown contribution point or section slug into a readable fallback label. */
export function formatCapabilitySlugLabel(raw: string): string {
  const readable = (raw || '').replace(/[_-]+/g, ' ').trim();
  if (!readable) return raw || '';
  return readable.charAt(0).toUpperCase() + readable.slice(1);
}

export function capabilityLegacyTargetForRef(ref: HarmonyCapabilityRef): HarmonyLegacyTargetRoute {
  if (ref.kind === 'extension') return { page: 'extension_detail', id: ref.id };
  if (ref.kind === 'channel') return { page: 'channel_detail', id: ref.id };
  if (ref.kind === 'connector') return { page: 'connector_detail', id: ref.id };
  if (ref.kind === 'subscription' || ref.kind === 'push_source') return { page: 'phone_inbox_sources', id: ref.id };
  return { page: '', id: ref.id };
}

export function isCapabilityContributionInactive(item: HarmonyCapabilityItem): boolean {
  if (item.module_lifecycle) return !item.module_lifecycle.loaded;
  return item.availability.state === 'module_off' || item.availability.state === 'disabled';
}
