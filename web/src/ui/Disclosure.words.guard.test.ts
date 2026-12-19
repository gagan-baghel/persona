// @vitest-environment node
// One fold, its own words (docs/design/DESIGN_SYSTEM.md 3.10.1): a fold says Show full text, Show all N, Details or
// Original through DisclosureButton, or names its section through DisclosureHeader, never "Expand", "Collapse", "Show
// more", "View details" or "Error details" of its own. A catalog word like those is the mark of a hand-written fold
// (a bare word under a long message, #23466), so no new one may appear. The ones below were there when this guard came;
// each goes when its place moves to the shared fold, and the list only shrinks.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

const EN = join(__dirname, "..", "i18n", "locales", "en");
const FOLD_WORD = /^(expand|collapse|show more|view details|show details|hide details|more details|error details)$/i;
/** The shared fold's own words ("Hide details" is its close word). */
const OWNER = "ui-disclosure";

const LEFT = new Set([
  "admin-pages-extensions.collapse",
  "agents-archives.show_more",
  "assistant-tasks.multi_handoff_expand",
  "chat-forward.collapse",
  "chat-interactions.collapse",
  "chat-interactions.decision_collapse",
  "extensions-codeviews.collapse",
  "extensions-codeviews.expand",
  "extensions-extensionslots.cards_collapse",
  "extensions-extensionslots.cards_expand",
  "inbox-inboxevent.chain_collapse",
  "inbox-inboxevent.entry_collapse",
  "inbox-inboxevent.entry_expand",
  "inbox-larktopiccard.collapse",
  "inbox-larktopiccard.expand",
  "lib-node-actions.collapse",
  "lib-node-actions.expand",
  "link-linkpanel.expand",
  "spaces.md_show_more",
  "task-wait.hide_details",
  "tasks-core.view_details",
]);

function foldWords(): string[] {
  const found: string[] = [];
  const walk = (ns: string, prefix: string, node: unknown) => {
    if (typeof node === "string") {
      if (FOLD_WORD.test(node.trim())) found.push(`${ns}.${prefix}`);
      return;
    }
    if (node && typeof node === "object") for (const [k, v] of Object.entries(node)) walk(ns, prefix ? `${prefix}.${k}` : k, v);
  };
  for (const f of readdirSync(EN).filter((f) => f.endsWith(".json"))) {
    const ns = f.slice(0, -".json".length);
    if (ns !== OWNER) walk(ns, "", JSON.parse(readFileSync(join(EN, f), "utf8")));
  }
  return found.sort();
}

describe("a fold's own words", () => {
  const found = foldWords();

  it("are not written again outside the shared fold", () => {
    expect(found.filter((k) => !LEFT.has(k)), "fold with ui/Disclosure.tsx (DisclosureButton) or ui/DisclosureSection.tsx instead").toEqual([]);
  });

  it("only shrink: a place moved to the shared fold leaves this list", () => {
    expect([...LEFT].filter((k) => !found.includes(k)), "remove these keys from LEFT").toEqual([]);
  });
});
