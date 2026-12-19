// @vitest-environment jsdom
// A call from the new-conversation page (docs/assistant/voice.md 6.14): the page hands `starter.trailingAction` what it
// needs (who answers, whether it can start) and an `open` that starts the conversation with no first message, with
// the page's picks, and moves to it. The module's action is the composer's. Nothing of a module is needed here: the
// slot is the core's, and a test module would only stand in for the voice module.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../i18n";
import { setToken } from "../lib/api";
import { resetManagerChoice } from "../lib/manager-choice";
import { resetRoster } from "../lib/managers";
import { getState, reset } from "../lib/store";
import type { ComposerAction, StarterPageProps } from "../core/module-host";
import { PersonaAssistant } from "./shell/overlays/PersonaAssistant";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
vi.hoisted(() => {
  Object.assign(globalThis, {
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } },
  });
});
const seen = vi.hoisted(() => ({ page: null as StarterPageProps | null, from: "", navigated: [] as unknown[], navigateThrows: false }));
vi.mock("../core/ChatSlots", async (load) => ({
  ...await load<typeof import("../core/ChatSlots")>(),
  useComposerAction: (page: StarterPageProps, from: string) => {
    seen.page = page;
    seen.from = from;
    const action: ComposerAction = { placementId: "module/voice/call", icon: "call", name: "Call", label: "Call Persona", primary: true, onClick: () => {}, attributes: { "data-testid": "composer-voice" } };
    return { action, slot: <div data-testid="starter-slot" /> };
  },
}));
vi.mock("../lib/router", async (load) => ({ ...await load<typeof import("../lib/router")>(), navigate: (r: unknown) => {
  if (seen.navigateThrows) throw new Error("the router broke");
  seen.navigated.push(r);
} }));
vi.mock("./shell/chat/ChatView", () => ({ ChatView: () => <div data-chat-view /> }));
vi.mock("./assistant/Persona", async (load) => ({
  ...await load<typeof import("./assistant/Persona")>(), usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null,
}));
vi.mock("./assistant/Readiness", () => ({
  useReadinessGate: () => ({ readiness: null }), ReadinessCard: () => null, ChatOnlyNote: () => null, FailureCard: () => <div data-testid="failure-card" />,
}));

let host: HTMLDivElement;
let root: Root;
let posts: Record<string, unknown>[];
let answer: () => Response;

beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
  resetRoster();
  resetManagerChoice();
  reset();
  setToken("test-credential");
  Object.assign(getState(), { loaded: true, assistant: { machine_id: "server", main: "", conversations: [] }, assistantError: null });
  seen.page = null;
  seen.from = "";
  seen.navigated = [];
  seen.navigateThrows = false;
  posts = [];
  answer = () => new Response(JSON.stringify({ session: { machine_id: "server", session_id: "c-new", assistant: true, status: "idle" } }), { status: 200 });
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    if (String(url).endsWith("/assistant/conversations") && init?.method === "POST") {
      posts.push(JSON.parse(String(init.body)));
      return answer();
    }
    return new Promise<Response>(() => {});
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  reset();
  resetRoster();
  resetManagerChoice();
  vi.unstubAllGlobals();
});

describe("a call from the new-conversation page", () => {
  it("offers the module's action at the composer and opens a new conversation with no first message", async () => {
    await act(async () => root.render(<PersonaAssistant fresh onToggleSidebar={() => {}} />));
    expect(seen.from).toBe("starter.trailingAction");
    expect(seen.page).toMatchObject({ label: "Persona", canStart: true });
    expect(host.querySelector('[data-testid="composer-voice"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="starter-slot"]')).not.toBeNull();
    let opened: unknown;
    await act(async () => {
      opened = await seen.page!.open(() => true);
    });
    expect(opened).toMatchObject({ machine_id: "server", session_id: "c-new" });
    expect(posts).toHaveLength(1);
    expect(posts[0]!.prompt).toBe("");
    expect(posts[0]).not.toHaveProperty("main");
    expect(posts[0]).not.toHaveProperty("images");
    expect(seen.navigated).toEqual([expect.objectContaining({ name: "persona", sid: "c-new" })]);
  });

  it("calls the main conversation from the main page before there is one", async () => {
    await act(async () => root.render(<PersonaAssistant onToggleSidebar={() => {}} />));
    expect(seen.page).toMatchObject({ canStart: true });
    await act(async () => {
      await seen.page!.open(() => true);
    });
    expect(posts).toEqual([expect.objectContaining({ prompt: "", main: true })]);
    expect(seen.navigated).toHaveLength(1);
  });

  it("stays on the page when the call was hung up while the conversation opened, and starts none once hung up", async () => {
    await act(async () => root.render(<PersonaAssistant fresh onToggleSidebar={() => {}} />));
    let opened: unknown = "unset";
    let wanted = true;
    let answer!: (r: Response) => void;
    answer = () => {};
    const posted = new Promise<void>((done) => {
      vi.mocked(fetch).mockImplementationOnce(async (_url, init) => {
        posts.push(JSON.parse(String((init as RequestInit).body)));
        done();
        return new Promise<Response>((r) => (answer = r));
      });
    });
    let settled!: Promise<unknown>;
    act(() => void (settled = seen.page!.open(() => wanted)));
    await act(async () => posted);
    wanted = false; // hung up while the hub opens it
    await act(async () => {
      answer(new Response(JSON.stringify({ session: { machine_id: "server", session_id: "c-late", assistant: true, status: "idle" } }), { status: 200 }));
      opened = await settled;
    });
    expect(opened).toBeNull();
    expect(posts).toHaveLength(1);
    expect(seen.navigated).toEqual([]);
    // hung up before anything went: nothing is asked of the hub
    await act(async () => {
      opened = await seen.page!.open(() => false);
    });
    expect(opened).toBeNull();
    expect(posts).toHaveLength(1);
  });

  // the box lets a send through, then a call's start holds it before the send gets to the page (Composer awaits its
  // encodings first, with the box's state of the click): the page refuses it, and its words stay in the box
  it("refuses a send that slipped past the box just before a call's start held it", async () => {
    await act(async () => root.render(<PersonaAssistant fresh onToggleSidebar={() => {}} />));
    const box = host.querySelector("textarea")!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(box, "Plan my weekend");
      box.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const send = host.querySelector<HTMLButtonElement>('button[aria-label="Send"]')!;
    await act(async () => {
      seen.page!.calling("opening");
      send.click();
    });
    await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
    expect(posts).toHaveLength(0);
    expect(host.querySelector("textarea")!.value).toBe("Plan my weekend");
    expect(host.querySelector("textarea")!.disabled).toBe(true);
    // the call ends: the box takes the words again
    act(() => seen.page!.calling(null));
    expect(host.querySelector("textarea")!.disabled).toBe(false);
  });

  // only a start that did not happen says so: a slip after it started (moving the page) never shows a failed start
  it("settles with the conversation it started even when moving to it slips", async () => {
    seen.navigateThrows = true;
    await act(async () => root.render(<PersonaAssistant fresh onToggleSidebar={() => {}} />));
    let opened: unknown;
    await act(async () => {
      opened = await seen.page!.open(() => true);
    });
    expect(opened).toMatchObject({ session_id: "c-new" });
    expect(host.querySelector('[data-testid="failure-card"]')).toBeNull();
  });

  it("says why when the start is refused, and settles with nothing to call", async () => {
    answer = () => new Response(JSON.stringify({ error: "no launcher", code: "launcher_missing" }), { status: 409 });
    await act(async () => root.render(<PersonaAssistant fresh onToggleSidebar={() => {}} />));
    let opened: unknown = "unset";
    await act(async () => {
      opened = await seen.page!.open(() => true);
    });
    expect(opened).toBeNull();
    expect(seen.navigated).toEqual([]);
    expect(host.querySelector('[data-testid="failure-card"]')).not.toBeNull();
  });
});
