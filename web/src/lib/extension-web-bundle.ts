import { api, apiBlob, ApiError, enc } from "./api";
import { boundedBlobReader } from "./bounded-blob";
import { t } from "../i18n";
import { stampedHeaders } from "./manager-choice";
import type { UIQueryResult, WebBundleValue } from "./extension-wire";
import { ACTION_BYTES_MOST, BUNDLE_PAYLOAD_BYTES_MOST, QUERY_REQUEST_BYTES_MOST, QUERY_RESPONSE_BYTES_MOST } from "./html-runtime/limits";
import type { ActionPayload, ActionResult, BundleResources } from "./html-runtime/protocol";

export const WEB_BUNDLE_GRANT_REVOKED = "extensions.web_bundle_grant_revoked";

export type WebBundleAuthState = "reviewed_pending_owner" | "enabled";
export type WebBundleProvenance = "official_signed" | "third_party_signed" | "unsigned";

export type WebBundleTier = "static" | "privileged";

/** File change kind relative to the previously authorized snapshot on upgrade (PR 2). */
export type WebBundleFileDiffKind = "unchanged" | "added" | "modified" | "removed";

/** Deterministic static scan finding severity (PR 2). */
export type StaticScanSeverity = "info" | "warning" | "high" | "critical";

export interface WebBundleFileEntry {
  /** Normalized relative path inside web/static/<page_id>/ or web/privileged/<page_id>/. */
  path: string;
  /** Hex-encoded SHA-256 of the sealed immutable snapshot bytes. */
  sha256: string;
  /** Exact file size in bytes. */
  bytes: number;
  /** Verified media type (for example "text/html", "application/javascript", "image/png"). */
  media_type?: string;
  /** Upgrade diff kind compared against the previously authorized snapshot. */
  diff?: WebBundleFileDiffKind;
  /** Prior SHA-256 when `diff` is "modified" or "removed". */
  previous_sha256?: string;
}

export interface StaticScanFinding {
  id: string;
  code?: string;
  severity?: StaticScanSeverity;
  path?: string;
  line?: number;
  summary: string;
}

export interface WebBundlePublisher {
  /** True only when verified against the signed Persona market catalog. */
  verified: boolean;
  /** Verified publisher name, or local source label when unverified. */
  name?: string;
  market_id?: string;
}

export interface WebBundlePageStatus {
  extension_id: string;
  extension_name: string;
  extension_version?: string;
  package_dir?: string;
  page_id: string;
  page_title: string;
  icon?: string;
  nav_icon_url?: string;
  publisher: WebBundlePublisher;
  provenance?: WebBundleProvenance;
  tier: WebBundleTier;
  entry: string;
  revoked?: boolean;
  state: WebBundleAuthState;
  digest: string;
  revision: string;
  activation_id?: string;
  grant_id?: string;
  backend_artifact_digest?: string;
  previous_digest?: string;
  upgraded?: boolean;
  /** Explicit allowlisted backend action names (empty for Tier 1 static pages). */
  allowed_actions: string[];
  allowed_queries?: string[];
  confirm_actions?: string[];
  destructive_actions?: string[];
  biometric_actions?: string[];
  biometric_or_confirm_actions?: string[];
  /** Declarative fallback UI page id in the same extension, when declared. */
  fallback_ui?: string;
  files: WebBundleFileEntry[];
  static_findings: StaticScanFinding[];
  authorized_at?: string;
}

export interface WebBundlePayload {
  digest: string;
  revision: string;
  entry: string;
  /** Entry HTML bytes decoded as UTF-8. */
  html: string;
  /** Sealed images, fonts and JSON keyed by their exact page-relative paths. */
  assets: Record<string, string>;
  /** Local executable and style text from the same seal. */
  resources?: BundleResources;
}

export function webBundlePublisherLabel({ provenance, publisher }: WebBundlePageStatus): string {
  if (provenance === "official_signed" || provenance === "third_party_signed") {
    const label = t(provenance === "official_signed" ? "extensions-webbundle.publisher_official" : "extensions-webbundle.publisher_third_party");
    return [label, publisher.name].filter(Boolean).join(" · ");
  }
  if (!publisher.verified) return t("extensions-webbundle.publisher_unsigned");
  return publisher.name ? t("extensions-webbundle.publisher_verified", { name: publisher.name }) : t("extensions-webbundle.publisher_verified_default");
}

export function isWebBundleEnabled(status: WebBundlePageStatus): boolean {
  return status.state === "enabled" && !status.revoked && Boolean(status.grant_id && status.authorized_at);
}

/** Summarizes per-file upgrade diff counts and total byte size. */
export function summarizeBundleFiles(files: readonly WebBundleFileEntry[]): {
  totalFiles: number;
  totalBytes: number;
  added: number;
  modified: number;
  removed: number;
} {
  let totalBytes = 0;
  let added = 0;
  let modified = 0;
  let removed = 0;
  for (const f of files) {
    if (f.diff !== "removed") totalBytes += Math.max(0, f.bytes || 0);
    if (f.diff === "added") added++;
    else if (f.diff === "modified") modified++;
    else if (f.diff === "removed") removed++;
  }
  return { totalFiles: files.filter((f) => f.diff !== "removed").length, totalBytes, added, modified, removed };
}

const SEVERITY_RANK: Record<StaticScanSeverity, number> = { critical: 4, high: 3, warning: 2, info: 1 };

/** Returns the highest severity present in deterministic static scan findings, or null when clean. */
export function highestFindingSeverity(findings: readonly StaticScanFinding[]): StaticScanSeverity | null {
  let best: StaticScanSeverity | null = null;
  for (const f of findings) {
    if (f.severity && (!best || SEVERITY_RANK[f.severity] > SEVERITY_RANK[best])) best = f.severity;
  }
  return best;
}

export interface WebBundleActionGroups {
  /** Destructive actions (modify or delete data); listed once and excluded from `otherConfirm`. */
  destructive: string[];
  /** High-sensitivity actions requiring biometrics or separate confirmation. */
  sensitive: string[];
  /** Additional confirmation actions not already listed in `destructive` or `sensitive`. */
  otherConfirm: string[];
  /** Remaining allowlisted actions not in the risk/confirmation groups above. */
  routine: string[];
  /** Allowlisted read-only queries. */
  queries: string[];
}

function uniqueNames(items?: readonly string[]): string[] {
  if (!items?.length) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of items) {
    const item = raw.trim();
    if (!item || seen.has(item)) continue;
    seen.add(item);
    out.push(item);
  }
  return out;
}

/** Deduplicates and partitions declared actions by user-facing risk level so destructive items never repeat under confirmation. */
export function partitionWebBundleActions(status: WebBundlePageStatus): WebBundleActionGroups {
  const destructive = uniqueNames(status.destructive_actions);
  const sensitive = uniqueNames([...(status.biometric_actions ?? []), ...(status.biometric_or_confirm_actions ?? [])]);
  const destructiveSet = new Set(destructive);
  const sensitiveSet = new Set(sensitive);
  const otherConfirm = uniqueNames(status.confirm_actions).filter((name) => !destructiveSet.has(name) && !sensitiveSet.has(name));
  const highlighted = new Set([...destructive, ...sensitive, ...otherConfirm]);
  const routine = uniqueNames(status.allowed_actions).filter((name) => !highlighted.has(name));
  const queries = uniqueNames(status.allowed_queries);
  return { destructive, sensitive, otherConfirm, routine, queries };
}

/** Builds a compact, localized read-only security review prompt suitable for handing off to a coding Agent via `openNewAgent`. */
export function buildWebBundleReviewPrompt(status: WebBundlePageStatus): string {
  const groups = partitionWebBundleActions(status);
  const publisher = webBundlePublisherLabel(status);
  const tier = t(status.tier === "privileged" ? "extensions-webbundle.tier_privileged" : "extensions-webbundle.tier_static");
  const extensionInfo = status.extension_version
    ? `${status.extension_name} (${status.extension_id}, v${status.extension_version})`
    : `${status.extension_name} (${status.extension_id})`;
  const pageInfo = status.page_title && status.page_title !== status.page_id
    ? `${status.page_title} (${status.page_id})`
    : status.page_id;
  const packageLocation = status.package_dir
    ? status.package_dir
    : t("extensions-webbundle.review_prompt_dir_fallback", {
      path: `~/.persona/extensions/installed/${status.extension_id}/`,
    });

  const activeFiles = status.files.filter((file) => file.diff !== "removed");
  const fileLines = activeFiles.length > 0
    ? activeFiles.map((file) => `- ${file.path} (${formatByteSize(file.bytes)})`)
    : [`- ${t("extensions-webbundle.files_empty")}`];

  const capabilityLines: string[] = [];
  if (groups.destructive.length > 0) {
    capabilityLines.push(`- ${t("extensions-webbundle.review_prompt_destructive")}: ${groups.destructive.join(", ")}`);
  }
  if (groups.sensitive.length > 0) {
    capabilityLines.push(`- ${t("extensions-webbundle.review_prompt_sensitive")}: ${groups.sensitive.join(", ")}`);
  }
  if (groups.otherConfirm.length > 0) {
    capabilityLines.push(`- ${t("extensions-webbundle.review_prompt_confirm")}: ${groups.otherConfirm.join(", ")}`);
  }
  if (groups.routine.length > 0) {
    capabilityLines.push(`- ${t("extensions-webbundle.review_prompt_routine_actions")}: ${groups.routine.join(", ")}`);
  }
  if (groups.queries.length > 0) {
    capabilityLines.push(`- ${t("extensions-webbundle.review_prompt_queries")}: ${groups.queries.join(", ")}`);
  }
  if (capabilityLines.length === 0) {
    capabilityLines.push(`- ${t("extensions-webbundle.review_prompt_no_actions")}`);
  }

  return [
    t("extensions-webbundle.review_prompt_intro"),
    "",
    `${t("extensions-webbundle.review_prompt_extension")}: ${extensionInfo}`,
    `${t("extensions-webbundle.review_prompt_page")}: ${pageInfo}`,
    `${t("extensions-webbundle.review_prompt_source")}: ${publisher}`,
    `${t("extensions-webbundle.review_prompt_tier")}: ${tier}`,
    `${t("extensions-webbundle.review_prompt_dir")}: ${packageLocation}`,
    "",
    `${t("extensions-webbundle.review_prompt_files")}:`,
    ...fileLines,
    "",
    `${t("extensions-webbundle.review_prompt_capabilities")}:`,
    ...capabilityLines,
    "",
    `${t("extensions-webbundle.review_prompt_requirements_title")}:`,
    t("extensions-webbundle.review_prompt_requirements_body"),
  ].join("\n");
}

/** Formats byte counts into readable B / KB / MB strings. */
export function formatByteSize(bytes: number): string {
  const n = Math.max(0, Math.round(bytes));
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(n < 10 * 1024 ? 1 : 0)} KB`;
  return `${(n / (1024 * 1024)).toFixed(2)} MB`;
}

type OwnerDecision = Pick<WebBundlePageStatus, "digest" | "revision"> & { manager?: string };

export interface WebBundleInstance {
  digest: string;
  page_revision: string;
  activation_id: string;
  grant_id: string;
  backend_artifact_digest: string;
}

export type WebBundleActionBinding = WebBundleInstance;

type RuntimeBinding = WebBundleInstance & {
  signal: AbortSignal;
  manager?: string;
};

type QueryData = RuntimeBinding & { params?: WebBundleValue };
type InvokeAction = QueryData & { payload?: ActionPayload; confirmed: boolean; verification_method?: "biometric" | "owner_confirm" };
type CopyMetadata = { clear_after_seconds: number; label?: string; toast?: string };
export type WebBundleProtectedCopyRef = CopyMetadata & { ref: string; expires_at: string };
export type WebBundleCopyRefConsumeResponse = CopyMetadata & { text: string; sensitive: true };
export type WebBundleActionResult = ActionResult & { data?: WebBundleValue; protected_copy?: WebBundleProtectedCopyRef };

export interface ExtensionWebBundleClient {
  getStatus(extensionId: string, pageId: string, manager?: string): Promise<WebBundlePageStatus>;
  authorize(extensionId: string, pageId: string, opts: OwnerDecision): Promise<WebBundlePageStatus>;
  revoke(extensionId: string, pageId: string, opts: OwnerDecision): Promise<WebBundlePageStatus>;
  loadBundle(extensionId: string, pageId: string, opts: { digest: string; manager?: string; signal?: AbortSignal }): Promise<WebBundlePayload>;
  queryData(extensionId: string, pageId: string, query: string, opts: QueryData): Promise<UIQueryResult>;
  invokeAction(extensionId: string, pageId: string, action: string, opts: InvokeAction): Promise<WebBundleActionResult>;
  consumeCopyRef(extensionId: string, pageId: string, ref: string, binding: RuntimeBinding): Promise<WebBundleCopyRefConsumeResponse>;
}

export const webBundleRoot = (extensionId: string, pageId: string) =>
  `/extensions/${enc(extensionId)}/-/web-bundles/${enc(pageId)}`;

const runtimeRoot = (extensionId: string, pageId: string) =>
  `/extensions/${enc(extensionId)}/web-bundles/${enc(pageId)}`;

export function actionBinding(status: WebBundlePageStatus): WebBundleActionBinding | undefined {
  const { digest, revision, activation_id, grant_id, backend_artifact_digest } = status;
  if (status.tier === "privileged" && activation_id && grant_id && backend_artifact_digest) {
    return { digest, page_revision: revision, activation_id, grant_id, backend_artifact_digest };
  }
}

export function isWebBundleUseRejected(error: unknown): boolean {
  return error instanceof ApiError && [403, 404, 409].includes(error.status) &&
    ["web_bundle_stale", "web_bundle_grant_revoked", "web_bundle_needs_pass", "web_bundle_not_found", "web_bundle_owner_required"].includes(error.code ?? "");
}

function fields(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : {};
}

function list(value: unknown): readonly unknown[] {
  return Array.isArray(value) ? value : [];
}

function names(value: unknown): string[] {
  return list(value).filter((item): item is string => typeof item === "string");
}

function text(value: unknown): string | undefined {
  return typeof value === "string" && value ? value : undefined;
}

function bundleFiles(raw: Record<string, unknown>): WebBundleFileEntry[] {
  const changes = new Map<string, { before?: string; after?: string }>();
  for (const change of list(raw.upgrade_diff).map(fields)) {
    const path = text(change.path);
    if (path) changes.set(path, { before: text(change.before), after: text(change.after) });
  }
  const files = list(raw.files).map(fields).flatMap((file): WebBundleFileEntry[] => {
    const path = text(file.path);
    const sha256 = text(file.sha256);
    if (!path || !sha256 || typeof file.bytes !== "number") return [];
    const change = changes.get(path);
    return [{
      path, sha256, bytes: file.bytes, previous_sha256: change?.before,
      diff: !change ? "unchanged" : change.before ? "modified" : "added",
    }];
  });
  for (const [path, change] of changes) {
    if (change.before && !change.after) {
      files.push({ path, sha256: change.before, previous_sha256: change.before, bytes: 0, diff: "removed" });
    }
  }
  return files;
}

function projectHubStatus(value: unknown, extensionId: string, pageId: string): WebBundlePageStatus {
  const raw = fields(value);
  const identity = fields(raw.identity);
  const digest = text(raw.digest);
  const revision = text(raw.page_revision);
  const activation = text(raw.activation_id);
  const entry = text(raw.entry);
  const { state, tier } = raw;
  if (identity.extension_id !== extensionId || identity.page_id !== pageId || !digest || !revision || !activation || !entry ||
      (state !== "reviewed_pending_owner" && state !== "enabled") ||
      (tier !== "static" && tier !== "privileged")) {
    throw new Error(t("extensions-webbundle.runtime_crash"));
  }
  const grant = fields(raw.grant);
  const grantId = text(grant.id);
  const authorizedAt = state === "enabled" && grantId &&
    grant.digest === digest && grant.page_revision === revision ? text(grant.granted_at) : undefined;
  if (state === "enabled" && !authorizedAt) throw new Error(t("extensions-webbundle.runtime_crash"));
  const provenance = raw.provenance === "official_signed" || raw.provenance === "third_party_signed" || raw.provenance === "unsigned"
    ? raw.provenance : undefined;
  const publisher = text(raw.publisher);
  const files = bundleFiles(raw);
  const contract = fields(raw.action_contract);
  return {
    extension_id: extensionId,
    extension_name: text(raw.extension_name) ?? extensionId,
    extension_version: text(raw.extension_version),
    package_dir: text(raw.package_dir),
    page_id: pageId,
    page_title: text(raw.page_title) ?? pageId,
    provenance,
    publisher: provenance === "official_signed" || provenance === "third_party_signed"
      ? { verified: true, name: publisher === "unsigned" ? undefined : publisher } : { verified: false },
    tier,
    entry,
    state,
    revoked: raw.revoked === true,
    digest,
    revision,
    activation_id: activation,
    grant_id: authorizedAt ? grantId : undefined,
    backend_artifact_digest: text(raw.backend_artifact_digest),
    allowed_actions: Array.isArray(raw.action_contract) ? names(raw.action_contract) : names(contract.allowed_actions),
    allowed_queries: names(raw.allowed_queries),
    confirm_actions: names(contract.confirm_actions),
    destructive_actions: names(contract.destructive_actions),
    biometric_actions: names(contract.biometric_actions),
    biometric_or_confirm_actions: names(contract.biometric_or_confirm_actions),
    files,
    upgraded: files.some((file) => file.previous_sha256),
    static_findings: list(fields(raw.static_scan_summary).findings).flatMap((finding, index) =>
      typeof finding === "string" ? [{ id: String(index), summary: finding }] : []),
    authorized_at: authorizedAt,
  };
}

async function runtimePost<Result>(path: string, json: object, manager: string | undefined, signal: AbortSignal,
  requestLimit: number, responseLimit: number): Promise<Result> {
  if (new TextEncoder().encode(JSON.stringify(json)).length > requestLimit) {
    throw new Error(t("extensions-webbundle.action_too_large"));
  }
  const body = await apiBlob(path, {
    method: "POST", json, headers: stampedHeaders(manager), signal,
    readBlob: boundedBlobReader({ maxBytes: responseLimit, mimeTypes: ["application/json"] }),
  });
  return JSON.parse(await body.text()) as Result;
}

export function createHubWebBundleClient(): ExtensionWebBundleClient {
  async function decide(
    extensionId: string,
    pageId: string,
    action: "authorize" | "revoke",
    opts: OwnerDecision,
  ) {
    const response = await api<unknown>(`${webBundleRoot(extensionId, pageId)}/${action}`, {
      method: "POST",
      json: { digest: opts.digest, page_revision: opts.revision },
      headers: stampedHeaders(opts.manager),
    });
    return projectHubStatus(response, extensionId, pageId);
  }
  return {
    async getStatus(extensionId, pageId, manager) {
      const response = await api<unknown>(webBundleRoot(extensionId, pageId), {
        headers: stampedHeaders(manager),
        dedupe: false,
      });
      return projectHubStatus(response, extensionId, pageId);
    },
    authorize(extensionId, pageId, opts) {
      return decide(extensionId, pageId, "authorize", opts);
    },
    revoke(extensionId, pageId, opts) {
      return decide(extensionId, pageId, "revoke", opts);
    },
    async loadBundle(extensionId, pageId, opts) {
      const q = new URLSearchParams({ digest: opts.digest });
      const body = await apiBlob(`${runtimeRoot(extensionId, pageId)}/payload?${q}`, {
        headers: stampedHeaders(opts.manager),
        signal: opts.signal,
        dedupe: false,
        readBlob: boundedBlobReader({ maxBytes: BUNDLE_PAYLOAD_BYTES_MOST, mimeTypes: ["application/json"] }),
      });
      return JSON.parse(await body.text()) as WebBundlePayload;
    },
    queryData(extensionId, pageId, query, { manager, signal, ...intent }) {
      return runtimePost<UIQueryResult>(`${runtimeRoot(extensionId, pageId)}/queries/${enc(query)}`,
        intent, manager, signal, QUERY_REQUEST_BYTES_MOST, QUERY_RESPONSE_BYTES_MOST);
    },
    invokeAction(extensionId, pageId, action, { manager, signal, ...intent }) {
      return runtimePost<WebBundleActionResult>(`${runtimeRoot(extensionId, pageId)}/actions/${enc(action)}`,
        { ...intent, user_gesture: true }, manager, signal, ACTION_BYTES_MOST, ACTION_BYTES_MOST);
    },
    consumeCopyRef(extensionId, pageId, ref, { manager, signal, ...instance }) {
      return runtimePost<WebBundleCopyRefConsumeResponse>(`${runtimeRoot(extensionId, pageId)}/copy-refs/${enc(ref)}/consume`,
        instance, manager, signal, 4096, ACTION_BYTES_MOST + 6 * 4096);
    },
  };
}

export const defaultWebBundleClient: ExtensionWebBundleClient = createHubWebBundleClient();
