// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { currentLanguage } from "../i18n";
import { api, setPairedToken, setTemporaryViewToken, setToken } from "./api";
import { applyAssistantDictationConfig, getDictationConfig } from "./dictation-config";
import { PAGE, startEarlyReads } from "./early-reads";
import { chooseManager, conversationManager, noteConversation, resetManagerChoice, setRosterDefault } from "./manager-choice";
import { acceptLabsSeen, applyCompleteSessions, getState, markConversationDeleted, patchAssistant, refreshAssistant, reset } from "./store";
import type { AssistantInfo, Session } from "./types";

const tag = 'W/"a1-initial"';
const newTag = 'W/"a1-changed"';
const row = (id: string): Session => ({
  machine_id: "hub", session_id: id, title: id, cwd: "", status: "idle", state: "idle", updated_at: "",
});
const profile: AssistantInfo = {
  manager: "m-1", machine_id: "hub", main: "main", conversations: [row("main"), row("other")],
  dictation_transcription_mode: "hub", dictation_transcription_ready: true,
};
const ok = (info: AssistantInfo = profile, etag = tag) => Response.json(info, { headers: etag ? { ETag: etag } : {} });
const unchanged = () => new Response(null, { status: 304 });
const fetcher = vi.fn<typeof fetch>();
const requests = () => fetcher.mock.calls.map(([, init]) => {
  const headers = new Headers(init?.headers);
  return [headers.get("X-Persona-Manager"), headers.get("If-None-Match")];
});

function holdResponse() {
  let reply!: (response: Response) => void;
  fetcher.mockReturnValueOnce(new Promise<Response>(resolve => { reply = resolve; }));
  return reply;
}

beforeEach(() => {
  resetManagerChoice();
  setToken("token-a");
  fetcher.mockReset().mockImplementation(async () => ok());
  vi.stubGlobal("fetch", fetcher);
});

afterEach(() => {
  resetManagerChoice();
  reset();
  setToken("");
  vi.unstubAllGlobals();
});

describe("the early assistant read", () => {
  const earlyProfile = { ...profile, main: "early" };

  beforeEach(() => {
    history.replaceState(null, "", "/");
    localStorage.setItem("persona.language", currentLanguage());
  });

  afterEach(() => {
    localStorage.removeItem("persona.language");
  });

  it("uses the early answer on the first refresh without fetching the profile again", async () => {
    fetcher.mockResolvedValueOnce(ok(earlyProfile)).mockResolvedValueOnce(Response.json({ items: [] }));
    startEarlyReads();
    expect(fetcher).toHaveBeenCalledOnce();

    await expect(refreshAssistant()).resolves.toBe(true);
    expect(fetcher.mock.calls.map(([url]) => url)).toEqual([
      "/api/v1/assistant",
      `/api/v1/sessions/hub/early/items?${PAGE}`,
    ]);
    expect(getState().assistant).toEqual(earlyProfile);
  });

  it("sends a normal request with the early ETag on the second refresh", async () => {
    fetcher.mockResolvedValueOnce(ok(earlyProfile)).mockResolvedValueOnce(Response.json({ items: [] }));
    startEarlyReads();
    await refreshAssistant();

    fetcher.mockClear();
    await expect(refreshAssistant()).resolves.toBe(true);
    expect(requests()).toEqual([[null, tag]]);
    expect(getState().assistant).toEqual(profile);
  });

  it.each([304, 503])("falls back to one normal request when the early request returns %i", async (status) => {
    fetcher.mockResolvedValueOnce(status === 304 ? unchanged() : Response.json({}, { status }));
    startEarlyReads();

    await expect(refreshAssistant()).resolves.toBe(true);
    expect(requests()).toEqual([[null, null], [null, null]]);
    expect(getState().assistant).toEqual(profile);
  });

  it("discards the early answer after pairing even with the same token", async () => {
    fetcher.mockResolvedValueOnce(ok(earlyProfile));
    startEarlyReads();
    setPairedToken("token-a");

    await expect(refreshAssistant()).resolves.toBe(true);
    expect(requests()).toEqual([[null, null], [null, null]]);
    expect(getState().assistant).toEqual(profile);
  });

  it("discards the early answer when the page switches managers", async () => {
    const named = { ...profile, manager: "m-2", main: "named" };
    fetcher.mockResolvedValueOnce(ok({ ...earlyProfile, manager: named.manager })).mockResolvedValueOnce(ok(named));
    startEarlyReads();

    chooseManager(named.manager);
    await vi.waitFor(() => expect(getState().assistant).toEqual(named));
    expect(requests()).toEqual([[null, null], [named.manager, null]]);
  });

  it("re-reads when the early answer names a different default than the roster", async () => {
    fetcher.mockResolvedValueOnce(ok({ ...earlyProfile, manager: "m-2" }, newTag));
    startEarlyReads();
    setRosterDefault("m-1");

    await expect(refreshAssistant()).resolves.toBe(false);
    await vi.waitFor(() => expect(getState().assistant).toEqual(profile));
    expect(requests()).toEqual([[null, null], [null, null]]);
  });
});

describe("the assistant profile validator", () => {
  it("reapplies a 304 as a success and clears a failed refresh", async () => {
    await expect(refreshAssistant()).resolves.toBe(true);
    const first = getState().assistant;
    expect(first).toEqual(profile);
    expect(getDictationConfig()).toMatchObject({ mode: "hub", ready: true });

    fetcher.mockResolvedValueOnce(Response.json({ error: "unavailable" }, { status: 400 }));
    await expect(refreshAssistant()).rejects.toThrow("unavailable");
    expect(getState().assistantError).toBe("unavailable");
    applyAssistantDictationConfig({ dictation_transcription_mode: "device" });
    fetcher.mockResolvedValueOnce(unchanged());
    await expect(refreshAssistant()).resolves.toBe(true);
    expect(getState().assistant).toEqual(first);
    expect(getState().assistantError).toBeNull();
    expect(getDictationConfig()).toMatchObject({ mode: "hub", ready: true });
    expect(requests()).toEqual([[null, null], [null, tag], [null, tag]]);
  });

  it("keeps pushes and local patches over the validated version and filters deletions", async () => {
    fetcher.mockResolvedValueOnce(ok({ ...profile, labs_seen: ["initial"] }));
    await refreshAssistant();
    const reply = holdResponse();
    const revalidation = refreshAssistant();
    applyCompleteSessions([{ ...row("main"), last_text: "New from the socket" }]);
    patchAssistant({ recent_task_chats: true });
    acceptLabsSeen("m-1", ["later"]);
    markConversationDeleted("hub", "other");
    const visible = getState().assistant;
    expect(visible).toMatchObject({
      recent_task_chats: true, conversations: [{ session_id: "main", last_text: "New from the socket" }],
    });
    reply(unchanged());
    await expect(revalidation).resolves.toBe(true);
    expect(getState().assistant).toEqual({ ...visible, labs_seen: ["initial", "later"] });
    expect(getState().labsSeen).toEqual(["initial", "later"]);

    fetcher.mockResolvedValueOnce(ok({ ...profile, main: "next" }, newTag));
    await refreshAssistant();
    expect(getState().assistant).toMatchObject({ main: "next", conversations: [{ session_id: "main" }] });
  });

  it("replaces the pair on 200 and clears it when an older manager omits the ETag", async () => {
    const changed = { ...profile, main: "next" };
    fetcher.mockResolvedValueOnce(ok()).mockResolvedValueOnce(ok(changed, newTag))
      .mockResolvedValueOnce(unchanged()).mockResolvedValueOnce(ok(profile, "")).mockResolvedValueOnce(ok(profile, ""));
    await refreshAssistant();
    await refreshAssistant();
    await refreshAssistant();
    expect(getState().assistant).toEqual(changed);
    await refreshAssistant();
    expect(getState().assistant).toEqual(profile);
    await refreshAssistant();
    expect(requests()).toEqual([[null, null], [null, tag], [null, newTag], [null, newTag], [null, null]]);
  });

  it.each([false, true])("retries an unsolicited 304 once without a validator (coalesce %s)", async (coalesce) => {
    fetcher.mockResolvedValueOnce(unchanged());
    await expect(refreshAssistant({ coalesce })).resolves.toBe(true);
    expect(requests()).toEqual([[null, null], [null, null]]);
    expect(getState().assistant).toEqual(profile);
  });

  it("shares the unconditional retry between callers of a coalesced read", async () => {
    const reply = holdResponse();
    const first = refreshAssistant({ coalesce: true });
    const second = refreshAssistant({ coalesce: true });
    reply(unchanged());
    await expect(Promise.all([first, second])).resolves.toEqual([true, true]);
    expect(requests()).toEqual([[null, null], [null, null]]);
  });

  it("reports a second 304 without a body as an error", async () => {
    fetcher.mockResolvedValueOnce(unchanged()).mockResolvedValueOnce(unchanged());
    await expect(refreshAssistant()).rejects.toMatchObject({ status: 304 });
    expect(requests()).toEqual([[null, null], [null, null]]);
    expect(getState().assistant).toBeNull();
    expect(getState().assistantError).toBeTruthy();
  });

  it("does not retry an unsolicited 304 from a retired login", async () => {
    const reply = holdResponse();
    const old = refreshAssistant();
    setToken("token-b");
    reply(unchanged());
    await expect(old).resolves.toBe(false);
    expect(requests()).toEqual([[null, null]]);
  });

  it("keeps direct and filtered reads unconditional", async () => {
    await refreshAssistant();
    const reply = holdResponse();
    const revalidate = refreshAssistant({ coalesce: true });
    await expect(api("/assistant")).resolves.toEqual(profile);
    await expect(api("/assistant", { query: { archived: "1" } })).resolves.toEqual(profile);
    reply(unchanged());
    await expect(revalidate).resolves.toBe(true);
    expect(requests()).toEqual([[null, null], [null, tag], [null, null], [null, null]]);
  });

  it.each([
    ["reset", () => reset()],
    ["another token", () => setToken("token-b")],
    ["a new login with the same token", () => setPairedToken("token-a")],
    ["a temporary view", () => { setToken(""); setTemporaryViewToken("jv_test"); }],
  ] as const)("drops the pair and a late 304 after %s", async (_reason, retire) => {
    await refreshAssistant();
    const reply = holdResponse();
    const old = refreshAssistant();
    retire();
    reply(unchanged());
    await expect(old).resolves.toBe(false);
    await refreshAssistant();
    expect(requests()).toEqual([[null, null], [null, tag], [null, null]]);
  });

  it.each([
    ["304", unchanged],
    ["200", () => ok({ ...profile, main: "old" }, 'W/"a1-old"')],
  ] as const)("discards an old %s after a newer response in the same scope", async (_status, reply) => {
    await refreshAssistant();
    const replyOld = holdResponse();
    const old = refreshAssistant();
    const next = { ...profile, main: "next" };
    fetcher.mockResolvedValueOnce(ok(next, newTag));
    await refreshAssistant();
    replyOld(reply());
    await expect(old).resolves.toBe(false);
    fetcher.mockResolvedValueOnce(unchanged());
    await refreshAssistant();
    expect(getState().assistant).toEqual(next);
    expect(requests().at(-1)).toEqual([null, newTag]);
  });

  it("keeps the pair when the roster confirms its manager and renews route notes when switching back", async () => {
    await refreshAssistant();
    setRosterDefault("m-1");
    fetcher.mockResolvedValueOnce(unchanged());
    await expect(refreshAssistant()).resolves.toBe(true);
    expect(requests().at(-1)).toEqual([null, tag]);
    applyCompleteSessions([{ ...row("main"), last_text: "Latest before switching" }]);
    patchAssistant({ recent_task_chats: true });
    const visible = getState().assistant;

    const named = { ...profile, manager: "m-2", main: "named" };
    fetcher.mockResolvedValueOnce(ok(named, newTag));
    chooseManager("m-2");
    await vi.waitFor(() => expect(getState().assistant).toEqual(named));
    noteConversation("named", undefined);
    fetcher.mockResolvedValueOnce(unchanged());
    await expect(refreshAssistant()).resolves.toBe(true);
    expect(conversationManager("named")).toBe("m-2");
    noteConversation("main", "m-2");
    fetcher.mockResolvedValueOnce(unchanged());
    chooseManager(null);
    await vi.waitFor(() => expect(conversationManager("main")).toBeUndefined());
    expect(getState().assistant).toEqual(visible);
    expect(requests()).toEqual([[null, null], [null, tag], ["m-2", null], ["m-2", newTag], [null, tag]]);
  });

  it("drops the former default's validator even when its page is away and the roster moves back", async () => {
    setRosterDefault("m-1");
    await refreshAssistant();
    const named = { ...profile, manager: "m-2", main: "named" };
    fetcher.mockResolvedValueOnce(ok(named, newTag));
    chooseManager("m-2");
    await vi.waitFor(() => expect(getState().assistant).toEqual(named));

    setRosterDefault("m-3");
    setRosterDefault("m-1");
    fetcher.mockResolvedValueOnce(ok(profile));
    chooseManager(null);
    expect(requests()).toEqual([[null, null], ["m-2", null], [null, null]]);
  });

  it("re-reads when a default response names a different manager than the roster", async () => {
    setRosterDefault("m-1");
    fetcher.mockResolvedValueOnce(ok({ ...profile, manager: "m-2", main: "old-default" }, newTag));
    await expect(refreshAssistant()).resolves.toBe(false);
    await vi.waitFor(() => expect(getState().assistant).toEqual(profile));
    expect(requests()).toEqual([[null, null], [null, null]]);
  });

  it("retires a pending response even when the page switches away and back before it arrives", async () => {
    setRosterDefault("m-1");
    await refreshAssistant();
    const replyOld = holdResponse();
    const old = refreshAssistant();
    const replyNamed = holdResponse();
    chooseManager("m-2");
    const replyCurrent = holdResponse();
    chooseManager(null);
    replyOld(ok({ ...profile, main: "old" }));
    await expect(old).resolves.toBe(false);
    expect(getState().assistant).toEqual(profile);
    replyNamed(ok({ ...profile, manager: "m-2" }, newTag));
    replyCurrent(unchanged());
    expect(requests()).toEqual([[null, null], [null, tag], ["m-2", null], [null, tag]]);
  });

  it.each([
    ["304", unchanged],
    ["200", () => ok({ ...profile, main: "old" })],
  ] as const)("drops the default pair and ignores a late %s from the old manager", async (_status, reply) => {
    setRosterDefault("m-1");
    await refreshAssistant();
    const replyOld = holdResponse();
    const old = refreshAssistant();
    const next = { ...profile, manager: "m-2", main: "new-default" };
    fetcher.mockResolvedValueOnce(ok(next, newTag));
    setRosterDefault("m-2");
    replyOld(reply());
    await expect(old).resolves.toBe(false);
    await vi.waitFor(() => expect(getState().assistant).toEqual(next));
    fetcher.mockResolvedValueOnce(unchanged());
    await expect(refreshAssistant()).resolves.toBe(true);
    expect(requests()).toEqual([[null, null], [null, tag], [null, null], [null, newTag]]);
  });
});
