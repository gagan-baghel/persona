import { afterEach, describe, expect, it, vi } from "vitest";
import { buildPublicQuery, PublicReadError, publicPage, readPublic, retryAfter } from "./api";
import type { PublicSharePage } from "./types";
import { Viewer, type ViewerState } from "./viewer";

const page = (patch: Partial<PublicSharePage> = {}): PublicSharePage => ({
  revision: 1,
  content_version: 1,
  expires_at: new Date(Date.now() + 600000).toISOString(),
  publication_status: "frozen",
  poll_after_seconds: 30,
  open_at: "start",
  messages: [{ message_id: "public-1", role: "assistant", text: "Synthetic result" }],
  next_cursor: null,
  before_cursor: null,
  after_cursor: null,
  has_older: false,
  has_newer: false,
  ...patch,
});

const deferred = <T>() => {
  let resolve!: (x: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((a, b) => {
    resolve = a;
    reject = b;
  });
  return { resolve, reject, promise };
};

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("public sharing transport", () => {
  it("uses a credential-free bounded request and projects only allowed content", async () => {
    const fetch = vi.fn<typeof globalThis.fetch>(async () =>
      new Response(JSON.stringify(page()), { headers: { "Content-Type": "application/json" } }),
    );
    vi.stubGlobal("fetch", fetch);
    const p = await readPublic("A".repeat(64), undefined, new AbortController().signal);
    expect(p.messages).toHaveLength(1);
    expect(String(fetch.mock.calls[0][0])).toContain("from=default&limit=30");
    expect(fetch.mock.calls[0][1]).toMatchObject({
      credentials: "omit",
      cache: "no-store",
      redirect: "error",
      referrerPolicy: "no-referrer",
    });

    const input = {
      ...page(),
      title: "Design discussion",
      agent: "claude",
      agent_label: "Claude Code",
      model: "sonnet-4.6",
      created_at: "2026-12-07T09:30:00Z",
      total_messages: 4,
      open_at: "latest",
      before_cursor: "cur-before",
      after_cursor: "cur-after",
      has_older: true,
      has_newer: true,
      omitted_messages: 2,
      token: "not-public",
      machine: "not-public",
      messages: [
        {
          ...page().messages[0],
          unknown_future_flag: true,
          unverified_source: true,
          interrupted: true,
          attachment: { url: "https://example.test/image" },
          execution: [
            {
              kind: "tool",
              name: "Synthetic tool",
              tool_id: "work-1",
              arguments: "safe",
              results: [{ text: "safe", child_payload: "hidden" }],
              raw: "hidden",
            },
          ],
        },
      ],
    };
    const projected = publicPage(input);
    expect(JSON.stringify(projected)).not.toMatch(
      /not-public|image|child_payload|hidden|unknown_future_flag|unverified_source|interrupted|omitted_messages/,
    );
    expect(projected).toMatchObject({
      title: "Design discussion",
      agent: "claude",
      agent_label: "Claude Code",
      model: "sonnet-4.6",
      created_at: "2026-12-07T09:30:00Z",
      total_messages: 4,
      open_at: "latest",
      before_cursor: "cur-before",
      after_cursor: "cur-after",
      has_older: true,
      has_newer: true,
    });
    expect(publicPage({ ...page(), expires_at: undefined }).expires_at).toBeUndefined();
    // Legacy server payloads without open_at/before_cursor/after_cursor default cleanly.
    const legacy = publicPage({
      revision: 1,
      content_version: 1,
      publication_status: "frozen",
      poll_after_seconds: 30,
      messages: [{ message_id: "m-1", role: "user", text: "Hi" }],
      next_cursor: "legacy-c",
    });
    expect(legacy).toMatchObject({
      open_at: "start",
      before_cursor: null,
      after_cursor: null,
      has_older: false,
      has_newer: true,
      next_cursor: "legacy-c",
    });
    expect(() => publicPage({ ...page(), open_at: "middle" as never })).toThrow();
    expect(() => publicPage({ ...page(), messages: [{ ...page().messages[0], text: "x".repeat(32769) }] })).toThrow();
  });

  it("accepts a tool call without a results array as an unfinished call instead of rejecting the whole page", () => {
    // The Go DTO tags Results with omitempty: a tool call whose result never
    // arrived (shared while running, interrupted, or lost) reaches the page
    // with no "results" field at all. The page must still project and render.
    const raw = {
      ...page(),
      messages: [
        {
          message_id: "m-1",
          role: "assistant",
          text: "Working on it.",
          execution: [
            { kind: "tool", tool_id: "t-running", name: "Bash", arguments: '{"command":"npm test"}' },
            { kind: "tool", tool_id: "t-done", name: "Read", arguments: '{"file_path":"README.md"}', results: [{ text: "ok" }] },
          ],
        },
      ],
    };
    const projected = publicPage(raw);
    const tools = projected.messages[0].execution?.filter((e) => e.kind === "tool");
    expect(tools).toHaveLength(2);
    const running = tools?.[0];
    expect(running?.kind).toBe("tool");
    if (running?.kind === "tool") expect(running.results).toEqual([]);
    const done = tools?.[1];
    if (done?.kind === "tool") expect(done.results).toEqual([{ text: "ok" }]);

    // An explicit null list is the same wire absence.
    const withNull = publicPage({
      ...page(),
      messages: [
        {
          message_id: "m-2",
          role: "assistant",
          text: "Still running.",
          execution: [{ kind: "tool", tool_id: "t-null", name: "Bash", arguments: "{}", results: null }],
        },
      ],
    });
    const nullTool = withNull.messages[0].execution?.[0];
    expect(nullTool?.kind).toBe("tool");
    if (nullTool?.kind === "tool") expect(nullTool.results).toEqual([]);

    // A present but malformed results list is still an invalid response.
    expect(() =>
      publicPage({
        ...page(),
        messages: [
          { message_id: "m-3", role: "assistant", text: "x", execution: [{ kind: "tool", name: "Bash", arguments: "{}", results: "nope" }] },
        ],
      }),
    ).toThrow(PublicReadError);
  });

  it("builds directional pagination and deep-link query strings accurately", () => {
    expect(buildPublicQuery({ mode: "initial", limit: 30 }).toString()).toBe("from=default&limit=30");
    expect(buildPublicQuery({ mode: "start", limit: 20 }).toString()).toBe("from=start&limit=20");
    expect(buildPublicQuery({ mode: "latest", limit: 20 }).toString()).toBe("from=latest&limit=20");
    expect(buildPublicQuery({ mode: "before", cursor: "b1", limit: 25 }).toString()).toBe("before=b1&limit=25");
    expect(buildPublicQuery({ mode: "after", cursor: "a1", limit: 25 }).toString()).toBe("after=a1&limit=25");
    expect(buildPublicQuery({ mode: "around", messageId: "m-42", limit: 30 }).toString()).toBe("around=m-42&limit=30");
    expect(buildPublicQuery("legacy-1").toString()).toBe("limit=100&cursor=legacy-1");
  });

  it("never consumes arbitrary errors and honors numeric/date Retry-After", async () => {
    const response = new Response("private arbitrary body", { status: 429, headers: { "Retry-After": "90" } });
    const read = vi.spyOn(response, "text");
    vi.stubGlobal("fetch", vi.fn(async () => response));
    await expect(readPublic("A".repeat(64), undefined, new AbortController().signal)).rejects.toMatchObject({
      status: 429,
      retryAfter: 90000,
    });
    expect(read).not.toHaveBeenCalled();
    expect(retryAfter(new Date(120000).toUTCString(), 60000)).toBe(60000);
  });
});

describe("public viewer lifetime, race fences, and bidirectional pagination", () => {
  it("opens according to open_at, prepends older pages, appends newer pages, and supports jumps/deep links", async () => {
    vi.useFakeTimers();
    const transitions: ViewerState["transition"][] = [];
    const read = vi
      .fn()
      // 1. Initial load returns latest batch (open_at: "latest").
      .mockResolvedValueOnce(
        page({
          open_at: "latest",
          total_messages: 6,
          messages: [
            { message_id: "m-5", role: "user", text: "Five" },
            { message_id: "m-6", role: "assistant", text: "Six" },
          ],
          before_cursor: "cur-before-5",
          after_cursor: null,
          has_older: true,
          has_newer: false,
        }),
      )
      // 2. loadOlder prepends [m-3, m-4].
      .mockResolvedValueOnce(
        page({
          open_at: "latest",
          total_messages: 6,
          messages: [
            { message_id: "m-3", role: "user", text: "Three" },
            { message_id: "m-4", role: "assistant", text: "Four" },
          ],
          before_cursor: "cur-before-3",
          after_cursor: "cur-after-5",
          has_older: true,
          has_newer: true,
        }),
      )
      // 3. jumpToStart fetches from=start.
      .mockResolvedValueOnce(
        page({
          open_at: "latest",
          total_messages: 6,
          messages: [
            { message_id: "m-1", role: "user", text: "One" },
            { message_id: "m-2", role: "assistant", text: "Two" },
          ],
          before_cursor: null,
          after_cursor: "cur-after-2",
          has_older: false,
          has_newer: true,
        }),
      )
      // 4. loadNewer appends [m-3, m-4].
      .mockResolvedValueOnce(
        page({
          open_at: "latest",
          total_messages: 6,
          messages: [
            { message_id: "m-3", role: "user", text: "Three" },
            { message_id: "m-4", role: "assistant", text: "Four" },
          ],
          before_cursor: "cur-before-3",
          after_cursor: "cur-after-4",
          has_older: true,
          has_newer: true,
        }),
      )
      // 5. jumpAround fetches around=m-4.
      .mockResolvedValueOnce(
        page({
          open_at: "latest",
          total_messages: 6,
          messages: [
            { message_id: "m-3", role: "user", text: "Three" },
            { message_id: "m-4", role: "assistant", text: "Four" },
            { message_id: "m-5", role: "user", text: "Five" },
          ],
          before_cursor: "cur-before-3",
          after_cursor: "cur-after-5",
          has_older: true,
          has_newer: true,
        }),
      );

    const viewer = new Viewer("A".repeat(64), (s) => transitions.push(s.transition), read, 2);
    viewer.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(read.mock.calls[0][1]).toEqual({ mode: "initial", limit: 2 });
    expect(viewer.state.transition).toBe("replace-latest");
    expect(viewer.state.page?.messages.map((m) => m.message_id)).toEqual(["m-5", "m-6"]);

    viewer.loadOlder();
    await vi.advanceTimersByTimeAsync(0);
    expect(read.mock.calls[1][1]).toEqual({ mode: "before", cursor: "cur-before-5", limit: 2 });
    expect(viewer.state.transition).toBe("prepend");
    expect(viewer.state.deltaCount).toBe(2);
    expect(viewer.state.page?.messages.map((m) => m.message_id)).toEqual(["m-3", "m-4", "m-5", "m-6"]);
    expect(viewer.state.page?.has_older).toBe(true);
    expect(viewer.state.page?.has_newer).toBe(false);

    viewer.jumpToStart();
    await vi.advanceTimersByTimeAsync(0);
    expect(read.mock.calls[2][1]).toEqual({ mode: "start", limit: 2 });
    expect(viewer.state.transition).toBe("replace-start");
    expect(viewer.state.page?.messages.map((m) => m.message_id)).toEqual(["m-1", "m-2"]);

    viewer.loadNewer();
    await vi.advanceTimersByTimeAsync(0);
    expect(read.mock.calls[3][1]).toEqual({ mode: "after", cursor: "cur-after-2", limit: 2 });
    expect(viewer.state.transition).toBe("append");
    expect(viewer.state.deltaCount).toBe(2);
    expect(viewer.state.page?.messages.map((m) => m.message_id)).toEqual(["m-1", "m-2", "m-3", "m-4"]);
    expect(viewer.state.page?.has_older).toBe(false);
    expect(viewer.state.page?.has_newer).toBe(true);

    viewer.jumpAround("m-4");
    await vi.advanceTimersByTimeAsync(0);
    expect(read.mock.calls[4][1]).toEqual({ mode: "around", messageId: "m-4", limit: 2 });
    expect(viewer.state.transition).toBe("replace-around");
    expect(viewer.state.targetMessageId).toBe("m-4");
    expect(transitions).toContain("replace-latest");
    expect(transitions).toContain("prepend");
    expect(transitions).toContain("append");
    expect(transitions).toContain("replace-around");
    viewer.dispose();
  });

  it("opens directly around a deep-linked message id on start()", async () => {
    vi.useFakeTimers();
    const read = vi.fn().mockResolvedValueOnce(
      page({
        messages: [{ message_id: "m-99", role: "assistant", text: "Target" }],
        before_cursor: "b-99",
        after_cursor: "a-99",
        has_older: true,
        has_newer: true,
      }),
    );
    const viewer = new Viewer("A".repeat(64), () => {}, read, 30);
    viewer.start("m-99");
    await vi.advanceTimersByTimeAsync(0);
    expect(read.mock.calls[0][1]).toEqual({ mode: "around", messageId: "m-99", limit: 30 });
    expect(viewer.state.transition).toBe("replace-around");
    expect(viewer.state.targetMessageId).toBe("m-99");
    viewer.dispose();
  });

  it("serializes polling and fences pre-hide responses until resume revalidation", async () => {
    vi.useFakeTimers();
    const first = deferred<PublicSharePage>();
    const second = deferred<PublicSharePage>();
    const read = vi.fn().mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    const viewer = new Viewer("A".repeat(64), () => {}, read);
    viewer.start();
    viewer.retry();
    expect(read).toHaveBeenCalledTimes(1);
    viewer.visibility(true);
    viewer.visibility(false);
    expect(viewer.state.page).toBeNull();
    expect(read).toHaveBeenCalledTimes(1);
    first.resolve(page());
    await vi.advanceTimersByTimeAsync(0);
    expect(viewer.state.page).toBeNull();
    expect(read).toHaveBeenCalledTimes(2);
    second.resolve(page());
    await vi.advanceTimersByTimeAsync(0);
    expect(viewer.state.phase).toBe("ready");
    viewer.dispose();
  });

  it("clears on 404 and local expiry, ignoring later responses", async () => {
    vi.useFakeTimers();
    const late = deferred<PublicSharePage>();
    const read = vi
      .fn()
      .mockResolvedValueOnce(page({ expires_at: new Date(Date.now() + 1000).toISOString() }))
      .mockReturnValueOnce(late.promise);
    const viewer = new Viewer("A".repeat(64), () => {}, read);
    viewer.start();
    await vi.advanceTimersByTimeAsync(0);
    viewer.retry();
    await vi.advanceTimersByTimeAsync(1000);
    expect(viewer.state).toMatchObject({ phase: "unavailable", page: null });
    late.resolve(page());
    await vi.advanceTimersByTimeAsync(0);
    expect(viewer.state.page).toBeNull();

    const notFound = new Viewer("A".repeat(64), () => {}, vi.fn().mockRejectedValue(new PublicReadError(404, "unavailable")));
    notFound.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(notFound.state.phase).toBe("unavailable");
  });

  it("keeps a 30-day link alive past the platform timeout ceiling and expires at its actual deadline", async () => {
    vi.useFakeTimers();
    const expires_at = new Date(Date.now() + 30 * 86400000).toISOString();
    const read = vi.fn().mockResolvedValue(page({ expires_at, poll_after_seconds: 30 * 86400 }));
    const viewer = new Viewer("A".repeat(64), () => {}, read);
    viewer.start();
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(2_147_483_647);
    expect(viewer.state.phase).toBe("ready");
    await vi.advanceTimersByTimeAsync(30 * 86400000 - 2_147_483_647);
    expect(viewer.state.phase).toBe("unavailable");
    viewer.dispose();
  });

  it("pauses hidden polls and uses live/static minimums and Retry-After", async () => {
    vi.useFakeTimers();
    const read = vi
      .fn()
      .mockResolvedValueOnce(page({ publication_status: "live", poll_after_seconds: 1 }))
      .mockRejectedValueOnce(new PublicReadError(429, "unavailable", 90000))
      .mockResolvedValue(page());
    const viewer = new Viewer("A".repeat(64), () => {}, read);
    viewer.start();
    await vi.advanceTimersByTimeAsync(14999);
    expect(read).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(read).toHaveBeenCalledTimes(2);
    viewer.retry();
    await vi.advanceTimersByTimeAsync(89999);
    expect(read).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1);
    expect(read).toHaveBeenCalledTimes(3);
    viewer.visibility(true);
    await vi.advanceTimersByTimeAsync(120000);
    expect(read).toHaveBeenCalledTimes(3);
    viewer.visibility(false);
    await vi.advanceTimersByTimeAsync(0);
    expect(read).toHaveBeenCalledTimes(4);
    viewer.dispose();
  });

  it("rejects a mixed-version page and revalidates without the stale cursor", async () => {
    vi.useFakeTimers();
    const read = vi
      .fn()
      .mockResolvedValueOnce(page({ after_cursor: "cursor-1", has_newer: true }))
      .mockResolvedValueOnce(page({ revision: 2 }))
      .mockResolvedValue(page({ revision: 2, messages: [{ message_id: "new-1", role: "assistant", text: "New policy" }] }));
    const viewer = new Viewer("A".repeat(64), () => {}, read);
    viewer.start();
    await vi.advanceTimersByTimeAsync(0);
    viewer.more();
    await vi.advanceTimersByTimeAsync(0);
    expect(read.mock.calls[1][1]).toEqual({ mode: "after", cursor: "cursor-1", limit: 30 });
    expect(read.mock.calls[2][1]).toEqual({ mode: "initial", limit: 30 });
    expect(viewer.state.page?.messages[0].message_id).toBe("new-1");
    viewer.dispose();
  });

  it("reloads without its cursor after 409 share_changed", async () => {
    vi.useFakeTimers();
    const read = vi
      .fn()
      .mockResolvedValueOnce(page({ before_cursor: "cursor-old", has_older: true }))
      .mockRejectedValueOnce(new PublicReadError(409, "share_changed"))
      .mockResolvedValue(page({ revision: 3, content_version: 2, messages: [{ message_id: "fresh-1", role: "user", text: "Reloaded" }] }));
    const states: string[] = [];
    const viewer = new Viewer("A".repeat(64), (s) => states.push(s.phase), read);
    viewer.start();
    await vi.advanceTimersByTimeAsync(0);
    viewer.loadOlder();
    await vi.advanceTimersByTimeAsync(0);
    expect(viewer.state.page).toBeNull();
    expect(states.at(-1)).toBe("loading");
    await vi.advanceTimersByTimeAsync(1000);
    expect(read.mock.calls[1][1]).toEqual({ mode: "before", cursor: "cursor-old", limit: 30 });
    expect(read.mock.calls[2][1]).toEqual({ mode: "initial", limit: 30 });
    expect(viewer.state).toMatchObject({ phase: "ready", page: { revision: 3, messages: [{ message_id: "fresh-1" }] } });
    viewer.dispose();
  });

  it("hides content while a failed check backs off, then shows only verified content", async () => {
    vi.useFakeTimers();
    const read = vi
      .fn()
      .mockResolvedValueOnce(page({ poll_after_seconds: 30 }))
      .mockRejectedValueOnce(new PublicReadError(503, "unavailable"))
      .mockResolvedValue(page());
    const viewer = new Viewer("A".repeat(64), () => {}, read);
    viewer.start();
    await vi.advanceTimersByTimeAsync(30000);
    expect(viewer.state).toMatchObject({ phase: "error", page: null });
    await vi.advanceTimersByTimeAsync(4999);
    expect(read).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1);
    expect(read).toHaveBeenCalledTimes(3);
    expect(viewer.state.phase).toBe("ready");
    viewer.dispose();
  });
});
