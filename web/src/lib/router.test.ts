import { describe, expect, it, vi } from "vitest";
// the feature modules (the health page is one: docs/web/web.md "Modules")
import { MODULES } from "../modules";
import { clearAtQuery } from "./chat-scroll-fsm";
import { cardState, focusedCard, focusedCardKey } from "./card-focus";
import { navigate, parse, routePath, showsSession, subscribeRoute, syncRouteAfterReplace } from "./router";
// the health module, when this run has it (the core-only lane, #13932, runs with no module)
const HEALTH = MODULES.some((m) => m.id === "health");

describe("showsSession", () => {
  it("knows an agent's chat by its own address and by its tab's (#3405)", () => {
    expect(showsSession(parse("/s/mac/s1"), "mac", "s1")).toBe(true);
    expect(showsSession(parse("/t/mac/space/slot/s1"), "mac", "s1")).toBe(true);
    expect(showsSession(parse("/s/mac/s2"), "mac", "s1")).toBe(false);
    expect(showsSession(parse("/t/other/space/slot/s1"), "mac", "s1")).toBe(false);
    expect(showsSession(parse("/t/mac/space/slot"), "mac", "s1")).toBe(false);
    expect(showsSession(parse("/todos"), "mac", "s1")).toBe(false);
  });
});

it("opens a request by its own id without inventing a session", () => {
  expect(parse("/requests/request-one")).toEqual({ name: "request", id: "request-one" });
  expect(showsSession(parse("/requests/request-one"), "example-computer", "")).toBe(false);
});

it("keeps safe UI when replacing a deep link with its SPA route", () => {
  const replaceState = vi.fn();
  vi.stubGlobal("location", new URL("https://hub.example.test/s/m1/abc?safe_ui=1"));
  vi.stubGlobal("history", { state: null, replaceState });
  try {
    navigate("/persona/c1?at=i1%230#latest", true);
    expect(replaceState).toHaveBeenCalledWith(null, "", "/persona/c1?at=i1%230&safe_ui=1#latest");
  } finally {
    vi.unstubAllGlobals();
  }
});

describe("a Persona chat opened at a message (#6283)", () => {
  it("reads ?at= and writes it back", async () => {
    const { href } = await import("./router");
    const r = parse("/persona/c1", "?machine=server&at=i1%230");
    expect(r).toEqual({ name: "persona", sid: "c1", mid: "server", at: "i1#0" });
    expect(href(r)).toBe("/persona/c1?machine=server&at=i1%230");
    expect(parse("/persona/c1", "")).toEqual({ name: "persona", sid: "c1" });
  });

  it("notifies subscribeRoute listeners when clearAtQuery runs with syncRouteAfterReplace", () => {
    let url = "https://example.test/persona/c1?at=u1%230";
    const fakeWin = {
      location: { get href() { return url; } } as Location,
      history: {
        state: null,
        replaceState(_s: unknown, _t: string, next: string) {
          url = new URL(next, "https://example.test").href;
        },
      } as unknown as History,
    };
    const listener = vi.fn();
    const unsub = subscribeRoute(listener);
    try {
      expect(clearAtQuery(fakeWin, "other#0", syncRouteAfterReplace)).toBe(false);
      expect(listener).not.toHaveBeenCalled();

      expect(clearAtQuery(fakeWin, "u1#0", syncRouteAfterReplace)).toBe(true);
      expect(url).toBe("https://example.test/persona/c1");
      expect(listener).toHaveBeenCalledTimes(1);
    } finally {
      unsub();
    }
  });

  it("updates history.state and notifies listeners when navigate targets a card on the current route", () => {
    let state: unknown = { personaInboxSteps: 2 };
    const replaceState = vi.fn((next: unknown) => { state = next; });
    const pushState = vi.fn((next: unknown) => { state = next; });
    vi.stubGlobal("location", { pathname: "/persona/c1", search: "" });
    vi.stubGlobal("history", { get state() { return state; }, replaceState, pushState });
    const listener = vi.fn();
    const unsub = subscribeRoute(listener);
    try {
      // Non-card state on the same URL stays a no-op so Back step markers are not re-notified.
      navigate({ name: "persona", sid: "c1" }, false, { personaInboxSteps: 3 });
      expect(replaceState).not.toHaveBeenCalled();
      expect(pushState).not.toHaveBeenCalled();
      expect(listener).not.toHaveBeenCalled();

      // Same-URL card targeting updates history.state (preserving other fields) and notifies route subscribers.
      const first = cardState("ix-2");
      navigate({ name: "persona", sid: "c1" }, false, first);
      expect(pushState).not.toHaveBeenCalled();
      expect(replaceState).toHaveBeenCalledTimes(1);
      expect(listener).toHaveBeenCalledTimes(1);
      expect(focusedCard(state)).toBe("ix-2");
      expect((state as Record<string, unknown>).personaInboxSteps).toBe(2);
      const firstKey = focusedCardKey(state);

      // Re-clicking even the same card produces a new focus key so the carousel can snap back.
      const second = cardState("ix-2");
      navigate({ name: "persona", sid: "c1" }, false, second);
      expect(replaceState).toHaveBeenCalledTimes(2);
      expect(listener).toHaveBeenCalledTimes(2);
      expect(focusedCardKey(state)).not.toBe(firstKey);
    } finally {
      unsub();
      vi.unstubAllGlobals();
    }
  });
});

describe("the Inbox's History tab (#22964)", () => {
  it("has an address of its own, landing on a record when one is named", () => {
    expect(parse("/inbox", "?view=history")).toEqual({ name: "inbox", view: "history" });
    expect(parse("/inbox", "?view=history&focus=ntf_1")).toEqual({ name: "inbox", view: "history", focus: "ntf_1" });
    expect(routePath({ name: "inbox", view: "history" })).toBe("/inbox?view=history");
    expect(routePath({ name: "inbox", view: "history", focus: "run:r 1" })).toBe("/inbox?view=history&focus=run%3Ar%201");
    expect(parse("/inbox", "?view=history&focus=run%3Ar%201")).toEqual({ name: "inbox", view: "history", focus: "run:r 1" });
    // an opened item is the list's
    expect(parse("/inbox/item_1", "?view=history")).toEqual({ name: "inbox", id: "item_1" });
  });
  it("is where the former Notifications page's addresses go", () => {
    expect(parse("/notifications")).toEqual({ name: "inbox", view: "history" });
    expect(parse("/notifications/ntf_1")).toEqual({ name: "inbox", view: "history", focus: "ntf_1" });
  });
});

describe("an address that is no page (web usability audit item 42)", () => {
  it("is not found, keeping the address as it came, instead of Overview", async () => {
    const { routePath } = await import("./router");
    expect(parse("/foo-bar-unknown")).toEqual({ name: "not-found", path: "/foo-bar-unknown" });
    expect(parse("/foo", "?x=1")).toEqual({ name: "not-found", path: "/foo?x=1" });
    expect(parse("/foo", "x=1")).toEqual({ name: "not-found", path: "/foo?x=1" });
    // a link missing the part that names the thing
    for (const path of ["/s/mac", "/t/mac/space", "/requests", "/space/mac", "/extension/x"]) expect(parse(path).name).toBe("not-found");
    expect(routePath(parse("/foo-bar-unknown"))).toBe("/foo-bar-unknown");
  });

  it("leaves every page's own address alone", () => {
    expect(parse("/")).toEqual({ name: "persona" });
    expect(parse("/overview")).toEqual({ name: "home" });
    expect(parse("/notifications/record")).toEqual({ name: "inbox", view: "history", focus: "record" });
    expect(parse("/plugin/example/page")).toEqual(parse("/extension/example/page"));
    for (const [path, name] of [
      ["/s/m/session", "session"], ["/t/m/space/slot", "tab"], ["/requests/request", "request"],
      ["/lark-oauth", "lark-oauth"], ["/review-center", "review-center"], ["/tracks/new", "track-new"],
      ["/starred", "starred"], ["/published", "published"], ["/artifacts/sign-in", "artifact-sign-in"],
      ["/file", "file-open"], ["/space/m/work", "space"], ["/shell", "shell"], ["/compare/pair", "compare"],
      ["/split", "split"], ["/extension/example/page", "extension"], ["/tasks", "tasks"],
    ]) expect(parse(path).name, path).toBe(name);
    for (const path of ["/inbox", "/inbox/nope", "/messages", "/messages/oc_1", "/kb", "/kb/x/y", "/todos", "/settings", "/machines", "/machines/nope", "/a", "/a/nope", "/agents", "/agents/archived", "/history", ...(HEALTH ? ["/health"] : []), "/routines", "/assistant", "/terminal", "/subscriptions", "/workspace-board", "/plugin/x/y", "/persona/new", "/authorize-browser"]) {
      expect(parse(path).name, path).not.toBe("not-found");
    }
  });

  it("parses and serializes task report routes (#32747)", () => {
    const route = parse("/report/t1/rpt_abc123", "manager=assistant");
    expect(route).toEqual({ name: "report", todoId: "t1", reportId: "rpt_abc123", manager: "assistant" });
    expect(routePath(route)).toBe("/report/t1/rpt_abc123?manager=assistant");
    expect(parse("/report/t1/rpt_x")).toEqual({ name: "report", todoId: "t1", reportId: "rpt_x" });
  });

  it("parses authorize-browser from path or hash fragment (#19490)", async () => {
    const { routePath } = await import("./router");
    expect(parse("/authorize-browser", "?request=req-1")).toEqual({ name: "authorize-browser", request: "req-1" });
    expect(parse("/", "", "#/authorize-browser?request=req-2")).toEqual({ name: "authorize-browser", request: "req-2" });
    expect(parse("/", "", "#/authorize-browser")).toEqual({ name: "authorize-browser" });
    expect(routePath({ name: "authorize-browser", request: "req-1" })).toBe("/authorize-browser?request=req-1");
  });

  it("parses /artifacts/sign-in with return_to", () => {
    expect(parse("/artifacts/sign-in", "?return_to=%2Fs%2Ftok_1%2Fsub%3Fa%3D1")).toEqual({
      name: "artifact-sign-in",
      returnTo: "/s/tok_1/sub?a=1",
    });
    expect(parse("/artifacts/sign-in")).toEqual({ name: "artifact-sign-in" });
    expect(routePath({ name: "artifact-sign-in", returnTo: "/s/tok_1/" })).toBe("/artifacts/sign-in?return_to=%2Fs%2Ftok_1%2F");
    expect(routePath({ name: "artifact-sign-in" })).toBe("/artifacts/sign-in");
    expect(parse("/artifacts/other").name).toBe("not-found");
  });
});

describe("the core's addresses (core/module-host.ts CORE_PATHS)", () => {
  it("lists every first segment parse routes, so no module can take one", async () => {
    const { readFileSync } = await import("node:fs");
    const { CORE_PATHS } = await import("../core/module-host");
    const source = readFileSync(new URL("./router.ts", import.meta.url), "utf8");
    const parse = source.slice(source.indexOf("export function parse("), source.indexOf("export function routeAt("));
    const segments = [...parse.matchAll(/p\[0\] === "([^"]+)"/g)].map((m) => m[1]!);
    expect(segments.length).toBeGreaterThan(20);
    expect(segments.filter((x) => !CORE_PATHS.has(x))).toEqual([]);
    for (const x of ["persona", "j"]) expect(CORE_PATHS.has(x)).toBe(true); // assistantPath
  });

  it("lists nothing parse does not route, but what the hub serves beside the app", async () => {
    const { readFileSync } = await import("node:fs");
    const { CORE_PATHS } = await import("../core/module-host");
    const source = readFileSync(new URL("./router.ts", import.meta.url), "utf8");
    const parse = source.slice(source.indexOf("export function parse("), source.indexOf("export function routeAt("));
    const segments = new Set([...parse.matchAll(/p\[0\] === "([^"]+)"/g)].map((m) => m[1]!));
    // assistantPath's segments, and the hub's own addresses next to the app's (its API, sign-in, shared pages, the admin
    // UI, static files). The live screen's /screen is the screen-share module's page of its own (standalonePages).
    const beside = new Set(["persona", "j", "api", "login", "share", "admin", "assets"]);
    expect([...CORE_PATHS].filter((x) => !segments.has(x) && !beside.has(x))).toEqual([]);
  });
});

describe("the Terminal page's address (/shell)", () => {
  it("names a computer and one of its shells, or neither, and spells it back the same way", () => {
    expect(parse("/shell")).toEqual({ name: "shell" });
    expect(parse("/shell/mac")).toEqual({ name: "shell", mid: "mac" });
    expect(parse("/shell/mac/pane%3Aw9%3Ap1")).toEqual({ name: "shell", mid: "mac", id: "pane:w9:p1" });
    for (const path of ["/shell", "/shell/mac", "/shell/mac/pane%3Aw9%3Ap1"]) expect(routePath(parse(path))).toBe(path);
    expect(routePath({ name: "shell", mid: "my mac", id: "pane:w9:p1" })).toBe("/shell/my%20mac/pane%3Aw9%3Ap1");
    // a shell without its computer names nothing: the page itself
    expect(routePath({ name: "shell", id: "pane:w9:p1" })).toBe("/shell");
  });
});
