// @vitest-environment jsdom
// Lazy scheduled-task fallback for conversation origins on hubs that omit `Session.origin` (#25038).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { autoOrigin, type TaskChatFallback } from "./conversation-origins";
import type { Session } from "./types";

const hub = vi.hoisted(() => ({
  conn: "online" as "connecting" | "online" | "offline",
  manager: "assistant",
  owner: "owner-1",
  tasks: [] as Array<Record<string, unknown>>,
  runs: [] as Array<Record<string, unknown>>,
  runs404: false,
  reads: [] as string[],
  events: new Map<string, Set<(msg: Record<string, unknown>) => void>>(),
  storeListeners: new Set<() => void>(),
  ownerListeners: new Set<() => void>(),
}));

vi.mock("./api", async (original) => {
  const real = await original<typeof import("./api")>();
  return {
    ...real,
    getToken: () => "tok-test",
    credentialOwner: () => hub.owner,
    subscribeCredentialOwner: (l: () => void) => {
      hub.ownerListeners.add(l);
      return () => void hub.ownerListeners.delete(l);
    },
    api: vi.fn(async (path: string) => {
      hub.reads.push(`${hub.manager}:${path}`);
      if (path === "/assistant/tasks") return { tasks: hub.tasks };
      if (path === "/assistant/runs") {
        if (hub.runs404) throw new real.ApiError(404, "not found", {});
        return { runs: hub.runs };
      }
      throw new real.ApiError(404, "not found", {});
    }),
  };
});

vi.mock("./manager-choice", async (original) => {
  const real = await original<typeof import("./manager-choice")>();
  return {
    ...real,
    chosenManager: () => (hub.manager === "assistant" ? null : hub.manager),
    shownManager: () => hub.manager,
    useShownManager: () => hub.manager,
    stampedHeaders: (m?: string) => (m ? { "X-Persona-Manager": m } : undefined),
  };
});

vi.mock("./store", async (original) => {
  const real = await original<typeof import("./store")>();
  const { useSyncExternalStore } = await import("react");
  return {
    ...real,
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T =>
      useSyncExternalStore(
        (l) => (hub.storeListeners.add(l), () => void hub.storeListeners.delete(l)),
        () => select({ ...real.getState(), conn: hub.conn } as ReturnType<typeof real.getState>),
      ),
    onHubEvent: (type: string, listener: (msg: Record<string, unknown>) => void) => {
      let set = hub.events.get(type);
      if (!set) {
        set = new Set();
        hub.events.set(type, set);
      }
      set.add(listener);
      return () => void set!.delete(listener);
    },
  };
});

import { forgetTaskChatFallback, noteTaskChatSchedule } from "./task-chat-fallback";
import { useTaskChatFallback } from "./task-chat-origins";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const conv = (id: string, extra: Partial<Session> = {}): Session => ({
  machine_id: "hub",
  session_id: id,
  title: id,
  cwd: "",
  status: "idle",
  assistant: true,
  ...extra,
} as Session);

let host: HTMLDivElement;
let root: Root;
let latest: TaskChatFallback | undefined;

function Probe({ conversations, main = "main", background = "bg" }: { conversations: Session[]; main?: string; background?: string }) {
  latest = useTaskChatFallback(conversations, main, background);
  return null;
}

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

const emit = async (type: string, msg: Record<string, unknown> = {}) => {
  await act(async () => {
    hub.events.get(type)?.forEach((l) => l({ type, ...msg }));
  });
  await flush();
};

beforeEach(() => {
  forgetTaskChatFallback();
  hub.conn = "online";
  hub.manager = "assistant";
  hub.owner = "owner-1";
  hub.tasks = [];
  hub.runs = [];
  hub.runs404 = false;
  hub.reads = [];
  latest = undefined;
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  forgetTaskChatFallback();
});

describe("useTaskChatFallback (#25038)", () => {
  it("issues zero requests when all non-main/non-background conversations carry origin or while offline", async () => {
    const marked = [conv("main"), conv("bg"), conv("a", { origin: "user" }), conv("b", { origin: "task" })];
    act(() => root.render(<Probe conversations={marked} />));
    await flush();
    expect(hub.reads).toEqual([]);
    expect(latest).toBeUndefined();

    hub.conn = "connecting";
    act(() => root.render(<Probe conversations={[conv("main"), conv("unmarked")]} />));
    await flush();
    expect(hub.reads).toEqual([]);
    expect(latest).toBeUndefined();
  });

  it("loads /assistant/tasks and /assistant/runs when unmarked conversations exist on an online hub", async () => {
    hub.tasks = [{ id: "t1", title: "Morning Brief", run_session_id: "s-task" }];
    hub.runs = [{ ref_id: "t1", session_id: "s-run" }];
    const list = [conv("main"), conv("s-task"), conv("s-run"), conv("s-plain")];
    act(() => root.render(<Probe conversations={list} />));
    await flush();

    expect(hub.reads).toEqual(["assistant:/assistant/tasks", "assistant:/assistant/runs"]);
    expect(autoOrigin(list[1], "bg", latest)).toBe("task");
    expect(autoOrigin(list[2], "bg", latest)).toBe("task");
    expect(autoOrigin(list[3], "bg", latest)).toBeUndefined();
  });

  it("still marks task chats from /assistant/tasks when /assistant/runs returns 404", async () => {
    hub.tasks = [{ id: "t1", title: "Daily Check", run_session_id: "s-task" }];
    hub.runs404 = true;
    const list = [conv("main"), conv("s-task")];
    act(() => root.render(<Probe conversations={list} />));
    await flush();

    expect(autoOrigin(list[1], "bg", latest)).toBe("task");
  });

  it("refreshes on assistant_schedule and non-resumed hello, ignores resumed hello, and refreshes when new unmarked chats appear", async () => {
    hub.tasks = [{ id: "t1", title: "Daily Check", run_session_id: "s-1" }];
    const initial = [conv("main"), conv("s-1")];
    act(() => root.render(<Probe conversations={initial} />));
    await flush();
    expect(hub.reads).toHaveLength(2);

    // Resumed hello does not force a re-read.
    await emit("hello", { resumed: true });
    expect(hub.reads).toHaveLength(2);

    // Schedule update refreshes and discovers the new run session.
    hub.tasks = [{ id: "t1", title: "Daily Check", run_session_id: "s-2" }];
    await emit("assistant_schedule");
    expect(hub.reads).toHaveLength(4);
    expect(autoOrigin(conv("s-2"), "bg", latest)).toBe("task");

    // Non-resumed hello also refreshes.
    await emit("hello", { resumed: false });
    expect(hub.reads).toHaveLength(6);

    // A new unmarked conversation appearing triggers a refresh.
    act(() => root.render(<Probe conversations={[conv("main"), conv("s-1"), conv("s-3")]} />));
    await flush();
    expect(hub.reads).toHaveLength(8);
  });

  it("isolates cached schedules by manager and accepts seeded reads from Routines", async () => {
    noteTaskChatSchedule("owner-1", "assistant", {
      tasks: [{ id: "t1", title: "Seeded", run_session_id: "s-seeded" }],
    });
    const list = [conv("main"), conv("s-seeded")];
    act(() => root.render(<Probe conversations={list} />));
    await flush();
    expect(autoOrigin(list[1], "bg", latest)).toBe("task");

    // Switching to another manager does not leak the first manager's task ids.
    hub.manager = "m-2";
    hub.tasks = [{ id: "t2", title: "Other", run_session_id: "s-other" }];
    act(() => root.render(<Probe conversations={[conv("main"), conv("s-seeded"), conv("s-other")]} />));
    await flush();
    expect(autoOrigin(conv("s-seeded"), "bg", latest)).toBeUndefined();
    expect(autoOrigin(conv("s-other"), "bg", latest)).toBe("task");
  });
});
