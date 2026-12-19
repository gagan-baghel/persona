// @vitest-environment jsdom
// A conversation's project dialog (#31854): the suggested project is offered first and marked, one tap binds it with a
// PUT, and a bound conversation can be taken out of its project.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const hub = vi.hoisted(() => ({
  view: { conversation_id: "conv1", project: "", suggestions: [{ project: "release", name: "Release train" }] } as Record<string, unknown>,
  puts: [] as unknown[],
}));
vi.mock("../../lib/api", async (original) => {
  const real = await original<typeof import("../../lib/api")>();
  return {
    ...real,
    api: vi.fn(async (path: string, init?: { method?: string; json?: { project: string } }) => {
      if (path !== "/assistant/conversations/conv1/project") throw new real.ApiError(404, "not found", {});
      if (init?.method === "PUT") {
        hub.puts.push(init.json);
        hub.view = { conversation_id: "conv1", project: init.json!.project, name: init.json!.project ? "Release train" : undefined };
      }
      return hub.view;
    }),
  };
});

import { ConversationProjectDialog } from "./ConversationProjectDialog";
import { t } from "../../i18n";

const projects = [
  { slug: "garden", name: "Garden", long: false },
  { slug: "release", name: "Release train", long: false },
];

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  hub.puts = [];
});

const flush = () => act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const choices = () => Array.from(document.querySelectorAll<HTMLButtonElement>("[data-conversation-project-choices] button"));

describe("ConversationProjectDialog", () => {
  it("offers the suggestion first and binds it with one tap", async () => {
    const closed = vi.fn();
    act(() => root.render(<ConversationProjectDialog open conversationId="conv1" onClose={closed} projects={projects} />));
    await flush();
    const buttons = choices();
    expect(buttons.map((b) => b.textContent)).toEqual([expect.stringContaining("Release train"), "Garden"]);
    expect(buttons[0].textContent).toContain(t("assistant-conversation-project.suggested"));
    await act(async () => { buttons[0].click(); });
    await flush();
    expect(hub.puts).toEqual([{ project: "release" }]);
    expect(closed).toHaveBeenCalled();
  });

  it("takes a bound conversation out of its project", async () => {
    hub.view = { conversation_id: "conv1", project: "release", name: "Release train" };
    act(() => root.render(<ConversationProjectDialog open conversationId="conv1" onClose={() => {}} projects={projects} />));
    await flush();
    expect(choices()[0].getAttribute("aria-pressed")).toBe("true");
    const remove = Array.from(document.querySelectorAll("button")).find((b) => b.textContent === t("assistant-conversation-project.remove"));
    expect(remove).toBeTruthy();
    await act(async () => { remove!.click(); });
    await flush();
    expect(hub.puts).toEqual([{ project: "" }]);
  });
});
