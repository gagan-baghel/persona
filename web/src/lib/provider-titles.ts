// First-screen provider/launcher display-title lookup split out of provider-names.ts so the hub /model-config cache
// and React hook stay off the startup bundle.
import { isTraeCli, normalizeTraeCliName } from "./agent-kind";
import { lookupDriver, normalizeDriverKey } from "./driver-store";
import type { DriverDescriptorWire } from "./types";

/** Anything with a startup ID and maybe a display name: a `Launcher` (GET /machines/{mid}/launchers), a `ProviderView`
 *  (GET /launchers), a preset's add result. */
export interface Named {
  name: string;
  display_name?: string;
  driver?: DriverDescriptorWire;
}

const BUILTIN_TITLES: Record<string, string> = {
  claude: "Claude Code",
  codex: "Codex",
  "claude-desktop": "Claude Desktop",
  "codex-app": "Codex App",
  agy: "Antigravity CLI",
  omp: "Oh My Pi",
  cursor: "Cursor",
  gemini: "Gemini CLI",
};

export const shownProviderName = (l: Named) => l.display_name?.trim() ?? "";

function descriptorMatchesName(desc: DriverDescriptorWire | undefined, name: string): boolean {
  const want = normalizeDriverKey(name);
  if (!want || !desc) return false;
  const ids = [desc.family, desc.runtime_id, ...(desc.aliases ?? [])];
  return ids.some((id) => normalizeDriverKey(id) === want);
}

export function canonicalProviderTitle(l: Named): string | undefined {
  const builtin = Object.hasOwn(BUILTIN_TITLES, l.name) ? BUILTIN_TITLES[l.name] : undefined;
  const desc = l.driver ?? lookupDriver(l.name);
  const descName = descriptorMatchesName(desc, l.name) ? desc?.display_name?.trim() || undefined : undefined;
  return l.driver ? (descName ?? builtin) : (builtin ?? descName);
}

/** The name to show first: the display name, else a live descriptor / built-in product name, else the startup ID. */
export function providerTitle(l: Named): string {
  const d = shownProviderName(l);
  if (isTraeCli(l.name)) return normalizeTraeCliName(d || l.name);
  const canonical = canonicalProviderTitle(l);
  if (d) {
    const lower = d.toLowerCase();
    if (lower !== l.name.toLowerCase() && (!canonical || lower !== canonical.toLowerCase())) return d;
  }
  return canonical ?? (d || l.name);
}

/** The launcher with startup ID `name` in `list`, as a `Named`; one that is not in it stands for itself. */
export function namedLauncher(name: string, list: readonly Named[] | null | undefined): Named {
  return list?.find((l) => l.name === name) ?? { name };
}

/** The title of the launcher with startup ID `name`, looked up in `list` (the ID itself when it is not there). */
export function launcherTitle(name: string, list: readonly Named[] | null | undefined): string {
  return providerTitle(namedLauncher(name, list));
}
