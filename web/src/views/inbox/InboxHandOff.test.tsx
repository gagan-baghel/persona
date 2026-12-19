// @vitest-environment jsdom
// The item's hand-off bar (the 2026-12 quick actions, InboxHandOff.tsx): a chip hands the item off at once behind a toast
// with Undo and View, in the words its manager gave on the item's page (#19151), and the page stays; Undo takes it back
// (typed words go back into the field); an older hub's item keeps this client's words. The page's single keys work
// outside the field and Draft reply opens its own composer. The hub is faked; data made up.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { setToken } from "../../lib/api";
import { handOffSourceKey, rememberHandOff } from "../../lib/handoff-memory";
import type { InboxItem } from "../../lib/inbox";
import { resetTypedAsksForTests } from "../../lib/inbox-handoff";
import { resetManagerChoice, settleRosterDefault } from "../../lib/manager-choice";
import { getState } from "../../lib/store";
import { InboxDetail } from "./InboxDetail";
import { HANDOFF_IMAGES_FEATURE, handOffs } from "./handoff-send";
import { HandOffToasts, InboxHandOffBar } from "./InboxHandOff";
import { resetKBChatsForTests } from "./InboxKBChat";
import { INBOX_DETAIL_TOOLBAR_REGION, INBOX_HANDOFF_IMAGES } from "./inbox-detail-toolbar-placements";
import { getComposerImages, setComposerImages } from "../../lib/composer-images";
import { clearConversationDeletions, rememberConversationDeleted } from "../../lib/conversation-deleted";
import { HANDOFF_PRESETS } from "../../lib/inbox-page";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { uIPlacementID, uIPlacementManagerID, uIPlacementRegionID, uIPlacementRevision, uIPlacementScope } from "../../lib/ui-placements-wire";

const uiHoisted = vi.hoisted(() => ({
  placements: undefined as PublicPlacements | undefined,
  pendingPicker: null as Promise<void> | null,
  openNewAgent: vi.fn(),
  toast: vi.fn(),
}));

vi.mock("../../lib/ui-placements-client", async (original) => ({
  ...(await original<typeof import("../../lib/ui-placements-client")>()),
  usePublicUIPlacements: () => uiHoisted.placements,
}));
vi.mock("../chat/ComposerOverlays", () => ({
  addPickedFiles: async (
    entries: { file: File; preparingId?: string }[],
    _target: unknown,
    hooks: {
      attachPreparing: (id: string, image: { name: string; mime: string; data: string }, original: File) => boolean;
      startPreparing: (file: File) => { id: string } | null;
    },
  ) => {
    if (uiHoisted.pendingPicker) await uiHoisted.pendingPicker;
    for (const entry of entries) {
      const id = entry.preparingId ?? hooks.startPreparing(entry.file)?.id;
      if (id) hooks.attachPreparing(id, { name: entry.file.name, mime: entry.file.type || "image/png", data: btoa(entry.file.name) }, entry.file);
    }
  },
}));
vi.mock("../../lib/image-scale", () => ({ fitPicture: vi.fn() }));
vi.mock("../../lib/new-agent", async (original) => ({
  ...(await original<typeof import("../../lib/new-agent")>()),
  openNewAgent: (...args: unknown[]) => uiHoisted.openNewAgent(...args),
}));
vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: (...args: unknown[]) => uiHoisted.toast(...args),
}));
vi.mock("../../lib/extension-slots", () => ({ useInboxItemPlace: () => undefined }));
vi.mock("../../lib/translate", () => ({ useTranslatePrefs: () => ({ enabled: false }), hubTranslation: () => undefined }));
vi.mock("./ConnectorThread", async (original) => ({ ...(await original<typeof import("./ConnectorThread")>()), ConnectorBody: () => null }));
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const item: InboxItem = {
  id: "gh:o/r#7", source: "github", kind: "mention", account: "gh", account_name: "GitHub", title: "Release notes", preview: "Can you check the dates?",
  count: 1, tier: "action", connector: { thread: "o/r#7", can_reply: true },
  mutes: [{ tag: "repo", value: "example/release", name: "Release" }],
};
const handoff = {
  presets: [
    { id: "summarize", title: "Sum up", ask: "HUB: summarize it" },
    { id: "background", title: "Dig in", ask: "HUB: look into the background" },
    { id: "handle", title: "Do it", ask: "HUB: handle it" },
  ],
  targets: [{ machine_id: "m1", session_id: "s1", title: "Weather app", machine: "Laptop", active_at: "2026-12-01T00:00:00Z" }],
  more: 0,
};

let host: HTMLDivElement;
let root: Root;
let page: Record<string, unknown>;
let overflowPage: Record<string, unknown> | undefined;
let posts: { path: string; body: Record<string, unknown> }[];
let handoffResponse: Promise<void> | undefined;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const chip = (id: string) => host.querySelector<HTMLButtonElement>(`[data-handoff-chip="${id}"]`);
const field = () => host.querySelector<HTMLTextAreaElement>("[data-handoff-field]")!;
const toast = () => host.querySelector<HTMLElement>("[data-handoff-toast]");
const toastButton = (label: string) => [...(toast()?.querySelectorAll("button") ?? [])].find((b) => b.textContent === label)!;
const handOffPosts = () => posts.filter((p) => p.path.endsWith("/handoff"));
const press = (key: string, target: EventTarget = document.body, over: KeyboardEventInit = {}) =>
  act(() => { target.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...over })); });
const typeAsk = (words: string) => act(() => {
  const el = field();
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, words);
  el.dispatchEvent(new Event("input", { bubbles: true }));
});

beforeEach(async () => {
  await initI18n("en");
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  resetManagerChoice();
  settleRosterDefault();
  resetKBChatsForTests();
  resetTypedAsksForTests();
  handOffs.reset();
  uiHoisted.placements = undefined;
  uiHoisted.pendingPicker = null;
  uiHoisted.openNewAgent.mockReset();
  uiHoisted.toast.mockReset();
  clearConversationDeletions();
  setComposerImages("inbox-handoff:gh:o/r#7", []);
  setComposerImages("inbox-handoff:gh:o/r#8", []);
  Object.assign(getState(), { assistant: undefined, features: [] });
  localStorage.clear();
  setToken("synthetic-owner-a");
  page = { ...item, context: "Can you check the dates?", handoff };
  overflowPage = undefined;
  posts = [];
  handoffResponse = undefined;
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const address = new URL(url, "http://hub");
    const path = decodeURIComponent(address.pathname.replace(/^\/api\/v1/, ""));
    const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
    if (path.endsWith("/handoff/queue")) return new Response(null, { status: 404 });
    if (init?.method === "POST") {
      posts.push({ path, body: JSON.parse(String(init.body ?? "{}")) });
      if (path.endsWith("/handoff")) {
        await handoffResponse;
        return json({ session: { machine_id: "server", session_id: "main-1" } });
      }
      return json({});
    }
    if (path === `/inbox/${item.id}`) return json(address.searchParams.has("handoff_conversations") ? overflowPage ?? page : page);
    return json({});
  }));
  history.replaceState(null, "", "/inbox/gh:o%2Fr%237");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  handOffs.reset();
  setComposerImages("inbox-handoff:gh:o/r#7", []);
  setComposerImages("inbox-handoff:gh:o/r#8", []);
  clearConversationDeletions();
  Object.assign(getState(), { features: [], machines: [], sessions: {} });
  vi.useRealTimers();
  vi.unstubAllGlobals();
  resetManagerChoice();
  history.replaceState(null, "", "/");
});

const moreChats = () => act(() => [...document.querySelectorAll("button")].find((b) => b.textContent?.includes(t("inbox-quick.more_conversations")))!.click());

const draw = async () => {
  await act(async () => root.render(<><InboxDetail item={item} loaded /><HandOffToasts /></>));
  // the item's page read
  await act(async () => { await vi.advanceTimersByTimeAsync(50); });
  await flush();
};

describe("the item's hand-off bar", () => {
  it("puts the destination first in the composer and groups only the quick sends", async () => {
    await draw();
    const bar = host.querySelector("[data-handoff-bar]")!;
    const composer = bar.querySelector("[data-handoff-composer]")!;
    const target = composer.querySelector("[data-handoff-target]")!;
    const quick = bar.querySelector(`[role="group"][aria-label="${t("inbox-quick.quick_actions")}"]`)!;
    expect(composer.contains(field())).toBe(true);
    expect(target.getAttribute("aria-haspopup")).toBe("menu");
    expect(target.getAttribute("aria-expanded")).toBe("false");
    expect(target.compareDocumentPosition(field()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(field().compareDocumentPosition(quick) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect([...quick.querySelectorAll("[data-handoff-chip]")]).toEqual([chip("summarize"), chip("background"), chip("handle")]);
    expect(quick.contains(chip("draft"))).toBe(false);
    expect(chip("draft")?.getAttribute("aria-keyshortcuts")).toBe("R");
    typeAsk("Check the dates");
    expect(composer.querySelector(`[aria-label="${t("inbox-inboxdialogs.send")}"]`)).not.toBeNull();
  });

  it("hands off in the manager's words five seconds after a chip, and stays on the page", async () => {
    await draw();
    expect([chip("summarize"), chip("background"), chip("handle")].map((c) => c?.textContent)).toEqual(["Sum up", "Dig in", "Do it"]);
    act(() => chip("background")!.click());
    expect(toast()?.textContent).toContain(t("inbox-quick.handing", { target: t("inbox-quick.target_main"), what: "Dig in" }));
    await act(async () => { await vi.advanceTimersByTimeAsync(4000); });
    expect(handOffPosts()).toEqual([]);
    await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
    await flush();
    expect(handOffPosts()).toHaveLength(1);
    const text = String(handOffPosts()[0].body.text);
    expect(text).toContain("<persona-context");
    expect(text.trim().endsWith("HUB: look into the background")).toBe(true);
    expect(toast()?.getAttribute("data-handoff-toast")).toBe("sent");
    expect(toast()?.textContent).toContain(t("inbox-quick.handed", { target: t("inbox-quick.target_main") }));
    expect(location.pathname).toBe("/inbox/gh:o%2Fr%237");
  });

  it("announces sending with a spinner until the hand-off response arrives", async () => {
    let finish!: () => void;
    handoffResponse = new Promise((resolve) => { finish = resolve; });
    await draw();
    act(() => chip("handle")!.click());
    const spinner = () => toast()?.querySelector('.busy-motion[aria-hidden="true"]') ?? null;
    expect(toast()?.dataset.handoffToast).toBe("queued");
    expect(spinner()).toBeNull();
    await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
    await flush();
    expect(handOffPosts()).toHaveLength(1);
    expect(toast()?.dataset.handoffToast).toBe("sending");
    expect(toast()?.closest('[aria-live="polite"]')).not.toBeNull();
    expect(toast()?.textContent).toBe(t("inbox-quick.sending", { target: t("inbox-quick.target_main") }));
    expect(spinner()).not.toBeNull();
    expect(chip("handle")?.disabled).toBe(true);
    expect(chip("draft")?.disabled).toBe(false);
    await act(async () => { finish(); });
    await flush();
    expect(toast()?.dataset.handoffToast).toBe("sent");
    expect(spinner()).toBeNull();
  });

  it.each([
    ["Command", { metaKey: true }],
    ["Control", { ctrlKey: true }],
  ])("sends with %s+Enter and lets Undo recover the typed words", async (_key, modifier) => {
    await draw();
    typeAsk("Check the dates");
    press("Enter", field(), { ...modifier, isComposing: true });
    expect(toast()).toBeNull();
    press("Enter", field(), modifier);
    expect(field().value).toBe("");
    act(() => toastButton(t("lib-inbox.undo")).click());
    expect(field().value).toBe("Check the dates");
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
    await flush();
    expect(handOffPosts()).toEqual([]);
    expect(toast()).toBeNull();
  });

  it("keeps this client's words for an older hub's item", async () => {
    page = { ...item, context: "Can you check the dates?" };
    await draw();
    expect(chip("background")?.textContent).toBe(t("inbox-quick.preset_background"));
    act(() => chip("background")!.click());
    await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
    await flush();
    expect(String(handOffPosts()[0]?.body.text).trim().endsWith(t("lib-inbox-page.handoff_research"))).toBe(true);
  });

  it("disables unavailable pins and history matches for both click and keyboard", async () => {
    const reasons = ["archived", "stopped", "read_only"];
    const unavailable = reasons.map((reason, i) => ({ machine_id: "studio", session_id: reason, title: "Notes " + i, reason }));
    overflowPage = { ...item, handoff, handoff_unavailable: unavailable };
    Object.assign(getState(), { assistant: { leaders: ["stopped", "archived"] } });
    await draw();
    typeAsk("Keep this");
    const trigger = host.querySelector<HTMLButtonElement>("[data-handoff-target]")!;
    await act(async () => trigger.click());
    await flush();
    const blocked = () => [...document.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]:disabled')];
    expect(blocked().map((b) => b.textContent)).toEqual(["Notes 1Stopped", "Notes 0Archived"]);
    moreChats();
    const input = document.querySelector<HTMLInputElement>("[data-menu-search] input")!;
    act(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "Notes");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(blocked().map((b) => b.textContent)).toEqual(["Notes 1Stopped", "Notes 0Archived", "Notes 2Read-only"]);
    act(() => blocked().forEach((b) => b.click()));
    press("ArrowDown", input);
    press("Enter", input);
    expect(trigger.textContent).toContain("Main chat");
    expect(field().value).toBe("Keep this");
    expect(handOffs.snapshot()).toHaveLength(0);
    expect(posts).toHaveLength(0);
  });

  it("finds resting chats beyond a single live offer, without sending or losing the draft", async () => {
    const chat = (id: string) => ({ machine_id: "studio", session_id: id, title: id, active_at: "2026-12-01T00:00:00Z" });
    const conversations = ["Live", "Recent", "Older", "Pin A", "Pin B", "Lead", "Quiet"].map(chat);
    page = { ...item, handoff: { ...handoff, conversations: [conversations[0]], more_conversations: 0 } };
    overflowPage = { ...item, handoff: { ...handoff, conversations, more_conversations: 0 } };
    const world = getState();
    const previous = { assistant: world.assistant, features: world.features, machines: world.machines, sessions: world.sessions };
    Object.assign(world, { assistant: { machine_id: "studio", leaders: ["Lead"], pinned_conversations: ["Pin B", "Lead", "Missing", "Pin A"].map((conversation_id) => ({ conversation_id, machine_id: "studio" })) }, features: ["assistant_search"],
      machines: [{ id: "m1", online: true, name: "Laptop" }], sessions: { m1: [{ ...handoff.targets[0], status: "idle" }] } });
    const original = vi.mocked(fetch).getMockImplementation()!;
    const search = vi.fn();
    vi.mocked(fetch).mockImplementation(async (input, init) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith("/assistant/search")) {
        search(url.searchParams.get("q"));
        const hits = [{ snippet: "Meet on Tuesday", ranges: [[8, 15]] }];
        return Response.json({ results: [
          { ...chat("Quiet"), hits }, { ...chat("Missing"), hits },
          { ...chat("Older"), machine_id: "elsewhere", hits }, { ...chat("Recent"), archived: true, hits },
        ] });
      }
      return original(input, init);
    });
    try {
      await draw();
      typeAsk("Keep my instructions");
      const trigger = host.querySelector<HTMLButtonElement>("[data-handoff-target]")!;
      const radios = () => [...document.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]')];
      const labels = () => radios().map((el) => el.textContent);
      const path = location.href;
      await act(async () => trigger.click());
      await flush();
      expect(labels().slice(0, 7)).toEqual(["Main chat", "New chat", "Lead", "Pin B", "Pin A", "Live", "Recent"]);
      expect(labels().join(" ")).toContain("Weather app");
      moreChats();
      const input = document.querySelector<HTMLInputElement>("[data-menu-search] input")!;
      const type = (value: string) => act(() => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
        input.dispatchEvent(new Event("input", { bubbles: true }));
      });
      type("olDer");
      expect(labels()).toEqual(["Older"]);
      type("Tuesday");
      await act(async () => { await vi.advanceTimersByTimeAsync(220); });
      expect(search).toHaveBeenCalledExactlyOnceWith("Tuesday");
      expect(labels()).toEqual(["RecentMeet on TuesdayArchived", "QuietMeet on Tuesday"]);
      expect(radios()[0].disabled).toBe(true);
      act(() => radios()[1].click());
      expect(trigger.textContent).toContain("Quiet");
      expect(location.href).toBe(path);
      expect(field().value).toBe("Keep my instructions");
      expect(handOffs.snapshot()).toHaveLength(0);
      expect(posts).toHaveLength(0);
      press("Enter", field(), { ctrlKey: true });
      expect(handOffs.snapshot()[0]?.target).toMatchObject({ kind: "conversation", machine_id: "studio", session_id: "Quiet" });
      act(() => toastButton("Undo").click());
      expect(field().value).toBe("Keep my instructions");
      expect(posts).toHaveLength(0);
    } finally {
      Object.assign(world, previous);
    }
  });

  it("preselects the last conversation even when it is outside the manager's preview", async () => {
    const remembered = { machine_id: "studio", session_id: "notes", title: "Project notes", active_at: "2026-11-30T00:00:00Z" };
    const conversations = [3, 2, 1].map((n) => ({ ...remembered, session_id: `project-${n}`, title: `Project ${n}` }));
    page = { ...item, handoff: { ...handoff, conversations, more_conversations: 1 } };
    overflowPage = { ...item, handoff: { ...handoff, conversations: [...conversations, remembered], more_conversations: 0 } };
    rememberHandOff(handOffSourceKey(item.source, item.mutes)!, "conversation:studio/notes");
    await draw();
    const target = host.querySelector("[data-handoff-target]");
    expect(target?.getAttribute("aria-label")).toBe("Hand to: Project notes");
    expect(target?.textContent).toContain("Last time");
    expect(chip("background")?.disabled).toBe(false);
    expect(host.querySelector('[data-testid="handoff-last-gone"]')).toBeNull();
  });

  it("requires a new choice when the manager omits a remembered conversation", async () => {
    rememberHandOff(handOffSourceKey(item.source, item.mutes)!, "conversation:studio/gone");
    await draw();
    expect(host.querySelector("[data-handoff-target]")?.getAttribute("aria-label")).toBe("Hand to: Choose a destination");
    expect(host.querySelector('[role="alert"]')?.textContent).toBe(t("inbox-quick.conversation_unavailable"));
    expect(chip("background")?.disabled).toBe(true);
  });

  it("offers Draft reply as the manager says", async () => {
    await act(async () => root.render(<InboxDetail item={{ ...item, can_draft: false }} loaded />));
    await flush();
    expect(chip("draft")).toBeNull();
    await act(async () => root.render(<InboxDetail item={{ ...item, id: "gh:o/r#8", connector: { thread: "o/r#8", can_reply: false }, can_draft: true }} loaded />));
    await flush();
    expect(chip("draft")?.textContent).toBe(t("inbox-quick.draft_reply"));
  });
});

describe("the page's single keys", () => {
  it("A focuses the field and Esc returns to shortcuts without clearing what was typed", async () => {
    await draw();
    press("a");
    expect(document.activeElement).toBe(field());
    typeAsk("Check the dates");
    press("b", field());
    press("r", field());
    expect(toast()).toBeNull();
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    press("Escape", field());
    expect(document.activeElement).not.toBe(field());
    expect(field().value).toBe("Check the dates");
    press("b");
    expect(toast()?.getAttribute("data-handoff-toast")).toBe("queued");
    expect(toast()?.textContent).toContain("Dig in");
  });

  it.each(["click", "R"])("opens Draft reply with %s without queuing a hand-off", async (action) => {
    await draw();
    if (action === "click") act(() => chip("draft")!.click());
    else press("r");
    await flush();
    expect(document.querySelector('[role="dialog"] textarea')).not.toBeNull();
    expect(toast()).toBeNull();
    expect(handOffPosts()).toEqual([]);
  });

  it("T opens the due times, Tomorrow among them", async () => {
    await draw();
    press("t");
    const rows = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].map((r) => r.textContent);
    expect(rows).toEqual([t("inbox-inboxlist.todo_hour"), t("inbox-inboxlist.todo_today"), t("inbox-quick.todo_tomorrow"), t("inbox-quick.todo_pick"), t("inbox-quick.todo_none")]);
    // the menu is open: the keys wait
    press("b");
    expect(toast()).toBeNull();
  });
});

function placementsWith(ids: string[]): PublicPlacements {
  const baseline = {
    scope: uIPlacementScope("global"),
    region_id: uIPlacementRegionID(INBOX_DETAIL_TOOLBAR_REGION),
    entries: [INBOX_HANDOFF_IMAGES].map((id) => ({
      id: uIPlacementID(id),
      visibility: "hidden" as const,
      binding: { hosts: ["web"] },
    })),
  };
  const overrides = (["web:regular", "web:compact"] as const).map((scope) => ({
    scope: uIPlacementScope(scope),
    region_id: uIPlacementRegionID(INBOX_DETAIL_TOOLBAR_REGION),
    entries: ids.map((id) => ({ id: uIPlacementID(id), visibility: "pinned" as const, binding: { hosts: ["web"] } })),
  }));
  return {
    layout: {
      owner: { kind: "hub_public", hub_scope: "hub-1", manager_id: uIPlacementManagerID("default") },
      revision: uIPlacementRevision("rev-1"),
      baseline: [baseline],
      overrides,
    },
    recommendation: { digest: "d1", baseline: [baseline] },
  };
}

describe("hand-off bar images", () => {
  let nextUrl = 0;
  let revoked: string[];

  beforeEach(() => {
    nextUrl = 0;
    revoked = [];
    vi.spyOn(URL, "createObjectURL").mockImplementation(() => `blob:handoff-${++nextUrl}`);
    vi.spyOn(URL, "revokeObjectURL").mockImplementation((u) => { revoked.push(u); });
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  const makeFile = (name: string) => new File(["png"], name, { type: "image/png" });
  const attachBtn = () => host.querySelector<HTMLButtonElement>("[data-handoff-attach]");
  const fileInput = () => host.querySelector<HTMLInputElement>("[data-handoff-file-input]")!;
  const imageSendBtn = () => host.querySelector<HTMLButtonElement>("[data-handoff-image-send]");
  const trayImgs = () => [...host.querySelectorAll<HTMLImageElement>("[data-handoff-composer] img")];

  const pickFiles = async (files: File[]) => {
    const input = fileInput();
    Object.defineProperty(input, "files", { value: files, configurable: true });
    await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
    await flush();
  };

  it("gates both attach and image-only send buttons on inbox_handoff_images and core/inbox.handoff-images", async () => {
    uiHoisted.placements = placementsWith([INBOX_HANDOFF_IMAGES]);
    await draw();
    expect(attachBtn()).toBeNull();
    expect(imageSendBtn()).toBeNull();

    getState().features = [HANDOFF_IMAGES_FEATURE];
    uiHoisted.placements = undefined;
    await draw();
    expect(attachBtn()).toBeNull();
    expect(imageSendBtn()).toBeNull();

    uiHoisted.placements = placementsWith([INBOX_HANDOFF_IMAGES]);
    await draw();
    expect(attachBtn()?.getAttribute("data-ui-placement")).toBe(INBOX_HANDOFF_IMAGES);
    expect(imageSendBtn()).toBeNull();
    await pickFiles([makeFile("a.png")]);
    expect(trayImgs()).toHaveLength(1);
    expect(imageSendBtn()?.getAttribute("data-ui-placement")).toBe(INBOX_HANDOFF_IMAGES);

    // Pasting while a hand-off is actively sending must not swallow the paste event.
    let finish!: () => void;
    handoffResponse = new Promise((resolve) => { finish = resolve; });
    act(() => imageSendBtn()!.click());
    await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
    await flush();
    const pasteWhileSending = new Event("paste", { bubbles: true, cancelable: true }) as ClipboardEvent;
    Object.defineProperty(pasteWhileSending, "clipboardData", { value: { files: [makeFile("b.png")], items: [] } });
    act(() => { field().dispatchEvent(pasteWhileSending); });
    expect(pasteWhileSending.defaultPrevented).toBe(false);
    await act(async () => { finish(); });
    await flush();
  });

  it("supports file picker, paste, drop, Undo without revoking blob URL early, and image-only send", async () => {
    getState().features = [HANDOFF_IMAGES_FEATURE];
    uiHoisted.placements = placementsWith([INBOX_HANDOFF_IMAGES]);
    await draw();

    await pickFiles([makeFile("pick.png")]);
    const pasteEv = new Event("paste", { bubbles: true, cancelable: true }) as ClipboardEvent;
    Object.defineProperty(pasteEv, "clipboardData", { value: { files: [makeFile("paste.png")], items: [] } });
    await act(async () => { field().dispatchEvent(pasteEv); });
    await flush();

    const composer = host.querySelector<HTMLElement>("[data-handoff-composer]")!;
    const dropEv = new Event("drop", { bubbles: true, cancelable: true }) as DragEvent;
    Object.defineProperty(dropEv, "dataTransfer", { value: { files: [makeFile("drop.png")], types: ["Files"] } });
    await act(async () => { composer.dispatchEvent(dropEv); });
    await flush();
    expect(trayImgs()).toHaveLength(3);

    const readyUrls = getComposerImages("inbox-handoff:gh:o/r#7").map((a) => a.url);
    revoked.length = 0;

    // Send image-only via Cmd+Enter, then Undo must restore without revoking ready blob URLs.
    press("Enter", field(), { metaKey: true });
    expect(trayImgs()).toHaveLength(0);
    expect(toast()?.textContent).toContain(t("inbox-quick.images_label_other", { count: 3 }));
    expect(revoked.filter((u) => readyUrls.includes(u))).toEqual([]);

    act(() => toastButton(t("lib-inbox.undo")).click());
    expect(trayImgs()).toHaveLength(3);
    expect(revoked.filter((u) => readyUrls.includes(u))).toEqual([]);

    // Preset chip does NOT attach staged images.
    act(() => chip("background")!.click());
    await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
    await flush();
    expect(handOffPosts()).toHaveLength(1);
    expect(handOffPosts()[0].body.images).toBeUndefined();
    expect(trayImgs()).toHaveLength(3);

    // Click image-only send button and let it deliver.
    act(() => imageSendBtn()!.click());
    await act(async () => { await vi.advanceTimersByTimeAsync(5000); });
    await flush();
    expect(handOffPosts()).toHaveLength(2);
    expect(handOffPosts()[1].body.images).toEqual([
      { mime: "image/png", data: btoa("pick.png") },
      { mime: "image/png", data: btoa("paste.png") },
      { mime: "image/png", data: btoa("drop.png") },
    ]);
    expect(String(handOffPosts()[1].body.text)).not.toContain(HANDOFF_PRESETS[0]);
    expect(revoked.filter((u) => readyUrls.includes(u))).toEqual(readyUrls);
  });

  it("isolates drafts per item, resets dragging without unmounting, and ignores matching conversation deletions", async () => {
    getState().features = [HANDOFF_IMAGES_FEATURE];
    uiHoisted.placements = placementsWith([INBOX_HANDOFF_IMAGES]);
    const itemB: InboxItem = { ...item, id: "gh:o/r#8", title: "Other" };
    const ref = { current: null as HTMLTextAreaElement | null };

    await act(async () => root.render(<InboxHandOffBar item={item} page={undefined} handOff field={ref} />));
    await pickFiles([makeFile("only-a.png")]);
    expect(trayImgs()).toHaveLength(1);

    const composer = host.querySelector<HTMLElement>("[data-handoff-composer]")!;
    const dragOver = new Event("dragover", { bubbles: true, cancelable: true }) as DragEvent;
    Object.defineProperty(dragOver, "dataTransfer", { value: { types: ["Files"] } });
    act(() => { composer.dispatchEvent(dragOver); });
    expect(composer.className).toContain("bg-accent-tint");

    // Re-render in place (no unmount) with itemB.
    await act(async () => root.render(<InboxHandOffBar item={itemB} page={undefined} handOff field={ref} />));
    expect(trayImgs()).toHaveLength(0);
    expect(host.querySelector<HTMLElement>("[data-handoff-composer]")!.className).not.toContain("bg-accent-tint");

    // Deleting conversation gh:o/r#7 must NOT clear inbox-handoff:gh:o/r#7.
    act(() => rememberConversationDeleted("gh:o", "r#7"));
    await act(async () => root.render(<InboxHandOffBar item={item} page={undefined} handOff field={ref} />));
    expect(trayImgs()).toHaveLength(1);
  });

  it("disables send and toasts preparing_images while scaling, and clears images only on newAgent onStarted", async () => {
    getState().features = [HANDOFF_IMAGES_FEATURE];
    getState().machines = [{ id: "m1", name: "Laptop", online: true } as never];
    uiHoisted.placements = placementsWith([INBOX_HANDOFF_IMAGES]);
    let release!: () => void;
    uiHoisted.pendingPicker = new Promise<void>((r) => { release = r; });

    await draw();
    await pickFiles([makeFile("slow.png")]);
    expect(imageSendBtn()?.disabled).toBe(true);
    press("Enter", field(), { metaKey: true });
    expect(uiHoisted.toast).toHaveBeenCalledWith(t("chat-comments.preparing_images"), "info");

    uiHoisted.pendingPicker = null;
    release();
    await flush();
    expect(imageSendBtn()?.disabled).toBe(false);

    // Trigger New agent from destination menu: images stay until onStarted runs.
    const trigger = host.querySelector<HTMLButtonElement>("[data-handoff-target]")!;
    await act(async () => trigger.click());
    await flush();
    const newAgentBtn = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].find((b) => b.textContent?.includes(t("inbox-inboxdialogs.target_new_agent")))!;
    await act(async () => newAgentBtn.click());
    await flush();
    expect(uiHoisted.openNewAgent).toHaveBeenCalledOnce();
    const preset = uiHoisted.openNewAgent.mock.calls[0][0] as { images?: unknown; onStarted: (s: unknown) => void };
    expect(preset.images).toEqual([{ name: "slow.png", mime: "image/png", data: btoa("slow.png") }]);
    expect(trayImgs()).toHaveLength(1);
    act(() => preset.onStarted({ machine_id: "m1", session_id: "s-new", title: "Fresh", cwd: "/tmp" }));
    expect(trayImgs()).toHaveLength(0);
  });
});
