// @vitest-environment jsdom
// Locate current conversation in sidebar button in ChatView Header:
// placement (left of overview list button), accessible label & hover/focus tooltip,
// exact machineId+sessionId identity (title ignored), and one-shot non-sticky behavior.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, Session } from "../../lib/types";
import type { SidebarLocateRequest } from "../../lib/sidebar-api";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (query: string) => ({
    media: query,
    matches: /pointer: *fine|hover: *hover/.test(query),
    addEventListener() {},
    removeEventListener() {},
  });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
});

const transcript = vi.hoisted(() => ({ items: [] as Item[], loading: false, error: "", hasMore: false, streaming: "", loadingEarlier: false }));
vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }) }));

const { Header } = await import("../shell/chat/ChatView");
const { clearSidebarLocate, getPendingSidebarLocate, onSidebarLocate } = await import("../../lib/sidebar-api");
const { reset } = await import("../../lib/store");
const { initI18n, t } = await import("../../i18n");
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("zh-Hans");
  clearSidebarLocate();
  vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } })));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  clearSidebarLocate();
  reset();
  vi.unstubAllGlobals();
});

describe("ChatView locate-in-sidebar toolbar button", () => {
  it("renders immediately left of the session overview button with accessible label, tooltip, and non-sticky state", () => {
    const session: Session = {
      machine_id: "mac-a",
      session_id: "sess-1",
      title: "General Greeting",
      cwd: "/code/persona",
      status: "idle",
      state: "idle",
    };
    act(() => {
      root.render(
        <Header
          session={session}
          title={session.title!}
          machineName="Mac A"
          siblings={[]}
          onInterrupt={() => {}}
          overview={{ id: "ov", open: false, toggle: () => {} }}
        />,
      );
    });

    const btn = host.querySelector<HTMLButtonElement>('[data-testid="chat-locate-in-sidebar"]');
    const tip = host.querySelector<HTMLElement>('[data-testid="chat-locate-in-sidebar-tip"]');
    const overviewBtn = host.querySelector<HTMLButtonElement>("[data-session-overview-trigger]");

    expect(btn).not.toBeNull();
    expect(overviewBtn).not.toBeNull();
    expect(btn!.getAttribute("aria-label")).toBe("在侧栏定位当前对话");
    expect(btn!.getAttribute("title")).toBeNull();
    expect(btn!.getAttribute("aria-pressed")).toBeNull();
    expect(tip?.textContent).toBe("在侧栏定位当前对话");
    expect(tip?.className).toContain("peer-hover/header:visible");
    expect(tip?.className).toContain("peer-focus-visible/header:visible");

    // Placed immediately to the left of the overview list icon in DOM order.
    expect(btn!.compareDocumentPosition(overviewBtn!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    // Clicking stays one-shot (no sticky active styling).
    act(() => btn!.click());
    expect(btn!.getAttribute("aria-pressed")).toBeNull();
    expect(getPendingSidebarLocate()).toMatchObject({
      key: "s:mac-a/sess-1",
      session: { machineId: "mac-a", sessionId: "sess-1" },
    });
  });

  it("distinguishes identically titled Agent sessions on different machines by machineId and sessionId", () => {
    const received: SidebarLocateRequest[] = [];
    const off = onSidebarLocate((req) => received.push(req));

    const first: Session = {
      machine_id: "mac-1",
      session_id: "same-1",
      title: "General Greeting",
      cwd: "/repo-a",
      status: "idle",
      state: "idle",
    };
    const second: Session = {
      machine_id: "mac-2",
      session_id: "same-2",
      title: "General Greeting",
      cwd: "/repo-b",
      status: "idle",
      state: "idle",
    };

    act(() => {
      root.render(<Header session={first} title="General Greeting" machineName="Mac 1" siblings={[]} onInterrupt={() => {}} />);
    });
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="chat-locate-in-sidebar"]')!.click());
    clearSidebarLocate();

    act(() => {
      root.render(<Header session={second} title="General Greeting" machineName="Mac 2" siblings={[]} onInterrupt={() => {}} />);
    });
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="chat-locate-in-sidebar"]')!.click());
    off();

    expect(received.map((r) => ({ key: r.key, session: r.session }))).toEqual([
      { key: "s:mac-1/same-1", session: { machineId: "mac-1", sessionId: "same-1" } },
      { key: "s:mac-2/same-2", session: { machineId: "mac-2", sessionId: "same-2" } },
    ]);
  });

  it("targets persona / j:<sid> for assistant conversations and stays hidden inside side panel chrome", () => {
    const mainConv: Session = {
      machine_id: "hub",
      session_id: "main-1",
      title: "Persona",
      cwd: "",
      status: "idle",
      state: "idle",
      assistant: true,
    };
    act(() => {
      root.render(<Header session={mainConv} title="Persona" machineName="Hub" assistant main siblings={[]} onInterrupt={() => {}} />);
    });
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="chat-locate-in-sidebar"]')!.click());
    expect(getPendingSidebarLocate()?.key).toBe("persona");

    clearSidebarLocate();
    const secondary: Session = { ...mainConv, session_id: "conv-2", title: "Weekly Sync" };
    act(() => {
      root.render(<Header session={secondary} title="Weekly Sync" machineName="Hub" assistant siblings={[]} onInterrupt={() => {}} />);
    });
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="chat-locate-in-sidebar"]')!.click());
    expect(getPendingSidebarLocate()?.key).toBe("j:conv-2");

    // Side panel chrome omits the sidebar locate button.
    act(() => {
      root.render(
        <Header
          session={secondary}
          title="Weekly Sync"
          machineName="Hub"
          assistant
          siblings={[]}
          onInterrupt={() => {}}
          panel={{ kind: "task", onClose: () => {} }}
        />,
      );
    });
    expect(host.querySelector('[data-testid="chat-locate-in-sidebar"]')).toBeNull();
    expect(t("chat-chatview.locate_in_sidebar")).toBe("在侧栏定位当前对话");
  });
});
