// @vitest-environment jsdom
// What the new-conversation page shows while a first message's start is on its way (#1697) is part of the start's chunk
// (views/assistant/StartPending.tsx in start-conversation.ts, #31254), which the page asks for as it shows: by a Send it
// is in, and the message and "Preparing" are drawn in the same render as the press. (A Send before it is in draws them
// as it comes, lib/lazy-page.ts: lazy-page.test.tsx.)
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getState, reset } from "../lib/store";
import type { Session } from "../lib/types";
import { PersonaAssistant } from "./shell/overlays/PersonaAssistant";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
});

type Started = { session: Session };
const starts = vi.hoisted(() => [] as { body: Record<string, unknown> }[]);
vi.mock("../lib/assistant-start", () => ({
  startConversation: (body: Record<string, unknown>) => new Promise<Started>(() => void starts.push({ body })),
}));
vi.mock("../lib/readiness", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/readiness")>()),
  useReadiness: () => ({ readiness: null, probing: false }),
  useReadinessGate: () => ({ step: null, blocked: false, readiness: null, help: () => {}, confirm: () => {} }),
  refreshReadiness: () => Promise.resolve(),
}));

const WORDS = "帮我规划一下这个周末的行程";
let host: HTMLDivElement;
let root: Root;

const box = () => host.querySelector("textarea")!;
const pending = () => host.querySelector("[data-start-pending]");

beforeEach(() => {
  reset();
  starts.length = 0;
  Object.assign(getState(), { loaded: true, assistant: { machine_id: "hub", main: "c1", conversations: [] }, assistantError: null });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
});

describe("the message on its way, from the start's chunk", () => {
  it("is drawn with Preparing in the same render as the press, the chunk being in by then", async () => {
    await act(async () => root.render(<PersonaAssistant fresh onToggleSidebar={() => {}} />));
    // the page asked for the chunk as it showed: in by the time someone has typed
    await vi.dynamicImportSettled();
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box(), WORDS);
      box().dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => host.querySelector<HTMLButtonElement>('button[aria-label="发送"]')!.click());
    expect(pending()?.querySelector("[data-user-bubble]")?.textContent).toContain(WORDS);
    expect(pending()!.textContent).toContain("正在准备");
    expect(box().disabled).toBe(true);
    await vi.waitFor(() => expect(starts).toHaveLength(1));
    expect(starts[0]!.body).toMatchObject({ prompt: WORDS });
  });
});
