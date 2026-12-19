// One record of the Inbox History tab as a compact row (#23235): an icon tile whose light tint says the type and how it
// went (lib/inbox-history.ts historyTone), the title, a short state word, one line of summary, the time, ›. The whole
// row opens where the record came from; the exact time and the other ways there (the to-do, the session) are in its ⋯
// and right-click menu. A run of one scheduled task's routine successes is one row ("Evening review · all 2 runs done")
// that opens in place. The owner approved this design in the Persona main chat on 2026-12-06.
import { useState, type ReactNode } from "react";
import { t } from "../../i18n";
import { whenExact } from "../../lib/format";
import { historyTone, type HistoryTone } from "../../lib/inbox-history";
import { notificationHeldReasonKey, type UnifiedNotificationItem, type UnifiedNotificationLink } from "../../lib/notifications-timeline";
import { permissionTitle } from "../../lib/permission-title";
import { navigate } from "../../lib/router";
import { Collapse, cx, IconButton, Menu } from "../../ui/atoms";
import { contextMenuProps } from "../../ui/context-menu";
import { Icon, type IconName } from "../../ui/icons";
import type { MenuAt } from "../../ui/menu-model";
import { When } from "../../ui/When";

/** The tile is a light tint of the tone's color with the icon in it (P2 of the 2026-12-06 redesign): a solid fill of
 *  six of them in a list reads as a warning each time, which a record that went fine is not. */
const TILE: Record<HistoryTone, string> = {
  ok: "bg-green-tint text-green",
  failed: "bg-danger-wash text-red",
  notice: "bg-status-needs/10 text-status-needs-ink",
  neutral: "bg-field text-ink-3",
};
const WORD: Record<HistoryTone, string> = { ok: "text-green", failed: "text-red", notice: "text-ink-3", neutral: "text-ink-3" };

export function linkLabel(link: UnifiedNotificationLink): string {
  switch (link.kind) {
    case "conversation":
      return t("notifications.open_conversation");
    case "session":
      return t("notifications.open_session");
    case "todo":
      return t("notifications.open_todo");
    case "request":
      return t("notifications.open_request");
  }
}

export function itemTitle(item: UnifiedNotificationItem): string {
  // A permission card says what it is about in the owner's words, not the tool's name (#23839). Words someone wrote
  // about this very card win: the sentence the hub will send with it (#20160), today the card's own header. The table
  // only stands in for a bare tool name. iPhone orders them the same way (#23884).
  if (item.interactionKind === "permission" && (!item.title?.trim() || item.title.trim() === item.toolName?.trim())) {
    const words = permissionTitle({ toolName: item.toolName, command: item.toolCommand });
    if (words) return words;
  }
  if (item.title) return item.title;
  switch (item.kind) {
    case "interaction":
      return t("notifications.untitled_interaction");
    case "routine_push":
      return t("notifications.untitled_routine");
    default:
      return t("notifications.untitled_notification");
  }
}

function itemIcon(item: UnifiedNotificationItem): IconName {
  switch (item.kind) {
    case "notify_user":
      return "bell";
    case "needs_user":
      return "todo";
    case "interaction":
      switch (item.interactionKind) {
        case "permission": return "shield";
        case "plan": return "list";
        case "elicitation": return "file";
        case "screen": return "monitor";
        default: return "chat";
      }
    case "routine_push":
      return "clock";
  }
}

/** The short word after the title: how a run went, how a card or decision was answered, or that a notice was held. */
export function stateWord(item: UnifiedNotificationItem): string {
  if (item.held) return t("notifications.badge_held");
  if (item.kind === "routine_push") {
    if (item.runStatus === "ok") return t("notifications.routine_run_ok");
    if (item.runStatus === "failed") return t("notifications.routine_run_failed");
    if (item.runStatus === "skipped") return t("notifications.routine_run_skipped");
    return "";
  }
  switch (item.outcomeKind) {
    case "answered":
      return t("notifications.state_answered");
    case "answered_by_assistant":
      return t("notifications.state_answered_by_assistant");
    case "allowed":
    case "declined":
    case "resolved":
    case "expired":
    case "cancelled":
    case "dismissed":
    case "accepted":
    case "done":
    case "rework":
    case "ongoing":
      return t(`notifications.outcome_${item.outcomeKind}`);
    default:
      return "";
  }
}

// Where a card was answered (answered_via, #22663): which device, extension or chat channel.
export function answeredViaText(item: UnifiedNotificationItem): string | undefined {
  const via = item.answeredVia;
  switch (via?.kind) {
    case "device":
      return via.device?.trim() ? t("notifications.answered_on_device", { device: via.device.trim() }) : t("notifications.answered_on_unnamed_device");
    case "extension":
      return t("notifications.answered_by_extension", { extension: via.extension?.trim() || "?" });
    case "channel": {
      const channel = via.channel === "lark" || via.channel === "feishu" ? t("notifications.channel_lark") : via.channel?.trim() || "?";
      return t("notifications.answered_in_channel", { channel });
    }
    case "token":
      return t("notifications.answered_without_device");
    default:
      return undefined;
  }
}

/** The one line after the state word: what the record said and, for an answered card, where the answer was given; a
 *  held notice that said nothing itself explains instead why it did not ring. */
function Summary({ item }: { item: UnifiedNotificationItem }) {
  const heldKey = notificationHeldReasonKey(item.held, item.heldReason);
  const via = answeredViaText(item);
  const words = item.outcomeText || item.summary;
  if (!words && !via && !heldKey) return <span className="min-w-0 flex-1" />;
  return (
    <span className="min-w-0 flex-1 truncate text-label text-ink-3">
      {words}
      {words && via && <span aria-hidden="true">{" · "}</span>}
      {via && <span data-notification-answered-via>{via}</span>}
      {!words && !via && heldKey && <span data-notification-held-reason>{t(`notifications.${heldKey}`)}</span>}
    </span>
  );
}

/** The ways there for the ⋯ and right-click menu: where the record came from, then the other place it names. */
function linkItems(item: UnifiedNotificationItem) {
  return [item.primaryLink, item.secondaryLink]
    .filter((l): l is UnifiedNotificationLink => Boolean(l))
    .map((l, i) => ({ key: `link${i}`, label: linkLabel(l), icon: (l.kind === "todo" ? "todo" : l.kind === "session" ? "agent" : "chat") as IconName, onSelect: () => navigate(l.route) }));
}

const ROW = "flex min-h-11 min-w-0 flex-1 items-center gap-3 py-2 pr-2 outline-none max-sm:min-h-14";

// A wide screen reads a row in one line: title, state word, summary, time, ›. A phone has room for two lines, so it
// keeps the title and the time on the first and puts the state word and the summary on the second, which makes the
// row about 56 px, as the approved design draws it (#23839); the tile and the › stay beside both lines. The two line
// wrappers are `contents` on a wide screen, where their words are the row's own items again, and `sm:order-last`
// moves the time back behind the summary there.
const LINES = "flex min-w-0 flex-1 flex-col gap-y-0.5 sm:contents";
const LINE = "flex min-w-0 items-baseline gap-2 sm:contents";
const TITLE = "min-w-0 shrink truncate text-meta text-ink max-sm:flex-1 sm:max-w-[46%]";
const TIME = "shrink-0 text-submeta tabular-nums text-ink-3 sm:order-last";
const CHEVRON = "shrink-0 text-ink-3 sm:order-last";

/** The row's shell: the whole row opens what the record says (the details panel), and carries its menu. */
function RowFrame({ item, tone, focused, selected, indent, onOpen, children }: { item: UnifiedNotificationItem; tone: HistoryTone; focused: boolean; selected?: boolean; indent?: boolean; onOpen: (item: UnifiedNotificationItem) => void; children: ReactNode }) {
  const [menu, setMenu] = useState<MenuAt | null>(null);
  const items = linkItems(item);
  return (
    <div
      data-notification-row={item.id}
      data-notification-kind={item.kind}
      data-notification-tone={tone}
      data-notification-focused={focused || undefined}
      data-notification-selected={selected || undefined}
      tabIndex={focused ? -1 : undefined}
      className={cx(
        "group/row relative flex min-w-0 items-center transition-colors duration-150",
        // the row whose details are on show stays marked while the panel is open (as the Inbox list marks its open item)
        selected ? "bg-accent/10" : "hover:bg-hover/40",
        indent && !selected && "bg-inset",
        focused && "ring-2 ring-accent ring-inset",
      )}
      {...(items.length ? contextMenuProps((at) => setMenu(at)) : {})}
    >
      <button
        type="button"
        data-notification-open
        data-history-row-button
        aria-current={selected ? "true" : undefined}
        onClick={() => onOpen(item)}
        className={cx(ROW, indent ? "pl-13" : "pl-3", "text-left focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset")}
      >
        {children}
        <Icon name="chevronRight" size={14} className={CHEVRON} />
      </button>
      {items.length > 0 && (
        <IconButton
          icon="more"
          label={t("notifications.more_actions")}
          size={24}
          iconSize={14}
          onClick={(e) => setMenu({ anchor: e.currentTarget })}
          className="mr-2 opacity-0 group-focus-within/row:opacity-100 group-hover/row:opacity-100 max-sm:opacity-100"
        />
      )}
      {menu && (
        <Menu
          anchor={menu.anchor ?? null}
          point={menu.point}
          onClose={() => setMenu(null)}
          width={208}
          header={whenExact(item.at)}
          headerAsWritten
          items={items}
        />
      )}
    </div>
  );
}

export function Tile({ tone, icon }: { tone: HistoryTone; icon: IconName }) {
  return (
    <span aria-hidden className={cx("flex size-7 shrink-0 items-center justify-center rounded-control", TILE[tone])}>
      <Icon name={icon} size={14} stroke={2} />
    </span>
  );
}

/** The title, the state word and the summary of one record, in the row's two lines. */
function RowWords({ item, tone, showTime, indent }: { item: UnifiedNotificationItem; tone: HistoryTone; showTime: boolean; indent?: boolean }) {
  const word = stateWord(item);
  return (
    <span className={LINES}>
      <span className={LINE}>
        <span className={cx(TITLE, indent ? "font-normal" : "font-medium")}>{itemTitle(item)}</span>
        {showTime && <When at={item.at} className={TIME} />}
      </span>
      <span className={LINE}>
        {word && (
          <span data-notification-state className={cx("shrink-0 text-label", WORD[tone])}>
            {word}
          </span>
        )}
        <Summary item={item} />
      </span>
    </span>
  );
}

/** One record. `showTime`: today's rows say how long ago; an earlier day's sit under its date heading and keep the
 *  exact time for the menu (P1 of the 2026-12-06 redesign). */
export function HistoryRow({ item, focused, selected, showTime, indent, onOpen }: { item: UnifiedNotificationItem; focused: boolean; selected?: boolean; showTime: boolean; indent?: boolean; onOpen: (item: UnifiedNotificationItem) => void }) {
  const tone = historyTone(item);
  return (
    <RowFrame item={item} tone={tone} focused={focused} selected={selected} indent={indent} onOpen={onOpen}>
      {!indent && <Tile tone={tone} icon={itemIcon(item)} />}
      <RowWords item={item} tone={tone} showTime={showTime} indent={indent} />
    </RowFrame>
  );
}

/** A run of one scheduled task's routine successes (newest first): one row that opens in place onto each run. */
export function HistoryRunRow({ id, items, focus, selected, showTime, defaultOpen, onOpen }: { id: string; items: UnifiedNotificationItem[]; focus?: string; selected?: string; showTime: boolean; defaultOpen: boolean; onOpen: (item: UnifiedNotificationItem) => void }) {
  const [open, setOpen] = useState(defaultOpen);
  const first = items[0];
  const panel = `${id}-runs`;
  return (
    <div data-notification-run={id}>
      <button
        type="button"
        data-history-row-button
        aria-expanded={open}
        aria-controls={panel}
        onClick={() => setOpen((o) => !o)}
        className={cx(ROW, "w-full pl-3 text-left transition-colors duration-150 hover:bg-hover/40 focus-visible:ring-2 focus-visible:ring-accent focus-visible:ring-inset")}
      >
        <Tile tone="ok" icon="layers" />
        <span className={LINES}>
          <span className={LINE}>
            {/* the scheduled task's own name, not what one of its runs said: the runs under it say that */}
            <span className={cx(TITLE, "font-medium")}>{first.sourceLabel?.trim() || itemTitle(first)}</span>
            {showTime && <When at={first.at} className={TIME} />}
          </span>
          <span className={LINE}>
            <span data-notification-state className="shrink-0 text-label text-green">
              {t("notifications.run_all_done", { count: items.length })}
            </span>
            <span className="min-w-0 flex-1" />
          </span>
        </span>
        <Icon name="chevron" size={14} className={cx(CHEVRON, "transition-transform duration-150", open && "rotate-180")} />
      </button>
      <Collapse open={open} lazy>
        <div id={panel} className="divide-y divide-line border-t border-line">
          {items.map((item) => (
            <HistoryRow key={item.id} item={item} focused={item.id === focus} selected={item.id === selected} showTime={showTime} indent onOpen={onOpen} />
          ))}
        </div>
      </Collapse>
    </div>
  );
}
