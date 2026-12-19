// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../../i18n";
import { setPairedToken } from "../../../lib/api";
import { setAt, type ExtensionField, type Json, type JsonObject } from "../../../lib/extensions";
import type { LauncherModels } from "../../../lib/launcher-models";
import { getState } from "../../../lib/store";
import { FieldRow, useFormModelCatalogs } from "./ExtensionConfiguration";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const fixedCatalog: LauncherModels = {
  agent: "claude",
  model_policy: "fixed",
  models: [
    { id: "synth-alpha", name: "Synth Alpha", efforts: ["low", "high"], default_effort: "high" },
    { id: "synth-beta", name: "Synth Beta", efforts: ["medium"] },
  ],
};

const passthroughCatalog: LauncherModels = {
  agent: "claude",
  model_policy: "passthrough",
  models: [
    { id: "synth-rec", name: "Synth Rec", efforts: ["low", "medium", "high", "max"] },
  ],
};

const machineFixedCatalog: LauncherModels = {
  agent: "claude",
  model_policy: "fixed",
  models: [
    { id: "synth-box-only", name: "Box Model", efforts: ["low"] },
  ],
};

const itemFields: ExtensionField[] = [
  { name: "prefix", type: "string", title: "Prefix", required: true },
  { name: "launcher", type: "string", title: "Launcher", format: "launcher" },
  { name: "model", type: "string", title: "Model", format: "model", launcher_field: "launcher", machine_field: "machine" },
  { name: "effort", type: "string", title: "Effort", format: "effort", model_field: "model" },
  { name: "machine", type: "string", title: "Machine", format: "machine" },
];

const aliasesField: ExtensionField = {
  name: "aliases",
  type: "array",
  title: "Model aliases",
  max_items: 32,
  default: [
    { prefix: "/alpha", launcher: "synth-fixed", model: "synth-alpha", effort: "high" },
  ],
  items: { name: "items", type: "object", fields: itemFields },
};

const launchers = {
  list: [
    { name: "synth-fixed", display_name: "Synth Fixed" },
    { name: "synth-pass", display_name: "Synth Pass" },
  ],
  loading: false,
};

let host: HTMLDivElement;
let root: Root;
let latestDraft: JsonObject = {};

function Harness({ fields, initial }: { fields: ExtensionField[]; initial: JsonObject }) {
  const [draft, setDraft] = useState<JsonObject>(initial);
  latestDraft = draft;
  const onEdit = (path: string[], value: Json | undefined) => setDraft((prev) => setAt(prev, path, value));
  const modelCatalogs = useFormModelCatalogs(fields, draft, onEdit);
  return (
    <div>
      {fields.map((field) => (
        <FieldRow
          key={field.name}
          field={field}
          path={[field.name]}
          draft={draft}
          typed={{}}
          errors={{}}
          problems={{}}
          onEdit={onEdit}
          onType={() => {}}
          onSaveNow={() => {}}
          computers={false}
          launchers={launchers}
          modelCatalogs={modelCatalogs}
          scopeFields={fields}
        />
      ))}
    </div>
  );
}

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

const changeSelect = async (selector: string, value: string) => {
  const el = host.querySelector<HTMLSelectElement>(selector)!;
  expect(el).toBeTruthy();
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!;
    setter.call(el, value);
    el.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await flush();
};

const changeInput = async (el: HTMLInputElement, value: string) => {
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    setter.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await flush();
};

beforeEach(async () => {
  setPairedToken("");
  await initI18n("en");
  getState().machines = [{ id: "box-1", name: "Work Box", online: true, os: "linux" } as never];
  vi.stubGlobal("fetch", vi.fn(async (rawUrl: string) => {
    const url = new URL(rawUrl, "https://hub.example.com");
    if (url.pathname.includes("/machines/box-1/launchers/synth-fixed/models")) {
      return Response.json(machineFixedCatalog);
    }
    if (url.pathname.includes("/model-config/providers/launcher.synth-fixed/models")) {
      return Response.json(fixedCatalog);
    }
    if (url.pathname.includes("/model-config/providers/launcher.synth-pass/models")) {
      return Response.json(passthroughCatalog);
    }
    return Response.json({ error: "not found" }, { status: 404 });
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  getState().machines = [];
  vi.unstubAllGlobals();
});

describe("ExtensionConfiguration model & effort pickers", () => {
  it("lists launcher models with display name + ID, supports machine scoping, and filters efforts per model", async () => {
    await act(async () => root.render(<Harness fields={[aliasesField]} initial={{}} />));
    await flush();

    const modelSelect = host.querySelector<HTMLSelectElement>("#extension-field-aliases\\[0\\]\\.model")!;
    const options = [...modelSelect.options].map((o) => ({ value: o.value, text: o.textContent }));
    expect(options).toEqual([
      { value: "", text: t("settings-extensions.model_use_launcher_default") },
      { value: "synth-alpha", text: "Synth Alpha (synth-alpha)" },
      { value: "synth-beta", text: "Synth Beta (synth-beta)" },
    ]);

    const effortSelect = host.querySelector<HTMLSelectElement>("#extension-field-aliases\\[0\\]\\.effort")!;
    expect([...effortSelect.options].map((o) => o.value)).toEqual(["", "low", "high"]);

    // Switching model to synth-beta clears unsupported effort "high" and narrows effort options to ["", "medium"].
    await changeSelect("#extension-field-aliases\\[0\\]\\.model", "synth-beta");
    expect((latestDraft.aliases as JsonObject[])[0].model).toBe("synth-beta");
    expect((latestDraft.aliases as JsonObject[])[0].effort).toBeUndefined();
    const narrowed = host.querySelector<HTMLSelectElement>("#extension-field-aliases\\[0\\]\\.effort")!;
    expect([...narrowed.options].map((o) => o.value)).toEqual(["", "medium"]);

    // Selecting machine box-1 loads machine-specific launcher catalog.
    await changeSelect("#extension-field-aliases\\[0\\]\\.machine", "box-1");
    await vi.waitFor(() => {
      const mSel = host.querySelector<HTMLSelectElement>("#extension-field-aliases\\[0\\]\\.model")!;
      expect([...mSel.options].some((o) => o.value === "synth-box-only")).toBe(true);
    });
  });

  it("supports custom model ID entry with suggestions on passthrough launchers and clears inapplicable values on launcher switch", async () => {
    await act(async () => root.render(
      <Harness
        fields={[aliasesField]}
        initial={{ aliases: [{ prefix: "/custom", launcher: "synth-pass", model: "synth-rec", effort: "max" }] }}
      />,
    ));
    await flush();

    // Choose custom option on passthrough launcher and enter a custom model ID.
    await changeSelect("#extension-field-aliases\\[0\\]\\.model", "__custom__");
    const customInput = host.querySelector<HTMLInputElement>(`input[placeholder="${t("settings-extensions.model_custom_placeholder")}"]`)!;
    expect(customInput).toBeTruthy();
    await changeInput(customInput, "vendor/custom-synth-9");
    expect((latestDraft.aliases as JsonObject[])[0].model).toBe("vendor/custom-synth-9");
    expect(host.querySelector("[data-warning]")).toBeNull();

    // Switching launcher to fixed channel clears inapplicable custom model and effort once fixed catalog loads.
    await changeSelect("#extension-field-aliases\\[0\\]\\.launcher", "synth-fixed");
    await vi.waitFor(() => {
      const row = (latestDraft.aliases as JsonObject[])[0];
      expect(row.launcher).toBe("synth-fixed");
      expect(row.model).toBeUndefined();
      expect(row.effort).toBeUndefined();
    });
  });

  it("warns on already-saved unlisted models, missing launchers, and unsupported efforts without silently dropping them", async () => {
    await act(async () => root.render(
      <Harness
        fields={[aliasesField]}
        initial={{
          aliases: [
            { prefix: "/stale", launcher: "synth-fixed", model: "synth-gone", effort: "max" },
            { prefix: "/ghost", launcher: "missing-launcher", model: "synth-alpha" },
          ],
        }}
      />,
    ));
    await flush();

    // Saved values stay intact in draft.
    const rows = JSON.parse(JSON.stringify(latestDraft.aliases)) as JsonObject[];
    expect(rows[0]).toEqual({ prefix: "/stale", launcher: "synth-fixed", model: "synth-gone", effort: "max" });
    expect(rows[1]).toEqual({ prefix: "/ghost", launcher: "missing-launcher", model: "synth-alpha" });

    const warnings = [...host.querySelectorAll("[data-warning]")].map((n) => n.textContent ?? "");
    expect(warnings.some((w) => w.includes("synth-gone"))).toBe(true);
    expect(warnings.some((w) => w.includes("missing-launcher"))).toBe(true);
  });

  it("clears built-in default object list to explicit [] and offers Restore defaults", async () => {
    await act(async () => root.render(<Harness fields={[aliasesField]} initial={{}} />));
    await flush();

    const removeBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("settings-extensions.entry_remove", { entry: "/alpha" })}"]`)!;
    await act(async () => { removeBtn.click(); });
    await flush();

    expect(latestDraft.aliases).toEqual([]);
    const restoreBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === t("settings-extensions.list_restore_defaults"));
    expect(restoreBtn).toBeTruthy();
    await act(async () => { restoreBtn!.click(); });
    await flush();
    expect(latestDraft.aliases).toBeUndefined();
  });

  it("falls back to a plain text box when a string field lacks link metadata or uses an unknown format", async () => {
    const legacyFields: ExtensionField[] = [
      { name: "raw_model", type: "string", title: "Raw model", format: "model" },
      { name: "future_field", type: "string", title: "Future", format: "future_picker" },
    ];
    await act(async () => root.render(<Harness fields={legacyFields} initial={{ raw_model: "m1", future_field: "v1" }} />));
    await flush();

    const rawInput = host.querySelector<HTMLInputElement>("#extension-field-raw_model")!;
    const futureInput = host.querySelector<HTMLInputElement>("#extension-field-future_field")!;
    expect(rawInput.tagName).toBe("INPUT");
    expect(rawInput.value).toBe("m1");
    expect(futureInput.tagName).toBe("INPUT");
    expect(futureInput.value).toBe("v1");
  });
});
