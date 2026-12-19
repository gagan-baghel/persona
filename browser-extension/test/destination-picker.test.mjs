import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { runInNewContext } from "node:vm";
import "../lib/destination-picker.js";

const { create, filterGroups } = globalThis.PersonaDestinationPicker;
const strings = JSON.parse(readFileSync(new URL("../_locales/en/messages.json", import.meta.url), "utf8"));
const text = (key) => strings[key].message;
const now = Date.now();
const day = 86_400_000;
const old = new Date(now - 9 * day).toISOString();
const fresh = new Date(now - 90_000).toISOString();

function target(label, fields = {}) {
  return {
    label, group: "recent", machineId: "computer", sessionId: label, hubUrl: "https://persona.example.com",
    updatedAt: fresh, status: "idle", ...fields,
  };
}

test("default groups keep old automated chats out of Recent unless active, pinned or selected", () => {
  const archivedRoutine = target("Nightly digest", { automated: true, updatedAt: old, state: "unread" });
  const choices = [
    target("Weekly results", { group: "pinned", automated: true, updatedAt: old }),
    target("Trip plans"),
    target("New routine", { automated: true }),
    archivedRoutine,
    target("Waiting routine", { automated: true, updatedAt: old, state: "needs_you" }),
    target("Running routine", { automated: true, updatedAt: old, status: "working" }),
    target("Build docs", { group: "agents" }),
  ];
  const groups = filterGroups(choices, "", text, "", now);
  assert.deepEqual(groups.map(({ name, items }) => [name, items.map(({ label }) => label)]), [
    ["", ["Main conversation"]], ["Pinned", ["Weekly results"]],
    ["Recent conversations", ["Trip plans", "New routine", "Waiting routine", "Running routine"]],
    ["Active coding agents", ["Build docs"]],
  ]);
  const selected = JSON.stringify([archivedRoutine.hubUrl, archivedRoutine.machineId, archivedRoutine.sessionId]);
  assert.ok(filterGroups(choices, "", text, selected, now).flatMap((group) => group.items).includes(archivedRoutine));
});

test("search matches a case-insensitive substring of a title, group, computer or space, including old routines", () => {
  const choices = [
    target("Nightly digest", { automated: true, updatedAt: old, machineName: "Studio PC" }),
    target("Read notes", { group: "pinned" }),
    target("Build docs", { group: "agents", spaceName: "Website Review" }),
  ];
  const matches = (query) => filterGroups(choices, query, text, "", now).flatMap((s) => s.items.map((row) => row.label));
  assert.deepEqual(matches("  gHTLy DI  "), ["Nightly digest"]);
  assert.deepEqual(matches("sTuDiO"), ["Nightly digest"]);
  assert.deepEqual(matches("SITE RE"), ["Build docs"]);
  assert.deepEqual(matches("CODE"), []);
  assert.deepEqual(matches("coding"), ["Build docs"]);
  assert.deepEqual(matches("PIN"), ["Read notes"]);
  assert.deepEqual(matches("scheduled"), ["Nightly digest"]);
  assert.deepEqual(matches("main"), ["Main conversation"]);
});

// The unit suite runs in Node without a browser dependency. Give the component the DOM
// methods it uses so the tests exercise the actual renderer, focus and event handlers.
class Element {
  constructor(doc, tag) {
    this.doc = doc;
    this.tag = tag;
    this.children = [];
    this.attributes = new Map();
    this.listeners = new Map();
    this.style = { setProperty() {} };
    this.value = "";
  }

  append(...nodes) {
    for (const node of nodes.flatMap((child) => child.tag === "fragment" ? child.children : [child])) {
      node.parent = this;
      this.children.push(node);
    }
  }

  replaceChildren(...nodes) {
    for (const child of this.children) child.parent = null;
    this.children = [];
    this.append(...nodes);
  }

  setAttribute(key, value) { this.attributes.set(key, value); }
  getAttribute(key) { return this.attributes.get(key) ?? null; }
  removeAttribute(key) { this.attributes.delete(key); }
  addEventListener(type, listener) { this.listeners.set(type, listener); }
  contains(node) { return this === node || this.children.some((child) => child.contains(node)); }
  getBoundingClientRect() { return { left: 12, top: 50, bottom: 84, width: 260 }; }
  scrollIntoView() { this.scrolled = true; }

  focus() {
    const previous = this.doc.activeElement;
    this.doc.activeElement = this;
    if (previous !== this) previous?.fire("focusout", { relatedTarget: this });
  }

  fire(type, fields = {}) {
    const event = {
      target: this,
      isTrusted: true,
      preventDefault() { this.defaultPrevented = true; },
      stopPropagation() { this.stopped = true; },
      ...fields,
    };
    for (let node = this; node && !event.stopped; node = node.parent) node.listeners.get(type)?.(event);
    return event;
  }
}

function fixture(options) {
  const doc = {
    createElement: (tag) => new Element(doc, tag),
    createDocumentFragment: () => new Element(doc, "fragment"),
    documentElement: { clientHeight: 600 },
    defaultView: new EventTarget(),
  };
  const picker = create({ doc, text, locale: "en", ...options });
  function findAll(predicate, root = picker.section) {
    return [root, ...root.children.flatMap((child) => findAll(() => true, child))].filter(predicate);
  }
  const byRole = (role) => findAll((el) => el.getAttribute("role") === role);
  const byClass = (cls) => findAll((el) => el.className.split(" ").includes(cls))[0];
  return { ...picker, doc, byRole, byClass, trigger: byClass("destination-trigger"), search: byRole("combobox")[0] };
}

const reply = (targets) => ({ ok: true, targets });

test("combobox renders grouped options, accessible hints, a status dot and relative time", async () => {
  const pinned = target("Design review", { group: "pinned", machineName: "Studio PC", spaceName: "Projects", status: "working" });
  const ui = fixture({ loadTargets: () => reply([pinned]), selected: pinned });
  ui.trigger.fire("click");
  assert.equal(ui.doc.activeElement, ui.search);
  assert.equal(ui.search.getAttribute("aria-expanded"), "true");
  assert.equal(ui.search.getAttribute("aria-controls"), ui.byRole("listbox")[0].id);
  await Promise.resolve();
  assert.equal(ui.byRole("group")[0].getAttribute("aria-label"), "Pinned");
  const [main, choice] = ui.byRole("option");
  assert.equal(main.getAttribute("aria-label"), "Main conversation");
  assert.equal(choice.getAttribute("aria-selected"), "true");
  assert.match(choice.getAttribute("aria-label"), /Design review, Projects · Studio PC, Working, .*ago/);
  assert.equal(ui.byClass("destination-dot").getAttribute("data-state"), "working");
  assert.equal(ui.byClass("destination-time").dateTime, fresh);
  assert.equal(ui.byClass("destination-time").textContent, "1m ago");
  assert.equal(ui.byClass("destination-clear").hidden, true);

  ui.search.value = "does not exist";
  ui.search.fire("input");
  assert.equal(ui.byRole("option").length, 0);
  assert.equal(ui.byClass("destination-feedback").textContent, "No conversations found");
  ui.byClass("destination-clear").focus();
  ui.byClass("destination-clear").fire("click");
  assert.equal(ui.doc.activeElement, ui.search);
  assert.equal(ui.search.value, "");
  assert.equal(ui.byRole("option").length, 2);
});

test("keyboard moves through options, cancels with Escape and ignores IME Enter and synthetic gestures", async () => {
  const design = target("Design review");
  const selected = [];
  const ui = fixture({
    loadTargets: () => reply([design]),
    onSelect: (choice) => { selected.push(choice); return { ok: true, target: choice }; },
  });
  const key = (name, extra = {}) => ui.search.fire("keydown", { key: name, ...extra });
  ui.trigger.fire("click", { isTrusted: false });
  assert.equal(ui.trigger.getAttribute("aria-expanded"), "false");
  ui.trigger.fire("keydown", { key: "ArrowDown" });
  await Promise.resolve();
  const [main, choice] = ui.byRole("option");
  assert.equal(ui.search.getAttribute("aria-activedescendant"), main.id);
  key("ArrowDown");
  assert.equal(ui.search.getAttribute("aria-activedescendant"), choice.id);
  assert.equal(choice.scrolled, true);
  key("ArrowUp");
  assert.equal(ui.search.getAttribute("aria-activedescendant"), main.id);
  key("ArrowDown");
  assert.equal(key("Enter", { isComposing: true }).defaultPrevented, undefined);
  key("Enter", { keyCode: 229 });
  key("Escape", { isComposing: true });
  key("Enter", { isTrusted: false });
  choice.fire("click", { isTrusted: false });
  assert.deepEqual(selected, []);
  assert.equal(ui.trigger.getAttribute("aria-expanded"), "true");
  key("Enter");
  await Promise.resolve();
  assert.deepEqual(selected, [design]);
  assert.equal(ui.doc.activeElement, ui.trigger);
  assert.equal(ui.trigger.title, "Design review");
  ui.trigger.fire("click");
  assert.equal(key("Escape").defaultPrevented, true);
  assert.equal(ui.doc.activeElement, ui.trigger);
  assert.equal(ui.trigger.getAttribute("aria-expanded"), "false");
  assert.deepEqual(selected, [design]);
});

test("each opening refreshes, an older response cannot replace a newer one, and a missing selection stays visible", async () => {
  const missing = target("Notes from last week");
  const newChat = target("New conversation");
  const pending = [];
  const ui = fixture({ selected: missing, loadTargets: () => new Promise((resolve) => pending.push(resolve)) });

  ui.trigger.fire("click");
  ui.search.fire("keydown", { key: "Escape" });
  ui.trigger.fire("click");
  assert.equal(pending.length, 2);
  pending[1](reply([newChat]));
  await Promise.resolve();
  pending[0](reply([missing]));
  await Promise.resolve();
  assert.equal(ui.trigger.title, missing.label);
  assert.deepEqual(ui.byRole("option").map((el) => el.getAttribute("aria-label").split(",")[0]), ["Main conversation", newChat.label]);
  assert.ok(ui.byRole("option").every((el) => el.getAttribute("aria-selected") === "false"));

  ui.search.fire("keydown", { key: "Escape" });
  ui.trigger.fire("click");
  const updated = { ...missing, label: "Renamed notes" };
  pending[2](reply([updated, newChat]));
  await Promise.resolve();
  assert.equal(ui.trigger.title, updated.label);
  assert.match(ui.byRole("option").find((el) => el.getAttribute("aria-selected") === "true").getAttribute("aria-label"), /^Renamed notes/);
  ui.dispose();
  assert.equal(ui.trigger.getAttribute("aria-expanded"), "false");
});

test("mounted draft and editor pickers reflect choices from an editor and from the toolbar popup", async () => {
  const launch = target("Launch notes");
  const research = target("Research notes");
  const sender = { id: "fixture-extension" };
  let receive;
  const page = {
    document: {},
    addEventListener() {},
    PersonaDestinationPicker: { create: fixture },
    chrome: {
      i18n: { getMessage: text, getUILanguage: () => "en" },
      runtime: {
        id: sender.id,
        sendMessage: async () => reply([launch, research]),
        onMessage: { addListener(handler) { receive = handler; } },
      },
    },
  };
  runInNewContext(readFileSync(new URL("../lib/draft-queue.js", import.meta.url), "utf8"), page);
  const bar = page.PersonaDrafts.destinationControl();
  const editor = page.PersonaDrafts.destinationControl();

  editor.trigger.fire("click");
  await new Promise(setImmediate);
  editor.byRole("option").find((node) => node.getAttribute("aria-label").startsWith(launch.label)).fire("click");
  await new Promise(setImmediate);
  assert.equal(page.PersonaDrafts.destination(), launch);
  assert.equal(editor.trigger.title, launch.label);
  assert.equal(bar.trigger.title, launch.label);

  let pageKey;
  receive({ type: "persona.getDestination" }, sender, (result) => { pageKey = result.pageKey; });
  for (const [selection, label] of [[research, research.label], [null, "Main conversation"]]) {
    receive({ type: "persona.setDestination", pageKey, target: selection }, sender, (result) => assert.equal(result.ok, true));
    assert.equal(page.PersonaDrafts.destination(), selection);
    assert.equal(bar.trigger.title, label);
    assert.equal(editor.trigger.title, label);
  }
});

test("popup and isolated content scripts package the same picker and tokens", () => {
  const read = (name) => readFileSync(new URL(`../${name}`, import.meta.url), "utf8");
  const manifest = JSON.parse(read("manifest.json"));
  const runtime = JSON.parse(read("runtime-files.json"));
  const scripts = manifest.content_scripts[0].js;
  for (const path of ["lib/extension-theme.js", "lib/destination-picker.js"]) {
    assert.ok(runtime.includes(path));
    assert.ok(scripts.includes(path) && scripts.indexOf(path) < scripts.indexOf("lib/draft-queue.js"));
    assert.ok(read("popup.js").includes(`import "./${path}";`));
  }
  const queue = read("lib/draft-queue.js");
  assert.match(queue, /attachShadow\(\{ mode: "closed" \}\)/);
  assert.doesNotMatch(queue, /\b(Canvas|CanvasText|GrayText|Highlight|HighlightText)\b/);
});
