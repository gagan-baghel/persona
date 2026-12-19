// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { getState, reset } from "../../lib/store";
import { SafetyApprovalsSettings } from "./SafetyApprovalsSettings";

vi.hoisted(() => {
  window.matchMedia ??= ((media: string) => ({ media, matches: false, addEventListener() {}, removeEventListener() {} })) as unknown as typeof window.matchMedia;
});
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const manager = "assistant";
let host: HTMLDivElement;
let root: Root;
let confirmed: boolean | undefined;
let reversible: boolean | undefined;
let rejectWrite: boolean;
let writes: { manager: string | null; body: unknown }[];
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
const toggle = () => host.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${t("approval-action.setting_title")}"]`);
const render = () => act(async () => root.render(<SafetyApprovalsSettings manager={manager} />));

beforeEach(async () => {
  await initI18n("en");
  reset();
  confirmed = false;
  reversible = undefined;
  rejectWrite = false;
  writes = [];
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input);
    if (path === "/api/v1/model-config") return json({ purposes: [], providers: [] });
    if (path !== "/api/v1/assistant") throw new Error(`Unexpected path: ${path}`);
    if (init?.method === "PUT") {
      const body = JSON.parse(String(init.body));
      writes.push({ manager: new Headers(init.headers).get(MANAGER_HEADER), body });
      if (rejectWrite) return json({ error: "Denied" }, 403);
      if ("approval_plain_explain" in body) confirmed = body.approval_plain_explain;
      if ("auto_approve_reversible_settings" in body) reversible = body.auto_approve_reversible_settings;
    }
    return json({ manager, approval_plain_explain: confirmed, auto_approve_reversible_settings: reversible });
  }));
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  reset();
});

it("starts off and writes both choices to the selected manager", async () => {
  Object.assign(getState(), { assistant: { manager, conversations: [], approval_plain_explain: false } });
  await render();
  expect(toggle()?.getAttribute("aria-checked")).toBe("false");
  expect(host.textContent).toContain("send the tool name and arguments");
  await act(async () => toggle()!.click());
  expect(toggle()?.getAttribute("aria-checked")).toBe("true");
  expect(getState().assistant?.approval_plain_explain).toBe(true);
  await act(async () => toggle()!.click());
  expect(toggle()?.getAttribute("aria-checked")).toBe("false");
  expect(writes).toEqual([
    { manager, body: { approval_plain_explain: true } },
    { manager, body: { approval_plain_explain: false } },
  ]);
});

it("keeps the server-confirmed choice after a rejected change", async () => {
  rejectWrite = true;
  await render();
  await act(async () => toggle()!.click());
  expect(toggle()?.getAttribute("aria-checked")).toBe("false");
  expect(toggle()?.disabled).toBe(false);
});

it("hides the preference when the hub does not supply it", async () => {
  confirmed = undefined;
  await render();
  expect(toggle()).toBeNull();
});


it("lets the owner opt in and revoke reversible changes on the selected assistant", async () => {
  reversible = false;
  await render();
  const label = t("settings-modelconfiguration.reversible_settings_title");
  const control = host.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${label}"]`)!;
  expect(control.getAttribute("aria-checked")).toBe("false");
  await act(async () => control.click());
  expect(control.getAttribute("aria-checked")).toBe("true");
  await act(async () => control.click());
  expect(control.getAttribute("aria-checked")).toBe("false");
  expect(writes).toEqual([
    { manager, body: { auto_approve_reversible_settings: true } },
    { manager, body: { auto_approve_reversible_settings: false } },
  ]);
});
