// "Add to to-dos" (#6480, #22810): the due time (and optional Personal To-dos section) asked once for the rows
// (1 hour later · today, all day · pick a date and time · no due date), then one to-do per row. Opened from a row's
// menu, the item's page and the selecting bar; the Inbox page's TodoDialogHost draws it. The item's page and a row's
// hover offer the choices as a menu instead ("Add to to-dos ⌄", dueMenu): one pick adds it, and "Pick date & time…"
// or "Add to section…" opens this dialog.
import { useEffect, useState, useSyncExternalStore } from "react";
import { addTodos, fromLocalMoment, pickerStart, type DueChoice } from "../../lib/inbox-actions";
import type { InboxItem } from "../../lib/inbox";
import {
  knownPersonalTodoSections,
  PERSONAL_TODO_SECTION_MAX,
  readPersonalTodoSections,
  subscribePersonalTodoSections,
  useInboxWorkScope,
} from "../../lib/inbox-work";
import { t } from "../../i18n";
import { Button, cx, Dialog, type MenuItem } from "../../ui/atoms";

type Opening = { items: InboxItem[]; done?: () => void; pick?: Pick; section?: string };
let opening: Opening | null = null;
const listeners = new Set<() => void>();
const emit = () => listeners.forEach((l) => l());

/** Opens "Add to to-dos" for rows; `done` runs once they are added (the selecting bar ends selecting); `pick`: the
 *  choice it opens on; `section`: optional initial Personal To-dos section. */
export function openTodoDialog(items: InboxItem[], done?: () => void, pick?: Pick, section?: string) {
  if (!items.length) return;
  opening = { items, done, pick, section };
  emit();
}

export interface DueMenuOptions {
  personalTodos?: boolean;
  onDone?: () => void;
}

/** "Add to to-dos ⌄" as a menu (the item's page, a row's hover, the T key): 1 hour later · today, all day · tomorrow ·
 *  pick a date and time… · no due date, plus quick section selection when Personal To-dos is enabled. */
export function dueMenu(items: InboxItem[], opts?: DueMenuOptions): MenuItem[] {
  const add = (due: DueChoice, section?: string) => () => {
    void addTodos(items, due, {}, section).then((n) => {
      if (n) opts?.onDone?.();
    });
  };
  const base: MenuItem[] = [
    { key: "hour", label: t("inbox-inboxlist.todo_hour"), onSelect: add({ kind: "hour" }) },
    { key: "today", label: t("inbox-inboxlist.todo_today"), onSelect: add({ kind: "today" }) },
    { key: "tomorrow", label: t("inbox-quick.todo_tomorrow"), onSelect: add({ kind: "tomorrow" }) },
    { key: "at", label: t("inbox-quick.todo_pick"), onSelect: () => openTodoDialog(items, opts?.onDone, "at") },
    { key: "none", label: t("inbox-quick.todo_none"), divider: true, onSelect: add({ kind: "none" }) },
  ];
  if (!opts?.personalTodos) return base;
  const sections = knownPersonalTodoSections(items[0]?.manager);
  if (sections.length > 0) {
    base.push({
      key: "section",
      label: t("inbox-inboxlist.todo_section_menu"),
      icon: "folder",
      divider: true,
      onSelect: () => openTodoDialog(items, opts.onDone, "today"),
      children: [
        { key: "sec-default", label: t("inbox-inboxlist.todo_section_default"), onSelect: add({ kind: "today" }, "") },
        ...sections.map((sec, i): MenuItem => ({
          key: `sec:${sec}`,
          label: sec,
          divider: i === 0,
          onSelect: add({ kind: "today" }, sec),
        })),
        {
          key: "sec-pick",
          label: t("inbox-inboxlist.todo_pick_section"),
          divider: true,
          onSelect: () => openTodoDialog(items, opts.onDone, "today"),
        },
      ],
    });
  } else {
    base.push({
      key: "sec-pick",
      label: t("inbox-inboxlist.todo_pick_section"),
      icon: "folder",
      divider: true,
      onSelect: () => openTodoDialog(items, opts.onDone, "today"),
    });
  }
  return base;
}

function closeTodoDialog() {
  opening = null;
  emit();
}

/** Mounted once on the Inbox page. */
export function TodoDialogHost() {
  const o = useSyncExternalStore((l) => (listeners.add(l), () => void listeners.delete(l)), () => opening, () => opening);
  return o ? (
    <TodoDialog
      key={`${o.items.map((it) => it.id).join()}|${o.section ?? ""}`}
      items={o.items}
      onDone={o.done}
      onClose={closeTodoDialog}
      initial={o.pick}
      initialSection={o.section}
    />
  ) : null;
}

type Pick = "hour" | "today" | "at" | "none";

export function TodoDialog({
  items,
  onDone,
  onClose,
  initial = "today",
  initialSection = "",
}: {
  items: InboxItem[];
  onDone?: () => void;
  onClose: () => void;
  initial?: Pick;
  initialSection?: string;
}) {
  const scope = useInboxWorkScope()(items[0]?.manager);
  const [pick, setPick] = useState<Pick>(initial);
  const [at, setAt] = useState(pickerStart);
  const [section, setSection] = useState(initialSection);
  const [sections, setSections] = useState<string[]>(() =>
    scope.personalTodos ? knownPersonalTodoSections(scope.manager) : [],
  );
  const [busy, setBusy] = useState(false);

  // Subscribe & refresh sections from the owning assistant when Personal To-dos is enabled.
  useEffect(() => {
    if (!scope.personalTodos) return;
    const unsub = subscribePersonalTodoSections(() => {
      setSections(knownPersonalTodoSections(scope.manager));
    });
    const ac = new AbortController();
    void readPersonalTodoSections(scope.manager, ac.signal).then((list) => {
      if (!ac.signal.aborted) setSections(list);
    });
    return () => {
      unsub();
      ac.abort();
    };
  }, [scope.personalTodos, scope.manager]);

  const moment = fromLocalMoment(at);
  const due: DueChoice | null = pick === "at" ? (moment ? { kind: "at", at: moment } : null) : { kind: pick };
  const trimmedSection = section.trim();
  const sectionTooLong = Array.from(trimmedSection).length > PERSONAL_TODO_SECTION_MAX;
  const options: { key: Pick; label: string }[] = [
    { key: "hour", label: t("inbox-inboxlist.todo_hour") },
    { key: "today", label: t("inbox-inboxlist.todo_today") },
    { key: "at", label: t("inbox-inboxlist.todo_pick") },
    { key: "none", label: t("inbox-inboxlist.todo_none") },
  ];
  const add = async () => {
    if (!due || sectionTooLong) return;
    setBusy(true);
    const n = await addTodos(items, due, {}, scope.personalTodos ? trimmedSection : undefined);
    setBusy(false);
    if (n) onDone?.();
    onClose();
  };
  return (
    <Dialog open onClose={onClose} title={t("inbox-inboxlist.todo_title", { count: items.length })} width={400}
      footer={
        <>
          <Button tone="quiet" onClick={onClose}>{t("common.cancel")}</Button>
          <Button tone="primary" icon="check" busy={busy} disabled={!due || sectionTooLong} onClick={() => void add()}>{t("inbox-inboxlist.todo_add")}</Button>
        </>
      }>
      <div role="radiogroup" aria-label={t("inbox-inboxlist.todo_due")} className="flex flex-col gap-1" data-todo-due>
        {options.map((o) => (
          <button key={o.key} type="button" role="radio" aria-checked={pick === o.key} onClick={() => setPick(o.key)}
            className={cx("flex h-9 items-center gap-2.5 rounded-control px-2.5 text-left text-meta whitespace-nowrap transition-colors", pick === o.key ? "bg-accent-tint font-medium text-ink" : "text-ink-2 hover:bg-hover")}>
            <span aria-hidden className={cx("size-3.5 shrink-0 rounded-full", pick === o.key ? "bg-accent inset-ring-3 inset-ring-accent-tint" : "inset-ring-2 inset-ring-line")} />
            {o.label}
          </button>
        ))}
      </div>
      {pick === "at" && (
        <input type="datetime-local" value={at} onChange={(e) => setAt(e.target.value)} aria-label={t("inbox-inboxlist.todo_pick")} data-todo-at
          className="mt-2 h-9 w-full rounded-control bg-field px-2.5 text-meta text-ink outline-none focus:inset-ring focus:inset-ring-accent" />
      )}
      {scope.personalTodos && (
        <div className="mt-3.5 flex flex-col gap-2 border-t border-line pt-3" data-testid="todo-section-picker">
          <span className="text-label font-medium text-ink-2">{t("inbox-inboxlist.todo_section_label")}</span>
          <div className="flex flex-wrap gap-1.5" role="group" aria-label={t("inbox-inboxlist.todo_section_label")}>
            <button
              type="button"
              aria-pressed={trimmedSection === ""}
              data-testid="todo-section-chip-default"
              onClick={() => setSection("")}
              className={cx(
                "inline-flex h-7 items-center rounded-full px-2.5 text-label whitespace-nowrap transition-colors",
                trimmedSection === "" ? "bg-accent-tint font-medium text-accent-ink" : "bg-field text-ink-2 hover:bg-hover hover:text-ink",
              )}
            >
              {t("inbox-inboxlist.todo_section_default")}
            </button>
            {sections.map((name) => {
              const active = trimmedSection === name;
              return (
                <button
                  key={name}
                  type="button"
                  aria-pressed={active}
                  data-testid="todo-section-chip"
                  onClick={() => setSection(name)}
                  className={cx(
                    "inline-flex h-7 max-w-full items-center rounded-full px-2.5 text-label whitespace-nowrap transition-colors",
                    active ? "bg-accent-tint font-medium text-accent-ink" : "bg-field text-ink-2 hover:bg-hover hover:text-ink",
                  )}
                >
                  <span className="truncate">{name}</span>
                </button>
              );
            })}
          </div>
          <input
            type="text"
            value={section}
            onChange={(e) => setSection(e.target.value)}
            placeholder={t("inbox-inboxlist.todo_section_placeholder")}
            aria-label={t("inbox-inboxlist.todo_section_placeholder")}
            data-testid="todo-section-input"
            className="h-8 w-full rounded-control bg-field px-2.5 text-label text-ink outline-none placeholder:text-ink-3 focus:inset-ring focus:inset-ring-accent"
          />
          {sectionTooLong && (
            <p className="text-submeta text-red" role="alert">{t("inbox-inboxlist.todo_section_too_long")}</p>
          )}
        </div>
      )}
    </Dialog>
  );
}
