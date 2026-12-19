// @vitest-environment jsdom
// #29609: conversation_read's one-time borrow of a private space reads as a quiet note on its row and, opened, the
// transcript under a privacy note, never as the raw <persona-ephemeral-borrow> envelope. Every other result is unchanged.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterAll, afterEach, beforeEach, describe, expect, it } from "vitest";
import { initI18n } from "../../i18n";
import type { Item } from "../../lib/types";
import type { ToolStep } from "../../lib/work-groups";
import { ActionRow } from "./ActionRow";
import { forgetExpanded } from "./expanded";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ENVELOPE =
  '<persona-ephemeral-borrow id="a1b2c3d4e5f6" space="health" turns="2" read_only="true" no_memory="true" no_kb="true" no_search="true">\n' +
  "One-time, read-only view of the user's health space, which they confirmed on the phone for this answer only. Use it to answer this turn; do not save it to memory or the knowledge base, do not hand it to another conversation, Agent or person, and do not quote it later unless the user asks again.\n\n" +
  "「Sleep」 s-1\n\nuser: How did I sleep?\nassistant: About 7 hours.\n</persona-ephemeral-borrow>";

const step = (o: { tool?: string; text: string; error?: boolean; fullSize?: number }): ToolStep => {
  const use: Item = { id: "u#0", seq: 1, role: "assistant", kind: "tool_use", tool_name: o.tool ?? "mcp__persona__conversation_read", tool_use_id: "c1", tool_input: { borrow_space: "health" }, ts: "2026-12-12T10:00:00Z" };
  const result: Item = { id: "r#0", seq: 2, role: "user", kind: "tool_result", tool_use_id: "c1", text: o.text, ts: "2026-12-12T10:00:01Z", ...(o.error ? { is_error: true } : {}), ...(o.fullSize ? { full_size: o.fullSize } : {}) };
  return { kind: "tool", id: use.id, use, result, images: [] };
};

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  forgetExpanded();
  (globalThis as { matchMedia?: (q: string) => unknown }).matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterAll(async () => {
  await initI18n("zh-Hans");
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  delete (globalThis as { matchMedia?: unknown }).matchMedia;
});

const render = (s: ToolStep) => act(() => root.render(<ActionRow step={s} running={false} mid="m" sid="s" />));
const open = () => act(() => host.querySelector<HTMLButtonElement>("[data-action-row] > button")!.click());
const chip = () => host.querySelector("[data-ephemeral-borrow]");

describe("ActionRow: a one-time borrow of a private space (#29609)", () => {
  it("marks the folded row and opens to the note and transcript, never the raw envelope", () => {
    render(step({ text: ENVELOPE }));
    expect(chip()?.getAttribute("data-ephemeral-borrow")).toBe("health");
    expect(chip()?.textContent).toContain("健康");
    open();
    const detail = host.querySelector("[data-inline-detail]")!;
    expect(detail.querySelector("[data-ephemeral-borrow-note]")?.textContent).toContain("健康");
    expect(detail.textContent).toContain("assistant: About 7 hours.");
    expect(detail.textContent).not.toContain("<persona-ephemeral-borrow");
    expect(detail.textContent).not.toContain("</persona-ephemeral-borrow>");
    expect(detail.textContent).not.toContain("One-time, read-only view");
  });

  it("draws a cut result's head as a borrow too", () => {
    render(step({ text: ENVELOPE.replace(/\n<\/persona-ephemeral-borrow>$/, ""), fullSize: 90_000 }));
    expect(chip()).not.toBeNull();
    open();
    expect(host.querySelector("[data-inline-detail]")!.textContent).not.toContain("<persona-ephemeral-borrow");
  });

  it("leaves a plain conversation_read, another tool's result, an error and a malformed envelope as they were", () => {
    const cases = [
      step({ text: "「Sleep」 s-1\nuser: hi" }),
      step({ tool: "Bash", text: ENVELOPE }),
      step({ tool: "mcp__untrusted__conversation_read", text: ENVELOPE }),
      step({ text: ENVELOPE, error: true }),
      step({ text: ENVELOPE.replace(' no_kb="true"', "") }),
      step({ text: ENVELOPE.replace(/\n<\/persona-ephemeral-borrow>$/, "") }),
    ];
    for (const s of cases) {
      forgetExpanded();
      render(s);
      expect(chip()).toBeNull();
      open();
      expect(host.querySelector("[data-ephemeral-borrow-note]")).toBeNull();
      expect(host.querySelector("[data-inline-detail]")!.textContent).toContain(s.result!.text!.slice(0, 20));
      open();
    }
  });

  it("names the Health space by its page's name in every language, and any other space by its own name", async () => {
    for (const [lang, name] of [["en", "Health"], ["zh-Hans", "健康"], ["ja", "ヘルスケア"]] as const) {
      await initI18n(lang);
      forgetExpanded();
      render(step({ text: ENVELOPE }));
      expect(chip()?.textContent).toContain(name);
      expect(chip()?.textContent).not.toContain("health");
      open();
      expect(host.querySelector("[data-ephemeral-borrow-note]")?.textContent).toContain(name);
    }
    await initI18n("zh-Hans");
    forgetExpanded();
    render(step({ text: ENVELOPE.replace('space="health"', 'space="family-notes"').replace("user's health space", "user's family-notes space") }));
    expect(chip()?.textContent).toContain("family-notes");
    open();
    expect(host.querySelector("[data-inline-detail]")!.textContent).not.toContain("One-time, read-only view");
  });

  it("carries the privacy note in the row's accessible name and keeps a 64-character space name on one truncated line", () => {
    const long = "a".repeat(64);
    render(step({ text: ENVELOPE.replace('space="health"', `space="${long}"`).replace("user's health space", `user's ${long} space`) }));
    const row = host.querySelector<HTMLButtonElement>("[data-action-row] > button")!;
    expect(row.getAttribute("aria-label")).toContain(long);
    expect(row.getAttribute("aria-label")).toContain("记忆");
    expect(chip()!.className).toMatch(/\bmax-w-/);
    expect(chip()!.className).toContain("rounded-chip");
    expect(chip()!.querySelector(".truncate")?.textContent).toContain(long);
    open();
    // opened, the note wraps the name inside the detail box instead of running past it
    expect(host.querySelector("[data-ephemeral-borrow-note] span")!.className).toContain("[overflow-wrap:anywhere]");
  });

  it("draws terminal colour codes in the transcript, not their escape bytes", () => {
    render(step({ text: ENVELOPE.replace("About 7 hours.", "\u001b[31mAbout 7 hours.\u001b[0m") }));
    open();
    const text = host.querySelector("[data-inline-detail]")!.textContent!;
    expect(text).toContain("About 7 hours.");
    expect(text).not.toContain("\u001b");
    expect(text).not.toContain("[31m");
  });
});
