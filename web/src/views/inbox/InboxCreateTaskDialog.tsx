// Lazy-loaded compact "Create task from Inbox" dialog (#22810 P4-20d).
// Prefills title and source summary, offers optional task-workspace placement (direction / parent task),
// optional entity follow-up following server `default_bind`, and navigates directly to `/tasks/:id` on creation.
import { useEffect, useMemo, useState } from "react";
import { createTaskFromInbox, listTasks } from "../../features/tasks/api";
import type { TaskSummary } from "../../features/tasks/types";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import type { InboxItem } from "../../lib/inbox";
import { useInboxWorkScope } from "../../lib/inbox-work";
import { navigate } from "../../lib/router";
import { Button, Dialog, toast } from "../../ui/atoms";
import { InboxDialogSourceBar, InboxEntityBindingDetails } from "./InboxEntityFollowCard";
import {
  defaultEntityFor,
  entityKey,
  fetchWorkspaceDirections,
  hasOpenInboxItems,
  prefillNotesFromInbox,
  refreshAfterInboxTaskAction,
  undoInboxTaskFilingAction,
  type DirectionChoice,
} from "./inbox-task-link";

export function InboxCreateTaskDialog({
  open,
  items,
  onDone,
  onClose,
}: {
  open: boolean;
  items: InboxItem[];
  onDone?: () => void;
  onClose: () => void;
}) {
  const primary = items.length === 1 ? items[0] : undefined;
  const entities = useMemo(() => primary?.external_entities ?? [], [primary]);
  const defaultEntity = useMemo(() => defaultEntityFor(primary), [primary]);
  const hasEntities = items.length === 1 && entities.length > 0;
  const scope = useInboxWorkScope()(items[0]?.manager);
  const manager = scope.manager;
  const openItemsExist = hasOpenInboxItems(items);

  const [title, setTitle] = useState("");
  const [notes, setNotes] = useState("");
  const [directionId, setDirectionId] = useState("");
  const [partOf, setPartOf] = useState("");
  const [directions, setDirections] = useState<DirectionChoice[]>([]);
  const [parentTasks, setParentTasks] = useState<TaskSummary[]>([]);
  const [followEntity, setFollowEntity] = useState(false);
  const [selectedEntityKey, setSelectedEntityKey] = useState("");
  const [markDone, setMarkDone] = useState(true);
  const [busy, setBusy] = useState(false);
  const [submitError, setSubmitError] = useState("");

  const selectionSignature = items.map((it) => `${it.manager ?? ""}:${it.id}`).join("|");

  // Prefill title, summary, and smart entity follow-up defaults when opened.
  useEffect(() => {
    if (!open || !items.length) return;
    const def = defaultEntityFor(items.length === 1 ? items[0] : undefined);
    setTitle(items[0]?.title?.trim() ?? "");
    setNotes(prefillNotesFromInbox(items));
    setDirectionId("");
    setPartOf("");
    setFollowEntity(Boolean(items.length === 1 && def?.default_bind));
    setSelectedEntityKey(def ? entityKey(def) : "");
    setMarkDone(hasOpenInboxItems(items));
    setSubmitError("");
    setBusy(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, selectionSignature]);

  // Fetch optional task-workspace placement choices only when task-workspace is enabled.
  useEffect(() => {
    if (!open || !items.length || !scope.taskWorkspace) {
      setDirections([]);
      setParentTasks([]);
      return;
    }
    const ac = new AbortController();
    void Promise.all([
      fetchWorkspaceDirections(manager, ac.signal),
      listTasks({ manager, filter: "active", limit: 100, signal: ac.signal })
        .then((res) => (res.notModified ? [] : res.data.tasks))
        .catch(() => [] as TaskSummary[]),
    ]).then(([dirs, active]) => {
      if (ac.signal.aborted) return;
      setDirections(dirs);
      setParentTasks(active);
    });
    return () => ac.abort();
  }, [open, manager, scope.taskWorkspace, items.length]);

  const activeEntity = useMemo(
    () => entities.find((e) => entityKey(e) === selectedEntityKey) ?? defaultEntity,
    [entities, selectedEntityKey, defaultEntity],
  );

  const showPlacement = scope.taskWorkspace && (directions.length > 0 || parentTasks.length > 0);
  const trimmedTitle = title.trim();
  const canSubmit = !busy && trimmedTitle.length > 0 && items.length > 0;

  const submit = async () => {
    if (!canSubmit) return;
    setBusy(true);
    setSubmitError("");
    const selections = items.map((it) => ({ id: it.id, ...(it.version ? { version: it.version } : {}) }));
    try {
      const reply = await createTaskFromInbox(
        {
          items: selections,
          title: trimmedTitle,
          ...(notes.trim() ? { notes: notes.trim() } : {}),
          ...(directionId ? { direction_id: directionId } : {}),
          ...(partOf ? { part_of: partOf } : {}),
          mark_done: openItemsExist ? markDone : false,
          ...(hasEntities && followEntity && activeEntity ? { bind_entity: activeEntity.ref } : {}),
        },
        manager,
      );
      await refreshAfterInboxTaskAction(items, openItemsExist && markDone);
      const taskRoute = { name: "tasks" as const, id: reply.task.id, ...(manager ? { manager } : {}) };
      toast(
        t("inbox-task-link.created_toast", { title: reply.task.title }),
        "ok",
        {
          label: t("inbox-task-link.open_task"),
          run: () => navigate(taskRoute),
        },
      );
      if (reply.undo?.items?.length) {
        const undo = reply.undo;
        toast(
          t("inbox-task-link.filed_done_toast", { count: undo.items.length }),
          "info",
          {
            label: t("lib-inbox-actions.undo"),
            run: () => void undoInboxTaskFilingAction(reply.task.id, undo, manager, items),
          },
        );
      }
      onDone?.();
      onClose();
    } catch (e) {
      setSubmitError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      onClose={() => { if (!busy) onClose(); }}
      title={t("inbox-task-link.create_title")}
      width={480}
      footer={
        <>
          <Button tone="quiet" disabled={busy} onClick={onClose}>{t("common.cancel")}</Button>
          <Button
            tone="primary"
            icon="plus"
            busy={busy}
            disabled={!canSubmit}
            testId="inbox-create-task-submit"
            onClick={() => void submit()}
          >
            {t("inbox-task-link.submit_create")}
          </Button>
        </>
      }
    >
      <form
        className="flex flex-col gap-3"
        data-testid="inbox-create-task-dialog"
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        <InboxDialogSourceBar items={items} testId="inbox-create-source-bar" />

        <label className="flex flex-col gap-1">
          <span className="text-label font-medium text-ink-2">{t("inbox-task-link.field_title")}</span>
          <input
            type="text"
            value={title}
            disabled={busy}
            required
            data-testid="inbox-create-task-title"
            placeholder={t("tasks-core.new_title_placeholder")}
            onChange={(e) => setTitle(e.target.value)}
            className="h-9 w-full rounded-control border border-line bg-field px-3 text-meta text-ink outline-none placeholder:text-ink-3 focus:border-accent"
          />
        </label>

        <label className="flex flex-col gap-1">
          <span className="text-label font-medium text-ink-2">{t("inbox-task-link.field_notes")}</span>
          <textarea
            value={notes}
            disabled={busy}
            rows={4}
            data-testid="inbox-create-task-notes"
            placeholder={t("tasks-core.new_notes_placeholder")}
            onChange={(e) => setNotes(e.target.value)}
            className="w-full resize-y rounded-control border border-line bg-field px-3 py-2 text-meta leading-relaxed text-ink outline-none placeholder:text-ink-3 focus:border-accent"
          />
        </label>

        {showPlacement && (
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2" data-testid="inbox-create-task-placement">
            {directions.length > 0 && (
              <label className="flex flex-col gap-1">
                <span className="text-label font-medium text-ink-2">{t("inbox-task-link.field_direction")}</span>
                <select
                  value={directionId}
                  disabled={busy}
                  data-testid="inbox-create-task-direction"
                  onChange={(e) => setDirectionId(e.target.value)}
                  className="h-9 w-full rounded-control border border-line bg-field px-2.5 text-label text-ink outline-none focus:border-accent"
                >
                  <option value="">{t("inbox-task-link.placement_none")}</option>
                  {directions.map((d) => (
                    <option key={d.id} value={d.id}>{d.label}</option>
                  ))}
                </select>
              </label>
            )}
            {parentTasks.length > 0 && (
              <label className="flex flex-col gap-1">
                <span className="text-label font-medium text-ink-2">{t("inbox-task-link.field_parent")}</span>
                <select
                  value={partOf}
                  disabled={busy}
                  data-testid="inbox-create-task-parent"
                  onChange={(e) => setPartOf(e.target.value)}
                  className="h-9 w-full rounded-control border border-line bg-field px-2.5 text-label text-ink outline-none focus:border-accent"
                >
                  <option value="">{t("inbox-task-link.placement_none")}</option>
                  {parentTasks.map((pt) => (
                    <option key={pt.id} value={pt.id}>{pt.title}</option>
                  ))}
                </select>
              </label>
            )}
          </div>
        )}

        {hasEntities && activeEntity && (
          <div className="flex flex-col gap-2 rounded-control border border-line bg-inset p-2.5" data-testid="inbox-create-entity-section">
            <label className="flex cursor-pointer items-center gap-2 text-label font-medium text-ink">
              <input
                type="checkbox"
                checked={followEntity}
                disabled={busy}
                data-testid="inbox-create-bind-entity"
                onChange={(e) => setFollowEntity(e.target.checked)}
                className="size-3.5 accent-[var(--accent)]"
              />
              <span>{t("inbox-task-link.create_bind_entity")}</span>
            </label>

            {followEntity && (
              <InboxEntityBindingDetails
                entities={entities}
                activeEntity={activeEntity}
                disabled={busy}
                testIdPrefix="inbox-create"
                onSelectEntity={setSelectedEntityKey}
              />
            )}
          </div>
        )}

        {openItemsExist && (
          <label className="flex cursor-pointer items-center gap-2 border-t border-line pt-2.5 text-label text-ink">
            <input
              type="checkbox"
              checked={markDone}
              disabled={busy}
              data-testid="inbox-create-mark-done"
              onChange={(e) => setMarkDone(e.target.checked)}
              className="size-3.5 accent-[var(--accent)]"
            />
            <span>{t("inbox-task-link.mark_done_label")}</span>
          </label>
        )}

        {submitError && (
          <p className="text-label text-red" role="alert" data-testid="inbox-create-error">{submitError}</p>
        )}
      </form>
    </Dialog>
  );
}
