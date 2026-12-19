// @vitest-environment jsdom
// Rename and Rename space submit on Enter: a fast second Enter while the first request is out must not send it again
// (a session rename reaches the agent's pane as a typed /rename prompt, so a second POST types it twice).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { setToken } from "../../lib/api";
import { refreshAgentsDisplay, resetAgentsDisplay } from "../../lib/agents-display";
import type { Session } from "../../lib/types";
import { RenameDialog, RenameSpaceDialog } from "./SessionMenuDialogs";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
type Request = { url: string; init: RequestInit; resolve: (value: Response) => void };
let requests: Request[];
let host: HTMLDivElement;
let root: Root;
const closed = vi.fn();
const session = { machine_id: "m", session_id: "s", title: "Old name", space_id: "sp", space_name: "Old space", status: "idle" } as Session;

const posts = (path: string) => requests.filter((r) => r.init.method === "POST" && r.url.endsWith(path));
const reply = (r: Request, status: number, value: unknown) => act(async () => {
  r.resolve(new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } }));
});
const type = (value: string) => act(() => {
  const input = document.querySelector<HTMLInputElement>("[role=dialog] input")!;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
});
// Enter in a field submits its form; each press is its own browser task, so each gets its own act
const enter = () => act(() => document.querySelector<HTMLFormElement>("[role=dialog] form")!.requestSubmit());

beforeEach(async () => {
  await initI18n("en");
  setToken("synthetic-owner-a");
  resetAgentsDisplay();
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

describe("RenameDialog", () => {
  it("sends one rename for a fast double Enter", async () => {
    await act(async () => root.render(<RenameDialog session={session} open onClose={closed} />));
    await type("New name");
    await enter();
    await enter();
    expect(posts("/sessions/m/s/rename")).toHaveLength(1);
    expect(JSON.parse(String(posts("/sessions/m/s/rename")[0].init.body))).toEqual({ title: "New name" });
    await reply(posts("/sessions/m/s/rename")[0], 200, {});
    expect(closed).toHaveBeenCalledTimes(1);
  });

  it("renames a runtime's session by its title alone, without the herdr / Claude hint (#6294)", async () => {
    const runtime = { ...session, source_kind: "runtime", agent: "opencode", capabilities: { read: true, send: true, rename: true } } as Session;
    await act(async () => root.render(<RenameDialog session={runtime} open onClose={closed} />));
    expect(document.querySelectorAll("[role=dialog] input")).toHaveLength(1);
    expect(document.querySelector("[role=dialog]")!.textContent).not.toContain("herdr");
    await type("New name");
    await enter();
    expect(JSON.parse(String(posts("/sessions/m/s/rename")[0].init.body))).toEqual({ title: "New name" });
  });

  it("keeps a plain sync hint for a Claude Agent without a terminal tab", async () => {
    await act(async () => root.render(<RenameDialog session={session} open onClose={closed} />));
    const text = document.querySelector("[role=dialog]")!.textContent || "";
    expect(text).toContain("Also updates the Claude Code session name.");
    expect(text).not.toContain("/rename");
    expect(text).not.toContain("herdr");
  });

  it("opens on the title when slot_name is blank but a title exists, even with the tab preference on (finding 2)", async () => {
    vi.stubGlobal("fetch", vi.fn(async (url: string) =>
      String(url).endsWith("/agents/display-settings")
        ? Response.json({ configured: true, show_botmux: true, use_herdr_tab_name: true })
        : Response.json({})));
    await act(async () => { await refreshAgentsDisplay(); });
    const edge = { ...session, agent: "claude", slot_id: "tab-1", slot_name: "", title: "A real title" } as Session;
    await act(async () => root.render(<RenameDialog session={edge} open onClose={closed} />));
    const input = document.querySelector<HTMLInputElement>("[role=dialog] input")!;
    expect(input.value).toBe("A real title");
  });

  it("opens on the displayed title for an Orca session whose tab and title differ, with the tab preference on (finding 2)", async () => {
    vi.stubGlobal("fetch", vi.fn(async (url: string) =>
      String(url).endsWith("/agents/display-settings")
        ? Response.json({ configured: true, show_botmux: true, use_herdr_tab_name: true })
        : Response.json({})));
    await act(async () => { await refreshAgentsDisplay(); });
    const orca = {
      ...session, agent: "opencode", source_kind: "runtime", space_kind: "orca",
      slot_id: "tab-wt", slot_name: "Orca tab label", title: "Displayed conversation title",
      capabilities: { read: true, send: true, rename: true },
    } as Session;
    await act(async () => root.render(<RenameDialog session={orca} open onClose={closed} />));
    const input = document.querySelector<HTMLInputElement>("[role=dialog] input")!;
    expect(input.value).toBe("Displayed conversation title");
  });

  it("shows one Name field that syncs the herdr tab and the Claude session together (G15)", async () => {
    const agent = { ...session, agent: "claude", slot_id: "tab-1", slot_name: "list-persona-hub-files", title: "list-persona-hub-files" } as Session;
    await act(async () => root.render(<RenameDialog session={agent} open onClose={closed} />));
    const dialog = document.querySelector("[role=dialog]")!;
    expect(dialog.querySelectorAll("input")).toHaveLength(1);
    expect([...dialog.querySelectorAll("label")].map((label) => label.textContent)).toEqual(["Name"]);
    // the old two-field wording and engine/CLI internals are gone from the default path
    expect(dialog.textContent).not.toContain("herdr tab name");
    expect(dialog.textContent).not.toContain("/rename");
    expect(dialog.textContent).toContain("Keeps the Agent's tab and session name in sync");
    await type("整理测试目录文件");
    await enter();
    expect(JSON.parse(String(posts("/sessions/m/s/rename")[0].init.body))).toEqual({
      tab_name: "整理测试目录文件",
      title: "整理测试目录文件",
    });
  });

  it("shows just the Name field and sends just the tab name for a Gemini terminal", async () => {
    const terminal = { ...session, agent: "gemini", slot_id: "tab", slot_name: "Old tab" };
    await act(async () => root.render(<RenameDialog session={terminal} open onClose={closed} />));
    const dialog = document.querySelector("[role=dialog]")!;
    expect([...dialog.querySelectorAll("label")].map((label) => label.textContent)).toEqual(["Name"]);
    expect(dialog.textContent).toContain("Only changes the tab name.");
    await type("New tab");
    await enter();
    expect(JSON.parse(String(posts("/sessions/m/s/rename")[0].init.body))).toEqual({ tab_name: "New tab" });
  });

  it("shows no rename dialog for a Gemini terminal without a tab", async () => {
    await act(async () => root.render(<RenameDialog session={{ ...session, agent: "gemini" }} open onClose={closed} />));
    expect(document.querySelector("[role=dialog]")).toBeNull();
  });

  it("sends again once a failed rename has come back", async () => {
    await act(async () => root.render(<RenameDialog session={session} open onClose={closed} />));
    await type("New name");
    await enter();
    await reply(posts("/sessions/m/s/rename")[0], 500, { error: "offline" });
    await enter();
    expect(posts("/sessions/m/s/rename")).toHaveLength(2);
    expect(closed).not.toHaveBeenCalled();
  });
});

describe("RenameSpaceDialog", () => {
  it("sends one rename for a fast double Enter", async () => {
    await act(async () => root.render(<RenameSpaceDialog session={session} open onClose={closed} />));
    await type("New space");
    await enter();
    await enter();
    expect(posts("/machines/m/spaces/sp/rename")).toHaveLength(1);
    expect(JSON.parse(String(posts("/machines/m/spaces/sp/rename")[0].init.body))).toEqual({ name: "New space" });
    await reply(posts("/machines/m/spaces/sp/rename")[0], 200, {});
    expect(closed).toHaveBeenCalledTimes(1);
  });
  it("renames a Paseo space by its project, without herdr's hint", async () => {
    const paseo = { ...session, source_kind: "runtime", space_kind: "paseo", space_id: "prj_0000000000000001", workspace_id: "wks_0000000000000001" } as Session;
    await act(async () => root.render(<RenameSpaceDialog session={paseo} open onClose={closed} />));
    expect(document.querySelector("[role=dialog]")?.textContent).not.toContain("herdr");
    await type("New project");
    await enter();
    expect(posts("/machines/m/spaces/prj_0000000000000001/rename")).toHaveLength(1);
  });
  it("never opens for the computer's home space (My terminals): its node keeps it by its label", async () => {
    const home = { ...session, space_name: "Persona ~/", space_role: "home" } as Session;
    await act(async () => root.render(<RenameSpaceDialog session={home} open onClose={closed} />));
    expect(document.querySelector("[role=dialog]")).toBeNull();
    expect(requests).toHaveLength(0);
  });
});
