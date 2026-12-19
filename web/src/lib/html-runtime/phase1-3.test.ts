// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMcpAppsHostBridge, sanitizeToolInput, SEP_1865_PROTOCOL_VERSION } from "./mcp-apps-bridge";
import { createThrottledHtmlMorpher, extractStreamingHtmlParts, morphChildren } from "./morphdom";
import { buildLane2CProxyUrl, buildNativeSandboxDocument, NATIVE_SANDBOX_CSP } from "./native-frame";
import { frameShell } from "./sanitize";
import {
  observePageThemeTokens,
  CHART_TOKENS,
  P_TOKEN_MAP,
  P_TOKEN_NAMES,
  readPageThemeTokens,
  sanitizeThemeValue,
  serializeThemeVarsCss,
} from "./theme-tokens";
import {
  buildPersonaHostCapability,
  effectiveDisplayMode,
  isValidCrossOriginSandbox,
  resolveHtmlExecutionLane,
} from "./tier-router";
import { visualAnswersLabsSource } from "../labs-visual-answers";
import { parseDocument } from "../configuration/contract";

/** A value for each of the 25 `--p-*` tokens, as a caller passes them. */
const THEME_VARS: Record<string, string> = Object.fromEntries(P_TOKEN_NAMES.map((name, i) => [name, `rgb(${i} 1 2)`]));

/** The page's tokens as styles.css would set them: each `--p-*` token's source on the root element. */
function setPageTokens(): void {
  P_TOKEN_NAMES.forEach((name, i) => document.documentElement.style.setProperty(P_TOKEN_MAP[name], `rgb(${i} 3 4)`));
}

describe("Phase 1: --p-* semantic theme tokens & hot-updates", () => {
  beforeEach(() => {
    document.documentElement.className = "";
    document.documentElement.removeAttribute("style");
    document.documentElement.removeAttribute("data-light-theme");
    document.documentElement.removeAttribute("data-dark-theme");
  });

  it("injects all 25 --p-* semantic variables into frameShell while preserving frameShell invariants", () => {
    expect(P_TOKEN_NAMES).toHaveLength(25);
    const html = frameShell(true, "N0nceN0nceN0nce0", "/*script*/", THEME_VARS);
    expect(frameShell.length).toBe(3);
    for (const token of P_TOKEN_NAMES) {
      expect(html, token).toContain(`${token}:`);
    }
    expect(html.endsWith('</style></head><body><script nonce="N0nceN0nceN0nce0">/*script*/</script></body></html>')).toBe(true);
  });

  // A sandboxed frame cannot read the page's custom properties: it draws only with the values it is given. The app's
  // frames always have them: styles.css defines every token's source, and a frame built without a theme reads the page.
  it("the page defines every token a frame reads", () => {
    const css = readFileSync(join(__dirname, "../../styles.css"), "utf8");
    for (const name of P_TOKEN_NAMES) {
      expect(new RegExp(`(^|[\\s;{])${P_TOKEN_MAP[name]}\\s*:`, "m").test(css), `${P_TOKEN_MAP[name]} for ${name}`).toBe(true);
    }
  });

  it("a frame built without a theme takes the page's colors; one without a page has none", () => {
    const empty = frameShell(false, "N0nceN0nceN0nce0", "/*script*/");
    for (const name of P_TOKEN_NAMES) expect(empty, name).not.toContain(`${name}:`);

    setPageTokens();
    const shell = frameShell(false, "N0nceN0nceN0nce0", "/*script*/");
    const native = buildNativeSandboxDocument({ html: "", nonce: "N0nceN0nceN0nce0", tier: "lane2b", dark: false });
    P_TOKEN_NAMES.forEach((name, i) => {
      expect(shell, name).toContain(`${name}:rgb(${i} 3 4)`);
      expect(native, name).toContain(`${name}:rgb(${i} 3 4)`);
    });
    // what the caller passes wins over the page
    expect(frameShell(false, "N0nceN0nceN0nce0", "/*script*/", { "--p-accent": "rgb(9 9 9)" })).toContain("--p-accent:rgb(9 9 9)");
  });

  it("semantic colors follow the page without a custom accent or extension theme", () => {
    document.documentElement.style.setProperty("--green", "rgb(1 160 80)");
    document.documentElement.style.setProperty("--ai", "rgb(80 70 200)");
    const { vars } = readPageThemeTokens();
    expect(vars["--p-green"]).toBe("rgb(1 160 80)");
    expect(vars["--p-ai"]).toBe("rgb(80 70 200)");
  });

  it("reads the page's chart colors into the snapshot, outside the --p-* set frames get", () => {
    CHART_TOKENS.forEach((token, i) => document.documentElement.style.setProperty(token, `rgb(${i} 9 9)`));
    const snap = readPageThemeTokens();
    CHART_TOKENS.forEach((token, i) => expect(snap.chart?.[token]).toBe(`rgb(${i} 9 9)`));
    expect(serializeThemeVarsCss(false)).not.toContain("rgb(0 9 9)");
    CHART_TOKENS.forEach((token) => document.documentElement.style.removeProperty(token));
  });

  it("strips unsafe CSS values and observes live theme changes without reloading", async () => {
    expect(sanitizeThemeValue("#112233")).toBe("#112233");
    expect(sanitizeThemeValue("url(https://evil.test/x)")).toBe("");
    expect(sanitizeThemeValue("red; } body { background: url(x)")).toBe("");
    expect(serializeThemeVarsCss(false, { "--p-accent": "url(https://evil.test)" })).not.toContain("evil.test");

    document.documentElement.style.setProperty("--accent", "#ff5500");
    expect(readPageThemeTokens().vars["--p-accent"]).toBe("#ff5500");

    const updates: boolean[] = [];
    const stop = observePageThemeTokens((snap) => updates.push(snap.dark));
    expect(updates).toEqual([false]);

    document.documentElement.classList.add("dark");
    await new Promise((r) => setTimeout(r, 10));
    expect(updates).toEqual([false, true]);
    stop();
  });
});

describe("Phase 1 & 3: 3-Tier & sensitivity router + Desktop Tier 1", () => {
  it("routes verified Electron Desktop to Tier 1 and falls back unverified Desktop to Lane 2A", () => {
    const verified = resolveHtmlExecutionLane({
      desktopSandbox: { mode: "electron-webrequest", verified: true, frameMarker: "__p:", partition: "persona-assistant-html" },
      sensitivity: "sensitive",
    });
    expect(verified.lane).toBe("tier1");

    const unverified = resolveHtmlExecutionLane({
      desktopSandbox: { mode: "electron-webrequest", verified: false, frameMarker: "__p:", partition: "persona-assistant-html" },
      sensitivity: "sensitive",
    });
    expect(unverified.lane).toBe("lane2a");
  });

  it("locks sensitive or unclassified cards to Lane 2A even with Lane 2B and a sandbox origin available", () => {
    const sandboxOrigin = "https://sandbox.example.com";
    const pageOrigin = "https://hub.example.com";
    expect(
      resolveHtmlExecutionLane({ sensitivity: "sensitive", lane2bLabEnabled: true, userApprovedLane2b: true, sandboxOrigin, pageOrigin }).lane,
    ).toBe("lane2a");
    expect(resolveHtmlExecutionLane({ sensitivity: undefined, lane2bLabEnabled: true, sandboxOrigin, pageOrigin }).lane).toBe("lane2a");
    expect(resolveHtmlExecutionLane({ sensitivity: "future_classification", sandboxOrigin, pageOrigin }).lane).toBe("lane2a");
  });

  it("keeps every sensitivity class off Lane 2C while no production MCP HTML transport exists", () => {
    const sandboxOrigin = "https://sandbox.example.com";
    const pageOrigin = "https://hub.example.com";
    const defaultNonSens = resolveHtmlExecutionLane({ sensitivity: "non_sensitive", lane2bLabEnabled: false, sandboxOrigin, pageOrigin });
    expect(defaultNonSens.lane).toBe("lane2a");
    expect(defaultNonSens.canOfferLane2bUpgrade).toBe(true);

    expect(resolveHtmlExecutionLane({ sensitivity: "non_sensitive", lane2bLabEnabled: true, sandboxOrigin, pageOrigin }).lane).toBe("lane2b");
    expect(resolveHtmlExecutionLane({ sensitivity: "non_sensitive", userApprovedLane2b: true, sandboxOrigin, pageOrigin }).lane).toBe("lane2b");

    expect(isValidCrossOriginSandbox(sandboxOrigin, pageOrigin)).toBe(sandboxOrigin);
    expect(isValidCrossOriginSandbox(pageOrigin, pageOrigin)).toBeNull();
    expect(buildLane2CProxyUrl(sandboxOrigin, "nonce123")).toContain("nonce=nonce123");
  });

  it("falls back side_panel to fullscreen on narrow screens and freezes window.persona.host v1.1", () => {
    expect(effectiveDisplayMode("side_panel", 1280)).toBe("side_panel");
    expect(effectiveDisplayMode("side_panel", 640)).toBe("fullscreen");
    const cap = buildPersonaHostCapability("lane2b");
    expect(cap).toEqual({
      bridgeVersion: "1.1",
      displayModes: ["inline", "side_panel", "fullscreen"],
      tier: "lane2b",
      mcpAppsReady: true,
    });
    expect(Object.isFrozen(cap)).toBe(true);
  });
});

describe("Phase 3: 50–100 ms throttled morphdom streaming diff", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("diffs styles & DOM incrementally, preserves focused input state, and defers <script> until commit()", () => {
    const parts = extractStreamingHtmlParts("<style>.a{color:red}</style><p>hi</p><script>incomplete(");
    expect(parts.styles).toEqual([".a{color:red}"]);
    expect(parts.bodyHtml).toContain("<p>hi</p>");
    expect(parts.bodyHtml).not.toContain("<script");
    expect(parts.hasOpenScript).toBe(true);

    const container = document.createElement("div");
    const styleEl = document.createElement("style");
    document.body.append(styleEl, container);
    const committedScripts: string[] = [];

    const morpher = createThrottledHtmlMorpher({
      targetRoot: container,
      styleElement: styleEl,
      intervalMs: 75,
      onCommitScripts: (scripts) => committedScripts.push(...scripts),
    });

    morpher.push(`<style>.x{color:red}</style><div id="k"><input id="in" value="initial" /><span>step1</span></div><script>run1()</script>`);
    expect(morpher.appliedCount).toBe(1);
    expect(committedScripts).toEqual([]); // deferred!
    expect(styleEl.textContent).toBe(".x{color:red}");

    const input = container.querySelector<HTMLInputElement>("#in")!;
    input.focus();
    input.value = "user-typed";

    // Rapid pushes within 75 ms window coalesce
    morpher.push(`<style>.x{color:blue}</style><div id="k"><input id="in" value="initial" /><span>step2</span></div>`);
    morpher.push(`<style>.x{color:green}</style><div id="k"><input id="in" value="initial" /><span>step3</span></div>`);
    expect(morpher.appliedCount).toBe(1);

    vi.advanceTimersByTime(80);
    expect(morpher.appliedCount).toBe(2);
    expect(container.querySelector("#in")).toBe(input);
    expect(input.value).toBe("user-typed");
    expect(container.textContent).toContain("step3");
    expect(styleEl.textContent).toBe(".x{color:green}");
    expect(committedScripts).toEqual([]);

    morpher.commit(`<style>.x{color:green}</style><div id="k"><input id="in" value="initial" /><span>done</span></div><script>hydrate()</script>`);
    expect(committedScripts).toEqual(["hydrate()"]);
    morpher.dispose();
    container.remove();
    styleEl.remove();
  });

  it("reconciles keyed insertions, removals, and reorders in morphChildren without deleting live nodes or keeping stale ones", () => {
    const runCase = (fromHtml: string, toHtml: string) => {
      const from = document.createElement("div");
      const to = document.createElement("div");
      from.innerHTML = fromHtml;
      to.innerHTML = toHtml;
      const beforeA = from.querySelector("#a");
      morphChildren(from, to);
      return { from, beforeA };
    };

    // Insert new keyed node before retained keyed node while removing a trailing keyed node
    const c1 = runCase('<div id="a">A</div><div id="b">B</div>', '<div id="c">C</div><div id="a">A2</div>');
    expect(c1.from.innerHTML).toBe('<div id="c">C</div><div id="a">A2</div>');
    expect(c1.from.querySelector("#a")).toBe(c1.beforeA);

    // Insert unkeyed node before retained keyed node while removing another keyed node
    const c2 = runCase('<div id="a">A</div><div id="b">B</div>', '<p>Intro</p><div id="a">A3</div>');
    expect(c2.from.innerHTML).toBe('<p>Intro</p><div id="a">A3</div>');
    expect(c2.from.querySelector("#a")).toBe(c2.beforeA);

    // Replace removed keyed node with a new keyed node while keeping an unkeyed sibling
    const c3 = runCase('<div id="a">A</div><p>X</p>', '<div id="b">B</div><p>Y</p>');
    expect(c3.from.innerHTML).toBe('<div id="b">B</div><p>Y</p>');

    // Swap two keyed nodes preserving both identities
    const from4 = document.createElement("div");
    const to4 = document.createElement("div");
    from4.innerHTML = '<div id="a">A</div><div id="b">B</div>';
    to4.innerHTML = '<div id="b">B2</div><div id="a">A2</div>';
    const origA = from4.querySelector("#a");
    const origB = from4.querySelector("#b");
    morphChildren(from4, to4);
    expect(from4.innerHTML).toBe('<div id="b">B2</div><div id="a">A2</div>');
    expect(from4.querySelector("#a")).toBe(origA);
    expect(from4.querySelector("#b")).toBe(origB);
  });

  it("reconciles keyed nodes and Object.prototype keys safely in buildNativeSandboxDocument streaming morph", () => {
    const nonce = "n1234567890abcdef";
    const srcDoc = buildNativeSandboxDocument({ html: "", nonce, tier: "lane2b", dark: false, streaming: true });
    const match = /<script>([\s\S]*?)<\/script>/.exec(srcDoc);
    expect(match).not.toBeNull();

    let onMessage: ((e: { data: unknown }) => void) | null = null;
    const fakeWin = {
      parent: null,
      addEventListener: (type: string, fn: (e: { data: unknown }) => void) => {
        if (type === "message") onMessage = fn;
      },
    };
    const doc = document.implementation.createHTMLDocument("");
    doc.body.innerHTML = '<style id="__persona_morph_style"></style><div id="__persona_morph_root"></div>';
    new Function("window", "document", match![1])(fakeWin, doc);
    expect(onMessage).not.toBeNull();

    const sendMorph = (html: string) => onMessage!({ data: { n: nonce, __personaHost: "morph", html } });
    const root = doc.getElementById("__persona_morph_root")!;

    sendMorph('<div id="a">A</div><div id="b">B</div>');
    const origA = root.querySelector("#a");
    sendMorph('<div id="c">C</div><div id="a">A2</div>');
    expect(root.innerHTML).toBe('<div id="c">C</div><div id="a">A2</div>');
    expect(root.querySelector("#a")).toBe(origA);

    // Keys colliding with Object.prototype properties must not throw or corrupt the DOM
    sendMorph('<div id="constructor">C1</div><div id="toString">T1</div>');
    expect(root.innerHTML).toBe('<div id="constructor">C1</div><div id="toString">T1</div>');
    const origCtor = root.querySelector("#constructor");
    sendMorph('<div id="valueOf">V1</div><div id="constructor">C2</div>');
    expect(root.innerHTML).toBe('<div id="valueOf">V1</div><div id="constructor">C2</div>');
    expect(root.querySelector("#constructor")).toBe(origCtor);
  });

  it("prevents Object.prototype nonce exfiltration, mutable transport hijacking, self-postMessage spoofing, and expression() theme injection", () => {
    const nonce = "secretNonce123456";
    const srcDoc = buildNativeSandboxDocument({ html: "", nonce, tier: "lane2b", dark: false, streaming: true });
    const match = /<script>([\s\S]*?)<\/script>/.exec(srcDoc);
    expect(match).not.toBeNull();

    const posted: Record<string, unknown>[] = [];
    const fakeParent = {
      postMessage: vi.fn((msg: Record<string, unknown>) => {
        posted.push(msg);
      }),
    };
    let onMessage: ((e: { source?: unknown; data: unknown }) => void) | null = null;
    const fakeWin: Record<string, unknown> = {
      parent: fakeParent,
      addEventListener: (type: string, fn: (e: { source?: unknown; data: unknown }) => void) => {
        if (type === "message") onMessage = fn;
      },
    };
    const doc = document.implementation.createHTMLDocument("");
    doc.body.innerHTML = '<style id="__persona_morph_style"></style><div id="__persona_morph_root"></div>';
    new Function("window", "document", match![1])(fakeWin, doc);
    expect(onMessage).not.toBeNull();

    const persona = fakeWin.persona as { resize(h: number): void; reply(t: string): Promise<boolean> };

    // 1. Object.prototype.n setter must never intercept CFG.nonce
    let leaked: unknown;
    Object.defineProperty(Object.prototype, "n", {
      configurable: true,
      set(v: unknown) {
        leaked = v;
      },
      get() {
        return leaked;
      },
    });
    try {
      persona.resize(120);
      void persona.reply("hello");
    } finally {
      delete (Object.prototype as Record<string, unknown>).n;
    }
    expect(leaked).toBeUndefined();
    expect(posted).toHaveLength(2);
    expect(posted[0]).toMatchObject({ __personaBridge: true, kind: "resize", height: 120, n: nonce });
    expect(posted[1]).toMatchObject({ __personaBridge: true, kind: "reply", value: "hello", n: nonce });

    // 2. Self-posted message (e.source !== parent) must be ignored even if nonce matches
    const root = doc.getElementById("__persona_morph_root")!;
    onMessage!({ source: fakeWin, data: { n: nonce, __personaHost: "morph", html: "<p>spoofed</p>" } });
    expect(root.innerHTML).toBe("");

    // Legitimate message from parent still applies
    onMessage!({ source: fakeParent, data: { n: nonce, __personaHost: "morph", html: "<p>legit</p>" } });
    expect(root.innerHTML).toBe("<p>legit</p>");

    // 3. pending[id] must not resolve Object.prototype methods (e.g. "toString")
    const protoToString = vi.spyOn(Object.prototype, "toString");
    try {
      onMessage!({ source: fakeParent, data: { n: nonce, __personaSettle: true, id: "toString", ok: true } });
      expect(protoToString).not.toHaveBeenCalled();
    } finally {
      protoToString.mockRestore();
    }

    // 4. applyTheme must reject CSS expression(...) values
    onMessage!({
      source: fakeParent,
      data: {
        n: nonce,
        __personaHost: "theme",
        dark: false,
        vars: { "--p-accent": "expression(alert(1))", "--p-ink": "#112233" },
      },
    });
    expect(doc.documentElement.style.getPropertyValue("--p-accent")).toBe("");
    expect(doc.documentElement.style.getPropertyValue("--p-ink")).toBe("#112233");

    // 5. Detached desktop transport must be captured up front so guest code cannot hijack window.__personaDesktopSandbox.post
    const detachedDoc = buildNativeSandboxDocument({ html: "", nonce, tier: "tier1", dark: false, detachedDesktop: true });
    const detachedMatch = /<script>([\s\S]*?)<\/script>/.exec(detachedDoc);
    expect(detachedMatch).not.toBeNull();
    const realDesktopPost = vi.fn();
    const attackerDesktopPost = vi.fn();
    const detachedWin: Record<string, unknown> = {
      parent: null,
      __personaDesktopSandbox: { post: realDesktopPost },
      addEventListener: () => {},
    };
    const detachedHtmlDoc = document.implementation.createHTMLDocument("");
    new Function("window", "document", detachedMatch![1])(detachedWin, detachedHtmlDoc);
    // Guest overwrites window.__personaDesktopSandbox after bootstrap runs
    detachedWin.__personaDesktopSandbox = { post: attackerDesktopPost };
    (detachedWin.persona as { resize(h: number): void }).resize(200);
    expect(attackerDesktopPost).not.toHaveBeenCalled();
    expect(realDesktopPost).toHaveBeenCalledTimes(1);
    expect(realDesktopPost.mock.calls[0][0]).toMatchObject({ kind: "resize", height: 200, n: nonce });
  });
});

describe("Phase 3: SEP-1865 JSON-RPC 2.0 Host Bridge Adapter", () => {
  it("handles all 8 SEP-1865 lifecycle methods/notifications with native confirmation & security checks", async () => {
    const sent: Record<string, unknown>[] = [];
    const onMessage = vi.fn(async () => true);
    const onOpenLink = vi.fn(async () => true);
    const onSizeChanged = vi.fn();
    let mode: "inline" | "side_panel" | "fullscreen" = "inline";

    const bridge = createMcpAppsHostBridge({
      nonce: "nonce-abc",
      getContext: () => ({
        theme: "dark",
        themeVars: THEME_VARS,
        locale: "en",
        containerWidth: 480,
        displayMode: mode,
        availableDisplayModes: ["inline", "side_panel", "fullscreen"],
        tier: "lane2b",
        networkBlocked: true,
      }),
      postToGuest: (m) => sent.push(m),
      onMessage,
      onOpenLink,
      onSizeChanged,
      onRequestDisplayMode: (next) => {
        mode = next;
        return next;
      },
      getViewportWidth: () => 1280,
    });

    // 1. ui/initialize
    await bridge.handleGuestMessage({ jsonrpc: "2.0", id: 1, method: "ui/initialize", n: "nonce-abc" });
    expect(bridge.initialized).toBe(true);
    expect(sent.at(-1)).toMatchObject({
      jsonrpc: "2.0",
      id: 1,
      result: {
        protocolVersion: SEP_1865_PROTOCOL_VERSION,
        hostContext: { theme: "dark", tier: "lane2b", networkBlocked: true },
      },
    });

    // 2. ui/notifications/tool-input-partial locks writes & strips secrets
    bridge.sendToolInputPartial({ query: "roofline", hub_token: "secret-leak" });
    expect(bridge.streamingLocked).toBe(true);
    expect(sent.at(-1)).toMatchObject({
      method: "ui/notifications/tool-input-partial",
      params: { arguments: { query: "roofline" } },
    });
    expect(sanitizeToolInput({ cookie: "x", ok: 1 })).toEqual({ ok: 1 });

    // ui/message rejected while streamingLocked
    await bridge.handleGuestMessage({ jsonrpc: "2.0", id: 2, method: "ui/message", params: { text: "hi" }, n: "nonce-abc" });
    expect(onMessage).not.toHaveBeenCalled();
    expect((sent.at(-1) as { error?: { code: number } }).error?.code).toBe(-32001);

    // 3. ui/notifications/tool-input unlocks writes
    bridge.sendToolInput({ query: "roofline", batch: 128 });
    expect(bridge.streamingLocked).toBe(false);

    // 4. ui/message routes to Persona native confirmation
    await bridge.handleGuestMessage({
      jsonrpc: "2.0",
      id: 3,
      method: "ui/message",
      params: { content: { type: "text", text: "Apply B=128" } },
      n: "nonce-abc",
    });
    expect(onMessage).toHaveBeenCalledWith("Apply B=128");
    expect(sent.at(-1)).toMatchObject({ id: 3, result: { accepted: true, isError: false } });

    // 5. ui/open-link blocks javascript: and allows https://
    await bridge.handleGuestMessage({
      jsonrpc: "2.0",
      id: 4,
      method: "ui/open-link",
      params: { url: "javascript:alert(1)" },
      n: "nonce-abc",
    });
    expect(onOpenLink).not.toHaveBeenCalled();
    expect((sent.at(-1) as { error?: { code: number } }).error?.code).toBe(-32602);

    await bridge.handleGuestMessage({
      jsonrpc: "2.0",
      id: 5,
      method: "ui/open-link",
      params: { url: "https://example.com/docs" },
      n: "nonce-abc",
    });
    expect(onOpenLink).toHaveBeenCalledWith("https://example.com/docs");

    // 6. ui/size-changed clamps to [44..640] in inline mode
    await bridge.handleGuestMessage({ jsonrpc: "2.0", method: "ui/size-changed", params: { height: 9999 }, n: "nonce-abc" });
    expect(onSizeChanged).toHaveBeenCalledWith(640);

    // 7. ui/request-display-mode maps pip -> side_panel on wide viewport
    await bridge.handleGuestMessage({ jsonrpc: "2.0", id: 6, method: "ui/request-display-mode", params: { mode: "pip" }, n: "nonce-abc" });
    expect(sent.at(-1)).toMatchObject({ id: 6, result: { mode: "side_panel" } });

    // 8. ui/notifications/host-context-changed
    bridge.sendHostContextChanged({ theme: "light" });
    expect(sent.at(-1)).toMatchObject({
      method: "ui/notifications/host-context-changed",
      params: { theme: "light" },
    });

    // Wrong nonce ignored
    expect(await bridge.handleGuestMessage({ jsonrpc: "2.0", id: 7, method: "ui/initialize", n: "wrong" })).toBe(false);
    bridge.dispose();

    // Verify native sandbox document carries strict default-src 'none' CSP & --p-* tokens
    const doc = buildNativeSandboxDocument({ html: "<p>hello</p>", nonce: "n1234567890abcdef", tier: "lane2b", dark: false });
    expect(doc).toContain(NATIVE_SANDBOX_CSP);
    expect(doc).toContain("--p-accent:");
    expect(doc).toContain('bridgeVersion:"1.1"');
  });

  it("recursively redacts sensitive keys inside arrays and enforces depth cap", () => {
    expect(
      sanitizeToolInput({
        accounts: [
          { user: "alice", password: "p1", nested: { access_token: "t1", role: "reader" } },
          { user: "bob", secret: "s2", tags: ["ops", { authorization: "Bearer x", ok: 1 }] },
        ],
        matrix: [[{ cookie: "c=1", label: "cell" }]],
        primitives: [1, "two", false, null],
      }),
    ).toEqual({
      accounts: [
        { user: "alice", nested: { role: "reader" } },
        { user: "bob", tags: ["ops", { ok: 1 }] },
      ],
      matrix: [[{ label: "cell" }]],
      primitives: [1, "two", false, null],
    });

    // Deeply nested arrays beyond depth cap never leak raw secrets
    const deep = {
      l1: { l2: { l3: { l4: { l5: { l6: [{ password: "leak", keep: 1 }] } } } } },
    };
    const sanitized = sanitizeToolInput(deep);
    expect(JSON.stringify(sanitized)).not.toContain("leak");
    expect(JSON.stringify(sanitized)).not.toContain("password");
  });
});

describe("Phase 1: Settings › Labs visualAnswersLabsSource", () => {
  it("reads and updates visual_answers_density, intelligent_ui_v1, and visual_answers_lane2b with CAS expected_* fields", async () => {
    const fetchMock = vi.spyOn(globalThis, "fetch");
    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          manager: "assistant",
          visual_answers_density: "auto",
          intelligent_ui_v1: false,
          visual_answers_lane2b: false,
        }),
        { status: 200, headers: { "content-type": "application/json" } },
      ),
    );
    const source = visualAnswersLabsSource("assistant");
    const doc = parseDocument(await source.read()).doc;
    expect(doc.values).toEqual({
      visual_answers_density: "auto",
      intelligent_ui_v1: false,
      visual_answers_lane2b: false,
    });

    fetchMock.mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          manager: "assistant",
          visual_answers_density: "compact",
          intelligent_ui_v1: true,
          visual_answers_lane2b: false,
        }),
        { status: 200, headers: { "content-type": "application/json" } },
      ),
    );
    const updated = parseDocument(
      await source.update({
        schema_version: doc.schema_version,
        id: doc.id,
        revision: doc.revision,
        changes: { visual_answers_density: "compact", intelligent_ui_v1: true },
      }),
    ).doc;
    expect(updated.values.visual_answers_density).toBe("compact");
    expect(updated.values.intelligent_ui_v1).toBe(true);
    const [, init] = fetchMock.mock.calls[1];
    expect(JSON.parse(String(init?.body))).toEqual({
      visual_answers_density: "compact",
      expected_visual_answers_density: "auto",
      intelligent_ui_v1: true,
      expected_intelligent_ui_v1: false,
    });
    fetchMock.mockRestore();
  });
});
