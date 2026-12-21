import { useEffect, useMemo, useState } from "react";
import { t } from "../../i18n";
import { api, errorText } from "../../lib/api";
import { ASSISTANT_SEARCH_FEATURE, leadSnippet, SNIPPET_LEAD, useAssistantSearch } from "../../lib/assistant-search";
import { conversationTitle } from "../../lib/conversations";
import { conversationDeleted, conversationDeletionRevision } from "../../lib/conversation-deleted";
import { conversationPinIds, conversationPinsOrthogonal } from "../../lib/assistant-conversation-pins";
import { applyPinnedOrder, usePinnedOrder } from "../../lib/sidebar-directions";
import { sidebarLeaders } from "../sidebar-persona-order";
import { defaultManager, ownerHeaders, sameManager, useShownManager } from "../../lib/manager-choice";
import { useStore } from "../../lib/store";
import type { AssistantInfo } from "../../lib/types";
import { byTime } from "../../lib/times";
import { storedAgentPath, storedConversationPath } from "../../lib/handoff-memory";
import { itemKey, type InboxItem } from "../../lib/inbox";
import { sessionTargetPath, startTarget, type ConversationChoice } from "../../lib/inbox-handoff";
import { useHandoffAgents } from "./handoff-agents";
import { readItemPage } from "./item-page";

type Unavailable = NonNullable<InboxItem["handoff_unavailable"]>[number];
type Destinations = { offers?: InboxItem["handoff"]; choices: ConversationChoice[]; unavailable: Unavailable[] };

/** The preview only counts live chats. Even a preview with no overflow can have resting destinations. */
export async function readHandoffConversations(item: InboxItem, purpose: "picker" | "send" = "picker"): Promise<Destinations> {
  const detail = await readItemPage(item, purpose);
  if (detail.id !== item.id || (detail.manager && !sameManager(detail.manager, item.manager))) throw new Error(t("inbox-quick.conversation_unavailable"));
  const visible = (c: ConversationChoice) => !conversationDeleted(c.machine_id, c.session_id);
  const unavailable = (detail.handoff_unavailable ?? []).filter(visible).map((c) => ({ ...c, title: conversationTitle(c) }));
  const blocked = new Set(unavailable.map(sessionTargetPath));
  const choices = (detail.handoff?.conversations ?? [])
    .filter((c) => visible(c) && !blocked.has(sessionTargetPath(c)))
    .sort((a, b) => byTime(b.active_at, a.active_at))
    .map((c) => ({ machine_id: c.machine_id, session_id: c.session_id, title: conversationTitle(c) }));
  return { offers: detail.handoff, choices, unavailable };
}

export function unavailableReason(reason: Unavailable["reason"]) {
  switch (reason) {
    case "archived": return t("inbox-quick.archived");
    case "stopped": return t("inbox-quick.stopped");
    case "read_only": return t("inbox-quick.read_only");
    default: return t("inbox-quick.conversation_unavailable");
  }
}

export type PickerChat = ConversationChoice & { pinned: boolean; snippet?: string; disabledReason?: string };

const FIRST = 5;
type Group = "chats" | "agents";

/** Search may explain a match. Only the item's full offers can supply a destination. */
export function useHandoffPicker(item: InboxItem, page: InboxItem | undefined, open: boolean, remembered: string | null) {
  // Opening the destination field reveals a preview. More expands that same group,
  // and Back restores its preview without changing the destination.
  const [panel, setPanel] = useState<{ section: Group; level: "preview" | "all" }>();
  const group = panel?.level === "all" ? panel.section : undefined;
  const [query, setQuery] = useState("");
  const expand = (section: Group, level: "preview" | "all" = "preview") => {
    setPanel({ section, level });
    setQuery("");
  };
  const overflow = (section: Group) => ({
    expanded: section === group,
    expand: () => expand(section, "all"),
  });
  const collapse = () => {
    if (group) expand(group);
    else setPanel(undefined);
  };
  const close = () => {
    setPanel(undefined);
    setQuery("");
  };
  const owner = item.manager || defaultManager();
  const shown = useShownManager();
  const key = itemKey(item);
  const assistant = useStore((s) => s.assistant);
  const searchOn = useStore((s) => s.features.includes(ASSISTANT_SEARCH_FEATURE));
  const revision = useStore(conversationDeletionRevision);
  const [loaded, setLoaded] = useState<Destinations & { key: string; error?: string }>();
  const [other, setOther] = useState<{ owner: string; info?: AssistantInfo; error?: string }>();
  const lastChat = storedConversationPath(remembered);
  const lastAgent = storedAgentPath(remembered);
  useEffect(() => {
    if (!open) close();
    if (!open && !lastChat) {
      setLoaded(undefined);
      return;
    }
    let live = true;
    readHandoffConversations(item).then(
      (result) => { if (live) setLoaded({ key, ...result }); },
      (e) => { if (live) setLoaded({ key, choices: [], unavailable: [], error: errorText(e) }); },
    );
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- itemKey includes the item's manager
  }, [open, key, lastChat]);
  useEffect(() => {
    if (!open || shown === owner) return;
    const ctrl = new AbortController();
    api<AssistantInfo>("/assistant", { headers: ownerHeaders(owner), signal: ctrl.signal }).then(
      (info) => { if (!ctrl.signal.aborted) setOther({ owner, info }); },
      (e) => { if (!ctrl.signal.aborted) setOther({ owner, error: errorText(e) }); },
    );
    return () => ctrl.abort();
  }, [open, owner, shown]);

  const q = group === "chats" ? query.trim().toLowerCase() : "";
  const { answer, searching } = useAssistantSearch(q ? query : "", open && searchOn, owner);
  const data = loaded?.key === key ? loaded : undefined;
  const preview = page?.id === item.id && (!page.manager || sameManager(page.manager, owner)) ? page.handoff : undefined;
  const agents = useHandoffAgents(open || Boolean(lastAgent), owner, data?.offers ?? preview, group === "agents" ? query.trim() : "");
  const info = owner === shown ? assistant : other?.owner === owner ? other.info : undefined;
  const orthogonal = conversationPinsOrthogonal(info);
  const savedOrder = usePinnedOrder(owner, orthogonal);
  const chats = useMemo(() => {
    if (!open) return [];
    // A direction is only a pin on older managers. A manual order cannot restore a removed pin.
    const pins = conversationPinIds(info);
    const order = orthogonal
      ? applyPinnedOrder(pins.map((session_id) => ({ session_id })), savedOrder).map((p) => p.session_id)
      : [...sidebarLeaders(info), ...pins];
    const rank = new Map(order.map((id, i) => [id, i]));
    const matches = new Map(answer?.results.filter((r) => !r.main).map((r) => [JSON.stringify([r.machine_id, r.session_id]), r]));
    const result: PickerChat[] = [];
    const seen = new Set<string>();
    const add = (c: ConversationChoice, reason?: Unavailable["reason"]) => {
      const key = sessionTargetPath(c);
      if (seen.has(key) || conversationDeleted(c.machine_id, c.session_id)) return;
      seen.add(key);
      const pinned = rank.has(c.session_id);
      const match = matches.get(JSON.stringify([c.machine_id, c.session_id]));
      if (q ? !match && !c.title.toLowerCase().includes(q) : reason && !pinned) return;
      const hit = match?.hits[0];
      const snippet = hit && leadSnippet(hit.snippet, hit.ranges, SNIPPET_LEAD.phone).snippet;
      const disabledReason = match?.archived ? unavailableReason("archived") : reason && unavailableReason(reason);
      result.push({ ...c, pinned, snippet, disabledReason });
    };
    data?.choices.forEach((c) => add(c));
    data?.unavailable.forEach(({ reason, ...c }) => add(c, reason));
    return result.sort((a, b) => (rank.get(a.session_id) ?? order.length) - (rank.get(b.session_id) ?? order.length));
  }, [open, data, q, answer, info, orthogonal, savedOrder, revision]);

  const last = lastAgent ? agents.all.find((a) => sessionTargetPath(a.choice) === lastAgent) : undefined;
  const start = startTarget(remembered, last && !last.disabledReason ? [last.choice] : [], data?.choices);
  const unavailable = lastChat && data?.unavailable.find((c) => sessionTargetPath(c) === lastChat);
  const lookupError = remembered !== null && !start.resolved ? t("inbox-quick.conversation_unavailable")
    : lastChat ? data?.error || (unavailable ? unavailableReason(unavailable.reason) : data && start.resolved?.gone && t("inbox-quick.conversation_unavailable"))
    : lastAgent && !agents.loading ? agents.error || (last ? last.disabledReason : t("inbox-quick.agent_unavailable")) : undefined;
  const checking = Boolean((lastChat && !data) || (lastAgent && agents.loading));
  const named = !group ? chats.slice(0, FIRST) : group === "agents" ? [] : q ? chats : chats.slice(FIRST);
  const listed = !group ? agents.matches.slice(0, FIRST) : group === "chats" ? [] : query.trim() ? agents.matches : agents.matches.slice(FIRST);
  const pinError = shown !== owner && other?.owner === owner && other.error;
  const chatNote = data?.error || pinError || (!data || searching ? t("common.loading") : answer?.partial ? t("assistant-history.search_partial") : "");
  const agentNote = agents.error || agents.archiveError || (agents.loading ? t("common.loading") : "");
  let note = group === "agents" ? agentNote : group === "chats" ? chatNote : chatNote || agentNote;
  if (!note && group && !named.length && !listed.length) {
    note = query.trim() ? t("assistant-history.no_results", { query: query.trim() })
      : t(group === "chats" ? "inbox-quick.no_more_conversations" : "inbox-quick.no_more_agents");
  }
  return { panel, expand, close, group, chatOverflow: overflow("chats"), agentOverflow: overflow("agents"), collapse, query, setQuery, note, chatNote, agentNote, named, agents: listed, start, checking, lookupError };
}
