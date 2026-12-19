// @vitest-environment jsdom
// The rework escalation editor (#31963): off by default, the ladder only appears once the master switch is on, and Save
// emits the minimal normalized wire. Default-equal per-tier ladders are intentionally omitted by toWire; the hub fills
// its own DefaultLadder for a missing tier, so the effective ladder still round-trips.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import {
  DEFAULT_LADDER,
  ladderFor,
  parseConfig,
  toWire,
} from "../../lib/rework-escalation";
import { ReworkEscalationSettings } from "./ReworkEscalationSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
  await initI18n("en");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  await initI18n("zh-Hans");
});

type SaveHandler = (wire: Record<string, unknown>) => Promise<void> | void;
type SaveSpy = ReturnType<typeof vi.fn<SaveHandler>>;

function renderEditor(raw: unknown, onSave?: SaveSpy): SaveSpy {
  const spy = onSave ?? vi.fn(async (_wire: Record<string, unknown>) => {});
  act(() => root.render(<ReworkEscalationSettings raw={raw} onSave={spy} />));
  return spy;
}

const masterSwitch = () => host.querySelector<HTMLButtonElement>('[data-rework-escalation] button[role="switch"]')!;
const saveButton = () =>
  [...host.querySelectorAll<HTMLButtonElement>("[data-rework-escalation] button")]
    .find((b) => b.textContent?.trim() === t("common.save"))!;

describe("ReworkEscalationSettings", () => {
  it("renders the master switch OFF for a null/absent document and hides the ladder", () => {
    renderEditor(null);
    const master = masterSwitch();
    expect(master).not.toBeNull();
    expect(master.getAttribute("aria-checked")).toBe("false");
    expect(host.querySelectorAll("select")).toHaveLength(0);
    expect(host.querySelector('[data-rework-escalation] fieldset')).toBeNull();
  });

  it("reveals the six role ladders after enabling and Save sends enabled:true with the effective default ladder", async () => {
    const onSave = renderEditor(null);

    await act(async () => {
      masterSwitch().click();
    });

    expect(masterSwitch().getAttribute("aria-checked")).toBe("true");
    // Six collaboration tiers, each showing the three default cells.
    expect(host.querySelectorAll('[aria-label^="dev step "]')).toHaveLength(3);
    for (const tier of ["core", "review", "fast", "daily", "writing"]) {
      expect(host.querySelectorAll(`[aria-label^="${tier} step "]`)).toHaveLength(3);
    }

    await act(async () => {
      saveButton().click();
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(onSave).toHaveBeenCalledTimes(1);
    const wire = onSave.mock.calls[0][0] as Record<string, unknown>;
    expect(wire.enabled).toBe(true);
    expect(wire.idle_failure).toBe(true);
    expect(wire.top_action).toBe("retry_top");
    expect(wire.excluded_kinds).toEqual(["external_input", "substantive_new"]);
    // Default-equal ladders are stripped: the hub applies DefaultLadder for every absent tier.
    expect(wire.ladders).toEqual({});
    expect(ladderFor(parseConfig(wire), "dev")).toEqual(["retry", "next", "stay"]);
    expect(DEFAULT_LADDER).toEqual(["retry", "next", "stay"]);
  });

  it("disables every control while saving or read-only", () => {
    renderEditor(null);
    act(() => {
      masterSwitch().click();
    });
    act(() => root.render(<ReworkEscalationSettings raw={null} disabled saving onSave={vi.fn()} />));
    expect(masterSwitch().disabled).toBe(true);
    expect(saveButton().disabled).toBe(true);
    expect(host.querySelector<HTMLInputElement>('input[type="radio"]')!.disabled).toBe(true);
    expect(host.querySelector<HTMLSelectElement>("select")!.disabled).toBe(true);
  });
});

describe("rework escalation economy document round-trip", () => {
  it("parses the two-rework economy shape and keeps the effective default ladder through the minimal wire", () => {
    const economy = {
      enabled: true,
      idle_failure: true,
      top_action: "retry_top",
      excluded_kinds: ["external_input", "substantive_new"],
      ladders: { dev: ["retry", "next", "stay"] },
    };
    const parsed = parseConfig(economy);
    expect(parsed.enabled).toBe(true);
    expect(parsed.ladders.dev).toEqual(["retry", "next", "stay"]);
    expect(ladderFor(parsed, "dev")).toEqual(["retry", "next", "stay"]);

    const wire = toWire(parsed);
    // The explicit dev ladder equals the default, so toWire omits it (minimal document).
    expect(wire.ladders).toEqual({});
    // Semantic round-trip: parsing the wire still yields the default ladder for dev.
    expect(ladderFor(parseConfig(wire), "dev")).toEqual(["retry", "next", "stay"]);
  });

  it("preserves a non-default economy ladder through parseConfig/toWire", () => {
    const parsed = parseConfig({
      enabled: true,
      ladders: { dev: ["retry", "effort+", "next", "stay"] },
    });
    const wire = toWire(parsed);
    expect(wire.ladders).toEqual({ dev: ["retry", "effort+", "next", "stay"] });
    expect(ladderFor(parseConfig(wire), "dev")).toEqual(["retry", "effort+", "next", "stay"]);
  });
});
