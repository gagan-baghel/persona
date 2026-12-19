import { afterEach, describe, expect, it, vi } from "vitest";
import type { ChannelDetail } from "../../../lib/channels";
import type { ConfigurationDocument } from "../../../lib/configuration/contract";
import type { ManagerList } from "../../../lib/managers";
import { ResourceConfiguration } from "./resourceConfiguration";

let roster: ManagerList | null = null;
const rosterListeners = new Set<() => void>();
let storeState = {
  assistant: undefined as { manager?: string } | undefined,
  assistantError: undefined as string | undefined,
  readOnlySession: false,
};
const storeListeners = new Set<() => void>();

vi.mock("../../../lib/managers", async (orig) => ({
  ...(await orig<typeof import("../../../lib/managers")>()),
  currentRoster: () => roster,
  onRoster: (fn: () => void) => {
    rosterListeners.add(fn);
    return () => { rosterListeners.delete(fn); };
  },
}));

vi.mock("../../../lib/store", () => ({
  getState: () => storeState,
  subscribe: (fn: () => void) => {
    storeListeners.add(fn);
    return () => { storeListeners.delete(fn); };
  },
}));

const { channelRoutingSource } = await import("./model");

function makeChannel(overrides: Partial<ChannelDetail> = {}): ChannelDetail {
  return {
    id: "chat_1",
    name: "Chat 1",
    kind: "im",
    source: "plugin",
    enabled: true,
    installed: true,
    read_only: false,
    waiting: { answers: 0, asks: 0 },
    conversations: [],
    thread_mode: "per_topic",
    thread_idle_hours: 24,
    revision: "rev-1",
    ...overrides,
  } as ChannelDetail;
}

function makeSource(channel: ChannelDetail, managerId = "work", apiRead = vi.fn(async () => ({ manager: managerId }))) {
  const client = {
    managerId,
    key: `mgr:${managerId}`,
    read: apiRead,
    write: vi.fn(),
  } as unknown as ConstructorParameters<typeof ResourceConfiguration<ChannelDetail>>[1];
  const resource = new ResourceConfiguration<ChannelDetail>(channel.id, client, {
    read: async () => channel,
  });
  return { resource, source: channelRoutingSource(resource), apiRead };
}

afterEach(() => {
  roster = null;
  storeState = { assistant: undefined, assistantError: undefined, readOnlySession: false };
  rosterListeners.clear();
  storeListeners.clear();
  vi.clearAllMocks();
});

describe("channelRoutingSource L2 decoupling", () => {
  const readDoc = async (source: ReturnType<typeof channelRoutingSource>) => (await source.read()) as ConfigurationDocument;

  it("keeps routing editable when /assistant omits retired integrations_v2 and the owning manager is confirmed online", async () => {
    roster = {
      managers: [{ id: "work", name: "Work", online: true, builtin: false, needs_update: false }],
      default: "work",
    } as unknown as ManagerList;
    storeState = { assistant: { manager: "work" }, assistantError: undefined, readOnlySession: false };

    const { resource, source } = makeSource(makeChannel());
    await resource.refresh();
    const doc = await readDoc(source);
    expect(doc.groups[0].fields[0].read_only).toBeUndefined();
    expect(doc.groups[0].fields[1].read_only).toBeUndefined();
  });

  it("turns routing read-only when the owning Manager is offline or needs_update, or when session is read-only", async () => {
    storeState = { assistant: { manager: "work" }, assistantError: undefined, readOnlySession: false };
    roster = {
      managers: [{ id: "work", name: "Work", online: false, builtin: false, needs_update: false }],
      default: "work",
    } as unknown as ManagerList;
    const { resource, source } = makeSource(makeChannel());
    await resource.refresh();

    let doc = await readDoc(source);
    expect(doc.groups[0].fields[0].read_only).toBe(true);
    expect(doc.groups[0].fields[0].disabled_reason).toBeTruthy();

    // Manager comes online but needs_update: still read-only.
    roster = {
      managers: [{ id: "work", name: "Work", online: true, builtin: false, needs_update: true }],
      default: "work",
    } as unknown as ManagerList;
    doc = await readDoc(source);
    expect(doc.groups[0].fields[0].read_only).toBe(true);

    // Manager online & up-to-date, but session is read-only: read-only.
    roster = {
      managers: [{ id: "work", name: "Work", online: true, builtin: false, needs_update: false }],
      default: "work",
    } as unknown as ManagerList;
    storeState.readOnlySession = true;
    doc = await readDoc(source);
    expect(doc.groups[0].fields[0].read_only).toBe(true);
  });

  it("turns routing read-only for market/read_only channels or channels omitting thread_mode", async () => {
    storeState = { assistant: { manager: "work" }, assistantError: undefined, readOnlySession: false };
    const { resource: r1, source: s1 } = makeSource(makeChannel({ thread_mode: undefined }));
    await r1.refresh();
    expect((await readDoc(s1)).groups[0].fields[0].read_only).toBe(true);

    const { resource: r2, source: s2 } = makeSource(makeChannel({ read_only: true }));
    await r2.refresh();
    expect((await readDoc(s2)).groups[0].fields[0].read_only).toBe(true);

    const { resource: r3, source: s3 } = makeSource(makeChannel({ source: "market" }));
    await r3.refresh();
    expect((await readDoc(s3)).groups[0].fields[0].read_only).toBe(true);
  });
});
