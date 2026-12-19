import { describe, expect, it } from "vitest";
import cases from "../../../spec/fixtures/entries/cases.json";
import trayCases from "../../../spec/fixtures/entries/tray/cases.json";
import { assistantEntries, isNotStartedTask, type AssistantEntries, type RunningItem } from "./assistant-entries";
import { withTrayRunning } from "./conversation-tray";
import type { ConversationTray, ConversationTrayEntries } from "./conversation-tray-wire";
import { parkedTaskRoots } from "./parked-task-roots";
import type { FeedItem, TaskPlan } from "./feed";
import type { Todo } from "./todos";
import type { Interaction, Session } from "./types";

// The tray of spec/fixtures/entries (#25810, its README "The tray"), which the manager sorts and sends
// (server/internal/assistant/tray replays the same cases). The web draws In progress from the manager's tray; it still
// sorts the other entries and the rows it draws, so its own sorting must agree with the manager's, and the manager's
// In progress applied to the web's entries must give the rows the case expects.

type Input = { conversation: string; main: string; now: string; todos: Todo[]; sessions: Session[]; interactions: Interaction[]; plans: Record<string, TaskPlan>; feed: FeedItem[] };
type Row = { key: string; root?: string; uncounted?: true; fresh?: true };
type Entry = { n: number; rows?: Row[]; shelved?: Row[] };
type Tray = Record<"running" | "verify" | "parked" | "review" | "finished", Entry>;
type Case = { name: string; input: unknown; expected: { tray: Tray } };

/** The tray the web's own entries draw. In progress's number is the manager's (`hubRunning`): the web counts none. */
function trayOf(input: Input, got: AssistantEntries, hubRunning: number): Tray {
  const byTodo = new Map(input.todos.map((todo) => [todo.id, todo]));
  const rooted = (item: RunningItem, roots: ReadonlyMap<string, string>): Row => {
    if (item.kind !== "task") return { key: item.key };
    const root = roots.get(item.todo.id);
    return root && root !== item.todo.id ? { key: item.key, root: `task:${root}` } : { key: item.key };
  };
  const entry = (n: number, rows: Row[], shelved: Row[] = []): Entry => ({ n, ...(rows.length ? { rows } : {}), ...(shelved.length ? { shelved } : {}) });
  // a task row counts toward its group while the To-dos page counts it open and it has started (assistantEntries)
  const running = got.running.map((item) => {
    const counted = item.kind !== "task" || (item.countsOpen && !isNotStartedTask(item, byTodo, input.plans));
    return counted ? rooted(item, got.runningRoots) : { ...rooted(item, got.runningRoots), uncounted: true as const };
  });
  const parkedRoots = parkedTaskRoots(got.parked, input.todos);
  return {
    running: entry(hubRunning, running, got.shelved.map((item) => rooted(item, got.runningRoots))),
    verify: entry(got.verify.length, got.verify.map((item) => ({ key: item.key }))),
    parked: entry(new Set(parkedRoots.values()).size, got.parked.map((item) => rooted(item, parkedRoots))),
    review: entry(got.review.filter((item) => item.kind !== "task" || item.countsOpen).length,
      got.review.map((item) => (item.kind === "task" && !item.countsOpen ? { key: item.key, uncounted: true as const } : { key: item.key }))),
    finished: entry(got.finished.filter((item) => item.fresh).length,
      got.finished.map((item) => (item.fresh ? { key: item.key, fresh: true as const } : { key: item.key }))),
  };
}

/** In progress's number from its rows alone: one per group with a counted row, one per Agent. */
function groupsOf(entry: Entry): number {
  const groups = new Set<string>();
  for (const row of entry.rows ?? []) if (!row.uncounted) groups.add(row.root ?? row.key);
  return groups.size;
}

for (const [file, list] of [["cases.json", cases.cases], ["tray/cases.json", trayCases.cases]] as const) {
  describe(`the tray in spec/fixtures/entries/${file}`, () => {
    for (const c of list as unknown as Case[]) {
      it(c.name, () => {
        const input = c.input as Input;
        const want = c.expected.tray;
        const own = assistantEntries({ ...input, now: Date.parse(input.now) });
        // the web sorts as the manager does
        expect(trayOf(input, own, want.running.n)).toEqual(want);
        // the case's number and its rows agree, and every root is a row of the entry
        expect(groupsOf(want.running)).toBe(want.running.n);
        const keys = [...(want.running.rows ?? []), ...(want.running.shelved ?? [])].map((row) => row.key);
        for (const row of [...(want.running.rows ?? []), ...(want.running.shelved ?? [])]) if (row.root) expect(keys).toContain(row.root);
        // the manager's In progress on the web's entries: its rows, roots and number
        const tray = { epoch: "e", rev: 1, as_of: 0, entries: want as unknown as ConversationTrayEntries } as ConversationTray;
        const { entries, running } = withTrayRunning(own, tray);
        expect(running).toBe(want.running.n);
        expect(trayOf(input, entries, want.running.n).running).toEqual(want.running);
      });
    }
  });
}
