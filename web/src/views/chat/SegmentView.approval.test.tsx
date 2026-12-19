// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import * as api from "../../lib/api";
import { parseInjected } from "../../lib/injected";
import { segments } from "../../lib/turns";
import type { Item } from "../../lib/types";
import { SegmentView } from "./SegmentView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const body = 'Approval ix_example is approved and is no longer pending.\nRetry with exactly this input: {"command":"printf <example>"}.';
const marker = '<persona-approval-result>{"id":"ix_example","status":"approved","kind":"approval","summary":"Terminal"}</persona-approval-result>';
const approved: Item = { id: "1#0", seq: 1, role: "user", kind: "text", text: `${marker}\n${body}` };
const restart: Item = { id: "2#0", seq: 2, role: "user", kind: "text", text: "Question ix_question was cancelled by a restart or upgrade and is no longer pending." };

function render(items: Item[], trace = false) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  act(() => root.render(<>{segments(items).map((seg) => <SegmentView key={seg.id} seg={seg} live={false} mid="demo" sid="chat" trace={trace} expandFold={async () => {}} />)}</>));
  return { host, close() { act(() => root.unmount()); host.remove(); } };
}

it("folds current and old approval relays into system rows alongside real user messages", () => {
  const typed: Item = { ...approved, id: "3#0", seq: 3, text: body, client_msg_id: "owner-input" };
  const { host, close } = render([approved, restart, typed]);
  try {
    expect(host.querySelectorAll("[data-user-bubble]")).toHaveLength(1);
    const retry = host.querySelector('[data-approval-result="approval_approved"]')!;
    const toggle = retry.querySelector("button")!;
    expect(toggle.textContent).toBe("已批准工具重试 · Terminal");
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(retry.textContent).not.toContain("printf");
    expect(retry.querySelector(".text-green")).not.toBeNull();
    expect(host.querySelector('[data-approval-result="approval_question_invalidated"] button')?.textContent).toBe("重启后问题已失效");

    act(() => toggle.click());
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(retry.querySelector("pre")?.textContent).toBe(body);
    expect(retry.querySelector("example")).toBeNull();
    act(() => toggle.click());
    expect(retry.querySelector("pre")).toBeNull();
  } finally { close(); }
});

it("keeps a hub-marked approval folded in a trace and fetches the full text on request", async () => {
  const full = vi.spyOn(api, "fullItem").mockResolvedValue(approved);
  const preview = { ...approved, text: approved.text!.replace('printf <example>', '…'), full_size: 30000 };
  const { host, close } = render([{ ...preview, injected: parseInjected(preview.text)!, source: { kind: "notice" } }], true);
  try {
    expect(host.querySelector("[data-supervision-input], [data-message-source], [data-user-bubble]")).toBeNull();
    const retry = host.querySelector('[data-approval-result="approval_approved"]')!;
    act(() => retry.querySelector("button")!.click());
    expect(retry.querySelector("pre")?.textContent).not.toContain("printf");
    expect(full).not.toHaveBeenCalled();
    await act(async () => retry.querySelector<HTMLButtonElement>("[data-full-text]")!.click());
    expect(full).toHaveBeenCalledWith("demo", "chat", approved.id);
    expect(retry.querySelector("pre")?.textContent).toBe(body);
  } finally { close(); full.mockRestore(); }
});
