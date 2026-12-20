// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setLinkPrefetcher } from "../lib/link-more";
import { LinkManager } from "../lib/manager-choice";
import { closePanel, getPanel } from "../lib/panel";
import { applyCompleteSessions, getState, updateTodoCache } from "../lib/store";
import type { Todo } from "../lib/todos";
import type { Session } from "../lib/types";
import { Markdown } from "./Markdown";

const api = vi.hoisted(() => vi.fn());
vi.mock("../lib/api", async (original) => ({
  ...(await original<typeof import("../lib/api")>()),
  api: (...args: unknown[]) => api(...args),
}));

const id = "todo_release";
const taskPath = `/todos/${id}`;
const taskURL = location.origin + taskPath;
const docURL = "https://example.feishu.cn/docx/Example";
const shortConversationId = "agy-12345678";
const conversationId = shortConversationId + "-aaaa-bbbb-cccc-0123456789ab";
const agentId = "example-agent";
const agentPath = `/s/computer/${agentId}`;
const sessionURL = `persona://session/computer/${agentId}`;

function todo(title: string, manager?: string): Todo {
  return { id, title, manager, created_at: "", updated_at: "" };
}

function session(session_id: string, title: string, fields: Partial<Session> = {}): Session {
  return { machine_id: "computer", session_id, title, cwd: "", status: "idle", ...fields };
}

describe("inline Markdown links", () => {
  let root: Root;
  let host: HTMLDivElement;

  beforeEach(() => {
    vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
    api.mockClear();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    closePanel();
    setLinkPrefetcher(() => {});
    Object.assign(getState(), { assistant: null, sessions: {}, sessionSummaries: [] });
    updateTodoCache(() => ({ todos: [] }));
    vi.unstubAllGlobals();
  });

  async function draw(text: string, opts: { manager?: string; mid?: string; outward?: boolean; sharePreview?: boolean } = {}) {
    await act(async () => root.render(
      <LinkManager.Provider value={opts.manager}>
        <Markdown text={text} mid={opts.mid} outward={opts.outward} sharePreview={opts.sharePreview} />
      </LinkManager.Provider>,
    ));
    return [...host.querySelectorAll<HTMLAnchorElement>("a")];
  }

  it("keeps each object glyph with the first grapheme, including a formatted label", async () => {
    const links = await draw([
      `[Review the release](${taskURL})`,
      `[**👩🏽‍💻 Agent chat**](${location.origin}/s/computer/session)`,
      `[Planning chat](${location.origin}/persona/planning)`,
      `[Release notes](${docURL})`,
      "[Web page](https://example.com/todos/todo_release)",
    ].join(" "));
    expect(links.map((link) => link.textContent))
      .toEqual(["Review the release", "👩🏽‍💻 Agent chat", "Planning chat", "Release notes", "Web page"]);
    for (const link of links.slice(0, 4)) {
      expect(link.querySelector(".path-link-start > svg[aria-hidden='true']")).not.toBeNull();
    }
    expect(links[1].querySelector("strong > .path-link-start")?.textContent).toBe("👩🏽‍💻");
    expect(links[4].querySelector("svg")).toBeNull();
  });

  it("scopes the hover and focus fills to direct and word-flow link code", async () => {
    const links = await draw("[`file.go:123`](./file.go#L123) [`other.go:8`](./other.go#L8)");
    const codes = links.map((link) => link.querySelector("code")!);
    const wrapper = document.createElement("span");
    wrapper.setAttribute("data-wf-key", "example");
    codes[1].replaceWith(wrapper);
    wrapper.append(codes[1]);

    const stylesheet = document.createElement("style");
    stylesheet.textContent = readFileSync(resolve(import.meta.dirname, "markdown-links.css"), "utf8");
    document.head.append(stylesheet);
    try {
      const rules = [...stylesheet.sheet!.cssRules].filter((rule): rule is CSSStyleRule => rule instanceof CSSStyleRule);
      const rest = rules.find((rule) => rule.style.getPropertyValue("background-color") === "var(--hover)")!;
      const active = rules.find((rule) => rule.style.getPropertyValue("background-color") === "var(--hover-2)")!;
      const activeSelector = active.selectorText;
      expect(activeSelector).toContain(":hover");
      expect(activeSelector).toContain(":focus-visible");
      // Use attributes for interaction states that jsdom does not simulate.
      const selector = activeSelector.replaceAll(":hover", "[data-hover]").replaceAll(":focus-visible", "[data-focus]");
      for (const [i, link] of links.entries()) {
        expect(codes[i].matches(rest.selectorText)).toBe(true);
        expect(codes[i].matches(selector)).toBe(false);
        for (const state of ["data-hover", "data-focus"]) {
          link.setAttribute(state, "");
          expect(codes[i].matches(selector)).toBe(true);
          expect(codes[1 - i].matches(selector)).toBe(false);
          link.removeAttribute(state);
        }
      }
    } finally {
      stylesheet.remove();
    }
  });

  it("uses the cached title for bare IDs and URLs and follows cache changes without a read", async () => {
    const links = await draw(`[${id}](${taskURL}) [${taskPath}](${taskURL}) ${taskURL}`);
    expect(links.map((link) => link.textContent)).toEqual([id, taskPath, taskURL]);
    act(() => updateTodoCache(() => ({ todos: [todo("Review the release")] })));
    for (const link of links) {
      expect(link.textContent).toBe("Review the release");
      expect(link.title).toBe(id);
      expect(link.href).toBe(taskURL);
    }
    act(() => updateTodoCache(() => ({ todos: [todo(" ")] })));
    expect(links.map((link) => link.textContent)).toEqual([id, taskPath, taskURL]);
    expect(api).not.toHaveBeenCalled();
  });

  it("uses the link's manager before the chat's and preserves written and code labels", async () => {
    updateTodoCache(() => ({ todos: [todo("Other title", "other"), todo("Chat title", "chat")] }));
    const links = await draw([
      `[${id}](${taskURL})`,
      `[${id}](${taskURL}?manager=other)`,
      `[${id}](${taskURL}?manager=missing)`,
      `[Written label](${taskURL})`,
      `[\`${id}\`](${taskURL})`,
    ].join(" "), { manager: "chat" });
    expect(links.map((link) => link.textContent)).toEqual(["Chat title", "Other title", id, "Written label", id]);
    const code = links[4].querySelector(":scope > code");
    expect(code?.textContent).toBe(id);
    expect(code?.hasAttribute("data-copy-code")).toBe(false);
    const [unscoped] = await draw(`[${id}](${taskURL})`);
    expect(unscoped.textContent).toBe("Other title");
    expect(api).not.toHaveBeenCalled();
  });

  it("keeps document prefetch, modified clicks, and the reader's title and manager", async () => {
    const prefetch = vi.fn();
    setLinkPrefetcher(prefetch);
    const [link] = await draw(`[Release notes](${docURL})`, { manager: "editor" });
    act(() => link.dispatchEvent(new MouseEvent("pointerover", { bubbles: true })));
    expect(prefetch).toHaveBeenCalledExactlyOnceWith(docURL, "editor");
    act(() => expect(link.dispatchEvent(new MouseEvent("click", { ctrlKey: true, bubbles: true, cancelable: true }))).toBe(true));
    expect(getPanel()).toBeNull();
    act(() => link.click());
    expect(getPanel()).toMatchObject({ kind: "link", url: docURL, title: "Release notes", manager: "editor" });
  });

  it("follows conversation titles from the cache for IDs, paths and URLs", async () => {
    const path = `/persona/${conversationId}`;
    const shortPath = `/persona/${shortConversationId}`;
    const url = location.origin + path;
    const row = session(conversationId, "Claude Code", { assistant: true });
    getState().assistant = { machine_id: "computer", conversations: [row] };
    const links = await draw([
      `[${conversationId}](${path})`,
      `[${shortConversationId}](${shortPath})`,
      `[${shortConversationId}](${path})`,
      `[${path}](${url})`,
      `[${url}](${path})`,
      url,
    ].join(" "));
    const labels = [conversationId, shortConversationId, shortConversationId, path, url, url];
    expect(links.map((link) => link.textContent)).toEqual(labels);

    act(() => applyCompleteSessions([{ ...row, title: " Plan the garden " }]));
    expect(links.map((link) => link.textContent)).toEqual(labels.map(() => "Plan the garden"));
    expect(links.map((link) => link.title))
      .toEqual([conversationId, shortConversationId, conversationId, conversationId, conversationId, conversationId]);
    expect(links.map((link) => link.href)).toEqual([url, location.origin + shortPath, url, url, url, url]);

    act(() => applyCompleteSessions([{ ...row, title: " " }]));
    expect(links.map((link) => link.textContent)).toEqual(labels);
    expect(api).not.toHaveBeenCalled();
  });

  it("requires a unique conversation prefix and gives an exact row priority over longer IDs", async () => {
    const short = "12345678";
    const row = session(short + "-aaaa", "Plan the garden", { assistant: true });
    getState().assistant = { machine_id: "computer", conversations: [row] };
    getState().sessionSummaries = [
      row,
      session(short + "-bbbb", " ", { assistant: true }),
      session("abcdefg-aaaa", "Walk to the garden", { assistant: true }),
    ];
    const [ambiguous, unique, tooShort] = await draw(
      `[${short}](/persona/${short}) [${short}-a](/persona/${short}-a) [abcdefg](/persona/abcdefg)`,
    );
    expect(ambiguous.textContent).toBe(short);
    expect(unique.textContent).toBe("Plan the garden");
    expect(tooShort.textContent).toBe("abcdefg");

    act(() => applyCompleteSessions([session(short, "Exact chat", { assistant: true })]));
    expect(ambiguous.textContent).toBe("Exact chat");
    act(() => applyCompleteSessions([session(short, "assistant", { assistant: true })]));
    expect(ambiguous.textContent).toBe(short);
    expect(api).not.toHaveBeenCalled();
  });

  it("scopes conversation lookup to the named manager and computer", async () => {
    const path = `/persona/${conversationId}`;
    getState().assistant = {
      machine_id: "computer", manager: "chat", conversations: [session(conversationId, "Chat title")],
    };
    getState().sessions = {
      remote: [session(conversationId, "Remote title", { assistant: true, machine_id: "remote", manager: "other" })],
    };
    getState().sessionSummaries = [session(conversationId, "Default title", {
      assistant: true, machine_id: "default-computer",
    })];
    const links = await draw([
      `[${conversationId}](${path})`,
      `[${path}](${path}?manager=other&machine=remote)`,
      `[${conversationId}](${path}?manager=missing)`,
      `[${conversationId}](${path}?manager=other&machine=computer)`,
      `[${conversationId}](${path}?manager=assistant)`,
    ].join(" "), { manager: "chat" });
    expect(links.map((link) => link.textContent))
      .toEqual(["Chat title", "Remote title", conversationId, conversationId, "Default title"]);
    expect((await draw(`[${conversationId}](${path})`))[0].textContent).toBe(conversationId);
    expect(api).not.toHaveBeenCalled();
  });

  it("uses the exact computer and session for Agent and app links and follows cache updates", async () => {
    const url = location.origin + agentPath;
    getState().sessionSummaries = [
      session(agentId, "Other computer", { machine_id: "remote" }),
      session(agentId, "", { host: "herdr", slot_id: "example-slot", slot_name: "Garden notes" }),
    ];
    const links = await draw([
      `[${agentId}](${agentPath})`,
      `[${agentPath}](${sessionURL})`,
      `[${url}](${agentPath})`,
      url,
      `<${sessionURL}>`,
      `[${agentId}](/s/constructor/${agentId})`,
      `[${agentId}](https://example.com${agentPath})`,
    ].join(" "));
    expect(links.map((link) => link.textContent))
      .toEqual(["Garden notes", "Garden notes", "Garden notes", "Garden notes", "Garden notes", agentId, agentId]);
    for (const link of links.slice(0, 5)) {
      expect(link.title).toBe(agentId);
      expect(link.href).toBe(url);
    }
    const detail = session(agentId, "Review the trail", { rev: 2 });
    act(() => applyCompleteSessions([detail]));
    expect(links.slice(0, 5).map((link) => link.textContent)).toEqual(Array(5).fill("Review the trail"));
    act(() => applyCompleteSessions([detail], [], {
      sessionSummaries: [session(agentId, "Check the trail map", { rev: 3 })],
    }));
    expect(links.slice(0, 5).map((link) => link.textContent)).toEqual(Array(5).fill("Check the trail map"));
    expect(api).not.toHaveBeenCalled();
  });

  it("preserves authored text and code labels for conversations and sessions", async () => {
    getState().sessions = {
      computer: [session(conversationId, "Plan the garden", { assistant: true }), session(agentId, "Review the trail")],
    };
    const targets = [
      [shortConversationId, `/persona/${conversationId}`],
      [agentId, agentPath],
      [agentId, sessionURL],
    ];
    const links = await draw(targets.flatMap(([sid, href]) => [
      `[Written label](${href})`,
      `[\`${sid}\`](${href})`,
    ]).join(" "));
    expect(links.map((link) => link.textContent))
      .toEqual(targets.flatMap(([sid]) => ["Written label", sid]));
    for (const [i, [sid]] of targets.entries()) {
      expect(links[2 * i + 1].querySelector("code")?.textContent).toBe(sid);
    }
  });

  it("opens root-relative conversation and Agent links from a machine chat without probing files", async () => {
    vi.useFakeTimers();
    try {
      const conversationPath = `/persona/${conversationId}`;
      getState().sessions = {
        computer: [session(conversationId, "Plan the garden", { assistant: true }), session(agentId, "Review the trail")],
      };
      const links = await draw(
        `[${conversationId}](${conversationPath}) [${agentId}](${agentPath}) [Field guide](${conversationPath})`,
        { mid: "computer" },
      );
      await act(async () => vi.runOnlyPendingTimersAsync());
      expect(links.map((link) => link.getAttribute("href"))).toEqual([conversationPath, agentPath, conversationPath]);
      expect(links.map((link) => link.textContent)).toEqual(["Plan the garden", "Review the trail", "Field guide"]);
      expect(api).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  it.each([{ outward: true }, { sharePreview: true }])("keeps cached conversation and Agent titles private in %j", async (mode) => {
    getState().sessionSummaries = [
      session(conversationId, "Private garden plan", { assistant: true }),
      session(agentId, "Private trail notes"),
    ];
    const text = [
      `[${conversationId}](${location.origin}/persona/${conversationId})`,
      `[${agentId}](${location.origin}${agentPath})`,
      `[App session](${sessionURL})`,
    ].join(" ");
    const links = await draw(text, mode);
    expect(links.map((link) => link.textContent))
      .toEqual("outward" in mode ? [conversationId, agentId, "App session"] : [conversationId, agentId]);
    expect(host.textContent).toContain("App session");
    expect(host.innerHTML).not.toContain("Private ");
    expect(renderToStaticMarkup(<Markdown text={text} {...mode} />)).not.toContain("Private ");
    expect(api).not.toHaveBeenCalled();
  });

  it("keeps the written destination in outward and share preview Markdown", async () => {
    updateTodoCache(() => ({ todos: [todo("Private title")] }));
    const text = `[${id}](${taskURL}) [App](persona://task/${id})`;
    const [outward] = await draw(text, { outward: true });
    expect(outward.textContent).toBe(id);
    expect(outward.title).toBe(taskURL);
    expect(host.querySelector("[data-outward-host]")).not.toBeNull();
    const links = await draw(text, { sharePreview: true });
    expect(links).toHaveLength(1);
    expect(links[0].textContent).toBe(id);
    expect(links[0].href).toBe(taskURL);
    expect(links[0].querySelector("svg")).toBeNull();
    expect(renderToStaticMarkup(<Markdown text={text} sharePreview />)).not.toContain("Private title");
    expect(api).not.toHaveBeenCalled();
  });
});
