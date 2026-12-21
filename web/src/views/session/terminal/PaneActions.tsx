// Pane operations belong to the open terminal, while session menus describe the conversation (#10239).
import { useMemo, useRef, useState, useSyncExternalStore } from "react";
import { t } from "../../../i18n";
import { errorText } from "../../../lib/api";
import { paneHost } from "../../../lib/agent-groups";
import { hostAbilitiesVersion, subscribeHostAbilities } from "../../../lib/host-abilities";
import { defaultNodeDeps, nodeActions, sessionNode, type MenuNode } from "../../../lib/node-actions";
import { getSession, refresh, useStore } from "../../../lib/store";
import { isPaneAddress } from "../../../lib/terminals";
import { usePublicUIPlacements } from "../../../lib/ui-placements-client";
import { NARROW, useMedia } from "../../../lib/viewport";
import { IconButton, Menu, toast, type MenuItem } from "../../../ui/atoms";
import { projectTerminalActions, TERMINAL_PANE_ACTIONS } from "../../terminal/terminal-actions-placements";

export function PaneActions({
  mid,
  sid,
  fullSupported,
  onSplit,
  compact,
  extraItems,
  omit,
  onButton,
}: {
  mid: string;
  sid: string;
  fullSupported: boolean;
  onSplit: () => void;
  /** Compact standalone header: fold split actions into the overflow menu instead of showing extra toolbar buttons. */
  compact?: boolean;
  /** Additional menu items placed at the top of the overflow menu in compact mode. */
  extraItems?: MenuItem[];
  /** The pane's own items left out, by key (the Terminal page's "Close tab" stands for "Close this pane" on a tab of
   *  one pane). */
  omit?: readonly string[];
  /** Called with the overflow trigger element when opened (so a submenu action like Settings can anchor a popover). */
  onButton?: (el: HTMLElement) => void;
}) {
  const session = useStore((s) => getSession(mid, sid) ?? (isPaneAddress(sid) ? s.sessions[mid]?.find((row) => row.pane_id === sid.slice(5)) : undefined));
  const online = useStore((s) => s.machines.find((m) => m.id === mid)?.online !== false);
  const publicPlacements = usePublicUIPlacements();
  const narrow = useMedia(NARROW);
  const paneActionsVis = useMemo(
    () => projectTerminalActions(publicPlacements, narrow ? "compact" : "regular").visibility[TERMINAL_PANE_ACTIONS],
    [publicPlacements, narrow],
  );
  // the items follow what the host can do (#17053): drawn again when the computer reports new abilities
  useSyncExternalStore(subscribeHostAbilities, hostAbilitiesVersion);
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const [busy, setBusy] = useState(false);
  const pending = useRef(false);
  const deps = useMemo(() => defaultNodeDeps(() => void refresh().catch(() => {})), []);
  const node: MenuNode = session
    ? sessionNode(session, online, { sessionOnly: false, host: session.space_kind || paneHost(session.pane_id) })
    : { kind: "pane", mid, online, paneId: isPaneAddress(sid) ? sid.slice(5) : undefined, host: paneHost(sid.slice(5)) };
  const items = node.paneId ? nodeActions(node, deps) : [];
  const split = items.find((it) => it.key === "node-split");
  const runSplit = async (it: MenuItem) => {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    try {
      await it.onSelect();
      onSplit();
    } finally {
      pending.current = false;
      setBusy(false);
    }
  };
  const splits = fullSupported && split
    ? (split.children as MenuItem[]).map((it) => ({ ...it, disabled: busy, onSelect: () => runSplit(it) }))
    : [];
  const more = items.filter((it) => (it.key === "node-close-pane" || it.key === "node-copy-id") && !omit?.includes(it.key)).map((it) => ({
    ...it, divider: false, ...(it.key === "node-close-pane" ? { label: t("session-terminalpanel.close_this_pane") } : {}),
  }));
  const paneMenuItems: MenuItem[] = paneActionsVis === "hidden" ? [] : [
    ...(splits.length && split ? [{ ...split, divider: false, disabled: busy, children: splits }] : []),
    ...more,
  ];
  const combinedItems: MenuItem[] = extraItems?.length
    ? [
        ...extraItems,
        ...(paneMenuItems.length ? [{ ...paneMenuItems[0]!, divider: true }, ...paneMenuItems.slice(1)] : []),
      ]
    : paneMenuItems;
  const showInlineSplits = paneActionsVis !== "hidden" && (!compact || paneActionsVis === "pinned");
  if ((!node.paneId || paneActionsVis === "hidden") && !combinedItems.length) return null;

  return <>
    {showInlineSplits && splits.map((it, i) => (
      <span key={it.key} data-ui-placement={TERMINAL_PANE_ACTIONS} className="inline-flex shrink-0 items-center">
        {/* projected core/terminal.pane-actions split trigger */}
        <IconButton icon={i === 0 ? "sidebar" : "layers"} label={it.label} disabled={busy} onClick={() => void Promise.resolve(it.onSelect()).catch((e) => toast(errorText(e), "error"))} />
      </span>
    ))}
    {combinedItems.length > 0 && (
      <span data-ui-placement={paneActionsVis !== "hidden" ? TERMINAL_PANE_ACTIONS : undefined} className="inline-flex shrink-0 items-center">
        {/* projected core/terminal.pane-actions and terminal overflow menu trigger */}
        <IconButton icon="more" label={t("session-terminalpanel.pane_actions")} active={Boolean(anchor)} disabled={busy}
          onClick={(e) => {
            e.currentTarget.focus();
            onButton?.(e.currentTarget);
            setAnchor(anchor ? null : e.currentTarget);
          }}
          onKeyDown={(e) => {
            if (anchor || !["Enter", " ", "ArrowDown"].includes(e.key)) return;
            e.preventDefault();
            e.currentTarget.focus();
            onButton?.(e.currentTarget);
            setAnchor(e.currentTarget);
          }} />
      </span>
    )}
    {anchor && (
      // dropdown menu for projected terminal and pane actions
      <Menu anchor={anchor} align="right" focusScoped onClose={() => setAnchor(null)} items={combinedItems} />
    )}
  </>;
}
