// UI v18 contract reading, cache guards, and local clipboard copy behavior.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { copyToastMessage, resetPendingClipboardClear, runCopyAction } from "./extension-copy";
import { NATIVE_UI_VERSION, keepView, readKeptView } from "./extension-view-cache";
import { outcome, pushPage, readView, UI_VERSION, uiContext, type UIView } from "./extension-ui";
import { nativeStreamSlots } from "./extension-ui-stream";
import type { UIStreamSnapshot } from "./extension-wire";

const toastMock = vi.hoisted(() => vi.fn());
vi.mock("../ui/atoms", async (original) => ({
  ...(await original<typeof import("../ui/atoms")>()),
  toast: (...args: unknown[]) => toastMock(...args),
}));

describe("UI 18: version advertisement and protocol parsing", () => {
  it("advertises UI v18 consistently for HTTP and native stream views", () => {
    expect(UI_VERSION).toBe(18);
    expect(uiContext().ui_version).toBe(18);
    expect(NATIVE_UI_VERSION).toBe(18);
  });

  it("parses Field.bind on non-secret fields and strips it from secret or invalid keys", () => {
    const view = readView({
      model: { mode: "token" },
      sections: [{
        items: [
          { type: "field", name: "auth_mode", kind: "choice", label: "Auth", bind: "mode", value: "token", choices: [{ value: "token" }, { value: "oauth" }] },
          { type: "field", name: "api_secret", kind: "secret", label: "Secret", bind: "secret_key" },
          { type: "field", name: "proto_bad", kind: "text", label: "Bad", bind: "__proto__" },
          { type: "field", name: "too_long", kind: "text", label: "Long", bind: "a".repeat(65) },
          { type: "field", name: "empty_bind", kind: "text", label: "Empty", bind: "" },
        ],
      }],
    });
    const [valid, secret, proto, longBind, empty] = view.sections[0].items;
    expect(valid.bind).toBe("mode");
    expect(secret.bind).toBeUndefined();
    expect(proto.bind).toBeUndefined();
    expect(longBind.bind).toBeUndefined();
    expect(empty.bind).toBeUndefined();
  });

  it("keeps Action.values expressions beside literal values without changing legacy action shapes", () => {
    const dynamic = { $expr: ["fmt", "B={0}", ["get", "batch"]] };
    const view = readView({ sections: [{ items: [
      { type: "button", title: "Mixed", action: { id: "mixed", values: { selected: dynamic, mode: "full", ignored: { value: 1 } } } },
      { type: "button", title: "Dynamic", action: { id: "dynamic", values: { selected: dynamic } } },
      { type: "button", title: "Legacy", action: { id: "legacy", values: { mode: "full" } } },
    ] }] });
    const [mixed, only, legacy] = view.sections[0].items;
    expect(mixed.action?.values).toEqual({ selected: dynamic, mode: "full" });
    expect(only.action?.values).toEqual({ selected: dynamic });
    expect(legacy.action).toEqual({ id: "legacy", values: { mode: "full" } });
  });

  it("parses Action.copy and rejects invalid or conflicting copy actions without turning them into RPCs", () => {
    const view = readView({
      sections: [{
        items: [
          {
            type: "button",
            title: "Copy API Key",
            action: {
              id: "copy-key",
              copy: { text: "pk_demo_1234", sensitive: true, clear_after_seconds: 30, label: "API Key", toast: "Key copied" },
            },
          },
          {
            type: "button",
            title: "Conflicting copy",
            action: { id: "bad-copy", submit: true, copy: { text: "nope" } },
          },
          {
            type: "row",
            title: "Copy endpoint",
            action: { id: "copy-url", copy: { text: "https://api.example.com", clear_after_seconds: 2 } },
            actions: [
              { title: "Copy token", action: { id: "menu-copy", copy: { text: "tok_99", sensitive: true } } },
              { title: "Bad empty copy", action: { id: "menu-bad", copy: { text: "" } } },
            ],
          },
        ],
      }],
    });
    const [okBtn, badBtn, row] = view.sections[0].items;
    expect(okBtn.action).toEqual({
      id: "copy-key",
      copy: { text: "pk_demo_1234", sensitive: true, clear_after_seconds: 30, label: "API Key", toast: "Key copied" },
    });
    expect(badBtn.action).toBeUndefined();
    // clear_after_seconds below 5 is stripped while keeping the valid copy action
    expect(row.action).toEqual({ id: "copy-url", copy: { text: "https://api.example.com" } });
    expect(row.actions).toEqual([{ title: "Copy token", action: { id: "menu-copy", copy: { text: "tok_99", sensitive: true } } }]);
  });

  it("parses Section.columns, Component.span, Section.collapsible/collapsed, and Push.presentation", () => {
    const view = readView({
      sections: [
        {
          title: "Connection",
          columns: 3,
          collapsible: true,
          collapsed: true,
          items: [
            { type: "field", name: "host", kind: "text", label: "Host", span: "auto" },
            { type: "field", name: "notes", kind: "multiline", label: "Notes", span: "full" },
            { type: "text", text: "Invalid span dropped", span: "half" },
          ],
        },
        {
          title: "Not collapsible",
          collapsed: true,
          items: [
            { type: "row", title: "Inspect", action: { id: "inspect", push: { ui: "detail", state: "id=1", title: "Inspect", presentation: "sheet" } } },
            { type: "row", title: "Full page", action: { id: "full", push: { ui: "detail", presentation: "page" } } },
            { type: "row", title: "Unknown pres", action: { id: "unk", push: { ui: "detail", presentation: "modal" } } },
          ],
        },
      ],
    });
    const [s0, s1] = view.sections;
    expect(s0.columns).toBe(3);
    expect(s0.collapsible).toBe(true);
    expect(s0.collapsed).toBe(true);
    expect(s0.items[0].span).toBe("auto");
    expect(s0.items[1].span).toBe("full");
    expect(s0.items[2].span).toBeUndefined();

    // collapsed is ignored when collapsible is not true
    expect(s1.collapsible).toBeUndefined();
    expect(s1.collapsed).toBeUndefined();
    expect(s1.items[0].action?.push).toEqual({ ui: "detail", state: "id=1", title: "Inspect", presentation: "sheet" });
    expect(s1.items[1].action?.push).toEqual({ ui: "detail", presentation: "page" });
    expect(s1.items[2].action?.push).toEqual({ ui: "detail" });

    // outcome and pushPage both preserve presentation
    const res = outcome({ push: { ui: "detail", state: "id=2", title: "Sheet", presentation: "sheet" } });
    expect(res.push).toEqual({ ui: "detail", state: "id=2", title: "Sheet", presentation: "sheet" });
    expect(pushPage([{ ui: "main" }], res.push!, "main").at(-1)).toEqual({
      ui: "detail", state: "id=2", title: "Sheet", presentation: "sheet",
    });
  });

  it("excludes local copy actions from native stream RPC slots", () => {
    const snapshot: UIStreamSnapshot = {
      protocol: 1,
      session: "s-1",
      epoch: "e-1",
      version: 1,
      root_key: "root",
      view: {
        sections: [{
          key: "sec-1",
          items: [
            { type: "button", key: "copy-btn", title: "Copy", action: { id: "copy-1", copy: { text: "abc" } } },
            { type: "button", key: "rpc-btn", title: "Save", action: { id: "save-1", submit: true } },
          ],
        }],
      },
    };
    const slots = nativeStreamSlots(snapshot);
    expect(slots.map((s) => s.action.id)).toEqual(["save-1"]);
  });

  it("refuses to persist views containing sensitive copy actions and keeps HTTP/native v18 cache keys distinct", () => {
    const stored = new Map<string, string>([["persona.token", "tok-demo"], ["persona.tokenId", "dev-1"]]);
    vi.stubGlobal("localStorage", {
      get length() { return stored.size; },
      key: (i: number) => [...stored.keys()][i] ?? null,
      getItem: (k: string) => stored.get(k) ?? null,
      setItem: (k: string, v: string) => stored.set(k, v),
      removeItem: (k: string) => stored.delete(k),
    });
    vi.stubGlobal("location", { origin: "https://hub.example.com", pathname: "/" });
    try {
      const page = { extension: "vault", ui: "main", state: "", language: "en" };
      const httpView: UIView = { title: "HTTP", sections: [{ items: [{ type: "text", text: "http-v18" }] }] };
      const nativeView: UIView = { title: "Native", sections: [{ items: [{ type: "text", text: "native-v18" }] }] };
      expect(keepView({ ...page, version: UI_VERSION, manager: "m-1" }, httpView)).toBe(true);
      expect(keepView({ ...page, version: NATIVE_UI_VERSION, manager: "m-1", native: true }, nativeView)).toBe(true);
      expect(readKeptView(page, [UI_VERSION], "m-1", undefined, { native: false })?.view.title).toBe("HTTP");
      expect(readKeptView(page, [NATIVE_UI_VERSION], "m-1", undefined, { native: true })?.view.title).toBe("Native");

      const sensitiveView: UIView = {
        sections: [{
          items: [{ type: "button", title: "Copy secret", action: { id: "c", copy: { text: "s3cr3t", sensitive: true } } }],
        }],
      };
      expect(keepView({ ...page, version: UI_VERSION, manager: "m-1" }, sensitiveView)).toBe(false);
      expect(readKeptView(page, [UI_VERSION], "m-1")).toBeNull();
      expect(JSON.stringify([...stored.values()])).not.toContain("s3cr3t");
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe("UI 18: runCopyAction clipboard write, feedback, and guarded auto-clear", () => {
  beforeEach(() => {
    toastMock.mockReset();
    resetPendingClipboardClear();
  });

  afterEach(() => {
    resetPendingClipboardClear();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("writes to navigator.clipboard, shows custom toast, and clears only if clipboard still matches", async () => {
    vi.useFakeTimers();
    let clip = "";
    const writeText = vi.fn(async (v: string) => { clip = v; });
    const readText = vi.fn(async () => clip);
    vi.stubGlobal("navigator", { clipboard: { writeText, readText } });

    const ok = await runCopyAction({ text: "OTP-482910", sensitive: true, clear_after_seconds: 15, toast: "Code copied" });
    expect(ok).toBe(true);
    expect(clip).toBe("OTP-482910");
    expect(toastMock).toHaveBeenCalledWith("Code copied", "ok");

    await vi.advanceTimersByTimeAsync(14_999);
    expect(clip).toBe("OTP-482910");
    await vi.advanceTimersByTimeAsync(1);
    expect(readText).toHaveBeenCalledTimes(1);
    expect(clip).toBe("");
  });

  it("does not clear clipboard when user copied something else before timer expires", async () => {
    vi.useFakeTimers();
    let clip = "";
    const writeText = vi.fn(async (v: string) => { clip = v; });
    const readText = vi.fn(async () => clip);
    vi.stubGlobal("navigator", { clipboard: { writeText, readText } });

    await runCopyAction({ text: "secret-a", sensitive: true, clear_after_seconds: 10, label: "Token" });
    expect(toastMock).toHaveBeenCalledWith(copyToastMessage({ text: "secret-a", sensitive: true, clear_after_seconds: 10, label: "Token" }), "ok");
    expect(toastMock.mock.calls[0][0]).toContain("10");

    clip = "user-other-text";
    await vi.advanceTimersByTimeAsync(10_000);
    expect(readText).toHaveBeenCalledTimes(1);
    expect(writeText).toHaveBeenCalledTimes(1); // never overwrote user-other-text
    expect(clip).toBe("user-other-text");
  });

  it("does not overwrite clipboard when readText permission is denied", async () => {
    vi.useFakeTimers();
    const writeText = vi.fn(async () => {});
    const readText = vi.fn(async () => { throw new Error("NotAllowedError"); });
    vi.stubGlobal("navigator", { clipboard: { writeText, readText } });

    await runCopyAction({ text: "secret-b", sensitive: true, clear_after_seconds: 5 });
    await vi.advanceTimersByTimeAsync(5_000);
    expect(readText).toHaveBeenCalledTimes(1);
    expect(writeText).toHaveBeenCalledTimes(1);
  });
});
