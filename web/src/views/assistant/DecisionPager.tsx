import { useEffect, useLayoutEffect, useMemo, useRef, type MutableRefObject, type RefObject } from "react";
import { createPortal } from "react-dom";
import { t } from "../../i18n";
import { blockedDecisionSkip, decisionSource } from "../../lib/decision-details";
import { decisionCards, type DecisionCard } from "../../lib/decision-pager";
import { permissionContext } from "../../lib/permission-context";
import type { Interaction, Item } from "../../lib/types";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { InteractionCard } from "../chat/Interactions";
import { focusOpenedPermission } from "../chat/permission-action-keys";
import { DecisionCardContext } from "../chat/decision-card";
import { useDecisionPager, type Pager } from "./decision-dock";
import { watchDecisionScroll, type DecisionScroll } from "./decision-scroll";

export function DecisionPager({ pager, id, openSource, items = [], inCall = false, conversation, panelRef, onCollapse = pager.collapse }: {
  pager: Pager; id: string; inCall?: boolean; items?: readonly Item[]; conversation?: string; openSource: (card: DecisionCard, target?: string) => void;
  panelRef?: RefObject<HTMLElement | null>; onCollapse?: () => void;
}) {
  const start = useRef<{ x: number; y: number; id: number } | null>(null);
  // Keep keyboard navigation on a permission the user explicitly paged to.
  // A new request arriving or replacing an answered one must not take focus.
  const paging = useRef(false);
  const body = useRef<HTMLDivElement>(null);
  const permissionId = pager.card?.interaction.kind === "permission" ? pager.card.interaction.id : undefined;
  useLayoutEffect(() => {
    const requested = paging.current;
    paging.current = false;
    if (!requested || !permissionId || window.personaDesktop || !body.current || document.activeElement !== document.body) return;
    return focusOpenedPermission(body.current, document.body, card => card.closest<HTMLElement>("[data-card]")?.dataset.card === permissionId);
  }, [pager.at, pager.key, permissionId]);
  const card = pager.card;
  if (!card) return null;
  const task = card.taskTitle !== undefined;
  const ix = card.interaction;
  const otherConversation = Boolean(conversation && ix.session_id && ix.session_id !== conversation);
  const local = !task && conversation && ix.session_id === conversation && !ix.folded_under && !ix.folded_side;
  const permCtx = local && ix.kind === "permission" ? permissionContext(ix, items) : undefined;
  const target = !local ? undefined
    : ix.kind === "permission" ? permCtx?.sourceItemId
    : decisionSource(ix, items, false);
  const blocked = blockedDecisionSkip(card.interaction);
  const skipHint = blocked && blocked !== "permission" ? t(`chat-interactions.decision_skip_${blocked}`) : undefined;
  const viewSource = (task || target || otherConversation) ? () => openSource(card, target) : undefined;
  const navigation = viewSource && <button type="button" onClick={viewSource} className="touch-hit hover:text-ink">{t("chat-interactions.decision_view_source")}</button>;
  const collapseAction = !inCall ? onCollapse : undefined;
  // where the card stands in the run, in its header (#23279): one chip, its arrows paging as a sideways swipe does
  const position = pager.count > 1 ? (
    <span data-decision-pages onClickCapture={(event) => {
      // Observe explicit page button activation, including native keyboard clicks.
      // The pager remains the sole owner of changing the page.
      paging.current = event.target instanceof Element && !!event.target.closest("button:enabled");
    }} className="flex shrink-0 items-center rounded-full bg-inset text-submeta font-medium whitespace-nowrap text-ink-2 tabular-nums shadow-hairline">
      <button type="button" aria-label={t("assistant-tasks.previous_decision")} disabled={pager.at === 0} onClick={() => pager.go(pager.at - 1)}
        className="touch-hit flex size-6 items-center justify-center rounded-full enabled:hover:text-ink disabled:opacity-35">
        <Icon name="chevronLeft" size={12} stroke={2.2} />
      </button>
      <span data-decision-position aria-live="polite">{pager.at + 1} / {pager.count}</span>
      <button type="button" aria-label={t("assistant-tasks.next_decision")} disabled={pager.at === pager.count - 1} onClick={() => pager.go(pager.at + 1)}
        className="touch-hit flex size-6 items-center justify-center rounded-full enabled:hover:text-ink disabled:opacity-35">
        <Icon name="chevronRight" size={12} stroke={2.2} />
      </button>
    </span>
  ) : undefined;
  return (
    <section ref={panelRef} id={id} aria-label={t("assistant-tasks.to_decide")} data-decision-pager data-decision-swipe={pager.count > 1 || undefined}
      className="flex min-h-0 shrink touch-pan-y flex-col gap-1"
      onTouchStart={(event) => {
        start.current = null;
        if (event.touches.length !== 1 || (event.target instanceof HTMLElement && event.target.closest("input,textarea,select,[contenteditable]"))) return;
        const touch = event.touches[0];
        start.current = { x: touch.clientX, y: touch.clientY, id: touch.identifier };
      }}
      onTouchCancel={() => { start.current = null; }}
      onTouchEnd={(event) => {
        const before = start.current;
        start.current = null;
        if (!before) return;
        const touch = Array.from(event.changedTouches).find(({ identifier }) => identifier === before.id);
        if (!touch) return;
        const x = touch.clientX - before.x;
        const y = touch.clientY - before.y;
        if (Math.abs(x) >= 48 && Math.abs(x) > 2 * Math.abs(y)) pager.go(pager.at + (x < 0 ? 1 : -1));
      }}>
      <div ref={body} className="min-h-0 shrink overflow-y-auto overscroll-contain p-1" data-scroll-box>
        <DecisionCardContext.Provider key={pager.key} value={{ interaction: card.interaction, task, drafts: pager.drafts, editor: pager.editor, edit: pager.edit, navigation, viewSource, position, source: card.taskTitle, permissionContext: permCtx, onCollapse: collapseAction, skipHint }}>
          <InteractionCard ix={card.interaction} />
        </DecisionCardContext.Provider>
      </div>
    </section>
  );
}

export function DecisionEntry({ pager, expanded, controls, capsule, onToggle }: {
  pager: Pager; expanded: boolean; controls: string; capsule: string; onToggle: () => void;
}) {
  if (!pager.count) return null;
  return (
    <button type="button" data-decision-entry aria-expanded={expanded} aria-controls={expanded ? controls : undefined} onClick={onToggle}
      className={cx(capsule, "gap-2 font-medium", expanded ? "bg-surface text-ink shadow-btn" : "bg-field text-ink hover:bg-hover")}>
      <Icon name="hand" size={14} className="text-status-needs-ink" />
      <span>{t("assistant-tasks.to_decide")}</span>
      <span className="tabular-nums">{pager.count}</span>
      {pager.arrived > 0 && <span className="tabular-nums">+{pager.arrived}</span>}
    </button>
  );
}

/** Lazily loaded wrapper keeps the pager off the first screen when no decisions wait, without remounting the trays or capsules. */
export function DecisionDock({ turnAsks, taskDecisions, focusDecision, clearTray, decisionId, turnItems, conversation, openDecisionSource, inCall, sourceOpen, trayOpen, capsule, revealRef, entrySlot, onShownChange, decisionScroll, ownEntry = true }: {
  turnAsks: readonly Interaction[];
  taskDecisions: readonly DecisionCard[];
  focusDecision?: string;
  clearTray: () => void;
  decisionId: string;
  turnItems?: readonly Item[];
  conversation: string;
  openDecisionSource: (card: DecisionCard, target?: string) => void;
  inCall: boolean;
  sourceOpen: boolean;
  trayOpen: boolean;
  capsule: string;
  revealRef: MutableRefObject<((id: string) => boolean) | null>;
  entrySlot?: HTMLElement | null;
  /** Whether the pager draws a capsule of its own (#24698). False in the main conversation, where Needs you counts
   *  these cards and is the one urgent entry: a folded card comes back from its row there. Other conversations keep
   *  it, since their Needs you entry does not count them. */
  ownEntry?: boolean;
  onShownChange?: (shown: boolean) => void;
  decisionScroll?: RefObject<DecisionScroll | null>;
}) {
  const cards = useMemo(() => decisionCards(turnAsks, taskDecisions), [turnAsks, taskDecisions]);
  const pager = useDecisionPager(cards, focusDecision, clearTray);
  const panel = useRef<HTMLElement>(null);
  useEffect(() => {
    revealRef.current = pager.reveal;
    return () => { revealRef.current = null; };
  }, [pager.reveal, revealRef]);
  const showPager = !sourceOpen && pager.count > 0 && (inCall || (!trayOpen && !pager.collapsed));
  const { collapsed, collapseForScroll, open } = pager;
  useLayoutEffect(() => {
    if (!decisionScroll || (!showPager && collapsed !== "scroll")) return;
    // A new open or fold starts with no outstanding gesture. Layout and scroll events from the prior frame cannot
    // undo it. When following, ChatView's existing resize observer pins the new viewport before paint.
    decisionScroll.current = watchDecisionScroll(
      () => {
        if (panel.current && !panel.current.contains(document.activeElement)) collapseForScroll();
      },
      () => {
        if (collapsed !== "scroll") return false;
        open();
        return true;
      },
    );
    return () => { decisionScroll.current = null; };
  }, [decisionScroll, showPager, collapsed, collapseForScroll, open]);
  useLayoutEffect(() => {
    onShownChange?.(showPager);
  }, [onShownChange, showPager]);
  useEffect(() => () => onShownChange?.(false), [onShownChange]);
  const collapse = () => {
    if (panel.current?.contains(document.activeElement)) {
      entrySlot?.querySelector<HTMLButtonElement>(ownEntry ? "[data-decision-entry]" : '[data-tray-entry="needs"]')?.focus({ preventScroll: true });
    }
    pager.collapse();
  };
  const decisionPanel = showPager && (
    <DecisionPager pager={pager} id={decisionId} items={turnItems} conversation={conversation} panelRef={panel} onCollapse={collapse} openSource={(card, target) => {
      const otherConversation = Boolean(card.interaction.session_id && card.interaction.session_id !== conversation);
      if (card.taskTitle === undefined && !otherConversation && !inCall) pager.collapse();
      openDecisionSource(card, target);
    }} inCall={inCall} />
  );
  if (inCall) return decisionPanel;
  const entry = ownEntry && entrySlot && pager.count > 0
    ? createPortal(
      <DecisionEntry pager={pager} expanded={showPager} controls={decisionId} capsule={capsule} onToggle={() => {
        if (showPager) pager.collapse();
        else { clearTray(); pager.open(); }
      }} />,
      entrySlot,
    )
    : null;
  return <>{decisionPanel}{entry}</>;
}
