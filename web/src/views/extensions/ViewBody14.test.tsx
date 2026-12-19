// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { CardExportMode } from "../../ui/AssistantCard";
import { CardBody } from "../../ui/AssistantCardBody";
import { getDraft, resetCards } from "../../lib/assistant-views";
import { loadPages } from "../../lib/lazy-page";
import { CellStrip, Diagram } from "./ViewBody14";

vi.hoisted(() => {
  if (typeof window !== "undefined" && typeof window.matchMedia !== "function") {
    Object.defineProperty(window, "matchMedia", {
      writable: true,
      value: () => ({
        matches: false,
        media: "",
        onchange: null,
        addListener: () => {},
        removeListener: () => {},
        addEventListener: () => {},
        removeEventListener: () => {},
        dispatchEvent: () => false,
      }),
    });
  }
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const RFC_DECODE_VIEW: Record<string, unknown> = {
  title: "LLM Decode (7B BF16 · A100)",
  fallback: "Plain text fallback for decode card",
  model: {
    batch: 32,
    weights_gb: 14,
    kv_gb_per_seq: 0.016,
    flops_per_tok_g: 14,
    ridge_point: 156,
  },
  sections: [
    {
      key: "controls",
      items: [
        {
          type: "control_bar",
          key: "batch-picker",
          kind: "pills",
          label: "Batch Size",
          bind: "batch",
          options: [
            { label: "B = 1", value: 1 },
            { label: "B = 32", value: 32 },
            { label: "B = 256", value: 256 },
          ],
        },
        {
          type: "control_bar",
          key: "batch-slider",
          kind: "slider",
          label: "Fine Batch",
          bind: "batch",
          min: 1,
          max: 256,
          step: 1,
          unit: "seq",
        },
      ],
    },
    {
      key: "metrics",
      items: [
        {
          type: "stat_grid",
          key: "stats",
          stats: [
            {
              label: "Arithmetic Intensity",
              value: {
                $expr: [
                  "fmt",
                  "{0} FLOP/B",
                  [
                    "fixed",
                    [
                      "div",
                      ["mul", ["get", "batch"], ["get", "flops_per_tok_g"]],
                      ["add", ["get", "weights_gb"], ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]]],
                    ],
                    2,
                  ],
                ],
              },
            },
          ],
        },
        {
          type: "formula",
          key: "f1",
          terms: [
            { kind: "symbol", text: "AI", sub: "dec" },
            { kind: "op", text: "=" },
            {
              kind: "fraction",
              num: [{ kind: "value", text: { $expr: ["fmt", "{0}x14", ["get", "batch"]] }, color: "blue" }],
              den: [{ kind: "value", text: "14+KV" }],
            },
          ],
        },
        {
          type: "cell_strip",
          key: "strip",
          cells: [
            { id: "w", label: "Weights", value: "14 GB", color: "blue", active: true, width_ratio: 0.8 },
            {
              id: "kv",
              label: "KV",
              value: { $expr: ["fmt", "{0} GB", ["fixed", ["mul", ["get", "batch"], ["get", "kv_gb_per_seq"]], 2]] },
              color: "amber",
              active: true,
              width_ratio: 0.2,
            },
          ],
        },
        {
          type: "matrix_grid",
          key: "mat",
          columns: 2,
          row_labels: ["R0"],
          col_labels: ["C0", "C1"],
          cells: [
            { id: "c0", label: "M0", value: { $expr: ["fmt", "{0}", ["get", "batch"]] }, active: true },
            { id: "c1", label: "M1", value: "0", active: false },
          ],
        },
        {
          type: "diagram",
          key: "diag",
          alt: "Roofline bar",
          view_box: [0, 0, 320, 60],
          nodes: [
            { kind: "rect", x: 10, y: 10, w: { $expr: ["get", "batch"] }, h: 12, fill_color: "blue" },
            { kind: "line", x: 156, y: 5, x2: 156, y2: 40, stroke_color: "red" },
            { kind: "text", x: 156, y: 52, text: "Ridge", text_anchor: "middle" },
          ],
        },
      ],
    },
    {
      key: "actions",
      items: [
        {
          type: "button",
          key: "set-btn",
          title: "Jump to 256",
          action: { id: "jump_256", set: { batch: 256 } },
        },
        {
          type: "button",
          key: "reply-btn",
          title: "Send Selection",
          action: {
            id: "send_batch",
            reply: "Use selected batch",
            values: { selected_batch: { $expr: ["fmt", "{0}", ["get", "batch"]] } },
          },
        },
      ],
    },
  ],
};

describe("UI v14 native components, reactivity, and export mode", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    await loadPages();
    resetCards("hub-v14");
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.restoreAllMocks();
  });

  it("renders all 5 UI v14 components, updates live on Action.set & control_bar, and submits evaluated Action.reply values", () => {
    const onLocalReply = vi.fn();
    act(() => {
      root.render(
        <CardBody
          raw={RFC_DECODE_VIEW}
          conversation="conv-v14"
          cardKey="card-v14"
          version={1}
          source="live"
          onLocalReply={onLocalReply}
        />,
      );
    });

    expect(host.querySelector('[data-v14-component="control_bar"]')).not.toBeNull();
    expect(host.querySelector('[data-v14-component="formula"]')).not.toBeNull();
    expect(host.querySelector('[data-v14-component="cell_strip"]')).not.toBeNull();
    expect(host.querySelector('[data-v14-component="matrix_grid"]')).not.toBeNull();
    expect(host.querySelector('[data-v14-component="diagram"] svg')).not.toBeNull();
    expect(host.textContent).toContain("30.87 FLOP/B");

    // Click Action.set button ("Jump to 256") -> zero-roundtrip local View.model update
    const jumpBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("Jump to 256"))!;
    act(() => jumpBtn.click());
    expect(host.querySelector('[title="198.05 FLOP/B"]')).not.toBeNull();
    expect(host.textContent).toContain("256x14");
    expect(host.textContent).toContain("4.10 GB");
    expect(getDraft("conv-v14", "card-v14")?.model).toEqual({ batch: 256 });

    // Click Action.reply button -> submits evaluated BindableString values
    const replyBtn = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("Send Selection"))!;
    act(() => replyBtn.click());
    expect(onLocalReply).toHaveBeenCalledWith({
      actionId: "send_batch",
      reply: "Use selected batch",
      values: { selected_batch: "256" },
    });

    // Export as Image renders the LIVE updated View.model (198.05 FLOP/B) without degrading to fallback!
    act(() => {
      root.render(
        <CardExportMode.Provider value>
          <CardBody
            raw={RFC_DECODE_VIEW}
            conversation="conv-v14"
            cardKey="card-v14"
            version={1}
            source="live"
          />
        </CardExportMode.Provider>,
      );
    });
    expect(host.textContent).toContain("198.05 FLOP/B");
    expect(host.querySelector('[data-assistant-card="fallback"]')).toBeNull();
    expect(host.querySelector('[data-v14-component="diagram"] svg')).not.toBeNull();
  });

  it("switches visible sections and items locally using the same control bar", async () => {
    const onLocalReply = vi.fn();
    const equals = (value: string) => ({ $expr: ["eq", ["get", "selection"], value] });
    const raw = {
      fallback: "Both routes reach the same destination.",
      model: { selection: "overview" },
      sections: [
        { items: [
          { type: "control_bar", kind: "pills", bind: "selection", options: [
            { label: "Overview", value: "overview" }, { label: "Details", value: "details" },
          ] },
          { type: "text", text: "Overview item", visible: equals("overview") },
          { type: "text", text: "Details item", visible: equals("details") },
          { type: "text", text: "Always shown" },
          { type: "text", text: "Literal hidden item", visible: false },
        ] },
        { title: "Overview section", visible: equals("overview"), items: [{ type: "text", text: "Overview summary" }] },
        { title: "Details section", visible: equals("details"), items: [{ type: "text", text: "Details summary" }] },
        { title: "Literal hidden section", visible: false, items: [{ type: "text", text: "Hidden summary" }] },
        { title: "Literal visible section", visible: true, items: [{ type: "text", text: "Visible summary" }] },
      ],
    };
    await act(async () => root.render(<CardBody raw={raw} conversation="conv-visibility" cardKey="view-visibility" version={1} source="live" onLocalReply={onLocalReply} />));
    const choose = (label: string) => act(() => [...host.querySelectorAll("button")].find((button) => button.textContent === label)!.click());

    expect(host.textContent).toContain("Overview summary");
    expect(host.textContent).toContain("Overview item");
    expect(host.textContent).toContain("Always shown");
    expect(host.textContent).toContain("Visible summary");
    expect(host.textContent).not.toMatch(/Details summary|Details item|Details section|Literal hidden|Hidden summary/);

    choose("Details");
    expect(host.textContent).toContain("Details summary");
    expect(host.textContent).toContain("Details item");
    expect(host.textContent).not.toMatch(/Overview summary|Overview item|Overview section/);
    expect(getDraft("conv-visibility", "view-visibility")?.model).toEqual({ selection: "details" });

    choose("Overview");
    expect(host.textContent).toContain("Overview summary");
    expect(host.textContent).not.toContain("Details item");
    expect(onLocalReply).not.toHaveBeenCalled();
  });

  it("scopes visibility and local overrides to the active page model", async () => {
    const visible = { $expr: ["get", "show"] };
    const pills = { type: "control_bar", kind: "pills", bind: "show", options: [
      { label: "Hide note", value: false }, { label: "Show note", value: true },
    ] };
    const raw = {
      fallback: "A root and detail view.",
      model: { show: true },
      sections: [{ items: [pills,
        { type: "text", text: "Root note", visible },
        { type: "button", title: "Open detail", action: { id: "detail", push: { page: "detail" } } },
      ] }],
      pages: { detail: { model: { show: false }, sections: [
        { items: [pills, { type: "button", title: "Return to root", action: { id: "root", pop: true } }] },
        { visible, items: [{ type: "text", text: "Detail note" }] },
      ] } },
    };
    const render = (version: number) => act(async () => root.render(<CardBody raw={raw} conversation="conv-pages" cardKey="view-pages" version={version} source="live" />));
    const click = (label: string) => act(() => [...host.querySelectorAll("button")].find((button) => button.textContent === label)!.click());
    await render(1);
    expect(host.textContent).toContain("Root note");
    click("Open detail");
    expect(host.textContent).not.toContain("Detail note");
    click("Show note");
    expect(host.textContent).toContain("Detail note");
    click("Return to root");
    click("Hide note");
    expect(host.textContent).not.toContain("Root note");
    click("Open detail");
    expect(host.textContent).toContain("Detail note");
    await render(2);
    expect(host.textContent).not.toContain("Detail note");
    click("Return to root");
    expect(host.textContent).toContain("Root note");
  });

  it("keeps only Action.set targets and resets model overrides when view_update advances the version", () => {
    const onLocalReply = vi.fn();
    const card = (version: number, count: number, label: string): Record<string, unknown> => ({
      fallback: "Model fallback",
      model: { count, label, untouched: `server-v${version}` },
      sections: [{ items: [
        { type: "text", text: { $expr: ["fmt", "{0}:{1}", ["get", "count"], ["get", "label"]] } },
        { type: "button", title: "Increment", action: { id: "increment", set: { count: { $expr: ["add", ["get", "count"], 1] } } } },
        { type: "button", title: "Send model", action: {
          id: "send_model",
          reply: "Send model",
          values: {
            count: { $expr: ["fmt", "{0}", ["get", "count"]] },
            label: { $expr: ["get", "label"] },
            untouched: { $expr: ["get", "untouched"] },
          },
        } },
      ] }],
    });
    act(() => root.render(<CardBody raw={card(1, 1, "old")} conversation="conv-versioned" cardKey="card-versioned" version={1} source="live" onLocalReply={onLocalReply} />));
    act(() => [...host.querySelectorAll("button")].find((button) => button.textContent?.includes("Increment"))!.click());
    expect(host.textContent).toContain("2:old");
    expect(getDraft("conv-versioned", "card-versioned")).toMatchObject({ model: { count: 2 }, modelVersion: 1 });
    expect(getDraft("conv-versioned", "card-versioned")?.model).not.toHaveProperty("label");

    act(() => root.render(<CardBody raw={card(2, 10, "new")} conversation="conv-versioned" cardKey="card-versioned" version={2} source="live" onLocalReply={onLocalReply} />));
    expect(host.textContent).toContain("10:new");
    expect(host.textContent).not.toContain("2:old");
    act(() => [...host.querySelectorAll("button")].find((button) => button.textContent?.includes("Send model"))!.click());
    expect(onLocalReply).toHaveBeenCalledWith({
      actionId: "send_model",
      reply: "Send model",
      values: { count: "10", label: "new", untouched: "server-v2" },
    });

    act(() => [...host.querySelectorAll("button")].find((button) => button.textContent?.includes("Increment"))!.click());
    expect(getDraft("conv-versioned", "card-versioned")).toMatchObject({ model: { count: 11 }, modelVersion: 2 });
  });

  it("enforces visual_answers_density (text_only and compact)", () => {
    act(() => {
      root.render(
        <CardBody
          raw={RFC_DECODE_VIEW}
          conversation="conv-d"
          cardKey="card-d"
          version={1}
          source="live"
          densityOverride="text_only"
        />,
      );
    });
    expect(host.querySelector('[data-assistant-card="fallback"]')).not.toBeNull();
    expect(host.textContent).toContain("Plain text fallback for decode card");

    act(() => {
      root.render(
        <CardBody
          raw={RFC_DECODE_VIEW}
          conversation="conv-d"
          cardKey="card-d"
          version={1}
          source="live"
          densityOverride="compact"
        />,
      );
    });
    expect(host.querySelector('[data-assistant-card="compact"]')).not.toBeNull();
  });

  it("blocks non-allowlisted SVG tags (script, foreignObject, image, use) in Diagram", () => {
    act(() => {
      root.render(
        <Diagram
          item={{
            type: "diagram",
            alt: "Safe diagram",
            view_box: [0, 0, 100, 100],
            nodes: [
              { kind: "rect", x: 0, y: 0, w: 50, h: 50, fill_color: "blue" },
              { kind: "script", text: "alert(1)" },
              { kind: "foreignObject", x: 0, y: 0, w: 50, h: 50 },
              { kind: "image", x: 0, y: 0, w: 50, h: 50 },
              { kind: "path", d: "M0 0 L10 10" },
              { kind: "path", d: "javascript:alert(1)" },
            ],
          } as never}
        />,
      );
    });
    const svg = host.querySelector("svg")!;
    expect(svg.querySelectorAll("rect")).toHaveLength(1);
    expect(svg.querySelectorAll("path")).toHaveLength(1);
    expect(svg.querySelector("script")).toBeNull();
    expect(svg.querySelector("foreignObject")).toBeNull();
    expect(svg.querySelector("image")).toBeNull();
  });

  it("coerces non-string cell.value (numbers, booleans, null) safely in CellStrip with width_ratio", () => {
    act(() => {
      root.render(
        <CellStrip
          item={{
            type: "cell_strip",
            title: "Mixed Values",
            cells: [
              { id: "num", label: "Count", value: 42, width_ratio: 0.5 },
              { id: "zero", label: "Zero", value: 0, width_ratio: 0.25 },
              { id: "bool", label: "Enabled", value: true, width_ratio: 0.15 },
              { id: "nil", label: "Empty", value: null, width_ratio: 0.1 },
            ],
          } as never}
        />,
      );
    });
    const strip = host.querySelector('[data-v14-component="cell_strip"]');
    expect(strip).not.toBeNull();
    expect(strip?.textContent).toContain("Count");
    expect(strip?.textContent).toContain("50.0%");
    expect(strip?.textContent).toContain("42");
    expect(strip?.textContent).toContain("Zero");
    expect(strip?.textContent).toContain("25.0%");
    expect(strip?.textContent).toContain("0");
    expect(strip?.textContent).toContain("Enabled");
    expect(strip?.textContent).toContain("true");
    expect(host.querySelector('[data-v14-cell="num"]')?.getAttribute("title")).toBe("Count: 42");
    expect(host.querySelector('[data-v14-cell="zero"]')?.getAttribute("title")).toBe("Zero: 0");
    expect(host.querySelector('[data-v14-cell="nil"]')?.getAttribute("title")).toBe("Empty");
  });
});
