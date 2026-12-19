// @vitest-environment jsdom
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError } from "./api";
import { AGENT_ARCHIVES_FEATURE, archivedNow, noteArchived, noteArchivedList } from "./agent-archives";
import { SESSIONS_LOOKUP_FEATURE } from "./runtime-list";
import { exactSession, MISSING_RETRIES, SessionDetailLoader, UnsupportedSessionLookup, useRuntimeSession, type DetailState } from "./runtime-session";
import { getState, reset, upsertSession } from "./store";
import type { Session } from "./types";
import { t } from "../i18n";

vi.mock("./api", async (original) => ({ ...await original<typeof import("./api")>(), api: vi.fn() }));
const row = (title = "Full session"): Session => ({ machine_id: "demo", session_id: "row/with/slashes", title, cwd: "/demo", status: "idle", state: "idle", background: [{ id: "bg", kind: "shell" }], subagents: [], workflows: [], queued: ["Queued demo instruction"], permission_mode: "default", effort: "high" });
const page = (sessions: Session[] = [row()]) => ({ sessions, remove: [], has_more: false, revision: "checkpoint", total: sessions.length });
const deferred = <T,>() => { let resolve!: (value: T) => void; const promise = new Promise<T>((done) => { resolve = done; }); return { promise, resolve }; };
const tick = async () => { for (let i = 0; i < 8; i++) await Promise.resolve(); };
let states: DetailState[];
let commit: ReturnType<typeof vi.fn<(row: Session) => void>>;
// every loader a test makes stops after it, so no quiet retry it scheduled reads during a later test
const made: SessionDetailLoader[] = [];
const loader = (lookup = true, cached: Session | null = row(), sid = "row/with/slashes") => {
  const model = new SessionDetailLoader("demo", sid, () => lookup, () => cached ?? undefined, commit, (state) => states.push(state));
  made.push(model);
  return model;
};
const RETIRED_IDS = ["ext.ses_retired_001", "legacy.ses_offline_001"];
const retiredRow = (sid: string): Session => ({
  ...row("Retired runtime history"), session_id: sid, status: "offline", state: "offline",
  agent: undefined, agent_label: undefined, source_kind: undefined, launcher: undefined,
  archived: true, read_only_reason: "Runtime disconnected", capabilities: { read: true },
});
const expectOnlySessionReads = () => {
  for (const [path, init] of vi.mocked(api).mock.calls) {
    expect(path.startsWith("/sessions")).toBe(true);
    expect(init?.method ?? "GET").toBe("GET");
  }
};
beforeEach(() => { vi.clearAllMocks(); states = []; commit = vi.fn(); vi.mocked(api).mockResolvedValue(page()); });
afterEach(() => { made.splice(0).forEach((model) => model.stop()); });

describe("exact full-session query", () => {
  it("uses exact machine/session identity and full projection without cursor/since", async () => {
    const full = await exactSession("demo", "row/with/slashes");
    expect(full).toEqual(row());
    const params = new URL(vi.mocked(api).mock.calls[0][0], "http://demo").searchParams;
    expect(Object.fromEntries(params)).toEqual({ summary: "0", limit: "50", machine_id: "demo", session_id: "row/with/slashes" });
  });
  it("reads the exact archived row directly via include_archived=1 and falls back to /info on older hubs", async () => {
    Object.assign(getState(), { features: [AGENT_ARCHIVES_FEATURE] });
    const archived = { ...row("Archived Codex"), archived: true, agent: "codex", read_only_reason: "Archived", capabilities: { read: true } };
    vi.mocked(api).mockResolvedValueOnce(page([archived]));
    try {
      expect(await exactSession("demo", "row/with/slashes")).toEqual(archived);
      expect(vi.mocked(api).mock.calls.map(([path]) => path)).toEqual([
        "/sessions?summary=0&limit=50&machine_id=demo&session_id=row%2Fwith%2Fslashes&include_archived=1",
      ]);
      vi.mocked(api).mockClear();
      vi.mocked(api).mockResolvedValueOnce(page([])).mockResolvedValueOnce(archived);
      expect(await exactSession("demo", "row/with/slashes")).toEqual(archived);
      expect(vi.mocked(api).mock.calls.map(([path]) => path)).toEqual([
        "/sessions?summary=0&limit=50&machine_id=demo&session_id=row%2Fwith%2Fslashes&include_archived=1",
        "/sessions/demo/row%2Fwith%2Fslashes/info",
      ]);
    } finally { vi.mocked(api).mockReset(); noteArchivedList([]); reset(); }
  });
  it("resolves a short-prefix link to a unique archived session", async () => {
    Object.assign(getState(), { features: [AGENT_ARCHIVES_FEATURE] });
    const fullId = "abcd1234-5678-90ab-cdef-1234567890ab";
    const archived = { ...row("Archived prefix"), session_id: fullId, archived: true, agent: "codex" };
    vi.mocked(api)
      .mockResolvedValueOnce(page([]))
      .mockRejectedValueOnce(new ApiError(404, "Not found", {}))
      .mockResolvedValueOnce({ sessions: [archived] });
    try {
      expect(await exactSession("demo", "abcd1234")).toEqual(archived);
      expect(vi.mocked(api).mock.calls.map(([path]) => path)).toEqual([
        "/sessions?summary=0&limit=50&machine_id=demo&session_id=abcd1234&include_archived=1",
        "/sessions/demo/abcd1234/info",
        "/sessions/archived?machine_id=demo",
      ]);
      expect(archivedNow("demo", fullId)).toBe(true);
    } finally { vi.mocked(api).mockReset(); noteArchivedList([]); reset(); }
  });
  it("uses the neutral Agent identity for an archived row without identity metadata", async () => {
    Object.assign(getState(), { features: [AGENT_ARCHIVES_FEATURE] });
    vi.mocked(api).mockResolvedValueOnce(page([])).mockResolvedValueOnce({ ...row("Archived unknown"), archived: true, agent: undefined, agent_label: undefined, source_kind: undefined, launcher: undefined });
    try { expect((await exactSession("demo", "row/with/slashes"))?.agent).toBe("Agent"); }
    finally { vi.mocked(api).mockReset(); reset(); }
  });
  it("loads archived metadata as a present read-only session instead of a missing chat", async () => {
    Object.assign(getState(), { features: [AGENT_ARCHIVES_FEATURE] });
    const archived = { ...row("Archived Codex"), archived: true, agent: "codex", read_only_reason: "Archived", capabilities: { read: true } };
    vi.mocked(api).mockResolvedValueOnce(page([])).mockResolvedValueOnce(archived);
    const model = loader(true, null);
    try {
      await model.load();
      expect(commit).toHaveBeenCalledWith(archived);
      expect(states.at(-1)).toMatchObject({ loading: false, error: "", missing: false, ready: true, snapshot: { row: archived } });
      noteArchived(archived, true);
      upsertSession(archived);
      expect(archivedNow("demo", "row/with/slashes")).toBe(true);
    } finally { vi.mocked(api).mockReset(); noteArchivedList([]); reset(); }
  });
  it("keeps the ordinary missing result when this hub cannot read archives", async () => {
    Object.assign(getState(), { features: [AGENT_ARCHIVES_FEATURE] });
    vi.mocked(api).mockResolvedValueOnce(page([])).mockRejectedValueOnce(new ApiError(501, "Unsupported", { code: "agent_archives_unsupported" }));
    try { expect(await exactSession("demo", "row/with/slashes")).toBeUndefined(); }
    finally { vi.mocked(api).mockReset(); reset(); }
  });
  it("returns missing without substituting an unrelated row", async () => {
    vi.mocked(api).mockResolvedValueOnce(page([]));
    expect(await exactSession("demo", "row/with/slashes")).toBeUndefined();
    vi.mocked(api).mockResolvedValueOnce(page([{ ...row(), session_id: "other" }]));
    await expect(exactSession("demo", "row/with/slashes")).rejects.toBeInstanceOf(UnsupportedSessionLookup);
  });
  it("rejects a hub ignoring the parameter and never traverses its cursor", async () => {
    vi.mocked(api).mockResolvedValueOnce({ ...page([row(), row("other")]), has_more: true, next_cursor: "unrelated", total: 8000 });
    await expect(exactSession("demo", "row/with/slashes")).rejects.toBeInstanceOf(UnsupportedSessionLookup);
    expect(api).toHaveBeenCalledTimes(1);
  });
  it("does not treat authorization failures as a compatibility fallback", async () => {
    const error = new ApiError(403, "Forbidden", { code: "forbidden" });
    vi.mocked(api).mockRejectedValueOnce(error);
    await expect(exactSession("demo", "row/with/slashes")).rejects.toBe(error);
  });
});

describe("retired external runtime ids", () => {
  it.each(RETIRED_IDS)("keeps %s exact and shows its archived snapshot read-only", async (sid) => {
    Object.assign(getState(), { features: [AGENT_ARCHIVES_FEATURE, SESSIONS_LOOKUP_FEATURE] });
    vi.mocked(api).mockResolvedValueOnce(page([retiredRow(sid)]));
    const model = loader(true, null, sid);
    try {
      await model.load();
      expect(commit).toHaveBeenCalledWith(expect.objectContaining({ session_id: sid, archived: true, agent: "Agent" }));
      expect(states.at(-1)).toMatchObject({ loading: false, error: "", missing: false, ready: true });
      const [path] = vi.mocked(api).mock.calls[0];
      const params = new URL(path, "http://demo").searchParams;
      expect(params.get("machine_id")).toBe("demo");
      expect(params.get("session_id")).toBe(sid);
      expectOnlySessionReads();
    } finally {
      vi.mocked(api).mockReset();
      noteArchivedList([]);
      reset();
    }
  });

  it.each(RETIRED_IDS)("falls back to missing when archive metadata for %s is unavailable", async (sid) => {
    Object.assign(getState(), { features: [AGENT_ARCHIVES_FEATURE, SESSIONS_LOOKUP_FEATURE] });
    vi.mocked(api)
      .mockResolvedValueOnce(page([]))
      .mockRejectedValueOnce(new ApiError(404, "Not found", {}))
      .mockRejectedValueOnce(new ApiError(503, "Unavailable", { code: "archive_unavailable" }));
    try {
      await expect(exactSession("demo", sid)).resolves.toBeUndefined();
      expect(api).toHaveBeenCalledTimes(3);
      expect(vi.mocked(api).mock.calls[2][0]).toContain("/sessions/archived?machine_id=demo");
      expectOnlySessionReads();
    } finally {
      vi.mocked(api).mockReset();
      noteArchivedList([]);
      reset();
    }
  });

  it("renders the opaque id as an unavailable session without an exception or a write", async () => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    reset();
    Object.assign(getState(), { conn: "online", features: [AGENT_ARCHIVES_FEATURE, SESSIONS_LOOKUP_FEATURE] });
    const sid = RETIRED_IDS[0];
    vi.mocked(api)
      .mockResolvedValueOnce(page([]))
      .mockRejectedValueOnce(new ApiError(404, "Not found", {}))
      .mockRejectedValueOnce(new ApiError(503, "Unavailable", { code: "archive_unavailable" }));
    let shown: Session | undefined;
    let detail: DetailState | undefined;
    const Probe = () => {
      const current = useRuntimeSession("demo", sid);
      shown = current.session;
      detail = current.detail;
      return null;
    };
    const host = document.createElement("div");
    const root = createRoot(host);
    try {
      await act(async () => root.render(createElement(Probe)));
      await act(tick);
      expect(shown).toMatchObject({ machine_id: "demo", session_id: sid, title: sid, status: "idle", state: "unknown", agent: "Agent" });
      expect(detail).toMatchObject({ loading: false, missing: true, ready: false, error: t("runtime-session.missing") });
      expectOnlySessionReads();
    } finally {
      act(() => root.unmount());
      vi.mocked(api).mockReset();
      noteArchivedList([]);
      reset();
    }
  });
});

describe("a failed background read", () => {
  it("keeps its error while reading again, retries with backoff and clears on an answer", async () => {
    vi.useFakeTimers();
    try {
      vi.mocked(api).mockRejectedValueOnce(new Error("first failure")).mockRejectedValueOnce(new Error("second failure"));
      const model = loader();
      await model.load();
      expect(states.at(-1)).toMatchObject({ loading: false, error: "first failure" });
      expect(api).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(1999);
      expect(api).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(1);
      expect(api).toHaveBeenCalledTimes(2);
      expect(states.filter((s) => s.loading).at(-1)?.error).toBe("first failure");
      expect(states.at(-1)?.error).toBe("second failure");
      await vi.advanceTimersByTimeAsync(4000);
      expect(api).toHaveBeenCalledTimes(3);
      expect(states.at(-1)).toMatchObject({ loading: false, error: "" });
      await vi.advanceTimersByTimeAsync(120_000);
      expect(api).toHaveBeenCalledTimes(3);
    } finally { vi.useRealTimers(); }
  });
  it("stops retrying when the chat goes away", async () => {
    vi.useFakeTimers();
    try {
      vi.mocked(api).mockRejectedValueOnce(new Error("failure"));
      const model = loader();
      await model.load();
      model.stop();
      await vi.advanceTimersByTimeAsync(120_000);
      expect(api).toHaveBeenCalledTimes(1);
    } finally { vi.useRealTimers(); }
  });
});

// A runtime reconnecting or restarting (#11237) lists none of its sessions for a moment: the lookup finds no row.
describe("a lookup that finds no row", () => {
  it("asks again with backoff a few times, then waits for a hint or Retry", async () => {
    vi.useFakeTimers();
    try {
      vi.mocked(api).mockResolvedValue(page([]));
      const model = loader(true, null);
      await model.load();
      expect(states.at(-1)).toMatchObject({ loading: false, missing: true, ready: false, snapshot: { revision: "checkpoint", row: undefined } });
      expect(api).toHaveBeenCalledTimes(1);
      let wait = 2_000;
      for (let i = 1; i <= MISSING_RETRIES; i++) {
        await vi.advanceTimersByTimeAsync(wait);
        expect(api).toHaveBeenCalledTimes(1 + i);
        wait *= 2;
      }
      await vi.advanceTimersByTimeAsync(10 * 60_000);
      expect(api).toHaveBeenCalledTimes(1 + MISSING_RETRIES);
      // the person's Retry reads now and re-arms the quiet retries
      await model.retry();
      expect(api).toHaveBeenCalledTimes(2 + MISSING_RETRIES);
      await vi.advanceTimersByTimeAsync(2_000);
      expect(api).toHaveBeenCalledTimes(3 + MISSING_RETRIES);
    } finally { vi.useRealTimers(); }
  });
  it("recovers by itself when the row is back", async () => {
    vi.useFakeTimers();
    try {
      vi.mocked(api).mockResolvedValueOnce(page([])).mockResolvedValueOnce(page([]));
      const model = loader(true, null);
      await model.load();
      expect(states.at(-1)).toMatchObject({ missing: true });
      await vi.advanceTimersByTimeAsync(2_000 + 4_000);
      expect(commit).toHaveBeenLastCalledWith(row());
      expect(states.at(-1)).toMatchObject({ loading: false, missing: false, error: "", ready: true, snapshot: { revision: "checkpoint", row: row() } });
      await vi.advanceTimersByTimeAsync(10 * 60_000);
      expect(api).toHaveBeenCalledTimes(3);
    } finally { vi.useRealTimers(); }
  });
  it("stops asking when the chat goes away", async () => {
    vi.useFakeTimers();
    try {
      vi.mocked(api).mockResolvedValue(page([]));
      const model = loader(true, null);
      await model.load();
      model.stop();
      await vi.advanceTimersByTimeAsync(10 * 60_000);
      expect(api).toHaveBeenCalledTimes(1);
    } finally { vi.useRealTimers(); }
  });
});

describe("active-chat snapshot lifecycle", () => {
  it("loads all full task/configuration fields on initial entry and invalidation", async () => {
    const model = loader();
    await model.load();
    expect(commit).toHaveBeenLastCalledWith(row());
    vi.mocked(api).mockResolvedValueOnce(page([{ ...row("Updated title"), background: undefined, subagents: undefined, workflows: undefined, queued: undefined }]));
    await model.load();
    expect(commit.mock.calls[1][0].background).toBeUndefined();
    expect(commit.mock.calls[1][0].queued).toBeUndefined();
    expect(states.at(-1)?.loading).toBe(false);
  });
  it("coalesces a burst into one in-flight and one trailing query", async () => {
    const pending = deferred<ReturnType<typeof page>>();
    vi.mocked(api).mockReturnValueOnce(pending.promise);
    const model = loader();
    const first = model.load();
    await tick();
    expect(model.load()).toBe(first);
    expect(model.load()).toBe(first);
    pending.resolve(page());
    await first;
    expect(api).toHaveBeenCalledTimes(2);
    expect(commit).toHaveBeenCalledTimes(2);
  });
  it("keeps saying the session is gone while it asks again", async () => {
    const model = loader(true, null);
    vi.mocked(api).mockResolvedValueOnce(page([]));
    await model.load();
    const pending = deferred<ReturnType<typeof page>>();
    vi.mocked(api).mockReturnValueOnce(pending.promise);
    const again = model.load();
    await tick();
    expect(states.at(-1)).toMatchObject({ loading: true, missing: true });
    pending.resolve(page());
    await again;
    expect(states.at(-1)).toMatchObject({ loading: false, missing: false, error: "" });
  });
  it("keeps existing data on missing or failed lookup", async () => {
    const model = loader();
    vi.mocked(api).mockResolvedValueOnce(page([]));
    await model.load();
    expect(commit).not.toHaveBeenCalled();
    expect(states.at(-1)?.missing).toBe(true);
    vi.mocked(api).mockRejectedValueOnce(new Error("Temporary failure"));
    await model.load();
    expect(commit).not.toHaveBeenCalled();
    expect(states.at(-1)?.error).toBe("Temporary failure");
  });
  it("drops a previous chat's response after unmount", async () => {
    const pending = deferred<ReturnType<typeof page>>();
    vi.mocked(api).mockReturnValueOnce(pending.promise);
    const model = loader();
    const task = model.load();
    await tick();
    model.stop();
    pending.resolve(page());
    await task;
    expect(commit).not.toHaveBeenCalled();
  });
  it("reconnect restarts the generation and ignores an old epoch response", async () => {
    const pending = deferred<ReturnType<typeof page>>();
    vi.mocked(api).mockReturnValueOnce(pending.promise).mockResolvedValueOnce(page([row("New epoch")]));
    const model = loader();
    const old = model.load();
    await tick();
    await model.restart();
    pending.resolve(page([row("Stale epoch")]));
    await old;
    expect(commit).toHaveBeenCalledTimes(1);
    expect(commit.mock.calls[0][0].title).toBe("New epoch");
  });
  it("a stop from a state subscriber prevents launching the request", async () => {
    let model: SessionDetailLoader;
    model = new SessionDetailLoader("demo", "row/with/slashes", () => true, () => row(), commit, () => model.stop());
    await model.load();
    expect(api).not.toHaveBeenCalled();
  });
});

describe("older-hub fallback never reloads the whole collection", () => {
  it("uses the existing complete cache without any lookup request", async () => {
    await loader(false).load();
    expect(api).not.toHaveBeenCalled();
    expect(states.at(-1)?.legacy).toBe(true);
  });
  it("uses only the existing per-session info route for an unlisted old chat", async () => {
    await loader(false, null).load();
    expect(vi.mocked(api).mock.calls.map(([path]) => path)).toEqual(["/sessions/demo/row%2Fwith%2Fslashes/info"]);
    expect(commit).not.toHaveBeenCalled();
  });
  it("retains cached details when an old hub ignores session_id", async () => {
    vi.mocked(api).mockResolvedValueOnce({ ...page([row(), row("Unrelated")]), total: 8000, has_more: true, next_cursor: "bad" });
    await loader().load();
    expect(api).toHaveBeenCalledTimes(1);
    expect(commit).not.toHaveBeenCalled();
    expect(states.at(-1)?.legacy).toBe(true);
  });
  it("retains cache on unsupported lookup without requesting the complete list", async () => {
    vi.mocked(api).mockRejectedValueOnce(new ApiError(404, "Unsupported", { code: "unsupported_feature" }));
    await loader().load();
    expect(api).toHaveBeenCalledTimes(1);
    expect(commit).not.toHaveBeenCalled();
    expect(states.at(-1)?.legacy).toBe(true);
  });
  it("never reads info or legacy lists after a permission failure", async () => {
    vi.mocked(api).mockRejectedValueOnce(new ApiError(403, "Forbidden", { code: "forbidden" }));
    await loader().load();
    expect(api).toHaveBeenCalledTimes(1);
    expect(states.at(-1)?.legacy).toBe(false);
    expect(states.at(-1)?.error).toBeTruthy();
  });
  it("reads the latest capability after a downgrade/reconnect", async () => {
    let supported = true;
    const pending = deferred<ReturnType<typeof page>>();
    vi.mocked(api).mockReturnValueOnce(pending.promise);
    const model = new SessionDetailLoader("demo", "row/with/slashes", () => supported, () => row(), commit, (state) => states.push(state));
    const old = model.load();
    await tick();
    supported = false;
    await model.restart();
    pending.resolve(page());
    await old;
    expect(api).toHaveBeenCalledTimes(1);
    expect(commit).not.toHaveBeenCalled();
    expect(states.at(-1)?.legacy).toBe(true);
  });
});

describe("older-hub chat opened before the list brings its row (#2450)", () => {
  it("clears the no-details notice once the row lands, without asking for the list", async () => {
    (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
    reset();
    Object.assign(getState(), { conn: "online", features: [] });
    vi.mocked(api).mockResolvedValue({});
    const seen: DetailState[] = [];
    const Probe = () => {
      seen.push(useRuntimeSession("demo", "row/with/slashes").detail);
      return null;
    };
    const host = document.createElement("div");
    const root = createRoot(host);
    try {
      await act(async () => root.render(createElement(Probe)));
      await act(tick);
      expect(seen.at(-1)).toMatchObject({ loading: false, legacy: true, error: t("runtime-session.metadata_unavailable") });
      await act(async () => upsertSession(row()));
      await act(tick);
      expect(seen.at(-1)).toMatchObject({ loading: false, legacy: true, error: "" });
      // only the per-session info route, once: the list (/sessions) is never asked for
      expect(vi.mocked(api).mock.calls.map(([path]) => path)).toEqual(["/sessions/demo/row%2Fwith%2Fslashes/info"]);
    } finally {
      act(() => root.unmount());
      reset();
    }
  });
});
