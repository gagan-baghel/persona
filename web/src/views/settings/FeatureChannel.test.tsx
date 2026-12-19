// @vitest-environment jsdom
// Settings › Labs › New features (#35374, docs/architecture/feature-channels.md): the channel at the top while the
// manager names feature_channels, a confirmation listing what a switch turns on and off with the model-quota mark,
// and each registered lab's stage, own choice and way back to the default.
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { hasKey, t } from "../../i18n";
import { MANAGER_HEADER, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { resetRoster } from "../../lib/managers";
import { getState, reset as resetStore } from "../../lib/store";
import type { FeatureChannel, FeatureDecision } from "../../lib/types";
import { BROWSER_FEATURES, FEATURE_CHANNELS, WEB_FEATURES } from "./FeatureChannel";
import { LabsSettings } from "./Labs";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let puts: Record<string, unknown>[];

beforeEach(() => {
  localStorage.clear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  puts = [];
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
  resetStore();
  resetRoster();
  resetManagerChoice();
  localStorage.clear();
});

const settle = async () => {
  for (let i = 0; i < 4; i++) await act(async () => {});
};
const decision = (id: string, stage: FeatureDecision["stage"], effective: boolean, source: FeatureDecision["source"] = "channel",
  cost: FeatureDecision["cost"] = "none"): FeatureDecision => ({ id, stage, effective, source, cost });
const FEATURES = [
  decision("verify_drawer", "beta", false),
  decision("review_report", "beta", true, "override"),
  decision("timeline_highlights", "beta", false, "channel", "model"),
  decision("main_context_menu", "beta", true, "override"),
  decision("visual_answers_lane2b", "dev", false),
  decision("graph_narrow", "beta", false),
  decision("terminal_native_vt", "beta", false),
  decision("hide_leader_view_bar", "beta", false),
];
const CHANGES = {
  beta: { on: ["verify_drawer", "timeline_highlights", "graph_narrow", "terminal_native_vt", "hide_leader_view_bar"], off: [] },
  dev: { on: ["verify_drawer", "timeline_highlights", "visual_answers_lane2b", "graph_narrow", "terminal_native_vt"], off: [] },
};

/** Labs for the default assistant "assistant" on `channel`; the hub names feature_channels unless `capability` is false. */
async function render({ channel = "stable" as FeatureChannel, features = FEATURES, capability = true } = {}) {
  setRosterDefault("assistant");
  const view = { manager: "assistant", feature_channel: channel, features, feature_channel_changes: CHANGES, review_report: true, main_context_menu: true };
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    if (url.endsWith("/api/v1/assistant") && init?.method === "PUT") {
      puts.push({ ...JSON.parse(String(init.body)), manager: new Headers(init.headers).get(MANAGER_HEADER) });
      return Response.json(view);
    }
    return Response.json(url.endsWith("/api/v1/assistant") ? view : { manager: "assistant" });
  });
  Object.assign(getState(), {
    features: capability ? [FEATURE_CHANNELS] : [],
    labsSeen: undefined,
    assistant: { machine_id: "m", conversations: [], ...view },
  });
  act(() => root.render(<LabsSettings />));
  await settle();
}
const choice = () => host.querySelector<HTMLElement>("[data-feature-channel]");
const radio = (label: string) => [...choice()!.querySelectorAll<HTMLButtonElement>('[role="radio"]')].find((r) => r.textContent === label)!;
const row = (field: string, doc: string) => host.querySelector<HTMLElement>(`[data-configuration="${doc}"] [data-configuration-field="${field}"]`)!;
const click = async (el: HTMLElement) => {
  act(() => el.click());
  await settle();
};

describe("Labs › New features", () => {
  it("needs the manager to name feature_channels", async () => {
    await render({ capability: false });
    expect(choice()).toBeNull();
    expect(row("enabled", "verify-drawer").querySelector("[data-feature-stage]")).toBeNull();
  });

  it("offers Stable and Early access, and In development only with Developing Persona or when already on it", async () => {
    await render();
    const labels = () => [...choice()!.querySelectorAll('[role="radio"]')].map((r) => r.textContent);
    expect(labels()).toEqual([t("settings-labs.channel_stable"), t("settings-labs.channel_beta")]);
    expect(host.textContent).toContain(t("settings-labs.channel_footer_stable"));
    act(() => root.unmount());
    root = createRoot(host);
    localStorage.setItem("persona.devMode", "2026-12-19T00:00:00.000Z");
    await render();
    expect(labels()).toEqual([t("settings-labs.channel_stable"), t("settings-labs.channel_beta"), t("settings-labs.channel_dev")]);
    act(() => root.unmount());
    root = createRoot(host);
    localStorage.clear();
    await render({ channel: "dev" });
    expect(labels()).toContain(t("settings-labs.channel_dev"));
  });

  it("counts the labs still in testing that the channel has on, leaving out a browser's own", async () => {
    await render({ channel: "beta", features: [decision("verify_drawer", "beta", true), decision("graph_narrow", "beta", true), decision("review_report", "beta", false, "override")] });
    expect(host.textContent).toContain(t("settings-labs.channel_footer_beta", { count: 1 }));
  });

  it("asks before switching, listing what turns on with the model-quota mark, then writes the channel", async () => {
    await render();
    await click(radio(t("settings-labs.channel_beta")));
    const dialog = document.querySelector<HTMLElement>('[data-feature-channel-confirm="beta"]')!;
    expect(dialog.textContent).toContain(t("settings-labs.channel_confirm_note"));
    expect([...dialog.querySelectorAll("[data-feature-change]")].map((li) => li.getAttribute("data-feature-change")))
      .toEqual(["verify_drawer", "timeline_highlights"]);
    // A browser's own labs, another client's, and the direction bar (not on the channel here yet) are not listed.
    expect(dialog.querySelector('[data-feature-change="timeline_highlights"]')!.textContent).toContain(t("settings-labs.uses_model"));
    expect(dialog.querySelector('[data-feature-change="verify_drawer"]')!.textContent).not.toContain(t("settings-labs.uses_model"));
    expect(puts).toEqual([]);
    const confirm = [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("settings-labs.channel_confirm_switch"))!;
    await click(confirm);
    expect(puts).toEqual([{ feature_channel: "beta", expected_feature_channel: "stable", manager: "assistant" }]);
    expect(document.querySelector("[data-feature-channel-confirm]")).toBeNull();
  });

  it("marks each lab's stage and a choice of the owner's own, with the way back to the default", async () => {
    await render();
    expect(row("enabled", "verify-drawer").querySelector("[data-feature-stage]")?.textContent).toBe(t("settings-labs.channel_beta"));
    expect(row("enabled", "verify-drawer").querySelector("[data-feature-own]")).toBeNull();
    const review = row("review_report", "review-report");
    expect(review.querySelector("[data-feature-own]")?.getAttribute("aria-label")).toBe(t("settings-labs.set_by_you"));
    act(() => review.querySelector<HTMLButtonElement>("[data-configuration-details] button")!.click());
    expect(review.textContent).toContain(t("settings-labs.default_beta"));
    await click(review.querySelector<HTMLButtonElement>('[data-testid="feature-default"]')!);
    expect(puts).toEqual([{ feature_overrides: { review_report: null }, expected_feature_overrides: { review_report: true }, manager: "assistant" }]);
    const menu = row("main_context_menu", "assistant-main-context-menu");
    act(() => menu.querySelector<HTMLButtonElement>("[data-configuration-details] button")!.click());
    await click(menu.querySelector<HTMLButtonElement>('[data-testid="feature-default"]')!);
    expect(puts[1]).toEqual({ main_context_menu: null, expected_ui_labs: { main_context_menu: true }, manager: "assistant" });
  });

  it("offers the new version of a lab kept on its previous one", async () => {
    await render({ features: [decision("verify_drawer", "stable", false, "kept_previous")] });
    const kept = row("enabled", "verify-drawer").querySelector<HTMLElement>("[data-feature-kept]")!;
    expect(kept.textContent).toContain(t("settings-labs.kept_previous"));
    expect(row("enabled", "verify-drawer").querySelector("[data-feature-stage]")).toBeNull();
    await click(kept.querySelector("button")!);
    expect(puts).toEqual([{ feature_overrides: { verify_drawer: true }, expected_feature_overrides: { verify_drawer: null }, manager: "assistant" }]);
  });
});

describe("the labs the web shows", () => {
  // spec/features.yaml, read the way scripts/gen/feature_registry_go.py lists what a manager decides.
  const registry = readFileSync(resolve(import.meta.dirname, "../../../../spec/features.yaml"), "utf8")
    .split(/\n  - id: /).slice(1).map((entry) => {
      const value = (key: string) => entry.match(new RegExp(`\\n    ${key}: (.*)`))?.[1];
      return {
        id: entry.split("\n")[0].trim(), stage: value("stage"), scope: value("scope"), clients: value("clients") ?? "",
        decided: value("scope") === "device" || (/\{field: /.test(value("stored") ?? "") && !value("lock") && !value("file_default")),
      };
    });
  const web = registry.filter((f) => f.stage !== "removed" && f.decided && /\bweb\b/.test(f.clients));

  it("are every registered lab the manager decides that shows on the web, with a title in each language", () => {
    expect(Object.keys(WEB_FEATURES).sort()).toEqual(web.map((f) => f.id).sort());
    for (const { title } of Object.values(WEB_FEATURES)) expect(hasKey(title), title).toBe(true);
  });

  it("name the browser's own labs as the registry scopes them", () => {
    expect([...BROWSER_FEATURES].sort()).toEqual(web.filter((f) => f.scope === "device").map((f) => f.id).sort());
  });
});
