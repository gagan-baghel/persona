// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n, t } from "../../../i18n";
import { setPairedToken } from "../../../lib/api";
import type { ExtensionAuth } from "../../../lib/extension-auth";
import { readIntegrationDetail, readIntegrationsCatalog, readProjectedConnectors } from "../../../lib/integrations-projection";
import { integrationManagerID, integrationResourceID, type IntegrationCatalogItem, type IntegrationSection } from "../../../lib/integrations-projection-wire";
import { MANAGER_HEADER, resetManagerChoice } from "../../../lib/manager-choice";
import { resetRoster, setRoster } from "../../../lib/managers";
import { bindScopedAssistant, ownedAssistant } from "../../../lib/scoped-assistant-api";
import { projectedCatalogItem } from "./projectedCatalog";
import { projectedDetailModel } from "./projectedDetail";
import { useDetailConnectors } from "./useDetailConnectors";
import { useExtensionAuthSync } from "./useExtensionAuthSync";
import { useIntegrationCatalogProjection, useIntegrationDetailProjection, useIntegrationProjectionMode } from "./useIntegrationProjection";
import { useScopedAssistant } from "../../../lib/useScopedAssistant";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const home = { id: "assistant", name: "Home", online: true };
const work = { id: "work", name: "Work", online: true, integrations_projection_v1: true };
const workRoster = { default: home.id, managers: [home, work] };
const unavailable = () => Response.json({ code: "assistant_offline" }, { status: 503 });
const id = "steam";
const item: IntegrationCatalogItem = {
  ref: { manager: integrationManagerID(work.id), kind: "extension", id: integrationResourceID(id) },
  name: "Steam", origin: "installed_extension", availability: { state: "available" }, capabilities: ["data"],
};
const catalog = { items: [item], counts: { all: 1, channels: 0, data: 1, tools: 0 }, availability: [] };

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}

let host: HTMLDivElement;
let root: Root;
const render = (node: React.ReactNode) => act(async () => root.render(node));

beforeEach(async () => {
  resetManagerChoice();
  setPairedToken("");
  setRoster(workRoster);
  await initI18n("en");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetRoster();
  resetManagerChoice();
  vi.unstubAllGlobals();
});

function SteamConnection({ manager, name }: { manager: string; name: string }) {
  const { client } = useScopedAssistant(ownedAssistant(manager), "extension", id);
  const connectors = useDetailConnectors([id], manager, readProjectedConnectors);
  const [auth, onAuth] = useState<ExtensionAuth>({ title: "Steam sign-in", state: "signed_out" });
  const authChanged = useExtensionAuthSync({
    id, client, auth, onAuth, onSync: () => void connectors.load({ fresh: true }),
  });
  return <div data-connection={name}>
    <button onClick={() => authChanged({ title: auth.title, state: "signed_in", account: "New login" })}>Sign in</button>
    <button onClick={() => authChanged({ title: auth.title, state: "signed_out" })}>Sign out</button>
    <output>{connectors.connectors.map(({ account, status }) => account ?? status).join(",")}</output>
  </div>;
}

it("replaces the in-flight Steam projection on authentication changes only for that assistant", async () => {
  const calls: string[] = [];
  const old = deferred<Response>();
  const signedIn = deferred<Response>();
  const signedOut = deferred<Response>();
  const other = deferred<Response>();
  const workReads = [old, signedIn, signedOut];
  vi.stubGlobal("fetch", vi.fn((path: string, init?: RequestInit) => {
    expect(path).toContain("/connectors?all=1");
    const manager = new Headers(init?.headers).get(MANAGER_HEADER)!;
    calls.push(manager);
    return manager === work.id ? workReads.shift()!.promise : other.promise;
  }));
  const connection = (name: string) => host.querySelector(`[data-connection="${name}"]`)!;
  const rows = (account: string, manager: string) => Response.json({
    connectors: [{ id, account, manager }],
  });
  await render(<>
    <SteamConnection manager={work.id} name="first" />
    <SteamConnection manager={work.id} name="shared" />
    <SteamConnection manager={home.id} name="home" />
  </>);
  expect(calls).toEqual([work.id, home.id]);
  await act(async () => connection("first").querySelectorAll("button")[0].click());
  await act(async () => connection("first").querySelectorAll("button")[1].click());
  expect(calls).toEqual([work.id, home.id, work.id, work.id]);

  await act(async () => signedOut.resolve(Response.json({ connectors: [{ id, manager: work.id, status: "not_signed_in" }] })));
  expect(connection("first").querySelector("output")?.textContent).toBe("not_signed_in");
  expect(connection("shared").querySelector("output")?.textContent).toBe("not_signed_in");
  await act(async () => {
    signedIn.resolve(rows("Stale login", work.id));
    old.resolve(rows("Stale request", work.id));
    other.resolve(rows("Home account", home.id));
  });
  expect(connection("first").querySelector("output")?.textContent).toBe("not_signed_in");
  expect(connection("shared").querySelector("output")?.textContent).toBe("not_signed_in");
  expect(connection("home").querySelector("output")?.textContent).toBe("Home account");
});

const resource = { kind: "extension", id } as const;
function ProjectionProbe({ manager = work.id }: { manager?: string }) {
  const mode = useIntegrationProjectionMode(manager);
  const enabled = mode.mode === "projection";
  const list = useIntegrationCatalogProjection(manager, enabled);
  const detail = useIntegrationDetailProjection(manager, enabled ? resource : null);
  return <div>
    <output data-mode>{mode.mode}</output>
    {mode.mode === "error" && <output data-error>{mode.error}</output>}
    <button onClick={mode.retry}>Retry capability</button>
    <output data-catalog>{list.error ?? (list.value ? list.value.items.map((row) => row.name).join(",") || "empty" : "loading")}</output>
    <output data-detail>{detail.error ?? detail.value?.item.name ?? "loading"}</output>
    <output data-snapshot>{detail.value?.item.name}</output>
    <button onClick={() => { list.refresh(); detail.refresh(); }}>Retry reads</button>
  </div>;
}
const shown = (name: string) => host.querySelector(`[data-${name}]`)?.textContent;

it("waits for the owning assistant to announce projection support when its roster entry is offline", async () => {
  const offline = { default: home.id, managers: [home, { id: work.id, name: work.name, online: false }] };
  setRoster(offline);
  const pendingRoster = deferred<Response>();
  let rosterResponse = () => pendingRoster.promise;
  const fetcher = vi.fn((path: string) => {
    if (path.endsWith("/managers")) return rosterResponse();
    return Promise.resolve(Response.json(path.endsWith("/integrations") ? catalog : { item, sections: [], availability: [] }));
  });
  vi.stubGlobal("fetch", fetcher);
  await render(<ProjectionProbe />);
  expect(shown("mode")).toBe("pending");
  expect(shown("catalog")).toBe("loading");
  await act(async () => pendingRoster.resolve(Response.json(offline)));
  expect(shown("mode")).toBe("error");
  expect(shown("error")).toBe(t("settings-integrations.projection_temporarily_unavailable"));
  expect(fetcher.mock.calls.map(([path]) => path)).toEqual(["/api/v1/managers"]);

  rosterResponse = () => Promise.resolve(Response.json(workRoster));
  await act(async () => host.querySelector("button")!.click());
  expect(shown("mode")).toBe("projection");
  expect(shown("catalog")).toBe("Steam");
  expect(shown("detail")).toBe("Steam");
});

it("reports a secondary assistant's 503 in catalog and detail and waits for successful reads before showing an empty list", async () => {
  let response: () => Response | Promise<Response> = unavailable;
  const calls: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (path: string, init?: RequestInit) => {
    if (path.endsWith("/managers")) return Response.json(workRoster);
    calls.push(new Headers(init?.headers).get(MANAGER_HEADER)!);
    return response();
  }));
  await render(<ProjectionProbe />);
  const temporary = t("settings-integrations.projection_temporarily_unavailable");
  expect(shown("mode")).toBe("projection");
  expect(shown("catalog")).toBe(temporary);
  expect(shown("detail")).toBe(temporary);

  const recovering = deferred<Response>();
  const retry = () => act(async () => host.querySelectorAll("button")[1].click());
  response = () => recovering.promise;
  await retry();
  expect(shown("catalog")).toBe("loading");
  await act(async () => recovering.resolve(Response.json({ ...catalog, items: [] })));
  expect(shown("catalog")).toBe("empty");

  const retrying = deferred<Response>();
  response = () => retrying.promise;
  await retry();
  expect(shown("catalog")).toBe("loading");
  await act(async () => retrying.resolve(unavailable()));
  expect(shown("catalog")).toBe(temporary);
  expect(calls.every((assistant) => assistant === work.id)).toBe(true);
});

it("confirms both catalog and detail after a write while the earlier projection reads are still outstanding", async () => {
  const firstCatalog = deferred<Response>();
  const firstDetail = deferred<Response>();
  const confirmedCatalog = deferred<Response>();
  const confirmedDetail = deferred<Response>();
  const pendingCatalog = [firstCatalog, confirmedCatalog];
  const pendingDetail = [firstDetail, confirmedDetail];
  const fetcher = vi.fn(async (path: string, init?: RequestInit) => {
    if (path.endsWith("/managers")) return Response.json(workRoster);
    if (init?.method === "PUT") return Response.json({ enabled: false });
    return (path.endsWith("/integrations") ? pendingCatalog : pendingDetail).shift()!.promise;
  });
  vi.stubGlobal("fetch", fetcher);
  const scopedCalls = () => fetcher.mock.calls.filter(([path]) => !path.endsWith("/managers"));
  await render(<ProjectionProbe />);
  expect(scopedCalls()).toHaveLength(2);
  const writer = bindScopedAssistant(ownedAssistant(work.id), { kind: "extension", id });
  await act(async () => {
    await writer.request(`/extensions/${id}/-/enabled`, { method: "PUT", json: { enabled: false } });
    host.querySelectorAll("button")[1].click();
  });
  expect(scopedCalls()).toHaveLength(5);
  expect(scopedCalls().map(([, init]) => new Headers(init?.headers).get(MANAGER_HEADER))).toEqual(Array(5).fill(work.id));

  const updated = { ...item, name: "Updated extension", availability: { state: "disabled" } };
  await act(async () => {
    firstCatalog.resolve(Response.json(catalog));
    firstDetail.resolve(Response.json({ item, sections: [], availability: [] }));
  });
  expect(shown("catalog")).toBe("loading");
  expect(shown("detail")).toBe("loading");
  await act(async () => {
    confirmedCatalog.resolve(Response.json({ ...catalog, items: [updated] }));
    confirmedDetail.resolve(Response.json({ item: updated, sections: [], availability: [] }));
  });
  expect(shown("catalog")).toBe("Updated extension");
  expect(shown("detail")).toBe("Updated extension");
});

it.each([403, 404])("keeps a same-owner snapshot on 503 and discards it on %i", async (denial) => {
  let status = 200;
  const paths: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (path: string) => {
    if (path.endsWith("/managers")) return Response.json(workRoster);
    paths.push(path);
    if (status !== 200) return Response.json({ error: "Read refused" }, { status });
    return Response.json(path.endsWith("/integrations") ? catalog : { item, sections: [], availability: [] });
  }));
  await render(<ProjectionProbe />);
  expect(shown("snapshot")).toBe("Steam");
  const retry = () => act(async () => host.querySelectorAll("button")[1].click());
  status = 503;
  await retry();
  expect(shown("snapshot")).toBe("Steam");
  expect(shown("detail")).toBeTruthy();
  status = denial;
  await retry();
  expect(shown("snapshot")).toBe("");
  expect(shown("detail")).toBeTruthy();
  expect(paths.every((path) => path.startsWith("/api/v1/assistant/integrations"))).toBe(true);
  status = 200;
  await retry();
  expect(shown("snapshot")).toBe("Steam");
});

it("does not publish a late detail from a different owner with the same resource id", async () => {
  const both = { ...workRoster, managers: [{ ...home, integrations_projection_v1: true }, work] };
  setRoster(both);
  const late = deferred<Response>();
  const homeItem = { ...item, name: "Home Steam", ref: { ...item.ref, manager: integrationManagerID(home.id) } };
  const answer = (row: typeof item) => Response.json({ item: row, sections: [], availability: [] });
  vi.stubGlobal("fetch", (path: string, init?: RequestInit) => {
    if (path.endsWith("/managers")) return Promise.resolve(Response.json(both));
    const owner = new Headers(init?.headers).get(MANAGER_HEADER);
    if (path.endsWith("/integrations")) return Promise.resolve(Response.json({ ...catalog, items: [owner === home.id ? homeItem : item] }));
    return owner === work.id ? late.promise : Promise.resolve(answer(homeItem));
  });
  await render(<ProjectionProbe manager={work.id} />);
  expect(shown("snapshot")).toBe("");
  await render(<ProjectionProbe manager={home.id} />);
  expect(shown("snapshot")).toBe("Home Steam");
  await act(async () => late.resolve(answer(item)));
  expect(shown("snapshot")).toBe("Home Steam");
});

it("negotiates legacy fallback only after confirming the Hub has no roster", async () => {
  resetRoster();
  const roster = deferred<Response>();
  vi.stubGlobal("fetch", vi.fn(() => roster.promise));
  await render(<ProjectionProbe manager={home.id} />);
  expect(shown("mode")).toBe("pending");
  await act(async () => roster.resolve(Response.json({}, { status: 404 })));
  expect(shown("mode")).toBe("legacy");
});

it("uses the Hub's alert count and severity and keeps file-managed credential fields distinct from service controls", async () => {
  const withAlert = { ...item, subscription_alert: { count: 3, state: "failing", label: "Steam library", message: "Sync failed" } } as const;
  const connection = { kind: "connection", ref: item.ref, edit: "settings", availability: { state: "available" } } as const;
  vi.stubGlobal("fetch", vi.fn(async (path: string) => {
    if (path.endsWith("/managers")) return Response.json(workRoster);
    if (path.endsWith("/integrations")) return Response.json({ ...catalog, items: [withAlert, item] });
    return Response.json({ item: withAlert, sections: [{ ...connection, credentials_read_only: true }, connection], availability: [] });
  }));
  const client = bindScopedAssistant(ownedAssistant(work.id), { kind: "extension", id });
  const [alertRow, legacyRow] = (await readIntegrationsCatalog(client)).items.map(projectedCatalogItem);
  expect(alertRow.subscriptionAlert).toEqual({
    count: 3, state: "failing", tone: "red", badgeText: t("settings-integrations.sub_alert_count", { count: 3 }), detailText: "Steam library: Sync failed",
  });
  expect(alertRow.tone).toBe("green");
  expect(alertRow.alertTone).toBeUndefined();
  expect(legacyRow.subscriptionAlert).toBeUndefined();

  const detail = await readIntegrationDetail(client, "extension", id);
  const [fileManaged, legacy] = detail.sections;
  const model = projectedDetailModel({ ...detail, sections: [{ ...fileManaged, ref: { ...fileManaged.ref, kind: "service" } }] }, vi.fn(), false);
  expect(model.credentialsReadOnly).toBe(true);
  expect(model.canEdit("connection", "service")).toBe(true);
  expect(legacy.credentials_read_only).toBeUndefined();
  expect(detail.item.subscription_alert).toEqual(withAlert.subscription_alert);
});

it("keeps extension configuration availability scoped to its own four sections", () => {
  const failed = { state: "unavailable", reason: "read_failed" } as const;
  const notOwnConfiguration: IntegrationSection[] = [
    { kind: "connection", ref: { ...item.ref, kind: "connector" }, availability: failed, edit: "read_only" },
    { kind: "extension_configuration", ref: { ...item.ref, id: integrationResourceID("another-extension") },
      availability: failed, edit: "read_only" },
    { kind: "information_access", ref: item.ref, availability: failed, edit: "read_only" },
  ];
  const usable: IntegrationSection[] = [
    { kind: "connection", ref: item.ref, availability: { state: "available" }, edit: "settings", configuration_groups: ["connection"] },
    { kind: "conversation_and_push", ref: item.ref, availability: { state: "read_only" }, edit: "read_only", configuration_groups: ["channel"] },
    { kind: "inbox_and_sync", ref: item.ref, availability: { state: "module_off" }, edit: "settings", configuration_groups: ["inbox"] },
  ];
  const model = (sections: IntegrationSection[]) => projectedDetailModel({ item, sections, availability: [] }, vi.fn(), false);
  expect(model(notOwnConfiguration).configurationUnavailable).toBe(false);
  expect(model(usable).configurationGroups).toEqual(["connection", "channel"]);
  expect(model(usable).editableConfigurationGroups).toEqual(["connection"]);

  for (const kind of ["connection", "conversation_and_push", "inbox_and_sync", "extension_configuration"] as const) {
    expect(model([{ kind, ref: item.ref, availability: failed, edit: "read_only" }]).configurationUnavailable).toBe(true);
  }
});

it("maps projected needs_setup items to neutral idle tone without an orange alert", () => {
  const unconfigured: IntegrationCatalogItem = {
    ref: { manager: integrationManagerID(work.id), kind: "extension", id: integrationResourceID("optional-ext") },
    name: "Optional Ext",
    origin: "installed_extension",
    availability: { state: "needs_setup" },
    capabilities: ["tools"],
  };
  const row = projectedCatalogItem(unconfigured);
  expect(row.tone).toBe("idle");
  expect(row.alertTone).toBeUndefined();
  expect(row.availabilityState).toBe("needs_setup");
  expect(row.statusText).toBe(t("settings-integrations.status_not_configured"));
});
