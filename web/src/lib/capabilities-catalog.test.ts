// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import fixture from "../../../spec/fixtures/capabilities-catalog/views.json";
import { initI18n } from "../i18n";
import { setPairedToken } from "./api";
import {
  decodeCapabilitiesCatalog, decodeCapabilityDetail, readCapabilitiesCatalog, readCapabilityDetail,
  supportsCapabilitiesCatalog,
} from "./capabilities-catalog";
import { chooseManager, MANAGER_HEADER, resetManagerChoice } from "./manager-choice";
import { setRoster, type ManagerList } from "./managers";
import { AssistantScopeUnverified, bindScopedAssistant, ownedAssistant } from "./scoped-assistant-api";

const roster: ManagerList = {
  default: "assistant",
  managers: [
    { id: "assistant", name: "Home", online: true, capabilities_catalog_v1: true, integrations_projection_v1: true },
    { id: "work", name: "Work", online: true, integrations_projection_v1: true },
    { id: "legacy", name: "Legacy", online: true },
  ],
};

const catalogClient = (manager: string) => bindScopedAssistant(ownedAssistant(manager), { kind: "capabilities", id: "" });
const detailClient = (manager: string, kind: string, id: string) => bindScopedAssistant(ownedAssistant(manager), { kind, id });

beforeEach(async () => {
  await initI18n("en");
  setPairedToken("test-credential");
  resetManagerChoice();
  setRoster(structuredClone(roster));
});

afterEach(() => {
  setRoster(null);
  resetManagerChoice();
  vi.unstubAllGlobals();
});

it("negotiates capabilities_catalog_v1 strictly for the exact target manager", () => {
  expect(supportsCapabilitiesCatalog(roster, "assistant")).toBe(true);
  expect(supportsCapabilitiesCatalog(roster, "work")).toBe(false);
  expect(supportsCapabilitiesCatalog(roster, "legacy")).toBe(false);
  expect(supportsCapabilitiesCatalog(null, "assistant")).toBe(false);
});

it("decodes shared fixture catalog and detail without dropping custom categories or switched-off built-ins", () => {
  const catalogRaw = fixture.cases[0]!.expected.catalog;
  const decoded = decodeCapabilitiesCatalog(catalogRaw, "m-example");
  expect(decoded.total).toBe(2);
  expect(decoded.categories.find((c) => c.id === "study-notes")).toEqual({
    id: "study-notes",
    label: "Study notes",
    order: 9,
    count: 1,
  });
  expect(decoded.items.map((it) => `${it.ref.kind}:${it.ref.id}`)).toEqual([
    "extension:example-notes",
    "builtin_module:execution-pools",
  ]);
  expect(decoded.items[1]!.module_lifecycle?.enabled).toBe(false);

  const detailRaw = fixture.cases[1]!.expected.detail;
  const detail = decodeCapabilityDetail(detailRaw, "m-example", "builtin_module", "execution-pools");
  expect(detail.item.availability.state).toBe("module_off");
  expect(detail.item.module_lifecycle?.reason).toBe("Execution pools are switched off.");
  expect(detail.sections).toEqual([]);
});

it("tolerates unknown kind, origin, tier, state, reason, and custom category slugs without discarding the catalog", () => {
  const decoded = decodeCapabilitiesCatalog({
    categories: [
      { id: "custom-ops", label: "Custom Ops", order: 2, count: 1, icon: "future_plasma_icon" },
      { id: "channels", label: "Channels", order: 0, count: 0, icon: "channels" },
    ],
    items: [
      {
        ref: { manager: "assistant", kind: "future_widget", id: "alpha" },
        name: "Alpha Widget",
        origin: "future_origin",
        categories: ["custom-ops", "custom-ops", "brand_new_slug"],
        tier: "experimental_tier",
        availability: { state: "future_state", reason: "future_reason" },
      },
    ],
    total: 1,
  }, "assistant");

  expect(decoded.categories.map((c) => c.id)).toEqual(["channels", "custom-ops"]);
  expect(decoded.items).toHaveLength(1);
  expect(decoded.items[0]).toMatchObject({
    ref: { manager: "assistant", kind: "future_widget", id: "alpha" },
    name: "Alpha Widget",
    origin: "future_origin",
    categories: ["custom-ops", "brand_new_slug"],
    tier: "experimental_tier",
    availability: { state: "future_state", reason: "future_reason" },
  });
});

it("rejects foreign-manager items and sections with AssistantScopeUnverified", () => {
  expect(() => decodeCapabilitiesCatalog({
    categories: [],
    items: [{
      ref: { manager: "work", kind: "builtin_module", id: "briefing" },
      name: "Daily briefing",
      origin: "builtin_module",
      categories: ["apps"],
      tier: "featured",
      availability: { state: "available" },
    }],
    total: 1,
  }, "assistant")).toThrow(AssistantScopeUnverified);

  expect(() => decodeCapabilityDetail({
    item: {
      ref: { manager: "assistant", kind: "extension", id: "notes" },
      name: "Notes",
      origin: "installed_extension",
      categories: ["data"],
      tier: "featured",
      availability: { state: "available" },
    },
    sections: [{
      kind: "connection",
      ref: { manager: "work", kind: "connector", id: "notes" },
      availability: { state: "available" },
      edit: "settings",
    }],
  }, "assistant", "extension", "notes")).toThrow(AssistantScopeUnverified);
});

it("sends X-Persona-Manager and requested lang and isolates equal ids across managers", async () => {
  await initI18n("ja");
  chooseManager("work");
  const seen: { url: string; manager: string | null }[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const manager = new Headers(init?.headers).get(MANAGER_HEADER);
    seen.push({ url, manager });
    if (url.includes("/capabilities/builtin_module/briefing")) {
      return Response.json({
        item: {
          ref: { manager, kind: "builtin_module", id: "briefing" },
          name: `Briefing (${manager})`,
          origin: "builtin_module",
          categories: ["apps"],
          tier: "featured",
          availability: { state: "available" },
        },
        sections: [],
      });
    }
    return Response.json({
      categories: [{ id: "apps", label: "アプリ", order: 0, count: 1, icon: "byApp" }],
      items: [{
        ref: { manager, kind: "builtin_module", id: "briefing" },
        name: `Briefing (${manager})`,
        origin: "builtin_module",
        categories: ["apps"],
        tier: "featured",
        availability: { state: "available" },
      }],
      total: 1,
    });
  }));

  const [homeCatalog, workDetail] = await Promise.all([
    readCapabilitiesCatalog(catalogClient("assistant")),
    readCapabilityDetail(detailClient("work", "builtin_module", "briefing"), "builtin_module", "briefing"),
  ]);
  expect(homeCatalog.items[0]!.ref.manager).toBe("assistant");
  expect(workDetail.item.ref.manager).toBe("work");
  expect(seen).toEqual([
    { url: "/api/v1/assistant/capabilities?lang=ja", manager: "assistant" },
    { url: "/api/v1/assistant/capabilities/builtin_module/briefing?lang=ja", manager: "work" },
  ]);
});
