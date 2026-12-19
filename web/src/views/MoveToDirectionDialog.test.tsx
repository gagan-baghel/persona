// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { DIRECTION_SESSIONS_FEATURE, resetDirectionSessions, type DirectionFilingTarget } from "../lib/direction-sessions";
import { resetDirectionTree, type Direction } from "../lib/direction-tree";
import { reset } from "../lib/store";
import type { Session } from "../lib/types";
import type { ToastAction } from "../ui/atoms";
import { agentRowMenuItems } from "./AgentRowMenu";
import { conversationMenuItems } from "./ConversationMenuItems";
import { MoveToDirectionDialog } from "./MoveToDirectionDialog";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

const DIRECTIONS: Direction[] = [
  { id: "lead-a", name: "Product", counts: { working: 0, needs_you: 0, stuck: 0, review: 0 }, running: false, tasks: [] },
  { id: "lead-b", name: "Infra", counts: { working: 0, needs_you: 0, stuck: 0, review: 0 }, running: false, tasks: [] },
];

const SESSION: Session = {
  machine_id: "mac",
  session_id: "sess-1",
  title: "Investigate cache",
  cwd: "/code/app",
  status: "idle",
  state: "working",
};

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetDirectionSessions();
  resetDirectionTree();
  reset();
  vi.unstubAllGlobals();
});

describe("MoveToDirectionDialog & menu integration", () => {
  it("files a session and Undo sends previous verbatim including explicit null", async () => {
    const calls: { mid: string; sid: string; target: DirectionFilingTarget }[] = [];
    const notices: { message: string; tone: string; action?: ToastAction }[] = [];
    const onRefresh = vi.fn();
    const onClose = vi.fn();

    const onFile = vi.fn(async (mid: string, sid: string, target: DirectionFilingTarget) => {
      calls.push({ mid, sid, target });
      if (calls.length === 1) return { direction: target, previous: null, changed: true };
      return { direction: null, previous: "lead-a", changed: true };
    });

    act(() => {
      root.render(
        <MoveToDirectionDialog
          open
          session={SESSION}
          directions={DIRECTIONS}
          onClose={onClose}
          onFile={onFile}
          onRefresh={onRefresh}
          onNotify={(message, tone, action) => notices.push({ message, tone, action })}
        />,
      );
    });
    await flush();

    const pickA = document.querySelector<HTMLButtonElement>('[data-direction-choice="lead-a"]')!;
    expect(pickA).not.toBeNull();
    await act(async () => {
      pickA.click();
      await Promise.resolve();
    });
    await flush();

    expect(calls).toEqual([{ mid: "mac", sid: "sess-1", target: "lead-a" }]);
    expect(onRefresh).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(notices).toHaveLength(1);
    expect(notices[0].tone).toBe("ok");
    expect(notices[0].action).toBeDefined();

    // Run Undo: must send explicit null (previous === null)
    await act(async () => {
      notices[0].action!.run();
      await Promise.resolve();
    });
    await flush();

    expect(calls).toEqual([
      { mid: "mac", sid: "sess-1", target: "lead-a" },
      { mid: "mac", sid: "sess-1", target: null },
    ]);
    expect(onRefresh).toHaveBeenCalledTimes(2);
  });

  it("shows no Undo action when the hub reports changed: false", async () => {
    const notices: { message: string; tone: string; action?: ToastAction }[] = [];
    const onFile = vi.fn(async () => ({ direction: "", previous: "", changed: false }));

    act(() => {
      root.render(
        <MoveToDirectionDialog
          open
          session={SESSION}
          directions={DIRECTIONS}
          onClose={() => {}}
          onFile={onFile}
          onRefresh={() => {}}
          onNotify={(message, tone, action) => notices.push({ message, tone, action })}
        />,
      );
    });
    await flush();

    const ownBtn = document.querySelector<HTMLButtonElement>('[data-direction-choice=""]')!;
    await act(async () => {
      ownBtn.click();
      await Promise.resolve();
    });
    await flush();

    expect(notices).toHaveLength(1);
    expect(notices[0].tone).toBe("info");
    expect(notices[0].action).toBeUndefined();
  });

  it("wires Move to direction… in AgentMenus and ConversationMenuItems only when eligible", () => {
    const onMove = vi.fn();
    const withMove = agentRowMenuItems(SESSION, {
      pinned: false,
      muted: false,
      features: [DIRECTION_SESSIONS_FEATURE],
      onRename: () => {},
      onDelete: () => {},
      onLinkTodo: () => {},
      onMoveToDirection: onMove,
      canMoveToDirection: true,
    });
    const moveItem = withMove.find((i) => i.key === "move-to-direction");
    expect(moveItem).toBeDefined();
    moveItem!.onSelect();
    expect(onMove).toHaveBeenCalledWith(SESSION);

    const withoutMove = agentRowMenuItems(SESSION, {
      pinned: false,
      muted: false,
      features: [],
      onRename: () => {},
      onDelete: () => {},
      onMoveToDirection: onMove,
    });
    expect(withoutMove.find((i) => i.key === "move-to-direction")).toBeUndefined();

    // Conversation menu: offered for ordinary chats, omitted for main, leaders, and built-in background supervisor
    const onConvMove = vi.fn();
    const ordinaryConv = conversationMenuItems(SESSION, { main: false, onMoveToDirection: onConvMove });
    expect(ordinaryConv.find((i) => i.key === "move-to-direction")).toBeDefined();
    expect(conversationMenuItems(SESSION, { main: true, onMoveToDirection: onConvMove }).find((i) => i.key === "move-to-direction")).toBeUndefined();
    expect(conversationMenuItems(SESSION, { main: false, leader: true, onMoveToDirection: onConvMove }).find((i) => i.key === "move-to-direction")).toBeUndefined();
    expect(conversationMenuItems(SESSION, { main: false, builtIn: true, onMoveToDirection: onConvMove }).find((i) => i.key === "move-to-direction")).toBeUndefined();
  });
});
