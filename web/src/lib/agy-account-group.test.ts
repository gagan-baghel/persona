import { expect, it } from "vitest";
import { agyBindings, agyProduct, agySpecAccount, isAgyAccount, isAgyProvider } from "./agy-account-group";
import { executionProviderId } from "./execution-id";
import { choiceCarries } from "./new-agent-panel";
import { modelFirstView } from "./model-first";
import { launcherSearch } from "./launcher-column";
import { modelQuotaReason } from "./quota";
import { engineChoices } from "./model-panel";

const providers = ["agy", "agy@work", "agy@personal"].map(id => ({
  id, name: id, engine: "agy", models: [{ id: "gemini", name: "Gemini", efforts: [] }],
}));

it("groups only native account keys and leaves advanced route keys intact", () => {
  const route = { ...providers[0], id: executionProviderId("shell:agy@work", "agy") };
  const product = agyProduct([...providers, route], "agy@work");
  expect(product.products).toEqual([providers[1], route]);
  expect(product.accounts).toEqual(providers);
  expect(isAgyAccount("agy@")).toBe(false);
  expect(isAgyAccount("agy-other")).toBe(false);
  expect(isAgyProvider(route.id)).toBe(true);
  expect(isAgyProvider(executionProviderId("gateway", "agy"))).toBe(false);
});

it("marks the first and all later bindings as a single identity", () => {
  const bindings = agyBindings([{ launcher: "agy" }, { launcher: "agy@work", duplicate_of: "agy" }, { launcher: "agy@personal", duplicate_of: "agy" }]);
  expect(bindings.count(providers)).toBe(1);
  expect(bindings.related("agy")).toEqual(["agy@work", "agy@personal"]);
  expect(bindings.related("agy@work")).toEqual(["agy", "agy@personal"]);
});

it.each(["agy", "agy@work"])("never carries %s across computers with matching launchers", launcher => {
  expect(choiceCarries({ launcher, model: "gemini", effort: "" }, [{ name: launcher, agent: "agy" }])).toBe(false);
});

it("distinguishes a machine-local account from a managed channel using the same runtime", () => {
  expect(agySpecAccount({ channel: "native:agy" })).toBe("agy");
  expect(agySpecAccount({ runtime: "agy" })).toBe("");
  const choice = { launcher: "", runtime: "agy", model: "gemini", effort: "" };
  expect(choiceCarries({ ...choice, channel: "shell:agy@work" }, [])).toBe(false);
  expect(choiceCarries({ ...choice, channel: "gateway" }, [])).toBe(true);
});

it.each(["neon", "Business", "agy@work"])("selects the matching account and keeps its alternatives for %s", query => {
  const input = {
    providers: providers.map((provider, index) => ({ ...provider, typable: true,
      name: index === 1 ? "Business" : provider.name,
      models: [{ ...provider.models[0], aliases: index === 1 ? ["neon"] : [] }] })),
    state: { current: null, recommended: [] }, query, favorites: [], recent: [], overrides: {}, openFamilies: new Set<string>(),
  };
  for (const rows of [modelFirstView(input).rows, launcherSearch(input)]) {
    expect(rows).toHaveLength(1);
    expect(rows[0].setup.provider).toBe("agy@work");
    expect(rows[0].provider.id).toBe("agy@work");
    expect(rows[0].accounts?.map(row => row.setup.provider)).toEqual(providers.map(provider => provider.id));
    expect(rows[0].accounts?.every(row => row.setup.model === "gemini")).toBe(true);
  }
});

it("keeps a managed route separate from the native accounts for the same model", () => {
  const gateway = { ...providers[0], id: "gateway", name: "Gateway", channel: "gateway", runtime: "agy" };
  const input = { providers: [gateway, ...providers], state: { current: null, recommended: [] },
    query: "gemini", favorites: [], recent: [], overrides: {}, openFamilies: new Set<string>() };
  for (const rows of [modelFirstView(input).rows, launcherSearch(input)]) {
    expect(rows.map(row => row.setup.provider)).toEqual(["gateway", "agy"]);
    expect(rows[0].accounts).toBeUndefined();
    expect(rows[1].accounts?.map(row => row.setup.provider)).toEqual(providers.map(provider => provider.id));
  }
});

it("respects the AGY model block when the model is reached from another engine", () => {
  const model = providers[0].models[0];
  const blocked = { ...providers[0], models: [{ ...model, unavailable: "pending" }] };
  const provider = { ...providers[0], engine: "claude", id: "claude" };
  const choices = engineChoices([provider, blocked], { provider, model, kind: "model" }, {});
  expect(choices[1]?.blocked).toBe("pending");
});

it("does not substitute a healthy medium variant when the selected high variant is blocked on another account", () => {
  const input = {
    providers: providers.slice(0, 2).map((provider, index) => ({ ...provider, models: ["medium", "high"].map(effort => ({
      id: `gemini-4-neon-${effort}`, name: `Gemini 4 Neon (${effort})`, defaultEffort: effort, efforts: [],
      unavailable: index === 1 && effort === "high" ? "pending" : undefined,
    })) })),
    state: { current: { provider: "agy", model: "gemini-4-neon-high" }, recommended: [] },
    query: "neon", favorites: [], recent: [], overrides: {}, openFamilies: new Set<string>(),
  };
  for (const rows of [modelFirstView(input).rows, launcherSearch(input)]) {
    const alternate = rows[0].accounts?.[1];
    expect(alternate?.setup).toEqual({ provider: "agy@work", model: "gemini-4-neon-high" });
    expect(alternate?.model.unavailable).toBe("pending");
  }
});

it("retains all account choices in both projections, including pending and blocked models", () => {
  const catalog = { agent: "agy", models: [], unavailable_models: { gemini: "" } };
  const blocked = modelQuotaReason(catalog, "gemini");
  const pending = modelQuotaReason({ ...catalog, unavailable_models: {}, pending_quota_models: ["gemini"] }, "gemini");
  expect(blocked).toBeTruthy();
  expect(pending).toBeTruthy();
  expect(pending).not.toBe(blocked);
  const input = { providers: providers.map((provider, index) => ({ ...provider,
    models: [{ ...provider.models[0], unavailable: [blocked, pending][index] }] })),
    state: { current: null, recommended: [] }, query: "Gemini", favorites: [], recent: [], overrides: {}, openFamilies: new Set<string>() };
  for (const rows of [modelFirstView(input).rows, modelFirstView({ ...input, query: "" }).rows, launcherSearch(input)]) {
    expect(rows).toHaveLength(1);
    expect(rows[0].accounts?.map(row => row.setup.provider)).toEqual(providers.map(provider => provider.id));
    expect(rows[0].accounts?.map(row => row.model.unavailable)).toEqual([blocked, pending, undefined]);
  }
});
