// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { api } from "./api";
import { openFirstScreenGate } from "./first-screen-gate";
import { useSpaceOrder } from "./space-order";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const handlers = new Map<string, (msg?: { space_order?: boolean }) => void>();
vi.mock("./api", () => ({ api: vi.fn() }));
vi.mock("./store", () => {
  const state = { features: ["sessions_space_order"] };
  return {
    getState: () => state,
    useStore: (select: (s: typeof state) => unknown) => select(state),
    onHubEvent: (event: string, fn: (msg?: { space_order?: boolean }) => void) => {
      handlers.set(event, fn);
      return () => handlers.delete(event);
    },
  };
});

function Probe() {
  const order = useSpaceOrder(true);
  return order?.get("machine/space") ?? "local";
}

afterEach(() => { vi.useRealTimers(); });

it("folds early list events into one read and keeps later event timing", async () => {
  vi.useFakeTimers();
  vi.mocked(api).mockResolvedValue({ space_order: [{ machine_id: "machine", id: "space" }] });
  const host = document.createElement("div");
  const root = createRoot(host);
  const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
  const hintOrder = () => handlers.get("sessions_list")?.({ space_order: true });
  const hello = () => handlers.get("hello")?.();
  try {
    act(() => root.render(<Probe />));
    hello();
    hintOrder();
    await advance(1_500);
    expect(api).not.toHaveBeenCalled();
    expect(host.textContent).toBe("local");

    openFirstScreenGate();
    await advance(0);
    expect(api).toHaveBeenCalledExactlyOnceWith("/sessions?agents_only=1&summary=1&limit=1&with_space_order=1");
    expect(host.textContent).toBe("0");

    hello();
    await advance(0);
    expect(api).toHaveBeenCalledTimes(2);
    hintOrder();
    await advance(0);
    expect(api).toHaveBeenCalledTimes(3);
    handlers.get("sessions_delta")?.();
    await advance(1_499);
    expect(api).toHaveBeenCalledTimes(3);
    await advance(1);
    expect(api).toHaveBeenCalledTimes(4);
  } finally {
    act(() => root.unmount());
  }
});
