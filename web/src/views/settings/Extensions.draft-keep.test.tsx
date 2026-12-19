// @vitest-environment jsdom
// Integration details keep only edited fields while closed, so fresh remote values for other fields still apply.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { HubExtension, HubExtensionDetail } from "../../lib/extensions";

const hub = vi.hoisted(() => ({ details: {} as Record<string, unknown>, saved: [] as unknown[] }));
vi.mock("../../lib/extensions", async (original) => ({
  ...(await original<typeof import("../../lib/extensions")>()),
  extensionDetail: (id: string) => Promise.resolve(hub.details[id]),
  setExtensionConfig: (id: string, config: unknown) => {
    hub.saved.push(config);
    return Promise.resolve({ ...(hub.details[id] as object), config });
  },
}));
vi.mock("../../lib/store", async (original) => ({ ...(await original<typeof import("../../lib/store")>()), onHubEvent: () => () => {} }));
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));
import { t } from "../../i18n";
import { setToken } from "../../lib/api";
import { IntegrationDetail } from "../../test/legacy-integration-detail";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const SAVED = "https://notes.example.com";
const TYPED = "https://notes.example.org";
const ext = (id: string, name: string): HubExtension => ({ id, name, kind: "process", status: "running", source: "installed", enabled: true });
const notes = (every_minutes: number) => ({
  ...ext("example-notes", "Example Notes"),
  form: { fields: [{ name: "base_url", type: "string", title: "Service URL" }, { name: "every_minutes", type: "integer", title: "Check every" }] },
  config: { base_url: SAVED, every_minutes },
}) as HubExtensionDetail;

let host: HTMLDivElement;
let root: Root;
let login = 0;
beforeEach(() => {
  hub.saved = [];
  hub.details = { "example-notes": notes(30), "example-quota": { ...ext("example-quota", "Example Quota"), form: { fields: [] }, config: {} } as HubExtensionDetail };
  setToken(`token-${++login}`); // a new credential: nothing kept from the case before
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const show = async (id: string) => {
  act(() => root.render(<IntegrationDetail target={{ kind: "extension", id, manager: "assistant" }} />));
  await flush();
};
const input = () => host.querySelector<HTMLInputElement>("#extension-field-base_url");
const minutes = () => host.querySelector<HTMLInputElement>("#extension-field-every_minutes")!;
const button = (label: string) => [...host.querySelectorAll("button")].find((b) => b.textContent === label);
const typeInto = (el: HTMLInputElement, value: string) => {
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
};

describe("an extension's unsaved configuration", () => {
  it.each([
    { name: "stays when another extension is opened and is there on return", revert: false, elsewhere: 30, back: TYPED, unsaved: true },
    { name: "is gone after Revert: the saved value is there on return", revert: true, elsewhere: 30, back: SAVED, unsaved: false },
    { name: "comes back on top of a change made elsewhere meanwhile, which shows and is saved", revert: false, elsewhere: 120, back: TYPED, unsaved: true },
  ])("$name", async ({ revert, elsewhere, back, unsaved }) => {
    await show("example-notes");
    expect(input()!.value).toBe(SAVED);
    typeInto(input()!, TYPED);
    expect(button(t("settings-extensions.revert"))).toBeDefined();
    if (revert) act(() => button(t("settings-extensions.revert"))!.click());

    await show("example-quota");
    expect(input()).toBeNull();
    hub.details["example-notes"] = notes(elsewhere); // another device, app or an upgrade, while the page is closed
    expect(!window.dispatchEvent(new Event("beforeunload", { cancelable: true }))).toBe(unsaved);

    await show("example-notes");
    expect(input()!.value).toBe(back);
    expect(minutes().value).toBe(String(elsewhere));
    expect(!!button(t("settings-extensions.revert"))).toBe(unsaved);
    if (!unsaved) return;
    await act(async () => button(t("common.save"))!.click());
    expect(hub.saved).toEqual([{ base_url: TYPED, every_minutes: elsewhere }]);
  });
});
