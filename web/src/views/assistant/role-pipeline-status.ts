// The task's own status beside its collaboration pipeline (#33033). The pipeline document says `running` until a stage
// receipt arrives, so a stage whose Agent stopped on an error (a sign-in error, a model error, a usage limit) would keep
// saying Running while the task's row and header say Interrupted. Every pipeline surface (the stage line, the compact
// rail, the direction strip) reads the task's status here, with the same function and the same store the task's row and
// the task panel's header use (statusOf, as useTaskNow reads it), so they cannot disagree. No request of its own.
import type { TaskPlan } from "../../lib/feed";
import { useFeed } from "../../lib/feed";
import { sameManager } from "../../lib/manager-choice";
import { rolePipelineStop, type RolePipelineState, type RolePipelineStop } from "../../lib/role-pipeline";
import { taskSessionLookup, useStore, type State } from "../../lib/store";
import { TODO_STATUS_INFO, type Todo } from "../../lib/todos";
import { answeredLookup } from "./answered-lookup";
import { statusOf } from "./Tasks";

/** A stage whose Agent stopped: the task's status, its word as the task's row says it, and whether its tone is red
 *  (Interrupted, Didn't start) rather than orange (Usage limit). */
export interface StoppedStage {
  stop: RolePipelineStop;
  label: string;
  red: boolean;
}

function stoppedStage(state: RolePipelineState | undefined, status: string | undefined): StoppedStage | undefined {
  const stop = rolePipelineStop(state, status);
  return stop ? { stop, label: TODO_STATUS_INFO[stop].label, red: TODO_STATUS_INFO[stop].tone === "red" } : undefined;
}

/** The task's status as its row says it, read as useTaskNow reads it (views/assistant/Tasks.tsx taskNowIn). */
function taskStatusIn(s: State, todo: Todo, plans: Record<string, TaskPlan>): string {
  return statusOf(todo, answeredLookup(taskSessionLookup(s), s.interactions, s.answered), plans);
}

const findTodo = (s: State, id: string, manager?: string) => s.todos.find((t) => t.id === id && (!manager || sameManager(t.manager, manager)));

/** The stopped stage of the task's active pipeline in `state`, or undefined. One store selector answers a string, so a
 *  push about another Agent draws nothing again. A task the store does not hold keeps the pipeline's own word. */
export function useStoppedStage(todoId: string | undefined, manager: string | undefined, state: RolePipelineState | undefined): StoppedStage | undefined {
  const plans = useFeed((s) => s.plans);
  const status = useStore((s) => {
    // A pipeline that waits for review, passed or ended keeps its own word: nothing to read.
    if (!todoId || !activeState(state)) return undefined;
    const todo = findTodo(s, todoId, manager);
    return todo ? taskStatusIn(s, todo, plans) : undefined;
  });
  return stoppedStage(state, status);
}

/** useStoppedStage for each of several tasks (the direction strip's cards), in their order, with one selector. */
export function useStoppedStages(todos: readonly Todo[]): (StoppedStage | undefined)[] {
  const plans = useFeed((s) => s.plans);
  const statuses = useStore((s) => todos.map((todo) => activeState(todo.role_pipeline?.state) ? taskStatusIn(s, todo, plans) : undefined));
  return todos.map((todo, i) => stoppedStage(todo.role_pipeline?.state, statuses[i]));
}

/** The states rolePipelineStop can take the task's status in. */
const activeState = (state: RolePipelineState | undefined) => state === "ready" || state === "running" || state === "rework";
