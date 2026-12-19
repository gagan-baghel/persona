// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { readConversation } from "../../lib/extension-conversation";
import { closePanel, getPanel, useSidePanelHost } from "../../lib/panel";
import { getState } from "../../lib/store";
import { useExtensionConversation } from "./use-extension-conversation";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const intent = readConversation({ conversation: { scope: "list", object_ref: "obj_aaaa" } })!;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  const features = getState().features;
  getState().features = ["extension_ui_conversation_v1"];
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  return () => { getState().features = features; };
});

afterEach(() => {
  act(() => closePanel());
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

describe("useExtensionConversation", () => {
  it("does not advertise panel support when manager is missing, even while hosted", () => {
    let opener: ReturnType<typeof useExtensionConversation>;
    function Probe({ hosted, manager }: { hosted: boolean; manager?: string }) {
      opener = useExtensionConversation(manager, "example", "main", "page", true, true);
      return hosted ? <Host /> : null;
    }
    function Host() {
      useSidePanelHost();
      return null;
    }

    act(() => root.render(<Probe hosted manager={undefined} />));
    expect(opener).toBeUndefined();

    act(() => root.render(<Probe hosted manager="" />));
    expect(opener).toBeUndefined();

    act(() => root.render(<Probe hosted={false} manager="mgr-1" />));
    expect(opener).toBeUndefined();

    act(() => root.render(<Probe hosted manager="mgr-1" />));
    expect(typeof opener).toBe("function");

    act(() => opener!(intent));
    expect(getPanel()).toMatchObject({
      kind: "extension-conversation",
      conversation: { origin: { manager: "mgr-1", extension: "example", ui: "main" }, intent },
    });
  });

  it("advertises an HTTP panel only with a manager, a binding host and the hub feature", async () => {
    const requests: unknown[] = [];
    vi.stubGlobal("fetch", async (_url: string, init: RequestInit) => {
      const body = JSON.parse(String(init.body));
      requests.push(body.context);
      return Response.json({ view: { sections: [] } });
    });
    const { renderUI } = await import("../../lib/extension-ui");
    let advertised = false;
    function Probe({ manager, ready }: { manager?: string; ready?: boolean }) {
      useSidePanelHost();
      advertised = Boolean(useExtensionConversation(manager, "example", "lists", "page", true, ready));
      return null;
    }
    try {
      const draw = async (manager?: string, ready?: boolean) => {
        act(() => root.render(<Probe manager={manager} ready={ready} />));
        await renderUI("example", "lists", { conversationPanel: advertised });
        return requests.at(-1);
      };
      expect(await draw(undefined, true)).not.toHaveProperty("conversation_presentations");
      expect(await draw("mgr-1")).not.toHaveProperty("conversation_presentations");
      expect(await draw("mgr-1", true)).toMatchObject({ conversation_presentations: ["panel"] });
      getState().features = ["extension_ui_stream_v1"];
      expect(await draw("mgr-1", true)).not.toHaveProperty("conversation_presentations");
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
