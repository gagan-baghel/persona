// @vitest-environment jsdom
// A connector's outward write (a GitHub comment) on its approval card (#24195): the hub's sentence a few lines of it,
// never a box scrolling inside the card. Marked `format: "markdown"` it is drawn as the comment will read, strictly (a
// link shows its host, a picture is not loaded); unmarked, it stays the literal text it is.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import type { Interaction } from "../../lib/types";
import { forgetMarkdown } from "../../ui/markdown-cache";
import { PermissionCard } from "./PermissionCard";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {},
    addListener() {}, removeListener() {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const SUMMARY = [
  "在 GitHub 上评论 example-org/example-repo#12「Rows show a picture」：", // i18n-ignore: the hub's own words
  "",
  "Decision: a row shows the picture of the **latest actor other than you**. See [the notes](https://docs.example/rows).",
  "",
  "![chart](https://tracker.example/chart.png)",
].join("\n");
const comment: Interaction = {
  id: "ix_comment", machine_id: "hub", session_id: "main", kind: "permission", tool_name: "github_comment",
  summary: SUMMARY, outward_write: true, decision_class: "outward",
  tool_input: { repo: "example-org/example-repo", number: 12, body: "Decision: …" },
};

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  forgetMarkdown();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const draw = async (ix: Interaction) => {
  await act(async () => root.render(<PermissionCard ix={ix} />));
  await act(async () => { await vi.dynamicImportSettled(); });
};

describe("an outward write's text on its approval card (#24195)", () => {
  it("is drawn as the comment will read when the hub says it is Markdown, hiding nothing that goes out", async () => {
    await draw({ ...comment, format: "markdown" });
    const text = host.querySelector<HTMLElement>("[data-approval-context]")!;
    expect(text.querySelector("strong")?.textContent).toBe("latest actor other than you");
    expect(text.textContent).not.toContain("**");
    expect(text.querySelector("[data-outward-host]")?.textContent).toBe(" (docs.example)");
    expect(text.querySelector("img")).toBeNull();
    expect(text.querySelector("[data-outward-image]")).not.toBeNull();
  });

  it("stays its literal text without the mark, in no box that scrolls inside the card", async () => {
    await draw(comment);
    const text = host.querySelector<HTMLElement>("[data-approval-context]")!;
    expect(text.textContent).toContain("**latest actor other than you**");
    expect(host.querySelector("pre")).toBeNull();
    for (const el of host.querySelectorAll<HTMLElement>("[data-card] *, [data-approval-context], [data-approval-context] *")) {
      expect(el.className).not.toMatch(/overflow-(y-)?auto|overflow-scroll/);
    }
  });
});

// The outgoing message of one recognized send/reply, drawn on the card's first screen (`message_preview`).
describe("an outward message's preview on its approval card", () => {
  const send: Interaction = {
    id: "ix_send", machine_id: "hub", session_id: "main", kind: "permission", tool_name: "Chat", outward_write: true,
    decision_class: "outward", summary: "Send to Ops room", // i18n-ignore: server-supplied text
    tool_input: { command: "ol POST /conversations/oc_ops/messages '{\"text\":\"…\"}'" },
    gated_command: { risk: "write", references: ["ol"], line_count: 1 },
    message_preview: {
      target_name: "Ops room", target_id: "oc_ops", target_kind: "group", mentions: ["Alex", "Sam"],
      body: "Deploy is done.\n\nPlease verify the dashboards.",
    },
  };
  const preview = () => host.querySelector<HTMLElement>("[data-message-preview]");

  it("shows the target, the @ mentions and the text with its line breaks before Details, folded like every card text (#24195)", async () => {
    await draw(send);
    const block = preview()!;
    expect(block).not.toBeNull();
    expect(block.querySelector("[data-message-preview-target]")?.textContent).toContain("Ops room");
    expect(block.querySelector("[data-message-preview-target]")?.getAttribute("data-message-preview-target")).toBe("group");
    expect([...block.querySelectorAll("[data-message-preview-mentions] span")].map((s) => s.textContent)).toContain("@Alex");
    const body = block.querySelector<HTMLElement>("[data-message-preview-body]")!;
    // its first lines, a blank line left out while folded, and nothing scrolling inside the card
    expect(body.textContent).toBe("Deploy is done.\nPlease verify the dashboards.");
    expect(body.className).toContain("whitespace-pre-wrap");
    expect(body.className).toContain("line-clamp-6");
    expect(body.className).not.toMatch(/overflow-(?:[xy]-)?(?:auto|scroll)|max-h-/);
    expect(block.querySelector("[data-message-preview-truncated]")).toBeNull();
    // the preview sits above the Details fold, and the raw command is still behind Details
    const toggle = host.querySelector<HTMLElement>("[data-testid=approval-details-toggle]")!;
    expect(block.compareDocumentPosition(toggle) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(host.querySelector("[data-gated-command]")).toBeNull();
    // the exact text, blank line and all, is one press away in the preview's own Details
    act(() => block.querySelector<HTMLButtonElement>("[data-card-text] > button[aria-expanded]")!.click());
    expect(document.querySelector("[role=dialog] [data-card-whole-text]")?.textContent).toBe("Deploy is done.\n\nPlease verify the dashboards.");
  });

  it("names the target id when the chat name is unknown, and omits empty parts", async () => {
    await draw({ ...send, message_preview: { target_id: "oc_ops", body: "hi" } });
    const block = preview()!;
    expect(block.querySelector("[data-message-preview-target]")?.textContent).toContain("oc_ops");
    expect(block.querySelector("[data-message-preview-mentions]")).toBeNull();
    expect(block.querySelector("[data-message-preview-body]")?.textContent).toBe("hi");
  });

  it("says so, gently, when the body was cut", async () => {
    await draw({ ...send, message_preview: { ...send.message_preview, truncated: true } });
    expect(preview()!.querySelector("[data-message-preview-truncated]")).not.toBeNull();
  });

  it("draws nothing for an empty preview, and the card is as before without the field", async () => {
    await draw({ ...send, message_preview: {} });
    expect(preview()).toBeNull();
    const { message_preview: _omitted, ...plain } = send;
    await draw(plain);
    expect(preview()).toBeNull();
    expect(host.querySelector("[data-approval-command-preview]")).not.toBeNull();
  });
});
