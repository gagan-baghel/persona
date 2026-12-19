// @vitest-environment jsdom
// Composer @ mention picker (#29907): compact popover bounds, shared iOS/web ranking & filtering,
// hidden finished/archived sessions until matched, localized overflow hint, all close paths,
// keyboard navigation with focus retention, touch/desktop row layout, and ARIA combobox/live-region wiring.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { loadPages } from "../../lib/lazy-page";
import {
  EMPTY_SESSION_LIMIT,
  FILTER_SESSION_LIMIT,
  foldSearch,
  isMentionSessionFinished,
  rankMentionSessions,
  sessionDetail,
} from "../../lib/mentions-panel";
import { stateName } from "../../lib/state-labels";
import { applyCompleteSessions, reset } from "../../lib/store";
import type { Todo } from "../../lib/todos";
import type { Machine, Session } from "../../lib/types";
import { Composer, type Outgoing } from "../shell/chat/Composer";
import type { MentionSource } from "../shell/chat/ComposerPanel";
import { changeComposerField, composerField, composerFieldText } from "./composer-test-field";

const MOCK_SKILLS = [
  { id: "sk-1", name: "review-pr", description: "Inspect pull request diffs for regressions", source: "project · .agents/skills" },
  { id: "sk-2", name: "write-tests", description: "Add targeted regression tests", source: "project · .agents/skills" },
  { id: "sk-3", name: "perf-audit", description: "Check bundle size and render timings", source: "user · ~/.skills" },
  { id: "sk-4", name: "release-notes", description: "Draft concise changelog entries", source: "user · ~/.skills" },
  { id: "sk-5", name: "db-check", description: "Verify migration safety", source: "user · ~/.skills" },
  { id: "sk-6", name: "a11y-scan", description: "Audit ARIA roles and keyboard traps", source: "user · ~/.skills" },
];

const api = vi.fn(async (path: string): Promise<unknown> => {
  if (path === "/workspaces") {
    return {
      workspaces: [
        { machine_id: "studio", cwd: "/workspace/idle-ws", title: "Idle workspace", available: true },
      ],
    };
  }
  if (path.includes("/skills")) return { catalog_version: 1, complete: true, skills: MOCK_SKILLS };
  if (path.startsWith("/machines/")) return { path: "/workspace/app", entries: [{ name: "src", dir: true }, { name: "README.md", dir: false }] };
  throw new Error(`unexpected ${path}`);
});
vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: (path: string) => api(path),
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const BASE_TIME = Date.parse("2026-12-11T19:00:00Z");
const agoIso = (minutes: number) => new Date(BASE_TIME - minutes * 60_000).toISOString();

const MACHINES: Machine[] = [
  { id: "studio", name: "Studio Desktop", online: true, os: "darwin" },
  { id: "laptop", name: "Work Laptop", online: true, os: "darwin" },
  { id: "builder", name: "Build Server", online: true, os: "linux" },
];

const machineName = (id: string) => MACHINES.find((m) => m.id === id)?.name ?? "";

const makeSession = (id: string, extra: Partial<Session> = {}): Session => ({
  machine_id: "studio",
  session_id: id,
  title: `Task ${id}`,
  cwd: `/workspace/${id}`,
  agent: "claude",
  status: "idle",
  state: "idle",
  updated_at: agoIso(20),
  ...extra,
});

const makeTodo = (id: string, extra: Partial<Todo> = {}): Todo => ({
  id,
  title: `Todo ${id}`,
  created_at: agoIso(120),
  updated_at: agoIso(30),
  ...extra,
});

function buildLargeFixture() {
  const selfKey = "studio/main-chat";
  const sessions: Session[] = [
    // Self conversation (assistant) — always excluded
    makeSession("main-chat", { assistant: true, title: "Persona", updated_at: agoIso(1) }),
    // Bound to main-chat & needs owner (older timestamps than recent idle ones)
    makeSession("bound-needs-1", {
      machine_id: "studio",
      title: "Approve release checklist",
      state: "needs_you",
      status: "needs_you",
      updated_at: agoIso(60),
      todo: { id: "t-needs-1", title: "Release checklist" },
      slot_name: "release-gate",
    }),
    makeSession("bound-needs-2", {
      machine_id: "builder",
      title: "Confirm migration rollback",
      state: "needs_you",
      status: "needs_you",
      updated_at: agoIso(50),
      todo: { id: "t-needs-2", title: "DB migration" },
      slot_name: "db-migrate",
    }),
    // Bound to main-chat & working (via todo + direct parent_session_id)
    makeSession("bound-work-1", {
      machine_id: "laptop",
      title: "Fix popover overflow",
      state: "working",
      status: "working",
      updated_at: agoIso(45),
      todo: { id: "t-work-1", title: "Popover overflow" },
      slot_name: "popover-fix",
    }),
    makeSession("bound-work-2", {
      machine_id: "studio",
      title: "Audit cache benchmarks",
      state: "working",
      status: "working",
      updated_at: agoIso(40),
      parent_session_id: "main-chat",
      slot_name: "cache-bench",
    }),
    // Bound to main-chat & waiting (tier 1 alongside working, ahead of idle)
    makeSession("bound-wait-1", {
      machine_id: "studio",
      title: "Wait for staging deploy",
      state: "idle",
      status: "idle",
      waiting: true,
      updated_at: agoIso(42),
      todo: { id: "t-wait-1", title: "Staging deploy" },
      slot_name: "staging-wait",
    }),
    // Bound to main-chat & open idle (tier 2 — still leads ahead of unbound sessions, actions, skills, files, workspaces)
    makeSession("bound-idle-1", {
      machine_id: "laptop",
      title: "Idle review follow-up",
      state: "idle",
      status: "idle",
      updated_at: agoIso(70),
      todo: { id: "t-idle-1", title: "Review follow-up" },
      slot_name: "docs-followup",
    }),
    // 28 recent active/idle unbound sessions
    ...Array.from({ length: 28 }, (_, i) => {
      const n = i + 1;
      return makeSession(`recent-${String(n).padStart(2, "0")}`, {
        machine_id: MACHINES[i % MACHINES.length].id,
        title: `Recent alpha job ${String(n).padStart(2, "0")}`,
        agent: i % 2 === 0 ? "claude" : "codex",
        agent_name: `worker-${n}`,
        updated_at: agoIso(2 + i),
      });
    }),
    // 10 finished / archived sessions (including very recent timestamps!)
    makeSession("archived-1", {
      machine_id: "builder",
      title: "Archived legacy sync",
      archived: true,
      updated_at: agoIso(1),
    }),
    makeSession("done-status", {
      machine_id: "studio",
      title: "Done metrics export",
      status: "done",
      updated_at: agoIso(1),
    }),
    makeSession("done-work", {
      machine_id: "laptop",
      title: "Finished prototype cleanup",
      work: { phase: "done", line: "All done" },
      updated_at: agoIso(1),
    }),
    makeSession("closed-todo-agent", {
      machine_id: "studio",
      title: "Closed task worker",
      todo: { id: "t-closed", title: "Closed task" },
      updated_at: agoIso(1),
    }),
    makeSession("completed-todo-agent", {
      machine_id: "builder",
      title: "Completed task worker",
      completed_todo: { id: "t-comp", title: "Completed task" },
      updated_at: agoIso(1),
    }),
    makeSession("stopped-offline", {
      machine_id: "laptop",
      title: "Stopped terminal agent",
      status: "offline",
      state: "offline",
      capabilities: { read: true, terminal: true, send: false },
      updated_at: agoIso(1),
    }),
    ...Array.from({ length: 4 }, (_, i) =>
      makeSession(`archived-extra-${i + 1}`, {
        machine_id: "studio",
        title: `Archived alpha archive ${i + 1}`,
        archived: true,
        updated_at: agoIso(1 + i),
      }),
    ),
  ];

  const todos: Todo[] = [
    makeTodo("t-needs-1", {
      origin: "main-chat",
      agents: [{ machine_id: "studio", session_id: "bound-needs-1", linked_at: agoIso(120) }],
    }),
    makeTodo("t-needs-2", {
      supervision: { supervisor: "main-chat" } as Todo["supervision"],
      agents: [{ machine_id: "builder", session_id: "bound-needs-2", linked_at: agoIso(120) }],
    }),
    makeTodo("t-work-1", {
      conversation_id: "main-chat",
      agents: [{ machine_id: "laptop", session_id: "bound-work-1", linked_at: agoIso(120) }],
    }),
    makeTodo("t-wait-1", {
      origin: "main-chat",
      agents: [{ machine_id: "studio", session_id: "bound-wait-1", linked_at: agoIso(120) }],
    }),
    makeTodo("t-idle-1", {
      origin: "main-chat",
      agents: [{ machine_id: "laptop", session_id: "bound-idle-1", linked_at: agoIso(120) }],
    }),
    makeTodo("t-closed", {
      origin: "main-chat",
      done_at: agoIso(5),
      agents: [{ machine_id: "studio", session_id: "closed-todo-agent", linked_at: agoIso(120) }],
    }),
  ];

  return { selfKey, sessions, todos };
}

describe("rankMentionSessions (ranking, filtering, limits)", () => {
  it("ranks all bound open Agents first (needs_you -> working/waiting -> idle), then recent, hides finished/archived, and counts only omitted open sessions (R2-S4)", () => {
    const { selfKey, sessions, todos } = buildLargeFixture();
    const res = rankMentionSessions(sessions, "", { except: selfKey, todos, machineName });

    // 44 non-assistant mentionable sessions: 34 open (6 bound + 28 unbound) + 10 finished/archived.
    // Match iOS MentionRows.taskRows: bare @ counts ONLY open sessions (34), excluding finished/archived ones.
    expect(res.total).toBe(34);
    expect(res.sessions).toHaveLength(EMPTY_SESSION_LIMIT);
    expect(res.remaining).toBe(34 - EMPTY_SESSION_LIMIT);

    // Lead sessions: ALL bound open sessions — needs_you, then working/waiting, then other open (idle), newest first within tier.
    expect(res.lead.map((s) => s.session_id)).toEqual([
      "bound-needs-2",
      "bound-needs-1",
      "bound-work-2",
      "bound-wait-1",
      "bound-work-1",
      "bound-idle-1",
    ]);
    // First six match lead; remaining slots: most recent open unbound sessions
    expect(res.sessions.slice(0, 6).map((s) => s.session_id)).toEqual(res.lead.map((s) => s.session_id));
    expect(res.sessions.slice(6).map((s) => s.session_id)).toEqual(["recent-01", "recent-02"]);
    // None of the finished/archived sessions appear on empty query
    for (const s of res.sessions) {
      expect(isMentionSessionFinished(s, new Set(["t-closed"]))).toBe(false);
    }

    // With <= EMPTY_SESSION_LIMIT open sessions plus finished sessions, remaining is 0 (finished ones are not counted)
    const few = rankMentionSessions(
      [
        makeSession("open-1", { updated_at: agoIso(5) }),
        makeSession("open-2", { updated_at: agoIso(10) }),
        makeSession("done-1", { status: "done", updated_at: agoIso(1) }),
        makeSession("arch-1", { archived: true, updated_at: agoIso(1) }),
      ],
      "",
      { except: selfKey },
    );
    expect(few.sessions.map((s) => s.session_id)).toEqual(["open-1", "open-2"]);
    expect(few.total).toBe(2);
    expect(few.remaining).toBe(0);

    // A bound todo in waiting phase ranks in the working/waiting tier ahead of an idle bound task
    const todoWaiting = rankMentionSessions(
      [
        makeSession("b-idle", { state: "idle", updated_at: agoIso(1), todo: { id: "tw-idle", title: "Idle" } }),
        makeSession("b-wait", { state: "idle", updated_at: agoIso(20), todo: { id: "tw-wait", title: "Waiting" } }),
      ],
      "",
      {
        except: selfKey,
        todos: [
          makeTodo("tw-idle", { origin: "main-chat" }),
          makeTodo("tw-wait", { origin: "main-chat", view: { phase: "waiting", section: "waiting" } as Todo["view"] }),
        ],
      },
    );
    expect(todoWaiting.sessions.map((s) => s.session_id)).toEqual(["b-wait", "b-idle"]);
    expect(todoWaiting.lead.map((s) => s.session_id)).toEqual(["b-wait", "b-idle"]);
  });

  it("keeps matching bound open Agents in lead ahead of unbound matches on typed queries (R2-S4)", () => {
    const { selfKey, sessions, todos } = buildLargeFixture();
    const extra = [
      ...sessions,
      makeSession("unbound-idle-match", { title: "Idle unbound worker", updated_at: agoIso(1) }),
    ];
    const ranked = rankMentionSessions(extra, "idle", { except: selfKey, todos, machineName });
    expect(ranked.lead.map((s) => s.session_id)).toEqual(["bound-idle-1"]);
    expect(ranked.sessions.map((s) => s.session_id)).toEqual(["bound-idle-1", "unbound-idle-match"]);
  });

  it("filters case-, width-, and accent-insensitively by title, machine name/id, and slot/agent/task name", () => {
    const { selfKey, sessions, todos } = buildLargeFixture();
    const extra: Session[] = [
      ...sessions,
      makeSession("cafe-task", { machine_id: "studio", title: "Café menu redesign", updated_at: agoIso(3) }),
      makeSession("kana-task", { machine_id: "laptop", title: "カタカナ設定を整理", updated_at: agoIso(3) }),
      makeSession("voiced-kana", { machine_id: "laptop", title: "ガジェット同期", updated_at: agoIso(3) }),
    ];

    // Full-width uppercase, diacritics, and half-width / dakuten kana folding (matching iOS MentionRows.folded)
    expect(foldSearch("ＡＰＰＲＯＶＥ")).toBe("approve");
    expect(foldSearch("Café")).toBe("cafe");
    expect(foldSearch("résumé")).toBe("resume");
    expect(foldSearch("ｶﾀｶﾅ")).toBe(foldSearch("カタカナ"));
    expect(foldSearch("ｶﾞ")).toBe(foldSearch("カ"));
    expect(foldSearch("한글")).toBe("한글");

    const byTitle = rankMentionSessions(extra, "ＡＰＰＲＯＶＥ", { except: selfKey, todos, machineName });
    expect(byTitle.sessions.map((s) => s.session_id)).toEqual(["bound-needs-1"]);

    const byAccent = rankMentionSessions(extra, "cafe", { except: selfKey, todos, machineName });
    expect(byAccent.sessions.map((s) => s.session_id)).toEqual(["cafe-task"]);

    const byHalfWidthKana = rankMentionSessions(extra, "ｶﾀｶﾅ", { except: selfKey, todos, machineName });
    expect(byHalfWidthKana.sessions.map((s) => s.session_id)).toEqual(["kana-task"]);

    const byDakutenFold = rankMentionSessions(extra, "カシェット", { except: selfKey, todos, machineName });
    expect(byDakutenFold.sessions.map((s) => s.session_id)).toEqual(["voiced-kana"]);

    // Machine display name ("Build Server", full-width) and machine ID ("builder")
    const byMachineName = rankMentionSessions(extra, "Ｂｕｉｌｄ　Ｓｅｒｖｅｒ", { except: selfKey, todos, machineName });
    expect(byMachineName.sessions.length).toBeGreaterThan(0);
    expect(byMachineName.sessions[0].session_id).toBe("bound-needs-2"); // bound needs_you first among builder matches
    expect(byMachineName.sessions.every((s) => s.machine_id === "builder")).toBe(true);

    const byMachineId = rankMentionSessions(extra, "LAPTOP", { except: selfKey, todos, machineName });
    expect(byMachineId.sessions.length).toBeGreaterThan(0);
    expect(byMachineId.sessions[0].session_id).toBe("bound-work-1");
    expect(byMachineId.sessions.every((s) => s.machine_id === "laptop")).toBe(true);

    // Slot name & agent_name
    expect(rankMentionSessions(extra, "release-gate", { except: selfKey, todos, machineName }).sessions.map((s) => s.session_id)).toEqual(["bound-needs-1"]);
    expect(rankMentionSessions(extra, "worker-12", { except: selfKey, todos, machineName }).sessions.map((s) => s.session_id)).toEqual(["recent-12"]);
  });

  it("restricts the prefix boost to titles rather than machine names (N7, iOS parity)", () => {
    const list: Session[] = [
      makeSession("on-builder", { machine_id: "builder", title: "Audit nightly tests", updated_at: agoIso(1) }),
      makeSession("title-prefix", { machine_id: "studio", title: "Build release tarball", updated_at: agoIso(30) }),
    ];
    const ranked = rankMentionSessions(list, "build", { machineName });
    expect(ranked.sessions.map((s) => s.session_id)).toEqual(["title-prefix", "on-builder"]);
  });

  it("reveals finished/archived sessions when filter matches, keeping active matches ahead of finished ones", () => {
    const { selfKey, sessions, todos } = buildLargeFixture();

    const archivedOnly = rankMentionSessions(sessions, "archived", { except: selfKey, todos, machineName });
    expect(archivedOnly.sessions.map((s) => s.session_id)).toContain("archived-1");
    expect(archivedOnly.total).toBe(5);

    const finishedOnly = rankMentionSessions(sessions, "prototype", { except: selfKey, todos, machineName });
    expect(finishedOnly.sessions.map((s) => s.session_id)).toEqual(["done-work"]);

    // Mixed active + archived query ("alpha" matches 28 active + 4 archived = 32 -> capped at FILTER_SESSION_LIMIT = 20)
    const mixed = rankMentionSessions(sessions, "alpha", { except: selfKey, todos, machineName });
    expect(mixed.sessions).toHaveLength(FILTER_SESSION_LIMIT);
    expect(mixed.total).toBe(32);
    expect(mixed.remaining).toBe(32 - FILTER_SESSION_LIMIT);
    // All 20 shown are active (ranked ahead of the 4 archived ones)
    expect(mixed.sessions.every((s) => !s.archived)).toBe(true);
  });

  it("formats sessionDetail as computer · folder when a machine name is known (S1, iOS parity), falling back to runtime · folder", () => {
    const s = makeSession("s1", { machine_id: "builder", cwd: "/code/api", agent: "codex" });
    expect(sessionDetail(s)).toBe("Codex · api");
    expect(sessionDetail(s, machineName)).toBe("Build Server · api");
    expect(sessionDetail(makeSession("s2", { machine_id: "builder", cwd: "/", agent: "codex" }), machineName)).toBe("Build Server · Codex");
  });
});

describe("Composer @ mention picker component behavior", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeAll(() => loadPages());

  beforeEach(async () => {
    await initI18n("en");
    api.mockClear();
    localStorage.clear();
    Element.prototype.scrollIntoView ??= () => {};
    vi.stubGlobal("matchMedia", (q: string) => ({
      matches: q.includes("fine"),
      media: q,
      addEventListener() {},
      removeEventListener() {},
    }));
    window.dispatchEvent(new PointerEvent("pointerdown", { pointerType: "mouse" }));
    reset();
    const { sessions, todos } = buildLargeFixture();
    applyCompleteSessions(sessions, [], { machines: MACHINES, todos });
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    reset();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  const SOURCE: MentionSource = { self: "studio/main-chat", files: () => [], workspaces: true };

  const renderComposer = (props: Partial<React.ComponentProps<typeof Composer>> = {}) =>
    act(() =>
      root.render(
        <Composer
          draftKey="studio/main-chat"
          placeholder=""
          machineId="studio"
          mention={SOURCE}
          onSend={async () => true}
          {...props}
        />,
      ),
    );

  const box = () => composerField(host);
  const panel = () => host.querySelector<HTMLElement>('[data-composer-panel="at"]');
  const plusPanel = () => host.querySelector<HTMLElement>('[data-composer-panel="plus"]');
  const listbox = () => host.querySelector<HTMLElement>('[data-composer-panel="at"] [role="listbox"]');
  const options = () => [...host.querySelectorAll<HTMLButtonElement>('[data-composer-panel="at"] [role="option"]')];
  const sessionOptions = () => options().filter((o) => !o.hasAttribute("data-panel-action") && !o.textContent?.includes("review-pr"));
  const moreHint = () => host.querySelector<HTMLElement>("[data-picker-more-hint]");
  const liveRegion = () => host.querySelector<HTMLElement>("[data-mention-live]");

  async function type(text: string, optionsArg?: { append?: boolean; caret?: number }) {
    await act(async () => {
      changeComposerField(box(), text, optionsArg);
      await vi.dynamicImportSettled();
    });
    await act(async () => {});
  }

  const press = (k: string, init: KeyboardEventInit = {}) =>
    act(() => void box().dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true, ...init })));

  it.each([
    ["en", (n: number) => `${n} more — type to filter`, (n: number) => `${n} more — keep typing to narrow`],
    ["zh-Hans", (n: number) => `还有 ${n} 个，输入筛选`, (n: number) => `还有 ${n} 个，继续输入缩小范围`],
    ["ja", (n: number) => `ほか ${n} 件、入力して絞り込み`, (n: number) => `ほか ${n} 件、さらに絞り込むには続けて入力`],
  ] as const)("puts bound active Agents first ahead of actions/skills/files, keeps compact bounds, and localizes hints in %s", async (lang, expectedEmptyHint, expectedFilteredHint) => {
    await initI18n(lang);
    const sourceWithSkillsAndFiles: MentionSource = {
      self: "studio/main-chat",
      cwd: "/workspace/app",
      files: () => ["/workspace/app/index.ts"],
      workspaces: true,
      skills: { manager: "mgr", session: "main-chat", launcher: "claude", environment: "default" },
    };
    renderComposer({ mention: sourceWithSkillsAndFiles, planMode: { on: false, toggle: vi.fn() } });
    await type("@");
    await vi.waitFor(() => {
      expect(options().some((o) => o.textContent?.includes("review-pr"))).toBe(true);
    });

    expect(panel()).not.toBeNull();
    // Bounded compact height class (<= 40% of viewport / room above composer) and internal scroll
    const card = panel()!.firstElementChild as HTMLElement;
    expect(card.className).toContain("calc(var(--picker-room,670px)*0.4)");
    expect(card.className).toContain("calc(var(--kb-h)*0.4)");
    expect(listbox()!.className).toContain("overflow-y-auto");

    // B2 + R2-S4: ALL bound open sessions (needs_you -> working/waiting -> idle) appear at the VERY TOP (indices 0..5),
    // BEFORE actions, skills, files, workspaces, and unbound sessions!
    const allTexts = options().map((o) => o.textContent ?? "");
    expect(allTexts[0]).toContain("Confirm migration rollback");
    expect(allTexts[0]).toContain("Build Server · bound-needs-2");
    expect(allTexts[1]).toContain("Approve release checklist");
    expect(allTexts[2]).toContain("Audit cache benchmarks");
    expect(allTexts[3]).toContain("Wait for staging deploy");
    expect(allTexts[4]).toContain("Fix popover overflow");
    expect(allTexts[5]).toContain("Idle review follow-up");
    // Actions, skills, and files follow the lead bound sessions
    const addIndex = options().findIndex((o) => o.getAttribute("data-panel-action") === "attach");
    const skillIndex = allTexts.findIndex((txt) => txt.includes("review-pr"));
    const fileIndex = allTexts.findIndex((txt) => txt.includes("index.ts"));
    expect(addIndex).toBe(6);
    expect(skillIndex).toBeGreaterThan(addIndex);
    expect(fileIndex).toBeGreaterThan(skillIndex);
    expect(allTexts.join("|")).not.toContain("Archived legacy sync");
    expect(allTexts.join("|")).not.toContain("Done metrics export");

    // R2-S2: Group headings are unique (lead bound sessions use "In this chat", other sessions use "Sessions" — never duplicate "Sessions")
    const headings = [...panel()!.querySelectorAll<HTMLElement>("[data-picker-group]")].map((el) => el.textContent ?? "");
    expect(headings[0]).toBe(t("chat-composerpanel.this_chat"));
    expect(headings.at(-1)).toBe(t("chat-composerpanel.sessions"));
    expect(new Set(headings).size).toBe(headings.length);

    // S1: Row uses touch 2-line stacking inside h-11 and fine-pointer 40% meta cap
    const firstRow = options()[0];
    expect(firstRow.className).toContain("[@media(pointer:coarse)]:h-11");
    expect(firstRow.innerHTML).toContain("[@media(pointer:coarse)]:flex-col");
    expect(firstRow.innerHTML).toContain("max-w-[min(240px,40%)]");

    // S4: Session option aria-label speaks title, localized state, and secondary label
    expect(firstRow.getAttribute("aria-label")).toBe(`Confirm migration rollback, ${stateName("needs_you")}, Build Server · bound-needs-2`);
    expect(options()[2].getAttribute("aria-label")).toBe(`Audit cache benchmarks, ${stateName("working")}, Studio Desktop · bound-work-2`);

    // B1 + R2-N3: Even with 6 skills loaded, NO hidden 8rem detail card container is reserved in @ mode while a non-skill row is active
    expect(panel()!.querySelector("[data-picker-detail-card]")).toBeNull();
    expect(panel()!.querySelector("[data-picker-detail]")).toBeNull();
    expect(panel()!.innerHTML).not.toContain("height: 8rem");
    expect(panel()!.innerHTML).not.toContain("visibility: hidden");

    // R2-S4 + N6 + S4: Non-selectable plain-text overflow hint counts ONLY omitted open sessions (34 - 8 = 26, not finished ones)
    expect(moreHint()?.textContent).toBe(expectedEmptyHint(34 - EMPTY_SESSION_LIMIT));
    expect(moreHint()?.getAttribute("role")).toBeNull();

    // R2-S4: On a typed query, matching bound open Agents STILL lead ahead of workspaces, skills, files, and unbound sessions (unique headings too)
    await type("@idle");
    const idleTexts = options().map((o) => o.textContent ?? "");
    expect(idleTexts[0]).toContain("Idle review follow-up");
    expect(idleTexts.findIndex((txt) => txt.includes("Idle workspace"))).toBeGreaterThan(0);
    const idleHeadings = [...panel()!.querySelectorAll<HTMLElement>("[data-picker-group]")].map((el) => el.textContent ?? "");
    expect(idleHeadings[0]).toBe(t("chat-composerpanel.this_chat"));
    expect(new Set(idleHeadings).size).toBe(idleHeadings.length);

    await type("@review");
    const reviewTexts = options().map((o) => o.textContent ?? "");
    expect(reviewTexts[0]).toContain("Idle review follow-up");
    expect(reviewTexts.findIndex((txt) => txt.includes("review-pr"))).toBeGreaterThan(0);

    // When filtering matches more than FILTER_SESSION_LIMIT (20 of 32 "alpha" matches), footer uses keep-typing wording
    await type("@alpha");
    expect(moreHint()?.textContent).toBe(expectedFilteredHint(32 - FILTER_SESSION_LIMIT));
  });

  it("B1 + R2-N1 + R2-N3: renders inside skill detail on tall phones only when focused and room permits, never reserving a hidden card or squeezing short keyboard viewports", async () => {
    const origWidth = window.innerWidth;
    const origHeight = window.innerHeight;
    const origRect = Element.prototype.getBoundingClientRect;
    const origOffsetParent = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "offsetParent");
    let viewHeight = 844;
    let anchorTop = 720;
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 390 });
    Object.defineProperty(window, "innerHeight", { configurable: true, get: () => viewHeight });
    Object.defineProperty(HTMLElement.prototype, "offsetParent", {
      configurable: true,
      get() { return this.parentElement; },
    });
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
      if (this.parentElement === host) return new DOMRect(16, anchorTop, 358, 96);
      return origRect.call(this);
    });
    try {
      const sourceWithSkills: MentionSource = {
        self: "studio/main-chat",
        files: () => [],
        skills: { manager: "mgr", session: "main-chat", launcher: "claude", environment: "default" },
      };
      renderComposer({ mention: sourceWithSkills });
      await type("@");
      await vi.waitFor(() => {
        expect(options().some((o) => o.textContent?.includes("review-pr"))).toBe(true);
      });

      // Active row 0 is a bound Agent -> zero detail card container rendered (kills R-B1a)
      expect(panel()!.querySelector("[data-picker-detail-card]")).toBeNull();
      expect(panel()!.querySelector("[data-picker-detail]")).toBeNull();
      expect(listbox()!.className).toContain("min-h-0");

      // Move to the first skill row at 390x844 (room 704 -> cardMax 268 >= 220) -> inside detail renders cleanly capped at 4.5rem
      const skillIndex = options().findIndex((o) => o.textContent?.includes("review-pr"));
      expect(skillIndex).toBeGreaterThan(0);
      for (let i = 0; i < skillIndex; i++) press("ArrowDown");

      const card = panel()!.firstElementChild as HTMLElement;
      expect(card.className).toContain("overflow-hidden");
      const detail = panel()!.querySelector<HTMLElement>("[data-picker-detail-card][data-picker-detail]");
      expect(detail).not.toBeNull();
      expect(detail!.textContent).toContain("Inspect pull request diffs");
      expect(detail!.className).toContain("max-h-[4.5rem]");
      expect(detail!.style.height).toBe("");
      expect(listbox()!.className).toContain("min-h-[4.5rem]");

      // R2-N1: On a short keyboard-up viewport (390x480, composer at 370 -> room 354 -> cardMax 141 < 220),
      // suppress the inside detail strip completely so rows stay readable and aria-describedby never dangles
      viewHeight = 480;
      anchorTop = 370;
      act(() => void window.dispatchEvent(new Event("resize")));
      expect(panel()!.querySelector("[data-picker-detail-card]")).toBeNull();
      expect(options()[skillIndex].getAttribute("aria-describedby")).toBeNull();
    } finally {
      Object.defineProperty(window, "innerWidth", { configurable: true, value: origWidth });
      Object.defineProperty(window, "innerHeight", { configurable: true, value: origHeight });
      if (origOffsetParent) Object.defineProperty(HTMLElement.prototype, "offsetParent", origOffsetParent);
      else delete (HTMLElement.prototype as { offsetParent?: unknown }).offsetParent;
      vi.restoreAllMocks();
    }
  });

  it("S5 + R2-S3: keeps the + panel identical to main (newest-first 3 sessions, runtime · folder meta, icon instead of StatusMark, single-line layout, no overflow hint)", async () => {
    renderComposer();
    await act(async () => {
      host.querySelector<HTMLButtonElement>("button[data-composer-plus]")!.click();
      await vi.dynamicImportSettled();
    });
    await act(async () => {});

    expect(plusPanel()).not.toBeNull();
    const plusOpts = [...plusPanel()!.querySelectorAll<HTMLButtonElement>('[role="option"]')];
    expect(plusOpts[0].getAttribute("data-panel-action")).toBe("attach");
    const plusSessions = plusOpts.filter((o) => !o.hasAttribute("data-panel-action") && !o.textContent?.includes("Idle workspace"));
    expect(plusSessions).toHaveLength(3);
    // Exact main ranking: 3 most recently updated sessions (agoIso(1), grouped by store machine order), NOT bound sessions
    expect(plusSessions.map((o) => o.textContent ?? "")).toEqual([
      expect.stringContaining("Done metrics export"),
      expect.stringContaining("Closed task worker"),
      expect.stringContaining("Archived alpha archive 1"),
    ]);
    expect(plusSessions.map((o) => o.textContent ?? "").join("|")).not.toContain("Confirm migration rollback");
    // Exact main secondary label: runtime · folder (NOT computer · folder)
    expect(plusSessions[0].textContent).toContain("Claude · done-status");
    expect(plusSessions[0].textContent).not.toContain("Studio Desktop");
    // Exact main icon & single-line layout: no touch two-line flex-col stacking, 50% meta cap, no overflow hint
    for (const row of plusSessions) {
      expect(row.innerHTML).not.toContain("[@media(pointer:coarse)]:flex-col");
      expect(row.innerHTML).toContain("max-w-[min(240px,50%)]");
      expect(row.querySelector("svg")).not.toBeNull();
    }
    expect(plusPanel()!.querySelector("[data-picker-more-hint]")).toBeNull();
  });

  it("hides finished/archived sessions without counting them in the bare-@ footer, and reveals them on a matching filter (R2-S4)", async () => {
    reset();
    applyCompleteSessions([
      makeSession("a1", { archived: true, title: "Old archived task" }),
      makeSession("a2", { status: "done", title: "Old finished task" }),
    ], [], { machines: MACHINES });
    renderComposer({ mention: { self: "studio/main-chat", files: () => [] }, machineId: undefined });
    await type("@");
    expect(sessionOptions()).toHaveLength(0);
    // Match iOS: finished/archived sessions are NOT counted in the bare-@ overflow hint
    expect(moreHint()).toBeNull();
    await type("@archived");
    expect(sessionOptions().map((o) => o.textContent)).toEqual([expect.stringContaining("Old archived task")]);
    expect(moreHint()).toBeNull();
  });

  it("wires ARIA 1.2 textbox+listbox attributes on both textarea and InlineMentionInput (M17, R2-N2), tabIndex=-1, keyboard selection, and debounced live announcements including zero results (S4, R2-S1)", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    renderComposer();

    // Closed textbox stays a multiline textbox (R2-N2: no non-conforming role="combobox" or aria-expanded on textarea)
    const initialInput = box();
    expect(initialInput.getAttribute("role")).toBeNull();
    expect(initialInput.getAttribute("aria-expanded")).toBeNull();
    expect(initialInput.getAttribute("aria-haspopup")).toBe("listbox");
    expect(initialInput.getAttribute("aria-autocomplete")).toBe("list");
    expect(initialInput.getAttribute("aria-controls")).toBeNull();
    expect(liveRegion()).not.toBeNull();
    expect(liveRegion()!.getAttribute("aria-live")).toBe("polite");
    expect(liveRegion()!.getAttribute("aria-atomic")).toBe("true");
    expect(liveRegion()!.textContent).toBe("");

    await type("@");
    const list = listbox()!;
    const input = box();
    expect(list.id).toBeTruthy();
    expect(input.getAttribute("aria-controls")).toBe(list.id);

    // N4: Groups wrap sections with role="group" + aria-labelledby, options have tabIndex=-1
    const groups = [...list.querySelectorAll<HTMLElement>('[role="group"]')];
    expect(groups.length).toBeGreaterThan(0);
    for (const grp of groups) {
      const labelId = grp.getAttribute("aria-labelledby");
      expect(labelId).toBeTruthy();
      expect(grp.querySelector(`[id="${labelId}"][data-picker-group]`)).not.toBeNull();
    }
    const opts = options();
    expect(opts.length).toBeGreaterThan(2);
    expect(opts.every((o) => o.tabIndex === -1)).toBe(true);
    expect(input.getAttribute("aria-activedescendant")).toBe(opts[0].id);
    expect(opts[0].getAttribute("aria-selected")).toBe("true");

    // S4: Live region announces immediately once on open, then debounces async workspace arrival
    expect(liveRegion()!.textContent).toBe(t("chat-composerpanel.announce_shown_more", { shown: opts.length - 1, more: 34 - EMPTY_SESSION_LIMIT }));
    act(() => { vi.advanceTimersByTime(320); });
    const openedAnnouncement = liveRegion()!.textContent;
    expect(openedAnnouncement).toBe(t("chat-composerpanel.announce_shown_more", { shown: opts.length, more: 34 - EMPTY_SESSION_LIMIT }));

    // ArrowDown / ArrowUp move highlight & aria-activedescendant without changing live region
    press("ArrowDown");
    expect(input.getAttribute("aria-activedescendant")).toBe(opts[1].id);
    expect(opts[1].getAttribute("aria-selected")).toBe("true");
    expect(opts[0].getAttribute("aria-selected")).toBe("false");
    expect(liveRegion()!.textContent).toBe(openedAnnouncement);

    press("ArrowUp");
    expect(input.getAttribute("aria-activedescendant")).toBe(opts[0].id);

    // Debounced live region waits for typing pause before updating count
    await type("@app");
    expect(liveRegion()!.textContent).toBe(openedAnnouncement);
    await type("@approve");
    expect(liveRegion()!.textContent).toBe(openedAnnouncement);
    act(() => { vi.advanceTimersByTime(320); });
    expect(liveRegion()!.textContent).toBe(t("chat-composerpanel.announce_shown", { shown: 1 }));

    // R2-S1: Zero results announce "No matching items" after debounce instead of keeping a stale count
    await type("@zzzq");
    expect(options()).toHaveLength(0);
    expect(liveRegion()!.textContent).toBe(t("chat-composerpanel.announce_shown", { shown: 1 }));
    act(() => { vi.advanceTimersByTime(320); });
    expect(liveRegion()!.textContent).toBe(t("chat-composerpanel.no_match"));

    // Recovering from 0 results back to a match announces the new count after debounce
    await type("@approve");
    act(() => { vi.advanceTimersByTime(320); });
    expect(liveRegion()!.textContent).toBe(t("chat-composerpanel.announce_shown", { shown: 1 }));

    // Select via Tab: inserts inline chip (swapping to InlineMentionInput), closes popover, clears live region, keeps focus
    const activeBeforeTab = options()[0];
    expect(box().getAttribute("aria-activedescendant")).toBe(activeBeforeTab.id);
    press("Tab");
    expect(panel()).toBeNull();
    expect(composerFieldText(host)).toBe("Approve release checklist ");
    expect(document.activeElement).toBe(box());
    expect(box().getAttribute("aria-activedescendant")).toBeNull();
    expect(box().getAttribute("aria-controls")).toBeNull();
    expect(liveRegion()!.textContent).toBe("");

    // M17 + R2-N2: InlineMentionInput (contenteditable div) keeps role="textbox" + aria-multiline="true" and forwards ARIA listbox attrs
    expect(box()).toBeInstanceOf(HTMLDivElement);
    expect(box().getAttribute("contenteditable")).toBe("true");
    await type("@confirm", { append: true });
    expect(box().getAttribute("role")).toBe("textbox");
    expect(box().getAttribute("aria-multiline")).toBe("true");
    expect(box().getAttribute("aria-haspopup")).toBe("listbox");
    expect(box().getAttribute("aria-autocomplete")).toBe("list");
    expect(box().getAttribute("aria-controls")).toBe(listbox()!.id);
    expect(box().getAttribute("aria-activedescendant")).toBe(options()[0].id);

    // Select via Enter: keeps focus in InlineMentionInput and clears ARIA active state
    press("Enter");
    expect(panel()).toBeNull();
    expect(composerFieldText(host)).toBe("Approve release checklist Confirm migration rollback ");
    expect(document.activeElement).toBe(box());
    expect(box().getAttribute("aria-activedescendant")).toBeNull();
  });

  it("closes on every required path: outside click/tap, Esc, deleting @, sending, blurring (including panel blur M15/M16), and switching conversation (kills M3/M4/M5)", async () => {
    const windowEsc = vi.fn();
    window.addEventListener("keydown", windowEsc);
    const onSend = vi.fn(async (_m: Outgoing) => true);
    const onFocusChange = vi.fn();
    renderComposer({ onSend, onFocusChange });

    // 1. Click/tap outside (even on a non-focusable node that does not blur textarea)
    await type("@");
    expect(panel()).not.toBeNull();
    const outside = document.createElement("div");
    document.body.append(outside);
    act(() => void outside.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, pointerType: "touch" })));
    expect(panel()).toBeNull();
    outside.remove();

    // 2. Esc closes from composer (and from inside panel, N8), stops propagation to window, and keeps focus in composer
    await type("@appr");
    expect(panel()).not.toBeNull();
    press("Escape");
    expect(panel()).toBeNull();
    expect(windowEsc).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(box());

    await type("@ap");
    expect(panel()).not.toBeNull();
    act(() => {
      panel()!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    });
    expect(panel()).toBeNull();
    expect(windowEsc).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(box());
    window.removeEventListener("keydown", windowEsc);

    // 3. Deleting the @ closes
    await type("@");
    expect(panel()).not.toBeNull();
    await type("");
    expect(panel()).toBeNull();

    // 4. Sending closes immediately (even while onSend is unresolved or fails)
    let resolveSend!: (ok: boolean) => void;
    const pendingSend = vi.fn(() => new Promise<boolean>((r) => { resolveSend = r; }));
    renderComposer({ onSend: pendingSend, onFocusChange });
    await type("Check @");
    expect(panel()).not.toBeNull();
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="composer-send"]')!.click();
    });
    expect(panel()).toBeNull();
    expect(pendingSend).toHaveBeenCalledOnce();
    await act(async () => { resolveSend(false); });
    // Restored draft after failed send stays closed
    expect(panel()).toBeNull();

    // 5a. Blurring the composer outside closes
    await type("@");
    expect(panel()).not.toBeNull();
    act(() => box().blur());
    expect(panel()).toBeNull();

    // 5b. M16 + M15 + N5: Focus moving from composer into an @ panel option keeps panel open;
    // blurring out of the @ panel closes it AND notifies onFocusChange(false)
    const outsideBtn = document.createElement("button");
    document.body.append(outsideBtn);
    try {
      await type("@");
      expect(panel()).not.toBeNull();
      onFocusChange.mockClear();
      const firstOpt = options()[0];
      act(() => {
        box().dispatchEvent(new FocusEvent("focusout", { bubbles: true, relatedTarget: firstOpt }));
        firstOpt.focus();
      });
      // M16: composer onBlur early return keeps panel open when focus enters @ panel
      expect(panel()).not.toBeNull();
      expect(onFocusChange).not.toHaveBeenCalledWith(false);

      // M15 + N5: focus leaving the @ panel to outside closes it and notifies onFocusChange(false)
      act(() => {
        firstOpt.dispatchEvent(new FocusEvent("focusout", { bubbles: true, relatedTarget: outsideBtn }));
        outsideBtn.focus();
      });
      expect(panel()).toBeNull();
      expect(onFocusChange).toHaveBeenCalledWith(false);
    } finally {
      outsideBtn.remove();
    }

    // 6. Switching draftKey on a kept Composer closes immediately (M4: shownKey gate prevents rendering the new source
    // with the old draft) and keeps the panel dismissed when focus/selection lands programmatically at the end of a stored
    // draft ending in "@" without new input (M3/M5; R2-N4).
    await type("hi @");
    expect(panel()).not.toBeNull();
    localStorage.setItem("draft:studio/other-chat", "ping @");
    const otherFiles = vi.fn(() => []);
    renderComposer({
      draftKey: "studio/other-chat",
      mention: { self: "studio/other-chat", files: otherFiles },
      onSend,
      onFocusChange,
    });
    // M4: MentionPanel must not mount for the new conversation during the switch render
    expect(otherFiles).not.toHaveBeenCalled();
    expect(panel()).toBeNull();

    // M3/M5: Programmatic focus + selection at the end of "ping @" in the switched draft keeps the panel dismissed
    const switchedField = box() as HTMLTextAreaElement;
    expect(switchedField.value).toBe("ping @");
    act(() => {
      switchedField.focus();
      switchedField.setSelectionRange(switchedField.value.length, switchedField.value.length);
      switchedField.dispatchEvent(new MouseEvent("click", { bubbles: true }));
      switchedField.dispatchEvent(new Event("select", { bubbles: true }));
    });
    expect(panel()).toBeNull();
  });

  it("caps --picker-room strictly below the pane's [data-chat-header] (N2) and skips no-op resize/scroll re-measures (N3 / R-N3)", async () => {
    const unrelatedHeader = document.createElement("header");
    const chatHeader = document.createElement("header");
    chatHeader.setAttribute("data-chat-header", "");
    document.body.prepend(unrelatedHeader);
    host.prepend(chatHeader);
    const paneWrapper = document.createElement("div");
    host.append(paneWrapper);
    const paneRoot = createRoot(paneWrapper);

    let anchorTop = 700;
    const origRect = Element.prototype.getBoundingClientRect;
    const origOffsetParent = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "offsetParent");
    Object.defineProperty(HTMLElement.prototype, "offsetParent", {
      configurable: true,
      get() { return this.parentElement; },
    });
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (this: Element) {
      if (this === unrelatedHeader) return new DOMRect(0, 0, 390, 200);
      if (this === chatHeader) return new DOMRect(0, 0, 390, 56);
      if (this.parentElement === paneWrapper) return new DOMRect(16, anchorTop, 358, 96);
      return origRect.call(this);
    });
    try {
      act(() =>
        paneRoot.render(
          <Composer draftKey="studio/main-chat" placeholder="" machineId="studio" mention={SOURCE} onSend={async () => true} />,
        ),
      );
      await act(async () => {
        changeComposerField(composerField(paneWrapper), "@");
        await vi.dynamicImportSettled();
      });
      await act(async () => {});
      const card = paneWrapper.querySelector<HTMLElement>('[data-composer-panel="at"]')!.firstElementChild as HTMLElement;
      const room = parseFloat(card.style.getPropertyValue("--picker-room"));
      // Uses pane's [data-chat-header] bottom 56 (not unrelatedHeader bottom 200): 700 - EDGE(8) - 56 - EDGE(8) = 628
      expect(room).toBe(628);

      // R-N3: Repeated resize/scroll with identical geometry must short-circuit without rewriting --picker-room
      const setPropSpy = vi.spyOn(card.style, "setProperty");
      act(() => void window.dispatchEvent(new Event("resize")));
      expect(setPropSpy).not.toHaveBeenCalled();

      // Changing geometry DOES recompute and update --picker-room
      anchorTop = 480;
      act(() => void window.dispatchEvent(new Event("resize")));
      expect(setPropSpy).toHaveBeenCalledWith("--picker-room", "408px");
      expect(parseFloat(card.style.getPropertyValue("--picker-room"))).toBe(408);
    } finally {
      act(() => paneRoot.unmount());
      paneWrapper.remove();
      chatHeader.remove();
      unrelatedHeader.remove();
      if (origOffsetParent) Object.defineProperty(HTMLElement.prototype, "offsetParent", origOffsetParent);
      else delete (HTMLElement.prototype as { offsetParent?: unknown }).offsetParent;
      vi.restoreAllMocks();
    }
  });
});
