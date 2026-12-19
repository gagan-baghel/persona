// @vitest-environment jsdom
// A permission card offers "Always allow" only where it is kept (#3590): the manager's own cards say it is not
// (always_honored false) and are titled by their tool's name for people; a card without the field keeps the old rule.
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

const card = { id: "p_1", machine_id: "m", session_id: "s", kind: "permission", tool_name: "iphone_do", tool_input: { steps: [] } } as Interaction;

let host: HTMLDivElement;
let root: Root;
const labels = () => [...host.querySelectorAll<HTMLButtonElement>("[data-card] button")].map((b) => b.textContent);
const show = (ix: Interaction) => {
  Object.assign(getState(), { interactions: [ix], answered: {} });
  act(() => root.render(<InteractionCard ix={ix} />));
};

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

describe("Always allow on a permission card", () => {
  it("is not offered where the manager says nothing keeps it, and the original tool remains inspectable", () => {
    show({ ...card, always_honored: false, tool_title: "iPhone control" });
    expect(labels()).not.toContain(t("chat-interactions.always_allow"));
    expect(labels()).toContain(t("chat-interactions.allow"));
    expect(host.textContent).not.toContain(t("chat-interactions.always_scope_tool", { tool: "iphone_do" }));
    expect(host.textContent).toContain(t("approval-action.action_unknown"));
    // Details opens beside the chat (a sheet here, #24195)
    act(() => host.querySelector<HTMLButtonElement>("[data-testid=approval-details-toggle]")!.click());
    expect(document.querySelector("[data-card-details]")?.textContent).toContain("iphone_do");
  });

  it("is offered where the manager keeps it, and as before where it does not say", () => {
    show({ ...card, tool_name: "Read", tool_input: { file_path: "/project/notes.txt" }, always_honored: true });
    expect(labels()).toContain(t("chat-interactions.always_allow"));
    act(() => root.render(null));
    show({ ...card, tool_name: "Bash", tool_input: { command: "git status" } });
    expect(labels()).toContain(t("chat-interactions.always_allow"));
    expect(host.textContent).toContain(t("approval-action.action_git_read"));
  });

  it("is offered on unrecognized Bash commands when always_honored is true, and confirms with always: true", async () => {
    show({
      ...card,
      id: "p_cursor_bash",
      tool_name: "Bash",
      tool_input: { command: "python3 scripts/check.py --flag" },
      always_honored: true,
      always_label: "Always allow Bash in this session",
    });
    expect(labels()).toContain(t("chat-interactions.always_allow"));
    expect(host.textContent).toContain("Always allow Bash in this session");

    const alwaysBtn = [...host.querySelectorAll<HTMLButtonElement>("[data-card] button")].find(
      (b) => b.textContent === t("chat-interactions.always_allow"),
    )!;
    act(() => alwaysBtn.click());
    // Unrecognized command triggers secondary confirmation before submitting.
    expect(opCalls).toHaveLength(0);
    const confirmBtn = [...host.querySelectorAll<HTMLButtonElement>("[data-card] button")].find(
      (b) => b.textContent === t("approval-impact.confirm"),
    )!;
    expect(confirmBtn).toBeTruthy();
    await act(async () => { confirmBtn.click(); });
    expect(opCalls).toEqual([
      { path: "/interactions/p_cursor_bash/resolve", body: { allow: true, always: true } },
    ]);
  });

  it("stays hidden on genuinely dangerous or outward actions while confirmation is enabled", () => {
    show({
      ...card,
      id: "p_push",
      tool_name: "Bash",
      tool_input: { command: "git push origin main" },
      always_honored: true,
      always_label: "Always allow Bash in this session",
    });
    expect(labels()).not.toContain(t("chat-interactions.always_allow"));

    act(() => root.render(null));
    show({
      ...card,
      id: "p_rm",
      tool_name: "Bash",
      tool_input: { command: "rm -rf /tmp/demo" },
      always_honored: true,
      always_label: "Always allow Bash in this session",
    });
    expect(labels()).not.toContain(t("chat-interactions.always_allow"));
  });
});
