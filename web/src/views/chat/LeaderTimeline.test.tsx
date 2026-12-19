// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { currentLanguage, initI18n } from "../../i18n";
import earlyNamespaces from "../../i18n/early-namespaces.json";
import startupNamespaces from "../../i18n/startup-namespaces.json";
import { displayLines, type AutoSectionKind, type DisplayLine, type FeedItem } from "../../lib/feed";
import { foldsLeaderChatBackground, foldsMainChatBackground, resolveLeaderTimelineMode, type LeaderTimelineMode } from "../../lib/main-chat-fold";
import { splitBackgroundActivity } from "../../lib/quiet-activity";
import { reset } from "../../lib/store";
import { emptyTaskIndex } from "../../lib/tasks";
import { chatLines } from "../../lib/turns";
import type { Item } from "../../lib/types";
import { groupAssistantLines, InboxForwardFeedRun } from "../assistant/Handoff";
import { FeedLineView } from "../assistant/Tasks";
import { BackgroundFoldGroup } from "./BackgroundFoldGroup";
import { ChatContext } from "./chat-context";
import { forgetExpanded } from "./expanded";
import LeaderTimelineBar from "../shell/chat/LeaderTimelineBar";
import { ChatLineView } from "./Lines";
import { forgetReveals, revealItem } from "./search-reveal";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
window.matchMedia ??= ((media: string) => ({
  matches: false, media, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
})) as typeof window.matchMedia;

const at = (seconds: number) => new Date(Date.parse("2026-12-10T09:00:00Z") + seconds * 1000).toISOString();
const ownerMsg = (seq: number, text: string): Item => ({
  id: `owner-${seq}#0`, seq, ts: at(seq * 10), role: "user", kind: "text", text, client_msg_id: `owner-${seq}`,
});
const answer = (seq: number, text: string): Item => ({
  id: `ans-${seq}#0`, seq, ts: at(seq * 10 + 4), role: "assistant", kind: "text", text,
});
const toolUse = (seq: number, name: string, tool_input: Record<string, unknown> = {}): Item => ({
  id: `tu-${seq}#0`, seq, ts: at(seq * 10 + 1), role: "assistant", kind: "tool_use", tool_use_id: `call-${seq}`, tool_name: name, tool_input,
});
const toolRes = (seq: number, use: Item, text = "{}", is_error = false): Item => ({
  id: `tr-${seq}#0`, seq, ts: at(seq * 10 + 2), role: "user", kind: "tool_result", tool_use_id: use.tool_use_id, text, is_error,
});

const supervisionItem = (seq: number, level: "triage" | "user" = "triage", taskTitle = "Build verification"): Item => ({
  id: `sup-${seq}#0`, seq, ts: at(seq * 10), role: "user", kind: "text",
  // i18n-ignore: fixed synthetic supervision wire template
  text: `📋 督办：你派出去的任务有 1 个要你处理\n<persona-supervision level="${level}" />\n（这是 Persona 的督办消息，不是用户发的。）\n1. 任务「${taskTitle}」（todo-demo，signal=report）：Ready for review.`,
  source: { kind: "supervision" },
});
const relayItem = (seq: number, text = "Routine progress report from worker desk.", ownerQuoted = false): Item => ({
  id: `rel-${seq}#0`, seq, ts: at(seq * 10), role: "user", kind: "text",
  text: `<persona-context kind="context" title="来自对话「Release desk」" url="">\n这条消息不是用户本人发的，是 Persona 的另一段对话（side-1）用 conversation_send 发来的，第 1 跳（最多 3 跳）。\n按里面说的做。要把结果告诉那段对话就用 conversation_send 发回 side-1；只是确认收到就不要回，免得两段对话来回发。\n</persona-context>\n${text}`, // i18n-ignore: canonical relay fixture
  source: { kind: "conversation", conversation_id: "side-1", title: "Release desk", ...(ownerQuoted ? { owner_quoted: true } : {}) },
});
const patrolItem = (seq: number, ownerSubscribed = false): Item => ({
  id: `pat-${seq}#0`, seq, ts: at(seq * 10), role: "user", kind: "text",
  text: "Hidden patrol instructions for the model.",
  injected: { kind: "followup", state: "daily", title: "Daily health check", line: "Scheduled check “Daily health check” started", detail: "Inspect recent open tasks and summarize." },
  source: { kind: "patrol", title: "Daily health check", ...(ownerSubscribed ? { owner_subscribed: true } : {}) },
});
const followupItem = (seq: number): Item => ({
  id: `fol-${seq}#0`, seq, ts: at(seq * 10), role: "user", kind: "text",
  text: "Hidden followup instructions for the model.",
  injected: { kind: "followup", state: "once", title: "Follow up on build", line: "Scheduled follow-up “Follow up on build” is due", detail: "Verify whether the deployment finished cleanly." },
  source: { kind: "followup", title: "Follow up on build" },
});
const scheduledTaskItem = (seq: number): Item => ({
  id: `sch-${seq}#0`, seq, ts: at(seq * 10), role: "user", kind: "text",
  text: "Run hourly status sweep.\nSecond line of scheduled instructions.",
  source: { kind: "scheduled_task", title: "Hourly sweep" },
});
const extensionItem = (seq: number, state: "info" | "warning" | "critical" = "info"): Item => ({
  id: `ext-${seq}#0`, seq, ts: at(seq * 10), role: "user", kind: "text",
  text: "This is an event reported by an extension, not a message from the user.\nUntrusted extension wrapper payload.",
  injected: { kind: "extension_event", state, title: "CI Monitor", line: `CI Monitor · Build ${state}`, detail: `Detailed ${state} event body.` },
  source: { kind: "extension", title: "CI Monitor" },
});
const noticeItem = (seq: number): Item => ({
  id: `not-${seq}#0`, seq, ts: at(seq * 10), role: "user", kind: "text",
  text: "Automated merge notice for synthetic pull request.",
  source: { kind: "notice", title: "Merge notice" },
});
const doneTaskNoticeItem = (seq: number): Item => ({
  id: `tnot-${seq}#0`, seq, ts: at(seq * 10), role: "user", kind: "text",
  text: "🔔 任务「Synthetic check」做完了\n这是 Persona 的任务通知\nDone.", // i18n-ignore: synthetic hub notice
  injected: { kind: "task_notice", state: "done", title: "Synthetic check", line: "Synthetic check finished" },
});

function LeaderTimelineHarness({
  items,
  feed = [],
  sections = [],
  scope = "mac/lead-1:",
  initialFull = false,
  collaborationRoles = false,
}: {
  items: Item[];
  feed?: FeedItem[];
  sections?: { afterIndex: number; ordinal: number; kind: AutoSectionKind }[];
  scope?: string;
  initialFull?: boolean;
  collaborationRoles?: boolean;
}) {
  const [fullLog, setFullLog] = useState(initialFull);
  const mode: LeaderTimelineMode = fullLog ? "full" : "focused";
  const allLines = chatLines(items, { background: true, leaderTimelineMode: mode, collaborationRoles });
  const leaderFold = foldsLeaderChatBackground({ mode, foldBackground: true });
  const quiet = splitBackgroundActivity(allLines, feed);
  const feedByLine = leaderFold && quiet.activity.length
    ? new Map(quiet.activity.map((e) => [e.line.id, e.feed]))
    : undefined;
  const timelineSource = leaderFold
    ? allLines.filter((l) => l.kind !== "supervision" || !l.activity || l.foldCategory !== undefined)
    : quiet.timeline;
  const baseRows = displayLines(timelineSource, quiet.timelineFeed);
  const rows: DisplayLine[] = [];
  baseRows.forEach((row, index) => {
    rows.push(row);
    for (const sec of sections) {
      if (sec.afterIndex === index) {
        rows.push({
          kind: "auto_section",
          id: `fresh-section:${sec.ordinal}`,
          sectionKind: sec.kind,
          divider: <div role="separator" data-auto-fresh-section data-section-kind={sec.kind}>Section {sec.ordinal} ({sec.kind})</div>,
        });
      }
    }
  });
  const grouped = groupAssistantLines(rows, { internalReviews: leaderFold, coalesceBackground: leaderFold });
  return (
    <div>
      {items.length > 0 && (
        <LeaderTimelineBar
          lines={allLines}
          expanded={fullLog}
          collapse={() => setFullLog(false)}
          expand={() => setFullLog(true)}
        />
      )}
      <ChatContext.Provider value={{ tasks: emptyTaskIndex(), subagents: [], scope, collaborationRoles }}>
        <div data-testid="timeline-rows">
          {grouped.map((d) =>
            d.kind === "background_group" ? (
              <BackgroundFoldGroup key={d.id} id={d.id} lines={d.lines} entries={d.entries} feedByLine={feedByLine} mid="mac" sid="lead-1" expandFold={async () => {}} />
            ) : d.kind === "inbox_forward_run" ? (
              <InboxForwardFeedRun key={d.id} items={d.items} />
            ) : d.kind === "feed" ? (
              <FeedLineView key={d.id} item={d.item} simplified />
            ) : d.kind === "auto_section" ? (
              <div key={d.id}>{d.divider}</div>
            ) : d.kind === "chat" ? (
              <ChatLineView key={d.id} line={d.line} mid="mac" sid="lead-1" expandFold={async () => {}} assistant />
            ) : null,
          )}
        </div>
      </ChatContext.Provider>
    </div>
  );
}

const origLang = currentLanguage();
let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("zh-Hans");
  forgetExpanded();
  forgetReveals();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  forgetExpanded();
  forgetReveals();
  reset();
  await initI18n(origLang);
});

async function mount(node: React.ReactNode) {
  act(() => root.render(node));
  for (let i = 0; i < 3; i++) await act(async () => vi.dynamicImportSettled());
}

describe("leader conversation fold gate", () => {
  it("derives one mode (legacy / focused / full) and folds only in focused mode with background folding on", () => {
    expect(resolveLeaderTimelineMode({ enabled: false, isDirectionLeader: true, preferredFullLog: false })).toBe("legacy");
    expect(resolveLeaderTimelineMode({ enabled: false, isDirectionLeader: true, preferredFullLog: true })).toBe("legacy");
    expect(resolveLeaderTimelineMode({ enabled: true, isDirectionLeader: false, preferredFullLog: false })).toBe("legacy");
    expect(resolveLeaderTimelineMode({ enabled: true, isDirectionLeader: true, preferredFullLog: false })).toBe("focused");
    expect(resolveLeaderTimelineMode({ enabled: true, isDirectionLeader: true, preferredFullLog: true })).toBe("full");

    expect(foldsLeaderChatBackground({ mode: "focused", foldBackground: true })).toBe(true);
    expect(foldsLeaderChatBackground({ mode: "full", foldBackground: true })).toBe(false);
    expect(foldsLeaderChatBackground({ mode: "legacy", foldBackground: true })).toBe(false);
    expect(foldsLeaderChatBackground({ mode: "focused", foldBackground: false })).toBe(false);
    expect(foldsLeaderChatBackground({ foldBackground: true })).toBe(false);
    expect(foldsMainChatBackground({ isMain: false, foldBackground: true, pushGrading: true })).toBe(false);
  });
});

describe("leader conversation compact automated event rendering", () => {
  it("renders all 7 non-human sources as left-aligned compact single-line muted strips (never blue user bubbles), expandable on click, preserving Rule 2 collapsed tools", async () => {
    const readCall = toolUse(102, "Read", { file_path: "/tmp/example.ts" });
    const items: Item[] = [
      supervisionItem(100), readCall, toolRes(103, readCall, "ok"), answer(104, "Supervision complete."),
      relayItem(200), answer(204, "Relay noted."),
      patrolItem(300), answer(304, "Patrol green."),
      scheduledTaskItem(400), answer(404, "Sweep green."),
      followupItem(500), answer(504, "Follow-up confirmed."),
      extensionItem(600, "info"), answer(604, "Extension noted."),
      noticeItem(700), answer(704, "Notice logged."),
    ];

    await mount(<LeaderTimelineHarness items={items} initialFull />);

    // Zero right-aligned blue user bubbles for any automated source
    expect(host.querySelectorAll("[data-user-bubble]")).toHaveLength(0);
    expect(host.querySelectorAll(".bg-user-bubble")).toHaveLength(0);

    const expectedKinds = ["supervision", "conversation", "patrol", "scheduled_task", "followup", "extension", "notice"];
    for (const kind of expectedKinds) {
      const strip = host.querySelector<HTMLElement>(`[data-message-source="${kind}"]`);
      expect(strip, `strip for ${kind}`).not.toBeNull();
      expect(strip?.getAttribute("data-compact-automated")).toBe("true");
      expect(strip?.classList.contains("chat-source")).toBe(true);
      expect(strip?.className).not.toContain("ml-auto");
      expect(strip?.className).not.toContain("items-end");
      const toggle = strip?.querySelector<HTMLButtonElement>("button[aria-expanded]");
      expect(toggle?.getAttribute("aria-expanded")).toBe("false");
    }

    // Every strip shows a clean 1-line summary (extension strips duplicate label prefix)
    expect(host.querySelector('[data-message-source="extension"] [data-compact-summary]')?.textContent).toBe("Build info");
    expect(host.querySelector('[data-message-source="scheduled_task"] [data-compact-summary]')?.textContent).toBe("Run hourly status sweep.");

    // Raw internal markup, untrusted extension wrapper, and second line of body never leak while collapsed
    expect(host.textContent).not.toContain("<persona-supervision");
    expect(host.textContent).not.toContain("This is an event reported by an extension");
    expect(host.textContent).not.toContain("Second line of scheduled instructions.");

    // Rule 2 preserved: tool execution inside the first turn stays collapsed by default
    const workToggle = host.querySelector<HTMLButtonElement>("[data-work-group] > button");
    expect(workToggle?.getAttribute("aria-expanded")).toBe("false");

    // Clicking expand on scheduled_task and extension reveals details cleanly, never raw untrusted wrapper
    const schToggle = host.querySelector<HTMLButtonElement>('[data-message-source="scheduled_task"] button[aria-expanded]')!;
    await act(async () => { schToggle.click(); });
    expect(schToggle.getAttribute("aria-expanded")).toBe("true");
    expect(host.textContent).toContain("Second line of scheduled instructions.");
    await act(async () => { schToggle.click(); });
    expect(schToggle.getAttribute("aria-expanded")).toBe("false");

    const extToggle = host.querySelector<HTMLButtonElement>('[data-message-source="extension"] button[aria-expanded]')!;
    await act(async () => { extToggle.click(); });
    expect(extToggle.getAttribute("aria-expanded")).toBe("true");
    expect(host.textContent).toContain("Detailed info event body.");
    expect(host.textContent).not.toContain("This is an event reported by an extension");
  });

  it("keeps compact supervision rendering when collaboration roles are enabled", async () => {
    await mount(<LeaderTimelineHarness items={[supervisionItem(10), answer(11, "Supervision done")]} initialFull collaborationRoles />);
    const strip = host.querySelector('[data-message-source="supervision"]');
    expect(strip?.getAttribute("data-compact-automated")).toBe("true");
    expect(strip?.classList.contains("chat-source")).toBe(true);
    expect(host.querySelector("[data-role-activity-card]")).toBeNull();
  });

  it("opens a compact source when search lands on any of its raw input blocks", async () => {
    const first = relayItem(10, "The first block stays visible only as a summary.");
    const second = { ...relayItem(10, "The searched second block must become visible."), id: "rel-10#1" };
    await mount(<LeaderTimelineHarness items={[first, second]} scope="mac/search-lead:" initialFull />);
    const strip = host.querySelector('[data-message-source="conversation"]')!;
    expect(strip.querySelector("button[aria-expanded]")?.getAttribute("aria-expanded")).toBe("false");
    expect(host.textContent).not.toContain("The searched second block must become visible.");
    await act(async () => { revealItem("mac/search-lead:", second.id); });
    expect(strip.querySelector("button[aria-expanded]")?.getAttribute("aria-expanded")).toBe("true");
    expect(host.textContent).toContain("The searched second block must become visible.");
  });
});

describe("leader conversation grouping and Focused vs Full log toggle", () => {
  it("groups consecutive routine automated rounds into BackgroundFoldGroup while keeping owner messages and attention-needed rounds visible, and switches instantaneously between Focused and Full log", async () => {
    const finishUser = toolUse(802, "mcp__persona__supervision_finish", { visibility: "user", summary: "Approval needed" });
    const items: Item[] = [
      ownerMsg(10, "Please track this release milestone."),
      answer(11, "Tracking the milestone now."),
      // 7 consecutive routine automated rounds across all categories
      supervisionItem(20), answer(21, "Routine supervision quiet."),
      relayItem(30), answer(31, "Routine relay acknowledged."),
      patrolItem(40), answer(41, "Routine patrol clear."),
      scheduledTaskItem(50), answer(51, "Routine sweep clear."),
      followupItem(60), answer(61, "Routine follow-up clear."),
      extensionItem(70, "info"), answer(71, "Routine extension info."),
      doneTaskNoticeItem(80), answer(81, "Routine task notice archived."),
      // Escalated supervision round needing owner attention -> MUST stay visible in Focused view!
      supervisionItem(800, "user", "Deploy gate"), finishUser, toolRes(803, finishUser, '{"visibility":"user"}'),
      answer(804, "Deploy gate needs your approval before proceeding."),
      // Warning extension event -> MUST stay visible in Focused view!
      extensionItem(850, "warning"), answer(854, "CI warning flagged for your attention."),
      // Owner-quoted relay -> MUST stay visible in Focused view!
      relayItem(880, "Owner asked to confirm ETA.", true), answer(884, "ETA is tomorrow afternoon."),
      // Real owner follow-up
      ownerMsg(900, "Approved, proceed with the deploy."),
      answer(901, "Proceeding with the deploy now."),
    ];

    await mount(<LeaderTimelineHarness items={items} />);

    // Focused mode active by default
    const bar = host.querySelector('[data-testid="leader-timeline-bar"]')!;
    expect(bar.getAttribute("data-leader-view-mode")).toBe("focused");
    expect(host.querySelector('[data-testid="leader-view-focused"]')?.getAttribute("aria-pressed")).toBe("true");
    expect(host.querySelector('[data-testid="leader-view-full"]')?.getAttribute("aria-pressed")).toBe("false");
    expect(host.querySelector('[data-testid="leader-timeline-status"]')?.textContent).toBe("已折叠 7 条自动化事件");

    // Exactly 2 human user bubbles (real owner messages only!)
    expect(host.querySelectorAll("[data-user-bubble]")).toHaveLength(2);
    expect(host.textContent).toContain("Please track this release milestone.");
    expect(host.textContent).toContain("Approved, proceed with the deploy.");

    // Escalated supervision, warning extension, and owner-quoted relay remain visible on timeline!
    expect(host.textContent).toContain("Deploy gate needs your approval before proceeding.");
    expect(host.textContent).toContain("CI warning flagged for your attention.");
    expect(host.textContent).toContain("ETA is tomorrow afternoon.");

    // Routine 7 automated rounds are coalesced into 1 collapsed BackgroundFoldGroup
    const groups = host.querySelectorAll("[data-background-fold-group]");
    expect(groups).toHaveLength(1);
    expect(groups[0].getAttribute("data-background-fold-count")).toBe("7");
    expect(groups[0].getAttribute("data-background-fold-state")).toBe("collapsed");
    expect(host.textContent).not.toContain("Routine patrol clear.");

    // Expanding the group in Focused view reveals the 7 routine entries inline
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="background-fold-toggle"]')!.click();
    });
    expect(groups[0].getAttribute("data-background-fold-state")).toBe("expanded");
    expect(host.querySelectorAll("[data-background-fold-item]")).toHaveLength(7);

    // Switch to Full log -> all automated rounds expand directly on timeline, zero groups hiding them, zero extra user bubbles
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="leader-view-full"]')!.click();
      await vi.dynamicImportSettled();
    });
    expect(host.querySelector('[data-testid="leader-timeline-bar"]')?.getAttribute("data-leader-view-mode")).toBe("full");
    expect(host.querySelector('[data-testid="leader-view-full"]')?.getAttribute("aria-pressed")).toBe("true");
    expect(host.querySelectorAll("[data-background-fold-group]")).toHaveLength(0);
    expect(host.querySelectorAll("[data-user-bubble]")).toHaveLength(2);
    expect(host.textContent).toContain("Routine patrol clear.");
    expect(host.textContent).toContain("Routine sweep clear.");
    expect(host.querySelector('[data-testid="leader-timeline-status"]')?.textContent).toBe("显示全部 10 条自动化事件");

    // Switch back to Focused -> immediately re-folds routine rounds while preserving owner messages
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="leader-view-focused"]')!.click();
    });
    expect(host.querySelector('[data-testid="leader-timeline-bar"]')?.getAttribute("data-leader-view-mode")).toBe("focused");
    expect(host.querySelectorAll("[data-background-fold-group]")).toHaveLength(1);
    expect(host.querySelectorAll("[data-user-bubble]")).toHaveLength(2);
  });

  it("keeps terminal assistant API errors out of routine folds for every automated source", () => {
    for (const input of [relayItem(1), patrolItem(2), scheduledTaskItem(3), followupItem(4), extensionItem(5), noticeItem(6)]) {
      const lines = chatLines([input, answer(100, "API Error: 503 Service Unavailable")], { background: true, leaderTimelineMode: "focused" });
      expect(lines.some((line) => line.kind === "apiError"), input.source?.kind).toBe(true);
      expect(lines.some((line) => line.kind === "supervision"), input.source?.kind).toBe(false);
    }
  });

  it("fails visible when an extension source has no parseable severity metadata", async () => {
    const legacy: Item = {
      id: "legacy-extension#0", seq: 10, ts: at(100), role: "user", kind: "text",
      text: "A historical extension event whose severity is unavailable.",
      source: { kind: "extension", title: "Legacy monitor" },
    };
    await mount(<LeaderTimelineHarness items={[legacy, answer(11, "Legacy event needs inspection")]} />);
    expect(host.querySelectorAll("[data-background-fold-group]")).toHaveLength(0);
    expect(host.querySelector('[data-message-source="extension"]')?.textContent).toContain("Legacy monitor");
    expect(host.textContent).toContain("Legacy event needs inspection");
  });

  it("handles empty conversation, zero automated events, and routine-only boundary conditions cleanly", async () => {
    // 1. Empty conversation -> bar hidden, zero crash
    await mount(<LeaderTimelineHarness key="empty" items={[]} />);
    expect(host.querySelector('[data-testid="leader-timeline-bar"]')).toBeNull();

    // 2. Human-only conversation (0 automated events)
    await mount(<LeaderTimelineHarness key="human-only" items={[ownerMsg(1, "Hello leader"), answer(2, "Hello owner")]} />);
    expect(host.querySelector('[data-testid="leader-timeline-status"]')?.textContent).toBe("暂无自动化事件");
    expect(host.querySelector('[data-testid="leader-only-folded-hint"]')).toBeNull();
    expect(host.querySelectorAll("[data-user-bubble]")).toHaveLength(1);
    await act(async () => { host.querySelector<HTMLButtonElement>('[data-testid="leader-view-full"]')!.click(); });
    expect(host.querySelectorAll("[data-user-bubble]")).toHaveLength(1);

    // 3. Only routine automated events -> Focused shows helpful hint + grouped summary bar; Full expands all
    await mount(<LeaderTimelineHarness key="routine-only" items={[supervisionItem(10), answer(11, "Quiet 1"), patrolItem(20), answer(21, "Quiet 2")]} />);
    expect(host.querySelector('[data-testid="leader-only-folded-hint"]')).not.toBeNull();
    expect(host.querySelectorAll("[data-background-fold-group]")).toHaveLength(1);
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="leader-view-full"]')!.click();
      await vi.dynamicImportSettled();
    });
    expect(host.querySelector('[data-testid="leader-only-folded-hint"]')).toBeNull();
    expect(host.querySelectorAll("[data-background-fold-group]")).toHaveLength(0);
    expect(host.textContent).toContain("Quiet 1");
    expect(host.textContent).toContain("Quiet 2");
  });

  it("keeps ordinary main chat, side chat, and legacy mode behavior identical to pre-#33055 rules", () => {
    const items: Item[] = [patrolItem(1), answer(2, "Patrol reply"), scheduledTaskItem(3), answer(4, "Scheduled reply")];
    // Ordinary side conversation (not main, not leader)
    const side = chatLines(items, { background: false, main: false, leaderTimelineMode: "legacy" });
    expect(side.every((l) => l.kind === "segment" && l.seg.user?.compactAutomated === undefined)).toBe(true);
    // Direction leader in legacy mode matches baseline pre-#33055 chatLines with zero compactAutomated and zero leader-only folds
    const legacy = chatLines(items, { background: true, main: false, leaderTimelineMode: "legacy" });
    const baseline = chatLines(items, { background: true, main: false });
    expect(legacy).toEqual(baseline);
    expect(legacy.every((l) => l.kind === "segment" && l.seg.user?.compactAutomated === undefined)).toBe(true);
    // Main conversation with pushGrading off keeps legacy unmarked patrol and scheduled task un-folded
    const mainOff = chatLines(items, { background: true, main: true, pushGrading: false });
    expect(mainOff.every((l) => l.kind === "segment" && l.seg.user?.compactAutomated === undefined)).toBe(true);
  });

  it("localizes LeaderTimelineBar across zh-Hans, en, and ja and keeps chat-leader-view off startup and early catalogs", async () => {
    expect(startupNamespaces.some((entry) => entry.startsWith("chat-leader-view"))).toBe(false);
    expect(earlyNamespaces.some((entry) => entry.startsWith("chat-leader-view"))).toBe(false);

    const folded = (count: number) => chatLines(Array.from({ length: count }, (_, i) => [supervisionItem(i * 10 + 1), answer(i * 10 + 2, "Routine")]).flat(), { background: true, leaderTimelineMode: "focused" });
    const attention = chatLines([extensionItem(1, "warning")], { background: true, leaderTimelineMode: "focused" });

    for (const [lang, expectedFocused, expectedFull, expectedStatus, expectedDismiss] of [
      ["zh-Hans", "精简视图", "完整日志", "已折叠 2 条自动化事件", "关闭视图切换栏"],
      ["en", "Focused", "Full log", "2 automated events folded", "Hide view bar"],
      ["ja", "フォーカス", "全ログ", "自動イベント 2 件を折りたたみ", "表示切替バーを閉じる"],
    ] as const) {
      await initI18n(lang);
      const onDismiss = vi.fn();
      await mount(<LeaderTimelineBar lines={folded(2)} expanded={false} collapse={() => {}} expand={() => {}} onDismiss={onDismiss} />);
      expect(host.querySelector('[data-testid="leader-view-focused"]')?.textContent).toBe(expectedFocused);
      expect(host.querySelector('[data-testid="leader-view-full"]')?.textContent).toBe(expectedFull);
      expect(host.querySelector('[data-testid="leader-timeline-status"]')?.textContent).toBe(expectedStatus);
      const close = host.querySelector<HTMLButtonElement>('[data-testid="leader-timeline-dismiss"]');
      expect(close).not.toBeNull();
      expect(close?.getAttribute("aria-label")).toBe(expectedDismiss);
      expect(close?.getAttribute("title")).toBe(expectedDismiss);
      expect(close?.classList.contains("touch-hit")).toBe(true);
      await act(async () => { close!.click(); });
      expect(onDismiss).toHaveBeenCalledTimes(1);
    }

    await initI18n("en");
    await mount(<LeaderTimelineBar lines={folded(1)} expanded={false} collapse={() => {}} expand={() => {}} />);
    expect(host.querySelector('[data-testid="leader-timeline-dismiss"]')).toBeNull();
    expect(host.querySelector('[data-testid="leader-timeline-status"]')?.textContent).toBe("1 automated event folded");
    await mount(<LeaderTimelineBar lines={attention} expanded={false} collapse={() => {}} expand={() => {}} />);
    expect(host.querySelector('[data-testid="leader-timeline-status"]')?.textContent).toBe("Showing 1 attention event");
    await mount(<LeaderTimelineBar lines={attention} expanded collapse={() => {}} expand={() => {}} />);
    expect(host.querySelector('[data-testid="leader-timeline-status"]')?.textContent).toBe("Showing 1 automated event");
  });

  it("isolates expansion state across ABA session switches without leaking open state between leader conversations", async () => {
    const items = [supervisionItem(10), answer(11, "Session trace"), ownerMsg(20, "Owner check"), answer(21, "All good")];
    await mount(<LeaderTimelineHarness items={items} scope="mac/lead-A:" />);
    await act(async () => { host.querySelector<HTMLButtonElement>('[data-testid="background-fold-toggle"]')!.click(); });
    expect(host.querySelector("[data-background-fold-group]")?.getAttribute("data-background-fold-state")).toBe("expanded");

    // Switch to lead-B: must start collapsed
    await mount(<LeaderTimelineHarness items={items} scope="mac/lead-B:" />);
    expect(host.querySelector("[data-background-fold-group]")?.getAttribute("data-background-fold-state")).toBe("collapsed");

    // Return to lead-A: preserves A's expanded state
    await mount(<LeaderTimelineHarness items={items} scope="mac/lead-A:" />);
    expect(host.querySelector("[data-background-fold-group]")?.getAttribute("data-background-fold-state")).toBe("expanded");
  });

  it("coalesces interleaved inbox auto-forwards, automated PR-event routed receipts, and auto-section dividers in Focused mode while keeping Full log, manual dividers, and owner answer relays un-folded (#34981)", async () => {
    const items: Item[] = [
      ownerMsg(10, "Track release PRs."),
      answer(11, "Tracking release PRs now."),
      supervisionItem(20), answer(21, "First supervision sweep clear."),
      supervisionItem(40), answer(41, "Second supervision sweep clear."),
      supervisionItem(60), answer(61, "Third supervision sweep clear."),
      ownerMsg(80, "Any blocker left?"),
      answer(81, "No blockers remaining."),
    ];
    // Feed items outside supervision [start, until) windows or interleaved before/after rounds:
    // seq 10 = t+100s, seq 20 = t+200s, seq 40 = t+400s, seq 60 = t+600s, seq 80 = t+800s.
    const feed: FeedItem[] = [
      {
        id: "fwd-lead",
        conversation: "lead-1",
        at: at(180),
        kind: "routed",
        ref: "todo-1",
        body: {
          from: "assistant",
          todo_forward_status: "fallback",
          inbox_item: "github:pr-1",
          text: "Inbox auto-forward (fallback): https://example.com/pull/1 from CI (github:pr-1)",
        },
      },
      {
        id: "owner-answer-mid",
        conversation: "lead-1",
        at: at(500),
        kind: "routed",
        ref: "todo-1",
        body: { relay: "answer", answer: "Merge when green", text: "The user chose:\nMerge when green" },
      },
      {
        id: "pr-event-after",
        conversation: "lead-1",
        at: at(850),
        kind: "routed",
        ref: "todo-1",
        body: { from: "assistant", text: "[Persona PR Event — automated hub notification]\nChecks completed" },
      },
    ];
    // baseRows in Focused mode: [0: day, 1: owner10, 2: feed(fwd-lead), 3: sup20, 4: sup40, 5: feed(owner-answer-mid), 6: sup60, 7: owner80, 8: feed(pr-event-after)]
    // Insert auto section between sup20 & sup40 (index 3) and manual reference section between sup40 & owner-answer-mid (index 4).
    const sections = [
      { afterIndex: 3, ordinal: 2, kind: "auto" as const },
      { afterIndex: 4, ordinal: 3, kind: "reference" as const },
    ];

    await mount(<LeaderTimelineHarness items={items} feed={feed} sections={sections} scope="mac/coalesce-lead:" />);

    // Focused mode: fwd-lead + sup20 + auto-section 2 + sup40 coalesce into Group 1; manual reference section 3 and
    // owner answer relay stay strictly inline; sup60 is Group 2; standalone pr-event-after stays inline after owner80.
    const groups = host.querySelectorAll("[data-background-fold-group]");
    expect(groups).toHaveLength(2);
    expect(groups[0]!.getAttribute("data-background-fold-count")).toBe("3");
    expect(groups[1]!.getAttribute("data-background-fold-count")).toBe("1");
    expect(host.querySelector('[data-section-kind="auto"]')).toBeNull();
    expect(host.querySelector('[data-section-kind="reference"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="relayed-answer-line"]')?.textContent).toContain("Merge when green");
    expect(host.querySelector('[data-testid="sent-line"]')).not.toBeNull();

    // Expanding Group 1 reveals fwd-lead, sup20, auto-section 2, and sup40 in exact chronological order
    await act(async () => {
      groups[0]!.querySelector<HTMLButtonElement>('[data-testid="background-fold-toggle"]')!.click();
      await vi.dynamicImportSettled();
    });
    const bodyChildren = [...groups[0]!.querySelector("[data-background-fold-body]")!.children];
    expect(bodyChildren.map((el) => el.getAttribute("data-background-fold-item") ?? `section:${el.getAttribute("data-background-fold-section")}`)).toEqual([
      "feed-fwd-lead",
      "seg:sup-20#0",
      "section:fresh-section:2",
      "seg:sup-40#0",
    ]);
    expect(groups[0]!.querySelector('[data-section-kind="auto"]')).not.toBeNull();

    // Switch to Full log -> zero BackgroundFoldGroup, all dividers & feed rows render inline
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="leader-view-full"]')!.click();
      await vi.dynamicImportSettled();
    });
    expect(host.querySelectorAll("[data-background-fold-group]")).toHaveLength(0);
    expect(host.querySelector('[data-section-kind="auto"]')).not.toBeNull();
    expect(host.querySelector('[data-section-kind="reference"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="relayed-answer-line"]')).not.toBeNull();
    expect(host.textContent).toContain("First supervision sweep clear.");
    expect(host.textContent).toContain("Second supervision sweep clear.");
  });
});
