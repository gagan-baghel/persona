// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { desktopTerminalLocal } from "./local-bridge";

const target = { machineId: "machine", sessionId: "pane:p1", paneAddress: "p1" };
const nonce = "A".repeat(43);
const prepared = { ok: true, nonce, machineId: target.machineId, handle: "handle" };
const frame = { epoch: "epoch", seq: 1, full: true, cols: 80, rows: 24, data: "YQ==" };

function setup() {
  const preload = {
    prepare: vi.fn().mockResolvedValue(prepared),
    confirm: vi.fn().mockResolvedValue({ ok: true }),
    read: vi.fn().mockResolvedValue({ frames: [frame] }),
    close: vi.fn().mockResolvedValue(undefined),
  };
  Object.defineProperty(window, "personaDesktop", { configurable: true, value: { terminalLocal: preload } });
  return { preload, bridge: desktopTerminalLocal()! };
}

describe("the Desktop terminal bridge contract", () => {
  afterEach(() => { Reflect.deleteProperty(window, "personaDesktop"); });

  it("uses the four preload operations with their exact targets and arguments", async () => {
    const { bridge, preload } = setup();
    expect(await bridge.prepare(target)).toEqual(prepared);
    expect(await bridge.confirm(prepared.handle, nonce)).toEqual({ ok: true });
    expect(await bridge.read(prepared.handle)).toEqual({ frames: [frame] });
    await bridge.close(prepared.handle);
    expect(preload.prepare).toHaveBeenCalledExactlyOnceWith(target);
    expect(preload.confirm).toHaveBeenCalledExactlyOnceWith(prepared.handle, nonce);
    expect(preload.read).toHaveBeenCalledExactlyOnceWith(prepared.handle);
    expect(preload.close).toHaveBeenCalledExactlyOnceWith(prepared.handle);
  });

  it("preserves the documented failure reasons and rejects values outside their enums", async () => {
    const { bridge, preload } = setup();
    preload.prepare.mockResolvedValueOnce({ ok: false, reason: "not_local" }).mockResolvedValueOnce({ ok: false, reason: "machine_mismatch" });
    preload.confirm.mockResolvedValueOnce({ ok: false, reason: "mismatch" }).mockResolvedValueOnce({ ok: false, reason: "not_local" });
    expect(await bridge.prepare(target)).toEqual({ ok: false, reason: "not_local" });
    expect(await bridge.prepare(target)).toBeNull();
    expect(await bridge.confirm(prepared.handle, nonce)).toEqual({ ok: false, reason: "mismatch" });
    expect(await bridge.confirm(prepared.handle, nonce)).toBeNull();
  });

  it.each([{ nonce: "B".repeat(43) }, { machineId: "remote" }])("closes a malformed success with a usable handle (%j)", async (change) => {
    const { bridge, preload } = setup();
    preload.prepare.mockResolvedValue({ ...prepared, ...change });
    expect(await bridge.prepare(target)).toBeNull();
    expect(preload.close).toHaveBeenCalledExactlyOnceWith(prepared.handle);
  });

  it.each([
    { frames: [] }, { frames: [], reason: "read_in_flight" },
    { frames: [], closed: true, reason: "overflow" }, { frames: [frame], closed: false },
  ])("preserves a valid read with optional fields (%j)", async (response) => {
    const { bridge, preload } = setup();
    preload.read.mockResolvedValue(response);
    expect(await bridge.read(prepared.handle)).toEqual(response);
  });

  it.each([
    { closed: true }, { frames: [], closed: 1 }, { frames: [], reason: null },
    { frames: [frame, { ...frame, full: "true" }] }, { frames: [{ ...frame, seq: 1.5 }] },
    { frames: [{ ...frame, data: "YR==" }] }, { frames: Array(17).fill(frame) },
  ])("rejects an entire malformed read (%j)", async (response) => {
    const { bridge, preload } = setup();
    preload.read.mockResolvedValue(response);
    expect(await bridge.read(prepared.handle)).toBeNull();
  });
});
