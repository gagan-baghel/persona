// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { currentLanguage } from "../i18n";
import { sessionPath, setToken } from "../lib/api";
import { PAGE, startEarlyReads } from "../lib/early-reads";
import { feedCacheScope, writeFeedCache } from "../lib/feed-cache";
import { resetManagerChoice } from "../lib/manager-choice";
import { initialRosterRead, loadRoster, resetRoster, rosterMain, type ManagerList } from "../lib/managers";
import { getState, refreshAssistant, reset } from "../lib/store";
import { useTranscript, type TranscriptCache } from "./chat/useTranscript";
import { PersonaAssistant } from "./shell/overlays/PersonaAssistant";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
vi.hoisted(() => {
  Object.assign(globalThis, {
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } },
  });
});
vi.mock("./shell/chat/ChatView", () => ({
  ChatView: function TranscriptProbe({ mid, sid, mainCache }: { mid: string; sid: string; mainCache?: TranscriptCache }) {
    useTranscript(mid, sid, { cache: mainCache });
    return <div data-chat={`${mid}/${sid}`} />;
  },
}));
vi.mock("../lib/managers", { spy: true });
vi.mock("./assistant/Persona", async (load) => ({
  ...await load<typeof import("./assistant/Persona")>(), usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null,
}));
vi.mock("./assistant/Readiness", () => ({
  useReadinessGate: () => ({ readiness: null }), ReadinessCard: () => null, ChatOnlyNote: () => null, FailureCard: () => null,
}));

let host: HTMLDivElement;
let root: Root;
let answerRoster: (roster: ManagerList) => void;
let answerAssistant: (response: Response) => void;
const render = (sid?: string) => act(() => root.render(<PersonaAssistant sid={sid} onToggleSidebar={() => {}} />));
const chat = () => host.querySelector("[data-chat]");

async function deliverRoster(online = true) {
  await act(async () => {
    const reading = initialRosterRead() ?? loadRoster();
    answerRoster({
      default: "assistant",
      managers: [{ id: "assistant", name: "Persona", online, main: "hinted-chat", main_machine_id: "hinted-node" }],
    });
    await reading;
  });
}

beforeEach(() => {
  history.replaceState(null, "", "/");
  localStorage.clear();
  localStorage.setItem("persona.language", currentLanguage());
  resetRoster();
  resetManagerChoice();
  reset();
  setToken("test-credential");
  vi.mocked(rosterMain).mockClear();
  const roster = new Promise<ManagerList>((resolve) => { answerRoster = resolve; });
  const assistant = new Promise<Response>((resolve) => { answerAssistant = resolve; });
  vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL) => {
    if (input === "/api/v1/managers") return roster.then((data) => Response.json(data));
    if (input === "/api/v1/assistant") return assistant;
    return new Promise<Response>(() => {});
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetRoster();
  resetManagerChoice();
  vi.unstubAllGlobals();
});

it("mounts the hinted main as soon as the roster arrives on a cold start", async () => {
  const reading = refreshAssistant();
  render();
  expect(chat()).toBeNull();

  await deliverRoster();

  expect(getState().assistant).toBeNull();
  expect(chat()?.getAttribute("data-chat")).toBe("hinted-node/hinted-chat");

  await act(async () => {
    answerAssistant(Response.json({ machine_id: "hinted-node", main: "hinted-chat", conversations: [] }));
    await reading;
  });
});

it("keeps the roster's first items read when the early assistant later confirms the same chat", async () => {
  const path = `/api/v1${sessionPath("hinted-node", "hinted-chat")}/items?${PAGE}`;
  const itemsReads = () => vi.mocked(fetch).mock.calls.filter(([url]) => url === path);
  startEarlyReads();
  const reading = refreshAssistant();
  render();
  expect(itemsReads()).toHaveLength(0);

  await deliverRoster();
  expect(chat()?.getAttribute("data-chat")).toBe("hinted-node/hinted-chat");
  expect(itemsReads()).toHaveLength(1);

  await act(async () => {
    answerAssistant(Response.json({ machine_id: "hinted-node", main: "hinted-chat", conversations: [] }));
    await reading;
  });
  expect(getState().assistant?.main).toBe("hinted-chat");
  expect(vi.mocked(fetch).mock.calls.filter(([url]) => url === "/api/v1/assistant")).toHaveLength(1);
  expect(itemsReads()).toHaveLength(1);
});

it("keeps a conversation link loading when only the main hint is available", async () => {
  render("other-chat");
  await deliverRoster();

  expect(chat()).toBeNull();
  expect(host.querySelector('[role="status"]')).not.toBeNull();
});

it("remounts the chat when the assistant response names a different main", async () => {
  const reading = refreshAssistant();
  render();
  await deliverRoster();
  const hintedChat = chat();
  expect(hintedChat?.getAttribute("data-chat")).toBe("hinted-node/hinted-chat");

  await act(async () => {
    answerAssistant(Response.json({ machine_id: "default-node", main: "current-chat", main_machine_id: "current-node", conversations: [] }));
    await reading;
  });

  expect(chat()).not.toBe(hintedChat);
  expect(chat()?.getAttribute("data-chat")).toBe("current-node/current-chat");
});

it("shows the starter when the assistant response has no main", async () => {
  const reading = refreshAssistant();
  render();
  await deliverRoster();
  expect(chat()?.getAttribute("data-chat")).toBe("hinted-node/hinted-chat");

  await act(async () => {
    answerAssistant(Response.json({ machine_id: "default-node", conversations: [] }));
    await reading;
  });
  await act(async () => vi.dynamicImportSettled());

  expect(chat()).toBeNull();
  expect(host.querySelector("[data-new-conversation]")).not.toBeNull();
});

it("keeps a conflicting feed cache and skips the roster hint", async () => {
  writeFeedCache(feedCacheScope()!, {
    machineID: "cached-node", sessionID: "cached-chat", hasMore: true,
    items: [{ id: "one", seq: 1, role: "user", kind: "text", text: "Last visit" }],
  });
  render();
  await deliverRoster();

  expect(chat()?.getAttribute("data-chat")).toBe("cached-node/cached-chat");
  expect(rosterMain).not.toHaveBeenCalled();
});

it("does not mount a chat from an offline roster row", async () => {
  render();
  await deliverRoster(false);

  expect(chat()).toBeNull();
});
