// @vitest-environment jsdom
import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import {
  ASSISTANT_TOKEN_SPEED_KEY,
  assistantTokenSpeedShown,
  setAssistantTokenSpeedShown,
  useAssistantTokenSpeed,
} from "./assistant-token-speed";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function Probe() {
  const shown = useAssistantTokenSpeed();
  return createElement("div", { "data-assistant-tps": String(shown) });
}

describe("assistant-token-speed preference (#26174)", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    localStorage.clear();
    setAssistantTokenSpeedShown(false);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    localStorage.clear();
    setAssistantTokenSpeedShown(false);
  });

  it("defaults to false, writes and clears localStorage, and notifies subscribers", async () => {
    await act(async () => root.render(createElement(Probe)));
    expect(assistantTokenSpeedShown()).toBe(false);
    expect(localStorage.getItem(ASSISTANT_TOKEN_SPEED_KEY)).toBeNull();
    expect(host.querySelector("[data-assistant-tps]")?.getAttribute("data-assistant-tps")).toBe("false");

    await act(async () => setAssistantTokenSpeedShown(true));
    expect(assistantTokenSpeedShown()).toBe(true);
    expect(localStorage.getItem(ASSISTANT_TOKEN_SPEED_KEY)).toBe("1");
    expect(host.querySelector("[data-assistant-tps]")?.getAttribute("data-assistant-tps")).toBe("true");

    await act(async () => setAssistantTokenSpeedShown(false));
    expect(assistantTokenSpeedShown()).toBe(false);
    expect(localStorage.getItem(ASSISTANT_TOKEN_SPEED_KEY)).toBeNull();
    expect(host.querySelector("[data-assistant-tps]")?.getAttribute("data-assistant-tps")).toBe("false");
  });

  it("syncs across browser tabs via storage events", async () => {
    await act(async () => root.render(createElement(Probe)));
    localStorage.setItem(ASSISTANT_TOKEN_SPEED_KEY, "true");
    await act(async () => {
      dispatchEvent(new StorageEvent("storage", { key: ASSISTANT_TOKEN_SPEED_KEY, newValue: "true" }));
    });
    expect(host.querySelector("[data-assistant-tps]")?.getAttribute("data-assistant-tps")).toBe("true");

    localStorage.removeItem(ASSISTANT_TOKEN_SPEED_KEY);
    await act(async () => {
      dispatchEvent(new StorageEvent("storage", { key: ASSISTANT_TOKEN_SPEED_KEY, oldValue: "true" }));
    });
    expect(host.querySelector("[data-assistant-tps]")?.getAttribute("data-assistant-tps")).toBe("false");
  });
});
