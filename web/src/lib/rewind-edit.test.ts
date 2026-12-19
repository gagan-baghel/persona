import { describe, expect, it } from "vitest";
import { prepareEditableMessage } from "./rewind-edit";
import { INTERJECT_TITLE, parseUserText } from "./turns";
import type { Item } from "./types";

const userTextItem = (id: string, text: string): Item => ({ id, seq: 1, role: "user", kind: "text", text });

describe("prepareEditableMessage buildWireText", () => {
  it("replaces user prose instead of matching inside trailing <persona-file> attributes", () => {
    const fileTag = '<persona-file kind="file" path="/Users/me/report.pdf" name="report.pdf" size="1024"/>';
    const raw = `report\n\n${fileTag}`;
    const parsed = parseUserText(raw);
    const target = prepareEditableMessage({
      id: "u1",
      text: parsed.text,
      contexts: parsed.contexts,
      rawInput: [userTextItem("u1", raw)],
    });

    const wire = target.buildWireText("summarize Q4");
    expect(wire).toBe(`summarize Q4\n\n${fileTag}`);
    const reparsed = parseUserText(wire);
    expect(reparsed.text).toBe("summarize Q4");
    expect(reparsed.files).toEqual(parsed.files);
  });

  it("does not corrupt XML tag tokens when prose is a short word like 'file' or 'photo'", () => {
    const attached = "<attached_images>\n/tmp/photo.png\n</attached_images>";
    const fileTag = '<persona-file kind="file" path="/tmp/notes.txt" name="notes.txt"/>';
    const raw = `photo\n\n${fileTag}\n\n${attached}`;
    const parsed = parseUserText(raw);
    const target = prepareEditableMessage({
      id: "u2",
      text: parsed.text,
      contexts: parsed.contexts,
      rawInput: [userTextItem("u2", raw)],
    });

    const wire = target.buildWireText("compare both");
    expect(wire).toBe(`compare both\n\n${fileTag}\n\n${attached}`);
    const reparsed = parseUserText(wire);
    expect(reparsed.text).toBe("compare both");
    expect(reparsed.files).toEqual(parsed.files);
    expect(reparsed.photos).toEqual(["/tmp/photo.png"]);
  });

  it("preserves leading contexts, quotes, and trailing live file contexts without mutating XML", () => {
    const leadCtx = '<persona-context kind="context" title="Notes" url="">app notes</persona-context>';
    const trailCtx = '<persona-context kind="file" title="app.ts" url="src/app.ts">export {}</persona-context>';
    const raw = `${leadCtx}\n\n> app\n\napp\n\n${trailCtx}`;
    const parsed = parseUserText(raw);
    const target = prepareEditableMessage({
      id: "u3",
      text: parsed.text,
      contexts: parsed.contexts,
      rawInput: [userTextItem("u3", raw)],
    });

    const wire = target.buildWireText("refactor app");
    expect(wire).toBe(`${leadCtx}\n\n> app\n\nrefactor app\n\n${trailCtx}`);
    const reparsed = parseUserText(wire);
    expect(reparsed.text).toBe("> app\n\nrefactor app");
    expect(reparsed.contexts).toEqual(parsed.contexts);
  });

  it.each(["compaction-recovery", "context"])("keeps the original quote when editing an input with recovery kind %s", (kind) => {
    const recovery = `<persona-context kind="${kind}" title="Compaction recovery" checkpoint="cp-1">[state | project] Private state</persona-context>`;
    const quote = '<persona-context kind="context" title="Trip notes" url="">Confirmed dates</persona-context>';
    const raw = `${recovery}\n\n${quote}\n\nWhat should I book?`;
    const target = prepareEditableMessage({ id: "u1", ...parseUserText(raw), rawInput: [userTextItem("u1", raw)] });

    expect(target.editableText).toBe("What should I book?");
    expect(target.buildWireText("Please compare trains.")).toBe(`${quote}\n\nPlease compare trains.`);
  });

  it("preserves files, photos, quotes, and skill-instructions when editing inline-mention messages", () => {
    const skill = '<persona-context kind="skill-instructions" title="Review" url="">be strict</persona-context>';
    const fileCtx = '<persona-context kind="file" title="app.ts" url="src/app.ts">code</persona-context>';
    const fileTag = '<persona-file kind="file" path="/tmp/spec.pdf" name="spec.pdf" size="512"/>';
    const attached = "<attached_images>\n/tmp/shot.png\n</attached_images>";
    const trailer = '\n\n<!-- persona-inline-v1 [{"at":0,"len":11,"ref":0}] -->';
    const raw = `${skill}\n\n> prior quote\n\n@src/app.ts check this\n\n${fileTag}\n\n${attached}\n\n${fileCtx}${trailer}`;
    const parsed = parseUserText(raw);
    expect(parsed.inlineTrailer).toBeTruthy();

    const target = prepareEditableMessage({
      id: "u4",
      text: parsed.text,
      inlineTrailer: parsed.inlineTrailer,
      contexts: parsed.contexts,
      rawInput: [userTextItem("u4", raw)],
    });

    const wire = target.buildWireText("@src/app.ts fix bug");
    expect(wire).not.toContain("persona-inline-v1");
    expect(wire).toContain(skill);
    expect(wire).toContain(fileTag);
    expect(wire).toContain(attached);
    expect(wire).toContain("> prior quote\n\n@src/app.ts fix bug");

    const reparsed = parseUserText(wire);
    expect(reparsed.text).toBe("> prior quote\n\n@src/app.ts fix bug");
    expect(reparsed.files).toEqual(parsed.files);
    expect(reparsed.photos).toEqual(["/tmp/shot.png"]);
    expect(reparsed.contexts).toEqual(parsed.contexts);
  });

  it("preserves contexts and attachments on fallback edits while stripping transient hub tags", () => {
    const viewErr = "<persona-view-errors>stale card error</persona-view-errors>";
    const interject = `<persona-context kind="context" title="${INTERJECT_TITLE}" url="">transient</persona-context>`;
    const leadCtx = '<persona-context kind="context" title="Doc" url="">body</persona-context>';
    const fileTag = '<persona-file kind="file" path="/tmp/data.csv" name="data.csv"/>';
    const raw = `${viewErr}\n\n${interject}\n\n${leadCtx}\n\nhello <pasted_content>world</pasted_content>\n\n${fileTag}`;
    const parsed = parseUserText(raw);
    const target = prepareEditableMessage({
      id: "u5",
      text: parsed.text,
      contexts: parsed.contexts,
      rawInput: [userTextItem("u5", raw)],
    });

    const wire = target.buildWireText("updated prose");
    expect(wire).not.toContain("persona-view-errors");
    expect(wire).not.toContain(INTERJECT_TITLE);
    expect(wire).toBe(`${leadCtx}\n\nupdated prose\n\n${fileTag}`);
    const reparsed = parseUserText(wire);
    expect(reparsed.text).toBe("updated prose");
    expect(reparsed.files).toEqual(parsed.files);
    expect(reparsed.contexts).toEqual(parsed.contexts);
  });
});
