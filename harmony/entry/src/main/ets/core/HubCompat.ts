/**
 * Protocol handshake constants, Hub compatibility evaluation, runtime admission helpers,
 * and Hub upgrade two-level decision / confirmation helpers (#21232, #30273).
 * Aligned with `server/internal/hub/client_admission.go`, `requestclient.go`,
 * `selfupdate_routes.go`, `schema/wire/hub-upgrade.schema.json`, and `docs/protocol/protocol.md`.
 * Zero ArkUI dependencies so Node host tests can import directly.
 */

export const CLIENT_PROTOCOL: number = 2;
export const MIN_HUB_PROTOCOL: number = 1;

export type HubCompatState = 'ok' | 'hubTooOld' | 'appTooOld';

export interface HubHelloCompatInfo {
  readonly protocol?: number;
  readonly min_client_protocol?: number;
  readonly min_app_build?: number;
}

export type HubUpgradeRiskLevel = 'none' | 'client_compat_warning' | 'hard_block';

export interface HubUpgradeAffectedClient {
  readonly name: string;
  readonly platform: string;
  readonly version: string;
  readonly build: string;
  readonly online: boolean;
  readonly lastSeen: string;
  readonly previouslyIncompatible: boolean;
  readonly collapsed: boolean;
}

export interface HubUpgradeCheckSummary {
  readonly category: string;
  readonly severity: string;
  readonly code: string;
  readonly nextStep: string;
  readonly affected: string[];
}

export interface HubUpgradeDecisionView {
  readonly risk: HubUpgradeRiskLevel;
  readonly confirmToken: string;
  readonly canUpdate: boolean;
  readonly requiresClientConfirmation: boolean;
  readonly hardBlocked: boolean;
  readonly recoveryBlocked: boolean;
  readonly autoPausedForClientCompat: boolean;
  readonly affectsInitiatingClient: boolean;
  readonly newlyIncompatibleCount: number;
  readonly previouslyIncompatibleCount: number;
  readonly visibleClients: HubUpgradeAffectedClient[];
  readonly collapsedClients: HubUpgradeAffectedClient[];
  readonly allClients: HubUpgradeAffectedClient[];
  readonly checks: HubUpgradeCheckSummary[];
  readonly errorMessage: string;
}

function asInt(value: Object | number | undefined | null): number {
  return typeof value === 'number' && Number.isFinite(value) ? Math.trunc(value) : 0;
}

function asText(record: Record<string, Object> | undefined, key: string): string {
  if (!record) return '';
  const value = record[key];
  return typeof value === 'string' ? value.trim() : '';
}

function asRecord(value: Object | undefined | null): Record<string, Object> | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return value as Record<string, Object>;
}

/**
 * Evaluate compatibility between this HarmonyOS app and the Hub's `hello` payload.
 * Returns `'ok'` when `hello` is absent (not yet connected).
 * Matches `server/internal/upgrade/hub_checks.go` (`CheckClient`) precedence:
 * 1. `min_client_protocol` floor
 * 2. `min_app_build` floor
 * 3. `min_hub_protocol` floor (`MIN_HUB_PROTOCOL` = 1 for N-1 Hub compatibility)
 */
export function evaluateHubCompat(
  hello: HubHelloCompatInfo | undefined | null,
  appBuild: number = 0,
  clientProtocol: number = CLIENT_PROTOCOL,
  minHubProtocol: number = MIN_HUB_PROTOCOL
): HubCompatState {
  if (!hello) return 'ok';
  const minClientProtocol = asInt(hello.min_client_protocol);
  const normalizedClientProtocol = asInt(clientProtocol);
  if (minClientProtocol > 0 && normalizedClientProtocol < minClientProtocol) {
    return 'appTooOld';
  }
  const minAppBuild = asInt(hello.min_app_build);
  const normalizedAppBuild = asInt(appBuild);
  if (minAppBuild > 0 && normalizedAppBuild < minAppBuild) {
    return 'appTooOld';
  }
  const hubProtocol = asInt(hello.protocol);
  const normalizedMinHubProtocol = asInt(minHubProtocol);
  if (hubProtocol < normalizedMinHubProtocol) {
    return 'hubTooOld';
  }
  return 'ok';
}

/**
 * Map a Hub admission error code (HTTP 409 `code`, WS `error.code`, or WS close 1008 reason)
 * to a `HubCompatState`.
 */
export function hubCompatFromErrorCode(code: string | undefined | null): HubCompatState | undefined {
  const normalized = (code || '').trim().toLowerCase();
  if (normalized === 'app_too_old') return 'appTooOld';
  if (normalized === 'hub_too_old') return 'hubTooOld';
  return undefined;
}

/**
 * Map a WebSocket close code and reason to a `HubCompatState`.
 * Per `server/internal/hub/client_admission.go`, runtime admission closes with 1008 and code reason.
 */
export function hubCompatFromWsClose(
  closeCode: number,
  closeReason: string | undefined | null
): HubCompatState | undefined {
  if (closeCode !== 1008) return undefined;
  return hubCompatFromErrorCode(closeReason);
}

/**
 * Build runtime admission headers sent on both HTTP requests and WebSocket upgrades
 * (`server/internal/hub/requestclient.go`).
 */
export function hubCompatHeaders(
  appBuild: number | string | undefined | null,
  clientProtocol: number = CLIENT_PROTOCOL,
  minHubProtocol: number = MIN_HUB_PROTOCOL
): Record<string, string> {
  const headers: Record<string, string> = {};
  const normalizedClient = asInt(clientProtocol);
  const normalizedMinHub = asInt(minHubProtocol);
  if (normalizedClient > 0) {
    headers['X-Persona-Client-Protocol'] = String(normalizedClient);
  }
  if (normalizedMinHub > 0) {
    headers['X-Persona-Min-Hub-Protocol'] = String(normalizedMinHub);
  }
  const parsedBuild = typeof appBuild === 'number'
    ? asInt(appBuild)
    : typeof appBuild === 'string' && /^\d+$/.test(appBuild.trim())
      ? Number(appBuild.trim())
      : 0;
  if (parsedBuild > 0 && Number.isSafeInteger(parsedBuild)) {
    headers['X-Persona-App-Build'] = String(parsedBuild);
  }
  return headers;
}

/**
 * Build the `POST /api/v1/hub/update` request body.
 * `now: true` only skips waiting for idle and never implies client compatibility confirmation.
 */
export function buildHubUpdateApplyPayload(
  now: boolean,
  confirmClientCompat: string = ''
): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['now'] = now === true;
  const token = (confirmClientCompat || '').trim();
  if (token) {
    payload['confirm_client_compat'] = token;
  }
  return payload;
}

/**
 * Parse an HTTP 409 response body from `POST /api/v1/hub/update` when the Hub returns
 * an `updateView` payload containing preflight risk, affected devices, and a fresh confirmation token.
 */
export function parseHubUpdateConflictView(rawBody: string | undefined | null): Record<string, Object> | undefined {
  const text = (rawBody || '').trim();
  if (!text) return undefined;
  try {
    const parsed = asRecord(JSON.parse(text) as Object);
    if (!parsed) return undefined;
    if (
      asRecord(parsed['upgrade']) !== undefined ||
      typeof parsed['confirm_client_compat'] === 'string' ||
      (typeof parsed['state'] === 'string' && typeof parsed['can_update'] === 'boolean')
    ) {
      return parsed;
    }
  } catch (_) {
    return undefined;
  }
  return undefined;
}

function compareAffectedClients(a: HubUpgradeAffectedClient, b: HubUpgradeAffectedClient): number {
  if (a.online !== b.online) return a.online ? -1 : 1;
  if (a.previouslyIncompatible !== b.previouslyIncompatible) return a.previouslyIncompatible ? 1 : -1;
  if (a.lastSeen !== b.lastSeen) return b.lastSeen.localeCompare(a.lastSeen);
  return a.name.localeCompare(b.name);
}

/**
 * Parse Hub upgrade two-level risk decision, affected device details, auto-update pause state,
 * and confirmation token from `GET /api/v1/hub/update` or 409 conflict responses.
 * Tolerantly decodes older N-1 Hub payloads where `upgrade` and `confirm_client_compat` are absent.
 */
export function parseHubUpgradeDecision(raw: Record<string, Object> | undefined | null): HubUpgradeDecisionView {
  const doc = asRecord(raw as Object | undefined);
  const upgrade = doc ? asRecord(doc['upgrade']) : undefined;
  const attempt = upgrade ? asRecord(upgrade['attempt']) : undefined;
  const latest = doc ? asRecord(doc['latest']) : undefined;
  const phase = asText(attempt, 'phase');
  const recoveryBlocked = phase === 'recovery_blocked';

  const rawRisk = asText(upgrade, 'risk');
  let risk: HubUpgradeRiskLevel = 'none';
  if (recoveryBlocked || rawRisk === 'hard_block') {
    risk = 'hard_block';
  } else if (rawRisk === 'client_compat_warning') {
    risk = 'client_compat_warning';
  } else if (rawRisk !== '') {
    // Unknown future risk values fail closed so clients never skip an unrecognized blocker.
    risk = 'hard_block';
  }

  const rawChecks = upgrade && Array.isArray(upgrade['checks']) ? (upgrade['checks'] as Object[]) : [];
  const checks: HubUpgradeCheckSummary[] = [];
  for (const entry of rawChecks) {
    const item = asRecord(entry);
    if (!item) continue;
    const category = asText(item, 'category');
    const severity = asText(item, 'severity');
    const code = asText(item, 'code');
    const nextStep = asText(item, 'next_step');
    const rawAffected = Array.isArray(item['affected']) ? (item['affected'] as Object[]) : [];
    const affected: string[] = [];
    for (const part of rawAffected) {
      if (typeof part === 'string' && part.trim()) affected.push(part.trim());
    }
    if (category || code) {
      checks.push({ category, severity, code, nextStep, affected });
    }
  }

  const rawClients = upgrade && Array.isArray(upgrade['affected_clients']) ? (upgrade['affected_clients'] as Object[]) : [];
  const visibleClients: HubUpgradeAffectedClient[] = [];
  const collapsedClients: HubUpgradeAffectedClient[] = [];
  for (const entry of rawClients) {
    const item = asRecord(entry);
    if (!item) continue;
    const client: HubUpgradeAffectedClient = {
      name: asText(item, 'name'),
      platform: asText(item, 'platform'),
      version: asText(item, 'version'),
      build: asText(item, 'build'),
      online: item['online'] === true,
      lastSeen: asText(item, 'last_seen'),
      previouslyIncompatible: item['previously_incompatible'] === true,
      collapsed: item['collapsed'] === true
    };
    if (client.collapsed) {
      collapsedClients.push(client);
    } else {
      visibleClients.push(client);
    }
  }
  visibleClients.sort(compareAffectedClients);
  collapsedClients.sort(compareAffectedClients);
  const allClients = visibleClients.concat(collapsedClients);

  let newlyCount = upgrade && typeof upgrade['newly_incompatible_count'] === 'number' && Number.isFinite(upgrade['newly_incompatible_count'])
    ? Math.max(0, Math.trunc(upgrade['newly_incompatible_count']))
    : 0;
  let previouslyCount = upgrade && typeof upgrade['previously_incompatible_count'] === 'number' && Number.isFinite(upgrade['previously_incompatible_count'])
    ? Math.max(0, Math.trunc(upgrade['previously_incompatible_count']))
    : 0;
  if (newlyCount === 0 && previouslyCount === 0 && allClients.length > 0) {
    for (const c of allClients) {
      if (c.previouslyIncompatible) previouslyCount++;
      else newlyCount++;
    }
  }

  const hardBlocked = risk === 'hard_block';
  const serverCanUpdate = !!doc && doc['can_update'] === true;
  const canUpdate = serverCanUpdate && !hardBlocked;
  const confirmToken = !hardBlocked && doc ? asText(doc, 'confirm_client_compat') : '';
  const requiresClientConfirmation = risk === 'client_compat_warning' && canUpdate;
  const autoEnabled = !!doc && doc['auto'] === true;
  const latestNewer = !!latest && latest['newer'] === true;
  const autoPausedForClientCompat = autoEnabled && risk === 'client_compat_warning' && latestNewer;
  const affectsInitiatingClient = checks.some((check: HubUpgradeCheckSummary) =>
    check.affected.includes('initiating_client')
  );
  const errorMessage = asText(doc, 'error');

  return {
    risk,
    confirmToken,
    canUpdate,
    requiresClientConfirmation,
    hardBlocked,
    recoveryBlocked,
    autoPausedForClientCompat,
    affectsInitiatingClient,
    newlyIncompatibleCount: newlyCount,
    previouslyIncompatibleCount: previouslyCount,
    visibleClients,
    collapsedClients,
    allClients,
    checks,
    errorMessage
  };
}

export function hubUpgradePlatformLabel(platform: string): string {
  const key = (platform || '').trim().toLowerCase();
  if (key === 'ios') return 'iOS';
  if (key === 'ipados') return 'iPadOS';
  if (key === 'macos') return 'macOS';
  if (key === 'watchos') return 'watchOS';
  if (key === 'visionos') return 'visionOS';
  if (key === 'android') return 'Android';
  if (key === 'harmony' || key === 'harmonyos') return 'HarmonyOS';
  if (key === 'web') return 'Web';
  return platform.trim();
}
