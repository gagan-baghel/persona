// Right-hand slide-out detail drawer for Personal To-dos (#19908):
// replaces the centered EditPersonalTodoDialog with low-friction in-place editing, auto-save on blur/click,
// quick due-date capsules, inline Enter-to-add checklist, recorded hand-off history, linked Core Task cards,
// and an Inbox-style Hand-off bar anchored at the bottom.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { formatDate, t } from "../../i18n";
import { errorText } from "../../lib/api";
import { href, onLinkClick } from "../../lib/router";
import { Button, IconButton, Pill, Spinner, cx, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { useEscapeClose } from "../../ui/overlay";
import { inputClass } from "../../views/assistant/parts";
import {
  PERSONAL_TODO_CHECKLIST_MAX,
  PERSONAL_TODO_SECTION_MAX,
  buildDueFields,
  checklistProgress,
  clearPersonalTodoSomeday,
  createChecklistStepId,
  delegatedTaskRoute,
  editPersonalTodo,
  isItemDone,
  isItemOverdue,
  isItemReminding,
  isItemSomeday,
  linkedTaskPhaseKey,
  linkedTaskPhaseTone,
  markPersonalTodoSomeday,
  matchQuickDuePreset,
  quickDueChoices,
  splitDueFields,
  toDateTimeLocalValue,
  type EditPersonalTodoInput,
  type PersonalTodo,
  type PersonalTodoPriority,
  type PersonalTodoStep,
  type QuickDuePreset,
} from "./api";
import { handoffRecordLabel, handoffRecordRoute } from "./handoff";
import { PersonalTodoHandOffBar } from "./PersonalTodoHandOff";

type SaveState = "idle" | "saving" | "saved" | "error";

const DATE_INPUT_RE = /^\d{4}-\d{2}-\d{2}$/;
const TIME_INPUT_RE = /^(\d{2}:\d{2})(?::\d{2})?$/;
const DATETIME_LOCAL_RE = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(?::\d{2})?$/;

function formatDueSummary(item: PersonalTodo): string | null {
  if (item.due_at) {
    const ms = Date.parse(item.due_at);
    if (!Number.isNaN(ms)) {
      return formatDate(ms, { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });
    }
  }
  if (item.due_date) {
    const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(item.due_date);
    if (m) {
      const ms = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3])).getTime();
      return `${formatDate(ms, { month: "short", day: "numeric" })} · ${t("personal-todos.badge_all_day")}`;
    }
    return item.due_date;
  }
  return null;
}

function formatShortDateTime(iso: string | null | undefined): string {
  if (!iso) return "";
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return "";
  return formatDate(ms, { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });
}

export function PersonalTodoDrawer({
  item,
  now,
  manager,
  existingSections,
  focusHandoffSeq,
  onClose,
  onItemChange,
  onToggleDone,
  onDelete,
  deleting,
}: {
  item: PersonalTodo;
  now: number;
  manager: string;
  existingSections: string[];
  focusHandoffSeq: number;
  onClose: () => void;
  onItemChange: (item: PersonalTodo, opts?: { refreshCalendar?: boolean }) => void;
  onToggleDone: (item: PersonalTodo) => void;
  onDelete: (item: PersonalTodo) => void;
  deleting: boolean;
}) {
  const flushRef = useRef<() => void>(() => {});
  const handleClose = useCallback(() => {
    flushRef.current();
    onClose();
  }, [onClose]);

  useEscapeClose(true, handleClose);

  return (
    <>
      <div
        data-testid="personal-todo-drawer-backdrop"
        aria-hidden
        onMouseDown={() => {
          handleClose();
        }}
        className="personal-todo-backdrop"
      />
      <aside
        role="complementary"
        aria-label={t("personal-todos.drawer_title")}
        data-testid="personal-todo-drawer"
        data-item-id={item.id}
        className="personal-todo-drawer"
      >
        <PersonalTodoDrawerContent
          key={item.id}
          item={item}
          now={now}
          manager={manager}
          existingSections={existingSections}
          focusHandoffSeq={focusHandoffSeq}
          flushRef={flushRef}
          onClose={handleClose}
          onItemChange={onItemChange}
          onToggleDone={onToggleDone}
          onDelete={onDelete}
          deleting={deleting}
        />
      </aside>
    </>
  );
}

function PersonalTodoDrawerContent({
  item,
  now,
  manager,
  existingSections,
  focusHandoffSeq,
  flushRef,
  onClose,
  onItemChange,
  onToggleDone,
  onDelete,
  deleting,
}: {
  item: PersonalTodo;
  now: number;
  manager: string;
  existingSections: string[];
  focusHandoffSeq: number;
  flushRef: { current: () => void };
  onClose: () => void;
  onItemChange: (item: PersonalTodo, opts?: { refreshCalendar?: boolean }) => void;
  onToggleDone: (item: PersonalTodo) => void;
  onDelete: (item: PersonalTodo) => void;
  deleting: boolean;
}) {
  const done = isItemDone(item);
  const someday = isItemSomeday(item, now);
  const overdue = isItemOverdue(item, now);
  const reminding = isItemReminding(item);
  const dueSummary = formatDueSummary(item);
  const scheduleOnlyTaskRoute = item.schedule_only ? delegatedTaskRoute(item.id, manager) : null;

  // Draft state for in-place editable fields (reset cleanly via key={item.id}).
  const [titleDraft, setTitleDraft] = useState(item.title);
  const [notesDraft, setNotesDraft] = useState(item.notes ?? "");
  const [notesEditing, setNotesEditing] = useState(false);
  const [sectionEditing, setSectionEditing] = useState(false);
  const [sectionDraft, setSectionDraft] = useState(item.section ?? "");
  const [customDueOpen, setCustomDueOpen] = useState(false);
  const initialDue = splitDueFields(item);
  const [dueDateDraft, setDueDateDraft] = useState(initialDue.date);
  const [dueTimeDraft, setDueTimeDraft] = useState(initialDue.time);
  const [remindAtDraft, setRemindAtDraft] = useState(() => toDateTimeLocalValue(item.remind_at));
  const [newStepTitle, setNewStepTitle] = useState("");
  const [editingStepId, setEditingStepId] = useState<string | null>(null);
  const [editingStepDraft, setEditingStepDraft] = useState("");
  const [confirmDelete, setConfirmDelete] = useState(false);

  // Auto-save feedback state.
  const [saveState, setSaveState] = useState<SaveState>("idle");
  const [saveError, setSaveError] = useState("");
  const inFlightRef = useRef(0);
  const writeQueueRef = useRef<Promise<void>>(Promise.resolve());
  const savedTimerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const mountedRef = useRef(true);
  const latestItemRef = useRef(item);
  latestItemRef.current = item;

  const notesInputRef = useRef<HTMLTextAreaElement>(null);
  const sectionInputRef = useRef<HTMLInputElement>(null);
  const addStepInputRef = useRef<HTMLInputElement>(null);
  const handoffFieldRef = useRef<HTMLTextAreaElement>(null);
  const dueDateInputRef = useRef<HTMLInputElement>(null);
  const dueTimeInputRef = useRef<HTMLInputElement>(null);
  const remindAtInputRef = useRef<HTMLInputElement>(null);
  const dueDateTypedRef = useRef(false);
  const dueTimeTypedRef = useRef(false);
  const remindAtTypedRef = useRef(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      clearTimeout(savedTimerRef.current);
    };
  }, []);

  // Keep local field drafts aligned when external updates (e.g., server responses or undo) arrive while idle.
  useEffect(() => {
    setTitleDraft(item.title);
  }, [item.title]);

  useEffect(() => {
    if (!notesEditing) setNotesDraft(item.notes ?? "");
  }, [item.notes, notesEditing]);

  useEffect(() => {
    if (!sectionEditing) setSectionDraft(item.section ?? "");
  }, [item.section, sectionEditing]);

  useEffect(() => {
    const split = splitDueFields(item);
    setDueDateDraft(split.date);
    setDueTimeDraft(split.time);
    setRemindAtDraft(toDateTimeLocalValue(item.remind_at));
  }, [item.due_at, item.due_date, item.remind_at]);

  // Focus hand-off composer when opened via a row's quick "Hand to AI" trigger.
  useEffect(() => {
    if (focusHandoffSeq > 0 && !item.schedule_only) {
      requestAnimationFrame(() => handoffFieldRef.current?.focus());
    }
  }, [focusHandoffSeq, item.schedule_only]);

  useEffect(() => {
    if (notesEditing) {
      requestAnimationFrame(() => {
        const el = notesInputRef.current;
        if (!el) return;
        el.focus();
        el.setSelectionRange(el.value.length, el.value.length);
      });
    }
  }, [notesEditing]);

  useEffect(() => {
    if (sectionEditing) {
      requestAnimationFrame(() => sectionInputRef.current?.focus());
    }
  }, [sectionEditing]);

  const markSaving = useCallback(() => {
    clearTimeout(savedTimerRef.current);
    inFlightRef.current += 1;
    setSaveState("saving");
    setSaveError("");
  }, []);

  const markSaved = useCallback(() => {
    inFlightRef.current = Math.max(0, inFlightRef.current - 1);
    if (!mountedRef.current) return;
    if (inFlightRef.current === 0) {
      setSaveState("saved");
      clearTimeout(savedTimerRef.current);
      savedTimerRef.current = setTimeout(() => {
        if (mountedRef.current && inFlightRef.current === 0) {
          setSaveState("idle");
        }
      }, 1800);
    }
  }, []);

  const markError = useCallback((err: unknown) => {
    inFlightRef.current = Math.max(0, inFlightRef.current - 1);
    const msg = errorText(err);
    if (mountedRef.current) {
      setSaveState("error");
      setSaveError(msg);
    }
    toast(t("personal-todos.save_failed", { error: msg }), "error");
  }, []);

  const commitPatch = useCallback(
    (
      patch: EditPersonalTodoInput,
      optimistic?: (cur: PersonalTodo) => PersonalTodo,
      opts?: { refreshCalendar?: boolean },
    ) => {
      const targetId = latestItemRef.current.id;
      const before = latestItemRef.current;
      if (optimistic) {
        const next = optimistic(before);
        latestItemRef.current = next;
        onItemChange(next, { refreshCalendar: false });
      }
      if (mountedRef.current) markSaving();
      writeQueueRef.current = writeQueueRef.current.then(async () => {
        try {
          const saved = await editPersonalTodo(targetId, patch, manager);
          latestItemRef.current = saved;
          onItemChange(saved, opts);
          if (mountedRef.current) markSaved();
        } catch (err) {
          latestItemRef.current = before;
          onItemChange(before, { refreshCalendar: false });
          markError(err);
        }
      });
    },
    [manager, markError, markSaved, markSaving, onItemChange],
  );

  // ---- Field commit handlers ----

  const commitTitle = () => {
    const cur = latestItemRef.current;
    if (cur.schedule_only) return;
    const trimmed = titleDraft.trim();
    if (!trimmed) {
      setTitleDraft(cur.title);
      return;
    }
    if (trimmed === cur.title) {
      setTitleDraft(trimmed);
      return;
    }
    commitPatch({ title: trimmed }, (prev) => ({ ...prev, title: trimmed }));
  };

  const commitNotes = () => {
    setNotesEditing(false);
    const cur = latestItemRef.current;
    if (cur.schedule_only) return;
    const prev = cur.notes ?? "";
    if (notesDraft === prev) return;
    commitPatch({ notes: notesDraft }, (existing) => ({ ...existing, notes: notesDraft }));
  };

  const commitSection = (rawValue: string) => {
    setSectionEditing(false);
    const cur = latestItemRef.current;
    if (cur.schedule_only) return;
    const trimmed = rawValue.trim().slice(0, PERSONAL_TODO_SECTION_MAX);
    const prev = cur.section ?? "";
    setSectionDraft(trimmed);
    if (trimmed === prev) return;
    commitPatch({ section: trimmed }, (existing) => ({ ...existing, section: trimmed || undefined }));
  };

  const commitPriority = (next: PersonalTodoPriority) => {
    const curPriority = (item.priority as PersonalTodoPriority) || "";
    if (next === curPriority) return;
    commitPatch({ priority: next }, (cur) => ({ ...cur, priority: next || undefined }));
  };

  const handleToggleSomeday = () => {
    const targetId = latestItemRef.current.id;
    const currentlySomeday = isItemSomeday(latestItemRef.current, now);
    markSaving();
    writeQueueRef.current = writeQueueRef.current.then(async () => {
      try {
        const saved = currentlySomeday
          ? await clearPersonalTodoSomeday(targetId, manager)
          : await markPersonalTodoSomeday(targetId, undefined, manager);
        if (!mountedRef.current) return;
        latestItemRef.current = saved;
        onItemChange(saved, { refreshCalendar: true });
        markSaved();
        toast(currentlySomeday ? t("personal-todos.someday_cleared_toast") : t("personal-todos.someday_toast"));
      } catch (err) {
        markError(err);
      }
    });
  };

  // ---- Quick date capsules & custom schedule ----

  const dueChoices = useMemo(() => quickDueChoices(now), [now]);
  const activeDuePreset = useMemo(() => matchQuickDuePreset(item, now), [item, now]);

  const handleQuickDue = (preset: QuickDuePreset) => {
    if (activeDuePreset === preset) {
      setCustomDueOpen(false);
      setDueDateDraft("");
      setDueTimeDraft("");
      commitPatch({ due_date: null }, (cur) => ({ ...cur, due_date: undefined, due_at: null }), {
        refreshCalendar: true,
      });
      return;
    }
    const nextDate = dueChoices[preset];
    setCustomDueOpen(false);
    setDueDateDraft(nextDate);
    setDueTimeDraft("");
    commitPatch({ due_date: nextDate }, (cur) => ({ ...cur, due_date: nextDate, due_at: null }), {
      refreshCalendar: true,
    });
  };

  const handleClearDue = () => {
    dueDateTypedRef.current = false;
    dueTimeTypedRef.current = false;
    setDueDateDraft("");
    setDueTimeDraft("");
    commitPatch({ due_date: null }, (cur) => ({ ...cur, due_date: undefined, due_at: null }), {
      refreshCalendar: true,
    });
  };

  const handleClearRemind = () => {
    remindAtTypedRef.current = false;
    setRemindAtDraft("");
    if (!latestItemRef.current.remind_at) return;
    commitPatch({ remind_at: null }, (cur) => ({ ...cur, remind_at: null }), { refreshCalendar: true });
  };

  const commitCustomDue = (nextDate: string, nextTime: string) => {
    const trimmedDate = nextDate.trim();
    if (!DATE_INPUT_RE.test(trimmedDate)) return;
    const trimmedTime = nextTime.trim();
    const timeMatch = TIME_INPUT_RE.exec(trimmedTime);
    const normalizedTime = timeMatch ? timeMatch[1]! : "";
    const curSplit = splitDueFields(latestItemRef.current);
    if (curSplit.date === trimmedDate && curSplit.time === normalizedTime) return;
    const patch = buildDueFields(trimmedDate, normalizedTime);
    commitPatch(
      patch,
      (cur) => ({
        ...cur,
        due_date: patch.due_date ?? undefined,
        due_at: patch.due_at ?? null,
      }),
      { refreshCalendar: true },
    );
  };

  const commitDueDateInput = (el: HTMLInputElement, valueOverride?: string) => {
    dueDateTypedRef.current = false;
    const trimmed = (valueOverride ?? el.value).trim();
    const saved = splitDueFields(latestItemRef.current);
    // Half-typed or empty date inputs restore the saved schedule instead of clearing it.
    if (el.validity.badInput || !trimmed || !DATE_INPUT_RE.test(trimmed)) {
      setDueDateDraft(saved.date);
      setDueTimeDraft(saved.time);
      return;
    }
    const timeCandidate = dueTimeDraft.trim();
    const timeValid = TIME_INPUT_RE.test(timeCandidate) && !dueTimeInputRef.current?.validity.badInput;
    const resolvedTime = timeValid ? timeCandidate.slice(0, 5) : saved.time;
    commitCustomDue(trimmed, resolvedTime);
  };

  const commitDueTimeInput = (el: HTMLInputElement, valueOverride?: string) => {
    dueTimeTypedRef.current = false;
    const trimmed = (valueOverride ?? el.value).trim();
    const saved = splitDueFields(latestItemRef.current);
    // Half-typed or empty time inputs restore the saved time instead of clearing the schedule.
    if (el.validity.badInput || !trimmed || !TIME_INPUT_RE.test(trimmed)) {
      setDueTimeDraft(saved.time);
      return;
    }
    const dateCandidate = dueDateDraft.trim();
    const dateValid = DATE_INPUT_RE.test(dateCandidate) && !dueDateInputRef.current?.validity.badInput;
    const resolvedDate = dateValid ? dateCandidate : saved.date;
    if (!resolvedDate) {
      setDueTimeDraft(saved.time);
      return;
    }
    commitCustomDue(resolvedDate, trimmed.slice(0, 5));
  };

  const commitRemindAtValue = (rawVal: string) => {
    const trimmed = rawVal.trim();
    if (!DATETIME_LOCAL_RE.test(trimmed)) return;
    const currentLocal = toDateTimeLocalValue(latestItemRef.current.remind_at);
    if (trimmed === currentLocal) return;
    const parsed = new Date(trimmed);
    if (Number.isNaN(parsed.getTime())) return;
    const iso = parsed.toISOString();
    commitPatch({ remind_at: iso }, (cur) => ({ ...cur, remind_at: iso, reminded_at: null }), {
      refreshCalendar: true,
    });
  };

  const commitRemindAtInput = (el: HTMLInputElement, valueOverride?: string) => {
    remindAtTypedRef.current = false;
    const trimmed = (valueOverride ?? el.value).trim();
    const saved = toDateTimeLocalValue(latestItemRef.current.remind_at);
    // Half-typed or empty datetime-local inputs restore the saved reminder; explicit clear uses the button.
    if (el.validity.badInput || !trimmed || !DATETIME_LOCAL_RE.test(trimmed) || Number.isNaN(new Date(trimmed).getTime())) {
      setRemindAtDraft(saved);
      return;
    }
    commitRemindAtValue(trimmed);
  };

  // ---- Inline checklist ----

  const steps = item.checklist ?? [];
  const progress = checklistProgress(steps);

  const commitChecklist = (nextSteps: PersonalTodoStep[]) => {
    if (item.schedule_only) return;
    commitPatch({ checklist: nextSteps }, (cur) => ({ ...cur, checklist: nextSteps }));
  };

  const handleAddStep = () => {
    if (item.schedule_only) return;
    const trimmed = newStepTitle.trim();
    if (!trimmed || steps.length >= PERSONAL_TODO_CHECKLIST_MAX) return;
    const nextSteps: PersonalTodoStep[] = [
      ...steps,
      { id: createChecklistStepId(), title: trimmed, done: false },
    ];
    setNewStepTitle("");
    commitChecklist(nextSteps);
    requestAnimationFrame(() => addStepInputRef.current?.focus());
  };

  const handleToggleStep = (stepId: string) => {
    if (item.schedule_only) return;
    const nextSteps = steps.map((s) => (s.id === stepId ? { ...s, done: !s.done } : s));
    commitChecklist(nextSteps);
  };

  const handleDeleteStep = (stepId: string) => {
    if (item.schedule_only) return;
    const nextSteps = steps.filter((s) => s.id !== stepId);
    if (editingStepId === stepId) setEditingStepId(null);
    commitChecklist(nextSteps);
  };

  const commitStepRename = (stepId: string) => {
    setEditingStepId(null);
    const cur = latestItemRef.current;
    if (cur.schedule_only) return;
    const curSteps = cur.checklist ?? [];
    const trimmed = editingStepDraft.trim();
    const existing = curSteps.find((s) => s.id === stepId);
    if (!existing || !trimmed || trimmed === existing.title) return;
    const nextSteps = curSteps.map((s) => (s.id === stepId ? { ...s, title: trimmed } : s));
    commitChecklist(nextSteps);
  };

  // Flush any uncommitted in-place edits before closing via backdrop, Escape, or the close button.
  flushRef.current = () => {
    commitTitle();
    if (notesEditing) commitNotes();
    if (sectionEditing) commitSection(sectionDraft);
    if (editingStepId) commitStepRename(editingStepId);
    if (customDueOpen) {
      const saved = splitDueFields(latestItemRef.current);
      const trimmedDate = dueDateDraft.trim();
      const dateValid = DATE_INPUT_RE.test(trimmedDate) && !dueDateInputRef.current?.validity.badInput;
      const trimmedTime = dueTimeDraft.trim();
      const timeValid = TIME_INPUT_RE.test(trimmedTime) && !dueTimeInputRef.current?.validity.badInput;
      if (dateValid) {
        commitCustomDue(trimmedDate, timeValid ? trimmedTime.slice(0, 5) : saved.time);
      } else if (timeValid && saved.date) {
        commitCustomDue(saved.date, trimmedTime.slice(0, 5));
      }
      const trimmedRemind = remindAtDraft.trim();
      if (
        trimmedRemind &&
        DATETIME_LOCAL_RE.test(trimmedRemind) &&
        !remindAtInputRef.current?.validity.badInput
      ) {
        commitRemindAtValue(trimmedRemind);
      }
    }
  };

  const filteredSections = useMemo(() => {
    const q = sectionDraft.trim().toLowerCase();
    return existingSections.filter((s) => !q || s.toLowerCase().includes(q));
  }, [existingSections, sectionDraft]);

  const linkedTasks = item.linked_tasks ?? [];
  const handoffs = item.handoffs ?? [];
  // Hub stores handoffs oldest-first; show newest at the top in the drawer.
  const recentHandoffs = useMemo(() => [...handoffs].reverse(), [handoffs]);

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {/* Drawer Header: completion checkbox, subtle save status, someday, delete, close */}
      <div className="personal-todo-drawer-header">
        <div className="flex min-w-0 items-center gap-2.5">
          <button
            type="button"
            role="checkbox"
            aria-checked={done}
            aria-label={
              done
                ? t("personal-todos.reopen_label", { title: item.title })
                : t("personal-todos.complete_label", { title: item.title })
            }
            disabled={item.schedule_only}
            data-testid="drawer-todo-checkbox"
            onClick={() => onToggleDone(item)}
            className={cx(
              "touch-hit flex size-5 shrink-0 items-center justify-center rounded-full border-[1.5px] transition-colors disabled:opacity-40",
              done
                ? "border-ink-3 bg-ink-3 text-surface"
                : overdue
                  ? "border-red hover:bg-hover"
                  : "border-line-strong hover:border-accent-ink",
            )}
          >
            {done && <Icon name="check" size={11} stroke={3} />}
          </button>

          <div
            data-testid="drawer-save-status"
            aria-live="polite"
            className="flex min-w-0 items-center gap-1.5 text-submeta"
          >
            {saveState === "saving" && (
              <>
                <Spinner size={11} />
                <span className="text-ink-3">{t("personal-todos.saving")}</span>
              </>
            )}
            {saveState === "saved" && (
              <>
                <Icon name="check" size={12} stroke={2.5} className="shrink-0 text-green" />
                <span className="text-green">{t("personal-todos.saved")}</span>
              </>
            )}
            {saveState === "error" && (
              <span className="truncate text-red" title={saveError}>
                {t("personal-todos.save_failed", { error: saveError })}
              </span>
            )}
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-1">
          {!done && (
            <button
              type="button"
              data-testid="drawer-someday-toggle"
              aria-pressed={someday}
              onClick={handleToggleSomeday}
              className={cx(
                "inline-flex h-7 items-center gap-1 rounded-control px-2 text-label font-medium whitespace-nowrap transition-colors",
                someday
                  ? "bg-accent-tint text-accent-ink"
                  : "text-ink-2 hover:bg-hover hover:text-ink",
              )}
            >
              <Icon name="clock" size={13} />
              <span>{someday ? t("personal-todos.move_to_active") : t("personal-todos.someday")}</span>
            </button>
          )}
          {!item.schedule_only && (
            <IconButton
              icon="trash"
              label={t("personal-todos.delete")}
              active={confirmDelete}
              onClick={() => setConfirmDelete((v) => !v)}
              className={cx(confirmDelete && "text-red")}
            />
          )}
          <IconButton
            icon="x"
            label={t("personal-todos.drawer_close")}
            onClick={onClose}
            className="ml-0.5"
          />
        </div>
      </div>

      {/* Inline delete confirmation inside drawer */}
      {confirmDelete && !item.schedule_only && (
        <div
          data-testid="drawer-delete-confirm"
          className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-line bg-inset px-4 py-2.5"
        >
          <span className="min-w-0 text-meta text-ink">
            {t("personal-todos.delete_confirm", { title: item.title })}
          </span>
          <div className="flex shrink-0 items-center gap-1.5">
            <Button size="sm" tone="quiet" disabled={deleting} onClick={() => setConfirmDelete(false)}>
              {t("personal-todos.cancel")}
            </Button>
            <Button
              size="sm"
              tone="danger"
              busy={deleting}
              testId="drawer-delete-confirm-btn"
              onClick={() => onDelete(item)}
            >
              {t("personal-todos.delete")}
            </Button>
          </div>
        </div>
      )}

      {/* Scrollable Body */}
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3.5">
        <div className="flex flex-col gap-3.5">
          {item.schedule_only && scheduleOnlyTaskRoute && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-control bg-inset px-3 py-2 text-label text-ink-2 shadow-hairline">
              <span className="min-w-0 flex-1">{t("personal-todos.schedule_only_hint")}</span>
              <a
                href={href(scheduleOnlyTaskRoute)}
                onClick={(e) => {
                  onClose();
                  onLinkClick(e, scheduleOnlyTaskRoute);
                }}
                className="inline-flex shrink-0 items-center gap-1 whitespace-nowrap font-medium text-accent-ink hover:underline"
              >
                {t("personal-todos.open_task")}
                <Icon name="arrowUpRight" size={12} />
              </a>
            </div>
          )}

          {/* Title (in-place auto-save on blur / Enter) */}
          <div className="flex flex-col gap-2.5">
            <textarea
              rows={1}
              value={titleDraft}
              disabled={item.schedule_only}
              aria-label={t("personal-todos.title_label")}
              data-testid="drawer-title-input"
              onChange={(e) => setTitleDraft(e.target.value)}
              onBlur={commitTitle}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                if (e.key === "Enter") {
                  e.preventDefault();
                  e.currentTarget.blur();
                } else if (e.key === "Escape") {
                  e.preventDefault();
                  e.stopPropagation();
                  setTitleDraft(item.title);
                  e.currentTarget.blur();
                }
              }}
              className={cx("personal-todo-title-input", done && "text-ink-3 line-through")}
            />

            {/* Compact metadata row: Section + Priority */}
            <div className="flex flex-wrap items-center gap-2">
              {!item.schedule_only && (
                <div className="flex flex-wrap items-center gap-1.5">
                  {sectionEditing ? (
                    <div className="flex flex-col gap-1.5">
                      <input
                        ref={sectionInputRef}
                        type="text"
                        maxLength={PERSONAL_TODO_SECTION_MAX}
                        value={sectionDraft}
                        placeholder={t("personal-todos.section_placeholder")}
                        aria-label={t("personal-todos.section_label")}
                        data-testid="drawer-section-input"
                        onChange={(e) => setSectionDraft(e.target.value)}
                        onBlur={() => commitSection(sectionDraft)}
                        onKeyDown={(e) => {
                          if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                          if (e.key === "Enter") {
                            e.preventDefault();
                            commitSection(sectionDraft);
                          } else if (e.key === "Escape") {
                            e.preventDefault();
                            e.stopPropagation();
                            setSectionDraft(item.section ?? "");
                            setSectionEditing(false);
                          }
                        }}
                        className="h-7 w-40 rounded-control border border-accent bg-surface px-2 text-label text-ink outline-none placeholder:text-ink-3"
                      />
                      {filteredSections.length > 0 && (
                        <div
                          role="group"
                          aria-label={t("personal-todos.section_suggestions")}
                          className="flex flex-wrap gap-1"
                        >
                          {filteredSections.map((sec) => (
                            <button
                              key={sec}
                              type="button"
                              onMouseDown={(e) => {
                                e.preventDefault();
                                commitSection(sec);
                              }}
                              className="inline-flex h-6 items-center rounded-full bg-field px-2 text-submeta font-medium text-ink-2 hover:bg-hover hover:text-ink"
                            >
                              {sec}
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  ) : item.section ? (
                    <span
                      data-testid="drawer-section-chip"
                      className="inline-flex h-7 items-center gap-1 rounded-full bg-field pl-2.5 pr-1 text-label font-medium text-ink"
                    >
                      <Icon name="tag" size={11} className="shrink-0 text-ink-3" />
                      <button
                        type="button"
                        onClick={() => {
                          setSectionDraft(item.section ?? "");
                          setSectionEditing(true);
                        }}
                        className="personal-todo-section-cap truncate text-left hover:underline"
                      >
                        {item.section}
                      </button>
                      <button
                        type="button"
                        aria-label={t("personal-todos.section_clear")}
                        data-testid="drawer-section-clear"
                        onClick={() => commitSection("")}
                        className="flex size-5 items-center justify-center rounded-full text-ink-3 hover:bg-hover-2 hover:text-ink"
                      >
                        <Icon name="x" size={10} stroke={2.4} />
                      </button>
                    </span>
                  ) : (
                    <button
                      type="button"
                      data-testid="drawer-section-trigger"
                      onClick={() => {
                        setSectionDraft("");
                        setSectionEditing(true);
                      }}
                      className="inline-flex h-7 items-center gap-1 rounded-full bg-inset px-2.5 text-label font-medium text-ink-2 shadow-hairline transition-colors hover:bg-hover hover:text-ink"
                    >
                      <Icon name="tag" size={11} />
                      <span>{t("personal-todos.section_placeholder")}</span>
                    </button>
                  )}
                </div>
              )}

              {/* Priority quick pills */}
              <div
                role="radiogroup"
                aria-label={t("personal-todos.priority_label")}
                className="inline-flex items-center gap-0.5 rounded-full bg-inset p-0.5 shadow-hairline"
              >
                {(
                  [
                    { value: "", label: t("personal-todos.priority_normal"), testId: "drawer-priority-normal" },
                    { value: "high", label: t("personal-todos.priority_high"), testId: "drawer-priority-high" },
                    { value: "low", label: t("personal-todos.priority_low"), testId: "drawer-priority-low" },
                  ] as const
                ).map((opt) => {
                  const selected = ((item.priority as PersonalTodoPriority) || "") === opt.value;
                  return (
                    <button
                      key={opt.value || "normal"}
                      type="button"
                      role="radio"
                      aria-checked={selected}
                      data-testid={opt.testId}
                      onClick={() => commitPriority(opt.value)}
                      className={cx(
                        "inline-flex h-6 items-center gap-1 rounded-full px-2 text-submeta font-medium whitespace-nowrap transition-colors",
                        selected
                          ? opt.value === "high"
                            ? "bg-orange-tint text-orange"
                            : "bg-surface text-ink shadow-hairline"
                          : "text-ink-3 hover:text-ink",
                      )}
                    >
                      {opt.value === "high" && <Icon name="flag" size={10} />}
                      <span>{opt.label}</span>
                    </button>
                  );
                })}
              </div>
            </div>
          </div>

          {/* Quick Due Date Capsules + progressive disclosure for Other time / Reminder */}
          <section className="flex flex-col gap-2 border-t border-line pt-3">
            <div className="flex items-center justify-between gap-2">
              <span className="flex items-center gap-1.5 text-label font-medium text-ink-2">
                <Icon name="calendar" size={13} className="text-ink-3" />
                <span>{t("personal-todos.due_date_label")}</span>
              </span>
              {(item.due_date || item.due_at) && (
                <button
                  type="button"
                  data-testid="drawer-due-clear"
                  onClick={handleClearDue}
                  className="text-submeta font-medium text-ink-3 hover:text-ink"
                >
                  {t("personal-todos.clear_due")}
                </button>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label={t("personal-todos.due_date_label")}>
              {(
                [
                  { id: "today", label: t("personal-todos.due_today"), testId: "drawer-due-today" },
                  { id: "tomorrow", label: t("personal-todos.due_tomorrow"), testId: "drawer-due-tomorrow" },
                  { id: "next_week", label: t("personal-todos.due_next_week"), testId: "drawer-due-next-week" },
                ] as const
              ).map((cap) => {
                const active = activeDuePreset === cap.id;
                return (
                  <button
                    key={cap.id}
                    type="button"
                    aria-pressed={active}
                    data-testid={cap.testId}
                    onClick={() => handleQuickDue(cap.id)}
                    className={cx(
                      "inline-flex min-h-8 items-center gap-1 rounded-full px-3 text-label font-medium whitespace-nowrap transition-colors pointer-coarse:min-h-10",
                      active
                        ? "bg-accent-tint text-accent-ink shadow-hairline"
                        : "bg-inset text-ink-2 shadow-hairline hover:bg-hover hover:text-ink",
                    )}
                  >
                    <span>{cap.label}</span>
                  </button>
                );
              })}

              <button
                type="button"
                aria-expanded={customDueOpen}
                data-testid="drawer-due-other"
                onClick={() => setCustomDueOpen((v) => !v)}
                className={cx(
                  "inline-flex min-h-8 items-center gap-1 rounded-full px-3 text-label font-medium whitespace-nowrap transition-colors pointer-coarse:min-h-10",
                  customDueOpen || activeDuePreset === "other"
                    ? "bg-accent-tint text-accent-ink shadow-hairline"
                    : "bg-inset text-ink-2 shadow-hairline hover:bg-hover hover:text-ink",
                )}
              >
                <span>{t("personal-todos.due_other")}</span>
                <Icon
                  name="chevron"
                  size={11}
                  className={cx("transition-transform duration-150", customDueOpen && "rotate-180")}
                />
              </button>
            </div>

            {/* Compact active schedule / reminder summary */}
            {(dueSummary || reminding || item.reminded_at) && (
              <div className="flex flex-wrap items-center gap-1.5 text-submeta">
                {dueSummary && (
                  <span
                    className={cx(
                      "inline-flex items-center gap-1 rounded-chip px-2 py-0.5 tabular-nums",
                      overdue ? "bg-inset text-red" : "bg-field text-ink-2",
                    )}
                  >
                    <Icon name="calendar" size={11} />
                    <span>{dueSummary}</span>
                    {overdue && <span className="font-medium">· {t("personal-todos.badge_overdue")}</span>}
                  </span>
                )}
                {reminding && item.remind_at && (
                  <span className="inline-flex items-center gap-1 rounded-chip bg-field px-2 py-0.5 text-accent-ink tabular-nums">
                    <Icon name="bell" size={11} />
                    <span>{t("personal-todos.badge_reminder", { when: formatShortDateTime(item.remind_at) })}</span>
                  </span>
                )}
                {!reminding && item.reminded_at && (
                  <span className="inline-flex items-center gap-1 rounded-chip bg-field px-2 py-0.5 text-ink-3">
                    <Icon name="bell" size={11} />
                    <span>{t("personal-todos.badge_reminded")}</span>
                  </span>
                )}
              </div>
            )}

            {/* Progressive disclosure: exact date, time, and reminder inputs */}
            {customDueOpen && (
              <div
                data-testid="drawer-due-custom"
                className="mt-1 grid grid-cols-1 gap-2.5 rounded-control bg-inset p-3 shadow-hairline sm:grid-cols-2"
              >
                <label className="block">
                  <span className="mb-1 block text-submeta font-medium text-ink-2">
                    {t("personal-todos.due_date_label")}
                  </span>
                  <input
                    ref={dueDateInputRef}
                    type="date"
                    value={dueDateDraft}
                    data-testid="drawer-due-date"
                    onPointerDown={() => {
                      dueDateTypedRef.current = false;
                    }}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        e.preventDefault();
                        commitDueDateInput(e.currentTarget);
                      } else if (e.key === "Escape") {
                        e.preventDefault();
                        e.stopPropagation();
                        dueDateTypedRef.current = false;
                        const saved = splitDueFields(latestItemRef.current);
                        setDueDateDraft(saved.date);
                        setDueTimeDraft(saved.time);
                      } else if (e.key !== "Tab") {
                        dueDateTypedRef.current = true;
                      }
                    }}
                    onChange={(e) => {
                      const nextDate = e.target.value;
                      setDueDateDraft(nextDate);
                      if (!dueDateTypedRef.current && nextDate && DATE_INPUT_RE.test(nextDate) && !e.currentTarget.validity.badInput) {
                        commitDueDateInput(e.currentTarget, nextDate);
                      }
                    }}
                    onBlur={(e) => commitDueDateInput(e.currentTarget)}
                    className={inputClass}
                  />
                </label>

                <label className="block">
                  <span className="mb-1 block text-submeta font-medium text-ink-2">
                    {t("personal-todos.due_time_label")}
                  </span>
                  <input
                    ref={dueTimeInputRef}
                    type="time"
                    value={dueTimeDraft}
                    disabled={!dueDateDraft && !item.due_date && !item.due_at}
                    data-testid="drawer-due-time"
                    onPointerDown={() => {
                      dueTimeTypedRef.current = false;
                    }}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        e.preventDefault();
                        commitDueTimeInput(e.currentTarget);
                      } else if (e.key === "Escape") {
                        e.preventDefault();
                        e.stopPropagation();
                        dueTimeTypedRef.current = false;
                        setDueTimeDraft(splitDueFields(latestItemRef.current).time);
                      } else if (e.key !== "Tab") {
                        dueTimeTypedRef.current = true;
                      }
                    }}
                    onChange={(e) => {
                      const nextTime = e.target.value;
                      setDueTimeDraft(nextTime);
                      if (!dueTimeTypedRef.current && nextTime && TIME_INPUT_RE.test(nextTime) && !e.currentTarget.validity.badInput) {
                        commitDueTimeInput(e.currentTarget, nextTime);
                      }
                    }}
                    onBlur={(e) => commitDueTimeInput(e.currentTarget)}
                    className={inputClass}
                  />
                </label>

                <label className="block sm:col-span-2">
                  <div className="mb-1 flex items-center justify-between gap-2">
                    <span className="text-submeta font-medium text-ink-2">
                      {t("personal-todos.remind_at_label")}
                    </span>
                    {(remindAtDraft || item.remind_at) && (
                      <button
                        type="button"
                        data-testid="drawer-remind-clear"
                        onClick={handleClearRemind}
                        className="text-submeta font-medium text-ink-3 hover:text-ink"
                      >
                        {t("personal-todos.clear_reminder")}
                      </button>
                    )}
                  </div>
                  <input
                    ref={remindAtInputRef}
                    type="datetime-local"
                    value={remindAtDraft}
                    data-testid="drawer-remind-at"
                    onPointerDown={() => {
                      remindAtTypedRef.current = false;
                    }}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        e.preventDefault();
                        commitRemindAtInput(e.currentTarget);
                      } else if (e.key === "Escape") {
                        e.preventDefault();
                        e.stopPropagation();
                        remindAtTypedRef.current = false;
                        setRemindAtDraft(toDateTimeLocalValue(latestItemRef.current.remind_at));
                      } else if (e.key !== "Tab") {
                        remindAtTypedRef.current = true;
                      }
                    }}
                    onChange={(e) => {
                      const nextVal = e.target.value;
                      setRemindAtDraft(nextVal);
                      if (!remindAtTypedRef.current && nextVal && DATETIME_LOCAL_RE.test(nextVal) && !e.currentTarget.validity.badInput) {
                        commitRemindAtInput(e.currentTarget, nextVal);
                      }
                    }}
                    onBlur={(e) => commitRemindAtInput(e.currentTarget)}
                    className={inputClass}
                  />
                </label>
              </div>
            )}
          </section>

          {/* Reading-first Notes section */}
          <section className="flex flex-col gap-1.5 border-t border-line pt-3">
            <span className="text-label font-medium text-ink-2">{t("personal-todos.notes_label")}</span>
            {item.schedule_only ? (
              <div className="rounded-control bg-inset px-3 py-2.5 text-meta leading-relaxed whitespace-pre-wrap break-words text-ink-2 shadow-hairline">
                {item.notes || t("personal-todos.notes_empty_hint")}
              </div>
            ) : notesEditing ? (
              <div className="personal-todo-notes-box">
                <textarea
                  ref={notesInputRef}
                  rows={3}
                  value={notesDraft}
                  placeholder={t("personal-todos.notes_placeholder")}
                  aria-label={t("personal-todos.notes_label")}
                  data-testid="drawer-notes-input"
                  onChange={(e) => setNotesDraft(e.target.value)}
                  onBlur={commitNotes}
                  onKeyDown={(e) => {
                    if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                    if (e.key === "Escape") {
                      e.preventDefault();
                      e.stopPropagation();
                      commitNotes();
                    }
                  }}
                  className="personal-todo-notes-textarea"
                />
              </div>
            ) : (
              <button
                type="button"
                data-testid="drawer-notes-view"
                onClick={() => setNotesEditing(true)}
                className="personal-todo-notes-box w-full text-left"
              >
                {item.notes ? (
                  <p className="text-meta leading-relaxed whitespace-pre-wrap break-words text-ink">
                    {item.notes}
                  </p>
                ) : (
                  <p className="text-meta text-ink-3">{t("personal-todos.notes_empty_hint")}</p>
                )}
              </button>
            )}
          </section>

          {/* Lightweight Inline Checklist */}
          {!item.schedule_only && (
            <section className="flex flex-col gap-2 border-t border-line pt-3">
              <div className="flex items-center justify-between gap-2">
                <span className="flex items-center gap-1.5 text-label font-medium text-ink-2">
                  <Icon name="checklist" size={13} className="text-ink-3" />
                  <span>{t("personal-todos.checklist_label")}</span>
                </span>
                {progress && (
                  <span
                    data-testid="drawer-checklist-progress"
                    className={cx(
                      "inline-flex h-5 items-center rounded-full px-2 text-submeta font-medium tabular-nums",
                      progress.done === progress.total
                        ? "bg-green-tint text-green"
                        : "bg-field text-ink-2",
                    )}
                  >
                    {progress.done}/{progress.total}
                  </span>
                )}
              </div>

              {steps.length > 0 && (
                <div className="flex flex-col gap-1" data-testid="drawer-checklist-items">
                  {steps.map((step) => (
                    <div
                      key={step.id}
                      data-testid="drawer-checklist-step"
                      data-step-id={step.id}
                      className="personal-todo-step-row group flex items-start gap-2 rounded-control px-1.5 py-1 transition-colors"
                    >
                      <button
                        type="button"
                        role="checkbox"
                        aria-checked={step.done}
                        aria-label={
                          step.done
                            ? t("personal-todos.checklist_step_reopen", { title: step.title })
                            : t("personal-todos.checklist_step_complete", { title: step.title })
                        }
                        data-testid="drawer-checklist-step-toggle"
                        onClick={() => handleToggleStep(step.id)}
                        className={cx(
                          "personal-todo-step-check mt-0.5 flex shrink-0 items-center justify-center rounded-chip border-[1.5px] transition-colors",
                          step.done
                            ? "border-ink-3 bg-ink-3 text-surface"
                            : "border-line-strong hover:border-accent-ink",
                        )}
                      >
                        {step.done && <Icon name="check" size={10} stroke={3} />}
                      </button>

                      {editingStepId === step.id ? (
                        <input
                          autoFocus
                          type="text"
                          value={editingStepDraft}
                          aria-label={t("personal-todos.checklist_step_label")}
                          data-testid="drawer-checklist-step-input"
                          onChange={(e) => setEditingStepDraft(e.target.value)}
                          onBlur={() => commitStepRename(step.id)}
                          onKeyDown={(e) => {
                            if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                            if (e.key === "Enter") {
                              e.preventDefault();
                              commitStepRename(step.id);
                            } else if (e.key === "Escape") {
                              e.preventDefault();
                              e.stopPropagation();
                              setEditingStepId(null);
                            }
                          }}
                          className="min-w-0 flex-1 rounded-chip border border-accent bg-surface px-1.5 py-0.5 text-meta text-ink outline-none"
                        />
                      ) : (
                        <button
                          type="button"
                          onClick={() => {
                            setEditingStepId(step.id);
                            setEditingStepDraft(step.title);
                          }}
                          className={cx(
                            "min-w-0 flex-1 text-left text-meta leading-snug break-words",
                            step.done ? "text-ink-3 line-through" : "text-ink",
                          )}
                        >
                          {step.title}
                        </button>
                      )}

                      <button
                        type="button"
                        aria-label={t("personal-todos.checklist_step_delete", { title: step.title })}
                        data-testid="drawer-checklist-step-delete"
                        onClick={() => handleDeleteStep(step.id)}
                        className="flex size-6 shrink-0 items-center justify-center rounded-chip text-ink-3 opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100 hover:bg-hover-2 hover:text-ink pointer-coarse:opacity-100"
                      >
                        <Icon name="x" size={11} stroke={2.2} />
                      </button>
                    </div>
                  ))}
                </div>
              )}

              {steps.length < PERSONAL_TODO_CHECKLIST_MAX ? (
                <div className="personal-todo-handoff-composer flex items-center gap-2 rounded-control border border-line px-2.5 py-1.5 transition-colors">
                  <Icon name="plus" size={13} className="shrink-0 text-ink-3" />
                  <input
                    ref={addStepInputRef}
                    type="text"
                    value={newStepTitle}
                    placeholder={t("personal-todos.checklist_add_placeholder")}
                    aria-label={t("personal-todos.checklist_add_label")}
                    data-testid="drawer-checklist-add-input"
                    onChange={(e) => setNewStepTitle(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                      if (e.key === "Enter") {
                        e.preventDefault();
                        handleAddStep();
                      }
                    }}
                    className="min-w-0 flex-1 bg-transparent text-meta text-ink outline-none placeholder:text-ink-3"
                  />
                </div>
              ) : (
                <p className="text-submeta text-ink-3">
                  {t("personal-todos.checklist_limit_hint", { max: PERSONAL_TODO_CHECKLIST_MAX })}
                </p>
              )}
            </section>
          )}

          {/* Linked Core Tasks */}
          {linkedTasks.length > 0 && (
            <section className="flex flex-col gap-2 border-t border-line pt-3" data-testid="drawer-linked-tasks">
              <div className="flex flex-col gap-0.5">
                <span className="flex items-center gap-1.5 text-label font-medium text-ink-2">
                  <Icon name="todo" size={13} className="text-ink-3" />
                  <span>{t("personal-todos.linked_tasks_title")}</span>
                </span>
                <p className="text-submeta text-ink-3">{t("personal-todos.linked_tasks_independent_hint")}</p>
              </div>
              <div className="flex flex-col gap-1.5">
                {linkedTasks.map((task) => {
                  const route = delegatedTaskRoute(task.id, manager);
                  const tone = linkedTaskPhaseTone(task.phase);
                  return (
                    <a
                      key={task.id}
                      href={href(route)}
                      data-testid="drawer-linked-task"
                      data-task-id={task.id}
                      onClick={(e) => onLinkClick(e, route)}
                      className="flex items-center justify-between gap-2 rounded-control bg-inset px-3 py-2 shadow-hairline transition-colors hover:bg-hover"
                    >
                      <div className="flex min-w-0 items-center gap-2">
                        <span className="personal-todo-phase-dot" data-tone={tone} aria-hidden />
                        <div className="min-w-0">
                          <div className="truncate text-meta font-medium text-ink">{task.title}</div>
                          <div className="personal-todo-phase-label text-submeta" data-tone={tone}>
                            {t(linkedTaskPhaseKey(task.phase))}
                          </div>
                        </div>
                      </div>
                      <Icon name="arrowUpRight" size={13} className="shrink-0 text-ink-3" />
                    </a>
                  );
                })}
              </div>
            </section>
          )}

          {/* Recent Hand-offs */}
          {handoffs.length > 0 && (
            <section className="flex flex-col gap-2 border-t border-line pt-3" data-testid="drawer-handoffs">
              <span className="flex items-center gap-1.5 text-label font-medium text-ink-2">
                <Icon name="spark" size={12} className="text-ai" />
                <span>{t("personal-todos.handoff_history_title")}</span>
              </span>
              <div className="flex flex-col gap-1">
                {recentHandoffs.map((entry, idx) => {
                  const route = handoffRecordRoute(entry, manager);
                  const label = handoffRecordLabel(entry);
                  return (
                    <a
                      key={`${entry.machine_id}/${entry.session_id}/${entry.at}/${idx}`}
                      href={href(route)}
                      data-testid="drawer-handoff-item"
                      onClick={(e) => onLinkClick(e, route)}
                      aria-label={t("personal-todos.handoff_open_chat", { target: label })}
                      className="flex items-center gap-2 rounded-control bg-inset px-2.5 py-2 shadow-hairline transition-colors hover:bg-hover"
                    >
                      <Icon
                        name={entry.kind === "main" ? "spark" : entry.kind === "agent" ? "agent" : "chat"}
                        size={13}
                        className={cx("shrink-0", entry.kind === "main" ? "text-ai" : "text-ink-3")}
                      />
                      <span className="min-w-0 flex-1 truncate text-meta font-medium text-ink">{label}</span>
                      {entry.at && (
                        <span className="shrink-0 text-submeta text-ink-3 tabular-nums">
                          {formatShortDateTime(entry.at)}
                        </span>
                      )}
                      <Icon name="arrowUpRight" size={12} className="shrink-0 text-ink-3" />
                    </a>
                  );
                })}
              </div>
            </section>
          )}

          {/* Status badges for restored/schedule-only */}
          {item.restored_at && !done && !someday && (
            <div className="flex flex-wrap items-center gap-1.5 border-t border-line pt-3">
              <Pill tone="green">{t("personal-todos.badge_restored")}</Pill>
            </div>
          )}
        </div>
      </div>

      {/* Bottom Sticky Inbox-style Hand-off Bar */}
      <PersonalTodoHandOffBar
        item={item}
        manager={manager}
        fieldRef={handoffFieldRef}
        onItemUpdated={(updated) => {
          latestItemRef.current = updated;
          onItemChange(updated, { refreshCalendar: false });
        }}
      />
    </div>
  );
}
