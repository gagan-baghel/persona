// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentLaunch } from "./new-agent";
import type { Session } from "./types";

const state = vi.hoisted(() => ({
  launches: {} as Record<string, AgentLaunch>,
  machines: [{ id: "m", name: "Machine", online: true }],
  starts: new Map<string, (session: Session) => void>(),
  worktree: vi.fn(),
  launchCount: 0,
}));

vi.mock("./store", () => ({
  getState: () => state,
  putLaunch: (launch: AgentLaunch) => { state.launches[launch.id] = launch; },
}));
vi.mock("./new-agent-started", () => ({
  whenStarted: (id: string, started: (session: Session) => void) => { state.starts.set(id, started); },
}));
vi.mock("./new-agent", () => ({
  deliverLaunch: vi.fn(),
  launchAgent: (input: Record<string, unknown>) => {
    const id = `launch-${++state.launchCount}`;
    const attachments = (input.attachments ?? []) as AgentLaunch["attachments"];
    state.launches[id] = {
      ...input,
      id,
      phase: "creating",
      attachments,
      outgoing: { text: String(input.text), images: attachments.map((attachment) => ({ mime: attachment.mime, data: "BASE64-SECRET" })) },
      uploaded: {},
    } as unknown as AgentLaunch;
    return id;
  },
}));
vi.mock("./worktree", () => ({
  addAgentWorktree: (...args: unknown[]) => state.worktree(...args),
}));

import { credentialOwner, setPairedToken, setToken } from "./api";
import { getGroup, resetGroupsCache } from "./compare-runs";
import { resetRunner, retryRun, startCompare, useRunner } from "./compare-runner";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root | undefined;
let runner: { active: boolean; holds: boolean };
const flush = async () => {
  for (let i = 0; i < 12; i++) await act(async () => { await Promise.resolve(); });
};
function watch(id: string) {
  if (root) act(() => root!.unmount());
  function Probe() {
    runner = useRunner(id);
    return null;
  }
  root = createRoot(document.createElement("div"));
  act(() => root!.render(<Probe />));
}
function input(count = 2) {
  return {
    mid: "m",
    cwd: "/repo",
    nameHint: "compare",
    branch: "main",
    count,
    spec: { launcher: "claude" },
    intoWorkspace: false,
    text: "Compare this privately",
    attachments: [{ id: "attachment", name: "secret.png", mime: "image/png", file: new File(["SECRET"], "secret.png", { type: "image/png" }) }],
  };
}

beforeEach(() => {
  localStorage.clear();
  resetGroupsCache();
  resetRunner();
  state.launches = {};
  state.machines = [{ id: "m", name: "Machine", online: true }];
  state.starts.clear();
  state.launchCount = 0;
  state.worktree = vi.fn((_mid: string, _cwd: string, _name: string, branch: string) => Promise.resolve({ path: `/work/${branch}`, workspace_id: "" }));
  setPairedToken("test");
  credentialOwner();
});

afterEach(() => {
  if (root) act(() => root!.unmount());
  root = undefined;
  resetRunner();
  resetGroupsCache();
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe("Compare attachment lifetime", () => {
  it("releases held Files after handoff and clears base64 on ready without transcript echo", async () => {
    const id = startCompare(input());
    watch(id);
    await flush();
    expect(getGroup(id)?.runs.every((run) => run.phase === "launched")).toBe(true);
    expect(runner.holds).toBe(false);

    for (const run of getGroup(id)!.runs) {
      const launchId = run.launch!;
      const session = { session_id: `session-${launchId}`, machine_id: "m" } as Session;
      state.launches[launchId] = { ...state.launches[launchId], phase: "ready", session };
      act(() => state.starts.get(launchId)!(session));
      expect(state.launches[launchId].outgoing).toBeUndefined();
    }
  });

  it("keeps a worktree failure retryable, then releases held Files once every run launches", async () => {
    state.worktree.mockRejectedValueOnce(new Error("worktree failed"));
    const id = startCompare(input());
    watch(id);
    await flush();
    expect(getGroup(id)?.runs[0].phase).toBe("failed");
    expect(runner.holds).toBe(true);

    act(() => retryRun(id, 1));
    await flush();
    expect(getGroup(id)?.runs.every((run) => run.phase === "launched")).toBe(true);
    expect(runner.holds).toBe(false);
  });

  it("bounds failed groups' held attachments with the 20-group history", async () => {
    state.worktree.mockRejectedValue(new Error("still offline"));
    const ids: string[] = [];
    for (let i = 0; i < 21; i++) {
      ids.push(startCompare(input()));
      await flush();
    }
    watch(ids[0]);
    expect(getGroup(ids[0])).toBeUndefined();
    expect(runner.holds).toBe(false);
    watch(ids.at(-1)!);
    expect(runner.holds).toBe(true);
  });

  it("drops held Files on logout and never starts the old comparison", async () => {
    const pending = (() => {
      let resolve!: (value: { path: string; workspace_id: string }) => void;
      const promise = new Promise<{ path: string; workspace_id: string }>((r) => { resolve = r; });
      return { promise, resolve };
    })();
    state.worktree.mockReturnValueOnce(pending.promise);
    const id = startCompare(input());
    watch(id);
    await Promise.resolve();
    act(() => { setToken(""); });
    expect(runner.holds).toBe(false);
    pending.resolve({ path: "/work/old-login", workspace_id: "" });
    await flush();
    expect(state.launchCount).toBe(0);
    expect(getGroup(id)?.runs.every((run) => run.phase === "failed")).toBe(true);
  });
});
