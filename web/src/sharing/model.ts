import { ShareError, type SharesClient } from "./client";
import type { Catalog, CreatePolicy, MessagePage, Preview, Selection, ShareMetadata, ShareOpenAt, SharingSite, UpdatePolicy } from "./types";
const OPEN_AT_STORAGE_KEY = "persona.share.open_at";
export function loadLastShareOpenAt(): ShareOpenAt {
  try {
    const value = typeof localStorage !== "undefined" ? localStorage.getItem(OPEN_AT_STORAGE_KEY) : null;
    return value === "latest" ? "latest" : "start";
  } catch {
    return "start";
  }
}
function saveLastShareOpenAt(value: ShareOpenAt) {
  try {
    if (typeof localStorage !== "undefined") localStorage.setItem(OPEN_AT_STORAGE_KEY, value);
  } catch {
    // Ignore restricted storage environments.
  }
}

/** One thing that stands between the owner and a link (#26515). The dialog lists every one at once, each with its fix
 *  where the owner can make it, and shows the form only when none is left. */
export type MissingCode =
  | "device" // a hub with more than one person: this device needs approval
  | "site" // no sharing address yet
  | "claim" // an Agent session started outside Persona: the owner confirms it is theirs
  | "ownership" // nobody recorded as its owner, and only an administrator can say
  | "assistant" // the assistant has no sharing owner (hubs with more than one person)
  | "offline" | "outdated" | "mesh" | "empty" | "not_owner" | "unsupported" | "unavailable";
export interface Missing { code: MissingCode; reason?: string }

export type ExpiryChoice = "keep" | 1 | 3 | 7 | 30;
export const EXPIRY_DAYS = [1, 3, 7, 30] as const;
const DAY = 86_400_000;

export interface SharingState {
  /** "checking" until the first look at the links, the conversation and the sharing site is back. */
  phase: "checking" | "ready";
  /** "home": the links and the form for a new one; "edit": one link's settings, open under its row. */
  stage: "home" | "edit";
  busy: boolean; error: string | null;
  site: SharingSite | null; siteBusy: boolean; siteError: string | null;
  /** The code that kept the links or the conversation from loading, when it is a prerequisite (not a failure). */
  blocked: string | null;
  catalog: Catalog | null; shares: ShareMetadata[]; target: ShareMetadata | null; canWiden: boolean; widenReason: string | null;
  /** The form for another link is open although the conversation already has an active one. */
  creating: boolean;
  /** The link made a moment ago, drawn first and marked. */
  createdID: string | null;
  selection: Selection; includeFuture: boolean; showTools: boolean; openAt: ShareOpenAt; days: 1 | 3 | 7 | 30;
  expiry: ExpiryChoice;
  replacing: boolean; sealed: MessagePage | null; removed: string[];
  preview: Preview | null; loadingOlderPreview: boolean; loadingMoreCatalog: boolean; loadingMoreSealed: boolean;
  requiresInsecureTransportAck: boolean; transportWarning: string | null;
  issuingLinkID: string | null; issuedLinks: Record<string, boolean>;
}
const PRIVATE_HOST_SUFFIXES = [".localhost", ".local", ".home.arpa", ".internal", ".lan", ".localdomain", ".invalid"];

function isPrivateIPv4(host: string): boolean {
  const parts = host.split(".");
  if (parts.length !== 4 || parts.some((p) => !/^\d+$/.test(p))) return false;
  const nums = parts.map(Number);
  if (nums.some((n) => n < 0 || n > 255)) return true;
  const [a, b] = nums;
  return a === 0
    || a === 10
    || (a === 100 && b >= 64 && b <= 127)
    || a === 127
    || (a === 169 && b === 254)
    || (a === 172 && b >= 16 && b <= 31)
    || (a === 192 && b === 168)
    || a >= 224;
}

function isPrivateIPv6(host: string): boolean {
  const ip = host.toLowerCase();
  if (ip === "::" || ip === "::1") return true;
  const mapped = /^::ffff:(\d+\.\d+\.\d+\.\d+)$/.exec(ip);
  if (mapped) return isPrivateIPv4(mapped[1]);
  const mappedHex = /^::ffff:([0-9a-f]{1,4}):([0-9a-f]{1,4})$/.exec(ip);
  if (mappedHex) {
    const hi = parseInt(mappedHex[1], 16);
    const lo = parseInt(mappedHex[2], 16);
    return isPrivateIPv4(`${hi >> 8}.${hi & 255}.${lo >> 8}.${lo & 255}`);
  }
  const first = ip.split(":")[0] || "0";
  const head = parseInt(first, 16);
  if (Number.isNaN(head)) return true;
  // Unique local fc00::/7, link-local fe80::/10, multicast ff00::/8.
  return (head & 0xfe00) === 0xfc00 || (head & 0xffc0) === 0xfe80 || (head & 0xff00) === 0xff00;
}

/** Returns the browser's current origin when it is reachable from the internet (e.g. behind a reverse proxy), else "". */
export function publicBrowserOrigin(raw?: string): string {
  const source = raw ?? (typeof location !== "undefined" ? location.origin : "");
  if (!source) return "";
  try {
    const url = new URL(source);
    if (!["http:", "https:"].includes(url.protocol) || url.username || url.password || !url.hostname) return "";
    const host = url.hostname.replace(/^\[|\]$/g, "").replace(/\.$/, "").toLowerCase();
    if (!host) return "";
    if (host.includes(":")) return isPrivateIPv6(host) ? "" : url.origin;
    if (/^\d+(?:\.\d+){3}$/.test(host)) return isPrivateIPv4(host) ? "" : url.origin;
    if (host === "localhost" || !host.includes(".") || host.startsWith(".") || host.includes("..")) return "";
    if (PRIVATE_HOST_SUFFIXES.some((suffix) => host.endsWith(suffix))) return "";
    return url.origin;
  } catch {
    return "";
  }
}

function validShareURL(raw: string | undefined): string | null {
  if (!raw) return null;
  try {
    const url = new URL(raw);
    if (!["http:", "https:"].includes(url.protocol) || url.username || url.password || url.search || url.hash || !/^\/share\/[A-Za-z0-9_-]{64}$/.test(url.pathname)) return null;
    return raw;
  } catch {
    return null;
  }
}
function sanitizeShare(share: ShareMetadata): ShareMetadata {
  const url = share.status === "active" ? validShareURL(share.public_url) : null;
  if (url) return { ...share, public_url: url };
  if (!("public_url" in share)) return share;
  const { public_url: _drop, ...rest } = share;
  return rest;
}
function dedupeMessages<T extends { message_id: string }>(items: T[]): T[] {
  const seen = new Set<string>();
  const out: T[] = [];
  for (const item of items) {
    if (seen.has(item.message_id)) continue;
    seen.add(item.message_id);
    out.push(item);
  }
  return out;
}
/** Codes a share request answers with that are a prerequisite, said in the list rather than as a failure. */
const PREREQUISITES = new Set(["owner_enrollment_required", "ownership_unbound", "manager_owner_unbound", "machine_offline", "node_outdated",
  "mesh_machine_unsupported", "empty_after_filter", "not_owner", "source_unsupported", "source_incomplete", "source_limit", "conversation_cleared",
  "conversation_archived", "authority_unavailable", "manager_unsupported", "public_origin_unavailable", "member_hub"]);

/** What one prerequisite code means for the list. */
export function missingFor(code: string, canClaim = false): Missing {
  switch (code) {
    case "owner_enrollment_required": return { code: "device" };
    case "public_origin_unavailable": return { code: "site" };
    case "ownership_unbound": return { code: canClaim ? "claim" : "ownership" };
    case "manager_owner_unbound": return { code: "assistant" };
    case "machine_offline": return { code: "offline" };
    case "node_outdated": return { code: "outdated" };
    case "mesh_machine_unsupported": return { code: "mesh" };
    case "empty_after_filter": return { code: "empty" };
    case "not_owner": return { code: "not_owner" };
    case "source_unsupported": case "source_incomplete": case "source_limit": case "conversation_cleared": case "conversation_archived":
      return { code: "unsupported", reason: code };
    default: return { code: "unavailable", reason: code };
  }
}

export class SharingModel {
  state: SharingState = {
    phase: "checking", stage: "home", busy: false, error: null,
    site: null, siteBusy: false, siteError: null, blocked: null,
    catalog: null, shares: [], target: null, canWiden: false, widenReason: null, creating: false, createdID: null,
    selection: { mode: "all" }, includeFuture: false, showTools: false, openAt: loadLastShareOpenAt(), days: 3, expiry: "keep",
    replacing: false, sealed: null, removed: [],
    preview: null, loadingOlderPreview: false, loadingMoreCatalog: false, loadingMoreSealed: false,
    requiresInsecureTransportAck: false, transportWarning: null,
    issuingLinkID: null, issuedLinks: {},
  };
  private dead = false;
  private epoch = 0;
  private prepared: { fingerprint: string; policy: CreatePolicy | UpdatePolicy } | null = null;
  /** `title`: what a new link is titled (the chat's name as the app shows it); empty leaves it to the hub. */
  constructor(readonly client: SharesClient, private readonly changed: () => void, private readonly title: () => string = () => "") {}
  get targetKind() { return this.client.targetKind; }
  dispose() {
    this.dead = true; this.epoch++; this.client.dispose();
    Object.assign(this.state, { preview: null, loadingOlderPreview: false, loadingMoreCatalog: false, loadingMoreSealed: false, catalog: null, sealed: null, shares: [], target: null, requiresInsecureTransportAck: false, transportWarning: null, issuingLinkID: null, issuedLinks: {} });
    this.prepared = null;
  }
  private emit() { if (!this.dead) this.changed(); }
  private async run(operation: () => Promise<void>) {
    if (this.dead || this.state.busy) return;
    this.state.busy = true; this.state.error = null; const epoch = this.epoch; this.emit();
    try { await operation(); }
    catch (e) {
      if (!this.dead && epoch === this.epoch) this.state.error = e instanceof ShareError ? e.code : "failure";
    } finally { if (!this.dead && epoch === this.epoch) { this.state.busy = false; this.emit(); } }
  }
  private valid() { if (this.dead || !this.client.valid()) throw new ShareError("scope_changed"); }
  private invalidate() { this.state.preview = null; this.state.loadingOlderPreview = false; this.prepared = null; }
  private applyTransportMeta(meta: { requires_insecure_transport_ack?: boolean; transport_warning?: string | null } | null | undefined) {
    if (!meta) return;
    if (meta.requires_insecure_transport_ack !== undefined) this.state.requiresInsecureTransportAck = Boolean(meta.requires_insecure_transport_ack);
    if (meta.transport_warning !== undefined) this.state.transportWarning = meta.transport_warning;
  }

  /** Everything that stands between the owner and a new link, at once. Empty: the form can be filled and sent. */
  missing(): Missing[] {
    const s = this.state;
    const out: Missing[] = [];
    const add = (m: Missing) => { if (!out.some((o) => o.code === m.code)) out.push(m); };
    if (s.blocked) add(missingFor(s.blocked));
    if (s.site && !s.site.ready) add({ code: "site" });
    const c = s.catalog;
    if (c && !c.can_share) add(missingFor(c.reason || "unavailable", c.can_claim === true));
    // The device comes first: nothing else can be fixed from a device that may not share.
    return out.sort((a, b) => (a.code === "device" ? -1 : b.code === "device" ? 1 : 0));
  }
  /** The form for a new link: shown when nothing is missing and the conversation can be shared. */
  canCreate() { const c = this.state.catalog; return this.state.phase === "ready" && !this.missing().length && !!c?.can_share; }

  /** The first look (and Check again): the links, the conversation and the sharing site together. */
  async open() {
    await this.run(async () => {
      const s = this.state;
      s.blocked = null; s.catalog = null; s.creating = false; s.stage = "home"; s.target = null; s.sealed = null; s.removed = []; s.replacing = false;
      s.selection = { mode: "all" }; s.includeFuture = false; s.showTools = false; s.openAt = loadLastShareOpenAt(); s.days = 3;
      s.requiresInsecureTransportAck = false; s.transportWarning = null; this.invalidate();
      const site = this.client.site().then((v) => v, (e: unknown) => e);
      try {
        const { shares } = await this.client.list(); this.valid();
        s.shares = (shares ?? []).map(sanitizeShare);
        try {
          s.catalog = await this.client.catalog(); this.valid();
          this.applyTransportMeta(s.catalog);
        } catch (e) {
          if (!(e instanceof ShareError) || !PREREQUISITES.has(e.code)) throw e;
          s.blocked = e.code;
        }
      } catch (e) {
        if (!(e instanceof ShareError) || !PREREQUISITES.has(e.code)) throw e;
        s.blocked = e.code; s.shares = [];
      } finally {
        const got = await site; this.valid();
        // An older hub has no such route: the address is then checked when the link is made.
        s.site = got instanceof ShareError || got instanceof Error ? null : got as SharingSite;
        s.phase = "ready";
      }
    });
  }
  async refreshSite() {
    try { this.state.site = await this.client.site(); this.valid(); } catch { /* keep what was there */ }
    this.emit();
  }
  /** Sets the sharing address in one step; the hub checks it and applies it at once. */
  async saveSite(origin: string) {
    if (this.dead || this.state.siteBusy) return;
    this.state.siteBusy = true; this.state.siteError = null; this.emit();
    try {
      const site = await this.client.setSite(origin); this.valid();
      this.state.site = site;
      if (this.state.blocked === "public_origin_unavailable") this.state.blocked = null;
      if (!this.state.catalog && !this.state.blocked) await this.open();
    } catch (e) {
      if (!this.dead) this.state.siteError = e instanceof ShareError ? e.code : "failure";
    } finally {
      if (!this.dead) { this.state.siteBusy = false; this.emit(); }
    }
  }
  change(patch: Partial<Pick<SharingState, "selection" | "includeFuture" | "showTools" | "openAt" | "days" | "expiry" | "removed">>) {
    if (this.state.busy || this.dead) return;
    if (patch.openAt !== undefined) saveLastShareOpenAt(patch.openAt);
    Object.assign(this.state, patch); this.invalidate(); this.emit();
  }
  previewValid() {
    const p = this.state.preview;
    return !!p && !!p.preview_id && p.can_create !== false && !p.next_cursor && Date.parse(p.expires_at) > Date.now() && this.prepared?.fingerprint === JSON.stringify(this.policy()) && this.client.valid();
  }
  async list() {
    await this.run(async () => {
      const { shares } = await this.client.list(); this.valid();
      this.state.shares = (shares ?? []).map(sanitizeShare); this.state.stage = "home"; this.state.target = null; this.state.issuingLinkID = null; this.state.issuedLinks = {}; this.invalidate();
    });
  }
  /** Opens the form for one more link while an active one exists. */
  newLink() {
    if (this.state.busy) return;
    Object.assign(this.state, { creating: true, stage: "home", target: null, selection: { mode: "all" }, includeFuture: false, showTools: false, days: 3, createdID: null });
    this.invalidate(); this.emit();
  }
  cancelNewLink() { this.state.creating = false; this.invalidate(); this.emit(); }
  async issueLink(id: string) {
    await this.run(async () => {
      this.state.issuingLinkID = id; this.emit();
      try {
        const result = await this.client.issueLink(id); this.valid();
        const url = validShareURL(result.public_url);
        if (!url) throw new ShareError("invalid_response");
        const updated = sanitizeShare({ ...result.share, public_url: url });
        this.state.shares = this.state.shares.map((s) => (s.share_id === id ? updated : s));
        if (this.state.target?.share_id === id) this.state.target = updated;
        this.state.issuedLinks = { ...this.state.issuedLinks, [id]: true };
      } finally {
        if (this.state.issuingLinkID === id) this.state.issuingLinkID = null;
      }
    });
  }
  async refreshCatalog() {
    await this.run(async () => {
      this.invalidate(); this.state.selection = { mode: "all" };
      this.state.catalog = await this.client.catalog(); this.valid();
      this.applyTransportMeta(this.state.catalog);
    });
  }
  /** "It's mine": the owner confirms an Agent session started outside Persona is theirs, then the catalog is read again. */
  async claim() {
    await this.run(async () => {
      await this.client.claimConfirm(); this.valid();
      this.invalidate();
      this.state.selection = { mode: "all" };
      this.state.catalog = await this.client.catalog(); this.valid();
      this.applyTransportMeta(this.state.catalog);
    });
  }
  async moreCatalog() {
    const base = this.state.catalog;
    if (this.dead || this.state.busy || this.state.loadingMoreCatalog || !base?.snapshot_id || !base.next_cursor) return;
    this.state.loadingMoreCatalog = true; this.state.error = null; const epoch = this.epoch; this.emit();
    try {
      const page = await this.client.catalog(base.snapshot_id, base.next_cursor); this.valid();
      if (epoch !== this.epoch || this.state.catalog !== base) return;
      if (page.snapshot_id !== base.snapshot_id || page.snapshot_version !== base.snapshot_version) throw new ShareError("revision_conflict");
      this.state.catalog = {
        ...base, ...page,
        first_message_at: page.first_message_at ?? base.first_message_at,
        last_message_at: page.last_message_at ?? base.last_message_at,
        recent_messages: base.recent_messages ?? page.recent_messages,
        messages: dedupeMessages([...base.messages, ...page.messages]),
      };
    } catch (e) {
      if (!this.dead && epoch === this.epoch) this.state.error = e instanceof ShareError ? e.code : "failure";
    } finally {
      if (!this.dead && epoch === this.epoch) { this.state.loadingMoreCatalog = false; this.emit(); }
    }
  }
  async edit(id: string) {
    await this.run(async () => {
      const result = await this.client.get(id); this.valid();
      const share = sanitizeShare(result.share);
      Object.assign(this.state, {
        stage: "edit", creating: false, target: share, canWiden: result.can_widen, widenReason: result.reason,
        includeFuture: share.include_future, showTools: share.show_tools, openAt: share.open_at === "latest" ? "latest" : "start", expiry: "keep",
        replacing: false, removed: [], sealed: null,
      });
      this.applyTransportMeta(result); this.invalidate(); this.emit();
      const messages = await this.client.messages(id); this.valid();
      if (messages.revision !== share.revision || messages.content_version !== share.content_version) throw new ShareError("revision_conflict");
      this.state.sealed = messages;
    });
  }
  closeEdit() {
    if (this.state.busy) return;
    Object.assign(this.state, { stage: "home", target: null, sealed: null, removed: [], replacing: false, selection: { mode: "all" }, includeFuture: false, showTools: false });
    this.invalidate(); this.emit();
  }
  async moreSealed() {
    const base = this.state.sealed; const target = this.state.target;
    if (this.dead || this.state.busy || this.state.loadingMoreSealed || !base?.next_cursor || !target) return;
    this.state.loadingMoreSealed = true; this.state.error = null; const epoch = this.epoch; this.emit();
    try {
      const page = await this.client.messages(target.share_id, base.next_cursor); this.valid();
      if (epoch !== this.epoch || this.state.sealed !== base) return;
      if (page.revision !== base.revision || page.content_version !== base.content_version) { this.state.sealed = null; this.state.removed = []; throw new ShareError("revision_conflict"); }
      this.state.sealed = { ...page, messages: dedupeMessages([...base.messages, ...page.messages]) };
    } catch (e) {
      if (!this.dead && epoch === this.epoch) this.state.error = e instanceof ShareError ? e.code : "failure";
    } finally {
      if (!this.dead && epoch === this.epoch) { this.state.loadingMoreSealed = false; this.emit(); }
    }
  }
  async replaceSelection() {
    if (!this.state.canWiden) return;
    await this.run(async () => {
      this.state.replacing = true; this.state.removed = []; this.state.selection = { mode: "all" }; this.invalidate();
      this.state.catalog = await this.client.catalog(); this.valid();
      this.applyTransportMeta(this.state.catalog);
    });
  }
  /** The expiry an edit sets: the link's own ("keep") or N days from now, never past 30 days from its creation. */
  expiresAt(): string {
    const s = this.state, target = s.target;
    if (!target) return "";
    if (s.expiry === "keep") return target.expires_at;
    return new Date(Date.now() + s.expiry * DAY).toISOString();
  }
  /** Whether an expiry choice fits under the 30-day cap of the link being edited. */
  expiryAllowed(choice: ExpiryChoice) {
    const target = this.state.target;
    if (choice === "keep" || !target) return true;
    return Date.now() + choice * DAY <= Date.parse(target.created_at) + 30 * DAY;
  }
  policy(): CreatePolicy | UpdatePolicy | null {
    const s = this.state, c = s.catalog;
    const creating = s.stage === "home";
    const selected = s.selection.mode === "individual" ? s.selection.message_ids.length > 0 && s.selection.message_ids.length <= 1000 : s.selection.mode === "from" ? !!s.selection.from_message_id : true;
    if (creating || s.replacing) {
      if (!c?.can_share || !c.complete || !c.snapshot_id || !c.snapshot_version || !c.expires_at || Date.parse(c.expires_at) <= Date.now() || !selected || (s.includeFuture && !c.can_include_future)) return null;
    }
    if (creating && c?.snapshot_id && c.snapshot_version) return {
      snapshot_id: c.snapshot_id, snapshot_version: c.snapshot_version, selection: s.selection,
      include_future: s.includeFuture, show_tools: s.showTools, open_at: s.openAt, expires_in_days: s.days,
    };
    const target = s.target; if (!target || target.status !== "active") return null;
    const expiry = Date.parse(this.expiresAt());
    if (!Number.isFinite(expiry) || expiry <= Date.now() || expiry > Date.parse(target.created_at) + 30 * DAY) return null;
    const update: UpdatePolicy = { expected_revision: target.revision };
    if (s.includeFuture !== target.include_future || (s.includeFuture && target.publication_status === "paused")) update.include_future = s.includeFuture;
    if (s.showTools !== target.show_tools) update.show_tools = s.showTools;
    const targetOpenAt: ShareOpenAt = target.open_at === "latest" ? "latest" : "start";
    if (s.openAt !== targetOpenAt) update.open_at = s.openAt;
    if (s.expiry !== "keep" && expiry !== Date.parse(target.expires_at)) update.expires_at = new Date(expiry).toISOString();
    if (s.replacing && c?.snapshot_id && c.snapshot_version) Object.assign(update, { snapshot_id: c.snapshot_id, snapshot_version: c.snapshot_version, selection: s.selection });
    else if (s.removed.length) update.remove_message_ids = s.removed;
    if (this.isWideningFor(update)) {
      if (!s.canWiden || s.removed.length) return null;
      update.expected_content_version = target.content_version;
    }
    return Object.keys(update).length > 1 ? update : null;
  }
  /** Why the main button is off, in one code the dialog says next to it; null when it is on (or busy). */
  blocker(): string | null {
    const s = this.state;
    if (s.busy) return null;
    if (s.stage === "home" || s.replacing) {
      const c = s.catalog;
      if (!c) return null;
      if (!c.complete) return "incomplete";
      if (c.expires_at && Date.parse(c.expires_at) <= Date.now()) return "stale";
      if (s.selection.mode === "individual" && !s.selection.message_ids.length) return "unselected";
      if (s.selection.mode === "from" && !s.selection.from_message_id) return "pick_from";
    }
    if (s.stage === "edit") {
      if (!s.target || s.target.status !== "active") return null;
      if (!this.policy()) return this.isWideningFor({ expected_revision: 0, show_tools: s.showTools, include_future: s.includeFuture }) && !s.canWiden ? "cannot_widen" : "unchanged";
    }
    const p = s.preview;
    if (p && (p.can_create === false || p.reason === "empty_after_filter")) return "empty";
    return null;
  }
  private isWideningFor(policy: UpdatePolicy) {
    const target = this.state.target;
    return !!policy.selection || (policy.show_tools === true && !target?.show_tools) || (policy.include_future === true && (!target?.include_future || target.publication_status === "paused")) || (!!policy.expires_at && !!target && Date.parse(policy.expires_at) > Date.parse(target.expires_at));
  }
  isWidening() { const p = this.policy(); return this.state.stage === "home" || (!!p && this.isWideningFor(p as UpdatePolicy)); }
  /** The link travels over HTTP: the dialog says so beside the button; pressing it is the owner's go-ahead. */
  insecureTransport() {
    return Boolean(this.state.site?.http) || this.state.requiresInsecureTransportAck || Boolean(this.state.preview?.requires_insecure_transport_ack);
  }
  requiresTransportAck() { return this.insecureTransport() && this.isWidening(); }
  canPreview() {
    const p = this.policy();
    return !this.state.busy && !!p && !("remove_message_ids" in p && p.remove_message_ids?.length);
  }
  async preview() {
    const policy = this.policy(); if (!policy || ("remove_message_ids" in policy && policy.remove_message_ids?.length)) return;
    await this.run(async () => {
      this.invalidate();
      const p = await this.client.preview(policy, this.state.target?.share_id); this.valid();
      this.prepared = { policy, fingerprint: JSON.stringify(policy) }; this.state.preview = p;
      this.applyTransportMeta(p);
    });
  }
  async morePreview() {
    const base = this.state.preview;
    if (this.dead || this.state.busy || this.state.loadingOlderPreview || !base?.next_cursor) return;
    this.state.loadingOlderPreview = true; this.state.error = null; const epoch = this.epoch; this.emit();
    try {
      const page = await this.client.previewPage(base.preview_id, base.next_cursor); this.valid();
      if (epoch !== this.epoch || this.state.preview !== base) return;
      if (page.preview_id !== base.preview_id || page.policy_version !== base.policy_version || page.expires_at !== base.expires_at || page.requires_insecure_transport_ack !== base.requires_insecure_transport_ack) { this.invalidate(); throw new ShareError("revision_conflict"); }
      // Preview pages arrive newest-batch-first (order=desc), so older batches prepend above the currently shown messages.
      this.state.preview = { ...base, ...page, messages: dedupeMessages([...page.messages, ...base.messages]) };
    } catch (e) {
      if (!this.dead && epoch === this.epoch) this.state.error = e instanceof ShareError ? e.code : "failure";
    } finally {
      if (!this.dead && epoch === this.epoch) { this.state.loadingOlderPreview = false; this.emit(); }
    }
  }
  canSave() { return !this.state.busy && !!this.policy() && !this.blocker(); }
  async save() {
    if (!this.canSave()) return;
    const policy = this.policy()!;
    const acknowledgement = this.requiresTransportAck() ? { insecure_transport: true as const } : undefined;
    const create = this.state.stage === "home";
    await this.run(async () => {
      if (create) {
        try {
          const result = await this.client.create(policy as CreatePolicy, acknowledgement, this.title()); this.valid();
          const url = validShareURL(result.public_url);
          if (!url) throw new ShareError("invalid_response");
          const made = sanitizeShare({ ...result.share, public_url: url });
          this.state.shares = [made, ...this.state.shares.filter((s) => s.share_id !== made.share_id)];
          this.state.createdID = made.share_id; this.state.creating = false; this.invalidate();
        } catch (e) {
          this.invalidate();
          if (e instanceof ShareError && e.code === "public_origin_unavailable") { this.state.blocked = e.code; void this.refreshSite(); return; }
          if (e instanceof ShareError && ["revision_conflict", "owner_enrollment_required", "manager_owner_unbound", "empty_after_filter", "conversation_cleared", "conversation_archived", "not_owner", "scope_changed", "source_unsupported", "source_incomplete", "source_limit", "node_outdated", "machine_offline", "mesh_machine_unsupported", "manager_unsupported", "insecure_transport_ack_required"].includes(e.code)) throw e;
          throw new ShareError("lost");
        }
      } else {
        const result = await this.client.update(this.state.target!.share_id, policy as UpdatePolicy, acknowledgement); this.valid();
        const updated = sanitizeShare(result.share);
        this.state.shares = this.state.shares.map((s) => (s.share_id === updated.share_id ? updated : s));
        Object.assign(this.state, { stage: "home", target: null, sealed: null, removed: [], replacing: false, expiry: "keep" });
        this.invalidate();
      }
    });
  }
  /** Stop sharing: the link stops working at once (the dialog asked first). */
  async revoke(share: ShareMetadata) {
    if (share.status !== "active") return;
    await this.run(async () => {
      const result = await this.client.revoke(share.share_id, share.revision); this.valid();
      if (result.share_id !== share.share_id || result.status !== "revoked" || result.revision !== share.revision + 1) throw new ShareError("invalid_response");
      const revoked = sanitizeShare({ ...share, status: "revoked", revision: result.revision });
      this.state.shares = this.state.shares.map((s) => (s.share_id === revoked.share_id ? revoked : s));
      if (this.state.target?.share_id === share.share_id) Object.assign(this.state, { stage: "home", target: null, sealed: null, removed: [] });
      if (this.state.createdID === share.share_id) this.state.createdID = null;
      this.invalidate();
    });
  }
}
