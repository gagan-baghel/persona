// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { setToken } from "../../lib/api";
import type { KBDetail } from "../../lib/kb";
import { recording } from "./module";
import { useMinutesRequests, type RecordingAuth } from "./RecordingMinutes";
import { useRecordingSpeakers, type SpeakersController } from "./RecordingSpeakersDialog";

const hub = vi.hoisted(() => ({ listeners: new Map<string, Set<(msg: Record<string, unknown>) => void>>() }));
vi.mock("../../lib/store", async (original) => ({
  ...await original<typeof import("../../lib/store")>(),
  onHubEvent: (type: string, l: (msg: Record<string, unknown>) => void) => {
    if (!hub.listeners.has(type)) hub.listeners.set(type, new Set());
    hub.listeners.get(type)!.add(l);
    return () => { hub.listeners.get(type)?.delete(l); };
  },
}));
const fireHubEvent = (type: string, msg: Record<string, unknown>) => {
  for (const l of hub.listeners.get(type) ?? []) l(msg);
};

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

interface Deferred<T> {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (err: unknown) => void;
}

function deferred<T>(): Deferred<T> {
  let resolve!: (value: T) => void;
  let reject!: (err: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const jsonResp = (data: unknown, status = 200) =>
  new Response(JSON.stringify(data), { status, headers: { "Content-Type": "application/json" } });

const auth: RecordingAuth = {
  token: "token",
  tokenOwner: "owner",
  headers: { "X-Persona-Manager": "assistant" },
};

function makeSpeakersDetail(id: string, rev = 1): KBDetail {
  return {
    kind: "recordings",
    id,
    path: `recordings/${id}`,
    meta: {
      title: `Recording ${id}`,
      kind: "meeting",
      complete: true,
      started_at: "2026-11-10T14:00:00+08:00",
      duration: 600,
      device: "phone",
      language: "en",
      minutes_state: "ready",
      minutes_asked: true,
    },
    segments: [{ start: 0, end: 10, text: "Hello", speaker: "spk_1" }],
    speakers: {
      state: "ready",
      quality: "ok",
      rev,
      people: [
        { id: "spk_1", name: "", segments: 1, speaking_s: 10, sample: "Hello" },
      ],
    },
  };
}

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en", recording.locales!);
  setToken("token", "owner");
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

describe("Recording switch in-flight deadlock regressions (#27000)", () => {
  it("useRecordingSpeakers does not leak pendingCount/busy or block meeting_live reloads when switching recordings with a queued edit", async () => {
    const defA = deferred<Response>();
    const defB = deferred<Response>();
    const calls: string[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      calls.push(url);
      if (url.includes("/recordings/rec-a/speakers")) return defA.promise;
      if (url.includes("/recordings/rec-b/speakers")) return defB.promise;
      return Promise.resolve(jsonResp({ ok: true }));
    });

    const reload = vi.fn().mockResolvedValue(true);
    let latest!: SpeakersController;
    let activeId = "rec-a";
    const current = () => true;

    function Harness({ detail }: { detail: KBDetail }) {
      latest = useRecordingSpeakers(detail, auth, current, "assistant", reload);
      return null;
    }

    const detailA = makeSpeakersDetail("rec-a", 1);
    const detailB = makeSpeakersDetail("rec-b", 1);

    act(() => root.render(<Harness detail={detailA} />));
    expect(latest.busy).toBe(false);

    // Queue two edits on rec-a: edit 1 enters fetch (defA); edit 2 waits on the chain.
    let p1!: Promise<boolean>;
    let p2!: Promise<boolean>;
    await act(async () => {
      p1 = latest.edit([{ op: "name", id: "spk_1", name: "Alice" }], "Rename Alice");
      p2 = latest.edit([{ op: "name", id: "spk_1", name: "Alicia" }], "Rename Alicia");
    });
    expect(latest.busy).toBe(true);
    expect(calls).toContain("/api/v1/recordings/rec-a/speakers");

    // Switch to rec-b while rec-a's edit 1 is still in flight and edit 2 is queued.
    activeId = "rec-b";
    act(() => root.render(<Harness detail={detailB} />));

    // rec-b must not inherit rec-a's busy state and must be able to send its own edit immediately.
    expect(latest.busy).toBe(false);

    let pB!: Promise<boolean>;
    await act(async () => {
      pB = latest.edit([{ op: "name", id: "spk_1", name: "Bob" }], "Rename Bob");
    });
    expect(calls).toContain("/api/v1/recordings/rec-b/speakers");

    // Settle rec-a (causes queued edit 2 to hit !valid("rec-a")) and rec-b.
    await act(async () => {
      defA.resolve(jsonResp({ speakers: { ...(detailA.speakers as Record<string, unknown>), rev: 2 } }));
      defB.resolve(jsonResp({ speakers: { ...(detailB.speakers as Record<string, unknown>), rev: 2 } }));
      await Promise.all([p1, p2, pB]);
    });

    expect(latest.busy).toBe(false);
    reload.mockClear();

    // If pendingCount leaked on rec-a's skipped edit 2, meeting_live reload on rec-b would be blocked.
    act(() => {
      fireHubEvent("meeting_live", {
        type: "meeting_live",
        recording_id: activeId,
        manager: "assistant",
        changed: ["speakers"],
        revs: { speakers: 3 },
      });
    });
    expect(reload).toHaveBeenCalledTimes(1);

    // Switching back to rec-a must also see busy === false (no leaked counter for rec-a either).
    act(() => root.render(<Harness detail={detailA} />));
    expect(latest.busy).toBe(false);
  });

  it("useMinutesRequests resets busy/inFlight/needsRefresh when switching recordings mid-request", async () => {
    const defA = deferred<Response>();
    const defB = deferred<Response>();
    const calls: string[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      calls.push(url);
      if (url.includes("/recordings/rec-a/minutes")) return defA.promise;
      if (url.includes("/recordings/rec-b/minutes")) return defB.promise;
      return Promise.resolve(jsonResp({ ok: true }));
    });

    const refresh = vi.fn().mockResolvedValue(true);
    const onSaved = vi.fn();
    let activeId = "rec-a";
    let latest!: ReturnType<typeof useMinutesRequests>;

    function Harness({ id }: { id: string }) {
      const expected = id;
      latest = useMinutesRequests({
        id,
        version: 1,
        pending: false,
        auth,
        current: () => activeId === expected,
        refresh,
        onSaved,
      });
      return null;
    }

    act(() => root.render(<Harness id="rec-a" />));

    let pA!: Promise<void>;
    await act(async () => {
      pA = latest.run();
    });
    expect(latest.busy).toBe(true);
    expect(calls).toEqual(["/api/v1/recordings/rec-a/minutes"]);

    // Navigate to rec-b while rec-a's POST is in flight; rec-a's current() now returns false.
    activeId = "rec-b";
    act(() => root.render(<Harness id="rec-b" />));
    expect(latest.busy).toBe(false);
    expect(latest.needsRefresh).toBe(false);

    // Resolve rec-a's stale POST after switching away.
    await act(async () => {
      defA.resolve(jsonResp({ ok: true }));
      await pA;
    });
    expect(latest.busy).toBe(false);
    expect(latest.needsRefresh).toBe(false);

    // rec-b must still be able to send a minutes request (inFlight must not be wedged true).
    let pB!: Promise<void>;
    await act(async () => {
      pB = latest.run();
    });
    expect(calls).toEqual([
      "/api/v1/recordings/rec-a/minutes",
      "/api/v1/recordings/rec-b/minutes",
    ]);

    await act(async () => {
      defB.resolve(jsonResp({ ok: true }));
      await pB;
    });
    expect(latest.busy).toBe(false);
    expect(onSaved).toHaveBeenCalledTimes(1);
  });

  it("useMinutesRequests unlocks busy/inFlight when current() turns false during a request on the same recording", async () => {
    const def1 = deferred<Response>();
    const def2 = deferred<Response>();
    let n = 0;
    vi.spyOn(globalThis, "fetch").mockImplementation(() => {
      n += 1;
      return n === 1 ? def1.promise : def2.promise;
    });

    const refresh = vi.fn().mockResolvedValue(true);
    const onSaved = vi.fn();
    let isCurrent = true;
    let latest!: ReturnType<typeof useMinutesRequests>;

    function Harness() {
      latest = useMinutesRequests({
        id: "rec-same",
        version: 1,
        pending: false,
        auth,
        current: () => isCurrent,
        refresh,
        onSaved,
      });
      return null;
    }

    act(() => root.render(<Harness />));

    let p1!: Promise<void>;
    await act(async () => {
      p1 = latest.run();
    });
    expect(latest.busy).toBe(true);

    // Simulate transient invalidation (e.g. scope/token transition while mounted).
    isCurrent = false;
    await act(async () => {
      def1.resolve(jsonResp({ ok: true }));
      await p1;
    });

    // Must not stay permanently stuck busy/inFlight.
    expect(latest.busy).toBe(false);
    isCurrent = true;

    let p2!: Promise<void>;
    await act(async () => {
      p2 = latest.run();
    });
    expect(n).toBe(2);

    await act(async () => {
      def2.resolve(jsonResp({ ok: true }));
      await p2;
    });
    expect(latest.busy).toBe(false);
  });
});
