// @vitest-environment jsdom
// Checkpoint worktree fork UI (Labs: workspace_checkpoint_rewind): the lazy fork dialog and the candidate's minimal
// adopt / discard bar. The role selector reads the unified /model-roles catalog only when collaboration roles is on.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { ApiError } from "../../lib/api";
import type { CheckpointFork, CheckpointForkResponse } from "../../lib/checkpoint-fork";
import { CheckpointForkBar } from "./CheckpointForkBar";
import { CheckpointForkDialog } from "./CheckpointForkDialog";

const mocks = vi.hoisted(() => ({
  forkCheckpoint: vi.fn(),
  loadCheckpointFork: vi.fn(),
  resolveCheckpointFork: vi.fn(),
  modelRoles: vi.fn(),
  navigate: vi.fn(),
  refresh: vi.fn(async () => {}),
}));

vi.mock("../../lib/checkpoint-fork", async (original) => ({
  ...(await original<typeof import("../../lib/checkpoint-fork")>()),
  forkCheckpoint: mocks.forkCheckpoint,
  loadCheckpointFork: mocks.loadCheckpointFork,
  resolveCheckpointFork: mocks.resolveCheckpointFork,
}));
vi.mock("../../lib/model-profiles", async (original) => ({
  ...(await original<typeof import("../../lib/model-profiles")>()),
  modelRoles: mocks.modelRoles,
}));
vi.mock("../../lib/router", async (original) => ({
  ...(await original<typeof import("../../lib/router")>()),
  navigate: mocks.navigate,
}));
vi.mock("../../lib/store", async (original) => ({
  ...(await original<typeof import("../../lib/store")>()),
  refresh: mocks.refresh,
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function forkRecord(overrides: Partial<CheckpointFork> = {}): CheckpointFork {
  return {
    id: "fork_1",
    machine_id: "m",
    source_session_id: "src-1",
    source_turn: 2,
    candidate_session_id: "cand-1",
    worktree_path: "/wt/fork-1",
    branch: "persona/fork/src/2-token",
    state: "active",
    role: "@review",
    model: "opus",
    effort: "high",
    created_at: "2026-12-16T00:00:00Z",
    updated_at: "2026-12-16T00:00:00Z",
    revision: 1,
    ...overrides,
  };
}

const until = async (ok: () => boolean) => {
  for (let i = 0; i < 200 && !ok(); i++) {
    await act(async () => {
      await Promise.resolve();
      await new Promise((resolve) => setTimeout(resolve, 5));
    });
  }
  expect(ok()).toBe(true);
};

const buttonByText = (scope: ParentNode, text: string) =>
  [...scope.querySelectorAll<HTMLButtonElement>("button")].find((button) => button.textContent?.trim() === text);

const setInputValue = (el: HTMLTextAreaElement | HTMLInputElement, value: string) => {
  const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
};

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("zh-Hans");
  vi.clearAllMocks();
  mocks.refresh.mockResolvedValue(undefined);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
});

describe("CheckpointForkDialog", () => {
  it("reads the unified role catalog when collaboration roles is on and submits role, prompt and turn", async () => {
    mocks.modelRoles.mockResolvedValue({
      revision: 1,
      roles: {
        dev: { display_name: "Dev", role_kind: "worker" },
        review: { display_name: "Reviewer", role_kind: "worker" },
        supervise: { display_name: "Supervisor", role_kind: "system" },
      },
    });
    const response: CheckpointForkResponse = { fork: forkRecord(), session: { session_id: "cand-1" } };
    mocks.forkCheckpoint.mockResolvedValue(response);
    const onClose = vi.fn();
    const onStarted = vi.fn();
    await act(async () => {
      root.render(<CheckpointForkDialog open onClose={onClose} mid="m" sid="src-1" turn={2} manager="personal" rolesEnabled onStarted={onStarted} />);
    });
    const dialog = () => document.body.querySelector<HTMLElement>('[role="dialog"]')!;
    await until(() => dialog().querySelector('select option[value="@review"]') !== null);
    expect(mocks.modelRoles).toHaveBeenCalledWith("personal", expect.objectContaining({ signal: expect.any(AbortSignal) }));
    const select = dialog().querySelector<HTMLSelectElement>("select")!;
    expect([...select.options].map((option) => option.value)).toEqual(["", "@dev", "@review"]);
    act(() => {
      select.value = "@review";
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    const textarea = dialog().querySelector<HTMLTextAreaElement>("textarea")!;
    act(() => setInputValue(textarea, "  Try the alternate fix  "));
    await act(async () => void buttonByText(dialog(), t("rewind.fork_submit"))!.click());
    await until(() => mocks.forkCheckpoint.mock.calls.length > 0);
    expect(mocks.forkCheckpoint).toHaveBeenCalledWith("m", "src-1", {
      turn: 2,
      role: "@review",
      prompt: "Try the alternate fix",
      idempotency_key: expect.any(String),
    });
    await until(() => onStarted.mock.calls.length > 0);
    expect(onStarted).toHaveBeenCalledWith(response);
    expect(onClose).toHaveBeenCalled();
  });

  it("does not request roles while collaboration roles is off and opens the candidate session after forking", async () => {
    mocks.forkCheckpoint.mockResolvedValue({ fork: forkRecord({ candidate_session_id: "cand-9" }), session: { session_id: "cand-9" } });
    const onClose = vi.fn();
    await act(async () => {
      root.render(<CheckpointForkDialog open onClose={onClose} mid="m" sid="src-1" turn={1} rolesEnabled={false} />);
    });
    const dialog = () => document.body.querySelector<HTMLElement>('[role="dialog"]')!;
    expect(mocks.modelRoles).not.toHaveBeenCalled();
    expect(dialog().querySelector("select")).toBeNull();
    await act(async () => void buttonByText(dialog(), t("rewind.fork_submit"))!.click());
    await until(() => mocks.navigate.mock.calls.length > 0);
    expect(mocks.forkCheckpoint).toHaveBeenCalledWith("m", "src-1", { turn: 1, idempotency_key: expect.any(String) });
    expect(mocks.refresh).toHaveBeenCalled();
    expect(mocks.navigate).toHaveBeenCalledWith({ name: "session", mid: "m", sid: "cand-9" });
    expect(onClose).toHaveBeenCalled();
  });

  it("creates an idempotency key on plain HTTP without crypto.randomUUID", async () => {
    const original = Object.getOwnPropertyDescriptor(globalThis.crypto, "randomUUID");
    Object.defineProperty(globalThis.crypto, "randomUUID", { value: undefined, configurable: true });
    try {
      mocks.forkCheckpoint.mockResolvedValue({ fork: forkRecord(), session: { session_id: "cand-1" } });
      await act(async () => {
        root.render(<CheckpointForkDialog open onClose={() => {}} mid="m" sid="src-1" turn={1} />);
      });
      const dialog = () => document.body.querySelector<HTMLElement>('[role="dialog"]')!;
      await act(async () => void buttonByText(dialog(), t("rewind.fork_submit"))!.click());
      await until(() => mocks.forkCheckpoint.mock.calls.length > 0);
      expect(mocks.forkCheckpoint).toHaveBeenCalledWith("m", "src-1", {
        turn: 1,
        idempotency_key: expect.stringMatching(/^[0-9a-f-]{36}$/),
      });
    } finally {
      if (original) Object.defineProperty(globalThis.crypto, "randomUUID", original);
      else delete (globalThis.crypto as { randomUUID?: unknown }).randomUUID;
    }
  });

  it("shows a localized refusal in the dialog without closing it", async () => {
    mocks.forkCheckpoint.mockRejectedValue(new ApiError(409, "off", { code: "workspace_checkpoint_rewind_off" }));
    const onClose = vi.fn();
    await act(async () => {
      root.render(<CheckpointForkDialog open onClose={onClose} mid="m" sid="src-1" turn={1} />);
    });
    const dialog = () => document.body.querySelector<HTMLElement>('[role="dialog"]')!;
    await act(async () => void buttonByText(dialog(), t("rewind.fork_submit"))!.click());
    await until(() => dialog().querySelector('[role="alert"]') !== null);
    expect(dialog().querySelector('[role="alert"]')!.textContent).toBe(t("rewind.fork_lab_off"));
    expect(onClose).not.toHaveBeenCalled();
  });
});

describe("CheckpointForkBar", () => {
  it("shows the candidate actions, folds its details and adopts", async () => {
    mocks.loadCheckpointFork.mockResolvedValue({ fork: forkRecord() });
    mocks.resolveCheckpointFork.mockResolvedValue({ fork: forkRecord({ state: "adopted", revision: 2 }) });
    await act(async () => void root.render(<CheckpointForkBar mid="m" sid="cand-1" />));
    await until(() => host.querySelector("[data-checkpoint-fork-bar]") !== null);
    expect(host.textContent).toContain(t("rewind.fork_candidate_title", { turn: 2 }));
    expect(buttonByText(host, t("rewind.fork_adopt"))).toBeDefined();
    expect(buttonByText(host, t("rewind.fork_discard"))).toBeDefined();
    act(() => void buttonByText(host, t("ui-disclosure.details"))!.click());
    await until(() => host.textContent?.includes("/wt/fork-1") === true);
    expect(host.textContent).toContain("persona/fork/src/2-token");
    await act(async () => void buttonByText(host, t("rewind.fork_adopt"))!.click());
    await until(() => mocks.resolveCheckpointFork.mock.calls.length > 0);
    expect(mocks.resolveCheckpointFork).toHaveBeenCalledWith("m", "cand-1", { action: "adopt" });
    await until(() => host.querySelector("[data-checkpoint-fork-bar]") === null);
  });

  it("asks for confirmation before discarding, then cleans up and returns to the source session", async () => {
    mocks.loadCheckpointFork.mockResolvedValue({ fork: forkRecord() });
    mocks.resolveCheckpointFork.mockResolvedValue({ fork: forkRecord({ state: "discarded", revision: 2 }) });
    await act(async () => void root.render(<CheckpointForkBar mid="m" sid="cand-1" />));
    await until(() => host.querySelector("[data-checkpoint-fork-bar]") !== null);
    await act(async () => void buttonByText(host, t("rewind.fork_discard"))!.click());
    const dialog = () => document.body.querySelector<HTMLElement>('[role="dialog"]')!;
    await until(() => document.body.querySelector('[role="dialog"]') !== null);
    expect(dialog().textContent).toContain(t("rewind.fork_discard_confirm_title"));
    expect(dialog().textContent).toContain("/wt/fork-1");
    expect(mocks.resolveCheckpointFork).not.toHaveBeenCalled();
    await act(async () => void buttonByText(dialog(), t("rewind.fork_discard_confirm_action"))!.click());
    await until(() => mocks.resolveCheckpointFork.mock.calls.length > 0);
    expect(mocks.resolveCheckpointFork).toHaveBeenCalledWith("m", "cand-1", { action: "discard" });
    await until(() => mocks.navigate.mock.calls.length > 0);
    expect(mocks.navigate).toHaveBeenCalledWith({ name: "session", mid: "m", sid: "src-1" });
    await until(() => host.querySelector("[data-checkpoint-fork-bar]") === null);
  });

  it("draws nothing for a session that is not an active candidate", async () => {
    mocks.loadCheckpointFork.mockResolvedValue({ fork: forkRecord({ state: "adopted" }) });
    await act(async () => void root.render(<CheckpointForkBar mid="m" sid="cand-1" />));
    await act(async () => {
      await Promise.resolve();
      await new Promise((resolve) => setTimeout(resolve, 10));
    });
    expect(host.querySelector("[data-checkpoint-fork-bar]")).toBeNull();
  });
});
