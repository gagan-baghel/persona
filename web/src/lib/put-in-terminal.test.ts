// Put in terminal's rules (lib/put-in-terminal.ts, docs/web/web.md "Put in terminal"): which code blocks offer it, the
// text that goes in (controls out, never a newline at its end, a console block's commands without prompts or output,
// 16 KB), which shell takes it, and when the Terminal page types it.
import { describe, expect, it } from "vitest";
import { isShellLanguage } from "../ui/code-terminal";
import type { HomeRecency } from "./home-terminal";
import {
  newTabTakesLines,
  offersPutInTerminal,
  pasteStep,
  programOf,
  PUT_LIMIT,
  putTarget,
  terminalText,
  withoutPrompts,
  type PasteFacts,
  type TargetInput,
} from "./put-in-terminal";
import type { PaneDTO, PanesResponse } from "./terminals";

describe("isShellLanguage", () => {
  it("offers it on a POSIX shell's fences only", () => {
    for (const lang of ["bash", "sh", "zsh", "fish", "shell", "console", "shell-session", "shellsession", "terminal", "Bash", "SH"])
      expect(isShellLanguage(lang), lang).toBe(true);
    for (const lang of ["", "powershell", "ps1", "python", "js", "text", "bat", "cmd", "nushell", "sql"]) expect(isShellLanguage(lang), lang).toBe(false);
  });
});

describe("offersPutInTerminal", () => {
  const all = { hub: true, fullDevice: true, setting: true, capable: 1 };
  it("is offered only when every condition holds", () => {
    expect(offersPutInTerminal(all)).toBe(true);
    expect(offersPutInTerminal({ ...all, hub: false })).toBe(false); // an older hub
    expect(offersPutInTerminal({ ...all, fullDevice: false })).toBe(false); // a watch, an answer-only device, an extension
    expect(offersPutInTerminal({ ...all, setting: false })).toBe(false); // turned off in Settings › Agents
    expect(offersPutInTerminal({ ...all, capable: 0 })).toBe(false); // no online computer keeps My terminals
  });
});

describe("terminalText", () => {
  it("keeps a command as written, without the newline that ends it", () => {
    expect(terminalText("git status\n", "bash")).toEqual({ text: "git status", lines: 1 });
    expect(terminalText("\n\n  ls -la  \n\n\n", "sh")).toEqual({ text: "  ls -la", lines: 1 });
  });

  it("turns CRLF and CR into LF, and never ends with a newline", () => {
    expect(terminalText("cd app\r\nnpm test\r\n", "bash")).toEqual({ text: "cd app\nnpm test", lines: 2 });
    expect(terminalText("a\rb\r", "bash")).toEqual({ text: "a\nb", lines: 2 });
    for (const raw of ["x\n", "x\r\n", "x\r", "x\n\n", "x \n \n"]) {
      const out = terminalText(raw, "zsh");
      expect("text" in out && /[\r\n]$/.test(out.text), JSON.stringify(raw)).toBe(false);
    }
  });

  it("drops ESC and every other control but tab and newline", () => {
    const raw = "echo \u001b[31mred\u001b[0m\u0007\u0000\tdone\u007f\u009b2J\u0008\nls";
    expect(terminalText(raw, "zsh")).toEqual({ text: "echo [31mred[0m\tdone2J\nls", lines: 2 });
    // a block cannot end a bracketed paste early
    const out = terminalText("ls\u001b[201~\nrm -rf x", "zsh");
    expect("text" in out && out.text.includes("\u001b")).toBe(false);
  });

  it("keeps a one-line command's tabs as spaces: a tab typed there is the shell's completion", () => {
    expect(terminalText("for f in a b;\tdo echo $f; done\n", "bash")).toEqual({ text: "for f in a b; do echo $f; done", lines: 1 });
    // several lines go as one bracketed paste, where a tab is text
    expect(terminalText("cat <<-EOF\n\thi\n\tEOF", "zsh")).toEqual({ text: "cat <<-EOF\n\thi\n\tEOF", lines: 3 });
  });

  it("keeps a console block's commands without their prompts", () => {
    expect(terminalText("$ npm install\n$ npm test\n", "console")).toEqual({ text: "npm install\nnpm test", lines: 2 });
    expect(terminalText("% brew update\n", "shell-session")).toEqual({ text: "brew update", lines: 1 });
    expect(terminalText("# apt update\n# apt install -y curl\n", "shellsession")).toEqual({ text: "apt update\napt install -y curl", lines: 2 });
    // a continuation under its prompt
    expect(terminalText("$ for f in *; do\n>   echo $f\n> done\n", "console")).toEqual({ text: "for f in *; do\n  echo $f\ndone", lines: 3 });
    // blank lines between commands
    expect(terminalText("$ cd app\n\n$ make\n", "console")).toEqual({ text: "cd app\nmake", lines: 2 });
  });

  it("drops a session's output: only the prompted lines are commands", () => {
    expect(terminalText("$ node --version\nv20.1.0\n", "console")).toEqual({ text: "node --version", lines: 1 });
    expect(terminalText("$ cd docs\n$ npm run dev\n\n> docs@1.0.0 dev\n> vite\n\n  Local: http://localhost:5173/\n", "console"))
      .toEqual({ text: "cd docs\nnpm run dev", lines: 2 });
    // "> " with no command above it is output, not a continuation
    expect(withoutPrompts("> quoted\n$ ls")).toBe("ls");
  });

  it("takes a \"# \" line beside \"$ \" prompts for a comment, never for a command", () => {
    expect(terminalText("$ ls\n# clean up old builds\n$ rm -rf build\n", "console")).toEqual({ text: "ls\nrm -rf build", lines: 2 });
    expect(terminalText("# install deps\n$ npm install\n", "console")).toEqual({ text: "npm install", lines: 1 });
  });

  it("leaves a block as written when its \"# \" lines may be comments over bare commands, or it has no prompt", () => {
    expect(terminalText("# install\nnpm install\n", "console")).toEqual({ text: "# install\nnpm install", lines: 2 });
    expect(terminalText("npm install\nnpm test\n", "console")).toEqual({ text: "npm install\nnpm test", lines: 2 });
  });

  it("strips prompts only in console blocks: a bash block's $ is the command's", () => {
    expect(terminalText("$ ls\n", "bash")).toEqual({ text: "$ ls", lines: 1 });
    expect(terminalText("$HOME/bin/run\n", "console")).toEqual({ text: "$HOME/bin/run", lines: 1 });
  });

  it("refuses an empty block and one over 16 KB (in UTF-8 bytes)", () => {
    expect(terminalText("\n\n", "bash")).toEqual({ refused: "empty" });
    expect(terminalText("\u001b\u0007\n", "bash")).toEqual({ refused: "empty" });
    expect(terminalText("$ \n", "console")).toEqual({ refused: "empty" });
    expect(terminalText("a".repeat(PUT_LIMIT), "bash")).toEqual({ text: "a".repeat(PUT_LIMIT), lines: 1 });
    expect(terminalText("a".repeat(PUT_LIMIT + 1), "bash")).toEqual({ refused: "too_long" });
    expect(terminalText("é".repeat(PUT_LIMIT / 2 + 1), "bash")).toEqual({ refused: "too_long" });
  });
});

describe("programOf", () => {
  it("names the program in front plainly", () => {
    expect(programOf("-zsh")).toBe("zsh");
    expect(programOf("/bin/bash")).toBe("bash");
    expect(programOf(" Fish ")).toBe("fish");
    expect(programOf(undefined)).toBe("");
  });
});

// ── targets ──

const pane = (id: string, over: Partial<PaneDTO> = {}): PaneDTO => ({ pane: id, terminal: `pane:${id}`, tab_id: id.replace(":p", ":t"), workspace_id: "w9", ...over });
const listing = (panes: PaneDTO[], home = true): PanesResponse => ({
  hosts: [{
    kind: "herdr", stream: true, control: true, new_tab: true,
    abilities: home ? { home_space: true } : {},
    workspaces: [{ id: "w1", label: "app" }, ...(home ? [{ id: "w9", label: "Persona ~/", role: "home" as const }] : [])],
    tabs: [],
    panes,
  }],
});
const recency = (order: string[] = [], pane: Record<string, string> = {}): HomeRecency => ({ order, pane });
const input = (over: Partial<TargetInput>): TargetInput => ({
  chat: { assistant: true, mid: "hub" },
  computers: [{ id: "a", online: true }, { id: "b", online: true }],
  listings: {},
  recency: recency(),
  lines: 1,
  ...over,
});

describe("putTarget in an Agent's chat", () => {
  const agent = { assistant: false, mid: "a", cwd: "/home/me/app" };

  it("opens a new tab of My terminals on the Agent's computer, in its folder", () => {
    expect(putTarget(input({ chat: agent, listings: { a: listing([pane("w9:p1", { foreground: "zsh" })]) } }))).toEqual({ kind: "tab", mid: "a", cwd: "/home/me/app" });
    // a shell used last there does not take it: the Agent's folder does
    expect(putTarget(input({ chat: agent, listings: { a: listing([pane("w9:p1", { foreground: "zsh" })]) }, recency: recency(["a"], { a: "pane:w9:p1" }) })))
      .toEqual({ kind: "tab", mid: "a", cwd: "/home/me/app" });
    expect(putTarget(input({ chat: { assistant: false, mid: "a" }, listings: { a: listing([]) } }))).toEqual({ kind: "tab", mid: "a" });
  });

  it("offers Copy when that computer cannot keep My terminals or is offline", () => {
    expect(putTarget(input({ chat: agent, listings: { a: listing([], false), b: listing([]) } }))).toEqual({ kind: "copy", why: "unable", mid: "a" });
    expect(putTarget(input({ chat: agent, computers: [{ id: "a", online: false }], listings: { a: listing([]) } }))).toEqual({ kind: "copy", why: "offline", mid: "a" });
    expect(putTarget(input({ chat: { ...agent, mid: "gone" } }))).toEqual({ kind: "copy", why: "offline", mid: "gone" });
  });

  it("puts several lines only where the shells there take them", () => {
    const bash = listing([pane("w9:p1", { foreground: "bash" })]);
    expect(putTarget(input({ chat: agent, listings: { a: bash }, lines: 2 }))).toEqual({ kind: "copy", why: "lines", mid: "a" });
    expect(putTarget(input({ chat: agent, listings: { a: bash }, lines: 1 }))).toEqual({ kind: "tab", mid: "a", cwd: "/home/me/app" });
    // a computer whose shells are not known yet: the Terminal page checks once the tab is there
    expect(putTarget(input({ chat: agent, listings: { a: listing([]) }, lines: 3 }))).toEqual({ kind: "tab", mid: "a", cwd: "/home/me/app" });
  });
});

describe("putTarget in the assistant's chat", () => {
  it("puts it in the shell used last while it sits at a shell's prompt", () => {
    const l = { a: listing([pane("w9:p1", { foreground: "zsh" }), pane("w9:p2", { foreground: "bash" })]) };
    expect(putTarget(input({ listings: l, recency: recency(["a"], { a: "pane:w9:p2" }) }))).toEqual({ kind: "shell", mid: "a", id: "pane:w9:p2" });
  });

  it("opens a new tab there when that shell runs something else, has an Agent, or is gone", () => {
    for (const p of [pane("w9:p1", { foreground: "vim" }), pane("w9:p1", { agent: "claude" }), pane("w9:p2", { foreground: "zsh" })])
      expect(putTarget(input({ listings: { a: listing([p]) }, recency: recency(["a"], { a: "pane:w9:p1" }) }))).toEqual({ kind: "tab", mid: "a" });
    // no shell remembered there
    expect(putTarget(input({ listings: { a: listing([]) }, recency: recency(["a"]) }))).toEqual({ kind: "tab", mid: "a" });
  });

  it("takes the most recently used computer that keeps My terminals", () => {
    const l = { a: listing([], false), b: listing([pane("w9:p4", { foreground: "fish" })]) };
    expect(putTarget(input({ listings: l, recency: recency(["c", "a", "b"], { b: "pane:w9:p4" }) }))).toEqual({ kind: "shell", mid: "b", id: "pane:w9:p4" });
    // an offline one is passed over
    expect(putTarget(input({ computers: [{ id: "a", online: false }, { id: "b", online: true }], listings: { a: listing([]), b: listing([]) }, recency: recency(["a", "b"]) })))
      .toEqual({ kind: "tab", mid: "b" });
  });

  it("with none used yet: the only computer that can, else the Terminal page's picker", () => {
    expect(putTarget(input({ listings: { a: listing([]), b: listing([], false) } }))).toEqual({ kind: "tab", mid: "a" });
    expect(putTarget(input({ listings: { a: listing([]), b: listing([]) } }))).toEqual({ kind: "choose" });
    expect(putTarget(input({ listings: {} }))).toEqual({ kind: "choose" });
  });

  it("puts several lines only into zsh or fish", () => {
    const l = (fg: string) => ({ a: listing([pane("w9:p1", { foreground: fg })]) });
    const at = recency(["a"], { a: "pane:w9:p1" });
    expect(putTarget(input({ listings: l("zsh"), recency: at, lines: 4 }))).toEqual({ kind: "shell", mid: "a", id: "pane:w9:p1" });
    expect(putTarget(input({ listings: l("fish"), recency: at, lines: 2 }))).toEqual({ kind: "shell", mid: "a", id: "pane:w9:p1" });
    expect(putTarget(input({ listings: l("bash"), recency: at, lines: 2 }))).toEqual({ kind: "copy", why: "lines", mid: "a" });
    expect(putTarget(input({ listings: l("sh"), recency: at, lines: 2 }))).toEqual({ kind: "copy", why: "lines", mid: "a" });
  });
});

describe("newTabTakesLines", () => {
  it("tells a new tab's shell by the shells its other tabs show at their prompt", () => {
    expect(newTabTakesLines(listing([]))).toBeUndefined();
    expect(newTabTakesLines(listing([pane("w9:p1", { foreground: "vim" })]))).toBeUndefined();
    expect(newTabTakesLines(listing([pane("w9:p1", { foreground: "bash" })]))).toBe(false);
    expect(newTabTakesLines(listing([pane("w9:p1", { foreground: "bash" }), pane("w9:p2", { foreground: "-zsh" })]))).toBe(true);
    // an Agent's shell, or one outside My terminals, says nothing
    expect(newTabTakesLines(listing([pane("w9:p1", { foreground: "bash", session_id: "s1" }), pane("w1:p1", { workspace_id: "w1", foreground: "bash" })]))).toBeUndefined();
  });
});

// ── typing it ──

describe("pasteStep", () => {
  const ready: PasteFacts = { typing: true, wants: true, control: "active", listed: true, foreground: "zsh", lines: 1, fresh: false };

  it("types it once the page drives a shell at its prompt", () => {
    expect(pasteStep(ready)).toBe("paste");
    expect(pasteStep({ ...ready, foreground: "bash" })).toBe("paste");
    // a host that could not say what is in front: one line goes into a tab this press opened
    expect(pasteStep({ ...ready, foreground: "", fresh: true })).toBe("paste");
  });

  it("waits for control and for the listing", () => {
    expect(pasteStep({ ...ready, typing: false, control: "starting" })).toBe("wait");
    expect(pasteStep({ ...ready, typing: false, control: "off" })).toBe("wait");
    expect(pasteStep({ ...ready, listed: false })).toBe("wait");
    // the program not named yet: a later read may (a shell that was there before is never taken on trust, nor several
    // lines in a new tab)
    expect(pasteStep({ ...ready, foreground: "" })).toBe("wait");
    expect(pasteStep({ ...ready, foreground: undefined })).toBe("wait");
    expect(pasteStep({ ...ready, foreground: "", lines: 2, fresh: true })).toBe("wait");
  });

  it("copies instead when it cannot drive the shell", () => {
    expect(pasteStep({ ...ready, typing: false, control: "busy" })).toEqual({ copy: "busy" });
    expect(pasteStep({ ...ready, typing: false, control: "declined" })).toEqual({ copy: "watching" });
    expect(pasteStep({ ...ready, typing: false, control: "off", wants: false })).toEqual({ copy: "watching" });
  });

  it("never types into a program other than a shell, nor several lines into one that may run each", () => {
    expect(pasteStep({ ...ready, foreground: "vim" })).toEqual({ copy: "program", program: "vim" });
    expect(pasteStep({ ...ready, foreground: "claude" })).toEqual({ copy: "program", program: "claude" });
    expect(pasteStep({ ...ready, foreground: "bash", lines: 2 })).toEqual({ copy: "lines" });
    expect(pasteStep({ ...ready, foreground: "zsh", lines: 2 })).toBe("paste");
    expect(pasteStep({ ...ready, foreground: "fish", lines: 5 })).toBe("paste");
  });
});
