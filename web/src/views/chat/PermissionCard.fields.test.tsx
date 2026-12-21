// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { setConfirmationEnabled } from "../../lib/approval-confirmation";
import { ApiError } from "../../lib/api";
import { loadPages } from "../../lib/lazy-page";
import { getState } from "../../lib/store";
import type { Interaction, Session } from "../../lib/types";
import { resetChatTapGuardForTest } from "./card-tap-guard";
import { InteractionCard } from "./Interactions";

const api = vi.hoisted(() => ({ calls: [] as Record<string, unknown>[], gone: false }));
// the rest of lib/ops stays real: pages that loadPages() loads read its constants as they load
vi.mock("../../lib/ops", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/ops")>(), apiOp: vi.fn(async (_: string, init: { json: Record<string, unknown> }) => {
  api.calls.push(init.json);
  if (api.gone) throw new ApiError(410, "The caller stopped waiting", { status: "cancelled" });
  return {};
}) }));
await loadPages();
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;
const card: Interaction = { id: "ix_mail", machine_id: "m", session_id: "s", kind: "permission", tool_name: "persona_settings", summary: "Add a mail account", no_hand_back: true, fields: [{ key: "password", label: "Password / authorization code", secret: true }] };
beforeEach(() => {
  api.calls = []; api.gone = false;
  resetChatTapGuardForTest();
  setConfirmationEnabled(false);
  Object.assign(getState(), { interactions: [card], answered: {}, sessions: {m:[{machine_id:"m",session_id:"s",capabilities:{approve:true}} as Session]} });
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  act(() => root.render(<InteractionCard ix={card} />));
});
afterEach(() => { act(() => root.unmount()); host.remove(); setConfirmationEnabled(true); });
const allow = () => [...host.querySelectorAll("button")].find((b) => b.textContent?.startsWith(t("chat-interactions.allow")))!;
const fill = (value: string) => act(() => {
  const input = host.querySelector<HTMLInputElement>("input")!;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
});
const flush = async () => { for (let i=0;i<4;i++) await act(async () => { await Promise.resolve(); }); };
it("requires the declared password, sends it only with Allow, and clears and redacts it", async () => {
  const input = host.querySelector<HTMLInputElement>("input")!;
  expect(input, "the declared secret field must be visible").not.toBeNull();
  expect(input.type).toBe("password"); expect(input.autocomplete).toBe("one-time-code");
  expect(allow().disabled).toBe(true);
  fill("   "); expect(allow().disabled).toBe(true);
  fill("synthetic-app-password"); expect(allow().disabled).toBe(false);
  act(() => allow().click()); await flush();
  expect(api.calls).toEqual([{ allow: true, values: { password: "synthetic-app-password" } }]);
  expect(input.value).toBe("");
  expect(JSON.stringify(getState().answered)).not.toContain("synthetic-app-password");
});
it("withdraws a dead caller's card when the server returns Gone", async () => {
  api.gone = true; fill("synthetic-app-password");
  act(() => allow().click()); await flush();
  expect(getState().interactions.some((ix) => ix.id === card.id)).toBe(false);
  expect(host.querySelector<HTMLInputElement>("input")!.value).toBe("");
});
it("keeps optional declared fields optional and drops a previous occurrence's secret", () => {
  fill("synthetic-old-secret");
  act(() => root.render(<InteractionCard ix={{ ...card, created_at: "2026-12-03T01:00:00Z", fields: [{ key: "note", label: "Note", optional: true, placeholder: "Optional note" }] }} />));
  const input = host.querySelector<HTMLInputElement>("input")!;
  expect(input.type).toBe("text");
  expect(input.value).toBe("");
  expect(input.placeholder).toBe("Optional note");
  expect(allow().disabled).toBe(false);
});
