// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
vi.hoisted(() => { window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {} })) as typeof window.matchMedia; });
vi.mock("../../ui/Markdown", () => ({ Markdown: () => null }));
vi.mock("../../lib/managers", () => ({
  useRoster: () => ({ default: "assistant", managers: [{ id: "assistant", name: "Personal" }] }),
  managerOrder: (r: { managers: unknown[] }) => r.managers,
  managerOf: () => null,
}));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null }));
vi.mock("./Skills", () => ({ SkillsGroup: () => null }));
vi.mock("../../lib/store", () => ({ useStore: () => [], refreshAssistant: vi.fn(), onHubEvent: () => () => {} }));
vi.mock("../../ui/atoms", async (original) => ({ ...await original<typeof import("../../ui/atoms")>(), toast: vi.fn() }));
import { initI18n, t } from "../../i18n";
import { setPairedToken } from "../../lib/api";
import { resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { toast } from "../../ui/atoms";
import { AssistantSettings } from "./AssistantSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root;
let host: HTMLDivElement;
let stored: Record<string, unknown>;
let writes: Record<string, unknown>[];
let answer: (() => Response) | undefined;
let authAnswer: (() => Response | Promise<Response>) | undefined;
let authReads: { method: string; headers: Record<string, string>; signal: AbortSignal | null }[];
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
const flush = async () => { for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); }); };
const select = () => host.querySelector<HTMLSelectElement>(`select[aria-label="${t("settings-assistantsettings.delivery_gate")}"]`);

beforeEach(async () => {
  await initI18n("en");
  history.replaceState(null, "", "/settings?tab=persona");
  resetManagerChoice(); setRosterDefault("assistant");
  vi.mocked(toast).mockClear();
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  stored = { manager: "assistant", notes: "", agent_tasks: false, delivery_gate: "merged", done_needs_delivery: false };
  writes = []; answer = undefined; authAnswer = undefined; authReads = [];
  setPairedToken("");
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input).split("?")[0];
    if (path.endsWith("/assistant")) {
      if (init?.method === "PUT") {
        const body = JSON.parse(String(init.body)); writes.push(body);
        if (answer) return answer();
        stored = { ...stored, ...body };
      }
      return json(stored);
    }
    if (path.endsWith("/connectors/github/auth")) {
      authReads.push({
        method: init?.method ?? "GET",
        headers: Object.fromEntries(new Headers(init?.headers).entries()),
        signal: init?.signal ?? null,
      });
      return authAnswer?.() ?? json({ source: "device", machines: [] });
    }
    if (path.endsWith("/tasks")) return json({ tasks: [] });
    if (path.endsWith("/memory")) return json({ files: [] });
    throw new Error(`Unexpected path: ${path}`);
  }));
});
afterEach(async () => { act(() => root.unmount()); host.remove(); setPairedToken(""); vi.unstubAllGlobals(); });
async function render() {
  await act(async () => root.render(<AssistantSettings />));
  await flush();
  const advanced = host.querySelector<HTMLButtonElement>('[data-settings-group="advanced-automation"] button[aria-expanded="false"]');
  if (advanced) { await act(async () => advanced.click()); await flush(); }
}
async function remount() {
  act(() => root.unmount());
  root = createRoot(host);
  await render();
}
async function pick(value: string) {
  const el = select()!;
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!;
    setter.call(el, value);
    el.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await flush();
}

it("shows merged by default and saves off, live, and merged", async () => {
  await render();
  expect(select()!.value).toBe("merged");
  await pick("live");
  expect(writes).toEqual([{ delivery_gate: "live" }]);
  expect(select()!.value).toBe("live");
  await pick("off");
  expect(writes).toEqual([{ delivery_gate: "live" }, { delivery_gate: "off" }]);
  expect(select()!.value).toBe("off");
  expect(toast).not.toHaveBeenCalled();
});

it("keeps previous value and toasts when save is refused", async () => {
  answer = () => json({ error: "Synthetic refusal" }, 403);
  await render();
  await pick("live");
  expect(toast).toHaveBeenCalledWith(expect.stringContaining("Synthetic refusal"), "error");
  expect(select()!.value).toBe("merged");
});

it("hides the delivery gate row on hubs that do not report delivery_gate", async () => {
  delete stored.delivery_gate;
  await render();
  expect(select()).toBeNull();
});

it("shows warning for missing/error github_auth_status when delivery_gate is active, hides when off, shows green when ready, and degrades when absent", async () => {
  // Absent on older hubs: clean, no status or warning.
  await render();
  expect(host.querySelector('[data-testid="delivery-gate-github-auth-warning"]')).toBeNull();
  expect(host.querySelector('[data-testid="delivery-gate-github-auth-status"]')).toBeNull();

  // Missing state with active delivery_gate ("merged") shows warning + GitHub authentication button.
  stored.github_auth_status = { state: "missing", reason: "no token" };
  act(() => root.unmount());
  root = createRoot(host);
  await render();
  const missingWarn = host.querySelector('[data-testid="delivery-gate-github-auth-warning"]');
  expect(missingWarn).not.toBeNull();
  expect(missingWarn?.getAttribute("data-github-auth-state")).toBe("missing");
  expect(missingWarn?.textContent).toContain(t("settings-assistantsettings.delivery_gate_github_auth_missing"));
  const repoBtn = host.querySelector<HTMLButtonElement>('[data-testid="delivery-gate-open-repositories"]');
  expect(repoBtn).not.toBeNull();
  expect(repoBtn?.textContent).toContain(t("settings-assistantsettings.delivery_gate_github_auth_open_connector"));
  await act(async () => repoBtn!.click());
  expect(location.pathname + location.search).toBe("/settings?tab=integrations&integration=builtin%3Agithub");

  // Switching delivery_gate to "off" hides the blocking warning.
  await pick("off");
  expect(host.querySelector('[data-testid="delivery-gate-github-auth-warning"]')).toBeNull();

  // Error state with active delivery_gate ("live") shows error warning.
  stored.github_auth_status = { state: "error", reason: "token expired" };
  stored.delivery_gate = "live";
  act(() => root.unmount());
  root = createRoot(host);
  await render();
  const errorWarn = host.querySelector('[data-testid="delivery-gate-github-auth-warning"]');
  expect(errorWarn).not.toBeNull();
  expect(errorWarn?.getAttribute("data-github-auth-state")).toBe("error");
  expect(errorWarn?.textContent).toContain(t("settings-assistantsettings.delivery_gate_github_auth_error"));

  // Ready state shows subtle green ready indicator.
  stored.github_auth_status = { state: "ready" };
  act(() => root.unmount());
  root = createRoot(host);
  await render();
  expect(host.querySelector('[data-testid="delivery-gate-github-auth-warning"]')).toBeNull();
  const readyStatus = host.querySelector('[data-testid="delivery-gate-github-auth-status"]');
  expect(readyStatus).not.toBeNull();
  expect(readyStatus?.getAttribute("data-github-auth-state")).toBe("ready");
  expect(readyStatus?.textContent).toContain(t("settings-assistantsettings.delivery_gate_github_auth_ready"));
});

it("reads connector auth for older hubs and always prefers github_auth_status", async () => {
  setPairedToken("mock");
  authAnswer = () => json({ source: "device", machines: [], scopes: ["repo"], scopes_known: true, missing: [] });
  await render();

  expect(host.querySelector('[data-testid="delivery-gate-github-auth-status"]')).not.toBeNull();
  expect(authReads).toHaveLength(1);
  expect(authReads[0].method).toBe("GET");
  expect(authReads[0].headers["x-persona-manager"]).toBe("assistant");
  expect(authReads[0].headers.authorization).toBe("Bearer mock");

  stored.github_auth_status = { state: "missing" };
  authReads = [];
  authAnswer = () => { throw new Error("must not read"); };
  await remount();
  expect(host.querySelector('[data-testid="delivery-gate-github-auth-warning"]')?.getAttribute("data-github-auth-state")).toBe("missing");
  expect(authReads).toHaveLength(0);
});

it("derives missing auth and silently ignores connector read failures", async () => {
  authAnswer = () => json({
    source: "machine",
    machine: "m",
    machines: [{ id: "m", name: "m", state: "not_signed_in" }],
  });
  await render();
  expect(host.querySelector('[data-testid="delivery-gate-github-auth-warning"]')?.getAttribute("data-github-auth-state")).toBe("missing");

  authAnswer = () => json({ error: "missing" }, 404);
  await remount();
  expect(host.querySelector('[data-testid="delivery-gate-github-auth-warning"]')).toBeNull();
  expect(host.querySelector('[data-testid="delivery-gate-github-auth-status"]')).toBeNull();

  authAnswer = () => { throw new Error("offline"); };
  await remount();
  expect(host.querySelector('[data-testid="delivery-gate-github-auth-warning"]')).toBeNull();
  expect(host.querySelector('[data-testid="delivery-gate-github-auth-status"]')).toBeNull();
});

it("aborts an obsolete connector auth read on unmount", async () => {
  let resolveAuth!: (value: Response) => void;
  authAnswer = () => new Promise<Response>((resolve) => { resolveAuth = resolve; });
  await render();
  expect(authReads).toHaveLength(1);
  const signal = authReads[0].signal;
  expect(signal?.aborted).toBe(false);

  act(() => root.unmount());
  expect(signal?.aborted).toBe(true);
  await act(async () => resolveAuth(json({ source: "device", machines: [], scopes_known: true, missing: [] })));
});
