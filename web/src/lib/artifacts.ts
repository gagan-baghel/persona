// Typed client and domain helpers for Web Publishing (/api/v1/artifacts* and /api/v1/artifact-drafts*).
// Imported only by lazy PublishedPages, ArtifactDraftCard, and on-demand HtmlPreview publish action.
import { api, apiBlob, ApiError, enc } from "./api";

export type ArtifactNetworkLevel = "offline" | "standard" | "open";
export type ArtifactExpiryDays = 0 | 1 | 7 | 30;
export const ARTIFACT_EXPIRY_KEEP_CURRENT = -1 as const;
export type ArtifactDraftSuggestedExpiry = ArtifactExpiryDays | typeof ARTIFACT_EXPIRY_KEEP_CURRENT;
export type ArtifactExpiryChoice = ArtifactExpiryDays | null;
export type ArtifactStatus = "active" | "revoked";
export type ArtifactDraftStatus = "pending" | "published" | "declined" | "withdrawn" | "expired";
export type ArtifactSourceKind = "owner_upload" | "assistant_tool" | "agent_session";
export type ArtifactStateScope = "mine" | "public-read" | "guest-append";
export const ARTIFACT_STATE_SCOPES: readonly ArtifactStateScope[] = ["mine", "public-read", "guest-append"];
export type ArtifactStateExportScope = "all" | ArtifactStateScope;
export type ArtifactStateWriter = "owner_page" | "owner_app" | "assistant" | "guest";
export type ArtifactGuestEntryAuthor = "guest" | "owner";

export interface ArtifactWarning {
  kind: "secret_suspected" | "absolute_asset_path" | string;
  rule?: string;
  file?: string;
  line?: number;
  snippet?: string;
  message?: string;
}

export interface ArtifactFileEntry {
  path: string;
  sha256: string;
  size_bytes: number;
  mime: string;
}

export interface ArtifactLimits {
  max_site_bytes: number;
  max_file_bytes: number;
  max_files_per_site: number;
  max_active_per_owner: number;
  max_versions_per_site: number;
  max_pending_drafts_per_owner: number;
  max_total_hub_bytes: number;
  max_state_value_bytes?: number;
  max_state_bytes_per_page?: number;
  max_state_keys_per_page?: number;
  max_state_bytes_per_owner?: number;
  max_state_total_hub_bytes?: number;
  max_preview_state_bytes?: number;
  max_preview_state_keys?: number;
}

export interface ArtifactConfigResponse {
  enabled: boolean;
  public_origin: string;
  mode: string;
  default_network: ArtifactNetworkLevel;
  default_allow_downloads: boolean;
  default_expiry_days: ArtifactExpiryDays;
  globally_paused: boolean;
  limits: ArtifactLimits;
}

export interface ArtifactDTO {
  artifact_id: string;
  title: string;
  summary?: string;
  status: ArtifactStatus;
  expired: boolean;
  current_version: number;
  revision: number;
  network_level: ArtifactNetworkLevel;
  allow_downloads: boolean;
  entry_path: string;
  content_sha256: string;
  total_bytes: number;
  file_count: number;
  auto_update_enabled: boolean;
  auto_update_source_kind?: ArtifactSourceKind | string;
  auto_update_machine_id?: string;
  auto_update_conversation?: string;
  can_toggle_auto_update: boolean;
  source_kind?: ArtifactSourceKind | string;
  source_machine_id?: string;
  source_machine_name?: string;
  source_session_id?: string;
  source_session_title?: string;
  source_todo_id?: string;
  source_todo_title?: string;
  expires_at?: string;
  expiry_reminder_muted?: boolean;
  view_count: number;
  last_viewed_at?: string;
  revoked_at?: string;
  revoked_by_kind?: string;
  revoked_reason?: string;
  url?: string;
  link_unavailable?: boolean;
  files?: ArtifactFileEntry[];
  created_at: string;
  updated_at: string;
  state_bytes?: number;
  state_key_count?: number;
  owner_state_locked?: boolean;
  /** Whether anyone with the link may add entries to the page's guest-append scope (#27556). */
  guest_append_enabled?: boolean;
}

export interface ArtifactOwnerSessionResponse {
  public_url: string;
  claim_url: string;
  claim_expires_at: string;
}

export interface ArtifactStateItemDTO {
  key: string;
  scope: ArtifactStateScope;
  value?: unknown;
  rev: number;
  bytes: number;
  updated_at: string;
  updated_by?: ArtifactStateWriter | string;
  /** Who added a guest-append entry: a visitor, or the owner's own page. The hub sets it; a page cannot forge it. */
  by?: ArtifactGuestEntryAuthor | string;
}

export interface ArtifactStateUsageDTO {
  mine_bytes: number;
  mine_keys: number;
  public_read_bytes: number;
  public_read_keys: number;
  /** Absent from hubs that predate guest entries (#27556); read as 0. */
  guest_append_bytes?: number;
  guest_append_keys?: number;
}

export interface ArtifactStateLimitsDTO {
  max_value_bytes: number;
  max_page_bytes: number;
  max_page_keys: number;
  max_owner_bytes: number;
}

export interface ArtifactStateListResponse {
  items: ArtifactStateItemDTO[];
  next_cursor: string | null;
  usage: ArtifactStateUsageDTO;
  owner_bytes: number;
  limits: ArtifactStateLimitsDTO;
  locked: boolean;
}

/** A page's stored data in one scope, or across every scope. */
export interface ArtifactStateScopeUsage {
  bytes: number;
  keys: number;
}

/** What a page stores in one scope. */
export function artifactStateScopeUsage(usage: ArtifactStateUsageDTO, scope: ArtifactStateScope): ArtifactStateScopeUsage {
  switch (scope) {
    case "mine":
      return { bytes: usage.mine_bytes, keys: usage.mine_keys };
    case "public-read":
      return { bytes: usage.public_read_bytes, keys: usage.public_read_keys };
    case "guest-append":
      return { bytes: usage.guest_append_bytes ?? 0, keys: usage.guest_append_keys ?? 0 };
  }
}

/** What a page stores across every scope, visitors' entries included (the hub's `state_bytes` / `state_key_count`). */
export function artifactStatePageUsage(usage: ArtifactStateUsageDTO): ArtifactStateScopeUsage {
  return ARTIFACT_STATE_SCOPES.reduce<ArtifactStateScopeUsage>((sum, scope) => {
    const part = artifactStateScopeUsage(usage, scope);
    return { bytes: sum.bytes + part.bytes, keys: sum.keys + part.keys };
  }, { bytes: 0, keys: 0 });
}

export interface ArtifactDraftDTO {
  draft_id: string;
  source_kind: ArtifactSourceKind | string;
  source_conversation?: string;
  source_machine_id?: string;
  source_machine_name?: string;
  source_session_id?: string;
  source_session_title?: string;
  source_todo_id?: string;
  source_todo_title?: string;
  allow_auto_update_opt_in: boolean;
  target_artifact_id?: string;
  status: ArtifactDraftStatus;
  title: string;
  summary?: string;
  network_level: ArtifactNetworkLevel;
  allow_downloads: boolean;
  entry_path: string;
  content_sha256: string;
  total_bytes: number;
  file_count: number;
  warnings: ArtifactWarning[];
  suggested_expiry_days: ArtifactDraftSuggestedExpiry;
  current_expires_at?: string;
  current_expiry_long_term?: boolean;
  fallback_reason?: string;
  revision: number;
  published_artifact_id?: string;
  published_version?: number;
  interaction_id?: string;
  files?: ArtifactFileEntry[];
  expires_at: string;
  created_at: string;
  updated_at: string;
  state_bytes?: number;
  state_key_count?: number;
  owner_state_locked?: boolean;
}

export interface ArtifactVersionDTO {
  version: number;
  title: string;
  network_level: ArtifactNetworkLevel;
  allow_downloads: boolean;
  content_sha256: string;
  total_bytes: number;
  file_count: number;
  by_kind: string;
  by_actor?: string;
  note?: string;
  created_at: string;
}

export interface ArtifactConfirmCardPayload {
  draft_id: string;
  revision: number;
  content_sha256: string;
  preview_url: string;
  title: string;
  summary?: string;
  target_artifact_id?: string;
  network_level: ArtifactNetworkLevel;
  allow_downloads: boolean;
  suggested_expiry_days: ArtifactDraftSuggestedExpiry;
  current_expires_at?: string;
  current_expiry_long_term?: boolean;
  allow_auto_update_opt_in: boolean;
  file_count: number;
  total_bytes: number;
  fallback_reason?: string;
  warnings?: ArtifactWarning[];
  source_kind?: ArtifactSourceKind | string;
  source_machine_id?: string;
  source_machine_name?: string;
  source_session_id?: string;
  source_session_title?: string;
  source_todo_id?: string;
  source_todo_title?: string;
}

export const EXPIRY_CHOICES: readonly ArtifactExpiryDays[] = [1, 7, 30, 0];
export const NETWORK_CHOICES: readonly ArtifactNetworkLevel[] = ["offline", "standard", "open"];

export function normalizeExpiryDays(days: unknown): ArtifactExpiryDays {
  return days === 0 || days === 1 || days === 7 || days === 30 ? days : 7;
}

export function normalizeDraftExpiryChoice(
  suggestedDays: unknown,
  isUpdate: boolean,
): ArtifactExpiryChoice {
  if (isUpdate && (suggestedDays === ARTIFACT_EXPIRY_KEEP_CURRENT || suggestedDays === undefined || suggestedDays === null)) {
    return null;
  }
  return normalizeExpiryDays(suggestedDays);
}

export function normalizeDraftSuggestedExpiry(
  suggestedDays: unknown,
  isUpdate: boolean,
): ArtifactDraftSuggestedExpiry {
  if (isUpdate && suggestedDays === ARTIFACT_EXPIRY_KEEP_CURRENT) {
    return ARTIFACT_EXPIRY_KEEP_CURRENT;
  }
  return normalizeExpiryDays(suggestedDays);
}

export function normalizeNetworkLevel(level: unknown): ArtifactNetworkLevel {
  return level === "offline" || level === "open" ? level : "standard";
}

export function parseArtifactConfirmPayload(raw: unknown): ArtifactConfirmCardPayload | null {
  if (!raw || typeof raw !== "object") return null;
  const o = raw as Record<string, unknown>;
  if (
    typeof o.draft_id !== "string" || !o.draft_id
    || typeof o.revision !== "number" || !Number.isFinite(o.revision) || o.revision <= 0
    || typeof o.content_sha256 !== "string" || !o.content_sha256
    || typeof o.title !== "string"
  ) {
    return null;
  }
  const warnings = Array.isArray(o.warnings)
    ? o.warnings.filter((w): w is ArtifactWarning => Boolean(w && typeof w === "object" && typeof (w as ArtifactWarning).kind === "string"))
    : undefined;
  const targetArtifactId = typeof o.target_artifact_id === "string" && o.target_artifact_id ? o.target_artifact_id : undefined;
  return {
    draft_id: o.draft_id,
    revision: o.revision,
    content_sha256: o.content_sha256,
    preview_url: typeof o.preview_url === "string" ? o.preview_url : "",
    title: o.title,
    summary: typeof o.summary === "string" ? o.summary : undefined,
    target_artifact_id: targetArtifactId,
    network_level: normalizeNetworkLevel(o.network_level),
    allow_downloads: o.allow_downloads === true,
    suggested_expiry_days: normalizeDraftSuggestedExpiry(o.suggested_expiry_days, Boolean(targetArtifactId)),
    current_expires_at: typeof o.current_expires_at === "string" && o.current_expires_at ? o.current_expires_at : undefined,
    current_expiry_long_term: o.current_expiry_long_term === true ? true : undefined,
    allow_auto_update_opt_in: o.allow_auto_update_opt_in === true,
    file_count: typeof o.file_count === "number" && Number.isFinite(o.file_count) ? o.file_count : 1,
    total_bytes: typeof o.total_bytes === "number" && Number.isFinite(o.total_bytes) ? o.total_bytes : 0,
    fallback_reason: typeof o.fallback_reason === "string" ? o.fallback_reason : undefined,
    warnings,
    source_kind: typeof o.source_kind === "string" && o.source_kind ? o.source_kind : undefined,
    source_machine_id: typeof o.source_machine_id === "string" && o.source_machine_id ? o.source_machine_id : undefined,
    source_machine_name: typeof o.source_machine_name === "string" && o.source_machine_name ? o.source_machine_name : undefined,
    source_session_id: typeof o.source_session_id === "string" && o.source_session_id ? o.source_session_id : undefined,
    source_session_title: typeof o.source_session_title === "string" && o.source_session_title ? o.source_session_title : undefined,
    source_todo_id: typeof o.source_todo_id === "string" && o.source_todo_id ? o.source_todo_id : undefined,
    source_todo_title: typeof o.source_todo_title === "string" && o.source_todo_title ? o.source_todo_title : undefined,
  };
}

function hasAsciiControl(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f) return true;
  }
  return false;
}

function hasSafePathSegments(pathname: string): boolean {
  for (const seg of pathname.split("/")) {
    if (!seg) continue;
    let decoded: string;
    try {
      decoded = decodeURIComponent(seg);
    } catch {
      return false;
    }
    if (
      decoded === "."
      || decoded === ".."
      || decoded.includes("/")
      || decoded.includes("\\")
      || hasAsciiControl(decoded)
    ) {
      return false;
    }
  }
  return true;
}

function hasNonBlankTokenSegment(pathname: string): boolean {
  const seg = pathname.split("/")[2];
  if (!seg) return false;
  try {
    return decodeURIComponent(seg).trim().length > 0;
  } catch {
    return false;
  }
}

function parseSafeExternalOriginUrl(rawUrl: string, appOrigin: string): URL | null {
  if (!rawUrl || hasAsciiControl(rawUrl)) return null;
  const trimmed = rawUrl.trim();
  if (!trimmed) return null;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }
  if (parsed.protocol !== "https:" && parsed.protocol !== "http:") return null;
  if (parsed.username || parsed.password) return null;
  const schemeEnd = trimmed.indexOf("://");
  if (schemeEnd < 0) return null;
  const afterScheme = trimmed.slice(schemeEnd + 3);
  const pathStart = afterScheme.search(/[/?#]/);
  const rawAuthority = pathStart < 0 ? afterScheme : afterScheme.slice(0, pathStart);
  if (rawAuthority.includes("@") || rawAuthority.includes("\\")) return null;
  const rest = pathStart < 0 ? "" : afterScheme.slice(pathStart);
  const [rawPath] = rest.split(/[?#]/, 1);
  if (!rawPath || !rawPath.startsWith("/") || rawPath.includes("\\")) return null;
  if (appOrigin && parsed.origin.toLowerCase() === appOrigin.toLowerCase()) return null;
  if (!hasSafePathSegments(rawPath) || !hasSafePathSegments(parsed.pathname)) return null;
  return parsed;
}

/**
 * Verifies that a preview URL is an http(s) URL on a separate publishing origin
 * (never same-origin with the App, never javascript:/data:/blob:).
 */
export function isSafePreviewUrl(rawUrl: string, appOrigin = typeof window !== "undefined" ? window.location.origin : ""): boolean {
  const parsed = parseSafeExternalOriginUrl(rawUrl, appOrigin);
  if (!parsed) return false;
  const parts = parsed.pathname.split("/");
  return (parts[1] === "p" || parts[1] === "s") && hasNonBlankTokenSegment(parsed.pathname);
}

/**
 * Verifies that an owner-session claim URL is an http(s) URL on a separate publishing origin
 * targeting `/s/<token>/__persona/claim`.
 */
export function isSafeArtifactClaimUrl(
  rawUrl: string,
  appOrigin = typeof window !== "undefined" ? window.location.origin : "",
): boolean {
  const parsed = parseSafeExternalOriginUrl(rawUrl, appOrigin);
  if (!parsed) return false;
  const code = parsed.searchParams.get("c");
  return /^\/s\/[^/]+\/__persona\/claim$/.test(parsed.pathname)
    && hasNonBlankTokenSegment(parsed.pathname)
    && Boolean(code && code.trim() && !hasAsciiControl(code));
}

/**
 * Verifies that a sign-in `return_to` path is a clean relative path under `/s/<token>/...`
 * (never protocol-relative, never escaping the path).
 */
export function isSafeArtifactReturnTo(rawReturnTo: string | null | undefined): boolean {
  if (!rawReturnTo || hasAsciiControl(rawReturnTo)) return false;
  const trimmed = rawReturnTo.trim();
  if (!trimmed.startsWith("/s/") || trimmed.startsWith("//") || trimmed.includes("\\")) return false;
  const [pathOnly] = trimmed.split(/[?#]/, 1);
  const parts = pathOnly!.split("/");
  if (parts.length < 4 || !parts[2]) return false;
  return hasSafePathSegments(pathOnly!) && hasNonBlankTokenSegment(pathOnly!);
}

/**
 * Sandbox tokens for preview iframes on the publishing origin.
 * Includes `allow-same-origin` so preview pages can use browser storage and temporary preview `__state`
 * on the separate publishing origin (guaranteed by `isSafePreviewUrl`), while still omitting `allow-top-navigation`.
 */
export function previewSandbox(allowDownloads: boolean): string {
  return allowDownloads
    ? "allow-scripts allow-same-origin allow-forms allow-modals allow-downloads"
    : "allow-scripts allow-same-origin allow-forms allow-modals";
}

export function formatArtifactBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes < 10 * 1024 ? 1 : 0)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export function isArtifactErrorCode(err: unknown, code: string): boolean {
  return err instanceof ApiError && err.code === code;
}

export function getArtifactsConfig(): Promise<ArtifactConfigResponse> {
  return api<ArtifactConfigResponse>("/artifacts/config", { dedupe: false });
}

export function listArtifacts(): Promise<{ artifacts: ArtifactDTO[]; globally_paused: boolean }> {
  return api<{ artifacts: ArtifactDTO[]; globally_paused: boolean }>("/artifacts", { dedupe: false });
}

export function getArtifactLink(id: string): Promise<{ url: string }> {
  return api<{ url: string }>(`/artifacts/${enc(id)}/link`, { dedupe: false });
}

export function listArtifactVersions(id: string): Promise<{ versions: ArtifactVersionDTO[] }> {
  return api<{ versions: ArtifactVersionDTO[] }>(`/artifacts/${enc(id)}/versions`, { dedupe: false });
}

export function restoreArtifactVersion(id: string, version: number, expectedRevision: number): Promise<{ artifact: ArtifactDTO }> {
  return api<{ artifact: ArtifactDTO }>(`/artifacts/${enc(id)}/restore`, {
    method: "POST",
    json: { version, expected_revision: expectedRevision },
  });
}

export function updateArtifact(
  id: string,
  patch: {
    expected_revision: number;
    title?: string;
    expires_in_days?: ArtifactExpiryDays;
    auto_update_enabled?: boolean;
    network_level?: ArtifactNetworkLevel;
    allow_downloads?: boolean;
    expiry_reminder_muted?: boolean;
    owner_state_locked?: boolean;
  },
): Promise<{ artifact: ArtifactDTO }> {
  return api<{ artifact: ArtifactDTO }>(`/artifacts/${enc(id)}`, {
    method: "PATCH",
    json: patch,
  });
}

export function mintArtifactOwnerSession(
  body: { artifact_id: string } | { return_to: string },
): Promise<ArtifactOwnerSessionResponse> {
  return api<ArtifactOwnerSessionResponse>("/artifacts/owner-session", {
    method: "POST",
    json: body,
  });
}

/**
 * Mints a one-time owner claim link for a published page and opens it in a new tab
 * without leaking opener or referrer. Sharing/copying still uses `public_url` only.
 */
export async function openArtifactAsOwner(artifactId: string): Promise<ArtifactOwnerSessionResponse> {
  const session = await mintArtifactOwnerSession({ artifact_id: artifactId });
  if (!isSafeArtifactClaimUrl(session.claim_url)) {
    throw new Error("Unsafe page sign-in URL");
  }
  window.open(session.claim_url, "_blank", "noopener,noreferrer");
  return session;
}

export function revokeAllArtifactOwnerSessions(): Promise<{ revoked: number }> {
  return api<{ revoked: number }>("/artifacts/owner-sessions/revoke-all", {
    method: "POST",
  });
}

export function listArtifactState(
  id: string,
  opts: {
    scope?: ArtifactStateScope;
    prefix?: string;
    limit?: number;
    cursor?: string;
    include_values?: boolean;
  } = {},
): Promise<ArtifactStateListResponse> {
  const query: Record<string, string> = {};
  if (opts.scope) query.scope = opts.scope;
  if (opts.prefix) query.prefix = opts.prefix;
  if (opts.limit !== undefined) query.limit = String(opts.limit);
  if (opts.cursor) query.cursor = opts.cursor;
  if (opts.include_values) query.include_values = "1";
  return api<ArtifactStateListResponse>(`/artifacts/${enc(id)}/state`, {
    query,
    dedupe: false,
  });
}

export function getArtifactStateItem(
  id: string,
  scope: ArtifactStateScope,
  key: string,
): Promise<{ item: ArtifactStateItemDTO }> {
  return api<{ item: ArtifactStateItemDTO }>(`/artifacts/${enc(id)}/state/item`, {
    query: { scope, key },
    dedupe: false,
  });
}

export function deleteArtifactStateItem(
  id: string,
  scope: ArtifactStateScope,
  key: string,
  ifMatch?: number,
): Promise<{ deleted: boolean }> {
  return api<{ deleted: boolean }>(`/artifacts/${enc(id)}/state/item`, {
    method: "DELETE",
    query: { scope, key },
    headers: ifMatch !== undefined ? { "If-Match": `"${ifMatch}"` } : undefined,
  });
}

export function clearArtifactState(
  id: string,
  scope: ArtifactStateExportScope = "all",
): Promise<{ deleted: number }> {
  return api<{ deleted: number }>(`/artifacts/${enc(id)}/state`, {
    method: "DELETE",
    query: { scope },
  });
}

function parseDownloadFilename(contentDisposition: string | null, fallback: string): string {
  if (!contentDisposition) return fallback;
  const match = /filename="([^"]+)"/i.exec(contentDisposition) ?? /filename=([^\s;]+)/i.exec(contentDisposition);
  const raw = match?.[1]?.trim();
  if (!raw || raw.includes("/") || raw.includes("\\")) return fallback;
  return raw;
}

export async function exportArtifactState(
  id: string,
  scope: ArtifactStateExportScope = "all",
): Promise<{ blob: Blob; filename: string }> {
  let filename = `page-data-${id}.json`;
  const blob = await apiBlob(`/artifacts/${enc(id)}/state/export`, {
    query: { scope },
    onResponse: (headers) => {
      filename = parseDownloadFilename(headers.get("Content-Disposition"), filename);
    },
  });
  return { blob, filename };
}

export async function downloadArtifactStateExport(
  id: string,
  scope: ArtifactStateExportScope = "all",
): Promise<string> {
  const { blob, filename } = await exportArtifactState(id, scope);
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1_000);
  return filename;
}

export function revokeArtifact(id: string, expectedRevision: number): Promise<{ artifact: ArtifactDTO }> {
  return api<{ artifact: ArtifactDTO }>(`/artifacts/${enc(id)}`, {
    method: "DELETE",
    query: { expected_revision: String(expectedRevision) },
    json: { expected_revision: expectedRevision },
  });
}

export interface ArtifactPermanentDeleteResponse {
  artifact_id: string;
  deleted: boolean;
  audit_id: string;
}

export function permanentDeleteArtifact(
  id: string,
  expectedRevision: number,
): Promise<ArtifactPermanentDeleteResponse> {
  return api<ArtifactPermanentDeleteResponse>(`/artifacts/${enc(id)}/permanent-delete`, {
    method: "POST",
    json: { expected_revision: expectedRevision },
  });
}

export function republishArtifact(
  id: string,
  expectedRevision: number,
  expiresInDays: ArtifactExpiryDays = 7,
): Promise<{ artifact: ArtifactDTO }> {
  return api<{ artifact: ArtifactDTO }>(`/artifacts/${enc(id)}/republish`, {
    method: "POST",
    json: { expected_revision: expectedRevision, expires_in_days: expiresInDays },
  });
}

export function mintArtifactPreviewToken(id: string): Promise<{ preview_url: string; expires_at: string }> {
  return api<{ preview_url: string; expires_at: string }>(`/artifacts/${enc(id)}/preview-token`, {
    method: "POST",
  });
}

export function listArtifactDrafts(): Promise<{ drafts: ArtifactDraftDTO[] }> {
  return api<{ drafts: ArtifactDraftDTO[] }>("/artifact-drafts", { dedupe: false });
}

export function getArtifactDraft(draftId: string): Promise<{ draft: ArtifactDraftDTO; preview_url: string }> {
  return api<{ draft: ArtifactDraftDTO; preview_url: string }>(`/artifact-drafts/${enc(draftId)}`, { dedupe: false });
}

export function createArtifactDraftJSON(payload: {
  draft_id?: string;
  title: string;
  summary?: string;
  network_level?: ArtifactNetworkLevel;
  allow_downloads?: boolean;
  target_artifact_id?: string;
  suggested_expiry_days?: ArtifactDraftSuggestedExpiry;
  html: string;
}): Promise<{ draft: ArtifactDraftDTO; preview_url: string }> {
  return api<{ draft: ArtifactDraftDTO; preview_url: string }>("/artifact-drafts", {
    method: "POST",
    json: payload,
  });
}

export function createArtifactDraftUpload(
  file: Blob,
  contentType: "application/zip" | "text/html",
  params: {
    draft_id?: string;
    title: string;
    summary?: string;
    network_level?: ArtifactNetworkLevel;
    allow_downloads?: boolean;
    expires_in_days?: ArtifactDraftSuggestedExpiry;
    target_artifact_id?: string;
  },
): Promise<{ draft: ArtifactDraftDTO; preview_url: string }> {
  const query: Record<string, string> = { title: params.title };
  if (params.draft_id) query.draft_id = params.draft_id;
  if (params.summary !== undefined) query.summary = params.summary;
  if (params.network_level) query.network = params.network_level;
  if (params.allow_downloads !== undefined) query.allow_downloads = String(params.allow_downloads);
  if (params.expires_in_days !== undefined) query.expires_in_days = String(params.expires_in_days);
  if (params.target_artifact_id) query.target_artifact_id = params.target_artifact_id;
  return api<{ draft: ArtifactDraftDTO; preview_url: string }>("/artifact-drafts", {
    method: "POST",
    query,
    headers: { "Content-Type": contentType },
    body: file,
  });
}

export function publishArtifactDraft(
  draftId: string,
  body: {
    expected_revision: number;
    content_sha256: string;
    confirmed: true;
    expires_in_days?: ArtifactExpiryDays;
    auto_update: boolean;
  },
): Promise<{ artifact: ArtifactDTO }> {
  return api<{ artifact: ArtifactDTO }>(`/artifact-drafts/${enc(draftId)}/publish`, {
    method: "POST",
    json: body,
  });
}

export function declineArtifactDraft(draftId: string, expectedRevision: number): Promise<{ draft: ArtifactDraftDTO }> {
  return api<{ draft: ArtifactDraftDTO }>(`/artifact-drafts/${enc(draftId)}/decline`, {
    method: "POST",
    json: { expected_revision: expectedRevision },
  });
}
