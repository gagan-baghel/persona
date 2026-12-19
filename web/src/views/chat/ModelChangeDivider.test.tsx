import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { chatLines } from "../../lib/turns";
import type { Item } from "../../lib/types";
import { ModelChangeDivider } from "./ModelChangeDivider";
import { SegmentView } from "./SegmentView";

const user = (seq: number, text: string): Item => ({ id: `u${seq}#0`, seq, role: "user", kind: "text", text });
const said = (seq: number, model: string, text: string): Item => ({ id: `a${seq}#0`, seq, role: "assistant", kind: "text", text, model });

describe("ModelChangeDivider", () => {
  it("is a separator naming both models, the ids only on hover", () => {
    const html = renderToStaticMarkup(<ModelChangeDivider from="claude-opus-5-5" to="claude-sonnet-4-5-20250929" />);
    expect(html).toContain('role="separator"');
    expect(html).toContain('aria-label="模型已从 Opus 5.5 切换到 Sonnet 4.5"'); // tests run in zh-Hans
    expect(html).toContain("Opus 5.5 → Sonnet 4.5");
    expect(html).toContain('title="claude-opus-5-5 → claude-sonnet-4-5-20250929"');
    expect(html).not.toContain("<button");
  });

  it("says a refusal's reason after the models: Refused, or the node's recovery cause (#23233)", () => {
    const html = renderToStaticMarkup(<ModelChangeDivider from="claude-opus-5-5" to="claude-opus-5" refusal={{ category: "frontier_llm" }} />);
    expect(html).toContain('aria-label="模型已从 Opus 5.5 切换到 Opus 5 · 被拒绝"');
    expect(html).toContain("data-model-refusal");
    expect(html).toContain("被拒绝");
    expect(html).not.toContain("上游");
    expect(renderToStaticMarkup(<ModelChangeDivider from="claude-opus-5-5" to="claude-opus-5" refusal={{ category: "quota_exhausted" }} />)).toContain("额度已用尽");
    expect(renderToStaticMarkup(<ModelChangeDivider from="claude-opus-5-5" to="claude-opus-5" />)).not.toContain("data-model-refusal");
  });

  it("an ordinary change of model draws no divider: each reply names its own model under its words (#26534)", () => {
    const lines = chatLines([user(1, "first question"), said(2, "claude-opus-5-5", "first answer"), user(3, "second question"), said(4, "claude-sonnet-4-5", "second answer")]);
    const html = lines.map((l) => (l.kind === "segment" ? renderToStaticMarkup(<SegmentView seg={l.seg} live={false} mid="m" sid="s" expandFold={async () => {}} />) : "")).join("");
    expect(html).not.toContain("data-model-change");
    expect(html.match(/data-reply-model=/g)).toHaveLength(2);
    expect(html.indexOf("Sonnet 4.5")).toBeGreaterThan(html.indexOf("second answer"));
    expect(html.indexOf("Opus 5.5")).toBeGreaterThan(html.indexOf("first answer"));
    expect(html.indexOf("Opus 5.5")).toBeLessThan(html.indexOf("second question"));
  });
});
