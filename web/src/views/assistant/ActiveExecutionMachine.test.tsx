// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { prepareConversationSwitch } from "../../lib/conversation-switch";
import { conversationPage } from "../../lib/conversation-page";
import { getState, reset } from "../../lib/store";
import type { Machine, Session } from "../../lib/types";
import { Header } from "../shell/chat/ChatView";
import { PersonaRow, SessionRow } from "../shell/navigation/SidebarRows";
import { SidebarRowHoverHost } from "../SidebarRowHover";
import { History } from "./History";
import "../../test/agent-menu";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const machines: Machine[] = [
  { id: "origin-mac", name: "Origin Mac", online: true },
  { id: "studio-box", name: "Studio Box", online: true },
];

const switchedChat: Session = {
  machine_id: "origin-mac",
  execution_machine_id: "studio-box",
  session_id: "conv-switched",
  title: "Cross-machine chat",
  cwd: "/home/user/.persona/assistant",
  status: "idle",
  state: "idle",
  assistant: true,
  updated_at: "2026-12-04T02:00:00Z",
};

const localChat: Session = {
  machine_id: "origin-mac",
  session_id: "conv-local",
  title: "Local chat",
  cwd: "/home/user/.persona/assistant",
  status: "idle",
  state: "idle",
  assistant: true,
  updated_at: "2026-12-04T01:00:00Z",
};

const common = {
  reg: () => () => {},
  hover: () => {},
  active: false,
  go: () => (e: React.MouseEvent) => e.preventDefault(),
};

let root: Root;
let host: HTMLDivElement;

const json = (data: unknown) => new Response(JSON.stringify(data), { headers: { "Content-Type": "application/json" } });

beforeEach(() => {
  localStorage.clear();
  reset();
  getState().machines = machines;
  getState().assistant = {
    machine_id: "origin-mac",
    main: "conv-switched",
    conversations: [switchedChat, localChat],
  };
  getState().sessions = { "origin-mac": [switchedChat, localChat] };
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  vi.stubGlobal("matchMedia", (media: string) => ({ matches: media !== "(max-width: 1023px)" && media !== "(max-width: 639px)", media, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    const path = new URL(url, location.href).pathname;
    if (path.endsWith("/segments")) return json({ enabled: true, epoch: 2 });
    if (path.endsWith("/assistant")) return json({ machine_id: "origin-mac", main: "conv-switched", conversations: [switchedChat, localChat] });
    return json({});
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("active execution machine presentation in Web UI", () => {
  it("displays the active execution computer in sidebar rows while keeping logical routes", () => {
    act(() => root.render(
      <>
        <PersonaRow active={false} go={common.go} main={switchedChat} row />
        <SessionRow
          {...common}
          s={switchedChat}
          k="j:conv-switched"
          to={conversationPage(switchedChat.session_id, switchedChat.machine_id)}
          label="Cross-machine chat"
          showState={false}
        />
        <SessionRow
          {...common}
          s={localChat}
          k="j:conv-local"
          to={conversationPage(localChat.session_id, localChat.machine_id)}
          label="Local chat"
          showState={false}
        />
      </>,
    ));

    const mainRow = host.querySelector<HTMLAnchorElement>("[data-main-chat-row]")!;
    expect(mainRow.querySelector("[data-execution-machine='studio-box']")?.textContent).toBe("Studio Box");

    const links = [...host.querySelectorAll<HTMLAnchorElement>("a")];
    const switchedRow = links.find((a) => a.textContent?.includes("Cross-machine chat"))!;
    expect(switchedRow.querySelector("[data-execution-machine='studio-box']")?.textContent).toBe("Studio Box");
    expect(switchedRow.getAttribute("href")).toContain("/persona/conv-switched");
    expect(switchedRow.getAttribute("href")).not.toContain("studio-box");

    const localRow = links.find((a) => a.textContent?.includes("Local chat"))!;
    expect(localRow.querySelector("[data-execution-machine]")).toBeNull();
  });

  it("shows the active execution computer in the sidebar hover card", async () => {
    vi.useFakeTimers();
    try {
      vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ top: 100, right: 260, height: 32 } as DOMRect);
      vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(200);
      act(() => root.render(
        <>
          <aside data-sidebar-root>
            <SessionRow
              {...common}
              s={switchedChat}
              k="j:conv-switched"
              to={conversationPage(switchedChat.session_id, switchedChat.machine_id)}
              label="Cross-machine chat"
              showState={false}
            />
          </aside>
          <SidebarRowHoverHost />
        </>,
      ));
      const row = host.querySelector<HTMLAnchorElement>("aside a")!;
      act(() => row.dispatchEvent(new PointerEvent("pointerover", { pointerType: "mouse", bubbles: true, relatedTarget: document.body })));
      await act(async () => { vi.advanceTimersByTime(300); });
      await act(async () => { await vi.dynamicImportSettled(); });

      const card = document.querySelector<HTMLElement>("[data-sidebar-row-hover-card]")!;
      const labels = [...card.querySelectorAll("dt")].map((dt) => [dt.textContent, dt.nextElementSibling?.textContent]);
      expect(labels).toContainEqual([t("sidebar-row-hover.computer"), "Studio Box"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("shows the active execution computer pill in the assistant chat header only when switched", () => {
    act(() => root.render(
      <Header
        session={switchedChat}
        title="Cross-machine chat"
        machineName="Studio Box"
        assistant
        siblings={[]}
        onInterrupt={() => {}}
      />,
    ));
    const badge = host.querySelector<HTMLElement>("[data-assistant-execution-machine='studio-box']");
    expect(badge?.textContent).toBe("Studio Box");
    expect(badge?.getAttribute("title")).toBe(t("chat-chatview.running_on_computer", { computer: "Studio Box" }));

    act(() => root.render(
      <Header
        session={localChat}
        title="Local chat"
        machineName="Origin Mac"
        assistant
        siblings={[]}
        onInterrupt={() => {}}
      />,
    ));
    expect(host.querySelector("[data-assistant-execution-machine]")).toBeNull();
  });

  it("shows the active execution computer in All chats rows while preserving logical links", async () => {
    await act(async () => {
      root.render(<History onToggleSidebar={() => {}} />);
    });
    await act(async () => {
      await Promise.resolve();
    });

    const badges = host.querySelectorAll<HTMLElement>("[data-execution-machine='studio-box']");
    expect(badges.length).toBe(1);
    expect(badges[0].textContent).toBe("Studio Box");

    const switchedLink = [...host.querySelectorAll<HTMLAnchorElement>("a")].find((a) => a.getAttribute("href")?.includes("conv-switched"))!;
    expect(switchedLink.getAttribute("href")).toContain("/persona/conv-switched");
    expect(switchedLink.getAttribute("href")).not.toContain("studio-box");
  });

  it("keeps logical source_machine_id and defaults target machine_id to active execution_machine_id in prepareConversationSwitch", async () => {
    const reqDefault = await prepareConversationSwitch(switchedChat, { launcher: "codex", model: "gpt-5" });
    expect(reqDefault.source_machine_id).toBe("origin-mac");
    expect(reqDefault.machine_id).toBe("studio-box");

    const reqBack = await prepareConversationSwitch(switchedChat, { launcher: "claude" }, "origin-mac");
    expect(reqBack.source_machine_id).toBe("origin-mac");
    expect(reqBack.machine_id).toBe("origin-mac");

    const fetchCalls = vi.mocked(fetch).mock.calls.map(([u]) => String(u));
    expect(fetchCalls.every((u) => u.includes("machine_id=origin-mac"))).toBe(true);
  });

  it("hides the execution badge when a migrated chat runs on the assistant home computer and omits zero updated_at dates", async () => {
    const migratedMachines: Machine[] = [
      { id: "target-hub", name: "Target Hub Workstation", online: true },
      { id: "studio-box", name: "Studio Box Long Name", online: true },
    ];
    const migratedMain: Session = {
      machine_id: "retired-hub",
      execution_machine_id: "target-hub",
      session_id: "conv-migrated-main",
      title: "Persona",
      cwd: "/home/user/.persona/assistant",
      status: "idle",
      state: "idle",
      assistant: true,
      updated_at: "2026-12-06T02:00:00Z",
    };
    const migratedZeroDate: Session = {
      machine_id: "retired-hub",
      execution_machine_id: "target-hub",
      session_id: "conv-migrated-offline",
      title: "Offline migrated chat",
      cwd: "",
      status: "offline",
      state: "offline",
      assistant: true,
      updated_at: "0001-01-01T00:00:00Z",
    };
    const migratedElsewhere: Session = {
      machine_id: "retired-hub",
      execution_machine_id: "studio-box",
      session_id: "conv-migrated-elsewhere",
      title: "Switched away chat",
      cwd: "/home/user/.persona/assistant",
      status: "idle",
      state: "idle",
      assistant: true,
      updated_at: "2026-12-06T01:00:00Z",
    };
    getState().machines = migratedMachines;
    getState().assistant = {
      machine_id: "target-hub",
      main: "conv-migrated-main",
      conversations: [migratedMain, migratedZeroDate, migratedElsewhere],
    };
    getState().sessions = { "retired-hub": [migratedMain, migratedZeroDate, migratedElsewhere] };

    act(() => root.render(
      <>
        <PersonaRow active={false} go={common.go} main={migratedMain} row />
        <SessionRow
          {...common}
          s={migratedZeroDate}
          k="j:conv-migrated-offline"
          to={conversationPage(migratedZeroDate.session_id, migratedZeroDate.machine_id)}
          label="Offline migrated chat"
          showState={false}
        />
        <SessionRow
          {...common}
          s={migratedElsewhere}
          k="j:conv-migrated-elsewhere"
          to={conversationPage(migratedElsewhere.session_id, migratedElsewhere.machine_id)}
          label="Switched away chat"
          showState={false}
        />
        <Header
          session={migratedMain}
          title="Persona"
          machineName="Target Hub Workstation"
          assistant
          siblings={[]}
          onInterrupt={() => {}}
        />
      </>,
    ));

    const mainRow = host.querySelector<HTMLAnchorElement>("[data-main-chat-row]")!;
    expect(mainRow.querySelector("[data-execution-machine]")).toBeNull();
    expect(host.querySelector("[data-assistant-execution-machine]")).toBeNull();

    const links = [...host.querySelectorAll<HTMLAnchorElement>("a")];
    const offlineRow = links.find((a) => a.textContent?.includes("Offline migrated chat"))!;
    expect(offlineRow.querySelector("[data-execution-machine]")).toBeNull();
    expect(offlineRow.querySelector("time")).toBeNull();

    const elsewhereRow = links.find((a) => a.textContent?.includes("Switched away chat"))!;
    const badge = elsewhereRow.querySelector<HTMLElement>("[data-execution-machine='studio-box']");
    expect(badge?.textContent).toBe("Studio Box Long Name");
    expect(badge?.getAttribute("title")).toBe(t("chat-chatview.running_on_computer", { computer: "Studio Box Long Name" }));
  });
});
