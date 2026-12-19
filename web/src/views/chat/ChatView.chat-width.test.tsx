// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Item, Session } from "../../lib/types";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID, uIPlacementManagerID, uIPlacementRegionID, uIPlacementRevision, uIPlacementScope,
  type UIPlacementBucket, type UIPlacementVisibility,
} from "../../lib/ui-placements-wire";
import { openAgentMore } from "../../test/agent-menu";
import { CONVERSATION_CHAT_WIDTH, CONVERSATION_HEADER_REGION, chatWidthControl } from "./conversation-header-placements";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (query: string) => ({
    media: query,
    matches: /pointer: *fine|hover: *hover/.test(query),
    onchange: null,
    addListener() {},
    removeListener() {},
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent: () => false,
  });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
});

const captured = vi.hoisted(() => ({
  placements: undefined as PublicPlacements | undefined,
  session: { machine_id: "hub", session_id: "c1", title: "Conversation", cwd: "/code", status: "idle", state: "idle" } as Session,
}));
vi.mock("../../lib/ui-placements-client", async (original) => ({
  ...(await original<typeof import("../../lib/ui-placements-client")>()),
  usePublicUIPlacements: () => captured.placements,
}));
// One transcript object for every render, as the hook keeps one.
const transcript = vi.hoisted(() => ({ items: [] as Item[], loading: false, firstRead: true, error: "", hasMore: false, streaming: "", streamEnded: false, streamEndedThrough: undefined as number | undefined }));
vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));
vi.mock("../../lib/store", async (importOriginal) => {
  const store = await importOriginal<typeof import("../../lib/store")>();
  return {
    ...store,
    getSession: () => captured.session,
    useStore: <T,>(select: (s: ReturnType<typeof store.getState>) => T) => select({ ...store.getState(), sessions: { hub: [captured.session] } }),
  };
});
vi.mock("../../lib/panel", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/panel")>()),
  usePanel: () => null,
}));
vi.mock("../../lib/router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/router")>()),
  useRoute: () => ({ name: "session", mid: "hub", id: "c1" }),
}));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }) }));

const { ChatView, Header } = await import("../shell/chat/ChatView");
const { initI18n, t } = await import("../../i18n");
const { CHAT_WIDTH_KEY, CHAT_COMPOSER_WIDTH_KEY } = await import("../../ui/look");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
};

beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
  captured.placements = undefined;
  captured.session = { machine_id: "hub", session_id: "c1", title: "Conversation", cwd: "/code", status: "idle", state: "idle" };
  vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } })));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  localStorage.clear();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

it("reads the transcript and the dock through the preset's width tokens", async () => {
  await act(async () => root.render(<ChatView mid="hub" sid="c1" />));
  await flush();
  const content = host.querySelector<HTMLElement>("[data-chat-content]")!;
  const dock = host.querySelector<HTMLElement>("[data-chat-dock]")!;
  for (const element of [content, dock]) {
    expect(element.className).toContain("w-full");
    expect(element.className).toContain("mx-auto");
  }
  expect(content.className).toContain("max-w-(--chat-stream-max)");
  expect(dock.className).toContain("max-w-(--chat-composer-max)");
  // A live call's cover keeps the dock narrower than any preset, at 680px.
  const css = readFileSync(resolve(import.meta.dirname, "../../styles.css"), "utf8");
  expect(css).toContain("[data-chat-call]:has(> [data-chat-stage-cover]:not(:empty)) [data-chat-dock] { position: relative; z-index: 21; max-width: 680px; }");
});

function placements(visibility: UIPlacementVisibility | "unadopted", limit = 4): PublicPlacements {
  const id = uIPlacementID(CONVERSATION_CHAT_WIDTH);
  const region = { scope: uIPlacementScope("web:regular"), region_id: uIPlacementRegionID(CONVERSATION_HEADER_REGION) };
  const baseline: UIPlacementBucket[] = [{ ...region, limit, entries: [{ id, visibility: "hidden", binding: { hosts: ["web"] } }] }];
  return {
    layout: {
      owner: { kind: "hub_public", hub_scope: "test", manager_id: uIPlacementManagerID("carrier") },
      revision: uIPlacementRevision("accepted"),
      baseline: visibility === "unadopted" ? [] : baseline,
      overrides: visibility === "unadopted" || visibility === "hidden" ? [] : [{ ...region, entries: [{ id, visibility }] }],
    },
    recommendation: { digest: "recommended", baseline },
  };
}

const toggle = () => host.querySelector<HTMLButtonElement>('[data-testid="chat-width-toggle"]');

async function renderHeader(width = 1024) {
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(width);
  await act(async () => root.render(<Header session={captured.session} title="Conversation" machineName="Hub" siblings={[]} onInterrupt={() => {}} />));
  await flush();
}

async function widthMenuItem() {
  act(() => host.querySelector<HTMLButtonElement>(`[aria-label="${t("chat-chatview.more_actions")}"]`)!.click());
  await flush();
  const menu = openAgentMore();
  return [...menu.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((row) => row.textContent?.startsWith("Chat width"));
}

it.each(["old hub", "unadopted", "hidden", "compact"] as const)("keeps the action out of both header and More: %s", async (scenario) => {
  if (scenario !== "old hub") captured.placements = placements(scenario === "compact" ? "pinned" : scenario);
  if (scenario !== "hidden") {
    localStorage.setItem(CHAT_WIDTH_KEY, "focus");
    localStorage.setItem(CHAT_COMPOSER_WIDTH_KEY, "wide");
  }
  await renderHeader(scenario === "compact" ? 390 : 1024);
  expect(toggle()).toBeNull();
  expect(await widthMenuItem()).toBeUndefined();
  if (scenario !== "hidden") {
    expect(localStorage.getItem(CHAT_WIDTH_KEY)).toBe("focus");
    expect(localStorage.getItem(CHAT_COMPOSER_WIDTH_KEY)).toBe("wide");
  }
});

it.each([["pinned", 4], ["more", 4], ["pinned", 0]] as const)("cycles only chat width via %s with capacity %i", async (visibility, limit) => {
  captured.placements = placements(visibility, limit);
  localStorage.setItem(CHAT_COMPOSER_WIDTH_KEY, "wide");
  await renderHeader();
  await act(async () => { await chatWidthControl.load(); });
  const pinned = visibility === "pinned" && limit > 0;
  for (const [current, next] of [["Comfort", "wide"], ["Wide", "focus"], ["Focus", null]] as const) {
    if (!pinned) expect(toggle()).toBeNull();
    const action = pinned ? toggle() : await widthMenuItem();
    if (pinned) expect(action?.getAttribute("aria-label")).toBe(`Chat width: ${current}. Click to change.`);
    else expect(action?.textContent).toContain(current);
    act(() => action!.click());
    await flush();
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(localStorage.getItem(CHAT_WIDTH_KEY)).toBe(next);
    expect(document.documentElement.dataset.chatWidth).toBe(next ?? undefined);
    expect(localStorage.getItem(CHAT_COMPOSER_WIDTH_KEY)).toBe("wide");
    expect(document.documentElement.dataset.chatComposer).toBe("wide");
  }
});

it("hides a previously pinned shortcut without resetting either local preference", async () => {
  const saved = placements("hidden");
  const [bucket] = saved.layout.baseline;
  const [entry] = bucket.entries!;
  captured.placements = { ...saved, effective: [{ ...bucket, entries: [{ ...entry, visibility: "pinned" }] }] };
  localStorage.setItem(CHAT_WIDTH_KEY, "focus");
  localStorage.setItem(CHAT_COMPOSER_WIDTH_KEY, "wide");
  await renderHeader();
  await act(async () => { await chatWidthControl.load(); });
  expect(toggle()).not.toBeNull();
  captured.placements = { ...saved, effective: [bucket] };
  await renderHeader();
  expect(toggle()).toBeNull();
  expect(await widthMenuItem()).toBeUndefined();
  expect(localStorage.getItem(CHAT_WIDTH_KEY)).toBe("focus");
  expect(localStorage.getItem(CHAT_COMPOSER_WIDTH_KEY)).toBe("wide");
});
