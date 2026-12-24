import { directUserInteraction, taskRequestRouting, type AssistantEntriesInput } from "./assistant-entries";
import { rowKey } from "./child-sessions";
import { childCards } from "./folded-rows";
import { sameManager } from "./manager-choice";
import { taskCardSlots, taskInConversation } from "./task-cards";
import { byTime } from "./times";
import { ownerRequestElsewhere } from "./todo-triage";
import type { Interaction } from "./types";
import { heldForBriefing, type SessionLookup } from "./todos";

export type DecisionCard = { interaction: Interaction; taskTitle?: string };

export function decisionKey(ix: Interaction): string {
  return JSON.stringify([ix.manager ?? "", ix.machine_id, ix.session_id, ix.id]);
}

// Cards whose dock was actually shown in this browser, newest first. Re-entering a conversation keeps a run whose
// keys are all here folded instead of popping it open again. This is presentation memory, never decision state.
export const DECISION_SHOWN_STORAGE_KEY = "persona.decisionShown.v1";
export const DECISION_SHOWN_LIMIT = 200;

type ShownDecision = { conversation: string; key: string };

function decisionStorage(): Storage | null {
  try {
    return typeof localStorage === "undefined" ? null : localStorage;
  } catch {
    return null;
  }
}

function shownEntries(store?: Storage): ShownDecision[] {
  try {
    const raw = (store ?? decisionStorage())?.getItem(DECISION_SHOWN_STORAGE_KEY);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.flatMap((entry) => {
      if (!entry || typeof entry !== "object") return [];
      const { conversation, key } = entry as Record<string, unknown>;
      return typeof conversation === "string" && conversation && typeof key === "string" && key
        ? [{ conversation, key }]
        : [];
    });
  } catch {
    return [];
  }
}

export function shownDecisionKeys(conversation: string, store?: Storage): ReadonlySet<string> {
  if (!conversation) return new Set();
  return new Set(shownEntries(store).filter((entry) => entry.conversation === conversation).map((entry) => entry.key));
}

export function rememberDecisionShown(conversation: string, key: string, store?: Storage): void {
  if (!conversation || !key) return;
  const target = store ?? decisionStorage();
  if (!target) return;
  const entries = shownEntries(target);
  const next = [{ conversation, key },
    ...entries.filter((entry) => entry.conversation !== conversation || entry.key !== key)].slice(0, DECISION_SHOWN_LIMIT);
  try {
    target.setItem(DECISION_SHOWN_STORAGE_KEY, JSON.stringify(next));
  } catch {
    // Private mode, a full quota or blocked storage only loses this convenience memory.
  }
}

type TaskDecisionInput = Pick<AssistantEntriesInput, "conversation" | "conversationMachine" | "main" | "manager" | "todos" | "interactions" | "feed" | "plans" | "cards"> & {
  lookup: SessionLookup;
  /** Chat also needs these identities to suppress an old fold into the original conversation. */
  includeHandoffs?: boolean;
};

function routedTaskRequests(input: TaskDecisionInput) {
  const { conversation, main, manager, feed, plans, cards, lookup } = input;
  const interactions = input.interactions.filter((ix) => sameManager(ix.manager, manager));
  if (!interactions.length) return [];
  const todos = input.todos.filter((todo) => sameManager(todo.manager, manager));
  const byTodo = new Map(todos.map((todo) => [todo.id, todo]));
  const slots = taskCardSlots(conversation, cards ?? [], feed, plans, todos, main === conversation);
  const orderedTasks = slots.flatMap((card) => {
    const todo = card.todo_id ? byTodo.get(card.todo_id) : undefined;
    return todo ? [todo] : [];
  });
  // Route only the tasks that belong here; a task merely watched by the main conversation cannot take a request's home.
  const scopedTasks = orderedTasks.filter((todo) => taskInConversation(todo, conversation));
  // After a handback the previous supervisor can lose its task slot before the worker fold updates.
  // Use those bindings only to suppress the old card, never to add a task to this conversation.
  const folded = input.conversationMachine ? childCards(interactions, input.conversationMachine, conversation)
    : interactions.filter((ix) => ix.folded_under === conversation);
  const workers = new Set(folded.filter((ix) => !ix.delegating && !directUserInteraction(ix)).map((ix) => rowKey(ix.machine_id, ix.session_id)));
  const previous = workers.size ? todos.filter((todo) => !taskInConversation(todo, conversation) &&
    ownerRequestElsewhere(todo, conversation) && todo.agents?.some((a) => !a.released_at && workers.has(rowKey(a.machine_id, a.session_id)))) : [];
  const { requestsFor, formerFold } = taskRequestRouting([...scopedTasks, ...previous], interactions, lookup, conversation, input.conversationMachine, todos);
  return [
    ...scopedTasks.map((todo) => ({
      todo, asks: requestsFor(todo).asks, handedOff: formerFold(todo) || ownerRequestElsewhere(todo, conversation, main === conversation),
    })),
    ...previous.filter(formerFold).map((todo) => ({
      todo, handedOff: true, asks: requestsFor(todo).asks.filter((ix) => folded.includes(ix) && !directUserInteraction(ix)),
    })),
  ];
}

/** A stale worker fold must not add a sidebar badge for a request owned elsewhere or held for briefing. */
export function withheldRowCards(input: TaskDecisionInput): Set<Interaction> {
  return new Set(routedTaskRequests(input).flatMap(({ todo, asks, handedOff }) =>
    handedOff || heldForBriefing(todo) ? asks.filter((ix) => !directUserInteraction(ix)) : []));
}

export function taskDecisionCards(input: TaskDecisionInput): (DecisionCard & { handedOff?: boolean })[] {
  return routedTaskRequests(input).flatMap(({ todo, asks, handedOff }) => asks.flatMap((interaction) => {
    const card = { interaction, taskTitle: todo.title };
    if (!handedOff || directUserInteraction(interaction)) return [card];
    return input.includeHandoffs ? [{ ...card, handedOff: true }] : [];
  }));
}

/** Keep the conversation's blocking cards in their incoming order, then show the tasks' oldest cards. */
export function decisionCards(own: readonly Interaction[], tasks: readonly DecisionCard[]): DecisionCard[] {
  const seen = new Set<string>();
  const cards = [...own.map((interaction) => ({ interaction })),
    ...[...tasks].sort((a, b) => byTime(a.interaction.created_at, b.interaction.created_at))];
  return cards.filter(({ interaction }) => {
    const key = decisionKey(interaction);
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
}

export function decisionPosition(keys: readonly string[], current: string | undefined, previous: number): number {
  const stillThere = current === undefined ? -1 : keys.indexOf(current);
  return stillThere >= 0 ? stillThere : Math.min(Math.max(previous, 0), keys.length - 1);
}

export function decisionDots(count: number, current: number): number[] {
  const size = Math.min(7, count);
  const first = Math.min(Math.max(current - 3, 0), count - size);
  return Array.from({ length: size }, (_, offset) => first + offset);
}
