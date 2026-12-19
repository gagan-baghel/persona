import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

// Sidebar rows take their height from --sidebar-row, never the text's own line box, and headings are not uppercased
// (docs/apple/sidebar.md, #1647): the same size in every language.
const source = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");
// The sidebar's source is Sidebar.tsx and the files split out of it.
const sidebar = ["./shell/navigation/Sidebar.tsx", "./SidebarParts.tsx", "./shell/navigation/SidebarRows.tsx", "./SidebarTree.tsx", "./shell/navigation/SidebarRail.tsx"].map(source).join("\n");
const css = source("../styles.css");

// A sidebar row: a row with the sidebar's row corner (rounded-row) and horizontal inset, or one that presses (active:scale): where a fold
// chevron leads the row, its inset is the highlight container's around it since #22605, not the row link's own.
const rounded = [...sidebar.matchAll(/"([^"]*\brounded-row(?![\w-])[^"]*)"/g)].map((m) => m[1]);
const rowClasses = rounded.filter((c) => /\brounded-row px-2\b/.test(c) || /\bactive:scale-\[0\.98\]/.test(c));
// The highlight container that wraps a chevron, the row and its ⋯ as one pill (#22605): its height is the row's inside it.
const containers = rounded.filter((c) => /\bgroup\/row\b/.test(c) && /\bflex\b/.test(c) && !rowClasses.includes(c));

describe("sidebar row tokens", () => {
  it("the row height token is the desktop sidebar's 32px", () => {
    expect(css).toMatch(/:root \{ --sidebar-row: 32px;/);
    expect(css).toMatch(/@utility sidebar-row \{[^}]*min-height: var\(--sidebar-row\)/);
  });

  it("every interactive sidebar row uses sidebar-row, with no vertical padding of its own", () => {
    // an Agent row's alignment is its row style's (#18851: centred in the one-line list, top-aligned in the two-line
    // styles), so a row is any flex row here, centred or not
    const rows = rowClasses.filter((c) => /\bflex\b/.test(c));
    expect(rows.length).toBeGreaterThanOrEqual(6); // the Automatic chats rows went with #4331; the main chat is an icon now
    for (const c of rows) {
      expect(c, c).toMatch(/\bsidebar-row\b/);
      expect(c, c).not.toMatch(/\bpy-/);
    }
  });

  it("a row's highlight container adds no height of its own", () => {
    expect(containers.length).toBeGreaterThan(0);
    for (const c of containers) {
      // a touch pointer's min-h-11 is the rows' own tap size; a padding or a height of its own would change the row's
      expect(c, c).not.toMatch(/(^|\s)(py-|h-\d)|\bsidebar-row\b/);
    }
  });

  it("no heading is uppercased: English and Chinese headings look alike", () => {
    expect(sidebar).not.toMatch(/\buppercase\b/);
    expect(sidebar).not.toMatch(/tracking-\[0\.06em\]/);
  });
});
