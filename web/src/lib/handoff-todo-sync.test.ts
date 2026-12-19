import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { HANDOFF_TODO_LEGACY_GRACE_MS, missingTodoState, type MissingTodoInput } from "./handoff-todo-sync";

interface Fixture {
  grace_ms: number;
  cases: { name: string; input: Record<string, unknown>; expected: { state: string; gone: boolean } }[];
}

const fixture = JSON.parse(readFileSync(resolve(__dirname, "../../../spec/fixtures/handoff-todo-sync/cases.json"), "utf8")) as Fixture;

function inputOf(raw: Record<string, unknown>): MissingTodoInput {
  return {
    todoId: raw.todo_id as string,
    entryWriteSeq: (raw.entry_write_seq as number | null) ?? undefined,
    placementWait: (raw.placement_wait as string | null) ?? undefined,
    sync: {
      loaded: raw.loaded as boolean,
      syncedWriteSeq: raw.synced_write_seq as number,
      refreshPending: raw.refresh_pending as boolean,
      legacyRefetchDone: raw.legacy_refetch_done as boolean,
      legacyElapsedMs: raw.legacy_elapsed_ms as number,
    },
  };
}

describe("handoff missing-todo watermark contract", () => {
  it("uses the shared grace window", () => {
    expect(HANDOFF_TODO_LEGACY_GRACE_MS).toBe(fixture.grace_ms);
  });

  for (const tc of fixture.cases) {
    it(tc.name, () => {
      const state = missingTodoState(inputOf(tc.input));
      const expected = tc.expected.state === "placement_wait" ? "placementWait" : tc.expected.state;
      expect(state).toBe(expected);
      expect(state === "gone").toBe(tc.expected.gone);
    });
  }
});
