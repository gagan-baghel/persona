// @vitest-environment jsdom
// Only a Codex opened with no first message (lib/codex-waiting.ts) gets Codex's placeholder and waiting note. An
// assistant conversation also waits for its first message (a prepared segment after a compaction or a model
// switch): its composer keeps the assistant's own placeholder, never "First message to Codex".
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Session } from "../../lib/types";
import { FakeSocket, SyncHub, type SyncCase } from "./sync/fake-hub";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (q: string) => ({ matches: /pointer: *fine|hover: *hover/.test(q), addEventListener() {}, removeEventListener() {} });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
});

vi.mock("../../lib/panel", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/panel")>(), usePanel: () => null }));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null }));
vi.mock("../assistant/AssistantChat", () => ({
  AssistantFace: () => null,
  CompactionStrip: () => null,
  useAssistantMenu: () => ({ items: [], dialogs: null }),
}));
vi.mock("../assistant/Readiness", () => ({
  useReadinessGate: () => ({ readiness: null, step: null, blocked: undefined, dialog: null, help() {}, confirm() {} }),
  ReadinessCard: () => null,
  ChatOnlyNote: () => null,
  FailureCard: () => null,
}));
vi.mock("../assistant/Tasks", () => ({
  DayLine: () => null,
  FeedLineView: () => null,
  QuickResultCard: () => null,
  RouteChip: () => null,
  AssistantActionBar: () => null,
}));

const store = await import("../../lib/store");
const { setToken } = await import("../../lib/api");
const { t } = await import("../../i18n");
const { ChatView } = await import("../shell/chat/ChatView");
const { resetStalePullsForTests } = await import("./useTranscript");
const { loadPages } = await import("../../lib/lazy-page");
await loadPages();
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const MID = "m1";
const SID = "s1";

function makeCase(session: Partial<Session>, assistant: boolean): SyncCase {
  return {
    name: "first_message_placeholder",
    description: "",
    chat: { machine_id: MID, session_id: SID, assistant },
    devices: ["a"],
    start: {
      hub: {
        history: "h1",
        lines: [],
        to_seq: 0,
        interactions: [],
        session: { state: "idle", status: "idle", ...session },
        event_stream: "e1",
        event_seq: 0,
      },
    },
    steps: [],
    end: {},
  };
}

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date", "requestAnimationFrame", "cancelAnimationFrame"] });
  vi.setSystemTime(new Date("2026-01-02T03:05:00Z"));
  vi.stubGlobal("WebSocket", FakeSocket);
  localStorage.clear();
  setToken("tok");
  host = document.createElement("div");
  document.body.appendChild(host);
});

afterEach(async () => {
  await act(async () => root?.unmount());
  host.remove();
  store.disconnect();
  store.reset();
  resetStalePullsForTests();
  FakeSocket.hub = null;
  vi.unstubAllGlobals();
  vi.useRealTimers();
  localStorage.clear();
});

async function settle(ms = 0) {
  for (let i = 0; i < 4; i++) {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(i === 0 ? ms : 17);
    });
  }
}

async function mount(session: Partial<Session>, assistant: boolean) {
  const hub = new SyncHub(makeCase(session, assistant), "a");
  FakeSocket.hub = hub;
  vi.stubGlobal("fetch", hub.fetch);
  store.connect();
  await settle();
  root = createRoot(host);
  await act(async () => root.render(<ChatView mid={MID} sid={SID} assistant={assistant} />));
  await settle(100);
  // the fake hub's row carries only its state: the listed row brings the rest, as the hub's session list does
  const current = store.getSession(MID, SID)!;
  await act(async () => { hub.push({ type: "sessions", machine_id: MID, sessions: [{ ...current, ...session }] }); });
  await settle(100);
  await act(async () => { await vi.dynamicImportSettled(); });
  expect(store.getSession(MID, SID)?.awaiting_first_message).toBe(true);
}

const placeholder = () => {
  const input = host.querySelector("[data-composer-input]");
  return input?.getAttribute("placeholder") ?? input?.getAttribute("aria-placeholder") ?? "";
};

describe("ChatView first-message placeholder", () => {
  it("keeps the assistant's own placeholder for an assistant conversation awaiting its first message", async () => {
    await mount({ assistant: true, awaiting_first_message: true }, true);

    expect(placeholder()).not.toContain(t("chat-chatview.codex_first_placeholder"));
    expect([t("chat-chatview.ask_placeholder", { name: "Persona" }), t("chat-chatview.reply_placeholder", { name: "Persona" })]).toContain(placeholder());
    expect(host.querySelector('[data-testid="codex-waiting"]')).toBeNull();
  });

  it("says First message to Codex only for a Codex opened with no first message", async () => {
    await mount({ agent: "codex", pane_id: "w1:p2", awaiting_first_message: true }, false);

    expect(placeholder()).toBe(t("chat-chatview.codex_first_placeholder"));
    expect(host.querySelector('[data-testid="codex-waiting"]')).not.toBeNull();
  });
});
