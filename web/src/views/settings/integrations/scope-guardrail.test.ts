import { readdirSync, readFileSync } from "node:fs";
import { dirname, join, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import ts from "typescript";
import { expect, it } from "vitest";

const blockedRequests = new Set(["api", "apiGet", "apiPut", "apiPost", "apiPatch", "apiDelete", "apiBlob"]);
const isTransport = (path: string) => /(?:^|\/)lib\/api(?:\.[cm]?ts)?$/.test(path);
const bareAdmin = (value: string) => value === "/admin" || value.startsWith("/admin/");
const compatibility = fileURLToPath(new URL("./compat", import.meta.url));
const boundary = fileURLToPath(new URL("./useIntegrationData.ts", import.meta.url));
const webRoot = fileURLToPath(new URL("../../../../", import.meta.url));
const retiredPages = new Set(["Extensions", "Channels", "Connectors", "HubConnector", "FeishuBot", "ChannelResource"]
  .map((name) => fileURLToPath(new URL(`../${name}`, import.meta.url))));
const isCompatibility = (path: string) => path === compatibility || path.startsWith(compatibility + sep);

function moduleSpecifier(node: ts.Node): ts.Node | undefined {
  if (ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) return node.moduleSpecifier;
  if (ts.isCallExpression(node) && node.expression.kind === ts.SyntaxKind.ImportKeyword) return node.arguments[0];
  if (ts.isImportTypeNode(node) && ts.isLiteralTypeNode(node.argument)) return node.argument.literal;
}

function violations(path: string, source: string) {
  const file = ts.createSourceFile(path, source, ts.ScriptTarget.Latest, true);
  const findings: string[] = [];
  function report(node: ts.Node, reason: string) {
    findings.push(`${path}:${file.getLineAndCharacterOfPosition(node.getStart(file)).line + 1} ${reason}`);
  }
  function visit(node: ts.Node) {
    const specifier = moduleSpecifier(node);
    const value = specifier && (ts.isStringLiteralLike(specifier) ? specifier.text
      : ts.isTemplateExpression(specifier) ? specifier.head.text : undefined);
    if (value) {
      const imported = value.startsWith("/src/") ? join(webRoot, value) : resolve(dirname(path), value);
      if (retiredPages.has(imported.replace(/\.[jt]sx?$/, ""))) {
        report(node, "use the unified integration detail for retired Settings pages");
      }
      if (path !== boundary && !isCompatibility(path) && isCompatibility(imported)) {
        report(node, "compose integration compatibility at the route or data boundary");
      }
    }
    if (ts.isImportDeclaration(node) && ts.isStringLiteral(node.moduleSpecifier) && isTransport(node.moduleSpecifier.text)) {
      const clause = node.importClause;
      const bindings = clause?.namedBindings;
      if (clause && !clause.isTypeOnly && (clause.name || (bindings && (ts.isNamespaceImport(bindings) ||
        bindings.elements.some((element) => !element.isTypeOnly && blockedRequests.has((element.propertyName ?? element.name).text)))))) {
        report(node, "use an assistant-bound client for requests");
      }
    }
    if (ts.isCallExpression(node) && node.expression.kind === ts.SyntaxKind.ImportKeyword) {
      const specifier = node.arguments[0];
      if (specifier && ts.isStringLiteral(specifier) && isTransport(specifier.text)) report(node, "use an assistant-bound client for requests");
    }
    if ((ts.isStringLiteralLike(node) || ts.isTemplateHead(node)) && bareAdmin(node.text)) {
      report(node, "build admin links through the owning assistant");
    }
    ts.forEachChild(node, visit);
  }
  visit(file);
  return findings;
}

it("requires scoped transport and admin navigation in integration and external source resources", () => {
  const directories = [new URL("./", import.meta.url), new URL("../../../features/external-sources/", import.meta.url)];
  const paths = directories.flatMap((dir) => readdirSync(dir, { withFileTypes: true, recursive: true })
    .filter((entry) => entry.isFile() && /(?<!\.test)\.tsx?$/.test(entry.name))
    .map((entry) => join(entry.parentPath, entry.name)));
  paths.push(...["Integrations", "IntegrationDetail", "ExtensionMarket", "ExtensionView"].map((name) => fileURLToPath(new URL(`../${name}.tsx`, import.meta.url))));
  paths.push(fileURLToPath(new URL("../../subscriptions/SourcesUI.tsx", import.meta.url)));
  expect(paths.flatMap((path) => violations(path, readFileSync(path, "utf8")))).toEqual([]);
});

it("catches aliased or indirect transport imports and admin template links", () => {
  expect(violations("example.tsx", [
    'import { apiGet as load } from "../../../lib/api";',
    'import * as transport from "../../../lib/api";',
    'const loadTransport = () => import("../../../lib/api");',
    'const link = <a href="/admin/extensions" />;',
    'const path = `/admin/${page}`;',
    'import { ApiError } from "../../../lib/api";',
    'import type { ExternalRef } from "./api";',
    'const href = client.adminUrl("extensions");',
  ].join("\n"))).toHaveLength(5);
});

it("catches static, dynamic, type and re-export dependencies on compatibility from views", () => {
  const input = [
    'import type { LegacyRow } from "./compat/legacy-catalog-adapter";',
    'import "./compat/legacy-routes";',
    'export { legacyDetailTarget } from "./compat/legacy-catalog-adapter";',
    'export * from "./compat/legacy-routes";',
    'const data = () => import(`./compat/legacy-catalog-adapter`);',
    'const fromRoot = () => import(`/src/views/settings/integrations/compat/${selected}`);',
    'type Read = import("./compat/legacy-catalog-adapter").LegacyRow;',
    'import { useIntegrationData } from "./useIntegrationData";',
  ].join("\n");
  const component = fileURLToPath(new URL("./Example.tsx", import.meta.url));
  expect(violations(component, input)).toHaveLength(7);
  expect(violations(boundary, input)).toEqual([]);
});

it("rejects dependencies on retired Settings pages by resolved path", () => {
  const input = [
    'import { BindSteps } from "../Channels";',
    'import type { FeishuProps } from "../FeishuBot.tsx";',
    'export * from "../HubConnector";',
    'const load = () => import(`../ChannelResource`);',
    'type Mail = import("/src/views/settings/Connectors").Mail;',
    'import { ChannelBindingBlock } from "./ChannelControls";',
    'import { Extensions } from "../../admin/pages/Extensions";',
  ].join("\n");
  const component = fileURLToPath(new URL("./Example.tsx", import.meta.url));
  expect(violations(component, input)).toHaveLength(5);
});
