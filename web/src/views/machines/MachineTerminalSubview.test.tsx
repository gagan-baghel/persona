// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const navigateMock = vi.fn();
vi.mock("../../lib/router", () => ({ navigate: (...args: unknown[]) => navigateMock(...args) }));

import { MachineTerminalSubview } from "./MachineTerminalSubview";

describe("MachineTerminalSubview", () => {
  let host: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    navigateMock.mockReset();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
  });

  it("hands /machines/<id>/terminal over to that computer's Terminal page, replacing the address", () => {
    act(() => root.render(<MachineTerminalSubview machine={{ id: "mac studio", name: "Mac Studio", online: true } as never} />));
    expect(navigateMock).toHaveBeenCalledTimes(1);
    expect(navigateMock).toHaveBeenCalledWith({ name: "shell", mid: "mac studio" }, true);
  });
});
