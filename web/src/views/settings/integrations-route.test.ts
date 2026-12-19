import { describe, expect, it } from "vitest";
import { isLegacyIntegrationTab } from "../../lib/deep-links";
import { integrationHref, integrationManager, integrationQuery, isIntegrationDetailRoute, type IntegrationView } from "../../lib/settings-href";
import { readIntegrationsAddress } from "./integrations/compat/legacy-routes";

const state = ' {"p":"source","id":"a%20b/%2F@x"} ';
const prefill = ' {"setting":"100% + a/b"} ';
const current = { kind: "current" };
const work = { kind: "owned", manager: "work" };
const read = (url: string) => {
  const { search, pathname, hash } = new URL(url, "https://example.com");
  return readIntegrationsAddress(search, pathname, hash)?.route;
};

describe("the Integrations address", () => {
  it("leaves unrelated Settings categories to the host", () => {
    expect(["channels", "connectors", "extensions", "sources"].every(isLegacyIntegrationTab)).toBe(true);
    expect(read("/settings?tab=managers&manager=work")).toBeUndefined();
  });

  it.each([
    "/settings?tab=integrations&manager=work&integration=ext:tools",
    "/settings?tab=integrations&integration=extension:tools@work",
    "/settings?tab=integrations&integration=ext:tools@work&manager=work",
    "/settings/extensions/tools@work",
    "/settings/extensions@work/tools",
    "/settings?tab=plugins&plugin=tools@work",
  ])("reads the same assistant and extension from %s", (url) => {
    expect(read(url)).toEqual({ scope: work, view: { kind: "extension", id: "tools" }, filter: "all" });
  });

  it.each([
    "/settings?tab=integrations&manager=home&integration=ext:tools@work",
    "/settings?tab=integrations&manager=home&manager=work&integration=ext:tools",
    "/settings?tab=integrations&manager=home&integration=-sources@work/x",
    "/settings?tab=sources&manager=home&state=@work/x",
    "/settings/integrations@home/ext:tools@work",
    "/settings/sources@work/x?manager=home",
    "/settings/extensions@work/tools?manager=home",
    "/settings?tab=extensions&manager=home&extension=-channels/chat@work",
    "/settings?tab=integrations&manager=home&integration=-sources:rules@work",
    "/settings?tab=integrations&manager=home&integration=-sources@work&flow=rules",
    "/settings?tab=integrations&manager=home&integration=-sent@work",
  ])("rejects conflicting assistant claims in %s", (url) => {
    expect(read(url)).toEqual({ scope: current, view: { kind: "unavailable" }, filter: "all" });
  });

  it("distinguishes the current assistant from an exact ID spelled current", () => {
    expect(read("/settings?tab=integrations")?.scope).toEqual(current);
    expect(read("/settings?tab=integrations&manager=current")?.scope).toEqual({ kind: "owned", manager: "current" });
  });

  it("accepts an integration hint only for the same legacy page and checks its owner", () => {
    const legacy = "/settings?tab=connectors&connector=github";
    expect(read(legacy + "&integration=builtin:github@work")).toMatchObject({ scope: work, view: { kind: "builtin", id: "github" } });
    expect(read(legacy + "&integration=builtin:lark@work")).toMatchObject({ scope: current, view: { kind: "connector", id: "github" } });
    expect(read(legacy + "&integration=builtin:github@work&manager=home")?.view.kind).toBe("unavailable");
  });

  it.each([
    "/settings?tab=sources&manager=work&state=" + encodeURIComponent(state),
    "/settings/sources@work/" + encodeURIComponent(state),
    "/settings/sources/" + encodeURIComponent(state) + "?manager=work",
    "/settings?tab=sources&state=" + encodeURIComponent("@work/" + state),
    "/settings/integrations/-sources@work/" + encodeURIComponent(state),
    "/settings/integrations@work/-sources/" + encodeURIComponent(state),
    "/settings?tab=integrations&integration=" + encodeURIComponent("-sources@work/" + encodeURIComponent(state)),
    "/settings?tab=integrations&manager=work&integration=" + encodeURIComponent("-sources/" + state),
  ])("keeps source state opaque in %s", (url) => {
    expect(read(url)).toEqual({ scope: work, view: { kind: "source", state }, filter: "all" });
  });

  it("preserves slashes in a path-based source state and distinguishes an empty state", () => {
    expect(read("/settings/sources@work/%252F/+")?.view).toEqual({ kind: "source", state: "%2F/+" });
    expect(read("/settings/sources@work/a/")?.view).toEqual({ kind: "source", state: "a/" });
    expect(read("/settings?tab=sources&state=")?.view).toEqual({ kind: "data-flow" });
  });

  it.each([
    ["?tab=connectors#lark", { kind: "builtin", id: "lark" }],
    ["?tab=integrations#sent", { kind: "sent" }],
    ["?tab=integrations&integration=-sources#inbox-todo-forward", { kind: "data-flow", tab: "rules" }],
  ])("resolves the anchor in %s", (url, view) => {
    expect(read(`/settings${url}`)?.view).toEqual(view);
  });

  it("distinguishes full-width Data Flow from a source detail and decodes Data Flow sub-pages", () => {
    expect(read("/settings?tab=sources&manager=work")?.view).toEqual({ kind: "data-flow" });
    expect(read("/settings/sources/")?.view).toEqual({ kind: "data-flow" });
    expect(read("/settings?tab=integrations&integration=-sources&flow=rules")).toEqual({
      scope: current,
      view: { kind: "data-flow", tab: "rules" },
      filter: "all",
    });
    expect(read("/settings?tab=integrations&integration=-sources:rules@work")).toEqual({
      scope: work,
      view: { kind: "data-flow", tab: "rules" },
      filter: "all",
    });
    expect(read("/settings/integrations@work/-sources:rules")).toEqual({
      scope: work,
      view: { kind: "data-flow", tab: "rules" },
      filter: "all",
    });
    expect(read("/settings?tab=sources&manager=work&flow=sources")).toEqual({
      scope: work,
      view: { kind: "data-flow", tab: "sources" },
      filter: "all",
    });
    expect(read("/settings?tab=integrations&integration=-sent@work")).toEqual({
      scope: work,
      view: { kind: "sent" },
      filter: "all",
    });
    expect(isIntegrationDetailRoute({ kind: "data-flow" })).toBe(false);
    expect(isIntegrationDetailRoute({ kind: "data-flow", tab: "rules" })).toBe(false);
    expect(isIntegrationDetailRoute({ kind: "source", state })).toBe(true);
  });

  const views: IntegrationView[] = [
    { kind: "list" }, { kind: "extension", id: "tools" }, { kind: "page", id: "tools", ui: "status" },
    { kind: "builtin", id: "mail" }, { kind: "builtin", id: "lark" }, { kind: "builtin", id: "feishu-bot" },
    { kind: "builtin_module", id: "execution-pools" },
    { kind: "builtin", id: "github" }, { kind: "builtin", id: "apps" }, { kind: "channel", id: "feishu" },
    { kind: "connector", id: "larkcli" }, { kind: "catalog" }, { kind: "markets" }, { kind: "item", market: "public", id: "tools" },
    { kind: "data-flow" }, { kind: "data-flow", tab: "overview" }, { kind: "data-flow", tab: "rules" }, { kind: "data-flow", tab: "sources" },
    { kind: "source", state }, { kind: "sent" },
  ];
  it.each(views)("round-trips $kind through the unified Settings address with its filter and prefill", (view) => {
    const route = { scope: { kind: "owned", manager: "work" } as const, view: { ...view, prefill }, filter: "tools" as const };
    expect(read(`/settings?${integrationQuery(route)}`)).toEqual(route);
  });

  it("writes shareable object addresses that both versions can read", () => {
    const route = read("/settings?tab=integrations&manager=work&integration=ext:tools")!;
    const query = new URL(integrationHref(route.view, integrationManager(route.scope)), "https://example.com").searchParams;
    expect(query.get("manager")).toBe("work");
    expect(query.get("integration")).toBe("ext:tools@work");
    const list = read("/settings?tab=integrations&manager=work")!;
    const listQuery = new URL(integrationHref(list.view, integrationManager(list.scope)), "https://example.com").searchParams;
    expect(listQuery.get("manager")).toBe("work");
    expect(listQuery.has("integration")).toBe(false);
  });
});
