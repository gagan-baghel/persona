// The assistant's tracks and domain spaces (#13500, docs/assistant/health.md "Tracks and kinds", docs/web/web.md
// "Domain spaces"): a typed client for the track API, SPACE.md, a conversation's information categories and what each
// extension may read, and the list the sidebar's Spaces section shows. Every route here is the default manager's
// (`?space=` and the track routes name no manager, docs/assistant/managers.md "Clients"), as the health space's are.
import { api, ApiError, enc } from "./api";
import type { Session } from "./types";
import type { SupervisorProjectionTrackSupervisor } from "./supervisor-projection-wire";

import type { IconName } from "../ui/icons";
import { noteTrack, TracksUnsupported } from "./tracks-store";

export { listTracks, loadTracks, noteTrack, resetTracksForTest, TracksUnsupported, useTrack, useTracks, useTrackTitle } from "./tracks-store";

/** IDs stay plain strings in the existing presentation store. */
export type TrackSupervisor = Omit<SupervisorProjectionTrackSupervisor, "conversation_id"> & { conversation_id: string };

/** The built-in health space's slug: it keeps its own page and sidebar entry (/health), never a row under Spaces. */
export const HEALTH_TRACK = "health";
/** The sidebar group a kind lists its tracks under to appear in the Spaces section (TrackSidebar.group). */
export const SPACES_GROUP = "spaces";
/** The kind a new space defaults to. */
export const DEFAULT_KIND = "space";

/** The information categories (server/internal/assistant/track_registry.go infoCategories), in the order shown. */
export const INFO_CATEGORIES = ["health", "finance", "relationships", "emotion", "legal_id"] as const;
export type InfoCategory = (typeof INFO_CATEGORIES)[number];

export interface TrackRhythm {
  title: string;
  cron: string;
  tz?: string;
  prompt: string;
  topic_policy: string;
  enabled: boolean;
}

export interface TrackUsageRule {
  scene: string;
  category: string;
  rule: string;
}

export interface TrackSidebar {
  group?: string;
  order?: number;
  icon?: string;
}

/** assistantwire.TrackDispatchDefaults: space-scoped conversation dispatch defaults. */
export interface TrackDispatchDefaults {
  machine?: string;
  pool?: string;
  workdir?: string;
  host?: string;
  runtime?: string;
  channel?: string;
  launcher?: string;
  model?: string;
  effort?: string;
  speed?: string;
  capability?: string;
}

/** assistantwire.TrackKindConfig: what a track of a kind does. */
export interface TrackKindConfig {
  schema: number;
  template: string;
  user_instructions?: string;
  context: string;
  default_categories: string[];
  tag_focus: string[];
  rhythms: TrackRhythm[];
  attention: { push_cap: string; deep_default: string; enter_mode: string };
  supervision: string;
  usage: TrackUsageRule[];
  assembly: string;
  capture_target: boolean;
  channels: string[];
  sidebar: TrackSidebar;
  dispatch?: TrackDispatchDefaults | null;
}

/** assistantwire.Track: one track with its effective config. */
export interface Track {
  supervisor?: TrackSupervisor;
  slug: string;
  kind: string;
  title: string;
  icon: string;
  description: string;
  default_categories: string[];
  template: string;
  config: TrackKindConfig;
  builtin: boolean;
  archived: boolean;
  revision: number;
  /** Whether the hub allows updating this track's config_override.dispatch. Absent/false on older hubs. */
  dispatch_editable?: boolean;
}

/** assistantwire.TrackKind. `disabled`: why its tracks are left out ("schema", "invalid"). */
export interface TrackKind {
  slug: string;
  title: string;
  config: TrackKindConfig;
  builtin: boolean;
  revision: number;
  disabled?: string;
  warnings?: string[];
}

/** assistantwire.TrackCreate. */
export interface TrackCreate {
  slug: string;
  kind: string;
  title: string;
  icon: string;
  description: string;
  default_categories?: string[];
  template?: string;
}

/** assistantwire.TrackChange: the fields given change; `revision` is the one the change was made against. */
export interface TrackChange {
  revision: number;
  title?: string;
  icon?: string;
  description?: string;
  default_categories?: string[];
  archived?: boolean;
  config_override?: Record<string, unknown>;
}

/** GET / PUT /assistant/tracks/{slug}/space-md: the whole file, its digest, and the managed state block's text. */
export interface SpaceMd {
  content: string;
  digest: string;
  state: string;
}

/** assistantwire.ConversationCategories. */
export interface ConversationCategories {
  categories: string[];
  floor: string[];
  removed: string[];
}

/** assistantwire.ExtensionTrust: "owner" reads everything; "third_party" only the categories it was granted. */
export interface ExtensionTrust {
  extension?: string;
  trust: "owner" | "third_party";
  categories: string[];
}

// ---- the track API ----

export function createTrack(body: TrackCreate): Promise<Track> {
  return api<Track>("/assistant/tracks", { method: "POST", json: body });
}

export function changeTrack(slug: string, change: TrackChange): Promise<Track> {
  return api<Track>(`/assistant/tracks/${enc(slug)}`, { method: "PUT", json: change });
}

/** Assigns explicitly; removal uses DELETE with the established PUT fallback for older hubs. */
export async function setSpaceSupervisor(slug: string, conversationId: string): Promise<void> {
  const path = `/assistant/spaces/${enc(slug)}/supervisor`;
  if (conversationId) {
    await api(path, { method: "PUT", json: { conversation_id: conversationId } });
    return;
  }
  try {
    await api(path, { method: "DELETE" });
  } catch (error) {
    if (!(error instanceof ApiError) || error.status !== 405) throw error;
    await api(path, { method: "PUT", json: { conversation_id: "" } });
  }
}

/** A fresh read after assignment; unlike background refresh, failures stay visible to the caller. */
export async function refreshSpaceTrack(slug: string): Promise<void> {
  const response = await api<{ tracks?: Track[] }>("/assistant/tracks", { dedupe: false });
  if (!Array.isArray(response?.tracks)) throw new TracksUnsupported();
  const track = response.tracks.find((item) => item.slug === slug);
  if (!track) throw new TracksUnsupported();
  noteTrack(track);
}

/** The kinds a new track may be of: enabled ones (a disabled kind's tracks are left out). */
export async function listTrackKinds(): Promise<TrackKind[]> {
  const r = await api<{ kinds?: TrackKind[] }>("/assistant/track-kinds");
  return Array.isArray(r?.kinds) ? r.kinds : [];
}

export function readSpaceMd(slug: string): Promise<SpaceMd> {
  return api<SpaceMd>(`/assistant/tracks/${enc(slug)}/space-md`);
}

/** Writes SPACE.md's human area; `baseDigest` is the digest of the content the edit started from. */
export function writeSpaceMd(slug: string, content: string, baseDigest: string): Promise<SpaceMd> {
  return api<SpaceMd>(`/assistant/tracks/${enc(slug)}/space-md`, { method: "PUT", json: { content, base_digest: baseDigest } });
}

/** The space's conversations and the computer they run on (GET /assistant?space=<slug>). */
export function listSpaceConversations(slug: string): Promise<{ machine_id?: string; conversations?: Session[] }> {
  return api<{ machine_id?: string; conversations?: Session[] }>(`/assistant?space=${enc(slug)}`);
}

/** Starts a conversation in the space, as the health page starts one in its space. */
export function startSpaceConversation(slug: string, body: Record<string, unknown>) {
  return api<{ session: Session }>(`/assistant/conversations?space=${enc(slug)}`, { method: "POST", json: { ...body, space: slug } });
}

export function readConversationCategories(sid: string): Promise<ConversationCategories> {
  return api<ConversationCategories>(`/assistant/conversations/${enc(sid)}/categories`);
}

export function changeConversationCategories(sid: string, change: { add?: string[]; remove?: string[] }): Promise<ConversationCategories> {
  return api<ConversationCategories>(`/assistant/conversations/${enc(sid)}/categories`, { method: "PUT", json: change });
}

/** What every extension the user decided about may read (one with no row is a third party's with no grant); null from
 *  an assistant without grants. The scoped integration adapter keeps these operations for pre-roster hubs. */
export async function listExtensionTrust(): Promise<ExtensionTrust[] | null> {
  const r = await api<{ items?: ExtensionTrust[] }>("/assistant/extension-trust");
  return Array.isArray(r?.items) ? r.items : null;
}

export function setExtensionTrust(id: string, trust: ExtensionTrust): Promise<ExtensionTrust> {
  return api<ExtensionTrust>(`/assistant/extension-trust/${enc(id)}`, { method: "PUT", json: { trust: trust.trust, categories: trust.categories } });
}

/** An extension's trust as read from the list: no row is a third party's with no grant. */
export function trustOf(items: readonly ExtensionTrust[], id: string): ExtensionTrust {
  const row = items.find((x) => x.extension === id);
  return row ? { trust: row.trust === "owner" ? "owner" : "third_party", categories: [...(row.categories ?? [])] } : { trust: "third_party", categories: [] };
}

// ---- pure helpers ----

/** Mirrors proto.IsExternalLauncher / ExternalLauncherSource: external adapters are disallowed in Health dispatch. */
export function isExternalLauncher(name?: string, source?: string): boolean {
  if (source === "external") return true;
  return Boolean(name && /^persona_ext_[0-9a-f]{32}$/.test(name.trim()));
}

/** Whether a track's dispatch defaults carry any conversation execution field. */
export function hasTrackDispatch(dispatch?: TrackDispatchDefaults | null): boolean {
  if (!dispatch) return false;
  return Boolean(
    dispatch.launcher?.trim() ||
    dispatch.runtime?.trim() ||
    dispatch.channel?.trim() ||
    dispatch.model?.trim() ||
    dispatch.effort?.trim(),
  );
}

/** The tracks the sidebar's Spaces section lists: not archived, in the spaces group, the health space left out (it keeps
 *  its own entry). Ordered by the kind's sidebar order, then by title. */
export function sidebarSpaces(tracks: readonly Track[]): Track[] {
  return tracks
    .filter((x) => !x.archived && x.slug !== HEALTH_TRACK && x.config?.sidebar?.group === SPACES_GROUP)
    .sort((a, b) => (a.config.sidebar.order ?? 0) - (b.config.sidebar.order ?? 0) || a.title.localeCompare(b.title) || a.slug.localeCompare(b.slug));
}

/** The icons a space may take (design-system names, which the server checks as tokens: never a symbol's or a color). */
export const SPACE_ICONS: readonly IconName[] = ["layers", "book", "wallet", "home", "leaf", "car", "calendar", "star", "flag", "users", "music", "camera", "chart", "target", "smile", "sun"];

/** A track's icon as one the web draws: its own when it names one of the space icons, else its kind's, else layers. */
export function spaceIcon(track: Pick<Track, "icon" | "config"> | undefined): IconName {
  const own = track?.icon || track?.config?.sidebar?.icon || "";
  return (SPACE_ICONS as readonly string[]).includes(own) ? (own as IconName) : "layers";
}

const RESERVED = ["main", "health", "assistant", "guest", "spaces", "tracks"];

/** identity.ValidTrackSlug: a lowercase letter, then 1 to 31 lowercase letters, digits or dashes; no reserved name. */
export function validSlug(slug: string): boolean {
  return /^[a-z][a-z0-9-]{1,31}$/.test(slug) && !RESERVED.includes(slug);
}

/** Slugs the server takes but the web cannot open as a space's address (`/tracks/new` is the new space form). */
const PAGE_WORDS = ["new"];

/** Whether the new space form takes `slug`: valid for the server, and an address of its own here. */
export function formSlug(slug: string): boolean {
  return validSlug(slug) && !PAGE_WORDS.includes(slug);
}

/** A slug suggested from a title: its Latin letters and digits, dashes between words; a title with none of them (Chinese,
 *  Japanese) gets "space". A reserved or taken one gets a number. */
export function suggestSlug(title: string, taken: readonly string[] = []): string {
  let base = title
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^[^a-z]+/, "")
    .slice(0, 28)
    .replace(/-+$/, "");
  if (base.length < 2) base = "space";
  if (formSlug(base) && !taken.includes(base)) return base;
  for (let n = 2; n < 1000; n++) {
    const s = `${base}-${n}`;
    if (formSlug(s) && !taken.includes(s)) return s;
  }
  return base;
}

/** How a SPACE.md read or write failed, for the words the editor shows. */
export type SpaceMdError = "stale" | "managed" | "missing" | "offline" | "other";

export function spaceMdError(e: unknown): SpaceMdError {
  if (!(e instanceof ApiError)) return "other";
  if (e.status === 409) return "stale";
  if (e.status === 400) return "managed";
  if (e.status === 404) return "missing";
  if (e.status === 503) return "offline";
  return "other";
}
