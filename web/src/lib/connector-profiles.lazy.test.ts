/// <reference types="node" />
// The inbox, a first-screen file, names a connector's reply button ("Reply in Telegram"). It needs only the connector
// table, not the connector pages: importing it from lib/connectors.ts put all of that file and its strings on every
// first screen.
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import early from "../i18n/early-namespaces.json";
import startup from "../i18n/startup-namespaces.json";
import { startupMatcher } from "../i18n/startup-keys";
import * as profiles from "./connector-profiles";
import * as connectors from "./connectors";

const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");
const importsConnectors = /from\s+["']\.\/connectors["']/;

describe("connector profiles", () => {
  it("keep lib/connectors.ts and its strings off the first screen", () => {
    expect(read("./inbox.ts")).not.toMatch(importsConnectors);
    expect(read("./connector-profiles.ts")).not.toMatch(importsConnectors);
    expect(startup).not.toContain("lib-connectors");
  });

  it("have every string the table reads at load loaded before the page that reads them", () => {
    const keys = [...read("./connector-profiles.ts").matchAll(/\bt\("(lib-connectors\.[a-z_]+)"/g)].map((m) => m[1]);
    expect(keys.length).toBeGreaterThan(0);
    // the table's readers are lazy, so its words ride the early catalog, not the cold first screen (#23535); an entry
    // there covers every key that begins with it, so ask the matcher, not the list
    const eager = startupMatcher([...startup, ...early]);
    for (const k of keys) expect(eager(k), k).toBe(true);
  });

  it("are the same functions lib/connectors.ts offers", () => {
    expect(connectors.connectorBrand).toBe(profiles.connectorBrand);
    expect(connectors.connectorOpenTitle).toBe(profiles.connectorOpenTitle);
    expect(profiles.connectorProfile("constructor")).toEqual({});
    expect(profiles.connectorProfile("telegram").logoutEndsRemoteSession).toBe(true);
  });
});
