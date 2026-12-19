// @vitest-environment jsdom
// The new-conversation page's start is a chunk of its own (views/assistant/start-conversation.ts, #31254), loaded with the
// first message and held until the catalog's rest is in (hold-lazy-imports.ts). When it does not load (offline, the
// hub redeployed under the page), the message is not lost: the page goes back to the new-conversation layout with the
// words in the box under the failure card, as a refused start does, and the box takes them again.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getState, reset } from "../lib/store";
import { PersonaAssistant } from "./shell/overlays/PersonaAssistant";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
});

// the chunk's fetch fails: every import of it rejects, as a browser's does
vi.mock("./assistant/start-conversation", () => {
  throw new TypeError("Failed to fetch dynamically imported module: ./assistant/start-conversation.js");
});
const started = vi.hoisted(() => vi.fn());
vi.mock("../lib/assistant-start", () => ({ startConversation: started }));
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

beforeEach(() => {
  reset();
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

describe("a first message whose start cannot load", () => {
  it("goes back to the box with the failure card, and nothing is left preparing", async () => {
    await act(async () => root.render(<PersonaAssistant fresh onToggleSidebar={() => {}} />));
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box(), WORDS);
      box().dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => host.querySelector<HTMLButtonElement>('button[aria-label="发送"]')!.click());
    await vi.waitFor(() => expect(host.querySelector('[data-testid="readiness-failure"]')).not.toBeNull());
    expect(host.querySelector("[data-start-pending]")).toBeNull();
    expect(box().value).toBe(WORDS);
    expect(box().disabled).toBe(false);
    expect(started).not.toHaveBeenCalled();
  });
});
