// @vitest-environment jsdom
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { pathPattern } from "../error-reports";
import { parse } from "../router";
import { TABS } from "../../views/settings/nav";
import { actionOf, chatOf, controlOf, entryBuild, inComposer, OP_BY_REQUEST, OP_BY_TESTID, pageType, regionOf, REQUEST_OP, SETTINGS_TABS, testidOp, typingTarget } from "./names";

// The contract's shapes (design B6): what the manager accepts as a page type and an operation name.
const PAGE = /^[a-z][a-z0-9-]*(\.[a-z]+|\/[a-z0-9-]+)?$/;
const OP = /^(?:nav|[a-z][a-z_]*\.[a-z_]+)$/;

const html = (markup: string) => {
  document.body.innerHTML = markup;
  return document.body;
};

function sources(dir: string, out: string[] = []): string[] {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name);
    if (e.isDirectory()) sources(p, out);
    else if (/\.tsx$/.test(e.name) && !/\.test\.tsx$/.test(e.name)) out.push(p);
  }
  return out;
}

describe("page types", () => {
  const type = (path: string, search = "", modules: string[] = []) => pageType(parse(path, search), search, modules);

  it("are the route's name, never an id", () => {
    expect(type("/s/mac-1/sess-9", "view=term")).toBe("session.term");
    expect(type("/s/mac-1/sess-9")).toBe("session");
    expect(type("/persona/conv-1")).toBe("assistant");
    expect(type("/inbox/item-77")).toBe("inbox");
    for (const page of [type("/s/mac-1/sess-9", "view=chat"), type("/inbox/item-77"), type("/persona/conv-1")]) {
      expect(page).not.toMatch(/mac-1|sess-9|item-77|conv-1/);
    }
  });

  it("keep a settings category and a built-in module, nothing else", () => {
    expect(type("/settings", "tab=labs")).toBe("settings/labs");
    expect(type("/settings", "tab=a-secret-name")).toBe("settings");
    expect(pageType({ name: "module", module: "health", base: "/health", path: [] }, "", ["health"])).toBe("module/health");
    expect(pageType({ name: "module", module: "private-thing", base: "/x", path: [] }, "", ["health"])).toBe("module");
    expect(pageType({ name: "extension", extension: "corp-tool", ui: "main" }, "", [])).toBe("extension");
  });

  it("match the shape the manager accepts", () => {
    for (const tab of SETTINGS_TABS) expect(`settings/${tab}`).toMatch(PAGE);
    for (const p of ["/", "/s/m/s?view=chat", "/t/m/sp/sl/s", "/todos", "/workspace-board", "/settings", "/review-center", "/agents"]) {
      const [path, search = ""] = p.split("?");
      expect(type(path!, search, [])).toMatch(PAGE);
    }
  });

  it("keep the settings categories nav.ts has", () => {
    expect([...SETTINGS_TABS].sort()).toEqual([...TABS].sort());
  });

  it("tell one chat from another without sending it", () => {
    expect(chatOf(parse("/s/mac-1/sess-9"))).toEqual({ mid: "mac-1", sid: "sess-9" });
    expect(chatOf(parse("/inbox"))).toBeNull();
  });
});

describe("operation names", () => {
  it("come from data-testid values components really carry", () => {
    const text = sources(join(__dirname, "..", "..")).map((f) => readFileSync(f, "utf8")).join("\n");
    // As an attribute, or through a control's testId prop (ui/atoms.tsx Button renders it as data-testid).
    const missing = Object.keys(OP_BY_TESTID).filter((id) => ![`data-testid="${id}"`, `testId="${id}"`, `testId: "${id}"`].some((form) => text.includes(form)));
    expect(missing).toEqual([]);
  });

  it("match the shape the manager accepts", () => {
    for (const name of [...Object.values(OP_BY_TESTID), ...Object.values(OP_BY_REQUEST), REQUEST_OP, "chat.switch", "chat.reply", "nav", "sidebar.expand", "main.scroll"]) {
      expect(name).toMatch(OP);
    }
  });

  it("match requests by the pattern error reports already use", () => {
    const samples: Record<string, string> = {
      "POST /sessions/:id/:id/messages": "/sessions/mac-1/sess-9/messages",
      "POST /sessions/:id/:id/interrupt": "/sessions/mac-1/sess-9/interrupt",
      "POST /sessions/:id/:id/rename": "/sessions/mac-1/sess-9/rename",
      "POST /sessions/:id/:id/fork": "/sessions/mac-1/sess-9/fork",
      "POST /sessions/:id/:id/rewind": "/sessions/mac-1/sess-9/rewind",
      "POST /sessions/:id/:id/close": "/sessions/mac-1/sess-9/close",
      "POST /interactions/:id/resolve": "/interactions/ix-1/resolve",
    };
    expect(Object.keys(samples).sort()).toEqual(Object.keys(OP_BY_REQUEST).sort());
    for (const [key, path] of Object.entries(samples)) expect(`POST ${pathPattern(path)}`).toBe(key);
  });

  it("take a testid only as a whole value in the table", () => {
    const body = html(`<div data-testid="chat-view"><button data-testid="composer-send"><span id="in">x</span></button>
      <button data-testid="title-abc123"><span id="dyn">y</span></button><button data-testid="constructor"><i id="proto"></i></button></div>`);
    expect(testidOp(body.querySelector("#in")!)).toBe("chat.send");
    expect(testidOp(body.querySelector("#dyn")!)).toBeNull();
    expect(testidOp(body.querySelector("#proto")!)).toBeNull();
  });

  it("read a region and an action from roles and landmarks, never from text", () => {
    const body = html(`
      <aside data-sidebar-root><button id="group" aria-expanded="false">Secret group</button></aside>
      <main><div role="switch" id="lab" aria-checked="true">Lab</div><a href="/x" id="link">Link</a><input id="field"></main>
      <div role="dialog"><button id="ok">OK</button></div>
      <details open><summary id="more">More</summary></details>`);
    const name = (id: string) => {
      const control = controlOf(body.querySelector(`#${id}`));
      return control ? `${regionOf(control)}.${actionOf(control)}` : null;
    };
    expect(name("group")).toBe("sidebar.expand");
    expect(name("lab")).toBe("main.toggle");
    expect(name("link")).toBe("main.link");
    expect(name("ok")).toBe("dialog.press");
    expect(name("more")).toBe("other.collapse");
    expect(actionOf(body.querySelector("#field")!)).toBeNull();
  });
});

describe("the page's build", () => {
  it("is the hash in its entry script's file name", () => {
    const href = "https://persona.example/p/s/m/s";
    expect(entryBuild(["https://persona.example/p/assets/main-6EAXKiiT.js"], href)).toBe("6EAXKiiT");
    expect(entryBuild(["./assets/fonts-AAAAAAAA.js", "./assets/main-CP3ngLnS.js"], href)).toBe("CP3ngLnS");
    expect(entryBuild(["/src/main.tsx"], href)).toBeUndefined(); // a development build
    expect(entryBuild(["./assets/main-short.js", "::bad"], href)).toBeUndefined();
  });
});

describe("typing", () => {
  it("is a key in a text field, and composer.input one in the composer", () => {
    const body = html(`<textarea id="area" data-composer-input></textarea><input id="text"><input id="box" type="checkbox">
      <div contenteditable id="edit"><span id="inside">x</span></div><button id="btn">B</button>`);
    const el = (id: string) => body.querySelector(`#${id}`);
    expect(["area", "text", "edit", "inside"].map((id) => typingTarget(el(id)))).toEqual([true, true, true, true]);
    expect(["box", "btn"].map((id) => typingTarget(el(id)))).toEqual([false, false]);
    expect(inComposer(el("area"))).toBe(true);
    expect(inComposer(el("text"))).toBe(false);
  });
});

