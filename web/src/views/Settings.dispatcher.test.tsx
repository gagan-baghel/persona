// @vitest-environment jsdom
import { act, Suspense } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { Settings } from "./Settings";

const loadEntry = vi.hoisted(() => vi.fn());

vi.mock("../lib/store", () => ({
  useStore: () => { throw new Error("The Settings entry should open independently of the store"); },
}));
vi.mock("./settings-v2/SettingsV2Entry", () => {
  loadEntry();
  return {
    default: ({ onToggleSidebar }: { onToggleSidebar: () => void }) => (
      <button onClick={onToggleSidebar}>Settings</button>
    ),
  };
});

it("loads the Settings home on demand without waiting for the assistant profile", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const host = document.createElement("div");
  const root = createRoot(host);
  const toggleSidebar = vi.fn();
  const render = () => act(async () => root.render(
    <Suspense fallback={null}><Settings onToggleSidebar={toggleSidebar} /></Suspense>,
  ));
  try {
    expect(loadEntry).not.toHaveBeenCalled();
    await render();
    await act(() => vi.dynamicImportSettled());
    expect(host.textContent).toBe("Settings");
    expect(loadEntry).toHaveBeenCalledOnce();
    act(() => host.querySelector("button")!.click());
    expect(toggleSidebar).toHaveBeenCalledOnce();

  } finally {
    act(() => root.unmount());
    vi.unstubAllGlobals();
  }
});
