// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import fixture from "../../../../../spec/fixtures/integrations-projection/builtin-details.json";
import { initI18n, t } from "../../../i18n";
import { setPairedToken } from "../../../lib/api";
import { MANAGER_HEADER, resetManagerChoice, shownManager } from "../../../lib/manager-choice";
import { resetRoster, setRoster } from "../../../lib/managers";
import { applyCompleteSessions, reset } from "../../../lib/store";
import type { Session } from "../../../lib/types";
import { installedMailbox, preloadMailbox } from "../../../test/installed-mailbox";
import { Integrations } from "../Integrations";
import type { IntegrationsRoute } from "../../../lib/settings-href";
import { decodeIntegrationsRoute, readIntegrationsAddress } from "./compat/legacy-routes";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const home = "assistant";
const work = "work";
const shared = "shared-notes";
const roster = { default: home, managers: [home, work].map((id) => ({ id, name: id, online: true, integrations_projection_v1: true })) };
const projection = "/assistant/integrations";
const catalogFixture = fixture.cases.find(({ expected }) => expected.catalog)?.expected.catalog;
const detailFixtures: Record<string, unknown> = {};
for (const { expected: { detail } } of fixture.cases) {
  if (detail) {
    const { kind, id } = detail.item.ref;
    detailFixtures[`/${kind}/${id}`] = detail;
  }
}
detailFixtures["/connector/lark"] = detailFixtures["/service/lark"];
detailFixtures["/connector/imessage"] = detailFixtures["/extension/imessage"];

let host: HTMLDivElement;
let root: Root;
let ai: boolean;
let readonlyWork: boolean;
let configs: Record<string, string>;
let calls: { path: string; method: string; owner: string | null; body: unknown }[];

function fixtureHub(address: string, init?: RequestInit) {
  const url = new URL(address, location.origin);
  const path = url.pathname.replace(/^\/api\/v1/, "").replace(/\/$/, "");
  const method = init?.method ?? "GET";
  const owner = new Headers(init?.headers).get(MANAGER_HEADER);
  const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
  calls.push({ path, method, owner, body });
  const ok = (value: unknown) => Response.json(value);
  if (path === "/managers") return ok(roster);
  const folder = configs[owner ?? home];
  const item = {
    ref: { manager: owner ?? home, kind: "extension", id: shared },
    name: owner === work ? "Work Notes" : "Home Notes", origin: "installed_extension",
    availability: { state: "available" }, capabilities: ["tools"],
  };
  const extension = () => ({
    id: shared, name: item.name, source: "installed", status: "running", kind: "process", enabled: true, read_only: owner === work && readonlyWork,
    config: { folder: configs[owner ?? home] }, form: { fields: [{ name: "folder", title: "Folder", type: "string", required: true }] },
    ui: [{ id: "workspace", title: "Workspace" }],
  });
  if (path === projection) {
    if (!catalogFixture) throw new Error("Missing built-in integration catalog fixture");
    return ok({ ...catalogFixture, items: owner === work ? [item] : [...catalogFixture.items, item] });
  }
  if (path === `${projection}/extension/${shared}`) return ok({ item, availability: [], sections: [
    { kind: "lifecycle", ref: item.ref, availability: { state: "available" }, edit: "settings" },
    { kind: "extension_configuration", ref: item.ref, availability: { state: "available" }, edit: "settings", configuration_groups: ["general"] },
  ] });
  if (path.startsWith(projection) && detailFixtures[path.slice(projection.length)]) return ok(detailFixtures[path.slice(projection.length)]);
  if (path === "/extensions/imessage/-") return ok({
    id: "imessage", name: "Messages", source: "builtin", kind: "process", enabled: true, status: "running",
    config: { machine: "example-mac" }, form: { fields: [{ name: "machine", type: "string", title: "Computer", required: true }] },
  });
  if (path === `/extensions/${shared}/-/ui/workspace`) {
    if (body.action) return ok({ open_url: `persona://settings/extensions/${shared}?set=${encodeURIComponent(JSON.stringify({ folder: "work-proposal" }))}` });
    return ok({ view: { sections: [{ items: [{ type: "button", title: "Open own settings", action: { id: "settings" } }] }] } });
  }
  if (path === `/extensions/${shared}/-/config`) {
    configs[owner ?? home] = body.config.folder;
    return ok(extension());
  }
  if (path === `/extensions/${shared}/-`) return ok({ ...extension(), config: { folder } });
  if (path === "/imessage/settings") ai = body.ai;
  if (path === "/imessage" || path === "/imessage/settings") return ok({ ai });
  if (path === "/imessage/data") return ok({ chats: 1, people: 0, inbox: 1 });
  if (path === "/connectors") return ok({ connectors: [{ id: "imessage", name: "Messages", status: "ok", capabilities: ["archive", "inbox"], inbox: true }] });
  if (path === "/mail/accounts") return ok({ accounts: [{ id: "example-mail", email: "mail@example.com", status: "error", error: "Sign in again" }] });
  if (path === "/lark/status") return ok({ configured: true, connected: true, name: "Example Gateway" });
  if (path === "/lark/accounts") return ok({ accounts: [] });
  if (path === "/subscriptions/-/ui") return ok({ view: { sections: [{ items: [{ type: "text", text: "Scoped source settings" }] }] } });
  if (path === "/assistant/external-source-policies") return ok({ external_ref: JSON.parse(url.searchParams.get("external_ref")!), policy: { mode: "digest", digest_interval_minutes: 60 } });
  if (path === "/assistant/external-source-bindings/summary") {
    const provider = url.searchParams.get("provider");
    return ok({ bindings: provider === "mail" ? [{
      external_ref: { provider }, source: "explicit", binding_id: "example-binding", target_kind: "todo", target_id: "example-task", target_title: "Review Mail",
    }] : [] });
  }
  return ok({});
}

function Host({ initial }: { initial: IntegrationsRoute }) {
  const [route, setRoute] = useState(initial);
  const prefill = route.view.prefill ? JSON.parse(route.view.prefill) : undefined;
  return <Integrations route={route} prefill={prefill} onOpen={setRoute} onBack={() => {}} />;
}

const render = (route: IntegrationsRoute) => act(async () => root.render(<Host key={JSON.stringify(route)} initial={route} />));
const wait = (check: () => void) => vi.waitFor(async () => { await act(async () => {}); check(); }, { timeout: 2_000 });
const button = (label: string, parent: ParentNode = host) => [...parent.querySelectorAll<HTMLButtonElement>("button")]
  .find((element) => element.textContent?.trim() === label || element.getAttribute("aria-label") === label)!;
const click = (element: HTMLElement) => act(async () => element.click());
const selectIntegration = async (id: string) => {
  const row = () => host.querySelector<HTMLButtonElement>(`button[data-integration-id="${id}"]`);
  await wait(() => expect(row()).toBeTruthy());
  await click(row()!);
  await wait(() => expect(host.querySelector(`[data-integration-detail="${id}"]`), host.textContent ?? "").toBeTruthy());
};

beforeAll(async () => { await import("../IntegrationDetail"); });

beforeEach(async () => {
  await initI18n("en");
  resetManagerChoice();
  setPairedToken("");
  setRoster(roster);
  applyCompleteSessions([{ machine_id: "example-mac", session_id: "example-session" } as Session], [], {
    features: ["extensions", "extension_manager", "channels", "connectors", "modules", "module.mail", "lark"] });
  history.replaceState(null, "", "/settings?tab=integrations");
  ai = true;
  readonlyWork = false;
  configs = { [home]: "home-vault", [work]: "work-vault" };
  calls = [];
  vi.stubGlobal("fetch", vi.fn(async (path: string, init?: RequestInit) => fixtureHub(path, init)));
  host = document.createElement("div");
  root = createRoot(host);
  document.body.append(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetRoster();
  resetManagerChoice();
  vi.unstubAllGlobals();
});

it("opens projected extension:imessage and its connector alias with the same guarded cleanup", async () => {
  await render(decodeIntegrationsRoute("integrations", null));
  await selectIntegration("imessage");
  expect(host.querySelector('[data-integration-detail="imessage"]')?.getAttribute("data-integration-kind")).toBe("extension");
  expect(calls.some(({ path }) => path === `${projection}/extension/imessage`)).toBe(true);
  const deleteButton = () => button(t("settings-hubconnector.delete"));
  const aiLabel = t("settings-hubconnector.imessage_ai");
  await wait(() => expect(deleteButton()?.disabled).toBe(true));
  expect(host.textContent).toContain(t("settings-hubconnector.imessage_delete_blocked"));
  expect(host.textContent).toContain("Computer");
  await click(button(aiLabel));
  await wait(() => expect(deleteButton()?.disabled).toBe(false));
  await click(deleteButton());
  await click(button(t("settings-hubconnector.delete"), document.querySelector('[role="dialog"]')!));
  expect(calls.filter(({ method }) => method === "DELETE")).toEqual([{ path: "/imessage/data", method: "DELETE", owner: home, body: undefined }]);
  expect(calls.find(({ path }) => path === "/imessage/settings")).toMatchObject({ owner: home, body: { ai: false } });

  await render(decodeIntegrationsRoute("connectors", "imessage"));
  await wait(() => expect(button(aiLabel)?.getAttribute("aria-checked")).toBe("false"));
  expect(calls.some(({ path }) => path === `${projection}/connector/imessage`)).toBe(true);
  expect(host.textContent).toContain(t("settings-hubconnector.imessage_delete"));
});

it.skipIf(!installedMailbox)("opens projected Mail with account errors, editable defaults and connected work", async () => {
  await preloadMailbox("Settings");
  await render(decodeIntegrationsRoute("integrations", null));
  await selectIntegration("mail");
  await wait(() => expect(host.textContent).toContain("mail@example.com"));
  const hero = host.querySelector('[data-integration-hero]')!;
  expect(hero.textContent).toContain(t("settings-integrations.status_error"));
  expect(hero.textContent).not.toContain(t("settings-integrations.status_connected"));
  await wait(() => expect(host.querySelector("[data-policy-summary-row]")?.textContent).toContain(t("external-sources.channel_defaults")));
  await wait(() => expect(host.textContent).toContain("Review Mail"));
  await wait(() => expect(calls.some(({ path, owner }) => path === "/assistant/external-source-policies" && owner === home)).toBe(true));
});

it("uses the gateway detail from the projected service row and the old connector:lark address", async () => {
  await render(decodeIntegrationsRoute("integrations", null));
  await selectIntegration("lark");
  await wait(() => expect(host.textContent).toContain("Example Gateway"));
  await render(decodeIntegrationsRoute("integrations", "connector:lark"));
  await wait(() => expect(host.textContent).toContain("Example Gateway"));
  expect(calls.filter(({ path }) => path.startsWith(`${projection}/`)).map(({ path }) => path))
    .toEqual([`${projection}/service/lark`, `${projection}/connector/lark`]);
});

it("keeps the workbench's settings intent and draft save on its owning installation with the same ID on both assistants", async () => {
  const folder = () => host.querySelector<HTMLInputElement>('[data-field="folder"] input');
  await render(decodeIntegrationsRoute("integrations", `ext:${shared}@${home}`));
  await wait(() => expect(folder()?.value, host.textContent ?? "").toBe("home-vault"));
  await render(decodeIntegrationsRoute("integrations", `ext:${shared}@${work}/ui/workspace`));
  await wait(() => expect(button("Open own settings")).toBeTruthy());
  await click(button("Open own settings"));
  const address = readIntegrationsAddress(location.search, location.pathname)!;
  expect(address.route.scope).toEqual({ kind: "owned", manager: work });
  expect(address.route.view).toMatchObject({ kind: "extension", id: shared, prefill: '{"folder":"work-proposal"}' });
  expect(shownManager()).toBe(home);
  await render(address.route);
  await wait(() => expect(folder()?.value).toBe("work-proposal"));
  await click(button(t("common.save")));
  await wait(() => expect(configs).toEqual({ [home]: "home-vault", [work]: "work-proposal" }));
  expect(calls.filter(({ path }) => path.includes("/-/ui/") || path.endsWith("/-/config")).map(({ owner }) => owner)).toEqual([work, work, work]);
});

it("names the owning assistant in the read-only extension's Admin link", async () => {
  readonlyWork = true;
  await render(decodeIntegrationsRoute("integrations", `ext:${shared}@${work}`));
  const admin = () => [...host.querySelectorAll<HTMLAnchorElement>("a")].find((link) => link.textContent?.trim() === t("settings-integrations.open_admin"));
  await wait(() => expect(admin(), host.textContent ?? "").toBeTruthy());
  expect(new URL(admin()!.href).searchParams.get("assistant")).toBe(work);
});

it.each([{ c: "imessage" }, { ext: shared }])("passes %j to the owning Sources UI even with projection support", async (state) => {
  await render({ scope: { kind: "owned", manager: work }, view: { kind: "source", state: JSON.stringify(state) }, filter: "all" });
  await wait(() => expect(host.textContent).toContain("Scoped source settings"));
  expect(calls.find(({ path }) => path === "/subscriptions/-/ui")).toMatchObject({
    owner: work, body: { state: JSON.stringify(state) },
  });
  expect(calls.some(({ path }) => path.startsWith(projection + "/") || path === "/subscriptions")).toBe(false);
});
