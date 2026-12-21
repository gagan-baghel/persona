// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { openCloseAgent } from "../lib/close-agent";
import { getState, reset } from "../lib/store";
import type { Machine, Session } from "../lib/types";
import { idleImports } from "../startup-preload";

vi.mock("./chat/CloseAgentDialog", () => ({
  CloseAgentDialog: ({
    session,
    machineName,
    onClose,
    open,
  }: {
    open: boolean;
    session: Session;
    machineName: string;
    onClose: () => void;
  }) => (
    <div data-testid="close-agent-dialog" data-open={String(open)} data-machine={machineName}>
      <span>{session.machine_id}/{session.session_id}</span>
      <button type="button" data-testid="close-agent-dismiss" onClick={onClose}>Close</button>
    </div>
  ),
}));

import { CloseAgentLauncher } from "./shell/overlays/CloseAgentLauncher";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function makeSession(patch: Partial<Session> = {}): Session {
  return {
    machine_id: "m1",
    session_id: "s1",
    status: "idle",
    title: "Build task",
    cwd: "/work/repo",
    updated_at: "2026-11-26T00:00:00Z",
    ...patch,
  };
}

function makeMachine(patch: Partial<Machine> = {}): Machine {
  return {
    id: "m1",
    name: "Studio",
    online: true,
    ...patch,
  };
}

describe("CloseAgentLauncher", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    reset();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    reset();
  });

  it("renders nothing until openCloseAgent fires, resolves machine name, and unmounts on close", async () => {
    getState().machines = [
      makeMachine({ id: "m1", name: "Alpha", hub_id: "h1", hub_name: "Home" }),
      makeMachine({ id: "m2", name: "Beta", hub_id: "h2", hub_name: "Office" }),
    ];
    act(() => root.render(<CloseAgentLauncher />));
    expect(host.querySelector('[data-testid="close-agent-dialog"]')).toBeNull();

    await act(async () => {
      openCloseAgent(makeSession({ machine_id: "m1", session_id: "s-launch" }));
      await vi.dynamicImportSettled();
    });

    const dialog = host.querySelector('[data-testid="close-agent-dialog"]');
    expect(dialog).not.toBeNull();
    expect(dialog?.getAttribute("data-open")).toBe("true");
    expect(dialog?.getAttribute("data-machine")).toBe("Home · Alpha");
    expect(dialog?.textContent).toContain("m1/s-launch");

    act(() => host.querySelector<HTMLButtonElement>('[data-testid="close-agent-dismiss"]')!.click());
    expect(host.querySelector('[data-testid="close-agent-dialog"]')).toBeNull();
  });

  it("loads CloseAgentDialog only on open (outside idle tier) and keeps CloseAgentHost out of App.tsx", () => {
    const launcher = readFileSync(join(__dirname, "shell/overlays/CloseAgentLauncher.tsx"), "utf8");
    expect(launcher).toContain('lazyDialog(() => import("../../chat/CloseAgentDialog").then((m) => m.CloseAgentDialog))');
    expect(idleImports(launcher)).toEqual([]);

    const app = readFileSync(join(__dirname, "../App.tsx"), "utf8");
    expect(app).toContain("CloseAgentLauncher");
    expect(app).not.toContain("CloseAgentHost");
  });
});
