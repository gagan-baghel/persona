// @vitest-environment jsdom
// A single Agent's ⋯ in the chat header is laid out by views/agent-menu-layout.ts, which comes with the first opening
// (views/AgentMenus.tsx agentMenuLayout, #18057): the menu opens once it is in, in the grouped order, never in the order
// before it. This file does not load it ahead.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { reset } from "../../lib/store";
import type { Session } from "../../lib/types";
import { agentMenuLayout } from "../AgentMenus";
import { Header } from "../shell/chat/ChatView";

vi.hoisted(() => {
  globalThis.matchMedia = (() => ({ matches: false, addEventListener() {}, removeEventListener() {} })) as unknown as typeof matchMedia;
});
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const session: Session = {
  machine_id: "demo", session_id: "menu", title: "Example chat", agent: "claude", cwd: "/work/example", status: "idle",
  capabilities: { read: true, send: true, rename: true },
} as Session;
let root: Root, host: HTMLDivElement;

beforeEach(() => {
  vi.stubGlobal("fetch", vi.fn(async () => Response.json({})));
  Element.prototype.scrollIntoView = vi.fn();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  vi.unstubAllGlobals();
});

describe("the chat header's ⋯ before its layout is in", () => {
  it("opens once the layout is in, grouped", async () => {
    act(() => root.render(<Header session={session} title="Example chat" machineName="Example computer" siblings={[]} onInterrupt={() => {}} />));
    const more = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.getAttribute("aria-label") === t("chat-chatview.more_actions"))!;
    expect(more).toBeTruthy();
    act(() => more.click());
    expect(document.querySelector("[role=menu]")).toBeNull();
    await act(() => agentMenuLayout.load());
    const labels = [...document.querySelectorAll("[role=menu] [role=menuitem]")].map((b) => b.textContent);
    expect(labels.some((l) => l?.includes(t("sidebar.more")))).toBe(true);
    expect(labels.length).toBeLessThanOrEqual(7);
  });
});
