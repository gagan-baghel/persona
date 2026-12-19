import { BASE, stripBase } from "../../lib/base";
import { resolveSettingsV2Route } from "../../lib/settings/compat-routes";
import { preserveSafeUi } from "../../lib/settings/safe-ui";
import { integrationHref } from "../../lib/settings-href";
import { decodeIntegrationsRoute, readIntegrationsAddress } from "../settings/integrations/compat/legacy-routes";
import { MODELS_VIEW_PARAM, requestedModelsPage } from "../settings/models-pages";

const STORAGE_KEY = `persona.settings.lastPage${BASE ? `:${BASE}` : ""}`;
const INTEGRATIONS = "/settings?tab=integrations";

export function hasExplicitDestination(path: string, search: string, hash: string): boolean {
  const query = new URLSearchParams(search);
  return (path !== "/settings" && path !== "/settings/") || query.has("tab") || query.has("page") || hash.length > 1;
}

function destination(pathname: string, search: string, picked: string | null, hash = "") {
  const route = resolveSettingsV2Route({ pathname, search, hash }, { fallbackToGeneral: false });
  if (!route) return null;
  const query = new URLSearchParams(search);
  if (route.category === "integrations") {
    query.delete("set");
    const { scope, view, filter } = readIntegrationsAddress(query.toString(), pathname, hash)?.route
      ?? decodeIntegrationsRoute("integrations", route.integrationSub ?? null, query);
    if (view.kind === "unavailable") return null;
    if (scope.kind === "owned" && scope.manager !== picked) return { href: INTEGRATIONS };
    if (view.kind === "source" && (query.has("code") || query.has("error"))) {
      return { href: integrationHref({ kind: "data-flow" }, undefined, filter) };
    }
    return { href: integrationHref(view, undefined, filter), scoped: view.kind !== "list" && view.kind !== "data-flow" };
  }

  const page = new URLSearchParams({ tab: route.category });
  const sub = query.get("page") ?? query.get("sub");
  if (route.category === "models") {
    const view = requestedModelsPage(search, hash, query.get("purpose"));
    if (view) page.set(MODELS_VIEW_PARAM, view);
  } else if (route.category === "hub" && (sub === "recovery" || route.anchor === "hub-recovery")) {
    page.set("sub", "recovery");
  } else if (route.category === "automation" && (sub === "admission" || route.anchor === "admission")) {
    page.set("sub", "admission");
  }
  return { href: `/settings?${page}` };
}

export function writeLastSettingsPage(loc: { path: string; search: string; hash: string }, picked: string | null) {
  const page = destination(loc.path, loc.search, picked, loc.hash);
  if (!page) return;
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify({ v: 1, href: page.href, manager: page.scoped ? picked : undefined }));
  } catch {}
}

export function clearLastSettingsPage() {
  try {
    localStorage.removeItem(STORAGE_KEY);
  } catch {}
}

export function restoredSettingsPage(loc: Pick<Location, "pathname" | "search" | "hash">, picked: string | null): URL | null {
  if (hasExplicitDestination(stripBase(loc.pathname), loc.search, loc.hash)) return null;
  let record: { v?: unknown; href?: unknown; manager?: unknown } | null;
  try {
    record = JSON.parse(localStorage.getItem(STORAGE_KEY) ?? "null");
  } catch {
    return null;
  }
  if (record?.v !== 1 || typeof record.href !== "string") return null;
  const { manager } = record;
  if (manager !== undefined && manager !== null && (typeof manager !== "string" || !manager)) return null;
  const parts = /^(\/settings\/?)(\?[^#]*)/.exec(record.href);
  if (!parts) return null;
  const page = destination(parts[1]!, parts[2]!, picked);
  if (!page || (page.scoped && manager === undefined)) return null;
  const href = page.scoped && manager !== picked ? INTEGRATIONS : page.href;
  return new URL(BASE + preserveSafeUi(href, { href: location.href, search: loc.search }), location.href);
}
