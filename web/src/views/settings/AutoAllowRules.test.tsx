// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import type { ScopedAssistantClient } from "../../lib/scoped-assistant-api";
import { AutoAllowRules } from "./AutoAllowRules";

const rules = [
  { id: "cr_a", connector: "ext", action: "ext_update", scope: "conversation", duration: "conversation", conversation: "c1", active: true, at: "2026-12-01T10:00:00Z" },
  { id: "cr_b", connector: "ext", action: "ext_update", scope: "tool_target", duration: "forever", target: "account_id=acc_1", active: true },
];
let root: Root, host: HTMLDivElement, served: unknown[], requests: { path: string; method?: string }[];
const client = {
  read: vi.fn(async () => ({ rules: served })),
  request: vi.fn(async (path: string, init: { method?: string }) => { requests.push({ path, method: init.method }); served = []; return {}; }),
} as unknown as ScopedAssistantClient;
const button = (label: string) => [...document.body.querySelectorAll("button")].find(b => b.textContent?.trim() === label);

beforeEach(async () => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  await initI18n("en");
  served = rules; requests = [];
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(async () => { act(() => root.unmount()); host.remove(); document.body.innerHTML = ""; await initI18n("zh-Hans"); });

it("lists the rules with their scope and lifetime, and revokes one", async () => {
  await act(async () => root.render(<AutoAllowRules client={client} ownerCurrent={() => true} />));
  const text = document.body.textContent ?? "";
  expect(text).toContain(t("settings-sent.auto_rules_title"));
  expect(text).toContain(t("settings-sent.auto_rule_scope_conversation"));
  expect(text).toContain(t("settings-sent.auto_rule_scope_target", { target: "account_id=acc_1" }));
  expect(text).toContain(t("settings-sent.auto_rule_until_revoked"));
  await act(async () => { [...document.body.querySelectorAll("button")].find(b => b.textContent === t("settings-sent.auto_rules_revoke"))!.click(); });
  expect(requests).toEqual([{ path: "/connectors/sent/auto-allow-rules/cr_a", method: "DELETE" }]);
  expect(document.body.textContent).toContain(t("settings-sent.auto_rules_empty"));
});

it("revokes all at once after a confirmation", async () => {
  await act(async () => root.render(<AutoAllowRules client={client} ownerCurrent={() => true} />));
  await act(async () => { button(t("settings-sent.auto_rules_revoke_all"))!.click(); });
  expect(requests).toHaveLength(0);
  expect(document.body.textContent).toContain(t("settings-sent.auto_rules_revoke_all_confirm"));
  const confirm = [...document.body.querySelectorAll("button")].filter(b => b.textContent?.trim() === t("settings-sent.auto_rules_revoke_all")).at(-1)!;
  await act(async () => { confirm.click(); });
  expect(requests).toEqual([{ path: "/connectors/sent/auto-allow-rules", method: "DELETE" }]);
});

it("keeps the revoke error visible when the follow-up refresh succeeds", async () => {
  const failingClient = {
    read: vi.fn(async () => ({ rules })),
    request: vi.fn(async () => { throw new Error("boom"); }),
  } as unknown as ScopedAssistantClient;
  await act(async () => root.render(<AutoAllowRules client={failingClient} ownerCurrent={() => true} />));
  await act(async () => { [...document.body.querySelectorAll("button")].find(b => b.textContent === t("settings-sent.auto_rules_revoke"))!.click(); });
  const alert = document.body.querySelector('[role="alert"]');
  expect(alert?.textContent).toBe(t("settings-sent.auto_rules_revoke_error"));
});

it("closes the revoke-all dialog and shows the error when revoke-all fails", async () => {
  const failingClient = {
    read: vi.fn(async () => ({ rules })),
    request: vi.fn(async () => { throw new Error("boom"); }),
  } as unknown as ScopedAssistantClient;
  await act(async () => root.render(<AutoAllowRules client={failingClient} ownerCurrent={() => true} />));
  await act(async () => { button(t("settings-sent.auto_rules_revoke_all"))!.click(); });
  const confirm = [...document.body.querySelectorAll("button")].filter(b => b.textContent?.trim() === t("settings-sent.auto_rules_revoke_all")).at(-1)!;
  await act(async () => { confirm.click(); });
  expect(document.body.textContent).not.toContain(t("settings-sent.auto_rules_revoke_all_confirm"));
  expect(document.body.querySelector('[role="alert"]')?.textContent).toBe(t("settings-sent.auto_rules_revoke_error"));
});

it("ignores rapid double-clicks while a revoke request is already in flight", async () => {
  let finish!: () => void;
  const pendingClient = {
    read: vi.fn(async () => ({ rules })),
    request: vi.fn(() => new Promise<Record<string, never>>(resolve => { finish = () => resolve({}); })),
  } as unknown as ScopedAssistantClient;
  await act(async () => root.render(<AutoAllowRules client={pendingClient} ownerCurrent={() => true} />));
  const revokeButtons = [...document.body.querySelectorAll("button")].filter(b => b.textContent === t("settings-sent.auto_rules_revoke"));
  await act(async () => {
    revokeButtons[0]!.click();
    revokeButtons[1]!.click();
  });
  expect(pendingClient.request).toHaveBeenCalledTimes(1);
  await act(async () => { finish(); });
});

it("aborts in-flight list reads on unmount", async () => {
  let capturedSignal: AbortSignal | undefined;
  const abortClient = {
    read: vi.fn((_path: string, opts?: { signal?: AbortSignal }) => {
      capturedSignal = opts?.signal;
      return new Promise(() => {});
    }),
    request: vi.fn(async () => ({})),
  } as unknown as ScopedAssistantClient;
  await act(async () => root.render(<AutoAllowRules client={abortClient} ownerCurrent={() => true} />));
  expect(capturedSignal).toBeDefined();
  expect(capturedSignal?.aborted).toBe(false);
  act(() => root.unmount());
  expect(capturedSignal?.aborted).toBe(true);
});
