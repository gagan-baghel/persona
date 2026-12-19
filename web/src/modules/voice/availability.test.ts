import { describe, expect, it } from "vitest";
import type { HubExtension } from "../../lib/extensions";
import type { SpeechSetupOffer } from "../../lib/speech-setup";
import type { Session } from "../../lib/types";
import { browserVoice, entryMode, evaluate, httpsAddress, pickVoice, readInfo, type VoiceInfoState } from "./availability";
import { unavailableNote, endNote } from "./notes";

const ext = (id: string, status: string, extra: Partial<HubExtension> = {}): HubExtension => ({ id, name: id, kind: "voice", status, ...extra });
const session = (extra: Partial<Session> = {}) => ({ machine_id: "m", session_id: "s", ...extra }) as Session;
const info = (protocol: number, setup: string[] = []): VoiceInfoState => ({ kind: "info", info: { protocol, features: [], setup } });
const ok = { secure: true, audio: true };

describe("whether a conversation offers voice", () => {
  it("offers it with a running protocol 2 extension, on a sendable chat, in a secure browser", () => {
    const a = evaluate({ session: session(), extensions: [ext("voice", "running")], info: info(2), browser: ok });
    expect(a).toEqual({ kind: "available", extensionID: "voice" });
    expect(entryMode(a)).toBe("start");
  });

  // docs/assistant/voice.md 6.14: no conversation yet is no reason to hide it on a page that opens one for the call (the
  // new-conversation page, the main page before there is a main conversation); the hub's and the browser's checks stay
  it("offers it where the page opens the conversation for the call, on the same terms as a conversation's", () => {
    const a = evaluate({ session: undefined, opens: true, extensions: [ext("voice", "running")], info: info(2), browser: ok });
    expect(a).toEqual({ kind: "available", extensionID: "voice" });
    expect(entryMode(a)).toBe("start");
    expect(evaluate({ session: undefined, opens: true, extensions: [], info: undefined, browser: ok })).toEqual({ kind: "noExtension" });
    expect(evaluate({ session: undefined, opens: true, extensions: undefined, info: undefined, browser: ok })).toEqual({ kind: "unknown" });
    expect(evaluate({ session: undefined, opens: true, extensions: [ext("voice", "running")], info: { kind: "forbidden" }, browser: ok })).toEqual({ kind: "limitedDevice" });
    expect(evaluate({ session: undefined, opens: true, extensions: [ext("voice", "running")], info: info(2, ["No key"]), browser: ok })).toEqual({ kind: "needsSetup", extensionID: "voice", reasons: ["No key"] });
    expect(evaluate({ session: undefined, opens: true, extensions: [ext("voice", "running")], info: info(2), browser: { secure: false, audio: false } })).toEqual({ kind: "insecure", extensionID: "voice" });
  });

  it("hides it where nothing can be done here", () => {
    // a chat page whose conversation is not known yet, or that cannot send now, opens none for a call
    expect(evaluate({ session: undefined, extensions: [ext("voice", "running")], info: info(2), browser: ok })).toEqual({ kind: "noConversation" });
    const readOnly = session({ source_kind: "codex_history", capabilities: { send: false } as Session["capabilities"] });
    expect(evaluate({ session: readOnly, extensions: [ext("voice", "running")], info: info(2), browser: ok })).toEqual({ kind: "readOnly" });
    expect(evaluate({ session: session(), extensions: [], info: undefined, browser: ok })).toEqual({ kind: "noExtension" });
    expect(evaluate({ session: session(), extensions: [ext("voice", "disabled")], info: undefined, browser: ok })).toEqual({ kind: "noExtension" });
    expect(evaluate({ session: session(), extensions: [ext("voice", "running")], info: { kind: "forbidden" }, browser: ok })).toEqual({ kind: "limitedDevice" });
    expect(evaluate({ session: session(), extensions: undefined, info: undefined, browser: ok })).toEqual({ kind: "unknown" });
    expect(evaluate({ session: session(), extensions: [ext("voice", "running")], info: { kind: "failed" }, browser: ok })).toEqual({ kind: "unknown" });
    for (const k of ["noConversation", "readOnly", "noExtension", "limitedDevice", "unknown"] as const) expect(entryMode({ kind: k } as never)).toBeNull();
  });

  it("offers nothing in a meeting's room, whatever the hub and the browser can do (#3862)", () => {
    const room = session({ origin: "meeting", origin_ref: "8a1d2c3e-0000-4000-8000-000000000001" });
    for (const browser of [ok, { secure: false, audio: false }]) {
      const a = evaluate({ session: room, extensions: [ext("voice", "running")], info: info(2), browser });
      expect(a).toEqual({ kind: "meetingRoom" });
      expect(entryMode(a)).toBeNull();
      expect(unavailableNote(a, "https://hub.example.com/s/m/s")).toBeNull();
    }
    expect(evaluate({ session: room, extensions: [ext("voice", "needs_setup")], info: undefined, browser: ok })).toEqual({ kind: "meetingRoom" });
    // its follow-up is an ordinary conversation
    expect(evaluate({ session: session({ origin: "meeting_followup" }), extensions: [ext("voice", "running")], info: info(2), browser: ok })).toEqual({ kind: "available", extensionID: "voice" });
  });

  it("explains a hub that needs setting up or is too old", () => {
    expect(evaluate({ session: session(), extensions: [ext("voice", "needs_setup", { needs_setup: ["No key"] })], info: undefined, browser: ok })).toEqual({ kind: "needsSetup", extensionID: "voice", reasons: ["No key"] });
    expect(evaluate({ session: session(), extensions: [ext("voice", "running")], info: info(2, ["No address"]), browser: ok })).toEqual({ kind: "needsSetup", extensionID: "voice", reasons: ["No address"] });
    // The hub's offer of a speech service for calls (#23457) rides along, and makes the entry explain even with the
    // voice extension switched off.
    const offer = { extension: "volc", name: "Volcengine Speech", title: "Call Persona with Volcengine", summary: "One key.", steps: [], action: "Add API Key", asks_key: true } as unknown as SpeechSetupOffer;
    expect(evaluate({ session: session(), extensions: [ext("voice", "disabled")], info: undefined, browser: ok, offer })).toEqual({ kind: "needsSetup", extensionID: "volc", reasons: [], offer });
    expect(evaluate({ session: session(), extensions: [ext("voice", "running")], info: info(2, ["No address"]), browser: ok, offer })).toEqual({ kind: "needsSetup", extensionID: "voice", reasons: ["No address"], offer });
    expect(entryMode(evaluate({ session: session(), extensions: [], info: undefined, browser: ok, offer }))).toBe("explain");
    expect(evaluate({ session: session(), extensions: [ext("voice", "running")], info: info(2, []), browser: ok, offer }).kind).toBe("available");
    expect(evaluate({ session: session(), extensions: [ext("voice", "running")], info: { kind: "missing" }, browser: ok })).toEqual({ kind: "outdated", extensionID: "voice" });
    expect(evaluate({ session: session(), extensions: [ext("voice", "running")], info: info(1), browser: ok })).toEqual({ kind: "outdated", extensionID: "voice" });
    expect(entryMode({ kind: "outdated", extensionID: "voice" })).toBe("explain");
  });

  it("explains a page without the microphone: plain HTTP, or a browser without the APIs", () => {
    const insecure = evaluate({ session: session(), extensions: [ext("voice", "running")], info: info(2), browser: { secure: false, audio: false } });
    expect(insecure).toEqual({ kind: "insecure", extensionID: "voice" });
    expect(entryMode(insecure)).toBe("explain");
    expect(evaluate({ session: session(), extensions: [ext("voice", "running")], info: info(2), browser: { secure: true, audio: false } })).toEqual({ kind: "noAudio", extensionID: "voice" });
    // nothing about HTTPS on a hub without voice
    expect(evaluate({ session: session(), extensions: [], info: undefined, browser: { secure: false, audio: false } })).toEqual({ kind: "noExtension" });
  });

  it("picks the first running voice extension with a safe id", () => {
    expect(pickVoice([ext("Bad/Id", "running"), ext("v2", "stopped"), ext("voice", "running"), ext("later", "running")])?.id).toBe("voice");
    expect(pickVoice([{ ...ext("x", "running"), kind: "channel" }])).toBeUndefined();
  });

  it("reads /info leniently", () => {
    expect(readInfo({ protocol: 2, features: ["target", 1], setup: "No key" })).toEqual({ protocol: 2, features: ["target"], setup: ["No key"] });
    expect(readInfo({ setup: ["", "a"] })).toEqual({ protocol: 1, features: [], setup: ["a"] });
    expect(readInfo(null)).toEqual({ protocol: 1, features: [], setup: [] });
  });

  it("ignores whitespace-only setup reasons in readInfo, evaluate, and unavailableNote", () => {
    expect(readInfo({ protocol: 2, setup: "   " })).toEqual({ protocol: 2, features: [], setup: [] });
    expect(readInfo({ protocol: 2, setup: ["  ", "  No key  "] })).toEqual({ protocol: 2, features: [], setup: ["No key"] });
    expect(
      evaluate({
        session: session(),
        extensions: [ext("voice", "running")],
        info: { kind: "info", info: readInfo({ protocol: 2, setup: "   " }) },
        browser: ok,
      }),
    ).toEqual({ kind: "available", extensionID: "voice" });
    const waiting = evaluate({
      session: session(),
      extensions: [ext("voice", "needs_setup", { needs_setup: ["   "] })],
      info: undefined,
      browser: ok,
    });
    expect(waiting).toEqual({ kind: "needsSetup", extensionID: "voice", reasons: [] });
    expect(unavailableNote({ kind: "needsSetup", extensionID: "voice", reasons: ["   "] }, null)?.message.trim()).not.toBe("");
  });

  it("reads what the browser can do", () => {
    const fn = () => {};
    expect(browserVoice({ isSecureContext: true, navigator: { mediaDevices: { getUserMedia: fn } }, AudioWorkletNode: fn })).toEqual({ secure: true, audio: true });
    expect(browserVoice({ isSecureContext: false, navigator: {} })).toEqual({ secure: false, audio: false });
  });
});

describe("the hub's HTTPS address", () => {
  const here = { origin: "http://192.0.2.10:18660", pathname: "/s/m/s", search: "?x=1", hash: "" };

  it("prefers an https public_url, keeping its sub-path and this page's route", () => {
    expect(httpsAddress({ public_url: "https://hub.example.com/persona", endpoints: [{ url: "https://[2001:db8::1]:18662", kind: "ipv6" }] }, here, "")).toBe("https://hub.example.com/persona/s/m/s?x=1");
  });

  it("then an https address by name, then any https address", () => {
    const endpoints = [{ url: "http://192.0.2.10:18660", kind: "lan" }, { url: "https://[2001:db8::1]:18662", kind: "ipv6" }, { url: "https://hub.example.com:18662", kind: "name" }];
    expect(httpsAddress({ public_url: "http://192.0.2.10:18660", endpoints }, here, "")).toBe("https://hub.example.com:18662/s/m/s?x=1");
    expect(httpsAddress({ endpoints: endpoints.slice(0, 2) }, here, "")).toBe("https://[2001:db8::1]:18662/s/m/s?x=1");
  });

  it("drops this page's own sub-path for an endpoint, and has none without https", () => {
    expect(httpsAddress({ endpoints: [{ url: "https://hub.example.com", kind: "name" }] }, { ...here, pathname: "/persona/s/m/s" }, "/persona")).toBe("https://hub.example.com/s/m/s?x=1");
    expect(httpsAddress({ public_url: "http://x", endpoints: "nope" }, here, "")).toBeNull();
    expect(httpsAddress({ public_url: "https://hub.example.com" }, { ...here, origin: "https://hub.example.com" }, "")).toBeNull();
  });

  it("strips base only on path-segment boundaries and normalizes trailing slashes", () => {
    expect(
      httpsAddress(
        { endpoints: [{ url: "https://hub.example.com", kind: "name" }] },
        { ...here, pathname: "/apple/s/m/s" },
        "/app",
      ),
    ).toBe("https://hub.example.com/apple/s/m/s?x=1");
    expect(
      httpsAddress(
        { endpoints: [{ url: "https://hub.example.com", kind: "name" }] },
        { ...here, pathname: "/persona/s/m/s" },
        "/persona/",
      ),
    ).toBe("https://hub.example.com/s/m/s?x=1");
  });

  it("returns null when already on an advertised https origin/subpath and ignores credentialed URLs", () => {
    expect(
      httpsAddress(
        { public_url: "https://hub.example.com", endpoints: [{ url: "https://[2001:db8::1]:18662", kind: "ipv6" }] },
        { ...here, origin: "https://hub.example.com" },
        "",
      ),
    ).toBeNull();
    expect(
      httpsAddress(
        { public_url: "https://hub.example.com/persona/", endpoints: [{ url: "https://[2001:db8::1]:18662", kind: "ipv6" }] },
        { ...here, origin: "https://hub.example.com", pathname: "/persona/s/m/s" },
        "/persona",
      ),
    ).toBeNull();
    expect(
      httpsAddress(
        { public_url: "https://user:pw@hub.example.com", endpoints: [{ url: "  https://hub.example.com:18662  ", kind: "name" }] },
        here,
        "",
      ),
    ).toBe("https://hub.example.com:18662/s/m/s?x=1");
  });
});

describe("the words around a call", () => {
  it("explains HTTP with the hub's HTTPS address when it has one", () => {
    expect(unavailableNote({ kind: "insecure", extensionID: "voice" }, "https://hub.example.com/s/m/s")).toMatchObject({ title: "使用麦克风需要 HTTPS 连接", https: "https://hub.example.com/s/m/s" });
    expect(unavailableNote({ kind: "insecure", extensionID: "voice" }, null)?.https).toBeUndefined();
    expect(unavailableNote({ kind: "needsSetup", extensionID: "voice", reasons: ["No key"] }, null)).toEqual({ title: "尚未配置实时语音服务", message: "No key", settings: "/settings?tab=integrations&integration=ext%3Avoice" });
    expect(unavailableNote({ kind: "needsSetup", extensionID: "voice", manager: "m-work", reasons: ["No key"] }, null)).toEqual({ title: "尚未配置实时语音服务", message: "No key", settings: "/settings?tab=integrations&manager=m-work&integration=ext%3Avoice%40m-work" });
    expect(unavailableNote({ kind: "available", extensionID: "voice" }, null)).toBeNull();
  });

  it("preserves non-default manager in evaluate and settings links", () => {
    const a = evaluate({ session: session(), extensions: [ext("voice", "running", { manager: "m-work" })], info: info(2), browser: ok });
    expect(a).toEqual({ kind: "available", extensionID: "voice", manager: "m-work" });
    const setup = evaluate({ session: session(), extensions: [ext("voice", "needs_setup", { manager: "m-work", needs_setup: ["No key"] })], info: undefined, browser: ok });
    expect(setup).toEqual({ kind: "needsSetup", extensionID: "voice", manager: "m-work", reasons: ["No key"] });
    expect(endNote({ kind: "failed", code: "upstream_forbidden", message: "401" }, "voice", "m-work")?.settings).toBe("/settings?tab=integrations&manager=m-work&integration=ext%3Avoice%40m-work");
    expect(endNote({ kind: "failed", code: "upstream_forbidden", message: "401" }, "voice", "assistant")?.settings).toBe("/settings?tab=integrations&integration=ext%3Avoice");
  });

  it("leaves nothing after the user's own endings, and Continue or Retry after the others", () => {
    expect(endNote({ kind: "user" }, "voice")).toBeNull();
    expect(endNote({ kind: "left" }, "voice")).toBeNull();
    expect(endNote({ kind: "lost" }, "voice")).toMatchObject({ again: "resume" });
    expect(endNote({ kind: "interrupted" }, "voice")).toMatchObject({ again: "resume" });
    expect(endNote({ kind: "permissionDenied" }, "voice")).toMatchObject({ again: "retry" });
    expect(endNote({ kind: "rejected", status: 401 }, "voice")).toMatchObject({ again: null });
    expect(endNote({ kind: "failed", code: "upstream_forbidden", message: "401 from upstream" }, "voice")).toEqual({
      text: "无法连接实时语音服务（Key 无效，或所在地区暂不支持）", again: "retry", settings: "/settings?tab=integrations&integration=ext%3Avoice", details: "401 from upstream",
    });
    expect(endNote({ kind: "modelUnavailable", why: "读不到插件模型列表" }, "voice")).toMatchObject({ settings: "/settings?tab=model-config&purpose=plugin.voice" });
    expect(endNote({ kind: "failed", message: "" }, "voice")).toEqual({ text: "语音服务出现异常", again: "retry", details: undefined });
    // ended from another of the owner's devices (#21320): said so, nothing to retry
    expect(endNote({ kind: "failed", code: "ended_elsewhere", message: "x" }, "voice")).toMatchObject({ text: "这通电话已在你的另一台设备上结束。", again: null });
  });
});
