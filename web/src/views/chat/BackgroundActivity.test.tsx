// @vitest-environment jsdom
// Background activity holds exactly the rounds the main chat folds away. With push grading on, a finished relay round
// whose reply is substantive stays on the main screen unless the owner opted in to folding routine relay replies
// (`assistant.fold_routine_relay_replies`); the drawer must read that same switch so an opted-in folded reply is never
// lost from both places. Every fixture is fictional.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item } from "../../lib/types";
import { initI18n } from "../../i18n";

await initI18n("en");

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (q: string) => ({ matches: q.includes("pointer: fine"), addEventListener() {}, removeEventListener() {} });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
});

const transcript = vi.hoisted(() => ({
  items: [] as Item[],
  loading: false,
  firstRead: true,
  error: "",
  hasMore: false,
  loadingEarlier: false,
  reload: () => {},
  loadEarlier: () => Promise.resolve(undefined),
  expandFold: () => {},
}));
vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));

import { getState, reset, setPushGrading } from "../../lib/store";
const { default: BackgroundActivity } = await import("./BackgroundActivity");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const MID = "mac";
const SID = "main-chat";
const at = (s: number) => new Date(Date.parse("2026-11-01T10:00:00Z") + s * 1000).toISOString();
const relayText = "<persona-context kind=\"context\" title=\"来自对话「Release desk」\" url=\"\">\n" + // i18n-ignore: canonical relay template
  "这条消息不是用户本人发的，是 Persona 的另一段对话（side-1）用 conversation_send 发来的，第 1 跳（最多 3 跳）。\n" + // i18n-ignore: canonical relay template
  "按里面说的做。要把结果告诉那段对话就用 conversation_send 发回 side-1；只是确认收到就不要回，免得两段对话来回发。\n" + // i18n-ignore: canonical relay template
  "</persona-context>\nThe fictional release checks finished.";
const items: Item[] = [
  { id: "r1#0", seq: 1, ts: at(1), role: "user", kind: "text", text: relayText, source: { kind: "conversation", conversation_id: "side-1", title: "Release desk" } },
  { id: "a1#0", seq: 2, ts: at(2), role: "assistant", kind: "text", text: "Build 42 passed every fictional check." },
  { id: "u2#0", seq: 3, ts: at(9), role: "user", kind: "text", text: "A separate real request", client_msg_id: "c3" },
  { id: "a2#0", seq: 4, ts: at(10), role: "assistant", kind: "text", text: "Done." },
];

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  reset();
  vi.stubGlobal("fetch", vi.fn(() => Promise.resolve(new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } }))));
  transcript.items = items;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

async function drawer(foldRoutineRelayReplies: boolean | undefined, main = SID) {
  getState().assistant = { machine_id: MID, main, conversations: [], ...(foldRoutineRelayReplies === undefined ? {} : { fold_routine_relay_replies: foldRoutineRelayReplies }) };
  setPushGrading(true);
  await act(async () => { root.render(<BackgroundActivity open onClose={() => {}} mid={MID} sid={SID} />); });
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
  return [...document.querySelectorAll("[data-background-activity] > section[data-background-round]")];
}

describe("Background activity and the routine relay reply switch", () => {
  it("holds the relay round the main chat folds when the owner opted in", async () => {
    const rounds = await drawer(true);
    expect(rounds).toHaveLength(1);
    expect(rounds[0].textContent).toContain("Release desk");
  });

  it("leaves a substantive relay reply to the main chat when the switch is off or absent", async () => {
    expect(await drawer(false)).toHaveLength(0);
    act(() => root.render(<></>));
    expect(await drawer(undefined)).toHaveLength(0);
  });

  it("reads the switch only for the main conversation, as the main chat does", async () => {
    expect(await drawer(true, "another-main")).toHaveLength(0);
  });
});
