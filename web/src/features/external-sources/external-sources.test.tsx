// @vitest-environment jsdom
import { act, useState, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { resetInboxForTests, type InboxItem } from "../../lib/inbox";
import { chooseManager, resetManagerChoice } from "../../lib/manager-choice";
import { resetRoster, setRoster } from "../../lib/managers";
import { parse } from "../../lib/router";
import { getState } from "../../lib/store";
import { InboxDetail } from "../../views/inbox/InboxDetail";
import { IntegrationDetail } from "../../test/legacy-integration-detail";
import { SourcesUI } from "../../views/subscriptions/SourcesUI";
import { normalizeExternalBindingSummary, readExternalPolicy, saveExternalPolicy, type BindingInput, type BindingMatch, type ExternalBinding, type ExternalPolicy, type ExternalRef } from "./api";
import { DirectionDetail } from "./DirectionDetail";
import { ExternalSourceSettings } from "./ExternalSourceSettings";
import { referenceDraft, referenceInput, type ReferenceDraft } from "./draft";
import { ReferenceFields } from "./ReferenceFields";

const assistant = "assistant";
const direction = { id: "launch-direction", name: "Product launch" };
const todo = { id: "launch-todo", title: "Review onboarding", created_at: "2026-11-25T12:00:00Z", agents: [] };
const otherTodo = { ...todo, title: "Other assistant's to-do", manager: "other-assistant" };
const chat = { kind: "chat", id: "chat/Launch" };
const thread = { kind: "thread", id: "topic/42" };
const ref: ExternalRef = { provider: "lark", channel: "2", container: chat, item: thread };
const repositoryRef = { provider: "github", container: { kind: "repository", id: "example/web" }, item: { kind: "pull_request", id: "7" } };
const channel = { provider: "lark", channel: "2" };
const inherited = {
  policy: { mode: "digest", digest_interval_minutes: 60, action_role: "fyi", new_item_policy: "ask_owner", pre_filter: { keywords: ["release"] } },
  provenance: { mode: { source: "channel" }, digest_interval_minutes: { source: "channel" }, action_role: { source: "default" },
    new_item_policy: { source: "default" }, pre_filter: { source: "container" } },
};
const inboxItem: InboxItem = {
  id: "launch-item", manager: assistant, source: "lark", kind: "mention", account: "2", account_name: "Lark",
  title: "Launch topic", where: "Launch group", preview: "The launch checklist is ready.", count: 1,
  external_path: [ref, { ...channel, container: chat }, channel], status: "noise", now: "folded",
};
const initialBinding: ExternalBinding = {
  id: "connection-1", external_ref: { ...channel, container: { kind: "chat", id: "chat/Work" } },
  target_kind: "todo", target_id: todo.id, policy: {},
};
const directionBinding: ExternalBinding = { ...initialBinding, id: "connection-2", target_kind: "direction", target_id: direction.id };
const channelDetail = { id: "feishu", name: "Lark", kind: "im", source: "builtin", installed: true, enabled: true, state: "connected",
  bind: "none", capabilities: {}, waiting: { answers: 0, asks: 0 } };

const before = { ...getState() };
const globals = globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean };
globals.IS_REACT_ACT_ENVIRONMENT = true;

function ManualReference({ onChange }: { onChange: (draft: ReferenceDraft) => void }) {
  const [value, setValue] = useState(() => referenceDraft());
  return (
    <div role="dialog">
      <ReferenceFields value={value} sources={[]} onChange={(next) => { setValue(next); onChange(next); }} />
    </div>
  );
}

interface Request {
  path: string;
  query: URLSearchParams;
  method: string;
  manager: string | null;
  body: unknown;
}

let root: Root;
let host: HTMLDivElement;
let calls: Request[];
let bindings: ExternalBinding[];
let policy: ExternalPolicy;
let refuseNextSave: boolean;
const ok = (data: unknown, status = 200) => Response.json(data, { status });

beforeEach(async () => {
  resetInboxForTests();
  await initI18n("en");
  resetManagerChoice();
  setRoster({ default: assistant, managers: [
    { id: assistant, name: "Home", online: true },
    { id: "other-assistant", name: "Work", online: true },
  ] });
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: false, media: query, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
  }));
  Object.assign(getState(), {
    todos: [todo, otherTodo], todosLoaded: true, todosSupported: true, features: [], sessions: {}, machines: [],
    assistant: { manager: assistant, todos_v2: false },
  });
  calls = [];
  bindings = [initialBinding, directionBinding];
  policy = { mode: "realtime" };
  refuseNextSave = false;
  vi.stubGlobal("fetch", vi.fn(async (address: string, options: RequestInit) => {
    const url = new URL(address, "https://app.example.test");
    const path = url.pathname.replace(/^\/api\/v1/, "");
    const method = options.method ?? "GET";
    const body = typeof options.body === "string" ? JSON.parse(options.body) : null;
    const manager = new Headers(options.headers).get("X-Persona-Manager");
    const query = url.searchParams;
    calls.push({ path, query, method, body, manager });
    const externalRef = JSON.parse(query.get("external_ref") ?? "null") as ExternalRef | null;
    switch (path) {
      case "/assistant/leaders": return ok({ leaders: [direction] });
      case "/inbox": return query.has("folded") ? ok({ items: [], cursor: "attention" }) : ok({ items: [inboxItem], cursor: "full" });
      case "/channels/feishu": return ok(channelDetail);
      case "/assistant/external-source-bindings":
        if (method === "POST") {
          if (refuseNextSave) {
            refuseNextSave = false;
            return ok({ code: "external_target_not_found" }, 404);
          }
          const next = { ...body as BindingInput, id: "new-connection" };
          bindings.push(next);
          return ok(next, 201);
        }
        return ok({ bindings: bindings.filter((b) => b.target_kind === query.get("target_kind") && b.target_id === query.get("target_id")) });
      case "/assistant/external-source-bindings/lookup":
        return ok({ path: [externalRef], matches: [] });
      case "/assistant/external-source-bindings/summary":
        return ok({ bindings: [
          { ...directionBinding, source: "explicit", binding_id: directionBinding.id },
          ...(!query.has("provider") ? [
            { external_ref: repositoryRef, target_kind: "todo", target_id: todo.id, source: "repository_link", repository_role: "delivery" },
          ] : []),
        ] });
      case "/assistant/external-source-policies/effective":
        return ok({ external_ref: externalRef, ...inherited });
      case "/assistant/external-source-policies":
        if (method === "PUT") policy = body;
        return ok({ external_ref: externalRef, policy });
      default:
        if (path.startsWith("/assistant/external-source-bindings/") && method === "DELETE") {
          bindings = bindings.filter((b) => b.id !== path.split("/").at(-1));
          return new Response(null, { status: 204 });
        }
        if (path.startsWith("/assistant/external-source-bindings/") && method === "PUT") {
          const id = path.slice(path.lastIndexOf("/") + 1);
          const next = { ...body as BindingInput, id };
          bindings = bindings.map((binding) => binding.id === id ? next : binding);
          return ok(next);
        }
        return ok({});
    }
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  Object.assign(getState(), before);
  vi.unstubAllGlobals();
  resetRoster();
  resetManagerChoice();
  await initI18n("zh-Hans");
});

it("keeps a default assistant's policy baseline and save on that assistant when the hub default changes", async () => {
  let hubDefault = assistant;
  const scopedCalls: (string | null)[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string, options: RequestInit) => {
    if (!url.includes("/assistant/external-source-policies?")) return ok({});
    const owner = new Headers(options.headers).get("X-Persona-Manager");
    scopedCalls.push(owner);
    return ok({ external_ref: channel, policy: {
      mode: options.method === "PUT" ? JSON.parse(options.body as string).mode
        : (owner ?? hubDefault) === assistant ? "realtime" : "off",
    } });
  }));
  hubDefault = "other-assistant"; // The browser has yet to receive the new roster.
  expect((await readExternalPolicy(assistant, channel)).policy.mode).toBe("realtime");
  chooseManager("other-assistant");
  expect((await saveExternalPolicy(assistant, channel, { mode: "digest" })).policy.mode).toBe("digest");
  expect(scopedCalls).toEqual([assistant, assistant]);
});

const render = (node: ReactNode) => act(async () => root.render(node));
const wait = (check: () => void) => vi.waitFor(async () => { await act(async () => {}); check(); });
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]')!;
const button = (label: string, scope: ParentNode = document) => [...scope.querySelectorAll<HTMLButtonElement>("button")].find(
  (b) => b.getAttribute("aria-label") === label || b.textContent?.trim() === label,
);
const click = async (label: string, scope: ParentNode = document) => {
  await wait(() => expect(button(label, scope)).toBeTruthy());
  await act(async () => button(label, scope)!.click());
};
function field<T extends HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>(label: string): T {
  return [...dialog().querySelectorAll("label")].find((l) => l.textContent === label)!.control as T;
}
const fill = async (label: string, value: string) => act(async () => {
  const control = field(label);
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(control), "value")!.set!.call(control, value);
  control.dispatchEvent(new Event(control instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
});
const options = (label: string) => [...field<HTMLSelectElement>(label).options].map((option) => option.value);
const description = (label: string) => document.getElementById(field(label).getAttribute("aria-describedby")!)?.textContent;
const policyOptions = () => ["Forwarding", "Responsibility", "New work"].map(options);
const request = (end: string, method: string) => calls.find((c) => c.path.endsWith(end) && c.method === method);
const advanced = (kind: "policy" | "reference") => dialog().querySelector<HTMLButtonElement>(`[data-advanced-settings="${kind}"] button[aria-expanded]`)!;
const toggleAdvanced = async (kind: "policy" | "reference") => {
  await wait(() => expect(advanced(kind)).toBeTruthy());
  await act(async () => advanced(kind).click());
};

describe("external sources in work and Inbox", () => {
  it("keeps blank manual-source fields visible and opens the source ID only when its scope needs it", async () => {
    const drafts: ReferenceDraft[] = [];
    await render(<ManualReference onChange={(draft) => drafts.push(draft)} />);
    expect(field("Service")).toBeTruthy();
    expect(field("Account or connection ID")).toBeTruthy();
    expect(host.querySelector('[data-advanced-settings="reference"]')).toBeNull();
    await fill("Service", "lark");
    await fill("Account or connection ID", "2");
    await fill("Scope", "container");
    expect(advanced("reference").getAttribute("aria-expanded")).toBe("true");
    await fill("Source ID", "oc_new");
    expect(referenceInput(drafts.at(-1)!)).toEqual({
      provider: "lark", channel: "2", container: { kind: "chat", id: "oc_new" },
    });
  });

  it("opens a direction detail, confirms removal, and re-reads the binding list", async () => {
    await render(<DirectionDetail id={direction.id} manager={assistant} />);
    await act(async () => { await vi.dynamicImportSettled(); });
    await wait(() => expect(host.querySelector("h1")?.textContent).toBe(direction.name));
    await click("Disconnect");
    expect(dialog().textContent).toContain("Future updates will stop using this connection.");
    await click("Cancel", dialog());
    expect(request("/connection-2", "DELETE")).toBeUndefined();
    await click("Disconnect");
    await click("Disconnect", dialog());
    await wait(() => expect(host.textContent).toContain("No source connections yet"));
    expect(request("/connection-2", "DELETE")?.manager).toBe(assistant);
  });

  it("offers the same policy schema in Inbox, keeps the draft on refusal, and saves the selected canonical scope", async () => {
    await render(<DirectionDetail id={direction.id} />);
    await click("Connect external source");
    await wait(() => expect(dialog().textContent).toContain("Forwarding"));
    const workOptions = policyOptions();
    expect(workOptions).toEqual([
      ["", "off", "realtime", "digest", "on_demand"], ["", "owner", "fyi"], ["", "ask_owner", "auto_todo"],
    ]);
    const workScope = options("Scope");
    const workTargets = options("Destination type");
    await click("Cancel", dialog());

    await render(<InboxDetail loaded item={inboxItem} />);
    // a row of the item's ⋯ since the Inbox quick actions (2026-12)
    await click("More");
    await click("Connect source to direction or to-do");
    await wait(() => expect(dialog().textContent).toContain("Channel default"));
    expect(policyOptions()).toEqual(workOptions);
    expect(options("Scope")).toEqual(workScope);
    expect(options("Destination type")).toEqual(workTargets);
    expect(field("Scope").value).toBe("item");
    expect(description("Forwarding")).toBe("Send a digest · Channel default");
    expect(field<HTMLInputElement>("Digest interval (minutes)").placeholder).toBe("60");
    expect(description("New work")).toBe("Ask me first · Persona default");
    expect(advanced("reference").getAttribute("aria-expanded")).toBe("false");
    expect(advanced("policy").getAttribute("aria-expanded")).toBe("false");
    expect(advanced("reference").textContent).toContain("source");
    expect(advanced("policy").textContent).toContain("filters");
    expect(advanced("policy").textContent).toContain("Configured");
    expect([...dialog().querySelectorAll("label")].some((label) => label.textContent === "Source ID" || label.textContent === "Filter updates")).toBe(false);
    const referencePanel = advanced("reference").getAttribute("aria-controls")!;
    expect(document.getElementById(referencePanel)).toBeTruthy();
    await toggleAdvanced("reference");
    expect(document.getElementById(referencePanel)).toBeTruthy();
    expect(field<HTMLInputElement>("Source ID").value).toBe(chat.id);
    await fill("Source ID", "chat/Edited");
    await toggleAdvanced("reference");

    await fill("Scope", "container");
    await fill("Destination type", "todo");
    expect(options("To-do")).toEqual(["", todo.id]);
    await fill("To-do", todo.id);
    await fill("Forwarding", "digest");
    await fill("Digest interval (minutes)", "45");
    await fill("Responsibility", "owner");
    await fill("New work", "auto_todo");
    await toggleAdvanced("policy");
    expect(dialog().textContent).toContain("Source setting");
    expect(dialog().textContent).toContain("release");
    expect(options("Filter updates")).toEqual(["inherit", "replace"]);
    await fill("Filter updates", "replace");
    await fill("Keywords", "release\nreview");
    await fill("Senders", "launch-team");
    await fill("Mentions", "project-owner");
    await toggleAdvanced("policy");
    refuseNextSave = true;
    await click("Save", dialog());
    await wait(() => expect(dialog().textContent).toContain("That destination is no longer available."));
    await toggleAdvanced("policy");
    expect(field("Keywords").value).toBe("release\nreview");
    await toggleAdvanced("policy");
    await click("Save", dialog());
    await wait(() => expect(dialog()).toBeNull());
    const posts = calls.filter((c) => c.method === "POST" && c.path.endsWith("/external-source-bindings"));
    expect(posts).toHaveLength(2);
    expect(posts[1]).toMatchObject({
      manager: assistant,
      body: { external_ref: { ...channel, container: { ...chat, id: "chat/Edited" } }, target_kind: "todo", target_id: todo.id,
        policy: { mode: "digest", digest_interval_minutes: 45, action_role: "owner", new_item_policy: "auto_todo",
          pre_filter: { keywords: ["release", "review"], senders: ["launch-team"], mentions: ["project-owner"] } },
      },
    });
  });
});

describe("external sources in Settings", () => {
  it.each([
    ["unified Integration detail", () => <IntegrationDetail target={{ kind: "builtin", id: "chat-fixture", channelId: "feishu", connectorId: null, manager: "assistant" }} />],
    ["legacy Sources", () => <SourcesUI title="Sources" />],
    ["unified Data Flow", () => <SourcesUI title="Data Flow" initialView="graph" />],
  ] as const)("edits only channel defaults and links to work in %s", async (_name, view) => {
    await render(view());
    await wait(() => expect(host.textContent).toContain("Product launch"));
    const panel = host.querySelector("[data-external-source-settings]")!;
    const link = [...panel.querySelectorAll("a")].find((el) => el.textContent?.includes("Product launch"))!;
    expect(parse("/todos", new URL(link.href).search)).toEqual({ name: "todos", direction: direction.id, manager: assistant });
    expect(panel.querySelector('a[href*="launch-todo"]')?.textContent ?? "").toEqual(_name.includes("Sources") || _name.includes("Flow")
      ? expect.stringContaining("Repository link") : "");
    expect(button("Connect external source", panel)).toBeUndefined();
    expect(button("Disconnect", panel)).toBeUndefined();
    const policyRow = panel.querySelector<HTMLButtonElement>("[data-policy-summary-row] button");
    if (policyRow) await act(async () => policyRow.click());
    else await click("Edit defaults", panel);
    await wait(() => expect(dialog().textContent).toContain("Forwarding"));
    expect(dialog().textContent).not.toContain("Destination type");
    expect(dialog().textContent).not.toContain("Scope");
    expect(field("Forwarding").value).toBe("realtime");
    await click("Restore defaults", dialog());
    expect(field("Forwarding").value).toBe("");
    await click("Save", dialog());
    expect(request("/external-source-policies", "PUT")?.body).toEqual({});
    expect(JSON.parse(request("/external-source-policies", "PUT")!.query.get("external_ref")!)).toEqual({ provider: "lark" });
    expect(calls.filter((c) => c.path.includes("external-source-bindings") && c.method !== "GET")).toEqual([]);
  });

  it("uses context copy on an extension page and hides an empty connected-work block", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => ok({ bindings: [] })));
    await render(<ExternalSourceSettings
      manager={assistant}
      provider="lark"
      copy={{
        channelDefaultsTitle: "How its updates are handled",
        channelHint: "Default handling for this connector.",
        flowsTitle: "Where its updates go",
        flowsHint: "To-dos and directions that receive updates.",
        hideEmptyFlows: true,
      }}
    />);
    await wait(() => expect(host.textContent).toContain("How its updates are handled"));
    expect(host.textContent).toContain("Default handling for this connector.");
    expect(host.textContent).not.toContain("Where its updates go");
    expect(host.textContent).not.toContain("Connected work");
  });

  it("prioritizes target_title over store and generic fallbacks", async () => {
    const issue = (n: string): ExternalRef => ({ ...repositoryRef, item: { kind: "issue", id: n } });
    vi.stubGlobal("fetch", vi.fn(async (address: string) => {
      const path = new URL(address, "https://app.example.test").pathname.replace(/^\/api\/v1/, "");
      if (path === "/assistant/external-source-bindings/summary") {
        return ok({
          bindings: [
            { external_ref: issue("101"), target_kind: "todo", target_id: todo.id, source: "repository_link", repository_role: "delivery", target_title: "  Ship release notes  " },
            { external_ref: issue("102"), target_kind: "todo", target_id: todo.id, source: "repository_link", repository_role: "reference", target_title: "   " },
            { external_ref: issue("103"), target_kind: "todo", target_id: "unloaded-todo", source: "repository_link", repository_role: "delivery" },
          ],
          total_count: 3,
        });
      }
      return ok({});
    }));
    await render(<ExternalSourceSettings manager={assistant} provider="github" />);
    await wait(() => expect(host.textContent).toContain("Ship release notes"));
    const rows = [...host.querySelectorAll<HTMLAnchorElement>("[data-external-source-settings] ul a")];
    expect(rows).toHaveLength(3);
    expect(rows[0].querySelector("span")?.textContent).toBe("Ship release notes");
    expect(rows[1].querySelector("span")?.textContent).toBe(todo.title);
    expect(rows[2].querySelector("span")?.textContent).toBe("To-do");
    expect(host.querySelector("[data-connected-work-count]")?.textContent).toBe("3 active");
  });

  it("caps older-hub summaries to 5 rows, expands incrementally, and collapses back cleanly", async () => {
    const legacyBindings: BindingMatch[] = Array.from({ length: 18 }, (_, i) => ({
      external_ref: { ...repositoryRef, item: { kind: "issue", id: String(1000 + i) } },
      target_kind: "todo",
      target_id: `legacy-todo-${i}`,
      source: "repository_link",
      repository_role: "delivery",
    }));
    vi.stubGlobal("fetch", vi.fn(async (address: string) => {
      const path = new URL(address, "https://app.example.test").pathname.replace(/^\/api\/v1/, "");
      if (path === "/assistant/external-source-bindings/summary") return ok({ bindings: legacyBindings });
      return ok({});
    }));
    await render(<ExternalSourceSettings manager={assistant} provider="github" />);
    await wait(() => expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(5));
    expect(host.querySelector("[data-connected-work-count]")?.textContent).toBe("18 items");
    expect(button("Show 10 more", host)).toBeTruthy();
    expect(button("Show fewer", host)).toBeUndefined();
    expect(host.textContent).not.toContain("Show finished work");

    await click("Show 10 more", host);
    expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(15);
    expect(button("Show 3 more", host)).toBeTruthy();
    expect(button("Show fewer", host)).toBeTruthy();

    await click("Show 3 more", host);
    expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(18);
    expect(button("Show 3 more", host)).toBeUndefined();
    expect(button("Show fewer", host)).toBeTruthy();

    await click("Show fewer", host);
    expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(5);
    expect(button("Show 10 more", host)).toBeTruthy();
    expect(button("Show fewer", host)).toBeUndefined();
  });

  it("deduplicates same-todo repository links preferring delivery while preserving distinct todos and explicit links", async () => {
    const shared: ExternalRef = { ...repositoryRef, item: { kind: "issue", id: "11825" } };
    const normalized = normalizeExternalBindingSummary({
      bindings: [
        { external_ref: shared, target_kind: "todo", target_id: "todo-a", source: "repository_link", repository_role: "reference", target_title: "Fix Settings list" },
        { external_ref: shared, target_kind: "todo", target_id: "todo-a", source: "repository_link", repository_role: "delivery" },
        { external_ref: shared, target_kind: "todo", target_id: "todo-a", source: "explicit", binding_id: "exp-1", target_title: "Fix Settings list" },
        { external_ref: shared, target_kind: "todo", target_id: "todo-b", source: "repository_link", repository_role: "reference", target_title: "Follow up on docs" },
      ],
    });
    expect(normalized.bindings).toEqual([
      { external_ref: shared, target_kind: "todo", target_id: "todo-a", source: "repository_link", repository_role: "delivery", target_title: "Fix Settings list" },
      { external_ref: shared, target_kind: "todo", target_id: "todo-a", source: "explicit", binding_id: "exp-1", target_title: "Fix Settings list" },
      { external_ref: shared, target_kind: "todo", target_id: "todo-b", source: "repository_link", repository_role: "reference", target_title: "Follow up on docs" },
    ]);
    expect(normalized.totalCount).toBe(3);

    vi.stubGlobal("fetch", vi.fn(async (address: string) => {
      const path = new URL(address, "https://app.example.test").pathname.replace(/^\/api\/v1/, "");
      if (path === "/assistant/external-source-bindings/summary") {
        return ok({
          bindings: [
            { external_ref: shared, target_kind: "todo", target_id: "todo-a", source: "repository_link", repository_role: "reference", target_title: "Fix Settings list" },
            { external_ref: shared, target_kind: "todo", target_id: "todo-a", source: "repository_link", repository_role: "delivery", target_title: "Fix Settings list" },
            { external_ref: shared, target_kind: "todo", target_id: "todo-b", source: "repository_link", repository_role: "reference", target_title: "Follow up on docs" },
          ],
        });
      }
      return ok({});
    }));
    await render(<ExternalSourceSettings manager={assistant} provider="github" />);
    await wait(() => expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(2));
    expect(host.textContent).toContain("Fix Settings list");
    expect(host.textContent).toContain("Follow up on docs");
    expect(host.querySelector("[data-connected-work-count]")?.textContent).toBe("2 items");
  });

  it("uses include_done on older Hubs, labels legacy completed to-dos, and handles the 0-open state", async () => {
    const issue = (n: string): ExternalRef => ({ ...repositoryRef, item: { kind: "issue", id: n } });
    const summaryCalls: URLSearchParams[] = [];
    const openRows: BindingMatch[] = [
      { external_ref: issue("201"), target_kind: "todo", target_id: "open-1", source: "repository_link", repository_role: "delivery", target_title: "Polish Connected work UI" },
      { external_ref: issue("202"), target_kind: "todo", target_id: "open-2", source: "repository_link", repository_role: "reference", target_title: "Audit mobile layout" },
    ];
    const doneRows: BindingMatch[] = [
      { external_ref: issue("101"), target_kind: "todo", target_id: "done-1", source: "repository_link", repository_role: "delivery", target_title: "Ship server summary API", target_done: true },
      { external_ref: issue("102"), target_kind: "todo", target_id: "done-2", source: "repository_link", repository_role: "reference", target_title: "Add wire schema tests", target_done: true },
      { external_ref: issue("103"), target_kind: "todo", target_id: "done-3", source: "explicit", binding_id: "exp-done", target_title: "Review issue #103", target_done: true },
    ];
    let onlyDone = false;
    vi.stubGlobal("fetch", vi.fn(async (address: string) => {
      const url = new URL(address, "https://app.example.test");
      const path = url.pathname.replace(/^\/api\/v1/, "");
      if (path === "/assistant/external-source-bindings/summary") {
        summaryCalls.push(url.searchParams);
        const includeDone = url.searchParams.get("include_done") === "true";
        const active = onlyDone ? [] : openRows;
        if (includeDone) {
          const all = [...active, ...doneRows];
          return ok({ bindings: all, total_count: all.length });
        }
        return ok({ bindings: active, omitted_done_count: doneRows.length, total_count: active.length });
      }
      return ok({});
    }));

    await render(<ExternalSourceSettings manager={assistant} provider="github" />);
    await wait(() => expect(host.textContent).toContain("Polish Connected work UI"));
    expect(summaryCalls[0].has("include_done")).toBe(false);
    expect(host.querySelector("[data-connected-work-count]")?.textContent).toBe("2 active");
    expect(host.textContent).not.toContain("Ship server summary API");
    expect(button("Show finished work (3)", host)).toBeTruthy();

    await click("Show finished work (3)", host);
    await wait(() => expect(host.textContent).toContain("Ship server summary API"));
    expect(summaryCalls[1].get("include_done")).toBe("true");
    expect(host.querySelector("[data-connected-work-count]")?.textContent).toBe("5 items");
    expect(host.querySelectorAll("[data-external-source-settings] li[data-completed='true']")).toHaveLength(3);
    expect(host.textContent).toContain("Completed");
    expect(button("Hide finished work", host)).toBeTruthy();

    await click("Hide finished work", host);
    await wait(() => expect(host.textContent).not.toContain("Ship server summary API"));
    expect(summaryCalls).toHaveLength(2);
    expect(host.querySelector("[data-connected-work-count]")?.textContent).toBe("2 active");

    // 0 active items + N omitted completed items (even with hideEmptyFlows: true)
    onlyDone = true;
    await render(<ExternalSourceSettings manager={assistant} provider="lark" copy={{ hideEmptyFlows: true }} />);
    await wait(() => expect(host.querySelector("[data-connected-work-empty-active]")).toBeTruthy());
    expect(host.textContent).toContain("No active connected work.");
    expect(button("Show finished work (3)", host)).toBeTruthy();
    await click("Show finished work (3)", host);
    await wait(() => expect(host.textContent).toContain("Ship server summary API"));
    expect(host.querySelectorAll("[data-external-source-settings] li[data-completed='true']")).toHaveLength(3);
  });

  it("fetches finished work independently, keeps the open rows during failure and shows cancelled work past the open limit", async () => {
    const makeRow = (i: number): BindingMatch => ({
      external_ref: { ...repositoryRef, item: { kind: "issue", id: String(i) } },
      target_kind: "todo", target_id: `todo-${i}`, target_title: `Open task ${i}`,
      source: "repository_link", repository_role: "delivery",
    });
    const active = Array.from({ length: 19 }, (_, i) => makeRow(i + 1));
    const closed = [
      { ...makeRow(20), target_title: "Sent the update", target_status: "completed" },
      { ...makeRow(21), target_title: "Cancelled the old plan", target_status: "cancelled", target_done: true },
    ];
    let closedResponse: (response: Response) => void = () => {};
    const requests: { query: string; manager: string | null }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (address: string, options: RequestInit) => {
      const url = new URL(address, "https://app.example.test");
      if (!url.pathname.endsWith("/external-source-bindings/summary")) return ok({});
      requests.push({ query: url.search, manager: new Headers(options.headers).get("X-Persona-Manager") });
      if (url.searchParams.has("done_only")) return new Promise((resolve) => { closedResponse = resolve; });
      return ok({ bindings: active, total_count: 19, omitted_done_count: 2, done_only_supported: true });
    }));
    await render(<ExternalSourceSettings manager="other-assistant" provider="github" channel="work" />);
    await wait(() => expect(host.textContent).toContain("Open task 1"));
    await click("Show 10 more", host);
    expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(15);
    await click("Show finished work (2)", host);
    expect(requests).toEqual([
      { query: "?provider=github&channel=work&limit=5&offset=0", manager: "other-assistant" },
      { query: "?provider=github&channel=work&done_only=true&limit=5&offset=0", manager: "other-assistant" },
    ]);
    expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(15);
    expect(button("Hide finished work", host)).toBeTruthy();
    await act(async () => closedResponse(Response.json({ code: "unavailable" }, { status: 503 })));
    expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(15);
    expect(button("Hide finished work", host)).toBeTruthy();
    await click("Retry", host);
    await act(async () => closedResponse(ok({ bindings: closed, total_count: 2, done_only_supported: true }) as Response));
    await wait(() => expect(host.textContent).toContain("Cancelled the old plan"));
    expect(host.querySelector("[data-target-status=completed]")?.textContent).toContain("Completed");
    expect(host.querySelector("[data-target-status=cancelled]")?.textContent).toContain("Cancelled");
    expect(host.querySelector("[data-target-status=cancelled]")?.textContent).not.toContain("Completed");
    expect(host.querySelector("[data-connected-work-count]")?.textContent).toBe("21 items");
    await click("Hide finished work", host);
    expect(host.textContent).not.toContain("Cancelled the old plan");
    expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(15);
    expect(requests).toHaveLength(3);
  });

  it("resets expansion and include_done state when switching manager or provider", async () => {
    const summaryRequests: { manager: string | null; provider: string | null; includeDone: string | null }[] = [];
    const makeRows = (prefix: string, count: number, done = false): BindingMatch[] => Array.from({ length: count }, (_, i) => ({
      external_ref: { ...repositoryRef, provider: prefix, item: { kind: "issue", id: String(i + 1) } },
      target_kind: "todo",
      target_id: `${prefix}-${done ? "done" : "open"}-${i}`,
      source: "repository_link",
      repository_role: "delivery",
      target_title: `${prefix} ${done ? "done" : "open"} task ${i + 1}`,
      target_done: done || undefined,
    }));
    vi.stubGlobal("fetch", vi.fn(async (address: string, options: RequestInit) => {
      const url = new URL(address, "https://app.example.test");
      const path = url.pathname.replace(/^\/api\/v1/, "");
      if (path === "/assistant/external-source-bindings/summary") {
        const manager = new Headers(options.headers).get("X-Persona-Manager");
        const provider = url.searchParams.get("provider");
        const includeDone = url.searchParams.get("include_done");
        summaryRequests.push({ manager, provider, includeDone });
        const prefix = `${manager ?? assistant}:${provider ?? "all"}`;
        const open = makeRows(prefix, 7, false);
        if (includeDone === "true") {
          const all = [...open, ...makeRows(prefix, 2, true)];
          return ok({ bindings: all, total_count: all.length });
        }
        return ok({ bindings: open, omitted_done_count: 2, total_count: open.length });
      }
      return ok({});
    }));

    await render(<ExternalSourceSettings manager={assistant} provider="github" />);
    await wait(() => expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(5));
    await click("Show 2 more", host);
    expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(7);
    await click("Show finished work (2)", host);
    await wait(() => expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(9));
    expect(summaryRequests.at(-1)).toEqual({ manager: assistant, provider: "github", includeDone: "true" });

    // Switching provider resets both expansion and include_done immediately without issuing an include_done=true fetch.
    await render(<ExternalSourceSettings manager={assistant} provider="lark" />);
    await wait(() => expect(host.textContent).toContain(`${assistant}:lark open task 1`));
    expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(5);
    expect(summaryRequests.filter((req) => req.provider === "lark")).toEqual([
      { manager: assistant, provider: "lark", includeDone: null },
    ]);

    // Expand again, then switch manager and verify reset + manager-scoped links.
    await click("Show 2 more", host);
    await click("Show finished work (2)", host);
    await wait(() => expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(9));

    await render(<ExternalSourceSettings manager="other-assistant" provider="lark" />);
    await wait(() => expect(host.textContent).toContain("other-assistant:lark open task 1"));
    expect(host.querySelectorAll("[data-external-source-settings] ul li")).toHaveLength(5);
    expect(summaryRequests.filter((req) => req.manager === "other-assistant")).toEqual([
      { manager: "other-assistant", provider: "lark", includeDone: null },
    ]);
    const firstLink = host.querySelector<HTMLAnchorElement>("[data-external-source-settings] ul a")!;
    expect(parse("/todos", new URL(firstLink.href).search)).toEqual({
      name: "todos",
      id: "other-assistant:lark-open-0",
      manager: "other-assistant",
    });
  });
});
