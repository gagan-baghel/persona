import { describe, expect, it } from "vitest";
import { pushedNotification, pushTag, pushUrl, readPushMessage } from "./sw-push";

const scope = "https://hub.example/";

describe("pushedNotification (#7459)", () => {
  it("shows a card as the phone does: the title, then the conversation and computer over what it asks", () => {
    const n = pushedNotification(
      { v: 1, kind: "interaction", title: "Needs your permission", subtitle: "Fix the login · Laptop", body: "Bash: npm test", machine_id: "laptop", session_id: "s 1", interaction_id: "ix1" },
      scope,
    );
    expect(n.title).toBe("Needs your permission");
    expect(n.options.body).toBe("Fix the login · Laptop\nBash: npm test");
    expect(n.options.tag).toBe("laptop/s 1#needs"); // the page's tag for the same agent
    expect(n.options.silent).toBe(false);
    expect(n.options.data).toEqual({ url: "https://hub.example/s/laptop/s%201", pushed: true, kind: "interaction" });
    expect(n.options.icon).toBe("https://hub.example/app-icon-192.png");
  });

  it("tags each kind as the page does, and opens what it is about", () => {
    const cases: [Record<string, unknown>, string | undefined, string][] = [
      [{ kind: "done", machine_id: "m", session_id: "s" }, "m/s#finished", "https://hub.example/s/m/s"],
      [{ kind: "reply", machine_id: "m", session_id: "s" }, "m/s#needs", "https://hub.example/s/m/s"],
      [{ kind: "interaction", interaction_id: "ix/2" }, "card:ix/2#needs", "https://hub.example/requests/ix%2F2"],
      [{ kind: "assistant", todo_id: "td1" }, "todo:td1", "https://hub.example/todos/td1"],
      [{ kind: "alert", id: "a1" }, "alert:a1", "https://hub.example/"],
      [{ kind: "alert" }, undefined, "https://hub.example/"],
      [{ kind: "test" }, "webpush-test", "https://hub.example/"],
    ];
    for (const [msg, tag, url] of cases) {
      expect(pushTag(readPushMessage(msg))).toBe(tag);
      expect(pushUrl(readPushMessage(msg), scope)).toBe(url);
    }
    expect(pushUrl(readPushMessage({ machine_id: "m", session_id: "s" }), "https://hub.example")).toBe("https://hub.example/s/m/s");
  });

  it("opens the page a push names, and nothing but an app path (#19126)", () => {
    const at = (link: string, s = scope) => pushUrl(readPushMessage({ kind: "assistant", machine_id: "m", session_id: "s", link }), s);
    expect(at("/reviews/2026-W49")).toBe("https://hub.example/reviews/2026-W49");
    expect(at("/reviews/v1.2~draft")).toBe("https://hub.example/reviews/v1.2~draft");
    expect(at(`/${"a".repeat(199)}`)).toBe(`https://hub.example/${"a".repeat(199)}`);
    for (const bad of [
      "https://evil.example/x",
      "//evil.example/x",
      "/reviews/../settings",
      "/..",
      "/reviews/..",
      "/.",
      "/reviews/.",
      "/reviews/./2026-W49",
      "/reviews//2026-W49",
      `/${"a".repeat(200)}`,
      "/reviews?id=1",
      "reviews/1",
      "",
    ]) {
      expect(at(bad), bad).toBe("https://hub.example/s/m/s");
    }
    const subpath = "https://hub.example/persona/";
    expect(at("/..", subpath)).toBe("https://hub.example/persona/s/m/s");
    expect(pushUrl(readPushMessage({ kind: "call", id: "call_9", link: "/.." }), subpath)).toBe("https://hub.example/persona/?call=call_9");
  });

  it("rings for an urgent call: under the call's tag, staying until handled, opening its conversation with the call", () => {
    const n = pushedNotification({ v: 1, kind: "call", id: "call_7", title: "加急来电", body: "云账单扣费失控", link: "/persona/conv_1" }, scope);
    expect(n.options.tag).toBe("call:call_7");
    expect(n.options.requireInteraction).toBe(true);
    expect(n.options.silent).toBe(false);
    expect(n.options.data.url).toBe("https://hub.example/persona/conv_1?call=call_7");
    expect(pushUrl(readPushMessage({ kind: "call", id: "call 8" }), scope)).toBe("https://hub.example/?call=call%208");
    expect(pushedNotification({ kind: "done", machine_id: "m", session_id: "s" }, scope).options.requireInteraction).toBeUndefined();
  });

  it("comes without a sound inside quiet hours", () => {
    expect(pushedNotification({ kind: "interaction", title: "t", quiet: true }, scope).options.silent).toBe(true);
  });

  it("is still a notification for a push it can't read: the browser revokes a subscription whose pushes show nothing", () => {
    for (const raw of [undefined, null, "text", 3, [], { kind: 5, title: {} }]) {
      const n = pushedNotification(raw, scope);
      expect(n.title).toBe("Persona");
      expect(n.options.data.url).toBe(scope);
    }
    // no title: the subtitle is the title
    expect(pushedNotification({ subtitle: "Laptop", body: "Done" }, scope)).toMatchObject({ title: "Laptop", options: { body: "Done" } });
  });

  it("keeps a long body to what a notification shows", () => {
    const n = pushedNotification({ title: "t", body: "x".repeat(2000) }, scope);
    expect(n.options.body.length).toBe(400);
    expect(n.options.body.endsWith("…")).toBe(true);
  });
});
