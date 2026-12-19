// Hand-off queue and delivery logic for Personal To-dos (#19908):
// mirrors Inbox's 5-second Undo/View HandOffQueue experience while talking exclusively to
// GET/POST /api/v1/modules/personal-todos/items/{id}/handoff and Persona's session transport.
import { useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { ApiError, errorText } from "../../lib/api";
import { startConversation } from "../../lib/assistant-start";
import { conversationPage } from "../../lib/conversation-page";
import { activityOf, baseName, sessionTitle, uuid } from "../../lib/format";
import {
  HandOffQueue,
  type AgentChoice,
  type HandOffJob,
  type HandOffPreset,
  type HandOffTarget,
} from "../../lib/inbox-handoff";
import { ownerHeaders } from "../../lib/manager-choice";
import { machineWithHub } from "../../lib/mesh";
import { openNewAgent } from "../../lib/new-agent";
import { isTransient } from "../../lib/ops";
import {
  adoptConversation,
  entryReason,
  noteSent,
  outboxEntry,
  queueToSession,
  retryOutboxEntry,
} from "../../lib/outbox";
import { navigate, type Route } from "../../lib/router";
import { getState, refreshAssistant } from "../../lib/store";
import { byTime } from "../../lib/times";
import {
  handoffPersonalTodoToMain,
  personalTodoHandoffContext,
  personalTodoHandoffMessage,
  recordPersonalTodoHandoff,
  type PersonalTodo,
  type PersonalTodoHandoff,
  type PersonalTodoHandoffOffers,
  type PersonalTodoSessionRef,
} from "./api";

export interface PersonalTodoHandOffPayload {
  item: PersonalTodo;
  manager: string;
  onItemUpdated?: (item: PersonalTodo) => void;
}

const attempts = new Map<number, { text: string; id: string }>();
const outboxIds = new Map<number, string>();
const places = new Map<number, PersonalTodoSessionRef>();

const mayHaveGone = (e: unknown) =>
  isTransient(e) ||
  (e instanceof ApiError && (e.code === "assistant_in_doubt" || e.code === "assistant_offline"));

// ---- per-item typed hand-off drafts (kept across switching items, restored on Undo) ----

const typedAsks = new Map<string, string>();
const typedAskListeners = new Set<() => void>();

export function personalTodoTypedAsk(itemId: string): string {
  return typedAsks.get(itemId) ?? "";
}

export function setPersonalTodoTypedAsk(itemId: string, text: string): void {
  if ((typedAsks.get(itemId) ?? "") === text) return;
  if (text) typedAsks.set(itemId, text);
  else typedAsks.delete(itemId);
  typedAskListeners.forEach((l) => l());
}

const subscribeTypedAsks = (l: () => void) => {
  typedAskListeners.add(l);
  return () => {
    typedAskListeners.delete(l);
  };
};

export function usePersonalTodoTypedAsk(itemId: string): string {
  return useSyncExternalStore(
    subscribeTypedAsks,
    () => personalTodoTypedAsk(itemId),
    () => personalTodoTypedAsk(itemId),
  );
}

/** Fallback presets shown before GET .../handoff settles or when an older manager omits presets. */
export function personalTodoPresets(offers?: Pick<PersonalTodoHandoffOffers, "presets"> | null): HandOffPreset[] {
  const fromHub = Array.isArray(offers?.presets)
    ? offers.presets.filter((p) => p && typeof p.title === "string" && typeof p.ask === "string" && p.ask.trim())
    : [];
  if (fromHub.length > 0) {
    return fromHub.map((p) => ({
      id: String(p.id),
      title: p.title.trim() || p.ask,
      ask: p.ask,
    }));
  }
  return [
    {
      id: "handle",
      title: t("personal-todos.handoff_preset_plan_title"),
      ask: t("personal-todos.handoff_preset_plan_ask"),
    },
    {
      id: "background",
      title: t("personal-todos.handoff_preset_research_title"),
      ask: t("personal-todos.handoff_preset_research_ask"),
    },
  ];
}

/** Friendly display name of a hand-off target in the picker and toasts. */
export function personalTodoTargetName(target: HandOffTarget): string {
  if (target.kind === "main") return t("personal-todos.handoff_target_main");
  if (target.kind === "new") return t("personal-todos.handoff_target_new");
  return (
    target.title ||
    t(
      target.kind === "conversation"
        ? "personal-todos.handoff_target_untitled_conversation"
        : "personal-todos.handoff_target_agent",
    )
  );
}

/** Friendly display name of a recorded hand-off history item. */
export function handoffRecordLabel(entry: PersonalTodoHandoff): string {
  if (entry.kind === "main") return t("personal-todos.handoff_target_main");
  if (entry.title?.trim()) return entry.title.trim();
  return t(
    entry.kind === "conversation"
      ? "personal-todos.handoff_target_untitled_conversation"
      : "personal-todos.handoff_target_agent",
  );
}

/** Route for opening a recorded hand-off conversation or Agent session. */
export function handoffRecordRoute(entry: PersonalTodoHandoff, manager?: string): Route {
  if (entry.kind === "agent") {
    return { name: "session", mid: entry.machine_id, sid: entry.session_id };
  }
  return conversationPage(entry.session_id, entry.machine_id, manager, undefined, entry.kind === "conversation");
}

/** Running non-assistant Agents on online computers, newest first (same filter as Inbox). */
export function ownPersonalTodoAgents(): AgentChoice[] {
  const { sessions, machines } = getState();
  const online = new Set(machines.filter((m) => m.online).map((m) => m.id));
  return Object.values(sessions)
    .flat()
    .filter((s) => !s.assistant && online.has(s.machine_id) && activityOf(s) !== "offline")
    .sort((a, b) => byTime(b.updated_at, a.updated_at))
    .map((s) => ({
      machine_id: s.machine_id,
      session_id: s.session_id,
      title: sessionTitle(s),
      machine: machineWithHub(s.machine_id, machines),
    }));
}

async function deliver(job: HandOffJob<PersonalTodoHandOffPayload>): Promise<void> {
  const { item, manager, onItemUpdated } = job.item;
  const { target } = job;
  const askText = job.ask.trim() || personalTodoPresets()[0]!.ask;

  if (target.kind === "main") {
    const kept = attempts.get(job.id);
    const text = kept?.text ?? askText;
    const id = kept?.id ?? uuid();
    attempts.set(job.id, { text, id });
    try {
      const res = await handoffPersonalTodoToMain(item.id, text, id, manager);
      attempts.delete(job.id);
      adoptConversation(manager, res.session.session_id, res.session.machine_id);
      noteSent(res.session.machine_id, res.session.session_id, { text });
      void refreshAssistant().catch(() => {});
      places.set(job.id, res.session);
      if (res.item) onItemUpdated?.(res.item);
      return;
    } catch (e) {
      if (!mayHaveGone(e)) attempts.delete(job.id);
      throw e;
    }
  }

  if (target.kind === "conversation" || target.kind === "agent") {
    const prior = outboxIds.get(job.id);
    const existing = prior ? outboxEntry(target.machine_id, target.session_id, prior) : undefined;
    if (existing?.state !== "sent") {
      let entry;
      if (prior && existing) {
        entry = retryOutboxEntry(target.machine_id, target.session_id, prior);
      } else {
        const text = personalTodoHandoffMessage(item, askText);
        if (target.kind === "conversation") {
          adoptConversation(manager, target.session_id, target.machine_id);
        }
        entry = queueToSession(target.machine_id, target.session_id, { text });
      }
      outboxIds.set(job.id, entry.id);
      if (!(await entry.sent)) {
        const failed = outboxEntry(target.machine_id, target.session_id, entry.id);
        throw new Error((failed && entryReason(failed)) || t("personal-todos.handoff_not_sent"));
      }
    }
    outboxIds.delete(job.id);
    places.set(job.id, { machine_id: target.machine_id, session_id: target.session_id });
    try {
      const recorded = await recordPersonalTodoHandoff(
        item.id,
        target,
        target.kind,
        target.title || (target.kind === "agent" ? item.title : ""),
        uuid(),
        manager,
      );
      if (recorded?.item) onItemUpdated?.(recorded.item);
    } catch {
      // Delivery already succeeded; recording is best-effort.
    }
    if (target.kind === "conversation") {
      void refreshAssistant().catch(() => {});
    }
    return;
  }

  // target.kind === "new": start a new Persona conversation with the todo context and record the hand-off.
  const kept = attempts.get(job.id);
  const text = kept?.text ?? personalTodoHandoffMessage(item, askText);
  const id = kept?.id ?? uuid();
  attempts.set(job.id, { text, id });
  let started;
  try {
    started = await startConversation({ prompt: text }, ownerHeaders(manager), id);
  } catch (e) {
    if (!mayHaveGone(e)) attempts.delete(job.id);
    throw e;
  }
  attempts.delete(job.id);
  adoptConversation(manager, started.session.session_id, started.session.machine_id);
  noteSent(started.session.machine_id, started.session.session_id, { text });
  places.set(job.id, { machine_id: started.session.machine_id, session_id: started.session.session_id });
  try {
    const recorded = await recordPersonalTodoHandoff(
      item.id,
      started.session,
      "conversation",
      started.session.title || "",
      uuid(),
      manager,
    );
    if (recorded?.item) onItemUpdated?.(recorded.item);
  } catch {
    // Conversation already started; recording is best-effort.
  }
  void refreshAssistant().catch(() => {});
}

function open(job: HandOffJob<PersonalTodoHandOffPayload>): void {
  const to = places.get(job.id);
  if (!to) return;
  places.delete(job.id);
  const { manager } = job.item;
  navigate(
    job.target.kind === "agent"
      ? { name: "session", mid: to.machine_id, sid: to.session_id }
      : conversationPage(to.session_id, to.machine_id, manager, undefined, job.target.kind === "conversation"),
  );
}

/** Queue of pending/sending/settled Personal To-do hand-offs with a 5-second Undo window. */
export const personalTodoHandOffs = new HandOffQueue<PersonalTodoHandOffPayload>({
  deliver,
  open,
  describe: errorText,
});

personalTodoHandOffs.subscribe(() => {
  const alive = new Set(personalTodoHandOffs.snapshot().map((job) => job.id));
  for (const entries of [attempts, outboxIds, places]) {
    for (const id of entries.keys()) {
      if (!alive.has(id)) entries.delete(id);
    }
  }
});

personalTodoHandOffs.restore = (key, text) => {
  if (!personalTodoTypedAsk(key).trim()) {
    setPersonalTodoTypedAsk(key, text);
  }
};

export function queuePersonalTodoHandOff(
  payload: PersonalTodoHandOffPayload,
  target: HandOffTarget,
  ask: { preset: HandOffPreset } | { text: string },
  sendNow = false,
): number {
  const pending = personalTodoHandOffs.pending(payload.item.id);
  if (pending?.phase === "sending") return pending.id;
  const typed = "text" in ask;
  return personalTodoHandOffs.queue(
    {
      key: payload.item.id,
      item: payload,
      target,
      label: typed ? ask.text : ask.preset.title,
      ask: typed ? ask.text : ask.preset.ask,
      preset: typed ? undefined : ask.preset.id,
      typed,
    },
    sendNow,
  );
}

/** Opens the New Agent sheet pre-loaded with this to-do's context and records the hand-off once started. */
export function handOffPersonalTodoToNewAgent(
  item: PersonalTodo,
  ask: string,
  onStarted?: (target: HandOffTarget) => void,
  onItemUpdated?: (item: PersonalTodo) => void,
  manager?: string,
): void {
  openNewAgent({
    forwards: [personalTodoHandoffContext(item)],
    prompt: ask,
    onStarted: (s) => {
      const title = s.title?.trim() || baseName(s.cwd);
      const target: HandOffTarget = {
        kind: "agent",
        machine_id: s.machine_id,
        session_id: s.session_id,
        title,
        machine: machineWithHub(s.machine_id, getState().machines),
      };
      void recordPersonalTodoHandoff(item.id, s, "agent", title, uuid(), manager)
        .then((res) => {
          if (res?.item) onItemUpdated?.(res.item);
        })
        .catch(() => {});
      onStarted?.(target);
    },
  });
}

/** Test helper: clears pending toasts, typed drafts, and retry caches. */
export function resetPersonalTodoHandoffsForTests(): void {
  personalTodoHandOffs.reset();
  attempts.clear();
  outboxIds.clear();
  places.clear();
  typedAsks.clear();
  typedAskListeners.forEach((l) => l());
}

/** Test helper: reports live per-job cache sizes for pruning assertions. */
export function personalTodoHandoffCacheSizesForTests(): { attempts: number; outboxIds: number; places: number } {
  return { attempts: attempts.size, outboxIds: outboxIds.size, places: places.size };
}
