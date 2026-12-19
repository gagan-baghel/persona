// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from "vitest";

const io = vi.hoisted(() => ({
  assistant: undefined as { main: string; main_machine_id: string } | undefined,
  sendDraft: vi.fn(),
  navigate: vi.fn(),
}));

vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return { ...real, getState: () => ({ ...real.getState(), assistant: io.assistant }) };
});
vi.mock("../../lib/drafts", async (original) => {
  const real = await original<typeof import("../../lib/drafts")>();
  return { ...real, sendDraft: io.sendDraft };
});
vi.mock("../../lib/router", async (original) => {
  const real = await original<typeof import("../../lib/router")>();
  return { ...real, navigate: io.navigate };
});

import { composeAssistant } from "./ExtensionView";

beforeEach(() => {
  io.assistant = undefined;
  io.sendDraft.mockReset();
  io.navigate.mockReset();
  window.history.replaceState({}, "", "/extension/example/main");
});

describe("composeAssistant", () => {
  it("opens only a new conversation draft even when the main conversation has a known machine", () => {
    io.assistant = { main: "main-1", main_machine_id: "main-node" };
    composeAssistant("What happened today?");
    expect(io.sendDraft).toHaveBeenCalledExactlyOnceWith("persona-new", { type: "replace", text: "What happened today?" });
    expect(io.navigate).toHaveBeenCalledExactlyOnceWith("/persona/new");
  });

  it("opens a standalone conversation rather than starting the first main chat", () => {
    window.history.replaceState({}, "", "/persona");
    composeAssistant("What happened today?");
    expect(io.sendDraft).toHaveBeenCalledExactlyOnceWith("persona-new", { type: "replace", text: "What happened today?" });
    expect(io.navigate).toHaveBeenCalledExactlyOnceWith("/persona/new");
  });

  it("replaces the draft without navigating when the new conversation is already open", () => {
    io.assistant = { main: "main-1", main_machine_id: "main-node" };
    window.history.replaceState({}, "", "/persona/new");
    composeAssistant("What happened today?");
    expect(io.sendDraft).toHaveBeenCalledExactlyOnceWith("persona-new", { type: "replace", text: "What happened today?" });
    expect(io.navigate).not.toHaveBeenCalled();
  });
});
