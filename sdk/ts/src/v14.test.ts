import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import type {
  Action,
  BindableColor,
  BindableNumber,
  BindableString,
  BindableTone,
  CellStripComponent,
  ControlBarComponent,
  DataModel,
  DiagramComponent,
  ExprOp,
  FormulaComponent,
  MatrixGridComponent,
  SurfaceStreamEnvelope,
  SurfaceStreamFrame,
  View,
} from "./wire.ts";
import { EXPR_OPS, surfaceID } from "./wire.ts";

function v14TypeChecks(): void {
  const op: ExprOp = "clamp";
  const model: DataModel = { batch: 32, weights_gb: 14 };
  const s: BindableString = { $expr: ["fmt", "{0}", ["get", "batch"]] };
  const n: BindableNumber = { $expr: ["mul", 2, ["get", "batch"]] };
  const tone: BindableTone = { $expr: ["if", ["gte", ["get", "batch"], 128], "positive", "caution"] };
  const color: BindableColor = "blue";
  const setAction: Action = { id: "set_batch", set: { batch: 256 } };
  const strip: CellStripComponent = {
    type: "cell_strip",
    cells: [{ label: s, width_ratio: n, tone, color }],
  };
  const matrix: MatrixGridComponent = {
    type: "matrix_grid",
    columns: 2,
    cells: [{ label: "A" }, { label: "B" }],
  };
  const diagram: DiagramComponent = {
    type: "diagram",
    alt: "roofline",
    view_box: [0, 0, 320, 68],
    nodes: [{ kind: "rect", x: 0, y: 0, w: n, h: 12, fill_tone: tone }],
  };
  const formula: FormulaComponent = {
    type: "formula",
    terms: [{ kind: "symbol", text: "AI" }, { kind: "op", text: "=" }, { kind: "value", text: s }],
  };
  const bar: ControlBarComponent = {
    type: "control_bar",
    kind: "pills",
    bind: "batch",
    options: [{ label: "1", value: 1 }, { label: "32", value: 32 }],
  };
  const view: View = {
    fallback: "fallback",
    display_mode: "side_panel",
    model,
    sections: [{ key: "s", items: [strip, matrix, diagram, formula, bar] }],
  };
  const begin: SurfaceStreamFrame = {
    op: "surface_begin",
    protocol: 2,
    surface_id: surfaceID("surf_1"),
    seq: 1,
    ui_version: 14,
    fallback: "fallback",
    model,
  };
  const env: SurfaceStreamEnvelope = {
    type: "assistant_surface_stream",
    conversation: "conv_1",
    surface_id: begin.surface_id,
    readonly: true,
    frame: begin,
  };
  // @ts-expect-error Stream protocol 2 frames require protocol 2.
  const wrongProtocol: SurfaceStreamFrame = { op: "surface_abort", protocol: 1, surface_id: begin.surface_id, seq: 2 };
  void [op, setAction, view, env, wrongProtocol];
}
void v14TypeChecks;

test("UI v14 ExprOps exposes exact 28 pure operators and decodes RFC 4.4 card", () => {
  expect(EXPR_OPS.length).toBe(28);
  const raw = readFileSync(new URL("../../../schema/extension/examples/assistant/v14-llm-decode.json", import.meta.url), "utf8");
  const card: View = JSON.parse(raw);
  expect(card.model?.batch).toBe(32);
  expect(card.sections.length).toBe(4);
});
