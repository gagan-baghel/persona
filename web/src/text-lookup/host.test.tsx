// @vitest-environment jsdom
// The app-root host (#10977): without the hub's `text_lookup` feature it loads nothing and starts nothing.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "../lib/api";
import { TextLookupHost } from "../views/shell/overlays/TextLookupHost";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const hub = vi.hoisted(() => ({ features: [] as string[], listeners: new Set<() => void>() }));
const loadListener = vi.fn();
const stopListener = vi.fn();
let gate: Promise<void>;

vi.mock("../lib/first-screen-gate", () => ({ afterFirstMessages: () => gate }));
vi.mock("../lib/api", () => ({ api: vi.fn() }));
vi.mock("../lib/store", async () => {
  const { useSyncExternalStore } = await import("react");
  const subscribe = (l: () => void) => {
    hub.listeners.add(l);
    return () => hub.listeners.delete(l);
  };
  return {
    getState: () => ({ features: hub.features }),
    onHubEvent: () => () => {},
    useStore: <T,>(select: (s: { features: string[] }) => T) => useSyncExternalStore(subscribe, () => select({ features: hub.features })),
  };
});

function holdGate() {
  let open!: () => void;
  gate = new Promise<void>((resolve) => { open = resolve; });
  return open;
}

let root: Root;
beforeEach(() => {
  gate = Promise.resolve();
  hub.features = [];
  loadListener.mockClear();
  stopListener.mockClear();
  vi.mocked(api).mockReset().mockResolvedValue({ available: false, underline_saved: false, words: [] });
  vi.doMock("./listen", async (original) => {
    loadListener();
    const { startTextLookup } = await original<typeof import("./listen")>();
    return {
      startTextLookup: (opts: Parameters<typeof startTextLookup>[0]) => {
        const stop = startTextLookup(opts);
        return () => { stop(); stopListener(); };
      },
    };
  });
  root = createRoot(document.body.appendChild(document.createElement("div")));
});
afterEach(() => {
  act(() => root.unmount());
  document.body.replaceChildren();
  vi.doUnmock("./listen");
});

function setFeatures(next: string[]) {
  hub.features = next;
  hub.listeners.forEach((l) => l());
}

describe("the text-lookup host", () => {
  it("starts nothing without the feature, then starts and stops with it", async () => {
    await act(async () => root.render(<TextLookupHost />));
    expect(loadListener).not.toHaveBeenCalled();
    expect(api).not.toHaveBeenCalled();
    expect(document.querySelector("[data-testid=text-lookup]")).toBeNull();
    await act(async () => setFeatures(["text_lookup"]));
    await vi.waitFor(() => expect(api).toHaveBeenCalledExactlyOnceWith("/text-lookup"));
    await act(async () => setFeatures([]));
    expect(stopListener).toHaveBeenCalledTimes(1);
  });

  it("loads the listener and reads status after first messages", async () => {
    const open = holdGate();
    setFeatures(["text_lookup"]);
    await act(async () => root.render(<TextLookupHost />));
    await vi.dynamicImportSettled();
    expect(loadListener).not.toHaveBeenCalled();
    expect(api).not.toHaveBeenCalled();

    await act(async () => open());
    await vi.waitFor(() => expect(api).toHaveBeenCalledExactlyOnceWith("/text-lookup"));
    expect(loadListener).toHaveBeenCalledTimes(1);
  });

  it.each(["the feature turns off", "the host unmounts"])("skips loading when %s before first messages", async (action) => {
    const open = holdGate();
    setFeatures(["text_lookup"]);
    await act(async () => root.render(<TextLookupHost />));
    await act(async () => {
      if (action === "the host unmounts") root.render(null);
      else setFeatures([]);
    });
    await act(async () => open());
    await vi.dynamicImportSettled();
    expect(loadListener).not.toHaveBeenCalled();
    expect(api).not.toHaveBeenCalled();
  });
});
