// @vitest-environment jsdom
// The view of a first message on its way comes with the start's chunk (views/assistant/StartPending.tsx, #31254). Sent
// before that is in, the page keeps the conversation's layout: "Preparing" holds the middle, so the box stays docked at
// the bottom, and the message takes its place when the chunk comes. If the view's chunk never comes, the same
// placeholder stays and the page is not replaced by its boundary; the start says what happened in its own card.
import { act, Component, type ReactNode } from "react";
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

// what lazyPage loads (the view of the message on its way among it) waits for this, as over a slow network
const gate = vi.hoisted(() => ({ current: Promise.resolve() as Promise<void> }));
vi.mock("../lib/lazy-page", async (orig) => {
  const real = await orig<typeof import("../lib/lazy-page")>();
  return { ...real, lazyPage: ((load, opts) => real.lazyPage(() => gate.current.then(load), opts)) as typeof real.lazyPage };
});
type Started = { session: Session };
const starts = vi.hoisted(() => [] as { body: Record<string, unknown> }[]);
vi.mock("../lib/assistant-start", () => ({
  startConversation: (body: Record<string, unknown>) => new Promise<Started>(() => void starts.push({ body })),
}));
const reported = vi.hoisted(() => vi.fn());
vi.mock("../lib/error-hook", async (orig) => ({ ...(await orig<typeof import("../lib/error-hook")>()), reportBoundary: reported }));
vi.mock("../lib/readiness", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/readiness")>()),
  useReadiness: () => ({ readiness: null, probing: false }),
  useReadinessGate: () => ({ step: null, blocked: false, readiness: null, help: () => {}, confirm: () => {} }),
  refreshReadiness: () => Promise.resolve(),
}));

/** What would replace the page: a boundary above it all. */
class Page extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  render() {
    return this.state.failed ? <div data-page-failed /> : this.props.children;
  }
}

const WORDS = "帮我规划一下这个周末的行程";
let host: HTMLDivElement;
let root: Root;

const box = () => host.querySelector("textarea")!;
const pending = () => host.querySelector("[data-start-pending]");
const wait = () => host.querySelector("[data-start-wait]");
const settle = () => act(async () => { await new Promise((r) => setTimeout(r, 0)); });

async function send() {
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box(), WORDS);
    box().dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => host.querySelector<HTMLButtonElement>('button[aria-label="发送"]')!.click());
  await settle();
}

beforeEach(() => {
  reset();
  starts.length = 0;
  reported.mockClear();
  Object.assign(getState(), { loaded: true, assistant: { machine_id: "hub", main: "c1", conversations: [] }, assistantError: null });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  gate.current = Promise.resolve();
});

describe("a first message sent before the view of it is in", () => {
  // first: lazyPage keeps a chunk once it is in, and gives a failed one another try
  it("keeps the placeholder and the page when the view's chunk fails, and the start still goes", async () => {
    gate.current = Promise.reject(new TypeError("Failed to fetch dynamically imported module: StartPending.js"));
    gate.current.catch(() => {});
    await act(async () => root.render(<Page><PersonaAssistant fresh onToggleSidebar={() => {}} /></Page>));
    await send();
    expect(host.querySelector("[data-page-failed]")).toBeNull();
    expect(pending()).toBeNull();
    expect(wait()?.textContent).toContain("正在准备");
    expect(box().disabled).toBe(true);
    expect(host.querySelector("header")).not.toBeNull();
    await vi.waitFor(() => expect(starts).toHaveLength(1));
    expect(starts[0]!.body).toMatchObject({ prompt: WORDS });
    expect(reported).toHaveBeenCalled();
  });

  it("holds the middle with Preparing, the box docked under it, until the chunk comes with the message", async () => {
    let arrive!: () => void;
    gate.current = new Promise<void>((r) => (arrive = r));
    await act(async () => root.render(<PersonaAssistant fresh onToggleSidebar={() => {}} />));
    await send();
    expect(pending()).toBeNull();
    expect(wait()?.textContent).toContain("正在准备");
    expect(wait()!.className).toContain("flex-1");
    // the placeholder fills the column above the box, which stays at the bottom as the conversation's
    expect(wait()!.compareDocumentPosition(box()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(box().disabled).toBe(true);
    await act(async () => arrive());
    await vi.waitFor(() => expect(pending()?.querySelector("[data-user-bubble]")?.textContent).toContain(WORDS));
    expect(wait()).toBeNull();
    await vi.waitFor(() => expect(starts).toHaveLength(1));
  });
});
