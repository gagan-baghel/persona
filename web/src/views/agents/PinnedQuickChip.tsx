// The pinned Agents a press away (the owner, 2026-12-02): they are the most used, and their Pinned group sits at the
// list's top, often scrolled out of sight. An icon button on the Agents title row, "📌 N" as the ⋯ and + beside it (a
// dot in its corner while one of them needs you; "Pinned" is its name for the tooltip and screen readers), opens a menu
// of them in pin order: each one's state, title and when it last moved; choosing one opens its chat. It reads the same pins and sessions as the list, so the complete and the
// paged lists both have it; loaded off the first screen, and nothing pinned draws nothing. Every pin is in it: the store's
// rows are the paged list's, newest first, so a pinned Agent quiet for a while was not among them (the owner, 2026-12-04:
// three pinned, two shown); the complete list the block reads comes first.
import { useMemo } from "react";
import { t } from "../../i18n";
import { activityOf, sessionTitle, shortTime } from "../../lib/format";
import { agentKey, pinnedSessions } from "../../lib/pins";
import { navigate, useRoute } from "../../lib/router";
import { holdSidebarScroll } from "../../lib/sidebar-api";
import { useAgentSessions, useFullAgentSessions } from "../../lib/sessions";
import { useStore } from "../../lib/store";
import type { Session } from "../../lib/types";
import { rowKey, useActiveKey } from "../SidebarParts";
import { cx, Menu, useMenu, type MenuItem } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

export default function PinnedQuickChip({ onNavigate, sessions: complete, className, countClassName, placementId }: { onNavigate?: () => void; /** The complete list, where the block reads it: rows the store's paged ones may lack. */ sessions?: Session[]; /** The title row's icon button and its count (Sidebar.tsx PIN_BUTTON, TITLE_COUNT). */ className?: string; countClassName?: string; placementId?: string }) {
  const own = useAgentSessions();
  const sessions = useMemo(() => {
    if (!complete) return own;
    const listed = new Set(complete.map(agentKey));
    return [...complete, ...own.filter((s) => !listed.has(agentKey(s)))];
  }, [complete, own]);
  const pins = useStore((s) => s.pins);
  const pinned = useMemo(() => (pins ? pinnedSessions(sessions, pins) : []), [sessions, pins]);
  const menu = useMenu();
  useFullAgentSessions(Boolean(complete && menu.anchor));
  // the one on screen is marked, as the list marks its row (a tab's address resolves to its pane, useActiveKey)
  const activeKey = useActiveKey(useRoute());
  if (!pinned.length) return null;
  const label = t("sidebar.pinned_section");
  const needs = pinned.some((s) => activityOf(s) === "needs_you");
  const items: MenuItem[] = pinned.map((s) => ({
    key: agentKey(s),
    label: sessionTitle(s),
    state: activityOf(s),
    hint: s.updated_at ? shortTime(s.updated_at) : undefined,
    current: rowKey(s) === activeKey,
    onSelect: () => {
      // the list stays where the reader left it: no jump up to the Pinned group
      holdSidebarScroll(`s:${agentKey(s)}`);
      navigate({ name: "session", mid: s.machine_id, sid: s.session_id });
      onNavigate?.();
    },
  }));
  return (
    <>
      <button
        type="button"
        data-pinned-quick
        data-ui-placement={placementId}
        aria-haspopup="menu"
        aria-expanded={Boolean(menu.anchor)}
        aria-label={`${label} ${pinned.length}`}
        title={label}
        onClick={menu.open}
        className={cx(className, "text-ink-3", menu.anchor && "bg-hover")}
      >
        <span className="relative shrink-0">
          <Icon name="pin" size={12} stroke={2} />
          {needs && <span aria-hidden data-pinned-quick-needs className="absolute -top-0.5 -right-0.5 size-1.5 rounded-full bg-attention ring-1 ring-canvas" />}
        </span>
        <span className={countClassName}>{pinned.length}</span>
      </button>
      {menu.anchor && <Menu anchor={menu.anchor} onClose={menu.close} align="right" width={320} header={label} items={items} />}
    </>
  );
}
