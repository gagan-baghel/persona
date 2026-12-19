import type { Page } from "@playwright/test";
import type { PanesResponse } from "../../../src/lib/terminals";
import { AGENT_SESSION, MACHINE, MAIN_SESSION, type OpenAppFn, type OpenAppOptions } from "./mock-hub";

export const RENDERER_KEY = "persona.terminal.webgl";
export const FIRST_PANE = "pane:w1:p1";
export const READY_TEXT = "Terminal fixture ready";
const HIDE_CURSOR = "\x1b[?25l";

const paneID = (number: number): string => `pane:w1:p${number}`;
const tabID = (number: number): string => `w1:t${number}`;
const encode = (text: string): string => Buffer.from(text).toString("base64");

export function terminalPath(mode: "shell" | "pane" | "full", mid: string = MACHINE.id, sid = FIRST_PANE): string {
  return `/${mode === "shell" ? "shell" : "terminal"}/${mid}/${encodeURIComponent(sid)}`;
}

/** Changes the route within the document so the real page keeps its existing terminal components. */
export async function routeTerminal(page: Page, path: string): Promise<void> {
  await page.evaluate((next) => {
    history.pushState(null, "", next);
    dispatchEvent(new PopStateEvent("popstate"));
  }, path);
}

type WireMessage = Record<string, unknown>;
type Send = (message: WireMessage) => void;

interface OpenTerminalOptions {
  mode?: "shell" | "pane" | "full";
  renderer?: "standard" | "webgl";
  theme?: OpenAppOptions["theme"];
  storage?: OpenAppOptions["storage"];
  path?: string;
  frame?: string | ((sid: string) => string);
  terminalCount?: number;
  machines?: number;
}

export async function openTerminal(openApp: OpenAppFn, {
  mode = "pane", renderer, theme, storage, path = terminalPath(mode), frame = READY_TEXT, terminalCount = 2, machines = 1,
}: OpenTerminalOptions = {}) {
  const shelf = Array.from({ length: machines }, (_, index) => index === 0 ? MACHINE : {
    ...MACHINE, id: `demo-${index + 1}`, name: `Demo Mac ${index + 1}`,
  });
  const agent = { ...AGENT_SESSION, capabilities: { ...AGENT_SESSION.capabilities, terminal: true } };
  const tabs = new Map(shelf.map(({ id }) => [id, Array.from({ length: terminalCount }, (_, index) => index + 1)]));
  const messages: WireMessage[] = [];
  const streams = new Map<string, { seq: number; send: Send }>();
  const fullViews = new Map<string, { mid: string; sid: string; send: Send }>();
  let current: { mid: string; sid: string } = { mid: MACHINE.id, sid: FIRST_PANE };

  const contents = (sid: string) => `${HIDE_CURSOR}${typeof frame === "function" ? frame(sid) : frame}`;
  const singleFrame = (send: Send, mid: string, sid: string, seq: number, data: string, full = false, cols = 0, rows = 0) => send({
    type: "terminal", machine_id: mid, session_id: sid, epoch: `mock/${mid}/${sid}`, seq, full, cols, rows, data: encode(data),
  });
  const fullFrame = (send: Send, id: string, data: string) => send({ type: "herdr_data", id, data: encode(data) });

  const page = await openApp({
    theme, path,
    features: ["terminal_stream", "terminal_control", "terminal_panes", ...(mode === "shell" ? ["pane_home_space"] : []),
      ...(mode === "full" ? ["herdr_client", "herdr_focus"] : [])],
    storage: {
      "persona.terminal.defaultMode": mode === "full" ? "full" : "pane",
      "persona.terminal.fullHint": "1",
      "persona.terminal.cursorBlink": "0",
      ...(renderer && { [RENDERER_KEY]: renderer === "webgl" ? "1" : "0" }),
      ...storage,
    },
    apiOverride(apiPath, request): unknown {
      if (apiPath === "/machines") return { machines: shelf };
      if (apiPath === "/sessions") return { sessions: [MAIN_SESSION, agent] };
      if (apiPath === `/sessions/${agent.machine_id}/${agent.session_id}`) return { session: agent };
      const match = /^\/machines\/([^/]+)\/panes$/.exec(apiPath);
      if (!match) return undefined;
      const numbers = tabs.get(decodeURIComponent(match[1]!));
      if (!numbers) return undefined;
      if (request.method() === "POST") {
        const next = (numbers.at(-1) ?? 0) + 1;
        numbers.push(next);
        return { terminal: paneID(next), pane: `w1:p${next}`, tab_id: tabID(next) };
      }
      return {
        hosts: [{
          kind: "herdr", stream: true, control: true, new_tab: true,
          abilities: { home_space: mode === "shell" },
          workspaces: [{ id: "w1", label: "Demo workspace", role: mode === "shell" ? "home" : undefined }],
          tabs: numbers.map((number) => ({ id: tabID(number), workspace_id: "w1", label: `Shell ${number}`, number })),
          panes: numbers.map((number) => ({
            pane: `w1:p${number}`, terminal: paneID(number), tab_id: tabID(number), workspace_id: "w1", foreground: "sh",
          })),
        }],
      } satisfies PanesResponse;
    },
    onSocketMessage(message, send) {
      const { type, id, session_id: sid, machine_id: mid, cols, rows } = message;
      messages.push(message);
      if (type === "terminal_subscribe" && typeof sid === "string" && typeof mid === "string") {
        const key = `${mid}/${sid}`;
        const seq = (streams.get(key)?.seq ?? 0) + 1;
        current = { mid, sid };
        streams.set(key, { seq, send });
        if (message.control) send({ type: "terminal_control", machine_id: mid, session_id: sid, state: "active" });
        const grid = message.control as { cols?: number; rows?: number } | undefined;
        singleFrame(send, mid, sid, seq, contents(sid), true, grid?.cols, grid?.rows);
      } else if (type === "herdr_open" && typeof id === "string" && typeof sid === "string" && typeof mid === "string") {
        current = { mid, sid };
        fullViews.set(id, { ...current, send });
        send({ type: "herdr_state", id, cols, rows });
        fullFrame(send, id, contents(sid));
      } else if (type === "herdr_focus" && typeof id === "string" && typeof sid === "string") {
        const view = fullViews.get(id);
        if (view) {
          view.sid = sid;
          current = { mid: view.mid, sid };
        }
      } else if (type === "herdr_close" && typeof id === "string") {
        fullViews.delete(id);
      }
    },
  });
  return {
    page,
    hub: {
      messages,
      write(text: string, { mid = current.mid, sid = current.sid }: { mid?: string; sid?: string } = {}) {
        const stream = streams.get(`${mid}/${sid}`);
        const full = [...fullViews].find(([, view]) => view.mid === mid && view.sid === sid);
        if (full) fullFrame(full[1].send, full[0], text);
        else if (stream) singleFrame(stream.send, mid, sid, ++stream.seq, text);
        else throw new Error(`No terminal stream for ${mid}/${sid}`);
      },
    },
  };
}
