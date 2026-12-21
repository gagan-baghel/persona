// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import type { UIView } from "../../lib/extension-ui";

const state = vi.hoisted(() => ({ failTitle: "" }));

vi.mock("./view-sections-lazy", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./view-sections-lazy")>();
  return {
    ...actual,
    ViewSections: (props: Parameters<typeof actual.ViewSections>[0]) => {
      if (state.failTitle && props.view.title === state.failTitle) {
        throw new Error("malformed card render");
      }
      return <p data-rendered-view>{props.view.title ?? "ok"}</p>;
    },
  };
});

import { CardBody } from "../../ui/AssistantCardBody";
import { LegacyExtensionUI } from "../settings/ExtensionView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const view = (title: string): UIView => ({
  title,
  sections: [{ items: [{ type: "text", text: title }] }],
});

describe("Local OverlayBoundary in assistant cards and extension views", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    state.failTitle = "";
    await initI18n("en");
    vi.spyOn(console, "error").mockImplementation(() => {});
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.restoreAllMocks();
  });

  it("isolates a throwing CardBody in place and recovers on a newer card version", async () => {
    state.failTitle = "Broken card";
    await act(async () => root.render(
      <>
        <CardBody raw={view("Broken card") as unknown as Record<string, unknown>} conversation="c-1" cardKey="k-1" version={1} source="live" />
        <p>Chat survives</p>
      </>,
    ));
    expect(host.querySelector('[data-assistant-card="fallback"]')?.textContent).toBe(t("ui-assistantcard.unavailable"));
    expect(host.textContent).toContain("Chat survives");

    await act(async () => root.render(
      <>
        <CardBody raw={view("Recovered card") as unknown as Record<string, unknown>} conversation="c-1" cardKey="k-1" version={2} source="live" />
        <p>Chat survives</p>
      </>,
    ));
    expect(host.querySelector('[data-assistant-card="fallback"]')).toBeNull();
    expect(host.querySelector("[data-rendered-view]")?.textContent).toBe("Recovered card");
    expect(host.textContent).toContain("Chat survives");
  });

  it("isolates a throwing LegacyExtensionUI section render and recovers on a fresh draw", async () => {
    let shouldFail = true;
    const FlakySections = ({ view: current }: { view: UIView }) => {
      if (shouldFail) throw new Error("malformed extension section");
      return <p data-extension-recovered>{current.title}</p>;
    };
    const draw = vi.fn(async () => ({
      view: view(shouldFail ? "Broken extension" : "Recovered extension"),
    }));
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify(await draw()), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    })));

    await act(async () => root.render(
      <>
        <LegacyExtensionUI extension="demo" ui="page" history={false} renderSections={FlakySections} />
        <p>Sibling chrome survives</p>
      </>,
    ));
    for (let i = 0; i < 6; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
    expect(host.querySelector("[data-extension-view-error]")?.textContent).toBe(t("ui-assistantcard.unavailable"));
    expect(host.textContent).toContain("Sibling chrome survives");

    shouldFail = false;
    await act(async () => root.render(
      <>
        <LegacyExtensionUI extension="demo" ui="page" history={false} revision="1" renderSections={FlakySections} />
        <p>Sibling chrome survives</p>
      </>,
    ));
    for (let i = 0; i < 6; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
    expect(host.querySelector("[data-extension-view-error]")).toBeNull();
    expect(host.querySelector("[data-extension-recovered]")?.textContent).toBe("Recovered extension");
    expect(host.textContent).toContain("Sibling chrome survives");
  });
});
