// Messages between the page and the lazy Markdown worker (ui/markdown-worker.ts <-> ui/markdown.worker.ts). Plain
// structured-clone data only: compiled trees are the compact render IR (ui/markdown-ir.ts), highlights are token IR
// (lib/markdown-highlight.ts), and nothing here holds a function.
import type { HighlightIr, HighlightPriority, HighlightToken } from "../lib/markdown-highlight";
import type { MarkdownCompileRequest, MarkdownCompileResult } from "./markdown-compile";

export type MarkdownWorkerRequest =
  | { kind: "compile"; id: number; request: MarkdownCompileRequest }
  | { kind: "warmup"; id: number }
  | { kind: "highlight"; id: number; className: string; text: string; priority: HighlightPriority }
  | { kind: "priority"; id: number; priority: HighlightPriority }
  | { kind: "cancel"; id: number };

export type MarkdownWorkerReply =
  | { kind: "compile-result"; id: number; result: MarkdownCompileResult }
  | { kind: "compile-error"; id: number; message: string }
  | { kind: "warmup-done"; id: number; error?: string }
  | { kind: "highlight-result"; id: number; result: HighlightIr | null }
  | { kind: "highlight-chunk"; id: number; index: number; total: number; className: string; tokens: HighlightToken[] }
  | { kind: "highlight-error"; id: number; message: string };
