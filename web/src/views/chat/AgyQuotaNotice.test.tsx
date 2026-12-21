// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Session } from "../../lib/types";
import { AgyQuotaNotice } from "./AgyQuotaNotice";

const { read, open, start } = vi.hoisted(() => ({ read: vi.fn(), open: vi.fn(), start: vi.fn() }));
vi.mock("../../lib/new-agent", () => ({ openNewAgent: start }));
vi.mock("../../lib/conversation-switch", () => ({ conversationSwitchState: read }));
vi.mock("../../lib/model-switch", () => ({ requestModelPicker: open }));
vi.mock("./ModelPill", () => ({ assistantPickerKey: (machine: string, id: string) => `assistant:${machine}/${id}` }));
vi.mock("../../i18n", () => ({ t: (key: string) => key }));

const session = { machine_id: "machine", session_id: "chat", launcher: "agy@work", model: "gemini", cwd: "/project" } as Session;
let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  read.mockReset();
  open.mockReset();
  start.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

it("offers a manual account picker without starting a handoff", async () => {
  read.mockResolvedValue({ enabled: true, epoch: 1 });
  await act(async () => root.render(<AgyQuotaNotice session={session} assistant canPick />));
  expect(host.textContent).not.toContain("agy_handoff_pending");
  expect(open).not.toHaveBeenCalled();
  act(() => host.querySelector("button")?.click());
  expect(open).toHaveBeenCalledWith("assistant:machine/chat", { intent: "switch-account", launcher: "agy@work", model: "gemini" });
  expect(start).not.toHaveBeenCalled();
});

it("only starts a new Agent flow on a regular session", async () => {
  await act(async () => root.render(<AgyQuotaNotice session={session} assistant={false} canPick />));
  expect(host.textContent).toContain("agy-profiles.new_chat");
  act(() => host.querySelector("button")!.click());
  expect(open).not.toHaveBeenCalled();
  expect(read).not.toHaveBeenCalled();
  expect(start).toHaveBeenCalledWith({ machineId: "machine", cwd: "/project",
    accountIntent: { intent: "switch-account", launcher: "agy@work", model: "gemini" } });
});

it("opens account recovery for the concrete model variant the assistant was running", async () => {
  read.mockResolvedValue({ enabled: true, epoch: 1 });
  const model_pick = { launcher: "agy@work", model: "gemini-4-neon-medium", effort: "high" };
  await act(async () => root.render(<AgyQuotaNotice session={{ ...session, model_pick }} assistant canPick />));
  act(() => host.querySelector("button")!.click());
  expect(open).toHaveBeenCalledWith("assistant:machine/chat", {
    intent: "switch-account", launcher: "agy@work", model: "gemini-4-neon-high",
  });
});

it("shows a handoff only when the Hub confirms it", async () => {
  read.mockResolvedValue({ enabled: true, epoch: 1, agy_fallback_handoff_pending: true });
  await act(async () => root.render(<AgyQuotaNotice session={session} assistant canPick />));
  expect(host.textContent).toContain("agy_handoff_pending");
  expect(host.querySelector("button")).toBeNull();
});
