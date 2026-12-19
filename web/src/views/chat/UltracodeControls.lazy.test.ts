import { readFileSync } from "node:fs";
import { expect, it } from "vitest";

const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");

it("keeps New Agent and model-panel Ultracode controls out of the cold mark module", () => {
  const cold = read("./Ultracode.tsx");
  expect(cold).toContain("export function UltraMark");
  expect(cold).not.toContain("export function UltracodeLostNote");
  expect(read("./UltracodeLostNote.tsx")).toContain("export function UltracodeLostNote");
  expect(read("../shell/chat/ChatView.tsx")).toContain('lazy(() => import("../../chat/UltracodeLostNote")');
  expect(cold).not.toContain("export function UltracodeStartRow");
  expect(cold).not.toContain("export function UltracodeSwitchRow");
  expect(cold).not.toContain("export function UltracodeQuotaLine");
  for (const file of ["../NewAgent.tsx", "../assistant/PlanEdit.tsx", "./SessionModelPanel.tsx"]) {
    expect(read(file), file).toContain("UltracodeControls");
  }
  expect(read("./UltracodeControls.tsx")).toContain("export function UltracodeStartRow");
  expect(read("./UltracodeControls.tsx")).toContain("export function UltracodeSwitchRow");
});
