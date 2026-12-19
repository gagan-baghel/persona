// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { agyModels, claudeModels, codexModels, neon } from "../../lib/launcher-model-binding.fixture";
import type { ModelProvider, ModelPurpose } from "../../lib/model-config";
import type { ModelProfile, ModelProfileSaveInput } from "../../lib/model-profiles";
import { ModelPicker } from "./ModelBindingPickers";
import { ModelProfileEditor } from "./ModelProfileEditor";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const catalogs = { agy: agyModels, claude: claudeModels, codex: codexModels, "codex-gw": codexModels };
const providers: ModelProvider[] = Object.entries(catalogs).map(([launcher, catalog]) => ({
  id: `launcher.${launcher}`, name: launcher, agent: catalog.agent, kind: "launcher",
  model: catalog.agent === "agy" ? `${neon}-medium` : catalog.models[0].id,
}));
const purpose: ModelPurpose = {
  id: "assistant", name: "Main chat", group: "Assistant", kind: "launcher", revision: 1,
  override: {}, effective: { provider: "launcher.agy", model: `${neon}-medium` }, fields: ["provider", "model", "effort"],
  provider_ids: providers.map((provider) => provider.id),
};
// The hub catalog classifies agent.delegate as an API/background purpose that allows an explicit off state.
const delegatePurpose: ModelPurpose = {
  id: "agent.delegate", name: "Agent delegate", group: "group_default", kind: "api", revision: 1,
  override: {}, effective: {}, fields: ["provider", "model", "effort"],
  provider_ids: providers.map((provider) => provider.id),
};
// A catalog default that already carries a concrete level, so it differs from the profile resolution (off).
const delegateInheritedPurpose: ModelPurpose = {
  ...delegatePurpose,
  effective: { provider: "launcher.agy", model: `${neon}-medium`, effort: "medium" },
};

let host: HTMLDivElement;
let root: Root;
const saved = vi.fn<(input: ModelProfileSaveInput) => Promise<void>>(async () => {});
const card = (id: string) => host.querySelector<HTMLElement>(`[data-testid="profile-${id}"]`)!;
const effort = (scope: ParentNode, label = t("settings-modelconfiguration.effort")) =>
  [...scope.querySelectorAll("select")].find((node) => node.closest("label")?.querySelector("span")?.textContent === label)!;
const launcherEffort = (name: string) => effort(card(`launcher-${name}`), t("settings-modelprofiles.field_effort"));
const modelPicker = (scope: ParentNode) =>
  [...scope.querySelectorAll<HTMLButtonElement>("button[aria-expanded]")].filter((node) => !node.closest("[data-launcher-extra-fields]")).at(-1)!;
const saveButton = () =>
  [...host.querySelectorAll<HTMLButtonElement>("button")].find((node) => node.textContent === t("settings-modelprofiles.save"))!;
const followDefaultOffLabel = () =>
  t("settings-modelconfiguration.api_effort_inherit", { effort: t("settings-modelconfiguration.api_effort_off") });

async function render(profile: Partial<ModelProfile>, revision = 2, purposesList: ModelPurpose[] = [purpose, delegatePurpose]) {
  await act(async () => root.render(<ModelProfileEditor manager="assistant" revision={revision}
    profile={{ id: "test-profile", name: "Test profile", changes: [], ...profile }}
    purposes={purposesList} providers={providers} busy={false} error="" conflict={false}
    onSave={saved} onReload={async () => {}} onCancel={() => {}} />));
}

async function settle() {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
}

async function setProfileName(value: string) {
  const input = host.querySelector<HTMLInputElement>(`input[aria-label="${t("settings-modelprofiles.name")}"]`)!;
  await act(async () => {
    const setValue = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    setValue.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

async function pickModelByPrefix(scope: ParentNode, prefix: string) {
  if (modelPicker(scope).getAttribute("aria-expanded") !== "true") await act(async () => modelPicker(scope).click());
  const option = [...scope.querySelectorAll<HTMLButtonElement>('[role="option"]')].find((node) => node.textContent?.startsWith(prefix));
  expect(option).toBeDefined();
  await act(async () => option!.click());
}

async function choose(select: HTMLSelectElement, value: string) {
  await act(async () => {
    select.value = value;
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
}

async function pickNeon(scope: ParentNode) {
  if (modelPicker(scope).getAttribute("aria-expanded") !== "true") await act(async () => modelPicker(scope).click());
  const options = [...scope.querySelectorAll<HTMLButtonElement>('[role="option"]')].filter((node) => node.textContent?.startsWith("Gemini 4 Neon"));
  expect(options).toHaveLength(1);
  await act(async () => options[0].click());
}

async function save() {
  const button = [...host.querySelectorAll("button")].find((node) => node.textContent === t("settings-modelprofiles.save"))!;
  expect(button.disabled).toBe(false);
  await act(async () => button.click());
}

beforeEach(async () => {
  await initI18n("en");
  await ModelPicker.preload();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  saved.mockClear();
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const path = String(input);
    if (path.endsWith("/candidates")) return new Response(null, { status: 404 });
    if (path.endsWith("/launchers")) return Response.json({ launchers: providers.map((provider) => ({
      name: provider.id.slice("launcher.".length), source: "persona", kind: "launcher", agent: provider.agent, model: provider.model,
    })) });
    const agent = path.match(/launcher\.([\w-]+)\/models/)?.[1] as keyof typeof catalogs | undefined;
    if (agent && catalogs[agent]) return Response.json(catalogs[agent]);
    throw new Error(`Unexpected request ${path}`);
  }));
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

it("hydrates purpose, managed launcher, and preset variants and cleans legacy fields on Save", async () => {
  const legacy = { model: `${neon}-medium`, effort: "high" };
  await render({
    purposes: { assistant: { provider: "launcher.agy", ...legacy } },
    launchers: { agy: legacy },
    tiers: { review: { launcher: "agy", model: `${neon}-medium` } },
  });
  const purposeCard = card("purpose-assistant");
  const launcherCard = card("launcher-agy");
  const presetCard = card("tier-edit-review");
  expect(modelPicker(purposeCard).textContent).toBe(`Gemini 4 Neon${neon}-high`);
  expect(modelPicker(launcherCard).textContent).toBe(`Gemini 4 Neon${neon}-high`);
  expect(modelPicker(presetCard).textContent).toBe(`Gemini 4 Neon${neon}-medium`);
  expect([effort(purposeCard).value, launcherEffort("agy").value, effort(presetCard).value]).toEqual(["high", "high", "medium"]);
  await save();
  expect(saved).toHaveBeenLastCalledWith(expect.objectContaining({
    purposes: { assistant: { provider: "launcher.agy", model: `${neon}-high`, effort: "high" } },
    launchers: { agy: { model: `${neon}-high`, effort: "" } },
    tiers: { review: { launcher: "agy", model: `${neon}-medium` } },
  }));

  for (const select of [effort(purposeCard), launcherEffort("agy"), effort(presetCard)]) await choose(select, "xhigh");
  await save();
  expect(saved).toHaveBeenLastCalledWith(expect.objectContaining({
    purposes: { assistant: { provider: "launcher.agy", model: `${neon}-xhigh`, effort: "xhigh" } },
    launchers: { agy: { model: `${neon}-xhigh`, effort: "" } },
    tiers: { review: { launcher: "agy", model: `${neon}-xhigh` } },
  }));
});

it("maps inherited effort edits and defaults a newly picked preset to Medium", async () => {
  await render({ purposes: { assistant: {} }, tiers: { review: { launcher: "agy" } } });
  const scope = card("purpose-assistant");
  expect(modelPicker(scope).textContent).toContain(t("settings-modelprofiles.purpose_follow_default"));
  expect(effort(scope).value).toBe("");
  expect(effort(scope).options[0].textContent).toContain("Medium");
  await choose(effort(scope), "high");
  const preset = card("tier-edit-review");
  expect(modelPicker(preset).textContent).toContain(t("settings-modelconfiguration.follow_launcher_default"));
  await pickNeon(preset);
  expect(effort(preset).value).toBe("medium");
  await choose(effort(preset), "xhigh");
  await choose(effort(preset), "");
  expect(effort(preset).value).toBe("medium");
  await save();
  expect(saved).toHaveBeenLastCalledWith(expect.objectContaining({
    purposes: { assistant: { model: `${neon}-high`, effort: "high" } },
    tiers: { review: { launcher: "agy", model: `${neon}-medium` } },
  }));
});

it("preserves leave unchanged, clear, and explicit launcher fields and independent Claude and Codex effort", async () => {
  await render({
    launchers: { agy: { small_model: "" }, claude: { model: "sonnet", effort: "low" } },
    tiers: { review: { launcher: "codex", model: "gpt-5.5", effort: "medium" } },
  });
  expect(launcherEffort("agy").selectedOptions[0].textContent).toBe(t("settings-modelprofiles.leave_unchanged"));
  await choose(launcherEffort("agy"), "");
  await choose(launcherEffort("claude"), "high");
  await choose(effort(card("tier-edit-review")), "xhigh");
  await save();
  expect(saved).toHaveBeenLastCalledWith(expect.objectContaining({
    launchers: { agy: { small_model: "", effort: "" }, claude: { model: "sonnet", effort: "high" } },
    tiers: { review: { launcher: "codex", model: "gpt-5.5", effort: "xhigh" } },
  }));

  await choose(launcherEffort("agy"), "__unset__");
  await choose(launcherEffort("claude"), "__unset__");
  await save();
  expect(saved).toHaveBeenLastCalledWith(expect.objectContaining({
    launchers: { agy: { small_model: "" }, claude: { model: "sonnet" } },
  }));

  await choose(launcherEffort("agy"), "high");
  await save();
  expect(saved).toHaveBeenLastCalledWith(expect.objectContaining({
    launchers: { agy: { model: `${neon}-high`, small_model: "", effort: "" }, claude: { model: "sonnet" } },
  }));
});

it("offers catalog-supported Codex efforts on a custom launcher in every profile editor", async () => {
  const codex = { model: "gpt-5.5", effort: "ultra" };
  await render({
    purposes: { assistant: { provider: "launcher.codex-gw", ...codex } },
    launchers: { "codex-gw": codex, claude: { model: "sonnet" } },
    tiers: { dev: { launcher: "codex-gw", ...codex } },
  });
  const selections = [effort(card("purpose-assistant")), launcherEffort("codex-gw"), effort(card("tier-edit-dev"))];
  for (const select of selections) {
    expect(select.value).toBe("ultra");
    const levels = [...select.options].map((option) => option.value);
    expect(levels).toEqual(expect.arrayContaining(["minimal", "ultra"]));
    expect(levels).not.toContain("max");
    await choose(select, "minimal");
  }
  const claude = [...launcherEffort("claude").options].map((option) => option.value);
  expect(claude).not.toContain("minimal");
  expect(claude).not.toContain("ultra");
  await save();
  expect(saved).toHaveBeenLastCalledWith(expect.objectContaining({
    purposes: { assistant: { provider: "launcher.codex-gw", model: "gpt-5.5", effort: "minimal" } },
    launchers: { "codex-gw": { model: "gpt-5.5", effort: "minimal" }, claude: { model: "sonnet" } },
    tiers: { dev: { launcher: "codex-gw", model: "gpt-5.5", effort: "minimal" } },
  }));
});

it("keeps an AGY launcher override saveable when legacy effort is unsupported on the inherited variant model", async () => {
  await render({ launchers: { agy: { effort: "max" } } });
  const launcherCard = card("launcher-agy");
  expect(modelPicker(launcherCard).textContent).toContain(t("settings-modelprofiles.leave_unchanged"));
  await save();
  expect(saved).toHaveBeenLastCalledWith(expect.objectContaining({
    launchers: { agy: { effort: "" } },
  }));
  expect(saved.mock.calls.at(-1)?.[0]?.launchers?.agy).not.toHaveProperty("model");
});

it("restores effort to leave unchanged when reverting an explicit AGY variant model back to leave unchanged", async () => {
  await render({ launchers: { agy: {}, claude: { model: "sonnet", effort: "" } } });
  const primaryOptions = (scope: ParentNode) =>
    [...scope.querySelectorAll<HTMLButtonElement>('[role="option"]')].filter((node) => !node.closest("[data-launcher-extra-fields]"));

  const agyCard = card("launcher-agy");
  if (modelPicker(agyCard).getAttribute("aria-expanded") !== "true") await act(async () => modelPicker(agyCard).click());
  const agyNeon = primaryOptions(agyCard).filter((node) => node.textContent?.startsWith("Gemini 4 Neon"));
  expect(agyNeon).toHaveLength(1);
  await act(async () => agyNeon[0].click());
  expect(launcherEffort("agy").value).toBe("medium");

  // Switching from folded Gemini 4 Neon to a non-folded AGY model (Gemini 4 Flash) also clears synthetic effort: "".
  if (modelPicker(agyCard).getAttribute("aria-expanded") !== "true") await act(async () => modelPicker(agyCard).click());
  const agyFlash = primaryOptions(agyCard).find((node) => node.textContent?.startsWith("Gemini 4 Flash"));
  expect(agyFlash).toBeDefined();
  await act(async () => agyFlash!.click());
  expect(launcherEffort("agy").value).toBe("__unset__");
  await save();
  expect(saved).toHaveBeenLastCalledWith(expect.objectContaining({
    launchers: { agy: { model: "gemini-4-flash" }, claude: { model: "sonnet", effort: "" } },
  }));
  expect(saved.mock.calls.at(-1)?.[0]?.launchers?.agy).not.toHaveProperty("effort");

  // Re-pick Gemini 4 Neon, then revert AGY model back to Leave unchanged: synthetic effort: "" clears to unset.
  if (modelPicker(agyCard).getAttribute("aria-expanded") !== "true") await act(async () => modelPicker(agyCard).click());
  await act(async () => primaryOptions(agyCard).find((node) => node.textContent?.startsWith("Gemini 4 Neon"))!.click());
  expect(launcherEffort("agy").value).toBe("medium");

  if (modelPicker(agyCard).getAttribute("aria-expanded") !== "true") await act(async () => modelPicker(agyCard).click());
  const leaveUnchanged = primaryOptions(agyCard).find((node) => node.textContent?.startsWith(t("settings-modelprofiles.leave_unchanged")));
  expect(leaveUnchanged).toBeDefined();
  await act(async () => leaveUnchanged!.click());

  expect(launcherEffort("agy").value).toBe("__unset__");

  // Reverting a non-folded launcher (Claude) with explicit Clear on switch must preserve effort: "".
  const claudeCard = card("launcher-claude");
  if (modelPicker(claudeCard).getAttribute("aria-expanded") !== "true") await act(async () => modelPicker(claudeCard).click());
  const claudeLeave = primaryOptions(claudeCard).find((node) => node.textContent?.startsWith(t("settings-modelprofiles.leave_unchanged")));
  expect(claudeLeave).toBeDefined();
  await act(async () => claudeLeave!.click());
  expect(launcherEffort("claude").value).toBe("");

  await save();
  expect(saved).toHaveBeenLastCalledWith(expect.objectContaining({
    launchers: { claude: { effort: "" } },
  }));
});

it("clears stale speed when switching a tier candidate from codex to agy", async () => {
  await render({ tiers: { review: { launcher: "codex", model: "gpt-5.5", speed: "fast" } } });
  const tierCard = card("tier-edit-review");
  const speedSelect = tierCard.querySelector<HTMLSelectElement>(`select[aria-label="${t("settings-modelprofiles.tier_speed")}"]`)!;
  expect(speedSelect.value).toBe("fast");
  expect(speedSelect.disabled).toBe(false);

  // four-dimension picker: Antigravity is chosen in the engine chips (its native sign-in follows)
  await act(async () => tierCard.querySelector<HTMLButtonElement>('[data-panel-axis="runtime"] [data-panel-axis-option="agy"]')!.click());
  expect(speedSelect.value).toBe("");
  expect(speedSelect.disabled).toBe(true);

  await save();
  expect(saved).toHaveBeenLastCalledWith(expect.objectContaining({
    tiers: { review: { launcher: "agy" } },
  }));
  expect(saved.mock.calls.at(-1)?.[0]?.tiers?.review).not.toHaveProperty("speed");
});

it("does not materialize an empty agent.delegate effort when an unrelated field is saved", async () => {
  await render({
    purposes: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-medium` } },
    purposes_resolved: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-medium`, effort: "off" } },
  });
  await settle();
  const scope = card("purpose-agent.delegate");
  const select = effort(scope);
  expect(select.value).toBe("");
  expect(select.selectedOptions[0]?.textContent).toBe(
    t("settings-modelconfiguration.api_effort_inherit", { effort: t("settings-modelconfiguration.api_effort_off") }),
  );
  // Catalog canonicalization must not rewrite the untouched card or mark the profile dirty.
  expect(saveButton().disabled).toBe(true);

  await setProfileName("Renamed profile");
  await save();
  const binding = saved.mock.calls.at(-1)?.[0]?.purposes?.["agent.delegate"];
  expect(binding).toEqual({ provider: "launcher.agy", model: `${neon}-medium` });
  expect(binding).not.toHaveProperty("effort");
});

it("keeps an empty agent.delegate effort empty when only the model is changed", async () => {
  await render({
    purposes: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-medium` } },
    purposes_resolved: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-medium`, effort: "off" } },
  });
  await settle();
  const scope = card("purpose-agent.delegate");
  await pickModelByPrefix(scope, "Gemini 4 Flash");
  await settle();
  const select = effort(scope);
  expect(select.value).toBe("");
  expect(select.selectedOptions[0]?.textContent).toContain(t("settings-modelconfiguration.api_effort_off"));

  await save();
  const binding = saved.mock.calls.at(-1)?.[0]?.purposes?.["agent.delegate"];
  expect(binding).toEqual({ provider: "launcher.agy", model: "gemini-4-flash" });
  expect(binding).not.toHaveProperty("effort");
});

it("keeps an explicit agent.delegate off token when the model is changed", async () => {
  await render({
    purposes: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-medium`, effort: "off" } },
    purposes_resolved: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-medium`, effort: "off" } },
  });
  await settle();
  const scope = card("purpose-agent.delegate");
  expect(effort(scope).value).toBe("off");
  await pickModelByPrefix(scope, "Gemini 4 Flash");
  await settle();
  expect(effort(scope).value).toBe("off");

  await save();
  expect(saved.mock.calls.at(-1)?.[0]?.purposes?.["agent.delegate"]).toEqual({
    provider: "launcher.agy", model: "gemini-4-flash", effort: "off",
  });
});

it("saves an explicitly chosen agent.delegate level and stays stable after reopening", async () => {
  await render({
    purposes: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-medium` } },
    purposes_resolved: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-medium`, effort: "off" } },
  });
  await settle();
  const scope = card("purpose-agent.delegate");
  await choose(effort(scope), "high");
  await settle();
  await save();
  expect(saved.mock.calls.at(-1)?.[0]?.purposes?.["agent.delegate"]).toEqual({
    provider: "launcher.agy", model: `${neon}-high`, effort: "high",
  });

  // Reopen the saved binding with a fresh revision; catalog normalization must not dirty it again.
  saved.mockClear();
  await render({
    purposes: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-high`, effort: "high" } },
    purposes_resolved: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-high`, effort: "high" } },
  }, 3);
  await settle();
  expect(effort(card("purpose-agent.delegate")).value).toBe("high");
  expect(saveButton().disabled).toBe(true);

  await setProfileName("Renamed again");
  await save();
  expect(saved.mock.calls.at(-1)?.[0]?.purposes?.["agent.delegate"]).toEqual({
    provider: "launcher.agy", model: `${neon}-high`, effort: "high",
  });
});

it("labels the follow-default option with Off for a stored explicit off token", async () => {
  await render({
    purposes: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-medium`, effort: "off" } },
    purposes_resolved: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-medium`, effort: "off" } },
  });
  await settle();
  const select = effort(card("purpose-agent.delegate"));
  expect(select.value).toBe("off");
  // The empty follow-default option must not inherit the variant's recommended Medium level.
  expect(select.options[0]?.textContent).toBe(followDefaultOffLabel());
});

it("uses the resolved off effort for the default label when inherited effort differs", async () => {
  // The catalog default inherits Medium, while the profile resolution is Off; the saved binding is empty.
  await render({
    purposes: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-medium` } },
    purposes_resolved: { "agent.delegate": { provider: "launcher.agy", model: `${neon}-medium`, effort: "off" } },
  }, 2, [purpose, delegateInheritedPurpose]);
  await settle();
  const select = effort(card("purpose-agent.delegate"));
  expect(select.value).toBe("");
  expect(select.options[0]?.textContent).toBe(followDefaultOffLabel());
});
