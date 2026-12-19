// API client and pure helpers for the Personal To-dos module (/api/v1/modules/personal-todos/*).
// Kept inside src/modules/personal-todos so zero bytes load on the first screen when the module is off.
import { api, enc } from "../../lib/api";
import type { TodoBoardDue } from "../../lib/todo-board-wire";
import { contextBody } from "../../lib/context-body";
import { uuid } from "../../lib/format";
import type { InboxHandoffOffers } from "../../lib/inbox-offers-wire";
import type { ContextRef } from "../../lib/links";
import { currentHeaders, ownerHeaders, shownManager } from "../../lib/manager-choice";
import { parse, type Route } from "../../lib/router";
import { parseCoreTaskPhase } from "../../lib/task-core-wire";
import { addDays, dayKey, startOfDay, startOfWeek, weekStartDay } from "../../lib/todo-calendar";

const PREFIX = "/modules/personal-todos";

export type PersonalTodoPriority = "" | "high" | "low";

export interface PersonalTodoStep {
  id: string;
  title: string;
  done: boolean;
}

export type PersonalTodoHandoffKind = "main" | "conversation" | "agent";

export interface PersonalTodoSessionRef {
  machine_id: string;
  session_id: string;
}

export interface PersonalTodoHandoff extends PersonalTodoSessionRef {
  kind: PersonalTodoHandoffKind;
  title?: string;
  at: string;
}

export interface PersonalTodoLinkedTask {
  id: string;
  title: string;
  phase: string;
}

export interface PersonalTodo {
  id: string;
  title: string;
  notes?: string;
  created_at: string;
  updated_at: string;
  done_at?: string | null;
  due_at?: string | null;
  due_date?: string;
  remind_at?: string | null;
  reminded_at?: string | null;
  priority?: string;
  someday_until?: string | null;
  restored_at?: string | null;
  schedule_only?: boolean;
  section?: string;
  checklist?: PersonalTodoStep[];
  handoffs?: PersonalTodoHandoff[];
  linked_tasks?: PersonalTodoLinkedTask[];
}

export interface PersonalTodoPlanInput {
  due_at?: string | null;
  due_date?: string | null;
  remind_at?: string | null;
  priority?: string;
  section?: string;
  checklist?: PersonalTodoStep[];
}

export interface CreatePersonalTodoInput extends PersonalTodoPlanInput {
  title: string;
  notes?: string;
}

export interface EditPersonalTodoInput extends PersonalTodoPlanInput {
  title?: string;
  notes?: string;
  done?: boolean;
}

export interface PersonalTodoHandoffOffers extends InboxHandoffOffers {
  main: PersonalTodoSessionRef | null;
}

export interface PersonalTodoHandoffRequest {
  text?: string;
  client_id?: string;
  session?: PersonalTodoSessionRef;
  kind?: PersonalTodoHandoffKind;
  title?: string;
}

export interface PersonalTodoHandoffResult {
  item: PersonalTodo;
  session: PersonalTodoSessionRef;
  reused: boolean;
}

export interface PersonalCalendarEntry {
  id: string;
  title: string;
  day: string;
  due_at?: string | null;
  all_day: boolean;
  done: boolean;
  reminding: boolean;
  schedule_only?: boolean;
}

export interface PersonalCalendarResponse {
  time_zone: string;
  entries: PersonalCalendarEntry[];
}

export interface ImportedReminderInput {
  external_id: string;
  title: string;
  notes?: string;
  due_at?: string | null;
  due_date?: string | null;
}

export interface ReminderImportResult {
  created: number;
  updated: number;
  unchanged: number;
  skipped: number;
}

export const PERSONAL_TODO_CHECKLIST_MAX = 50;
export const PERSONAL_TODO_SECTION_MAX = 64;

const headersFor = (manager?: string) => manager ? ownerHeaders(manager) : currentHeaders();

export async function listPersonalTodos(signal?: AbortSignal, manager?: string): Promise<PersonalTodo[]> {
  return (await listPersonalTodosPage(signal, manager)).items;
}

/** The list and, from a module that sends it (#25804), its active items by when they are due: the To-dos board's due
 *  buckets in the same shape, worked out by the module in the owner's time zone. */
export async function listPersonalTodosPage(
  signal?: AbortSignal,
  manager?: string,
): Promise<{ items: PersonalTodo[]; due?: TodoBoardDue }> {
  const res = await api<{ items?: PersonalTodo[]; due?: TodoBoardDue }>(`${PREFIX}/items`, { headers: headersFor(manager), signal });
  return { items: Array.isArray(res.items) ? res.items : [], ...(res.due && Array.isArray(res.due.groups) ? { due: res.due } : {}) };
}

export async function getPersonalTodo(id: string, signal?: AbortSignal, manager?: string): Promise<PersonalTodo> {
  const res = await api<{ item: PersonalTodo }>(`${PREFIX}/items/${enc(id)}`, { headers: headersFor(manager), signal });
  return res.item;
}

export async function createPersonalTodo(input: CreatePersonalTodoInput, manager?: string): Promise<PersonalTodo> {
  const res = await api<{ item: PersonalTodo }>(`${PREFIX}/items`, {
    method: "POST",
    headers: headersFor(manager),
    json: input,
  });
  return res.item;
}

export async function editPersonalTodo(id: string, input: EditPersonalTodoInput, manager?: string): Promise<PersonalTodo> {
  const res = await api<{ item: PersonalTodo }>(`${PREFIX}/items/${enc(id)}`, {
    method: "PATCH",
    headers: headersFor(manager),
    json: input,
  });
  return res.item;
}

export async function deletePersonalTodo(id: string, manager?: string): Promise<void> {
  await api<void>(`${PREFIX}/items/${enc(id)}`, {
    method: "DELETE",
    headers: headersFor(manager),
  });
}

export async function markPersonalTodoSomeday(id: string, until?: string, manager?: string): Promise<PersonalTodo> {
  const res = await api<{ item: PersonalTodo }>(`${PREFIX}/items/${enc(id)}/someday`, {
    method: "PUT",
    headers: headersFor(manager),
    ...(until ? { json: { until } } : {}),
  });
  return res.item;
}

export async function clearPersonalTodoSomeday(id: string, manager?: string): Promise<PersonalTodo> {
  const res = await api<{ item: PersonalTodo }>(`${PREFIX}/items/${enc(id)}/someday`, {
    method: "DELETE",
    headers: headersFor(manager),
  });
  return res.item;
}

export async function restorePersonalTodo(id: string, manager?: string): Promise<PersonalTodo> {
  const res = await api<{ item: PersonalTodo }>(`${PREFIX}/items/${enc(id)}/restored`, {
    method: "PUT",
    headers: headersFor(manager),
  });
  return res.item;
}

export async function getPersonalTodoHandoffOffers(
  id: string,
  allConversations = false,
  signal?: AbortSignal,
  manager?: string,
): Promise<PersonalTodoHandoffOffers> {
  const query = allConversations ? "?handoff_conversations=all" : "";
  return api<PersonalTodoHandoffOffers>(`${PREFIX}/items/${enc(id)}/handoff${query}`, {
    headers: headersFor(manager),
    signal,
  });
}

export async function handoffPersonalTodoToMain(
  id: string,
  text: string,
  clientId: string,
  manager?: string,
): Promise<PersonalTodoHandoffResult> {
  const payload: PersonalTodoHandoffRequest = {
    text,
    client_id: clientId,
  };
  return api<PersonalTodoHandoffResult>(`${PREFIX}/items/${enc(id)}/handoff`, {
    method: "POST",
    headers: headersFor(manager),
    json: payload,
  });
}

export async function recordPersonalTodoHandoff(
  id: string,
  session: PersonalTodoSessionRef,
  kind: "conversation" | "agent",
  title: string,
  clientId: string,
  manager?: string,
): Promise<PersonalTodoHandoffResult> {
  const payload: PersonalTodoHandoffRequest = {
    session: { machine_id: session.machine_id, session_id: session.session_id },
    kind,
    title,
    client_id: clientId,
  };
  return api<PersonalTodoHandoffResult>(`${PREFIX}/items/${enc(id)}/handoff`, {
    method: "POST",
    headers: headersFor(manager),
    json: payload,
  });
}

export async function fetchPersonalCalendar(
  from: string,
  to: string,
  showDone: boolean,
  signal?: AbortSignal,
  manager?: string,
): Promise<PersonalCalendarResponse> {
  const q = new URLSearchParams({ from, to });
  if (showDone) q.set("show_done", "true");
  const res = await api<PersonalCalendarResponse>(`${PREFIX}/calendar?${q.toString()}`, {
    headers: headersFor(manager),
    signal,
  });
  return {
    time_zone: res.time_zone || "",
    entries: Array.isArray(res.entries) ? res.entries : [],
  };
}

export async function importAppleReminders(items: ImportedReminderInput[], manager?: string): Promise<ReminderImportResult> {
  return api<ReminderImportResult>(`${PREFIX}/import/reminders`, {
    method: "POST",
    headers: headersFor(manager),
    json: { items },
  });
}

// ---- pure item state helpers ----

export function isItemDone(item: Pick<PersonalTodo, "done_at">): boolean {
  return Boolean(item.done_at);
}

export function isItemSomeday(item: Pick<PersonalTodo, "someday_until" | "done_at">, now = Date.now()): boolean {
  if (item.done_at || !item.someday_until) return false;
  const ms = Date.parse(item.someday_until);
  return !Number.isNaN(ms) && ms > now;
}

export function isItemReminding(item: Pick<PersonalTodo, "done_at" | "remind_at" | "reminded_at">): boolean {
  return !item.done_at && Boolean(item.remind_at) && !item.reminded_at;
}

export function isItemOverdue(item: Pick<PersonalTodo, "done_at" | "due_at" | "due_date">, now = Date.now()): boolean {
  if (item.done_at) return false;
  if (item.due_at) {
    const ms = Date.parse(item.due_at);
    return !Number.isNaN(ms) && ms < now;
  }
  if (item.due_date) {
    const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(item.due_date);
    if (!m) return false;
    const endOfDay = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]), 23, 59, 59, 999).getTime();
    return endOfDay < now;
  }
  return false;
}

export type QuickDuePreset = "today" | "tomorrow" | "next_week";

/** Civil-date choices for the quick date capsules: today, tomorrow, and the first day of next week. */
export function quickDueChoices(now = Date.now(), first = weekStartDay()): Record<QuickDuePreset, string> {
  const today = startOfDay(now);
  return {
    today: dayKey(today),
    tomorrow: dayKey(addDays(today, 1)),
    next_week: dayKey(addDays(startOfWeek(now, first), 7)),
  };
}

/** Which quick-due capsule an item currently matches, "other" for any custom/timed schedule, or null if undated. */
export function matchQuickDuePreset(
  item: Pick<PersonalTodo, "due_at" | "due_date">,
  now = Date.now(),
  first = weekStartDay(),
): QuickDuePreset | "other" | null {
  if (item.due_at) return "other";
  if (!item.due_date) return null;
  const choices = quickDueChoices(now, first);
  if (item.due_date === choices.today) return "today";
  if (item.due_date === choices.tomorrow) return "tomorrow";
  if (item.due_date === choices.next_week) return "next_week";
  return "other";
}

export function checklistProgress(checklist?: PersonalTodoStep[] | null): { done: number; total: number } | null {
  if (!Array.isArray(checklist) || checklist.length === 0) return null;
  let done = 0;
  for (const step of checklist) {
    if (step.done) done++;
  }
  return { done, total: checklist.length };
}

export function createChecklistStepId(): string {
  return `step_${uuid().replace(/-/g, "").slice(0, 12)}`;
}

/** Deduplicated sorted section names across the user's personal to-dos, for quick reuse in the drawer. */
export function collectSections(items: readonly Pick<PersonalTodo, "section">[]): string[] {
  const set = new Set<string>();
  for (const item of items) {
    const s = item.section?.trim();
    if (s) set.add(s);
  }
  return [...set].sort((a, b) => a.localeCompare(b));
}

export type LinkedTaskTone = "attention" | "orange" | "green" | "ai" | "muted";

export function linkedTaskPhaseTone(phase: string): LinkedTaskTone {
  const parsed = parseCoreTaskPhase(phase);
  switch (parsed) {
    case "needs_you":
      return "attention";
    case "working":
    case "waiting":
      return "orange";
    case "pending_review":
      return "ai";
    case "done":
      return "green";
    default:
      return "muted";
  }
}

export function linkedTaskPhaseKey(phase: string): string {
  const parsed = parseCoreTaskPhase(phase);
  if (typeof parsed === "string") return `personal-todos.task_phase_${parsed}`;
  return "personal-todos.task_phase_unknown";
}

function escAttr(s: string): string {
  return s.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

/** Builds a structured `<persona-context>` reference for handing a personal to-do to a conversation or Agent. */
export function personalTodoHandoffContext(item: PersonalTodo): ContextRef {
  const open = (item.checklist ?? []).filter((s) => !s.done);
  const completed = (item.checklist ?? []).filter((s) => s.done);
  const details = JSON.stringify(
    {
      personal_todo_id: item.id,
      title: item.title,
      section: item.section ?? "",
      due_at: item.due_at ?? "",
      due_date: item.due_date ?? "",
      notes: item.notes ?? "",
      open_checklist: open,
      completed_checklist: completed,
    },
    null,
    2,
  );
  return {
    id: `personal-todo:${item.id}`,
    kind: "context",
    title: item.title.replace(/\s+/g, " ").trim().slice(0, 80),
    url: "",
    text: details,
  };
}

/** Formats a personal to-do and ask into a user message carrying `<persona-context>` for non-Main destinations. */
export function personalTodoHandoffMessage(item: PersonalTodo, ask: string): string {
  const ref = personalTodoHandoffContext(item);
  const block = `<persona-context kind="${ref.kind}" title="${escAttr(ref.title)}" url="${escAttr(ref.url)}">\n${contextBody(ref.text)}\n</persona-context>`;
  const trimmed = ask.trim();
  return trimmed ? `${block}\n\n${trimmed}` : block;
}

/** Resolve the route to a linked Core Task: prefers /tasks/:id once the router supports it, otherwise falls back cleanly to /todos/:id. */
export function delegatedTaskRoute(taskId: string, manager?: string): Route {
  const m = manager || shownManager() || undefined;
  const query = m ? `?manager=${encodeURIComponent(m)}` : "";
  const coreRoute = parse(`/tasks/${encodeURIComponent(taskId)}`, query);
  if (coreRoute.name !== "not-found") return coreRoute;
  return { name: "todos", id: taskId, ...(m ? { manager: m } : {}) };
}

/** Parse either Apple Reminders JSON (`{ items: [...] }` or `[...]`) or newline-separated quick titles into valid batch items. */
export function parseRemindersImportInput(raw: string): { items: ImportedReminderInput[]; error?: "empty" | "invalid" } {
  const text = raw.trim();
  if (!text) return { items: [], error: "empty" };
  if (text.startsWith("{") || text.startsWith("[")) {
    try {
      const parsed = JSON.parse(text) as unknown;
      const list = Array.isArray(parsed)
        ? parsed
        : parsed && typeof parsed === "object" && Array.isArray((parsed as { items?: unknown }).items)
          ? (parsed as { items: unknown[] }).items
          : null;
      if (!list) return { items: [], error: "invalid" };
      const items: ImportedReminderInput[] = [];
      for (let i = 0; i < list.length; i++) {
        const row = list[i];
        if (!row || typeof row !== "object") return { items: [], error: "invalid" };
        const rec = row as Record<string, unknown>;
        const title = typeof rec.title === "string" ? rec.title.trim() : "";
        if (!title) return { items: [], error: "invalid" };
        const ext = typeof rec.external_id === "string" && rec.external_id.trim()
          ? rec.external_id.trim()
          : `reminder-${i + 1}-${title.slice(0, 32)}`;
        const item: ImportedReminderInput = { external_id: ext, title };
        if (typeof rec.notes === "string" && rec.notes) item.notes = rec.notes;
        if (typeof rec.due_at === "string" && rec.due_at) item.due_at = rec.due_at;
        else if (typeof rec.due_date === "string" && rec.due_date) item.due_date = rec.due_date;
        items.push(item);
      }
      return items.length ? { items } : { items: [], error: "empty" };
    } catch {
      return { items: [], error: "invalid" };
    }
  }
  const lines = text.split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
  if (!lines.length) return { items: [], error: "empty" };
  return {
    items: lines.map((line, i) => ({
      external_id: `web-import-${i + 1}-${line.slice(0, 40)}`,
      title: line,
    })),
  };
}

/** Convert a local date ("YYYY-MM-DD") and optional local time ("HH:MM") into the wire due_date or due_at field. */
export function buildDueFields(dateStr: string, timeStr: string): { due_date?: string | null; due_at?: string | null } {
  const d = dateStr.trim();
  const tm = timeStr.trim();
  if (!d) return {};
  if (!tm) return { due_date: d };
  const local = new Date(`${d}T${tm}:00`);
  if (Number.isNaN(local.getTime())) return { due_date: d };
  return { due_at: local.toISOString() };
}

/** Convert an ISO timestamp to a local `datetime-local` input value ("YYYY-MM-DDTHH:MM"). */
export function toDateTimeLocalValue(iso: string | null | undefined): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** Extract local "YYYY-MM-DD" and "HH:MM" from an item's due_at or due_date for form editing. */
export function splitDueFields(item: Pick<PersonalTodo, "due_at" | "due_date">): { date: string; time: string } {
  if (item.due_at) {
    const d = new Date(item.due_at);
    if (!Number.isNaN(d.getTime())) {
      const pad = (n: number) => String(n).padStart(2, "0");
      return {
        date: `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`,
        time: `${pad(d.getHours())}:${pad(d.getMinutes())}`,
      };
    }
  }
  return { date: item.due_date ?? "", time: "" };
}
