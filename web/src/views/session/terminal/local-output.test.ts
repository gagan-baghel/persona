// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { LocalTerminalOutput, TerminalLocalProbes } from "./local-output";

const nonce = "A".repeat(43);
const commitment = "B".repeat(42) + "E";
const prepared = { ok: true, handle: "handle", machineId: "m1", nonce };
const admitted = {
  type: "terminal_output_auth", machine_id: "m1", session_id: "pane:p1", nonce,
  status: "admitted", canonical_machine_id: "m1", commitment, lease_ms: 15_000, renewal_ms: 5_000,
};
const eof = { frames: [], closed: true, reason: "closed" };

function frame(seq: number, data = "YQ==") {
  return { epoch: "e1", seq, full: false, cols: 80, rows: 24, data };
}

function desktop(terminalLocal: unknown) {
  Object.defineProperty(window, "personaDesktop", { configurable: true, value: { terminalLocal } });
}

function pending() {
  let resolve!: (value: unknown) => void;
  const promise = new Promise<unknown>((finish) => { resolve = finish; });
  return { promise, resolve };
}

function setup() {
  const bridge = {
    prepare: vi.fn(async (_target: unknown): Promise<unknown> => prepared),
    confirm: vi.fn(async (_handle: string, _digest: string): Promise<unknown> => ({ ok: true })),
    read: vi.fn((_handle: string): Promise<unknown> => pending().promise),
    close: vi.fn(async (_handle: string) => {}),
  };
  const options = {
    machineId: "m1",
    sessionId: "pane:p1",
    paneAddress: "p1",
    probes: new TerminalLocalProbes(),
    eligible: vi.fn(() => true),
    sendAuth: vi.fn(),
    offer: vi.fn(() => true),
    onDrop: vi.fn(),
  };
  desktop(bridge);
  return { bridge, options, output: new LocalTerminalOutput(options) };
}

const settle = () => vi.advanceTimersByTimeAsync(0);

describe("Single pane local output", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => {
    Reflect.deleteProperty(window, "personaDesktop");
    vi.useRealTimers();
  });

  it("looks up no bridge while disabled, and requires an epoch established by the Hub", async () => {
    const { output, options } = setup();
    const lookup = vi.fn(() => undefined);
    Object.defineProperty(window, "personaDesktop", { configurable: true, get: lookup });
    options.eligible.mockReturnValue(false);
    output.refresh(1, "e1");
    await vi.advanceTimersByTimeAsync(60_000);
    options.eligible.mockReturnValue(true);
    output.refresh(1, null);
    expect(lookup).not.toHaveBeenCalled();
    expect(options.sendAuth).not.toHaveBeenCalled();
  });

  it.each(["ordinary browser", "incompatible preload"])("skips an %s", async (surface) => {
    const { output, options, bridge } = setup();
    if (surface === "ordinary browser") Reflect.deleteProperty(window, "personaDesktop");
    else desktop({ ...bridge, read: true });
    output.refresh(1, "e1");
    await settle();
    expect(bridge.prepare).not.toHaveBeenCalled();
    expect(options.sendAuth).not.toHaveBeenCalled();
  });

  it("leaves remote panes on the Hub after the Desktop's machine check", async () => {
    const { output, options, bridge } = setup();
    bridge.prepare.mockResolvedValue({ ok: false, reason: "not_local" });
    output.refresh(1, "e1");
    await settle();
    output.refresh(2, "e2");
    await vi.advanceTimersByTimeAsync(60_000);
    expect(bridge.prepare).toHaveBeenCalledExactlyOnceWith({ machineId: "m1", sessionId: "pane:p1", paneAddress: "p1" });
    expect(options.sendAuth).not.toHaveBeenCalled();
    expect(bridge.confirm).not.toHaveBeenCalled();
    expect(bridge.read).not.toHaveBeenCalled();
    expect(options.onDrop).not.toHaveBeenCalled();
  });

  it("coalesces simultaneous machine checks, even if the first pane closes before the remote reply", async () => {
    const { output, options, bridge } = setup();
    const checking = pending();
    bridge.prepare.mockReturnValueOnce(checking.promise);
    const second = new LocalTerminalOutput({ ...options, sessionId: "pane:p2", paneAddress: "p2" });
    output.refresh(1, "e1");
    output.stop();
    second.refresh(1, "e2");
    expect(bridge.prepare).toHaveBeenCalledTimes(1);
    checking.resolve({ ok: false, reason: "not_local" });
    await settle();
    second.refresh(1, "e2");
    await vi.advanceTimersByTimeAsync(60_000);
    expect(bridge.prepare).toHaveBeenCalledTimes(1);
    expect(options.sendAuth).not.toHaveBeenCalled();
    second.stop();
  });

  it("ignores a late remote identity after the cache has moved to another epoch", () => {
    const probes = new TerminalLocalProbes();
    const old = probes.begin("m1")!;
    probes.reset();
    const current = probes.begin("m1")!;
    old(true);
    expect(probes.begin("m1")).toBeNull(); // the current probe still owns the machine check
    current(false);
    expect(probes.begin("m1")).not.toBeNull();
  });

  it("suppresses all further prepares when a definitive remote reply arrives after the probe deadline", async () => {
    const { output, options, bridge } = setup();
    const checking = pending();
    bridge.prepare.mockReturnValueOnce(checking.promise);
    output.refresh(1, "e1");
    await vi.advanceTimersByTimeAsync(1_000);
    expect(options.onDrop).toHaveBeenCalledOnce();
    checking.resolve({ ok: false, reason: "not_local" });
    await settle();
    const second = new LocalTerminalOutput({ ...options, sessionId: "pane:p2", paneAddress: "p2" });
    second.refresh(1, "e2");
    await vi.advanceTimersByTimeAsync(60_000);
    expect(bridge.prepare).toHaveBeenCalledTimes(1);
    expect(options.sendAuth).not.toHaveBeenCalled();
    second.stop();
  });

  it("uses the prepared nonce on the Hub, confirms its commitment and reads one batch at a time", async () => {
    const { output, options, bridge } = setup();
    const firstBatch = pending();
    bridge.read.mockReturnValueOnce(firstBatch.promise);
    output.refresh(7, "e1");
    await settle();
    expect(options.sendAuth).toHaveBeenCalledExactlyOnceWith({
      type: "terminal_output_auth", machine_id: "m1", session_id: "pane:p1", local_machine_id: "m1", nonce,
    });
    output.onAuth({ ...admitted, nonce: "different" });
    output.onAuth({ ...admitted, session_id: "other" });
    expect(bridge.confirm).not.toHaveBeenCalled();
    output.onAuth(admitted);
    output.onAuth(admitted);
    await settle();
    expect(bridge.confirm).toHaveBeenCalledExactlyOnceWith("handle", commitment);
    expect(bridge.read).toHaveBeenCalledExactlyOnceWith("handle");
    firstBatch.resolve({ frames: [frame(2), frame(3, "YWI=")] });
    await settle();
    expect(options.offer.mock.calls).toEqual([
      [{ epoch: "e1", seq: 2, full: false, cols: 80, rows: 24, data: "YQ==" }, 7],
      [{ epoch: "e1", seq: 3, full: false, cols: 80, rows: 24, data: "YWI=" }, 7],
    ]);
    expect(bridge.read).toHaveBeenCalledTimes(2);
    output.stop();
    expect(bridge.close).toHaveBeenCalledExactlyOnceWith("handle");
  });

  it.each([
    { canonical_machine_id: "m2" },
    { commitment: "B".repeat(43) },
    { lease_ms: 0 },
    { status: "unavailable" },
  ])("drops an unusable auth reply (%j) before beginning any reads", async (change) => {
    const { output, options, bridge } = setup();
    output.refresh(1, "e1");
    await settle();
    output.onAuth({ ...admitted, ...change });
    expect(bridge.close).toHaveBeenCalledExactlyOnceWith("handle");
    expect(bridge.confirm).not.toHaveBeenCalled();
    expect(bridge.read).not.toHaveBeenCalled();
    expect(options.onDrop).toHaveBeenCalledOnce();
  });

  it("drops when Desktop cannot verify the proof against the Hub's commitment", async () => {
    const { output, options, bridge } = setup();
    bridge.confirm.mockResolvedValue({ ok: false, reason: "mismatch" });
    output.refresh(1, "e1");
    await settle();
    output.onAuth(admitted);
    await settle();
    expect(bridge.close).toHaveBeenCalledExactlyOnceWith("handle");
    expect(bridge.read).not.toHaveBeenCalled();
    expect(options.onDrop).toHaveBeenCalledOnce();
  });

  it.each([
    eof,
    { closed: false, frames: [] },
    { closed: false, frames: [frame(2), frame(3, "!@#?")] },
    { closed: false, frames: [frame(2, "YR==")] },
    { frames: [], reason: "not_confirmed" },
    { closed: false, frames: [{ ...frame(2), epoch: "e2" }] },
  ])("falls back immediately on EOF or malformed local output (%j)", async (response) => {
    const { output, options, bridge } = setup();
    bridge.read.mockResolvedValueOnce(response);
    output.refresh(1, "e1");
    await settle();
    output.onAuth(admitted);
    await settle();
    expect(options.offer).not.toHaveBeenCalled();
    expect(bridge.close).toHaveBeenCalledExactlyOnceWith("handle");
    expect(options.onDrop).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(1_000);
    expect(bridge.prepare).toHaveBeenCalledTimes(2);
  });

  it("stops processing a batch as soon as the merge rejects a gap or backlog", async () => {
    const { output, options, bridge } = setup();
    bridge.read.mockResolvedValueOnce({ closed: false, frames: [frame(4), frame(5)] });
    options.offer.mockReturnValue(false);
    output.refresh(1, "e1");
    await settle();
    output.onAuth(admitted);
    await settle();
    expect(options.offer).toHaveBeenCalledOnce();
    expect(bridge.read).toHaveBeenCalledOnce();
    expect(bridge.close).toHaveBeenCalledExactlyOnceWith("handle");
    expect(options.onDrop).toHaveBeenCalledOnce();
  });

  it("bounds the full prepare/authorize/confirm attempt and closes a late handle", async () => {
    const { output, options, bridge } = setup();
    const slowPrepare = pending();
    bridge.prepare.mockReturnValueOnce(slowPrepare.promise);
    output.refresh(1, "e1");
    await vi.advanceTimersByTimeAsync(999);
    expect(options.onDrop).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(options.onDrop).toHaveBeenCalledOnce();
    slowPrepare.resolve(prepared);
    await settle();
    expect(bridge.close).toHaveBeenCalledExactlyOnceWith("handle");
    expect(options.sendAuth).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1_000);
    expect(options.sendAuth).toHaveBeenCalledOnce();
  });

  it("doubles visible availability retries from one second to thirty and suspends them while hidden", async () => {
    const { output, options, bridge } = setup();
    bridge.prepare.mockResolvedValue({ ok: false, reason: "unavailable" });
    output.refresh(1, "e1");
    await settle();
    let attempts = 1;
    for (const delay of [1, 2, 4, 8, 16, 30, 30]) {
      await vi.advanceTimersByTimeAsync(delay * 1_000 - 1);
      expect(bridge.prepare).toHaveBeenCalledTimes(attempts);
      await vi.advanceTimersByTimeAsync(1);
      expect(bridge.prepare).toHaveBeenCalledTimes(++attempts);
    }
    options.eligible.mockReturnValue(false);
    output.refresh(1, "e1");
    await vi.advanceTimersByTimeAsync(60_000);
    expect(bridge.prepare).toHaveBeenCalledTimes(attempts);
    options.eligible.mockReturnValue(true);
    output.refresh(1, "e1");
    expect(bridge.prepare).toHaveBeenCalledTimes(attempts + 1);
  });

  it.each(["toggle", "disconnect", "epoch"])("rejects a pending read after %s closes the local generation", async (event) => {
    const { output, options, bridge } = setup();
    const read = pending();
    bridge.read.mockReturnValueOnce(read.promise);
    output.refresh(1, "e1");
    await settle();
    output.onAuth(admitted);
    await settle();
    if (event === "toggle") {
      options.eligible.mockReturnValue(false);
      output.refresh(1, "e1");
    } else if (event === "epoch") {
      output.refresh(1, "e2");
    } else output.stop();
    expect(bridge.close).toHaveBeenCalledExactlyOnceWith("handle");
    read.resolve({ closed: false, frames: [frame(2)] });
    await settle();
    expect(options.offer).not.toHaveBeenCalled();
    expect(options.onDrop).not.toHaveBeenCalled();
  });
});
