// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { jobAgeSeconds, ResourceCard, ResourcesPanel, type ResourceStatus } from "./ResourcesPanel";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root;
let host: HTMLDivElement;
beforeEach(async () => { await initI18n("en"); host = document.createElement("div"); document.body.append(host); root = createRoot(host); });
afterEach(() => { act(() => root.unmount()); host.remove(); vi.unstubAllGlobals(); });
const resource: ResourceStatus = {
  id: "ci.example", capacity: 3, mirror: { machine: "computer-a", target: "runner.example.com" },
  mirror_state: { unknown: true, observed_at: "2026-11-22T10:00:00Z", queue: { slots: 3, running: [{ ticket: "one", project: "example", commit: "a".repeat(40), groups: ["web"], started_at: "2026-11-22T09:59:00Z" }], waiting: [{ ticket: "two", project: "example", commit: "a".repeat(40), groups: ["web"], position: 1, duplicate_of: "one" }] } },
  leases: [{ id: "lease-one", state: "granted", holder: { label: "Example build", machine: "computer-a" }, joiners: ["session-two"] }],
};
const configured: ResourceStatus = {
  ...resource,
  mirror: { ...resource.mirror, port: 2222, identity: "ci-key", future_mirror: { keep: true } },
  repositories: { website: "https://git.example.com/website.git" },
  future_option: { keep: ["yes", 2] },
};
interface FetchCall { url: string; method: string; rawBody?: string; body?: { resources: Record<string, unknown>[] } }
const tick = () => new Promise((resolve) => setTimeout(resolve, 0));
async function renderRegistry(rows: ResourceStatus[]) {
  const calls: FetchCall[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const rawBody = typeof init?.body === "string" ? init.body : undefined;
    calls.push({ url: String(input), method: init?.method ?? "GET", rawBody, body: rawBody ? JSON.parse(rawBody) : undefined });
    return new Response(JSON.stringify({ resources: rows }), { headers: { "Content-Type": "application/json" } });
  }));
  await act(async () => { root.render(<ResourcesPanel />); await tick(); });
  return calls;
}
function button(text: string) {
  const found = [...host.querySelectorAll("button")].find((item) => item.textContent === text);
  if (!found) throw new Error(`Missing button: ${text}`);
  return found as HTMLButtonElement;
}
function openEditor() { act(() => button("Configure runners").click()); }
function field(label: string, index = 0) {
  const labels = [...host.querySelectorAll("label")].filter((item) => item.textContent === label);
  const id = labels[index]?.getAttribute("for");
  const input = id ? document.getElementById(id) : null;
  if (!(input instanceof HTMLInputElement)) throw new Error(`Missing field: ${label} ${index}`);
  return input;
}
function setField(label: string, value: string, index = 0) {
  const input = field(label, index);
  const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  act(() => { set.call(input, value); input.dispatchEvent(new Event("input", { bubbles: true })); });
}
/** The raw JSON is a fold that mounts its editor when it opens: reading the editor opens it first. */
function rawEditor() {
  const header = host.querySelector<HTMLButtonElement>("[data-testid=resources-advanced] > button[aria-expanded]");
  if (header?.getAttribute("aria-expanded") === "false") act(() => header.click());
  const input = host.querySelector("[data-testid=resources-raw-json]");
  if (!(input instanceof HTMLTextAreaElement)) throw new Error("Missing raw JSON editor");
  return input;
}
function setRaw(value: string) {
  const input = rawEditor();
  const set = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
  act(() => { set.call(input, value); input.dispatchEvent(new Event("input", { bubbles: true })); });
}
const rawHeader = () => host.querySelector<HTMLButtonElement>("[data-testid=resources-advanced] > button[aria-expanded]")!;
function openRaw() {
  act(() => rawHeader().click());
  expect(rawHeader().getAttribute("aria-expanded")).toBe("true");
}
it("retains stale tickets and shows duplicate and joined results", () => {
  act(() => root.render(<ResourceCard resource={resource} now={Date.parse("2026-11-22T10:01:00Z")} />));
  expect(host.textContent).toContain("Mirror is stale: 60 seconds");
  expect(host.textContent).toContain("Same result as one");
  expect(host.textContent).toContain("1 more waiting for this result");
  expect(host.querySelectorAll("tbody tr")).toHaveLength(2);
});
it("loads the registry and keeps configuration behind an explicit action", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ resources: [] }), { headers: { "Content-Type": "application/json" } })));
  await act(async () => { root.render(<ResourcesPanel />); await new Promise((resolve) => setTimeout(resolve, 0)); });
  expect(host.textContent).toContain("No shared runners are registered.");
  expect(host.querySelector("textarea")).toBeNull();
  act(() => (host.querySelector("button") as HTMLButtonElement).click());
  expect(rawEditor().value).toBe("[]");
});
it.each(["en", "zh-Hans", "ja"])("renders the unknown state in %s", async (language) => {
  await initI18n(language);
  act(() => root.render(<ResourceCard resource={{ ...resource, mirror_state: { unknown: true, observed_at: "0001-01-01T00:00:00Z" } }} now={Date.now()} />));
  expect(host.textContent).not.toContain("resources.");
  expect(host.querySelector("[role=status]")).not.toBeNull();
});
it("keeps separate legacy rows whose ticket and commit are empty", () => {
  const legacy: ResourceStatus = { ...resource, mirror_state: { unknown: false, observed_at: "2026-11-22T10:00:00Z", queue: { slots: 3, running: [
    { ticket: "", run: "example-legacy-one", slot: 1, project: "example", commit: "", groups: ["web"] },
    { ticket: "", run: "example-legacy-two", slot: 2, project: "example", commit: "", groups: ["web"] },
  ], waiting: [] } } };
  act(() => root.render(<ResourceCard resource={legacy} now={Date.parse("2026-11-22T10:00:05Z")} />));
  expect(host.querySelectorAll("tbody tr")).toHaveLength(2);
  expect(host.textContent).toContain("example-legacy-one");
  expect(host.textContent).toContain("example-legacy-two");
  expect(host.textContent).not.toContain("Same result as");
});

it("uses a running job start when the wire includes a zero enqueue time", () => {
  expect(jobAgeSeconds({ ticket: "one", project: "example", commit: "", groups: ["web"], enqueued_at: "0001-01-01T00:00:00Z", started_at: "2026-11-22T10:00:00Z" }, Date.parse("2026-11-22T10:01:00Z"))).toBe(60);
  expect(jobAgeSeconds({ ticket: "one", project: "example", commit: "", groups: ["web"] }, Date.now())).toBeNull();
});

it("shows structured fields by default with raw JSON collapsed", async () => {
  await renderRegistry([configured]);
  openEditor();
  expect(field("Name").value).toBe("ci.example");
  expect(field("Capacity").value).toBe("3");
  expect(field("Computer").value).toBe("computer-a");
  expect(field("Target address").value).toBe("runner.example.com");
  expect(field("Port (optional)").value).toBe("2222");
  expect(field("Project name").value).toBe("website");
  expect(field("Git URL").value).toBe("https://git.example.com/website.git");
  expect(rawHeader().getAttribute("aria-expanded")).toBe("false");
  expect(rawEditor().value).toContain('"future_option"');
});

it("adds, edits, and removes runners and repository links while syncing JSON", async () => {
  await renderRegistry([]);
  openEditor();
  expect(rawEditor().value).toBe("[]");
  act(() => button("Add runner").click());
  setField("Name", "new.runner");
  setField("Capacity", "2");
  setField("Computer", "computer-b");
  setField("Target address", "runner-b.example.com");
  act(() => button("Add repository").click());
  setField("Project name", "website");
  setField("Git URL", "https://git.example.com/new.git");
  expect(JSON.parse(rawEditor().value)).toEqual([{ id: "new.runner", capacity: 2, mirror: { machine: "computer-b", target: "runner-b.example.com" }, repositories: { website: "https://git.example.com/new.git" } }]);
  act(() => (host.querySelector("button[aria-label='Delete repository 1 from runner 1']") as HTMLButtonElement).click());
  expect(JSON.parse(rawEditor().value)[0].repositories).toEqual({});
  act(() => (host.querySelector("button[aria-label='Delete runner 1']") as HTMLButtonElement).click());
  expect(rawEditor().value).toBe("[]");
  expect(button("Save").disabled).toBe(false);
});

it("keeps unknown fields and the original PUT contract when saving a structured edit", async () => {
  const calls = await renderRegistry([configured]);
  openEditor();
  setField("Capacity", "4");
  await act(async () => { button("Save").click(); await tick(); await tick(); });
  const put = calls.find((call) => call.method === "PUT");
  expect(put?.url).toContain("/api/v1/resources");
  expect(put?.body).toEqual({ resources: [{
    id: "ci.example",
    capacity: 4,
    mirror: { machine: "computer-a", target: "runner.example.com", port: 2222, identity: "ci-key", future_mirror: { keep: true } },
    repositories: { website: "https://git.example.com/website.git" },
    future_option: { keep: ["yes", 2] },
  }] });
  expect(put?.body?.resources[0]).not.toHaveProperty("mirror_state");
  expect(put?.body?.resources[0]).not.toHaveProperty("leases");
  expect(host.querySelector("[data-testid=resources-form]")).toBeNull();
});

it("synchronizes valid raw JSON both ways and blocks syntax and structure errors", async () => {
  await renderRegistry([configured]);
  openEditor();
  openRaw();
  setField("Capacity", "5");
  expect(JSON.parse(rawEditor().value)[0].capacity).toBe(5);
  const changed = JSON.parse(rawEditor().value);
  changed[0].id = "raw.runner";
  changed[0].capacity = 6;
  setRaw(JSON.stringify(changed, null, 2));
  expect(field("Name").value).toBe("raw.runner");
  expect(field("Capacity").value).toBe("6");
  expect(button("Save").disabled).toBe(false);
  setRaw('[{"id":');
  expect(host.textContent).toContain("The form has not been overwritten.");
  expect(field("Name").value).toBe("raw.runner");
  expect(field("Name").closest("fieldset")?.disabled).toBe(true);
  expect(button("Save").disabled).toBe(true);
  changed[0].capacity = 65;
  setRaw(JSON.stringify(changed));
  expect(host.textContent).toContain("Capacity must be a whole number from 1 to 64.");
  expect(field("Capacity").value).toBe("6");
  expect(button("Save").disabled).toBe(true);
  changed[0].id = "fixed.runner";
  changed[0].capacity = 7;
  setRaw(JSON.stringify(changed));
  expect(field("Name").value).toBe("fixed.runner");
  expect(field("Capacity").value).toBe("7");
  expect(field("Name").closest("fieldset")?.disabled).toBe(false);
  expect(button("Save").disabled).toBe(false);
});

it("shows field-level errors for invalid IDs, capacities, ports, and duplicate projects", async () => {
  await renderRegistry([resource]);
  openEditor();
  setField("Name", "bad..id");
  expect(host.textContent).toContain("Do not use '..'.");
  expect(button("Save").disabled).toBe(true);
  setField("Name", "ci.example");
  setField("Capacity", "65");
  expect(host.textContent).toContain("from 1 to 64");
  setField("Capacity", "3");
  setField("Port (optional)", "1.5");
  expect(host.textContent).toContain("Port must be a whole number");
  setField("Port (optional)", "-");
  expect(button("Save").disabled).toBe(true);
  expect(JSON.parse(rawEditor().value)[0].mirror.port).toBe("-");
  setField("Port (optional)", "");
  expect(button("Save").disabled).toBe(false);
  expect(JSON.parse(rawEditor().value)[0].mirror).not.toHaveProperty("port");
  setField("Port (optional)", "9007199254740993");
  expect(button("Save").disabled).toBe(true);
  setField("Port (optional)", "22");
  act(() => button("Add repository").click());
  setField("Project name", "same");
  act(() => button("Add repository").click());
  setField("Project name", "same", 1);
  expect(host.textContent).toContain("Each project name can appear only once.");
  expect(button("Save").disabled).toBe(true);
  expect(rawEditor().readOnly).toBe(true);
  setField("Capacity", "4");
  expect(JSON.parse(rawEditor().value)[0].capacity).toBe(3);
  const stale = JSON.parse(rawEditor().value);
  stale[0].capacity = 99;
  setRaw(JSON.stringify(stale));
  expect(field("Capacity").value).toBe("4");
  expect(button("Save").disabled).toBe(true);
  act(() => (host.querySelector("button[aria-label='Delete repository 2 from runner 1']") as HTMLButtonElement).click());
  expect(rawEditor().readOnly).toBe(false);
  expect(JSON.parse(rawEditor().value)[0].capacity).toBe(4);
  expect(button("Save").disabled).toBe(false);
});

it("does not move a focused delete control to the next runner or repository", async () => {
  await renderRegistry([configured]);
  openEditor();
  act(() => button("Add runner").click());
  const removeRunner = host.querySelector("button[aria-label='Delete runner 1']") as HTMLButtonElement;
  act(() => { removeRunner.focus(); removeRunner.click(); });
  expect(document.activeElement?.closest("[data-testid^='resource-entry']")).toBeNull();
  act(() => button("Add repository").click());
  act(() => button("Add repository").click());
  const removeRepository = host.querySelector("button[aria-label='Delete repository 1 from runner 1']") as HTMLButtonElement;
  act(() => { removeRepository.focus(); removeRepository.click(); });
  expect(document.activeElement?.closest("[data-testid^='resource-entry']")).toBeNull();
});

it("reopens the editor from the latest resources on every Configure action", async () => {
  await renderRegistry([configured]);
  openEditor();
  setField("Capacity", "4");
  openEditor();
  expect(field("Capacity").value).toBe("3");
  expect(JSON.parse(rawEditor().value)[0].capacity).toBe(3);
});

it("accepts legacy null optional fields and saves their normalized absence", async () => {
  const calls = await renderRegistry([resource]);
  openEditor();
  openRaw();
  setRaw('[{"id":"ci.example","capacity":1,"mirror":{"machine":"computer-a","target":"runner.example.com","port":null,"identity":null},"repositories":null}]');
  expect(button("Save").disabled).toBe(false);
  expect(field("Port (optional)").value).toBe("");
  expect(field("Key file path (optional)").value).toBe("");
  await act(async () => { button("Save").click(); await tick(); await tick(); });
  expect(calls.find((call) => call.method === "PUT")?.body).toEqual({ resources: [{ id: "ci.example", capacity: 1, mirror: { machine: "computer-a", target: "runner.example.com" } }] });
});

it.each([false, true])("preserves unknown raw number tokens when structured edit is %s", async (edit) => {
  const calls = await renderRegistry([resource]);
  openEditor();
  openRaw();
  setRaw('[{"id":"ci.example","capacity":3,"mirror":{"machine":"computer-a","target":"runner.example.com","sequence":1e400},"sequence":9007199254740993}]');
  expect(button("Save").disabled).toBe(false);
  if (edit) {
    setField("Capacity", "4");
    expect(rawEditor().value).toContain('"sequence": 9007199254740993');
    expect(rawEditor().value).toContain('"sequence": 1e400');
  }
  await act(async () => { button("Save").click(); await tick(); await tick(); });
  const body = calls.find((call) => call.method === "PUT")?.rawBody;
  expect(body).toContain('"sequence":9007199254740993');
  expect(body).toContain('"sequence":1e400');
  expect(body).not.toContain("9007199254740992");
  expect(body).not.toContain('"sequence":null');
});

it.each(["en", "zh-Hans", "ja"])("renders every structured editor string in %s", async (language) => {
  await initI18n(language);
  await renderRegistry([configured]);
  act(() => (host.querySelector("button") as HTMLButtonElement).click());
  expect(host.querySelector("[data-testid=resources-form]")?.textContent).not.toContain("resources.");
  expect(host.querySelector("[data-testid=resources-form]")?.textContent).not.toContain("undefined");
});
