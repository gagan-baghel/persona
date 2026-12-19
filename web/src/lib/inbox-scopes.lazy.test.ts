/// <reference types="node" />
// Inbox scopes (#21259) are the Inbox page's alone: lib/inbox.ts, the store, the sidebar, the router and App are on every
// first screen, so none of them imports lib/inbox-scopes.ts (or its words), and the module's own imports stay what the
// page already has.
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import startup from "../i18n/startup-namespaces.json";

const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");
const imports = (from: string) => new RegExp(`^import\\s[^;]*from\\s+["'][./]*(?:lib/)?${from}["']`, "m");

describe("inbox-scopes", () => {
  it("stays off the first screen", () => {
    for (const file of ["./inbox.ts", "./store.ts", "./router.ts", "../views/shell/navigation/Sidebar.tsx", "../App.tsx", "../main.tsx"]) {
      expect(read(file), file).not.toMatch(imports("inbox-scopes"));
    }
    expect(startup.filter((key) => key === "inbox-scopes" || key.startsWith("inbox-scopes."))).toEqual([]);
  });

  it("is imported by the Inbox page only", () => {
    expect(read("../views/inbox/Inbox.tsx")).toMatch(imports("inbox-scopes"));
    expect(read("../views/inbox/InboxList.tsx")).toMatch(imports("inbox-scopes"));
    expect(read("../views/inbox/InboxScopes.tsx")).toMatch(imports("inbox-scopes"));
    // and has no words of its own: the page's components say them
    expect(read("./inbox-scopes.ts")).not.toMatch(/from\s+["']\.\.\/i18n["']/);
  });
});
