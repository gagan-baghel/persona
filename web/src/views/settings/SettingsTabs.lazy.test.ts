/// <reference types="node" />
// Settings loads Integrations on demand. Its detail and market routes have their own loading boundaries.
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { relative, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

const root = new URL("../../", import.meta.url);
const retiredPages = ["Extensions", "Channels", "Connectors", "HubConnector", "FeishuBot", "ChannelResource"];
// each module, and the modules allowed to import it statically (admin/ is an entry of its own)
const pages: Record<string, string[]> = {
  SettingsV2Entry: [],
  BrowserExtensionCard: [],
  AdmissionSettingsPage: [],
  IntegrationDetail: [],
  Integrations: [],
  ExtensionMarket: ["admin/pages/Extensions.tsx"],
  ExtensionAuth: ["views/settings/IntegrationDetail.tsx"],
  ExtensionSettingsPage: ["views/settings/IntegrationDetail.tsx"],
  ExtensionAccess: ["views/settings/IntegrationDetail.tsx"],
  ExtensionConfiguration: ["views/settings/IntegrationDetail.tsx"],
  ExtensionPack: ["views/settings/IntegrationDetail.tsx", "views/settings/ExtensionMarket.tsx"],
  ExtensionOperation: ["views/settings/ExtensionMarket.tsx"],
  ChannelControls: [
    "views/settings/IntegrationDetail.tsx",
    "views/settings/integrations/ChannelSection.tsx",
    "views/settings/integrations/FeishuBotSection.tsx",
  ],
  ConnectorControls: [
    "views/settings/integrations/BuiltinDetails.tsx",
    "views/settings/integrations/ConnectorSection.tsx",
    "views/settings/integrations/FeishuBotSection.tsx",
  ],
  ConnectorSignIn: [
    "views/settings/integrations/BuiltinDetails.tsx",
    "views/settings/integrations/ConnectorControls.tsx",
    "views/settings/integrations/ConnectorSection.tsx",
    "views/settings/integrations/FeishuBotSection.tsx",
  ],
  FeishuBotControls: ["views/settings/integrations/FeishuBotSection.tsx"],
  FeishuBotSection: ["views/settings/IntegrationDetail.tsx"],
  LarkGatewaySettings: ["views/settings/integrations/BuiltinDetails.tsx"],
  MailBridge: ["views/settings/integrations/BuiltinDetails.tsx"],
  useIMessageSettings: ["views/settings/IntegrationDetail.tsx", "views/settings/integrations/BuiltinDetails.tsx"],
  SentSettings: ["views/settings/Integrations.tsx"],
  SentChatRules: ["views/settings/SentSettings.tsx"],
};

function sources(dir: URL): string[] {
  return readdirSync(dir).flatMap((name) => {
    const u = new URL(name, dir);
    if (statSync(u).isDirectory()) return sources(new URL(name + "/", dir));
    return /\.tsx?$/.test(name) && !/\.test\.tsx?$/.test(name) ? [fileURLToPath(u)] : []; // the OS's own path (a URL's pathname is "/C:/…" with "%20" on Windows, #32505)
  });
}

describe("Settings loading boundaries", () => {
  it("imports what only those pages draw from those pages alone", () => {
    const base = fileURLToPath(root);
    const checks = Object.entries(pages).map(([name, allowed]) => ({
      name,
      allowed,
      staticImport: new RegExp(`^(?:import|export)\\s+(?!type\\b)[^;]*from\\s+["'](?:\\.{1,2}/)+(?:views/)?(?:settings(?:-v2)?/)?(?:integrations/)?${name}["']`, "m"),
    }));
    const violations: string[] = [];
    for (const file of sources(root)) {
      const rel = relative(base, file).split(sep).join("/"); // with "/" on every OS, as `pages` is written
      const text = readFileSync(file, "utf8");
      for (const { name, allowed, staticImport } of checks) {
        if (!allowed.includes(rel) && staticImport.test(text)) violations.push(`${rel} imports ${name}`);
      }
    }
    expect(violations).toEqual([]);
  });

  it("keeps the retired Settings pages absent", () => {
    for (const name of retiredPages) {
      expect(existsSync(new URL(`./${name}.tsx`, import.meta.url)), name).toBe(false);
    }
  });

  it("loads Integrations from Settings and its detail from the catalog on demand", () => {
    const settings = readFileSync(new URL("../settings-v2/SystemIntegrationsPages.tsx", import.meta.url), "utf8");
    expect(settings).toContain('const Integrations = lazyPage(() => import("../settings/Integrations").then((m) => m.Integrations))');
    const integrations = readFileSync(new URL("./Integrations.tsx", import.meta.url), "utf8");
    expect(integrations).toContain('const IntegrationDetail = lazyPage(() => import("./IntegrationDetail").then((m) => m.IntegrationDetail))');
  });

  it("loads extension UI when a launcher's extension sections mount", () => {
    const providers = readFileSync(new URL("./ModelProviders.tsx", import.meta.url), "utf8");
    expect(providers).not.toMatch(/^import\s+[^;]*from\s+["']\.\/ExtensionView["']/m);
    expect(providers).toContain('lazyPage(() => import("./ExtensionView").then((m) => m.LauncherExtensionSections))');
  });

  it("loads the browser extension card on demand in Devices", () => {
    const devices = readFileSync(new URL("./Devices.tsx", import.meta.url), "utf8");
    expect(devices).toContain('lazyPage(() => import("./BrowserExtensionCard").then((m) => m.BrowserExtensionCard), { listed: false })');
  });

  it("loads the catalog, market item, and market management only through lazy routes", () => {
    const integrations = readFileSync(new URL("./Integrations.tsx", import.meta.url), "utf8");
    for (const name of ["MarketCatalog", "MarketItem", "Markets"]) {
      expect(integrations).toContain(`const ${name} = lazyPage(() => import("./ExtensionMarket").then((m) => m.${name}));`);
    }
  });

  it("keeps the Sources renderer and graph on demand in every host", () => {
    const loader = readFileSync(new URL("../subscriptions/lazy-sources.ts", import.meta.url), "utf8");
    expect(loader).toMatch(/lazyPage\(\(\) => import\("\.\/SourcesUI"\)/);
    for (const path of ["../settings-v2/SystemIntegrationsPages.tsx", "./Integrations.tsx", "./IntegrationDetail.tsx", "./integrations/IntegrationsFlow.tsx", "../subscriptions/SubscriptionsPage.tsx"]) {
      const source = readFileSync(new URL(path, import.meta.url), "utf8");
      expect(source, path).not.toMatch(/^import\s+(?!type\b)[^;]*from\s+["'][^"']*\/Sources(?:UI|Graph)["']/m);
    }
  });

  it("keeps Labs and its forms off the sidebar's import path", () => {
    const settings = readFileSync(new URL("../settings-v2/SystemIntegrationsPages.tsx", import.meta.url), "utf8");
    expect(settings).toContain('const LabsSettings = lazyPage(() => import("../settings/Labs")');
    for (const path of ["views/SidebarParts.tsx", "lib/labs-catalog.ts", "lib/labs-seen.ts"]) {
      const source = readFileSync(new URL(path, root), "utf8");
      expect(source, path).not.toMatch(/^import\s+(?!type\b)[^;]*from\s+["'][^"']*\/(?:Labs|ConfigurationForm|labs-seen-write|labs-(?:terminal|todos-v2|integrations-v2|timeline-highlights|collaboration-roles|agents-highlights))["']/m);
    }
  });
});
