// Custom section Kanban board for Personal To-dos (#19908 P4-15d):
// columns grouped by `section` (Default first, then custom sections in stable order, plus `+ New section`),
// inline section rename & empty-section removal, optimistic cross-column drag-and-drop with keyboard menu fallback,
// per-column continuous Enter quick-add, and smooth integration with the existing right-hand PersonalTodoDrawer.
import { useEffect, useMemo, useRef, useState } from "react";
import { formatDate, t } from "../../i18n";
import { href, onLinkClick } from "../../lib/router";
import { composing } from "../../lib/send-history";
import { Button, IconButton, Menu, Pill, cx, useMenu, type MenuItem } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import {
  PERSONAL_TODO_SECTION_MAX,
  checklistProgress,
  delegatedTaskRoute,
  isItemDone,
  isItemOverdue,
  isItemReminding,
  isItemSomeday,
  linkedTaskPhaseTone,
  type PersonalTodo,
} from "./api";
import { handoffRecordLabel } from "./handoff";
import { InlineTodoQuickAdd } from "./InlineTodoQuickAdd";
import {
  validateSectionName,
  type PersonalTodoSectionColumn,
  type SectionNameError,
} from "./sections";

const DRAG_MIME = "application/x-persona-personal-todo-id";

function formatDueBadge(item: PersonalTodo): string | null {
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

function sectionValidationMessage(error: SectionNameError): string {
  switch (error) {
    case "empty":
      return t("personal-todos.section_error_empty");
    case "duplicate":
      return t("personal-todos.section_error_duplicate");
    case "too_long":
      return t("personal-todos.section_error_too_long", { max: PERSONAL_TODO_SECTION_MAX });
  }
}

export interface PersonalTodoBoardViewProps {
  columns: readonly PersonalTodoSectionColumn[];
  allSections: readonly string[];
  now: number;
  manager: string;
  selectedId: string | null;
  confirmDeleteId: string | null;
  deletingId: string | null;
  onOpenDetails: (item: PersonalTodo, focusHandoff?: boolean) => void;
  onToggleDone: (item: PersonalTodo) => void;
  onSomedayToggle: (item: PersonalTodo) => void;
  onRestore: (item: PersonalTodo) => void;
  onRequestDelete: (id: string) => void;
  onCancelDelete: () => void;
  onConfirmDelete: (item: PersonalTodo) => void;
  onMoveSection: (item: PersonalTodo, targetSection: string) => Promise<void>;
  onCreateTodo: (title: string, section: string) => Promise<boolean>;
  onCreateSection: (name: string) => boolean;
  onRenameSection: (oldName: string, newName: string) => Promise<boolean>;
  onDeleteEmptySection: (name: string) => void;
}

export function PersonalTodoBoardView({
  columns,
  allSections,
  now,
  manager,
  selectedId,
  confirmDeleteId,
  deletingId,
  onOpenDetails,
  onToggleDone,
  onSomedayToggle,
  onRestore,
  onRequestDelete,
  onCancelDelete,
  onConfirmDelete,
  onMoveSection,
  onCreateTodo,
  onCreateSection,
  onRenameSection,
  onDeleteEmptySection,
}: PersonalTodoBoardViewProps) {
  // Drag state
  const [draggingId, setDraggingId] = useState<string | null>(null);
  const [dragOverKey, setDragOverKey] = useState<string | null>(null);
  const draggingIdRef = useRef<string | null>(null);

  // New section creation state
  const [creatingSection, setCreatingSection] = useState(false);
  const [newSectionDraft, setNewSectionDraft] = useState("");
  const [newSectionError, setNewSectionError] = useState("");
  const newSectionInputRef = useRef<HTMLInputElement>(null);

  // Inline section header rename state
  const [renamingSection, setRenamingSection] = useState<string | null>(null);
  const [renameDraft, setRenameDraft] = useState("");
  const [renameError, setRenameError] = useState("");
  const [renameBusy, setRenameBusy] = useState(false);
  const renameInputRef = useRef<HTMLInputElement>(null);
  const renameCancelledRef = useRef(false);
  const renameCommittedRef = useRef(false);

  // Column header menu state
  const colMenu = useMenu();
  const [colMenuTarget, setColMenuTarget] = useState<PersonalTodoSectionColumn | null>(null);

  // Reset transient editing states when switching managers.
  useEffect(() => {
    setDraggingId(null);
    setDragOverKey(null);
    draggingIdRef.current = null;
    setCreatingSection(false);
    setNewSectionDraft("");
    setNewSectionError("");
    setRenamingSection(null);
    setRenameDraft("");
    setRenameError("");
    setRenameBusy(false);
    setColMenuTarget(null);
  }, [manager]);

  const itemById = useMemo(() => {
    const map = new Map<string, PersonalTodo>();
    for (const col of columns) {
      for (const item of col.items) {
        map.set(item.id, item);
      }
    }
    return map;
  }, [columns]);

  // ---- Drag & Drop ----

  const handleCardDragStart = (e: React.DragEvent, item: PersonalTodo) => {
    if (item.schedule_only) {
      e.preventDefault();
      return;
    }
    draggingIdRef.current = item.id;
    setDraggingId(item.id);
    e.dataTransfer?.setData(DRAG_MIME, item.id);
    e.dataTransfer?.setData("text/plain", item.id);
    if (e.dataTransfer) e.dataTransfer.effectAllowed = "move";
  };

  const handleCardDragEnd = () => {
    draggingIdRef.current = null;
    setDraggingId(null);
    setDragOverKey(null);
  };

  const handleColumnDragOver = (e: React.DragEvent, colKey: string) => {
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
    if (dragOverKey !== colKey) setDragOverKey(colKey);
  };

  const handleColumnDragLeave = (e: React.DragEvent, colKey: string) => {
    if (dragOverKey !== colKey) return;
    const related = e.relatedTarget as Node | null;
    if (related && e.currentTarget.contains(related)) return;
    setDragOverKey(null);
  };

  const handleColumnDrop = (e: React.DragEvent, col: PersonalTodoSectionColumn) => {
    e.preventDefault();
    setDragOverKey(null);
    const id =
      e.dataTransfer?.getData(DRAG_MIME) ||
      e.dataTransfer?.getData("text/plain") ||
      draggingIdRef.current ||
      "";
    draggingIdRef.current = null;
    setDraggingId(null);
    const targetItem = itemById.get(id.trim());
    if (!targetItem || targetItem.schedule_only) return;
    const currentSection = targetItem.section?.trim() ?? "";
    if (currentSection === col.section) return;
    void onMoveSection(targetItem, col.section);
  };

  // ---- New Section ----

  const openNewSection = () => {
    setCreatingSection(true);
    setNewSectionDraft("");
    setNewSectionError("");
    requestAnimationFrame(() => newSectionInputRef.current?.focus());
  };

  const closeNewSection = () => {
    setCreatingSection(false);
    setNewSectionDraft("");
    setNewSectionError("");
  };

  const submitNewSection = () => {
    const check = validateSectionName(newSectionDraft, allSections);
    if (!check.ok) {
      setNewSectionError(sectionValidationMessage(check.error));
      requestAnimationFrame(() => newSectionInputRef.current?.focus());
      return;
    }
    const created = onCreateSection(check.value);
    if (created) {
      closeNewSection();
    }
  };

  // ---- Rename Section ----

  const startRename = (sectionName: string) => {
    renameCancelledRef.current = false;
    renameCommittedRef.current = false;
    setRenamingSection(sectionName);
    setRenameDraft(sectionName);
    setRenameError("");
    requestAnimationFrame(() => {
      const el = renameInputRef.current;
      if (!el) return;
      el.focus();
      el.select();
    });
  };

  const cancelRename = () => {
    renameCancelledRef.current = true;
    setRenamingSection(null);
    setRenameDraft("");
    setRenameError("");
  };

  const commitRename = async (oldName: string) => {
    if (renameBusy || renameCancelledRef.current || renameCommittedRef.current) return;
    const trimmed = renameDraft.trim();
    if (!trimmed || trimmed === oldName) {
      setRenamingSection(null);
      setRenameDraft("");
      setRenameError("");
      return;
    }
    const check = validateSectionName(trimmed, allSections, oldName);
    if (!check.ok) {
      setRenameError(sectionValidationMessage(check.error));
      requestAnimationFrame(() => renameInputRef.current?.focus());
      return;
    }
    renameCommittedRef.current = true;
    setRenameBusy(true);
    setRenameError("");
    try {
      await onRenameSection(oldName, check.value);
    } finally {
      setRenameBusy(false);
      setRenamingSection(null);
      setRenameDraft("");
    }
  };

  const colMenuItems: MenuItem[] = useMemo(() => {
    if (!colMenuTarget || colMenuTarget.isDefault) return [];
    const target = colMenuTarget;
    return [
      {
        key: "rename",
        label: t("personal-todos.section_rename"),
        icon: "pencil",
        onSelect: () => startRename(target.section),
      },
      ...(target.totalCount === 0
        ? [
            {
              key: "delete-empty",
              label: t("personal-todos.section_delete_empty"),
              icon: "trash" as const,
              danger: true,
              divider: true,
              onSelect: () => onDeleteEmptySection(target.section),
            },
          ]
        : []),
    ];
  }, [colMenuTarget, onDeleteEmptySection]);

  return (
    <div className="pt-board-shell" data-testid="personal-todos-board">
      <div
        className="pt-board-lanes"
        role="region"
        aria-label={t("personal-todos.board_label")}
      >
        {columns.map((col) => {
          const isDropTarget = dragOverKey === col.key;
          const isRenaming = !col.isDefault && renamingSection === col.section;

          return (
            <section
              key={col.key}
              className="pt-board-col"
              data-testid="personal-todo-board-column"
              data-section={col.section}
              data-default-section={col.isDefault ? "true" : "false"}
              data-drop-target={isDropTarget ? "true" : "false"}
              aria-label={col.label}
              onDragOver={(e) => handleColumnDragOver(e, col.key)}
              onDragLeave={(e) => handleColumnDragLeave(e, col.key)}
              onDrop={(e) => handleColumnDrop(e, col)}
            >
              <header className="pt-board-col-header">
                <div className="flex min-w-0 flex-1 items-center gap-1.5">
                  <Icon
                    name={col.isDefault ? "inbox" : "tag"}
                    size={13}
                    stroke={2}
                    className="shrink-0 text-ink-3"
                  />
                  {isRenaming ? (
                    <input
                      ref={renameInputRef}
                      type="text"
                      value={renameDraft}
                      disabled={renameBusy}
                      data-testid="board-section-rename-input"
                      data-section={col.section}
                      aria-label={t("personal-todos.section_rename_label", { name: col.label })}
                      onChange={(e) => {
                        setRenameDraft(e.target.value);
                        if (renameError) setRenameError("");
                      }}
                      onBlur={() => void commitRename(col.section)}
                      onKeyDown={(e) => {
                        if (composing(e.nativeEvent)) return;
                        if (e.key === "Enter") {
                          e.preventDefault();
                          void commitRename(col.section);
                        } else if (e.key === "Escape") {
                          e.preventDefault();
                          e.stopPropagation();
                          cancelRename();
                        }
                      }}
                      className="pt-board-rename-input"
                    />
                  ) : col.isDefault ? (
                    <h2 className="truncate text-label font-semibold text-ink">{col.label}</h2>
                  ) : (
                    <button
                      type="button"
                      data-testid="board-section-title-btn"
                      data-section={col.section}
                      title={t("personal-todos.section_rename")}
                      onClick={() => startRename(col.section)}
                      className="pt-board-col-title"
                    >
                      <span className="truncate">{col.label}</span>
                    </button>
                  )}
                  <span className="pt-board-col-count" data-testid="board-col-count">
                    {col.items.length}
                  </span>
                </div>

                {!col.isDefault && !isRenaming && (
                  <button
                    type="button"
                    data-testid="board-section-menu-btn"
                    data-section={col.section}
                    aria-label={t("personal-todos.section_more_actions", { name: col.label })}
                    aria-haspopup="menu"
                    aria-expanded={Boolean(colMenu.anchor && colMenuTarget?.key === col.key)}
                    onClick={(e) => {
                      setColMenuTarget(col);
                      colMenu.open(e);
                    }}
                    className={cx(
                      "touch-hit inline-flex size-6.5 shrink-0 items-center justify-center rounded-control text-ink-3 transition-colors hover:bg-hover hover:text-ink",
                      colMenu.anchor && colMenuTarget?.key === col.key && "bg-hover text-ink",
                    )}
                  >
                    <Icon name="more" size={13} />
                  </button>
                )}
              </header>

              {isRenaming && renameError && (
                <p
                  role="alert"
                  data-testid="board-section-rename-error"
                  className="px-3 pt-1.5 text-submeta text-red"
                >
                  {renameError}
                </p>
              )}

              <div className="pt-board-col-body" role="list">
                {col.items.length === 0 ? (
                  <div className="pt-board-empty" data-testid="board-col-empty">
                    {t("personal-todos.board_column_empty")}
                  </div>
                ) : (
                  col.items.map((item) => (
                    <PersonalTodoBoardCard
                      key={item.id}
                      item={item}
                      columns={columns}
                      now={now}
                      manager={manager}
                      selected={selectedId === item.id}
                      dragging={draggingId === item.id}
                      confirmingDelete={confirmDeleteId === item.id}
                      deleting={deletingId === item.id}
                      onDragStart={(e) => handleCardDragStart(e, item)}
                      onDragEnd={handleCardDragEnd}
                      onOpenDetails={() => onOpenDetails(item, false)}
                      onOpenHandOff={() => onOpenDetails(item, true)}
                      onToggleDone={() => onToggleDone(item)}
                      onSomedayToggle={() => onSomedayToggle(item)}
                      onRestore={() => onRestore(item)}
                      onMoveSection={(targetSec) => void onMoveSection(item, targetSec)}
                      onRequestDelete={() => onRequestDelete(item.id)}
                      onCancelDelete={onCancelDelete}
                      onConfirmDelete={() => onConfirmDelete(item)}
                    />
                  ))
                )}
              </div>

              <div className="pt-board-col-footer">
                <InlineTodoQuickAdd
                  section={col.section}
                  sectionLabel={col.label}
                  variant="board"
                  testIdPrefix="board-col"
                  onCreate={onCreateTodo}
                />
              </div>
            </section>
          );
        })}

        {/* Lightweight "+ New section" slot at the trailing edge of the board */}
        <div className="pt-board-new-section-slot">
          {creatingSection ? (
            <div className="pt-board-new-section-card" data-testid="board-new-section-form">
              <div className="pt-inline-add-box">
                <input
                  ref={newSectionInputRef}
                  type="text"
                  value={newSectionDraft}
                  data-testid="board-new-section-input"
                  aria-label={t("personal-todos.section_new_label")}
                  placeholder={t("personal-todos.section_new_placeholder")}
                  onChange={(e) => {
                    setNewSectionDraft(e.target.value);
                    if (newSectionError) setNewSectionError("");
                  }}
                  onBlur={() => {
                    if (!newSectionDraft.trim() && !newSectionError) {
                      closeNewSection();
                    }
                  }}
                  onKeyDown={(e) => {
                    if (composing(e.nativeEvent)) return;
                    if (e.key === "Enter") {
                      e.preventDefault();
                      submitNewSection();
                    } else if (e.key === "Escape") {
                      e.preventDefault();
                      e.stopPropagation();
                      closeNewSection();
                    }
                  }}
                  className="pt-inline-add-input"
                />
                <div
                  className="flex shrink-0 items-center gap-0.5"
                  onMouseDown={(e) => e.preventDefault()}
                >
                  <IconButton
                    icon="enter"
                    size={24}
                    iconSize={12}
                    label={t("personal-todos.section_new")}
                    onClick={submitNewSection}
                  />
                  <IconButton
                    icon="x"
                    size={24}
                    iconSize={12}
                    label={t("personal-todos.cancel")}
                    onClick={closeNewSection}
                  />
                </div>
              </div>
              {newSectionError && (
                <p
                  role="alert"
                  data-testid="board-new-section-error"
                  className="mt-1.5 px-1 text-submeta text-red"
                >
                  {newSectionError}
                </p>
              )}
            </div>
          ) : (
            <button
              type="button"
              data-testid="board-new-section-btn"
              onClick={openNewSection}
              className="pt-board-new-section-btn"
            >
              <Icon name="plus" size={14} stroke={2.1} className="shrink-0" />
              <span>{t("personal-todos.section_new")}</span>
            </button>
          )}
        </div>
      </div>

      {colMenu.anchor && colMenuTarget && (
        <Menu
          anchor={colMenu.anchor}
          onClose={() => {
            colMenu.close();
            setColMenuTarget(null);
          }}
          align="right"
          width={210}
          items={colMenuItems}
        />
      )}
    </div>
  );
}

function PersonalTodoBoardCard({
  item,
  columns,
  now,
  manager,
  selected,
  dragging,
  confirmingDelete,
  deleting,
  onDragStart,
  onDragEnd,
  onOpenDetails,
  onOpenHandOff,
  onToggleDone,
  onSomedayToggle,
  onRestore,
  onMoveSection,
  onRequestDelete,
  onCancelDelete,
  onConfirmDelete,
}: {
  item: PersonalTodo;
  columns: readonly PersonalTodoSectionColumn[];
  now: number;
  manager: string;
  selected: boolean;
  dragging: boolean;
  confirmingDelete: boolean;
  deleting: boolean;
  onDragStart: (e: React.DragEvent) => void;
  onDragEnd: () => void;
  onOpenDetails: () => void;
  onOpenHandOff: () => void;
  onToggleDone: () => void;
  onSomedayToggle: () => void;
  onRestore: () => void;
  onMoveSection: (targetSection: string) => void;
  onRequestDelete: () => void;
  onCancelDelete: () => void;
  onConfirmDelete: () => void;
}) {
  const menu = useMenu();
  const done = isItemDone(item);
  const someday = isItemSomeday(item, now);
  const overdue = isItemOverdue(item, now);
  const reminding = isItemReminding(item);
  const dueText = formatDueBadge(item);
  const progress = checklistProgress(item.checklist);
  const linkedTasks = item.linked_tasks ?? [];
  const handoffs = item.handoffs ?? [];
  const primaryTask = linkedTasks[0];
  const primaryTaskRoute = primaryTask ? delegatedTaskRoute(primaryTask.id, manager) : null;
  // Hub appends new hand-offs at the end (oldest first, newest last; P4-15c convention).
  const latestHandoff = handoffs[handoffs.length - 1];
  const currentSection = item.section?.trim() ?? "";

  const menuItems: MenuItem[] = [
    { key: "edit", label: t("personal-todos.edit"), icon: "pencil", onSelect: onOpenDetails },
    ...(!done && !item.schedule_only
      ? [{ key: "handoff", label: t("personal-todos.handoff_open"), icon: "spark" as const, onSelect: onOpenHandOff }]
      : []),
    ...(!done
      ? [
          {
            key: "someday",
            label: someday ? t("personal-todos.move_to_active") : t("personal-todos.someday"),
            icon: "clock" as const,
            onSelect: onSomedayToggle,
          },
        ]
      : []),
    ...((done && !item.schedule_only) || someday
      ? [{ key: "restore", label: t("personal-todos.restore"), icon: "undo" as const, onSelect: onRestore }]
      : []),
    ...(!item.schedule_only && columns.length > 1
      ? [
          {
            key: "move-heading",
            label: t("personal-todos.board_move_to"),
            heading: true,
            divider: true,
            onSelect: () => {},
          },
          ...columns.map(
            (col): MenuItem => ({
              key: `move-to-${col.key}`,
              label: col.label,
              icon: col.isDefault ? "inbox" : "tag",
              radio: true,
              checked: currentSection === col.section,
              disabled: currentSection === col.section,
              onSelect: () => onMoveSection(col.section),
            }),
          ),
        ]
      : []),
    ...(!item.schedule_only
      ? [
          {
            key: "delete",
            label: t("personal-todos.delete"),
            icon: "trash" as const,
            danger: true,
            divider: true,
            onSelect: onRequestDelete,
          },
        ]
      : []),
  ];

  const hasMeta = Boolean(
    (!done && (item.priority === "high" || item.priority === "low")) ||
      item.schedule_only ||
      progress ||
      dueText ||
      (reminding && item.remind_at) ||
      (!reminding && item.reminded_at) ||
      someday ||
      (item.restored_at && !done && !someday) ||
      primaryTask ||
      latestHandoff,
  );

  return (
    <div
      role="listitem"
      draggable={!item.schedule_only}
      onDragStart={onDragStart}
      onDragEnd={onDragEnd}
      data-testid="personal-todo-board-card"
      data-item-id={item.id}
      data-section={currentSection}
      data-selected={selected ? "true" : "false"}
      data-dragging={dragging ? "true" : "false"}
      onClick={(e) => {
        if ((e.target as HTMLElement).closest("button, a, input, textarea, select")) return;
        onOpenDetails();
      }}
      className="pt-board-card"
    >
      <div className="flex items-start gap-2">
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
          data-testid="board-card-checkbox"
          onClick={(e) => {
            e.stopPropagation();
            onToggleDone();
          }}
          className={cx(
            "touch-hit mt-0.5 flex size-4.5 shrink-0 items-center justify-center rounded-full border-[1.5px] transition-colors disabled:opacity-40",
            done
              ? "border-ink-3 bg-ink-3 text-surface"
              : overdue
                ? "border-red hover:bg-hover"
                : "border-line-strong hover:border-accent-ink",
          )}
        >
          {done && <Icon name="check" size={10} stroke={3} />}
        </button>

        <button
          type="button"
          onClick={onOpenDetails}
          title={item.title}
          className={cx(
            "pt-board-card-title min-w-0 flex-1 text-left text-meta font-medium",
            done ? "text-ink-3 line-through" : "text-ink",
          )}
        >
          {item.title}
        </button>

        <button
          type="button"
          data-testid="board-card-menu-btn"
          aria-label={t("personal-todos.more_actions", { title: item.title })}
          aria-haspopup="menu"
          aria-expanded={Boolean(menu.anchor)}
          onClick={(e) => {
            e.stopPropagation();
            menu.open(e);
          }}
          className="pt-board-card-menu-btn touch-hit"
        >
          <Icon name="more" size={13} />
        </button>
        {menu.anchor && (
          <Menu items={menuItems} anchor={menu.anchor} onClose={menu.close} align="right" width={220} />
        )}
      </div>

      {hasMeta && (
        <div className="mt-2 flex flex-wrap items-center gap-1.5 pl-6.5 text-submeta">
          {item.priority === "high" && !done && (
            <Pill tone="orange">{t("personal-todos.priority_high")}</Pill>
          )}
          {item.priority === "low" && !done && (
            <Pill>{t("personal-todos.priority_low")}</Pill>
          )}
          {item.schedule_only && <Pill>{t("personal-todos.schedule_only_badge")}</Pill>}

          {progress && (
            <span
              data-testid="board-card-checklist-badge"
              className={cx(
                "inline-flex items-center gap-1 rounded-chip px-1.5 py-0.5 font-medium tabular-nums",
                progress.done === progress.total
                  ? "bg-green-tint text-green"
                  : "bg-field text-ink-2",
              )}
            >
              <Icon name="check" size={10} stroke={2.6} className="shrink-0" />
              <span>
                {progress.done}/{progress.total}
              </span>
            </span>
          )}

          {dueText && (
            <span
              className={cx(
                "inline-flex items-center gap-1 rounded-chip px-1.5 py-0.5 tabular-nums",
                overdue ? "bg-inset text-red" : "bg-field text-ink-2",
              )}
            >
              <Icon name="calendar" size={10} />
              <span>{dueText}</span>
              {overdue && <span className="font-medium">· {t("personal-todos.badge_overdue")}</span>}
            </span>
          )}

          {reminding && item.remind_at && (
            <span className="inline-flex items-center gap-1 rounded-chip bg-field px-1.5 py-0.5 text-accent-ink tabular-nums">
              <Icon name="bell" size={10} />
              <span>{formatShortDateTime(item.remind_at)}</span>
            </span>
          )}

          {!reminding && item.reminded_at && (
            <span className="inline-flex items-center gap-1 rounded-chip bg-field px-1.5 py-0.5 text-ink-3">
              <Icon name="bell" size={10} />
              <span>{t("personal-todos.badge_reminded")}</span>
            </span>
          )}

          {someday && <Pill>{t("personal-todos.badge_someday")}</Pill>}
          {item.restored_at && !done && !someday && (
            <Pill tone="green">{t("personal-todos.badge_restored")}</Pill>
          )}

          {primaryTask && primaryTaskRoute && (
            <a
              href={href(primaryTaskRoute)}
              data-testid="board-card-linked-task"
              data-task-id={primaryTask.id}
              onClick={(e) => {
                e.stopPropagation();
                onLinkClick(e, primaryTaskRoute);
              }}
              className="personal-todo-chip-cap inline-flex items-center gap-1.5 rounded-chip bg-inset px-1.5 py-0.5 font-medium text-ink shadow-hairline transition-colors hover:bg-hover-2"
            >
              <span
                className="personal-todo-phase-dot"
                data-tone={linkedTaskPhaseTone(primaryTask.phase)}
                aria-hidden
              />
              <span className="min-w-0 truncate">{primaryTask.title}</span>
              {linkedTasks.length > 1 && (
                <span className="shrink-0 text-ink-3">
                  {t("personal-todos.linked_tasks_more", { count: linkedTasks.length - 1 })}
                </span>
              )}
              <Icon name="arrowUpRight" size={10} className="shrink-0 text-ink-3" />
            </a>
          )}

          {latestHandoff && (
            <button
              type="button"
              data-testid="board-card-handoff-badge"
              title={
                handoffs.length > 1
                  ? t("personal-todos.handoff_badge_other", { count: handoffs.length })
                  : undefined
              }
              onClick={(e) => {
                e.stopPropagation();
                onOpenDetails();
              }}
              className="personal-todo-chip-cap inline-flex items-center gap-1 rounded-chip bg-ai-tint px-1.5 py-0.5 font-medium text-ai transition-opacity hover:opacity-85"
            >
              <Icon name="spark" size={10} className="shrink-0" />
              <span className="min-w-0 truncate">
                {t("personal-todos.handoff_badge_one", { target: handoffRecordLabel(latestHandoff) })}
              </span>
              {handoffs.length > 1 && (
                <span className="shrink-0 opacity-75">
                  {t("personal-todos.linked_tasks_more", { count: handoffs.length - 1 })}
                </span>
              )}
            </button>
          )}
        </div>
      )}

      {confirmingDelete && (
        <div
          data-testid="board-card-delete-confirm"
          className="mt-2.5 flex flex-wrap items-center justify-between gap-2 rounded-control bg-inset px-2.5 py-2 shadow-hairline"
          onClick={(e) => e.stopPropagation()}
        >
          <span className="min-w-0 text-label text-ink">
            {t("personal-todos.delete_confirm", { title: item.title })}
          </span>
          <div className="flex shrink-0 items-center gap-1">
            <Button size="sm" tone="quiet" disabled={deleting} onClick={onCancelDelete}>
              {t("personal-todos.cancel")}
            </Button>
            <Button
              size="sm"
              tone="danger"
              busy={deleting}
              testId="board-card-delete-confirm-btn"
              onClick={onConfirmDelete}
            >
              {t("personal-todos.delete")}
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}
