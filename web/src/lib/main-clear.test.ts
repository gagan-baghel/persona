// Clearing the main conversation's context (#5095, guarded by #18013): /clear is the word alone; risky clears ask first,
// the action asks the hub, marks the page as cleared before the answer, goes to the main page, and offers the archive.
import { afterEach, describe, expect, it, vi } from "vitest";
const choice = vi.hoisted(() => ({ manager: null as string | null }));
const navigate = vi.hoisted(() => vi.fn());
const toast = vi.hoisted(() => vi.fn());
const drafts = vi.hoisted(() => ({ image: false }));
const view = vi.hoisted(() => ({ state: null as Record<string, unknown> | null }));
vi.mock("./manager-choice", async (orig) => ({ ...(await orig<typeof import("./manager-choice")>()), chosenManager: () => choice.manager }));
vi.mock("./router", async (orig) => ({ ...(await orig<typeof import("./router")>()), navigate }));
vi.mock("../ui/atoms", () => ({ toast }));
vi.mock("./composer-images-index", async (orig) => ({
  ...(await orig<typeof import("./composer-images-index")>()),
  hasImageDraft: () => drafts.image,
}));
vi.mock("./store", async (orig) => {
  const real = await orig<typeof import("./store")>();
  return { ...real, getState: () => (view.state ?? real.getState()) as ReturnType<typeof real.getState> };
});
import { ApiError } from "./api";
import { chooseManager } from "./manager-choice";
import { clearMainContext, forgetMainCleared, isClearCommand, isMainClearing, mainCleared, mainCommands } from "./main-clear";
import { mainClearNeedsConfirmation, type ClearDeps } from "./clear-main-context";

function deps(post: ClearDeps["post"] = () => Promise.resolve({ ok: true, archived: "c1" })) {
  const seen: { cleared: boolean[] } = { cleared: [] };
  const d = {
    post: vi.fn((expect: string) => {
      seen.cleared.push(mainCleared());
      return post(expect);
    }),
    refresh: vi.fn(() => Promise.resolve()),
    home: vi.fn(),
    toast: vi.fn(),
    confirm: vi.fn(() => Promise.resolve(true)),
    risk: vi.fn(() => ({ running: false, pending: false, attachments: false })),
  };
  return { d, seen };
}

afterEach(() => {
  forgetMainCleared();
  choice.manager = null;
  drafts.image = false;
  view.state = null;
  navigate.mockClear();
  toast.mockClear();
});

describe("/clear", () => {
  it("is the word alone, any case, without pictures", () => {
    expect(isClearCommand("/clear", 0)).toBe(true);
    expect(isClearCommand("  /CLEAR \n", 0)).toBe(true);
    expect(isClearCommand("/clear", 1)).toBe(false);
    expect(isClearCommand("/clear the table in my notes", 0)).toBe(false);
    expect(isClearCommand("/clea", 0)).toBe(false);
  });

  it("is the main conversation's one command, worded as an Agent's /clear", () => {
    expect(mainCommands().map((c) => [c.word, c.text])).toEqual([["/clear", "/clear"]]);
    expect(mainCommands()[0].confirm).toBeUndefined();
  });

  it("asks only while a reply runs, cards wait, or attachments are staged", () => {
    expect(mainClearNeedsConfirmation({ running: false, pending: false, attachments: false })).toBe(false);
    expect(mainClearNeedsConfirmation({ running: true, pending: false, attachments: false })).toBe(true);
    expect(mainClearNeedsConfirmation({ running: false, pending: true, attachments: false })).toBe(true);
    expect(mainClearNeedsConfirmation({ running: false, pending: false, attachments: true })).toBe(true);
  });
});

describe("clearMainContext", () => {
  it("asks the hub for the one this device shows, then goes to the main page and offers the archived chat", async () => {
    const { d, seen } = deps();
    expect(await clearMainContext("c1", d)).toBe(true);
    expect(d.post).toHaveBeenCalledWith("c1");
    expect(seen.cleared).toEqual([true]);
    expect(mainCleared()).toBe(true);
    expect(d.refresh).toHaveBeenCalled();
    expect(d.home).toHaveBeenCalled();
    expect(d.toast).toHaveBeenCalledWith(expect.any(String), "ok", expect.objectContaining({
      durationMs: 8000,
      label: expect.any(String),
    }));
    const action = d.toast.mock.calls.find(([, tone]) => tone === "ok")?.[2];
    action!.run();
    expect(navigate).toHaveBeenCalled();
    expect(d.confirm).not.toHaveBeenCalled();
  });

  it("forwards the archive action through the production toast adapter", async () => {
    const { d } = deps();
    expect(await clearMainContext("c1", {
      post: d.post,
      refresh: d.refresh,
      home: d.home,
      confirm: d.confirm,
      risk: d.risk,
    })).toBe(true);
    expect(toast).toHaveBeenCalledWith(expect.any(String), "ok", expect.objectContaining({
      durationMs: 8000,
      label: expect.any(String),
    }));
  });

  it("asks first when the main chat is still running or has unsent attachments", async () => {
    const { d } = deps();
    d.risk.mockReturnValue({ running: false, pending: false, attachments: true });
    d.confirm.mockResolvedValueOnce(false);
    expect(await clearMainContext("c1", d)).toBe(false);
    expect(d.confirm).toHaveBeenCalledOnce();
    expect(d.post).not.toHaveBeenCalled();

    d.confirm.mockResolvedValueOnce(true);
    expect(await clearMainContext("c1", d)).toBe(true);
    expect(d.post).toHaveBeenCalledOnce();
  });

  it("uses the synchronous image marker before a reloaded composer hydrates", async () => {
    const { d } = deps();
    drafts.image = true;
    view.state = { assistant: { machine_id: "m" }, sessions: { m: [] }, interactions: [] };
    expect(await clearMainContext("main", {
      post: d.post,
      refresh: d.refresh,
      home: d.home,
      toast: d.toast,
      confirm: d.confirm,
    })).toBe(true);
    expect(d.confirm).toHaveBeenCalledOnce();
    expect(d.post).toHaveBeenCalledWith("main");
  });

  it("another device changed the main conversation: shows what the hub has, says so, and the /clear is used up", async () => {
    const { d } = deps(() => Promise.reject(new ApiError(409, "changed", { code: "main_changed" })));
    expect(await clearMainContext("c1", d)).toBe(true);
    expect(mainCleared()).toBe(false);
    expect(d.refresh).toHaveBeenCalled();
    expect(d.home).toHaveBeenCalled();
    expect(d.toast).toHaveBeenCalledWith(expect.any(String), "info");
  });

  it("a failure says why and gives the /clear back; the page is not left marked", async () => {
    const { d } = deps(() => Promise.reject(new ApiError(503, "the assistant is offline", { error: "the assistant is offline" })));
    expect(await clearMainContext("c1", d)).toBe(false);
    expect(mainCleared()).toBe(false);
    expect(d.home).not.toHaveBeenCalled();
    expect(d.toast).toHaveBeenCalledWith(expect.stringContaining("the assistant is offline"), "error");
  });

  it("marks only the manager it was cleared under: another assistant's empty main page is the ordinary one", async () => {
    choice.manager = "m-home";
    await clearMainContext("c1", deps().d);
    expect(mainCleared()).toBe(true);
    expect(mainCleared("m-work")).toBe(false);
    choice.manager = "m-work";
    expect(mainCleared()).toBe(false);
    expect(mainCleared("m-home")).toBe(true);
  });

  it("a second clear while the first is on its way does nothing", async () => {
    let done!: () => void;
    const { d } = deps(() => new Promise<void>((resolve) => (done = resolve)));
    const first = clearMainContext("c1", d);
    expect(await clearMainContext("c1", d)).toBe(true);
    await vi.waitFor(() => expect(done).toBeTypeOf("function"));
    done();
    expect(await first).toBe(true);
    expect(d.post).toHaveBeenCalledTimes(1);
  });

  it("releases a clear whose manager changed while the action module was loading", async () => {
    const { d } = deps();
    const first = clearMainContext("c1", d);
    chooseManager("other-manager");
    try {
      expect(await first).toBe(false);
      expect(d.post).not.toHaveBeenCalled();
      expect(isMainClearing("c1")).toBe(false);
    } finally {
      chooseManager(null);
    }
  });
});
