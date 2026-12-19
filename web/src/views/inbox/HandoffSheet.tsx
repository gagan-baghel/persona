import { useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { t } from "../../i18n";
import { useCloseOnBack } from "../../lib/back-close";
import type { HandOffTarget } from "../../lib/inbox-handoff";
import { cx, IconButton } from "../../ui/atoms";
import { useEscapeClose, useModalFocus } from "../../ui/overlay";
import { Segmented } from "../assistant/parts";
import { HandoffSearch } from "./HandoffSearch";
import type { useHandoffPicker } from "./handoff-conversations";

type Picker = ReturnType<typeof useHandoffPicker>;
type Group = NonNullable<Picker["group"]>;

/** The same controlled destination field feeds the menu and the inline dialog.
 *  Desktop shows both groups. The sheet reveals one group at a time. */
export function destinationField(picker: Picker, phone: boolean, target?: HandOffTarget) {
  const group = picker.panel?.section ?? (target?.kind === "agent" ? "agents" : "chats");
  const visible = picker.group ?? (phone ? group : undefined);
  return {
    picker, group,
    chats: visible !== "agents",
    agents: visible !== "chats",
    note: !phone || picker.group ? picker.note : group === "chats" ? picker.chatNote : picker.agentNote,

  };
}

/** The surrounding form owns all rows and actions, including New Agent. */
export function HandoffSheet({ field, onClose, children }: {
  field: ReturnType<typeof destinationField>;
  onClose: () => void;
  children: React.ReactNode;
}) {
  const { picker, group, note } = field;
  const full = Boolean(picker.group);
  const panel = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const [step, setStep] = useState(0);
  const back = () => full ? picker.collapse() : onClose();
  // Keep just one history entry so picking from search also dismisses the sheet in one step.
  useCloseOnBack(true, () => {
    if (full) setStep((s) => s + 1);
    back();
  }, true, step);
  useEscapeClose(true, back);
  useModalFocus(panel);
  const wasFull = useRef(full);
  useLayoutEffect(() => {
    if (wasFull.current && !full) list.current?.querySelector<HTMLButtonElement>('button[aria-expanded="false"]')?.focus();
    wasFull.current = full;
  }, [full]);
  useLayoutEffect(() => {
    if (list.current && (full || !list.current.contains(document.activeElement))) list.current.scrollTop = 0;
  }, [full, group, picker.query]);

  const label = t("inbox-quick.choose_target");
  return createPortal(
    <div className="fixed inset-x-0 top-(--kb-top) z-50 flex h-(--kb-h) items-end overflow-hidden bg-black/25 dark:bg-black/45"
      onMouseDown={(e) => {
        if (e.target !== e.currentTarget) return;
        e.preventDefault();
        onClose();
      }}>
      <div ref={panel} role="dialog" aria-modal="true" aria-label={label} tabIndex={-1} data-handoff-sheet={full ? "full" : "half"}
        className={cx("flex w-full flex-col overflow-hidden bg-surface pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)] pr-[env(safe-area-inset-right)] shadow-overlay outline-none",
          full ? "h-full pt-[env(safe-area-inset-top)]" : "h-1/2 min-h-[min(100%,var(--container-3xs))] rounded-t-card motion-safe:starting:translate-y-full motion-safe:transition-transform motion-safe:duration-300 motion-safe:ease-(--ease-out-strong)")}>
        <div className="flex shrink-0 items-center gap-2 border-b border-line px-2 py-1">
          <div className="min-w-0 flex-1 [&_button]:min-h-11 [&_button]:min-w-11 [&_label]:min-h-11">
            {full ? <HandoffSearch picker={picker} /> :
              <Segmented<Group> label={label} value={group} onChange={picker.expand}
                options={[{ v: "chats", label: t("inbox-quick.chats") }, { v: "agents", label: t("inbox-quick.agent") }]} />}
          </div>
          <IconButton icon="x" label={t("ui-atoms.close")} onClick={onClose} className="min-h-11 min-w-11" />
        </div>
        <div ref={list} className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-2">
          {children}
          {note && <p role="status" className="wrap-anywhere px-3 py-2 text-meta text-ink-2">{note}</p>}
        </div>
      </div>
    </div>,
    document.body,
  );
}
