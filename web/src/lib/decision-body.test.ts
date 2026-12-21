import { describe, expect, it } from "vitest";
import { parseDecisionBody, restoreDecisionNewlines, stripInternalCardIDs } from "./decision-body";

describe("restoreDecisionNewlines", () => {
  it("turns the literal \\n and \\r\\n left by a double-escaped argument into real breaks", () => {
    expect(restoreDecisionNewlines("Steps:\\n1. Check\\n2. Ship")).toBe("Steps:\n1. Check\n2. Ship");
    expect(restoreDecisionNewlines("line one\\r\\nline two")).toBe("line one\nline two");
    expect(restoreDecisionNewlines("Done.\\nNext step")).toBe("Done.\nNext step");
    expect(restoreDecisionNewlines("结论如下\\n新情况：全绿")).toBe("结论如下\n新情况：全绿");
  });

  it("keeps inline code, fences and Windows paths as written", () => {
    expect(restoreDecisionNewlines("Use `\\n` literally")).toBe("Use `\\n` literally");
    expect(restoreDecisionNewlines("Use ``a\\nb`` here")).toBe("Use ``a\\nb`` here");
    expect(restoreDecisionNewlines("Before\n```\na\\nb\n```\nAfter")).toBe("Before\n```\na\\nb\n```\nAfter");
    expect(restoreDecisionNewlines("Open C:\\new\\test now")).toBe("Open C:\\new\\test now");
    expect(restoreDecisionNewlines("Open foo\\new\\bar now")).toBe("Open foo\\new\\bar now");
    expect(restoreDecisionNewlines("Note:\\n- C:\\new\\test\\n- done")).toBe("Note:\n- C:\\new\\test\n- done");
    expect(restoreDecisionNewlines("Done.\\nC:\\notes")).toBe("Done.\nC:\\notes");
    expect(restoreDecisionNewlines("Done.\\nC:/notes")).toBe("Done.\nC:/notes");
    expect(restoreDecisionNewlines("Open C:\\new\\next now")).toBe("Open C:\\new\\next now");
    expect(restoreDecisionNewlines("Open foo\\bar\\new now")).toBe("Open foo\\bar\\new now");
    expect(restoreDecisionNewlines("a \\\\n b")).toBe("a \\\\n b");
  });

  it("restores double-escaped blank lines and space-free multi-line text", () => {
    expect(restoreDecisionNewlines("Line 1\\n\\nLine 2")).toBe("Line 1\n\nLine 2");
    expect(restoreDecisionNewlines("alpha\\nbeta\\ngamma")).toBe("alpha\nbeta\ngamma");
    expect(restoreDecisionNewlines("甲\\n乙\\n丙")).toBe("甲\n乙\n丙");
    expect(restoreDecisionNewlines("Read:\\nhttps://x/a\\nNext")).toBe("Read:\nhttps://x/a\nNext");
  });

  it("does not take a sentence colon for a drive and does not split a real newline", () => {
    expect(restoreDecisionNewlines("Details:\\n- one")).toBe("Details:\n- one");
    expect(restoreDecisionNewlines("already\nsplit")).toBe("already\nsplit");
  });
});

describe("stripInternalCardIDs", () => {
  it("removes the card ids a model repeats in owner-facing prose", () => {
    expect(stripInternalCardIDs("Approved earlier (选择卡 ix_492c8349db5b).")).toBe("Approved earlier.");
    expect(stripInternalCardIDs("Approved earlier（选择卡 ix_49fb）。")).toBe("Approved earlier。");
    expect(stripInternalCardIDs("See (card ix_abc123) and （ix_def456）.")).toBe("See and.");
  });
});

describe("parseDecisionBody", () => {
  it("lifts What changed and Earlier decision out of the review detail, in English", () => {
    const body = parseDecisionBody([
      "## Independent review",
      "- Canary all green",
      "- Error rate 0.1%",
      "- Rollback tested",
      "",
      "Earlier decision: Ship after the freeze (card ix_492c8349db5b)",
      "",
      "What changed: **canary has been green for two hours** and the freeze ended",
    ].join("\n"));
    expect(body.title).toBe("Independent review");
    expect(body.items).toBe(3);
    expect(body.structured).toBe(true);
    expect(body.priorDecision).toBe("Ship after the freeze");
    expect(body.newContext).toBe("**canary has been green for two hours** and the freeze ended");
    expect(body.evidence).toContain("- Error rate 0.1%");
    expect(body.evidence).not.toContain("Earlier decision");
    expect(body.evidence).not.toContain("What changed");
  });

  it("reads the Chinese and Japanese labels, with either colon width", () => {
    const zh = parseDecisionBody("复核结果\n\n此前决定：先等冻结结束（选择卡 ix_1a2b）\n\n新情况: canary 已连续两小时全绿");
    expect(zh.priorDecision).toBe("先等冻结结束");
    expect(zh.newContext).toBe("canary 已连续两小时全绿");
    expect(zh.evidence).toBe("复核结果");

    const ja = parseDecisionBody("レビュー\n\n以前の判断: 凍結明けまで待つ\n\n変わったこと：canary が2時間安定");
    expect(ja.priorDecision).toBe("凍結明けまで待つ");
    expect(ja.newContext).toBe("canary が2時間安定");
    expect(ja.evidence).toBe("レビュー");
  });

  it("keeps a detail without context labels whole, and treats short plain prose as unstructured", () => {
    const body = parseDecisionBody("The canary is green and nothing else changed.");
    expect(body.newContext).toBe("");
    expect(body.priorDecision).toBe("");
    expect(body.evidence).toBe("The canary is green and nothing else changed.");
    expect(body.structured).toBe(false);
    expect(body.chars).toBeGreaterThan(20);
    expect(body.lines).toBe(1);
  });

  it("restores literal newlines before splitting, and never counts headings or items inside code", () => {
    const body = parseDecisionBody("Review\\n```\n# not a title\n- not an item\n```\n\\n新情况：now");
    expect(body.title).toBe("");
    expect(body.items).toBe(0);
    expect(body.newContext).toBe("now");
    expect(body.evidence).toContain("# not a title");
  });

  it("does not lift a context label out of a fenced code block", () => {
    const body = parseDecisionBody("## Review\n```\nWhat changed: not a label\n```\n- alpha\n- beta\n- gamma\n\n新情况：real");
    expect(body.newContext).toBe("real");
    expect(body.evidence).toContain("What changed: not a label");
  });
});
