// The four independent dimensions of a pick (four-dimension model picker): engine (the runtime that runs the agent), channel
// (where its model is served: the runtime's own sign-in, a managed gateway such as a Persona-managed provider, a
// computer's own launcher), model and thinking effort. The hub's launchers and picker providers each stand for one
// engine × channel pair; this splits them so the engine column only ever lists real runtimes and every gateway,
// managed launcher or computer launcher lands in the channel column.
//
// Pure and catalog-free on purpose: it works from what every picker already has (a provider's explicit runtime and
// channel when the hub declared them, else its engine and name), so the chat, New Agent, Settings presets and task
// fields share one rule. Compatibility is the pairs that exist: a channel the chosen engine has no launcher on is
// offered greyed with why, never hidden and never pickable.
import { t } from "../i18n";
import { agentId, agentName } from "./agent-kind";
import { runtimeLabel } from "./execution";
import { isExecutionProviderId } from "./execution-id";

/** One launcher or picker provider, as much of it as the axes need. */
export interface AxisSource {
  id: string;
  name: string;
  /** The engine it runs (AgentMark id or raw agent string). */
  engine?: string;
  /** Hub-declared dimensions (execution catalog routes). */
  runtime?: string;
  channel?: string;
  /** Why it can't be picked here (a failed check, out of scope): carried to its channel option. */
  unavailable?: string;
  /** A direct API connection (the hub calls the model itself, no CLI): its own channel, labelled as one, never a
   *  second channel of the same name beside the gateway's CLI launcher. */
  direct?: boolean;
}

/** Native channel id shared by every runtime's own sign-in: one "Native sign-in" option in the channel column. */
export const NATIVE_CHANNEL = "native";

/** The runtime product words a gateway launcher's name repeats ("RelayGate Codex", "Antigravity (RelayGate)"). */
const RUNTIME_WORDS = ["claude code", "claude", "codex cli", "codex", "antigravity cli", "antigravity", "agy", "gemini cli", "gemini", "opencode", "cursor", "oh my pi", "omp", "pi"];

/** A launcher id that names a direct API connection by convention ("relaygate_api"). */
const DIRECT_SUFFIX = /[_\s-]api$/i;

/** The engine a source runs: its declared runtime, else its engine folded to a runtime id (direct APIs stay "api"). */
export function sourceRuntime(s: AxisSource): string {
  if (!s.runtime && !s.engine && s.direct) return "api";
  return agentId(s.runtime || s.engine || "");
}

/** The words of a gateway's name without the runtime it repeats, so one gateway serving several runtimes is one
 *  channel ("RelayGate Codex" and "Antigravity (RelayGate)" are both RelayGate). */
function gatewayName(name: string): string {
  let out = ` ${name} `;
  for (const w of RUNTIME_WORDS) out = out.replace(new RegExp(`[\\s(\\[]${w.replace(/\s/g, "\\s+")}[\\s)\\]]`, "gi"), " ");
  return out.replace(/[()[\]]/g, " ").replace(/\s+/g, " ").trim().replace(/^[·:\-–—/|\s]+|[·:\-–—/|\s]+$/g, "");
}

const channelKey = (label: string) => label.toLowerCase().replace(/[^a-z0-9\u00c0-\uffff]/g, "");

/** A runtime's own launcher: named as the runtime (or a known alias of it) with no channel of its own. */
function isNativeSource(s: AxisSource, runtime: string): boolean {
  if (runtime === "api" || isDirectSource(s)) return false;
  if (s.channel) return s.channel === `native:${runtime}` || s.channel.startsWith("native:");
  const id = s.id.trim().toLowerCase();
  return agentId(id) === runtime && !/[_\s]/.test(s.id) && (id === runtime || agentId(id) !== id);
}

/** A direct API connection: declared by its caller, else named so by convention. Never a hub-declared route. */
function isDirectSource(s: AxisSource): boolean {
  return Boolean(s.direct) || (!isExecutionProviderId(s.id) && DIRECT_SUFFIX.test(s.id.trim()));
}

export interface AxisEntry {
  /** The source (provider or launcher) id. */
  id: string;
  runtime: string;
  channel: string;
  unavailable?: string;
  /** Another source of the same engine × channel (a hub-declared `execution:<channel>:<runtime>` route beside the
   *  launcher that already serves it): it maps to the same options, but the pair's primary source is the one chosen. */
  alias?: boolean;
}

export interface AxisOption {
  id: string;
  label: string;
  /** Greyed: can't be chosen with the other dimensions picked now. */
  disabled?: boolean;
  /** One short sentence why it is greyed. */
  reason?: string;
  /** Greyed but still choosable to see its models off and how to fix it (every route of it can't start here). */
  muted?: boolean;
}

export interface RouteAxes {
  entries: AxisEntry[];
  runtimes: AxisOption[];
  channels: (AxisOption & { runtimes: string[] })[];
}

/** The engine name people read: the product's own name, else the agent's. */
export function runtimeName(runtime: string): string {
  if (runtime === "api") return t("ui-modelpanel.direct_api");
  const known = runtimeLabel(runtime);
  return known && known !== runtime ? known : agentName(runtime);
}

/** Splits sources into the two route dimensions. A source whose name is a gateway never becomes an engine: the engine
 *  is always the runtime it runs. A hub-declared route (`execution:<channel>:<runtime>`) of an engine × channel a
 *  launcher already serves is the same route, not a channel of its own; a direct API connection is its own channel,
 *  labelled as one; and no two channels ever read the same. */
export function routeAxes(sources: readonly AxisSource[]): RouteAxes {
  const entries: AxisEntry[] = [];
  const runtimes: AxisOption[] = [];
  const channels: (AxisOption & { runtimes: string[] })[] = [];
  // engine × channel → the index of its primary entry; the direct API channels; each channel's first source
  const primary = new Map<string, number>();
  const direct = new Set<string>();
  const firstSource = new Map<string, string>();
  // the source a pair keeps: one that can start over one that can't, a launcher over a hub-declared route
  const rank = (e: AxisEntry) => (e.unavailable ? 2 : 0) + (isExecutionProviderId(e.id) ? 1 : 0);
  for (const s of sources) {
    const runtime = sourceRuntime(s);
    if (!runtime) continue;
    let channel: string;
    let label: string;
    if (isNativeSource(s, runtime)) {
      channel = NATIVE_CHANNEL;
      label = t("ui-modelpanel.axis_native");
    } else if (isDirectSource(s)) {
      const strippedName = s.name.trim().replace(DIRECT_SUFFIX, "");
      const strippedId = s.id.trim().replace(DIRECT_SUFFIX, "");
      const base = runtime === "api"
        ? strippedName || strippedId || s.name
        : gatewayName(strippedName) || gatewayName(strippedId) || s.name;
      channel = `gw:${channelKey(base) || s.id}:api`;
      label = t("ui-modelpanel.axis_direct_api", { name: base });
      direct.add(channel);
    } else {
      label = gatewayName(s.name) || s.name;
      channel = `gw:${channelKey(label) || s.id}`;
    }
    const entry: AxisEntry = { id: s.id, runtime, channel, ...(s.unavailable ? { unavailable: s.unavailable } : {}) };
    let pair = `${runtime}\n${channel}`;
    const held = primary.get(pair);
    if (held !== undefined) {
      if (isExecutionProviderId(s.id) || isExecutionProviderId(entries[held].id)) {
        // the same engine × channel twice (a launcher and the hub's route for it): one option, the better source chosen
        if (rank(entry) < rank(entries[held])) {
          entries[held].alias = true;
          primary.set(pair, entries.length);
        } else entry.alias = true;
      } else {
        // two launchers of one runtime on one channel name stay apart: each is its own channel, told apart below
        channel = `gw:${s.id}`;
        label = s.name;
        entry.channel = channel;
        pair = `${runtime}\n${channel}`;
      }
    }
    if (!entry.alias && !primary.has(pair)) primary.set(pair, entries.length);
    entries.push(entry);
    if (!runtimes.some((r) => r.id === runtime)) runtimes.push({ id: runtime, label: runtimeName(runtime) });
    const c = channels.find((x) => x.id === channel);
    if (c) {
      if (!c.runtimes.includes(runtime)) c.runtimes.push(runtime);
      // the gateway's own spelling ("RelayGate") over a launcher id's ("relaygate")
      if (c.id !== NATIVE_CHANNEL && label !== label.toLowerCase() && c.label === c.label.toLowerCase()) c.label = label;
    } else {
      channels.push({ id: channel, label, runtimes: [runtime] });
      firstSource.set(channel, s.id);
    }
  }
  // a direct API channel reads as its gateway does ("RelayGate (Direct API)" beside "RelayGate")
  for (const c of channels) {
    const gateway = direct.has(c.id) ? channels.find((x) => x.id === c.id.replace(/:api$/, "")) : undefined;
    if (gateway) c.label = t("ui-modelpanel.axis_direct_api", { name: gateway.label });
  }
  // no two channels read the same: a later one says which launcher it is
  const seen = new Set<string>();
  for (const c of channels) {
    const key = c.label.trim().toLowerCase();
    if (seen.has(key)) c.label = `${c.label} (${firstSource.get(c.id) ?? c.id.replace(/^gw:/, "")})`;
    seen.add(c.label.trim().toLowerCase());
  }
  // the native sign-in first, then gateways in the order they came
  channels.sort((a, b) => Number(b.id === NATIVE_CHANNEL) - Number(a.id === NATIVE_CHANNEL));
  return { entries, runtimes, channels };
}

/** The entry of a source id. */
export const entryOf = (axes: RouteAxes, id: string | undefined) => (id ? axes.entries.find((e) => e.id === id) : undefined);

/** The options with what the current engine and channel allow: a channel the engine has no route on is greyed and says
 *  which engines it serves; an engine stays selectable (it is the leading dimension: choosing it moves to a channel it
 *  runs on) but says when the current channel doesn't serve it; an engine or channel whose every route can't start here
 *  is greyed with that route's reason. */
export function axisChoices(axes: RouteAxes, sel: { runtime?: string; channel?: string }): { runtimes: AxisOption[]; channels: AxisOption[] } {
  const runtimes = axes.runtimes.map((r): AxisOption => {
    const own = axes.entries.filter((e) => e.runtime === r.id);
    if (own.length && own.every((e) => e.unavailable)) return { ...r, muted: true, reason: own[0].unavailable };
    if (sel.channel && !own.some((e) => e.channel === sel.channel)) return { ...r, reason: t("ui-modelpanel.axis_runtime_other_channel") };
    return r;
  });
  const channels = axes.channels.map((c): AxisOption => {
    const { runtimes: served, ...rest } = c;
    if (sel.runtime && !served.includes(sel.runtime)) {
      return { ...rest, disabled: true, reason: t("ui-modelpanel.axis_channel_not_runtime", { runtimes: served.map(runtimeName).join(" / ") }) };
    }
    const pair = axes.entries.find((e) => !e.alias && e.channel === c.id && (!sel.runtime || e.runtime === sel.runtime));
    if (pair?.unavailable) return { ...rest, muted: true, reason: pair.unavailable };
    return rest;
  });
  return { runtimes, channels };
}

/** The source for an engine and channel: that pair, else (a new engine) the engine's native sign-in, else its first
 *  route that can start, else its first. */
export function sourceFor(axes: RouteAxes, runtime: string, channel?: string): string | undefined {
  const own = axes.entries.filter((e) => e.runtime === runtime && !e.alias);
  return (
    own.find((e) => e.channel === channel)?.id ??
    own.find((e) => e.channel === NATIVE_CHANNEL && !e.unavailable)?.id ??
    own.find((e) => !e.unavailable)?.id ??
    own[0]?.id
  );
}

/** The source chosen for exactly this engine × channel (its primary, never a hub route the launcher stands for). */
export function pairSource(axes: RouteAxes, runtime: string | undefined, channel: string): string | undefined {
  return runtime ? axes.entries.find((e) => !e.alias && e.runtime === runtime && e.channel === channel)?.id : undefined;
}

/** The engine · channel words of a source, for summaries ("Codex · RelayGate"). */
export function routeWords(axes: RouteAxes, id: string | undefined): string {
  const e = entryOf(axes, id);
  if (!e) return "";
  return [runtimeName(e.runtime), axes.channels.find((c) => c.id === e.channel)?.label].filter(Boolean).join(" · ");
}

/** The efforts listed in canonical order, each greyed when the model doesn't take it. */
export function effortChoicesFor(all: readonly string[], model: readonly string[] | undefined): AxisOption[] {
  return all.map((e) => (model && !model.includes(e) ? { id: e, label: e, disabled: true, reason: t("ui-modelpanel.axis_effort_not_model") } : { id: e, label: e }));
}
