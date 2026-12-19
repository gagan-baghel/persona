// Pure helpers for TaskDetailView Tier-2 external sources (repo-grouped PR/Issue/MR cards,
// Feishu/docs/web classification, URL quick-paste parsing) and Tier-3 brief goal deduplication
// (#19908 P4-19c). Zero React or module imports.

import type { ExternalBinding, ExternalRef } from "../../features/external-sources/api";
import type { TaskLinkRecord, TaskLinkRole } from "../../features/tasks";
import { safeWebURL } from "../../lib/format";
import type { TaskDetailBoundRepository } from "./TaskDetailHeaderContext";

export type CodeRepoProvider = "github" | "gitlab" | "git" | `ext:${string}` | `node:${string}`;
export type CodeItemKind = "pr" | "mr" | "issue";
export type LinkStateTone = "green" | "ai" | "danger" | "muted";
export type OtherSourceKind = "inbox_item" | "lark_doc" | "lark_chat" | "mail" | "kb_project" | "doc" | "web" | "other";

export interface ParsedExternalUrl {
  kind: string;
  external_ref: string;
  role: TaskLinkRole;
  url: string;
  sourceCategory: "code" | OtherSourceKind;
  provider?: CodeRepoProvider;
  itemKind?: CodeItemKind;
  repoAddress?: string;
  repoUrl?: string;
  numberTag?: string;
  host?: string;
}

export interface RepoSourceItem {
  link: TaskLinkRecord;
  itemKind: CodeItemKind;
  numberTag?: string;
  title: string;
  safeUrl?: string;
  stateKey?: "open" | "merged" | "closed" | "draft";
  rawState?: string;
  stateTone: LinkStateTone;
  /** Non-empty when this link originated from an Inbox item and must be removed via `unlinkInboxItemFromTask`. */
  inboxItemId?: string;
  /** Inbox origins of the code object, including associations folded into this row. */
  inboxItemIds?: string[];
  /** Matched external-source binding for continuous follow-up status and pause/resume/unbind controls. */
  binding?: ExternalBinding;
  /** All bindings when multiple references resolve to the same code object. */
  bindings?: ExternalBinding[];
  /** True when synthesized exclusively from an ExternalBinding (no separate removable task link). */
  bindingOnly?: boolean;
}

export interface RepoSourceGroup {
  key: string;
  provider: CodeRepoProvider;
  address: string;
  repoUrl?: string;
  providerName?: string;
  items: RepoSourceItem[];
  hasDelivery: boolean;
  hasReference: boolean;
}

export interface OtherExternalSource {
  link: TaskLinkRecord;
  sourceKind: OtherSourceKind;
  title: string;
  safeUrl?: string;
  host?: string;
  secondaryRef?: string;
  /** Non-empty when this link is an Inbox item snapshot that must be unlinked via `unlinkInboxItemFromTask`. */
  inboxItemId?: string;
  /** Matched external-source binding for continuous follow-up status and pause/resume/unbind controls. */
  binding?: ExternalBinding;
  /** True when synthesized exclusively from an ExternalBinding (no separate removable task link). */
  bindingOnly?: boolean;
}

export interface PartitionedExternalSources {
  repoGroups: RepoSourceGroup[];
  otherItems: OtherExternalSource[];
}

const GITHUB_PR_RE = /^\/([^/]+)\/([^/]+)\/pull\/(\d+)(?:\/.*)?$/i;
const GITHUB_ISSUE_RE = /^\/([^/]+)\/([^/]+)\/issues\/(\d+)(?:\/.*)?$/i;
const GITLAB_MR_RE = /^\/(.+?)\/(?:-\/)?merge_requests\/(\d+)(?:\/.*)?$/i;
const GITLAB_ISSUE_RE = /^\/(.+?)\/-\/issues\/(\d+)(?:\/.*)?$/i;
const GITLAB_PLAIN_ISSUE_RE = /^\/(.+?)\/issues\/(\d+)(?:\/.*)?$/i;
const REPO_URL_PATH_RE = /^\/([^/]+\/[^/]+?)(?:\.git)?\/?$/;
const EXTERNAL_REF_REPO_RE = /^(?:https?:\/\/)?(?:([^/\s]+\.[^/\s]+)\/)?([^\s#!]+?\/[^\s#!]+?)([#!])(\d+)$/;

const CODE_LINK_KINDS = new Set([
  "github_pr",
  "github_issue",
  "gitlab_mr",
  "gitlab_issue",
  "pr",
  "pull_request",
  "mr",
  "merge_request",
  "issue",
]);

function isGitHubHost(host: string): boolean {
  const h = host.toLowerCase();
  return h === "github.com" || h.endsWith(".github.com") || h.includes("github");
}

function isGitLabHost(host: string): boolean {
  const h = host.toLowerCase();
  return h === "gitlab.com" || h.endsWith(".gitlab.com") || h.includes("gitlab");
}

function isLarkHost(host: string): boolean {
  const h = host.toLowerCase();
  return (
    h === "feishu.cn" ||
    h.endsWith(".feishu.cn") ||
    h === "larksuite.com" ||
    h.endsWith(".larksuite.com") ||
    h === "larkoffice.com" ||
    h.endsWith(".larkoffice.com")
  );
}

function isDocHost(host: string): boolean {
  const h = host.toLowerCase();
  return (
    h === "notion.so" ||
    h.endsWith(".notion.so") ||
    h.endsWith(".notion.site") ||
    h === "docs.google.com" ||
    h.includes("confluence")
  );
}

function normalizeRepoPath(path: string): string {
  return path.replace(/^\/+|\/+$/g, "").replace(/\.git$/i, "");
}

function repoAddressKey(address: string): string {
  return address.toLowerCase().replace(/^www\.(github|gitlab)\.com\//, "$1.com/");
}

function detectRepoProviderFromMeta(url?: string, providerName?: string): CodeRepoProvider {
  const p = providerName?.trim().toLowerCase() ?? "";
  if (p.includes("github")) return "github";
  if (p.includes("gitlab")) return "gitlab";
  if (url) {
    try {
      const u = new URL(url);
      if (isGitHubHost(u.hostname)) return "github";
      if (isGitLabHost(u.hostname)) return "gitlab";
    } catch {
      // ignore invalid URL
    }
  }
  return "git";
}

function repoAddressFromUrl(safeUrl: string): { key: string; address: string; repoUrl: string } | null {
  try {
    const u = new URL(safeUrl);
    const cleanedPath = normalizeRepoPath(u.pathname);
    if (!cleanedPath) return null;
    const address = `${u.host}/${cleanedPath}`;
    return {
      key: repoAddressKey(address),
      address,
      repoUrl: `${u.origin}/${cleanedPath}`,
    };
  } catch {
    return null;
  }
}

/**
 * Parses an arbitrary user-pasted URL into structured TaskLink fields.
 * Recognizes GitHub PR/Issue, GitLab MR/Issue, Feishu/Lark docs/chats, docs, and web URLs.
 */
export function parseExternalSourceUrl(raw: string): ParsedExternalUrl | null {
  const safeUrl = safeWebURL(raw.trim());
  if (!safeUrl) return null;

  let u: URL;
  try {
    u = new URL(safeUrl);
  } catch {
    return null;
  }

  const host = u.hostname.toLowerCase();
  const path = u.pathname;

  // 1. GitLab MR (explicit /-/merge_requests/N or /merge_requests/N)
  const glMr = GITLAB_MR_RE.exec(path);
  if (glMr && (isGitLabHost(host) || path.includes("/merge_requests/"))) {
    const repoPath = normalizeRepoPath(glMr[1]!);
    const num = glMr[2]!;
    return {
      kind: "gitlab_mr",
      external_ref: `${repoPath}!${num}`,
      role: "delivery",
      url: `${u.origin}/${repoPath}/-/merge_requests/${num}`,
      sourceCategory: "code",
      provider: "gitlab",
      itemKind: "mr",
      repoAddress: `${u.host}/${repoPath}`,
      repoUrl: `${u.origin}/${repoPath}`,
      numberTag: `!${num}`,
      host: u.host,
    };
  }

  // 2. GitLab Issue (/-/issues/N or gitlab host + /issues/N)
  const glIssue = GITLAB_ISSUE_RE.exec(path) ?? (isGitLabHost(host) ? GITLAB_PLAIN_ISSUE_RE.exec(path) : null);
  if (glIssue) {
    const repoPath = normalizeRepoPath(glIssue[1]!);
    const num = glIssue[2]!;
    return {
      kind: "gitlab_issue",
      external_ref: `${repoPath}#${num}`,
      role: "reference",
      url: `${u.origin}/${repoPath}/-/issues/${num}`,
      sourceCategory: "code",
      provider: "gitlab",
      itemKind: "issue",
      repoAddress: `${u.host}/${repoPath}`,
      repoUrl: `${u.origin}/${repoPath}`,
      numberTag: `#${num}`,
      host: u.host,
    };
  }

  // 3. GitHub PR
  const ghPr = GITHUB_PR_RE.exec(path);
  if (ghPr && isGitHubHost(host)) {
    const repoPath = `${ghPr[1]}/${ghPr[2]}`;
    const num = ghPr[3]!;
    return {
      kind: "github_pr",
      external_ref: `${repoPath}#${num}`,
      role: "delivery",
      url: `${u.origin}/${repoPath}/pull/${num}`,
      sourceCategory: "code",
      provider: "github",
      itemKind: "pr",
      repoAddress: `${u.host}/${repoPath}`,
      repoUrl: `${u.origin}/${repoPath}`,
      numberTag: `#${num}`,
      host: u.host,
    };
  }

  // 4. GitHub Issue
  const ghIssue = GITHUB_ISSUE_RE.exec(path);
  if (ghIssue && isGitHubHost(host)) {
    const repoPath = `${ghIssue[1]}/${ghIssue[2]}`;
    const num = ghIssue[3]!;
    return {
      kind: "github_issue",
      external_ref: `${repoPath}#${num}`,
      role: "reference",
      url: `${u.origin}/${repoPath}/issues/${num}`,
      sourceCategory: "code",
      provider: "github",
      itemKind: "issue",
      repoAddress: `${u.host}/${repoPath}`,
      repoUrl: `${u.origin}/${repoPath}`,
      numberTag: `#${num}`,
      host: u.host,
    };
  }

  // 5. Feishu / Lark docs & chats
  if (isLarkHost(host)) {
    const lowerPath = path.toLowerCase();
    const isChat =
      lowerPath.includes("/im/") ||
      lowerPath.includes("/chat/") ||
      lowerPath.includes("/messenger/") ||
      u.searchParams.has("openChatId") ||
      u.searchParams.has("chatId");
    const compactRef = `${u.host}${path === "/" ? "" : path}`.replace(/\/+$/, "");
    return {
      kind: isChat ? "lark_chat" : "lark_doc",
      external_ref: compactRef,
      role: isChat ? "context" : "reference",
      url: safeUrl,
      sourceCategory: isChat ? "lark_chat" : "lark_doc",
      host: u.host,
    };
  }

  // 6. Generic Docs vs Web URL
  const compactRef = `${u.host}${path === "/" ? "" : path}`.replace(/\/+$/, "");
  const isDoc = isDocHost(host) || /^\/docs?(?:\/|$)/i.test(path);
  return {
    kind: isDoc ? "doc" : "url",
    external_ref: compactRef,
    role: "reference",
    url: safeUrl,
    sourceCategory: isDoc ? "doc" : "web",
    host: u.host,
  };
}

/**
 * Strictly parses a GitHub/GitLab PR, MR, or Issue URL for the repo card's inline quick-paste bar.
 * Returns null for non-code URLs or unsafe schemes so the user gets immediate inline validation.
 */
export function parseQuickRepoItemUrl(raw: string): ParsedExternalUrl | null {
  const parsed = parseExternalSourceUrl(raw);
  if (!parsed || parsed.sourceCategory !== "code") return null;
  return parsed;
}

function classifyDeliveryState(raw?: string): {
  stateKey?: "open" | "merged" | "closed" | "draft";
  rawState?: string;
  stateTone: LinkStateTone;
} {
  const trimmed = raw?.trim() ?? "";
  if (!trimmed) return { stateTone: "muted" };
  const lower = trimmed.toLowerCase();
  if (lower === "open" || lower === "opened" || lower === "active") {
    return { stateKey: "open", stateTone: "green" };
  }
  if (lower === "merged") {
    return { stateKey: "merged", stateTone: "ai" };
  }
  if (lower === "closed" || lower === "declined") {
    return { stateKey: "closed", stateTone: "danger" };
  }
  if (lower === "draft" || lower === "wip") {
    return { stateKey: "draft", stateTone: "muted" };
  }
  return { rawState: trimmed, stateTone: "muted" };
}

function inferCodeLinkInfo(lk: TaskLinkRecord): {
  provider: CodeRepoProvider;
  repoKey: string;
  repoAddress: string;
  repoUrl?: string;
  itemKind: CodeItemKind;
  numberTag?: string;
} | null {
  const normalizedKind = lk.kind.trim().toLowerCase();
  const safeUrl = safeWebURL(lk.url);
  const parsedUrl = safeUrl ? parseExternalSourceUrl(safeUrl) : null;

  if (parsedUrl && parsedUrl.sourceCategory === "code" && parsedUrl.repoAddress && parsedUrl.itemKind) {
    return {
      provider: parsedUrl.provider ?? "git",
      repoKey: repoAddressKey(parsedUrl.repoAddress),
      repoAddress: parsedUrl.repoAddress,
      repoUrl: parsedUrl.repoUrl,
      itemKind: parsedUrl.itemKind,
      numberTag: parsedUrl.numberTag,
    };
  }

  if (!CODE_LINK_KINDS.has(normalizedKind)) {
    return null;
  }

  const itemKind: CodeItemKind =
    normalizedKind === "gitlab_mr" || normalizedKind === "mr" || normalizedKind === "merge_request"
      ? "mr"
      : normalizedKind.includes("issue")
        ? "issue"
        : "pr";

  let provider: CodeRepoProvider =
    normalizedKind.startsWith("gitlab") || itemKind === "mr"
      ? "gitlab"
      : normalizedKind.startsWith("github")
        ? "github"
        : "git";

  const refMatch = EXTERNAL_REF_REPO_RE.exec(lk.external_ref.trim());
  if (refMatch) {
    const refHost = refMatch[1]?.trim();
    const repoPath = normalizeRepoPath(refMatch[2]!);
    const sep = refMatch[3]!;
    const num = refMatch[4]!;
    if (sep === "!" && provider === "git") provider = "gitlab";

    // Only prefix github.com / gitlab.com when URL is absent or matches that host (never fabricate
    // a clickable repoUrl when the link points to an unrelated host like example.com).
    let urlHost: string | undefined;
    if (safeUrl) {
      try {
        urlHost = new URL(safeUrl).host;
      } catch {
        urlHost = undefined;
      }
    }
    const effectiveHost =
      refHost ||
      (urlHost && (isGitHubHost(urlHost) || isGitLabHost(urlHost)) ? urlHost : undefined) ||
      (!safeUrl && provider === "github" ? "github.com" : !safeUrl && provider === "gitlab" ? "gitlab.com" : undefined);

    const repoAddress = effectiveHost ? `${effectiveHost}/${repoPath}` : repoPath;
    const repoUrl =
      safeUrl && urlHost && (isGitHubHost(urlHost) || isGitLabHost(urlHost))
        ? `https://${urlHost}/${repoPath}`
        : undefined;

    return {
      provider,
      repoKey: repoAddressKey(repoAddress),
      repoAddress,
      repoUrl,
      itemKind,
      numberTag: `${sep}${num}`,
    };
  }

  // Fallback for code links without owner/repo#N reference
  const fallbackAddr = safeUrl
    ? (() => {
        try {
          const u = new URL(safeUrl);
          const m = REPO_URL_PATH_RE.exec(u.pathname);
          return m ? `${u.host}/${normalizeRepoPath(m[1]!)}` : u.host;
        } catch {
          return lk.external_ref.trim() || normalizedKind;
        }
      })()
    : lk.external_ref.trim() || normalizedKind;

  return {
    provider,
    repoKey: fallbackAddr.toLowerCase(),
    repoAddress: fallbackAddr,
    itemKind,
  };
}

/** Extracts the Inbox item ID from a managed Inbox link (`inbox:<id>` or `meta.inbox_item_id`). */
export function extractInboxItemId(link: Pick<TaskLinkRecord, "external_ref" | "meta">): string | undefined {
  if (link.external_ref?.startsWith("inbox:")) {
    const id = link.external_ref.slice("inbox:".length).trim();
    if (id) return id;
  }
  if (link.meta && typeof link.meta === "object" && "inbox_item_id" in link.meta) {
    const raw = (link.meta as { inbox_item_id?: unknown }).inbox_item_id;
    if (typeof raw === "string" && raw.trim()) return raw.trim();
  }
  return undefined;
}

/** Extracts the external binding ID from a managed binding link (`binding:<id>` or `meta.binding_id`). */
export function extractExternalBindingId(link: Pick<TaskLinkRecord, "kind" | "external_ref" | "meta">): string | undefined {
  if (link.external_ref?.startsWith("binding:")) {
    const id = link.external_ref.slice("binding:".length).trim();
    if (id) return id;
  }
  if (link.kind.trim().toLowerCase() === "external_binding" && link.meta && typeof link.meta === "object" && "binding_id" in link.meta) {
    const raw = (link.meta as { binding_id?: unknown }).binding_id;
    if (typeof raw === "string" && raw.trim()) return raw.trim();
  }
  return undefined;
}

function extractBindingExternalRef(link: TaskLinkRecord): ExternalRef | undefined {
  if (!link.meta || typeof link.meta !== "object" || !("external_ref" in link.meta)) return undefined;
  const raw = (link.meta as { external_ref?: unknown }).external_ref;
  if (!raw || typeof raw !== "object") return undefined;
  const candidate = raw as Partial<ExternalRef>;
  if (typeof candidate.provider !== "string" || !candidate.provider.trim()) return undefined;
  return candidate as ExternalRef;
}

function extractBindingDetail(link: TaskLinkRecord | undefined): string | undefined {
  if (!link?.meta || typeof link.meta !== "object" || !("detail" in link.meta)) return undefined;
  const raw = (link.meta as { detail?: unknown }).detail;
  if (typeof raw !== "string") return undefined;
  const trimmed = raw.trim();
  return trimmed || undefined;
}

function isGenericProviderLabel(rawLabel: string | undefined, provider: string): boolean {
  const label = rawLabel?.trim().toLowerCase() ?? "";
  if (!label) return true;
  const p = provider.trim().toLowerCase();
  if (label === p) return true;
  if ((p === "lark" || p === "feishu") && (label === "lark" || label === "feishu")) return true;
  if ((p === "mail" || p === "email") && (label === "mail" || label === "email")) return true;
  return false;
}

function isMailThreadRef(ref: ExternalRef): boolean {
  const provider = ref.provider.trim().toLowerCase();
  const itemKind = ref.item?.kind?.trim().toLowerCase() ?? "";
  return (provider === "mail" || provider === "email") && (itemKind === "thread" || itemKind === "mail_thread");
}

function formatMailThreadContext(ref: ExternalRef): string | undefined {
  const parts = [ref.channel?.trim(), ref.container?.id?.trim()].filter(Boolean);
  return parts.length ? parts.join(" · ") : undefined;
}

function formatBindingLabel(ref: ExternalRef): { title: string; secondaryRef?: string } {
  const container = ref.container?.id?.trim();
  const item = ref.item?.id?.trim();
  if (container && item) {
    return { title: `${container} · ${item}`, secondaryRef: ref.channel?.trim() || undefined };
  }
  if (item) {
    return { title: item, secondaryRef: ref.channel?.trim() || undefined };
  }
  if (container) {
    return { title: container, secondaryRef: ref.channel?.trim() || undefined };
  }
  return { title: ref.channel?.trim() || ref.provider };
}

function bindingCodeInfo(ref: ExternalRef): {
  provider: CodeRepoProvider;
  repoKey: string;
  repoAddress: string;
  repoUrl?: string;
  itemKind: CodeItemKind;
  numberTag: string;
  safeUrl?: string;
} | null {
  const provider = ref.provider.trim().toLowerCase();
  if (provider !== "github" && provider !== "gitlab") return null;
  const repoPath = normalizeRepoPath(ref.container?.id?.trim() ?? "");
  const itemKindRaw = ref.item?.kind?.trim().toLowerCase() ?? "";
  const itemId = ref.item?.id?.trim() ?? "";
  if (!repoPath || !itemId) return null;
  let itemKind: CodeItemKind | null = null;
  if (itemKindRaw === "pull_request" || itemKindRaw === "pr") itemKind = "pr";
  else if (itemKindRaw === "merge_request" || itemKindRaw === "mr") itemKind = "mr";
  else if (itemKindRaw === "issue") itemKind = "issue";
  if (!itemKind) return null;

  const host = ref.channel?.trim() || (provider === "github" ? "github.com" : "gitlab.com");
  const cleanHost = host.replace(/^https?:\/\//i, "").replace(/\/+$/, "");
  const sep = itemKind === "mr" ? "!" : "#";
  const repoAddress = `${cleanHost}/${repoPath}`;
  const repoUrl = safeWebURL(`https://${cleanHost}/${repoPath}`);
  const itemPath =
    itemKind === "pr"
      ? `pull/${itemId}`
      : itemKind === "mr"
        ? `-/merge_requests/${itemId}`
        : provider === "gitlab"
          ? `-/issues/${itemId}`
          : `issues/${itemId}`;
  const safeUrl = safeWebURL(`https://${cleanHost}/${repoPath}/${itemPath}`);
  return {
    provider,
    repoKey: repoAddressKey(repoAddress),
    repoAddress,
    repoUrl,
    itemKind,
    numberTag: `${sep}${itemId}`,
    safeUrl,
  };
}

function bindingSourceKind(ref: ExternalRef): OtherSourceKind {
  const provider = ref.provider.trim().toLowerCase();
  if (provider === "lark" || provider === "feishu") {
    return ref.container?.kind === "doc" || ref.item?.kind === "doc" ? "lark_doc" : "lark_chat";
  }
  if (provider === "mail" || provider === "email") return "mail";
  return "other";
}

function repoKeysMatch(a: string, b: string): boolean {
  const left = a.toLowerCase();
  const right = b.toLowerCase();
  return left === right || left.endsWith(`/${right}`) || right.endsWith(`/${left}`);
}

function matchesOtherSourceBinding(item: OtherExternalSource, binding: ExternalBinding): boolean {
  // Never merge a continuous entity binding into a static Inbox snapshot card; they have separate lifecycles.
  if (item.sourceKind === "inbox_item") return false;
  const ref = binding.external_ref;
  const provider = ref.provider.trim().toLowerCase();
  const containerId = ref.container?.id?.trim();
  const itemId = ref.item?.id?.trim();
  const haystack = [
    item.link.external_ref,
    item.safeUrl,
    item.secondaryRef,
  ]
    .filter(Boolean)
    .join(" ");
  if (itemId && haystack.includes(itemId)) {
    if (!containerId || haystack.includes(containerId)) return true;
  }
  if (!itemId && containerId && haystack.includes(containerId)) {
    if (provider === "lark" || provider === "feishu") {
      return item.sourceKind === "lark_chat" || item.sourceKind === "lark_doc";
    }
    if (provider === "mail" || provider === "email") {
      return item.sourceKind === "mail";
    }
    return true;
  }
  return false;
}

function classifyOtherSource(lk: TaskLinkRecord): OtherExternalSource {
  const normalizedKind = lk.kind.trim().toLowerCase();
  const inboxItemId = extractInboxItemId(lk);
  const safeUrl = safeWebURL(lk.url);
  let host: string | undefined;
  if (safeUrl) {
    try {
      host = new URL(safeUrl).host;
    } catch {
      host = undefined;
    }
  }

  let sourceKind: OtherSourceKind = "other";
  if (normalizedKind === "inbox_item" || inboxItemId !== undefined) {
    sourceKind = "inbox_item";
  } else if (
    normalizedKind === "lark_chat" ||
    normalizedKind === "feishu_chat" ||
    normalizedKind === "lark_thread" ||
    normalizedKind === "feishu_thread"
  ) {
    sourceKind = "lark_chat";
  } else if (normalizedKind.startsWith("lark") || normalizedKind.startsWith("feishu")) {
    sourceKind = "lark_doc";
  } else if (normalizedKind === "mail" || normalizedKind === "email" || normalizedKind === "mail_thread") {
    sourceKind = "mail";
  } else if (host && isLarkHost(host)) {
    const parsed = parseExternalSourceUrl(safeUrl!);
    sourceKind = parsed?.sourceCategory === "lark_chat" ? "lark_chat" : "lark_doc";
  } else if (normalizedKind === "kb_project" || normalizedKind === "kb" || normalizedKind === "knowledge") {
    sourceKind = "kb_project";
  } else if (normalizedKind === "doc" || normalizedKind === "document" || normalizedKind === "wiki" || (host && isDocHost(host))) {
    sourceKind = "doc";
  } else if (normalizedKind === "url" || normalizedKind === "web" || normalizedKind === "webpage" || safeUrl) {
    sourceKind = "web";
  }

  const label = lk.label?.trim();
  const ref = lk.external_ref?.trim() ?? "";
  const title = label || (inboxItemId ? inboxItemId : ref) || safeUrl || lk.kind;
  const secondaryRef =
    sourceKind === "inbox_item"
      ? host || undefined
      : label && ref && ref !== label && ref !== host && ref !== safeUrl
        ? ref
        : undefined;

  return {
    link: lk,
    sourceKind,
    title,
    safeUrl,
    host,
    secondaryRef,
    ...(inboxItemId ? { inboxItemId } : {}),
  };
}

function descriptiveCodeTitle(item: RepoSourceItem, provider: CodeRepoProvider): string | undefined {
  const title = item.title.trim();
  const label = title.toLowerCase();
  if (isGenericProviderLabel(title, provider) || label === item.numberTag || label === item.link.external_ref.trim().toLowerCase() ||
      title === item.safeUrl || CODE_LINK_KINDS.has(label.replaceAll(" ", "_")) ||
      (item.bindingOnly && title !== item.link.label?.trim())) {
    return undefined;
  }
  return title;
}

function mergeRepoCodeItems(group: RepoSourceGroup): RepoSourceItem[] {
  const byObject = new Map<string | RepoSourceItem, RepoSourceItem[]>();
  for (const item of group.items) {
    const identity = item.numberTag ?? item.safeUrl;
    const key = identity ? `${item.itemKind}:${identity}` : item;
    const matches = byObject.get(key);
    if (matches) matches.push(item);
    else byObject.set(key, [item]);
  }

  return Array.from(byObject.values(), (items) => {
    const priority = (item: RepoSourceItem) =>
      8 * Number(item.link.role === "delivery") +
      4 * Number(Boolean(item.link.delivery_state?.trim())) +
      2 * Number(!item.bindingOnly) +
      Number(Boolean(descriptiveCodeTitle(item, group.provider)));
    let primary = items[0]!;
    let fallbackTitle: string | undefined;
    const inboxIds = new Set<string>();
    const bindings = new Map<string, ExternalBinding>();
    for (const item of items) {
      if (priority(item) > priority(primary)) primary = item;
      fallbackTitle ??= descriptiveCodeTitle(item, group.provider);
      if (item.inboxItemId) inboxIds.add(item.inboxItemId);
      for (const id of item.link.inbox_item_ids ?? []) inboxIds.add(id);
      if (item.binding) bindings.set(item.binding.id, item.binding);
    }
    return {
      ...primary,
      title: descriptiveCodeTitle(primary, group.provider) ?? fallbackTitle ?? primary.title,
      safeUrl: primary.safeUrl ?? items.find((item) => item.safeUrl)?.safeUrl,
      binding: primary.binding ?? bindings.values().next().value,
      ...(bindings.size > 1 ? { bindings: [...bindings.values()] } : {}),
      ...(inboxIds.size > 0 ? { inboxItemIds: [...inboxIds] } : {}),
    };
  });
}

/**
 * Partitions TaskDetail links, optional workspace-bound repositories, and external source bindings into:
 * - A: Code repository groups (GitHub / GitLab PR, MR, Issue)
 * - B: Typed non-code external sources (Inbox items, Feishu docs/chats, Mail, KB projects, docs, web URLs, other)
 */
export function partitionExternalSources(
  links: readonly TaskLinkRecord[],
  boundRepositories: readonly TaskDetailBoundRepository[] = [],
  externalBindings: readonly ExternalBinding[] = [],
): PartitionedExternalSources {
  const repoGroupMap = new Map<string, RepoSourceGroup>();
  const repoGroups: RepoSourceGroup[] = [];
  const otherItems: OtherExternalSource[] = [];

  const ensureGroup = (
    key: string,
    provider: CodeRepoProvider,
    address: string,
    repoUrl?: string,
    providerName?: string,
  ): RepoSourceGroup => {
    // Also match by suffix when one key has host ("github.com/owner/repo") and the other is bare ("owner/repo")
    let existing = repoGroupMap.get(key);
    if (!existing) {
      for (const [k, g] of repoGroupMap) {
        if (k.endsWith(`/${key}`) || key.endsWith(`/${k}`)) {
          existing = g;
          if (address.length > g.address.length) g.address = address;
          break;
        }
      }
    }
    if (existing) {
      if (!existing.repoUrl && repoUrl) existing.repoUrl = repoUrl;
      if (existing.provider === "git" && provider !== "git") existing.provider = provider;
      if (!existing.providerName && providerName) existing.providerName = providerName;
      return existing;
    }
    const created: RepoSourceGroup = {
      key,
      provider,
      address,
      repoUrl,
      providerName,
      items: [],
      hasDelivery: false,
      hasReference: false,
    };
    repoGroupMap.set(key, created);
    repoGroups.push(created);
    return created;
  };

  // Seed bound repositories first so repo address & canonical safe URL are preserved cleanly.
  for (const repo of boundRepositories) {
    const safeUrl = safeWebURL(repo.url);
    const parsed = safeUrl ? repoAddressFromUrl(safeUrl) : null;
    const provider = detectRepoProviderFromMeta(safeUrl, repo.providerName);
    const address = parsed?.address || repo.label.trim();
    if (!address) continue;
    const key = (parsed?.key || address).toLowerCase();
    ensureGroup(key, provider, address, parsed?.repoUrl, repo.providerName?.trim() || undefined);
  }

  const bindingsById = new Map<string, ExternalBinding>();
  for (const binding of externalBindings) {
    bindingsById.set(binding.id, binding);
  }
  const bindingLinks = new Map<string, TaskLinkRecord>();

  for (const lk of links) {
    const bindingId = extractExternalBindingId(lk);
    if (bindingId) {
      bindingLinks.set(bindingId, lk);
      continue;
    }
    const inboxItemId = extractInboxItemId(lk);
    const code = inferCodeLinkInfo(lk);
    if (code) {
      const group = ensureGroup(code.repoKey, code.provider, code.repoAddress, code.repoUrl);
      const safeUrl = safeWebURL(lk.url);
      const stateInfo = classifyDeliveryState(lk.delivery_state);
      const rawLabel = lk.label?.trim();
      const title = rawLabel || lk.external_ref?.trim() || "";
      group.items.push({
        link: lk,
        itemKind: code.itemKind,
        numberTag: code.numberTag,
        title,
        safeUrl,
        stateKey: stateInfo.stateKey,
        rawState: stateInfo.rawState,
        stateTone: stateInfo.stateTone,
        ...(inboxItemId ? { inboxItemId } : {}),
      });
      if (lk.role === "delivery") group.hasDelivery = true;
      else group.hasReference = true;
      continue;
    }
    otherItems.push(classifyOtherSource(lk));
  }

  // Merge live bindings with any fallback binding links whose live record was not fetched yet.
  const allBindings: ExternalBinding[] = [...externalBindings];
  for (const [bindingId, lk] of bindingLinks) {
    if (bindingsById.has(bindingId)) continue;
    const ref = extractBindingExternalRef(lk);
    if (!ref) continue;
    allBindings.push({
      id: bindingId,
      target_kind: "todo",
      target_id: "",
      external_ref: ref,
      policy: { mode: "realtime" },
    });
  }

  // Attach each external binding to its matching repo/other item, or synthesize a clean source row.
  for (const binding of allBindings) {
    const backingLink = bindingLinks.get(binding.id);
    const bindingDetail = extractBindingDetail(backingLink);
    const rawLabel = backingLink?.label?.trim();
    const readableLabel =
      rawLabel && !isGenericProviderLabel(rawLabel, binding.external_ref.provider) ? rawLabel : undefined;

    const code = bindingCodeInfo(binding.external_ref);
    if (code) {
      let matched = false;
      for (const group of repoGroups) {
        if (!repoKeysMatch(group.key, code.repoKey)) continue;
        const found = group.items.find(
          (item) => item.itemKind === code.itemKind && item.numberTag === code.numberTag && !item.binding,
        );
        if (found) {
          found.binding = binding;
          if (!descriptiveCodeTitle(found, group.provider) && readableLabel) {
            found.title = readableLabel;
          }
          matched = true;
          break;
        }
      }
      if (!matched) {
        const group = ensureGroup(code.repoKey, code.provider, code.repoAddress, code.repoUrl);
        const syntheticLink: TaskLinkRecord = backingLink ?? {
          id: `binding:${binding.id}`,
          kind: code.provider === "gitlab" && code.itemKind === "mr" ? "gitlab_mr" : `${code.provider}_${code.itemKind}`,
          external_ref: `binding:${binding.id}`,
          role: "context",
          url: code.safeUrl,
          created_at: "",
          updated_at: "",
        };
        group.items.push({
          link: syntheticLink,
          itemKind: code.itemKind,
          numberTag: code.numberTag,
          title: readableLabel || `${code.repoAddress} ${code.numberTag}`,
          safeUrl: code.safeUrl,
          stateTone: "muted",
          binding,
          bindingOnly: true,
        });
        group.hasReference = true;
      }
      continue;
    }

    const matchedOther = otherItems.find((item) => !item.binding && matchesOtherSourceBinding(item, binding));
    if (matchedOther) {
      matchedOther.binding = binding;
      if (
        readableLabel &&
        (matchedOther.title === matchedOther.link.external_ref ||
          isGenericProviderLabel(matchedOther.title, binding.external_ref.provider))
      ) {
        matchedOther.title = readableLabel;
      }
      if (
        bindingDetail &&
        bindingDetail !== matchedOther.title &&
        (!matchedOther.secondaryRef || matchedOther.secondaryRef === matchedOther.link.external_ref)
      ) {
        matchedOther.secondaryRef = bindingDetail;
      }
      continue;
    }

    const formatted = formatBindingLabel(binding.external_ref);
    const provider = binding.external_ref.provider.trim().toLowerCase();
    const title = readableLabel || formatted.title;
    const fallbackSecondary = readableLabel
      ? isMailThreadRef(binding.external_ref)
        ? formatMailThreadContext(binding.external_ref)
        : provider === "lark" || provider === "feishu"
          ? formatted.secondaryRef
          : formatted.title
      : formatted.secondaryRef;
    const rawSecondary = bindingDetail ?? fallbackSecondary;
    const secondaryRef = rawSecondary && rawSecondary !== title ? rawSecondary : undefined;
    const syntheticLink: TaskLinkRecord = backingLink ?? {
      id: `binding:${binding.id}`,
      kind: "external_binding",
      external_ref: `binding:${binding.id}`,
      role: "context",
      created_at: "",
      updated_at: "",
    };
    otherItems.push({
      link: syntheticLink,
      sourceKind: bindingSourceKind(binding.external_ref),
      title,
      secondaryRef,
      binding,
      bindingOnly: true,
    });
  }

  for (const group of repoGroups) {
    group.items = mergeRepoCodeItems(group);
  }

  // Sort repo groups so groups with items come before empty bound repos while preserving relative order.
  repoGroups.sort((a, b) => {
    if (a.items.length > 0 && b.items.length === 0) return -1;
    if (a.items.length === 0 && b.items.length > 0) return 1;
    return 0;
  });

  return { repoGroups, otherItems };
}

function normalizeForComparison(text: string): string {
  return text
    .trim()
    .toLowerCase()
    .replace(/[\s\u3000]+/g, " ")
    .replace(/^[`"'“”‘’【】[\]()（）:：\-–—·.,。!！?？]+|[`"'“”‘’【】[\]()（）:：\-–—·.,。!！?？]+$/g, "");
}

/**
 * Returns true when `brief.goal` repeats `task.title` with no meaningful incremental information,
 * allowing Tier 3 to omit the redundant Goal row.
 */
export function isRedundantBriefGoal(goal: string | undefined | null, title: string | undefined | null): boolean {
  const normGoal = normalizeForComparison(goal ?? "");
  if (!normGoal) return true;
  const normTitle = normalizeForComparison(title ?? "");
  if (!normTitle) return false;
  if (normGoal === normTitle) return true;
  if (normTitle.length >= 6 && normTitle.includes(normGoal)) return true;
  if (normTitle.length >= 6 && normGoal.includes(normTitle) && normGoal.length <= normTitle.length + 12) {
    return true;
  }
  return false;
}
