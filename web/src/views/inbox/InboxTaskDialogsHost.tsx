// Lazy-loaded hosts and imperative openers for Inbox -> Task dialogs (#22810 P4-20d).
// Both dialogs load on demand via `lazyDialog` so FIRST_SCREEN_BUDGET stays untouched.
import { useSyncExternalStore } from "react";
import { t } from "../../i18n";
import type { InboxItem, InboxLinkedTask } from "../../lib/inbox";
import type { MenuItem } from "../../ui/atoms";
import { lazyDialog } from "../LazyOverlay";

const InboxLinkTaskDialog = lazyDialog(() =>
  import("./InboxLinkTaskDialog").then((m) => m.InboxLinkTaskDialog),
);
const InboxCreateTaskDialog = lazyDialog(() =>
  import("./InboxCreateTaskDialog").then((m) => m.InboxCreateTaskDialog),
);

type Opening =
  | { kind: "link"; items: InboxItem[]; done?: () => void }
  | {
      kind: "rebind";
      item: InboxItem;
      fromTask: InboxLinkedTask;
      manager?: string;
      done?: () => void;
      onRefresh?: () => void | Promise<void>;
    }
  | { kind: "create"; items: InboxItem[]; done?: () => void };

let opening: Opening | null = null;
const listeners = new Set<() => void>();
const emit = () => listeners.forEach((l) => l());
const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
};
const snapshot = () => opening;

export function openLinkTaskDialog(items: InboxItem[], done?: () => void): void {
  if (!items.length) return;
  opening = { kind: "link", items, done };
  emit();
}

export interface RebindTaskDialogOptions {
  manager?: string;
  done?: () => void;
  onRefresh?: () => void | Promise<void>;
}

export function openRebindTaskDialog(
  item: InboxItem,
  fromTask: InboxLinkedTask,
  options?: RebindTaskDialogOptions,
): void {
  opening = {
    kind: "rebind",
    item,
    fromTask,
    manager: options?.manager,
    done: options?.done,
    onRefresh: options?.onRefresh,
  };
  emit();
}

export function openCreateTaskDialog(items: InboxItem[], done?: () => void): void {
  if (!items.length) return;
  opening = { kind: "create", items, done };
  emit();
}

export function closeInboxTaskDialogs(): void {
  if (!opening) return;
  opening = null;
  emit();
}

export function preloadInboxTaskDialogs(): void {
  void InboxLinkTaskDialog.preload();
  void InboxCreateTaskDialog.preload();
}

/** Menu items for the "Link task ⌄" dropdown and row/bulk menus. */
export function taskActionMenu(items: InboxItem[], onDone?: () => void): MenuItem[] {
  return [
    {
      key: "link-existing",
      label: t("inbox-task-link.menu_link_existing"),
      icon: "link",
      onSelect: () => openLinkTaskDialog(items, onDone),
    },
    {
      key: "create-new",
      label: t("inbox-task-link.menu_create_task"),
      icon: "plus",
      onSelect: () => openCreateTaskDialog(items, onDone),
    },
  ];
}

/** Mounted once on the Inbox page (and in isolated tests) to render lazy Task-linking dialogs. */
export function InboxTaskDialogsHost() {
  const current = useSyncExternalStore(subscribe, snapshot, snapshot);
  const linkItems = current?.kind === "link" ? current.items : current?.kind === "rebind" ? [current.item] : [];
  const createItems = current?.kind === "create" ? current.items : [];
  return (
    <>
      <InboxLinkTaskDialog
        open={current?.kind === "link" || current?.kind === "rebind"}
        items={linkItems}
        rebindFrom={current?.kind === "rebind" ? current.fromTask : undefined}
        managerOverride={current?.kind === "rebind" ? current.manager : undefined}
        onRefresh={current?.kind === "rebind" ? current.onRefresh : undefined}
        onDone={current?.kind === "link" || current?.kind === "rebind" ? current.done : undefined}
        onClose={closeInboxTaskDialogs}
      />
      <InboxCreateTaskDialog
        open={current?.kind === "create"}
        items={createItems}
        onDone={current?.kind === "create" ? current.done : undefined}
        onClose={closeInboxTaskDialogs}
      />
    </>
  );
}
