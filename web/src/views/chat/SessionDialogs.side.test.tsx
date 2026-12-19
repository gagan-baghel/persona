// @vitest-environment jsdom
// "Ask on the side…" (#19005): the question goes to …/fork with side, once, with the interface language; the dialog
// shows it is waiting at once, keeps the question when the hub refuses, and opens the new side in its parent's panel.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { setToken } from "../../lib/api";
import { getPanel } from "../../lib/panel";
import type { Session } from "../../lib/types";
import { SideChatDialog } from "./SessionMenuDialogs";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
type Request = { url: string; init: RequestInit; resolve: (value: Response) => void };
let requests: Request[];
let host: HTMLDivElement;
let root: Root;
const closed = vi.fn();
const session = { machine_id: "m", session_id: "s", title: "Release plan", status: "working", agent: "agy" } as Session;

const forks = () => requests.filter((r) => r.init.method === "POST" && r.url.endsWith("/sessions/m/s/fork"));
const reply = (r: Request, status: number, value: unknown) => act(async () => {
  r.resolve(new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } }));
});
const type = (value: string) => act(() => {
  const input = document.querySelector<HTMLTextAreaElement>("[role=dialog] textarea")!;
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
});
const submit = () => act(() => document.querySelector<HTMLFormElement>("[role=dialog] form")!.requestSubmit());

beforeEach(async () => {
  await initI18n("en");
  setToken("synthetic-owner-a");
  closed.mockClear();
  requests = [];
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal("fetch", vi.fn((url: string, init: RequestInit) => new Promise<Response>((resolve) => requests.push({ url, init, resolve }))));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("SideChatDialog", () => {
  it("sends the question once and opens the new side in the parent's Side sessions panel", async () => {
    await act(async () => root.render(<SideChatDialog session={session} open onClose={closed} />));
    await type("  Why Friday?  ");
    await submit();
    await submit();
    expect(forks()).toHaveLength(1);
    const body = JSON.parse(String(forks()[0].init.body));
    expect(body).toMatchObject({ side: true, text: "Why Friday?", lang: "en" });
    expect(typeof body.client_msg_id).toBe("string");
    // waiting is shown at once, before the hub answers
    expect(document.querySelector("[role=dialog] button[aria-busy=true], [role=dialog] button[disabled]")).not.toBeNull();
    await reply(forks()[0], 200, { session_id: "side-1" });
    expect(closed).toHaveBeenCalledTimes(1);
    expect(getPanel()).toMatchObject({ kind: "sides", mid: "m", sid: "s", side: "side-1" });
  });

  it("keeps the question when the hub refuses, to try again", async () => {
    await act(async () => root.render(<SideChatDialog session={session} open onClose={closed} />));
    await type("Why Friday?");
    await submit();
    await reply(forks()[0], 409, { code: "side_unsupported", error: "Persona on this computer is too old for side chats" });
    expect(closed).not.toHaveBeenCalled();
    expect(document.querySelector<HTMLTextAreaElement>("[role=dialog] textarea")!.value).toBe("Why Friday?");
    await submit();
    expect(forks()).toHaveLength(2);
  });

  it("asks nothing for an empty question", async () => {
    await act(async () => root.render(<SideChatDialog session={session} open onClose={closed} />));
    await type("   ");
    await submit();
    expect(forks()).toHaveLength(0);
  });
});
