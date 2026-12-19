// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import type { AssistantInfo } from "../../lib/types";
import { MainRotationNotice } from "./MainRotationNotice";

const fake = vi.hoisted(() => ({ assistant: null as AssistantInfo | null, navigate: vi.fn() }));
vi.mock("../../lib/store", () => ({ useStore: (select: (state: typeof fake) => unknown) => select(fake) }));
vi.mock("../../lib/router", async (original) => ({ ...await original<typeof import("../../lib/router")>(), navigate: fake.navigate }));

it("uses the previous chat's machine and opens its conversation route", async () => {
  fake.assistant = {
    machine_id: "new-machine", manager: "assistant", main: "current", conversations: [],
    main_rotated_from: { machine_id: "old-machine", session_id: "archived" },
  };
  const host = document.createElement("div");
  const root = createRoot(host);
  const reactTest = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean };
  const previous = reactTest.IS_REACT_ACT_ENVIRONMENT;
  reactTest.IS_REACT_ACT_ENVIRONMENT = true;
  try {
    await act(async () => root.render(<MainRotationNotice sid="current" manager="assistant" />));
    const link = host.querySelector("a")!;
    expect(link.getAttribute("href")).toBe("/persona/archived?machine=old-machine");
    act(() => { link.click(); });
    expect(fake.navigate).toHaveBeenCalledWith({ name: "persona", sid: "archived", mid: "old-machine" });
  } finally {
    act(() => root.unmount());
    reactTest.IS_REACT_ACT_ENVIRONMENT = previous;
  }
});

it("only shows on this manager's new main chat, including its empty state", () => {
  fake.assistant = { machine_id: "machine", manager: "assistant", main: "current", conversations: [] };
  expect(renderToStaticMarkup(<MainRotationNotice sid="current" />)).toBe("");
  fake.assistant.main_rotated_from = { machine_id: "machine", session_id: "archived" };
  expect(renderToStaticMarkup(<MainRotationNotice sid="archived" />)).toBe("");
  expect(renderToStaticMarkup(<MainRotationNotice sid="current" manager="other" />)).toBe("");
  fake.assistant.main = undefined;
  expect(renderToStaticMarkup(<MainRotationNotice />)).toContain("/persona/archived");
});
