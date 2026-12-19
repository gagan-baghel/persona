// Hand to AI from the Inbox's bar (lib/inbox-handoff.ts): the asks and Agents come from the item's manager when it sends
// them (#19151), else this client's own; a hand-off waits five seconds behind its toast, Undo takes it back (a typed one
// goes back to its field), View sends it at once, a failure waits for Retry, and the pointer on the toast holds the time.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { agentChoices, conversationChoices, conversationChoicesInMenu, handOffPresets, HandOffQueue, startTarget, type AgentChoice, type HandOffJob } from "./inbox-handoff";
import type { InboxHandoffOffers } from "./inbox-offers-wire";
import { machineID, sessionID } from "./ids-wire";
import { canDraft } from "./inbox-page";
import type { InboxItem } from "./inbox";

const hubPresets: InboxHandoffOffers["presets"] = [
  { id: "summarize", title: "Summarize & suggest reply", ask: "Summarize it, tell me what to do, and suggest a reply" },
  { id: "background", title: "Look into it", ask: "Look into the background, then tell me" },
  { id: "handle", title: "Handle it", ask: "Handle it for me, but ask before replying" },
];
const agent = (n: number): AgentChoice => ({ machine_id: "m1", session_id: `s${n}`, title: `Agent ${n}`, machine: "Laptop" });
const hubAgent = (n: number) => ({ machine_id: machineID("m1"), session_id: sessionID(`s${n}`), title: `Agent ${n}`, machine: "Laptop", active_at: "2026-12-01T00:00:00Z" });

describe("what an item offers", () => {
  it("takes the manager's asks in its order, else this client's own words", () => {
    expect(handOffPresets({ presets: hubPresets }).map((p) => [p.id, p.title, p.ask])).toEqual(hubPresets.map((p) => [p.id, p.title, p.ask]));
    const own = handOffPresets(undefined);
    expect(own.map((p) => p.id)).toEqual(["summarize", "background", "handle"]);
    expect(own.map((p) => p.ask)).toEqual([t("lib-inbox-page.handoff_summarize"), t("lib-inbox-page.handoff_research"), t("lib-inbox-page.handoff_handle")]);
    expect(own[1].title).toBe(t("inbox-quick.preset_background"));
    // an empty or broken list from the hub is no list
    expect(handOffPresets({ presets: [] }).map((p) => p.id)).toEqual(["summarize", "background", "handle"]);
  });

  it("offers the manager's Agents, and the others this client lists under More… only when the manager counts more", () => {
    const own = [1, 2, 3, 4, 5].map(agent);
    expect(agentChoices({ targets: [hubAgent(4), hubAgent(2)], more: 0 }, own)).toEqual({ first: [agent(4), agent(2)], more: [] });
    expect(agentChoices({ targets: [hubAgent(4), hubAgent(2)], more: 2 }, own).more).toEqual([agent(1), agent(3), agent(5)]);
    // an older hub: this client's own, three, then the rest
    expect(agentChoices(undefined, own)).toEqual({ first: own.slice(0, 3), more: own.slice(3) });
  });

  it("starts where this source went last time while it is offered, else the main chat", () => {
    const agents = [agent(1), agent(2)];
    expect(startTarget(null, agents)).toEqual({ target: { kind: "main" }, resolved: null });
    expect(startTarget("new", agents).target).toEqual({ kind: "new" });
    const back = startTarget("agent:m1/s2", agents);
    expect(back.target).toEqual({ kind: "agent", ...agent(2) });
    expect(back.resolved).toEqual({ target: "agent:m1/s2", lastTime: true, gone: false });
    const gone = startTarget("agent:m1/s9", agents);
    expect(gone.target).toEqual({ kind: "main" });
    expect(gone.resolved?.gone).toBe(true);
  });

  it("uses only the offered conversations and keeps a remembered overflow choice visible", () => {
    const offered = [3, 2, 1].map((n) => {
      const { machine_id, session_id, active_at } = hubAgent(n);
      return { machine_id, session_id, active_at, title: `Conversation ${n}` };
    });
    const conversations = conversationChoices({ presets: [], targets: [], more: 0, conversations: offered });
    const previous = startTarget("conversation:m1/s1", [], conversations);
    expect(previous.resolved?.lastTime).toBe(true);
    expect(previous.target).toEqual({ kind: "conversation", ...conversations[2] });
    expect(conversationChoicesInMenu(conversations, previous.target).map((c) => c.session_id)).toEqual(["s1", "s3"]);
    expect(conversationChoices()).toEqual([]);
    expect(startTarget("conversation:m1/s1", [agent(1)])).toEqual({ target: { kind: "main" }, resolved: { target: "main", lastTime: false, gone: true } });
  });

  it("offers Draft reply as the manager says, else by this client's rule", () => {
    const item = (over: Partial<InboxItem>): InboxItem => ({ id: "x", source: "github", kind: "mention", account: "gh", account_name: "GitHub", title: "PR", preview: "", count: 1, ...over });
    expect(canDraft(item({ connector: { thread: "t", can_reply: false } }))).toBe(false);
    expect(canDraft(item({}))).toBe(true);
    expect(canDraft(item({ can_draft: false }))).toBe(false);
    expect(canDraft(item({ connector: { thread: "t", can_reply: false }, can_draft: true }))).toBe(true);
  });
});

describe("a hand-off held behind its toast", () => {
  let sent: HandOffJob<string>[];
  let opened: HandOffJob<string>[];
  let fail: unknown;
  let queue: HandOffQueue<string>;
  const job = (over: Partial<HandOffJob<string>> = {}) => ({ key: "item-1", item: "item-1", target: { kind: "main" as const }, label: "Look into it", ask: "Look into the background", preset: "background", typed: false, ...over });
  const phases = () => queue.snapshot().map((j) => j.phase);

  beforeEach(() => {
    vi.useFakeTimers();
    sent = [];
    opened = [];
    fail = undefined;
    queue = new HandOffQueue<string>({
      deliver: async (j) => {
        if (fail) throw fail;
        sent.push(j);
      },
      open: (j) => opened.push(j),
      describe: (e) => (e instanceof Error ? e.message : String(e)),
    });
  });
  afterEach(() => vi.useRealTimers());

  it("goes after five seconds, then says so for a while", async () => {
    queue.queue(job());
    expect(phases()).toEqual(["queued"]);
    await vi.advanceTimersByTimeAsync(4900);
    expect(sent).toEqual([]);
    await vi.advanceTimersByTimeAsync(100);
    expect(sent.map((j) => j.ask)).toEqual(["Look into the background"]);
    expect(phases()).toEqual(["sent"]);
    await vi.advanceTimersByTimeAsync(5000);
    expect(phases()).toEqual([]);
  });

  it("Undo takes it back before it goes; a typed ask goes back to its field", async () => {
    const restored: [string, string][] = [];
    queue.restore = (key, text) => restored.push([key, text]);
    const id = queue.queue(job());
    queue.undo(id);
    const typed = queue.queue(job({ typed: true, ask: "Ask Ana first", label: "Ask Ana first", preset: undefined }));
    expect(queue.undo(typed)?.ask).toBe("Ask Ana first");
    await vi.advanceTimersByTimeAsync(10_000);
    expect(sent).toEqual([]);
    expect(phases()).toEqual([]);
    expect(restored).toEqual([["item-1", "Ask Ana first"]]);
  });

  it("View sends it at once and opens where it went", async () => {
    const id = queue.queue(job());
    queue.view(id);
    await vi.advanceTimersByTimeAsync(0);
    expect(sent).toHaveLength(1);
    expect(opened).toHaveLength(1);
    expect(phases()).toEqual([]);
    // once sent, View opens without sending again
    const other = queue.queue(job({ key: "item-2" }));
    await vi.advanceTimersByTimeAsync(5000);
    queue.view(other);
    expect(sent).toHaveLength(2);
    expect(opened).toHaveLength(2);
  });

  it("a new ask for the same item replaces the one still waiting", async () => {
    queue.queue(job());
    queue.queue(job({ preset: "handle", ask: "Handle it" }));
    queue.queue(job({ key: "item-2" }));
    expect(queue.snapshot().map((j) => [j.key, j.ask])).toEqual([["item-1", "Handle it"], ["item-2", "Look into the background"]]);
    await vi.advanceTimersByTimeAsync(5000);
    expect(sent.map((j) => j.ask)).toEqual(["Handle it", "Look into the background"]);
  });

  it("a failure waits for Retry, which sends it again", async () => {
    fail = new Error("hub unreachable");
    const id = queue.queue(job());
    await vi.advanceTimersByTimeAsync(5000);
    expect(queue.snapshot()[0]).toMatchObject({ phase: "failed", error: "hub unreachable" });
    await vi.advanceTimersByTimeAsync(60_000);
    expect(phases()).toEqual(["failed"]);
    fail = undefined;
    queue.retry(id);
    await vi.advanceTimersByTimeAsync(0);
    expect(sent).toHaveLength(1);
    expect(phases()).toEqual(["sent"]);
  });

  it("the pointer on its toast holds the time, which runs on after", async () => {
    const id = queue.queue(job());
    await vi.advanceTimersByTimeAsync(3000);
    queue.hold(id, true);
    await vi.advanceTimersByTimeAsync(20_000);
    expect(sent).toEqual([]);
    queue.hold(id, false);
    await vi.advanceTimersByTimeAsync(1900);
    expect(sent).toEqual([]);
    await vi.advanceTimersByTimeAsync(100);
    expect(sent).toHaveLength(1);
  });

  it("closing a waiting toast lets it go rather than taking it back", async () => {
    const id = queue.queue(job());
    queue.dismiss(id);
    await vi.advanceTimersByTimeAsync(0);
    expect(sent).toHaveLength(1);
  });

  it("Undo calls restore with the job id before subscribers see the job dropped", () => {
    const events: string[] = [];
    let droppedId = -1;
    queue.restore = (key, text, id) => {
      expect(queue.snapshot().some((j) => j.id === id)).toBe(true);
      events.push(`restore:${key}:${text}:${id}`);
    };
    queue.subscribe(() => {
      if (droppedId !== -1 && !queue.snapshot().some((j) => j.id === droppedId)) {
        events.push(`dropped:${droppedId}`);
      }
    });
    const id = queue.queue(job({
      typed: true,
      ask: "",
      label: "1 image",
      preset: undefined,
      images: [{ mime: "image/png", data: "AA" }],
    }));
    droppedId = id;
    queue.undo(id);
    expect(events).toEqual([`restore:item-1::${id}`, `dropped:${id}`]);
  });

  it("Undo still drops the job and cancels its timer if restore throws", async () => {
    queue.restore = () => { throw new Error("restore failed"); };
    const id = queue.queue(job({ typed: true, ask: "keep", label: "keep", preset: undefined }));
    expect(() => queue.undo(id)).toThrow("restore failed");
    expect(queue.snapshot()).toEqual([]);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(sent).toEqual([]);
  });
});
