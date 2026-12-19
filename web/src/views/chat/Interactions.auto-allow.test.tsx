// @vitest-environment jsdom
// A connector write's card offers the hub's "always allow" choices (#30587): a menu of scope and duration, each saying
// what it covers; the pick goes back as always_allow, after the second confirmation an outward action asks for.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
const opCalls = vi.hoisted(() => [] as { path: string; body: Record<string, unknown> }[]);
// the rest of lib/ops stays real: pages that loadPages() loads read its constants as they load
vi.mock("../../lib/ops", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/ops")>(),
  apiOp: vi.fn(async (path: string, init: { json: Record<string, unknown> }) => {
    opCalls.push({ path, body: init.json });
    return {};
  }),
}));
import { InteractionCard } from "./Interactions";
import { setConfirmationEnabled } from "../../lib/approval-confirmation";
import { getState, reset, upsertSession } from "../../lib/store";
import { t } from "../../i18n";
import type { Interaction, Session } from "../../lib/types";
import { loadPages } from "../../lib/lazy-page";

await loadPages();

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const card = {
  id: "p_ext", machine_id: "m", session_id: "s", kind: "permission", tool_name: "ext_update",
  tool_input: { account_id: "acc_1", text: "hi" }, decision_class: "outward", always_honored: false,
  auto_allow_options: [
    { scope: "conversation", duration: "conversation" },
    { scope: "tool_target", duration: "24h", target: "account_id=acc_1" },
    { scope: "tool_target", duration: "7d", target: "account_id=acc_1" },
    { scope: "tool_target", duration: "forever", target: "account_id=acc_1" },
  ],
} as Interaction;

let host: HTMLDivElement;
let root: Root;
const cardButtons = () => [...host.querySelectorAll<HTMLButtonElement>("[data-card] button")];
const labels = () => cardButtons().map((b) => b.textContent);
const show = (ix: Interaction) => {
  Object.assign(getState(), { interactions: [ix], answered: {} });
  act(() => root.render(<InteractionCard ix={ix} />));
};
const menuRow = (label: string) => [...document.querySelectorAll<HTMLElement>("[role=menuitem], [role=menu] button")]
  .find((el) => el.textContent?.includes(label));

beforeEach(() => {
  opCalls.length = 0;
  setConfirmationEnabled(true);
  upsertSession({ machine_id: "m", session_id: "s", title: "Demo", state: "needs_you" } as Session);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  setConfirmationEnabled(true);
  host.remove();
  reset();
});

describe("Auto-allow choices on a connector write's card", () => {
  it("offers the hub's choices with their scope, and sends the pick as always_allow", async () => {
    show(card);
    expect(labels()).toContain(t("chat-interactions.auto_allow"));
    expect(labels()).not.toContain(t("chat-interactions.always_allow"));
    expect(host.textContent).toContain(t("chat-interactions.auto_allow_footer"));
    act(() => cardButtons().find((b) => b.textContent === t("chat-interactions.auto_allow"))!.click());
    for (const key of ["auto_allow_conversation", "auto_allow_target_day", "auto_allow_target_week", "auto_allow_target_forever"]) {
      expect(menuRow(t(`chat-interactions.${key}`))).toBeTruthy();
    }
    expect(document.body.textContent).toContain(t("chat-interactions.auto_allow_target_detail", { tool: "ext_update", target: "account_id=acc_1" }).slice(0, 8));
    act(() => menuRow(t("chat-interactions.auto_allow_target_week"))!.click());
    const confirm = cardButtons().find((b) => b.textContent === t("approval-impact.confirm"));
    if (confirm) await act(async () => { confirm.click(); });
    else await act(async () => {});
    expect(opCalls).toEqual([
      { path: "/interactions/p_ext/resolve", body: { allow: true, always_allow: { scope: "tool_target", duration: "7d" } } },
    ]);
  });

  it("offers nothing when the hub offered nothing, and a plain Allow sends no always_allow", async () => {
    show({ ...card, id: "p_none", auto_allow_options: [] });
    expect(labels()).not.toContain(t("chat-interactions.auto_allow"));
    expect(host.textContent).not.toContain(t("chat-interactions.auto_allow_footer"));
    act(() => cardButtons().find((b) => b.textContent?.startsWith(t("chat-interactions.allow")) && b.textContent !== t("chat-interactions.auto_allow"))!.click());
    const confirm = cardButtons().find((b) => b.textContent === t("approval-impact.confirm"));
    if (confirm) await act(async () => { confirm.click(); });
    expect(opCalls).toHaveLength(1);
    expect(opCalls[0].body.always_allow).toBeUndefined();
  });
});
