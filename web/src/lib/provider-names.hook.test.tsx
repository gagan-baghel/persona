// @vitest-environment jsdom
import { act, Profiler } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => vi.fn());
vi.mock("./api", () => ({ api }));

import { forgetProviderNames, launcherTitle, useProviderNames } from "./provider-names";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function Title({ id, need }: { id: string; need?: boolean }) {
  return <span>{launcherTitle(id, useProviderNames("", need))}</span>;
}

let root: Root;
let host: HTMLElement;

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  forgetProviderNames();
  api.mockReset();
});

describe("useProviderNames", () => {
  it("reads the names again when they are forgotten, without remounting", async () => {
    api.mockResolvedValueOnce({ providers: [{ id: "launcher.relay", name: "Team relay" }] });
    await act(async () => root.render(<Title id="relay" />));
    expect(host.textContent).toBe("Team relay");

    // renamed in the provider wizard, which forgets the names it saved over
    api.mockResolvedValueOnce({ providers: [{ id: "launcher.relay", name: "团队中转" }] });
    await act(async () => forgetProviderNames());
    expect(host.textContent).toBe("团队中转");
    expect(api).toHaveBeenCalledTimes(2);
  });

  it("reads when enabled and ignores invalidation while disabled", async () => {
    const onRender = vi.fn();
    const render = (need: boolean) => act(async () => root.render(
      <Profiler id="title" onRender={onRender}><Title id="relay" need={need} /></Profiler>,
    ));
    api.mockResolvedValue({ providers: [] });
    await render(false);
    expect(host.textContent).toBe("relay");
    expect(api).not.toHaveBeenCalled();

    api.mockResolvedValueOnce({ providers: [{ id: "launcher.relay", name: "Team relay" }] });
    await render(true);
    expect(host.textContent).toBe("Team relay");
    expect(api).toHaveBeenCalledTimes(1);

    await render(false);
    expect(host.textContent).toBe("relay");
    onRender.mockClear();
    await act(async () => forgetProviderNames());
    expect(onRender).not.toHaveBeenCalled();
    expect(api).toHaveBeenCalledTimes(1);

    api.mockResolvedValueOnce({ providers: [{ id: "launcher.relay", name: "Updated relay" }] });
    await render(true);
    expect(host.textContent).toBe("Updated relay");
    expect(api).toHaveBeenCalledTimes(2);
  });
});
