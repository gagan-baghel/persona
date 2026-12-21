// On-demand, manager-scoped lookup of real previous main chats for the main Assistant chat's Context menu (#30048).
// Uses GET /assistant?archived=1 metadata only and never auto-reads previous transcripts.
import { useEffect, useMemo, useState, useSyncExternalStore } from "react";
import { api, credentialOwner, subscribeCredentialOwner } from "./api";
import { availableConversation, conversationDeletionRevision, conversationDeletionScope } from "./conversation-deleted";
import { conversationPage } from "./conversation-page";
import { ago, sessionTitle } from "./format";
import { MANAGER_HEADER, shownManager } from "./manager-choice";
import { navigate, type Route } from "./router";
import { useStore } from "./store";
import type { AssistantInfo, FormerMain, Session } from "./types";
import type { MenuItem } from "../ui/menu-model";

export interface ResolvedFormerMain {
  session: Session;
  until?: string;
}

const EMPTY: ResolvedFormerMain[] = [];

/** Match server-ordered `former_main` entries (newest first) against available conversations. */
export function resolveFormerMainSessions(
  formerMain: readonly FormerMain[] | undefined,
  conversations: readonly Session[] | undefined,
  currentMainId?: string,
): ResolvedFormerMain[] {
  if (!formerMain?.length || !conversations?.length) return EMPTY;
  const byMachineAndId = new Map<string, Session>();
  const byId = new Map<string, Session>();
  for (const s of conversations) {
    if (!s.session_id || !availableConversation(s)) continue;
    byMachineAndId.set(`${s.machine_id}\0${s.session_id}`, s);
    if (!byId.has(s.session_id)) byId.set(s.session_id, s);
  }
  const seen = new Set<string>();
  const out: ResolvedFormerMain[] = [];
  for (const entry of formerMain) {
    if (!entry.session_id || entry.session_id === currentMainId) continue;
    const session = entry.machine_id
      ? byMachineAndId.get(`${entry.machine_id}\0${entry.session_id}`)
      : byId.get(entry.session_id);
    if (!session || !availableConversation(session)) continue;
    const dedupeKey = `${session.machine_id}\0${session.session_id}`;
    if (seen.has(dedupeKey)) continue;
    seen.add(dedupeKey);
    out.push({ session, until: entry.until });
  }
  return out.length ? out : EMPTY;
}

/** Build navigation menu items for resolved previous main chats. */
export function formerMainMenuItems(
  entries: readonly ResolvedFormerMain[],
  manager?: string,
  onNavigate: (to: Route) => void = navigate,
): MenuItem[] {
  return entries.map(({ session, until }) => {
    const hint = ago(until || session.updated_at, undefined, "short") || undefined;
    return {
      key: `former-main:${session.machine_id}:${session.session_id}`,
      label: sessionTitle(session),
      icon: "chat" as const,
      ...(hint ? { hint } : {}),
      onSelect: () => {
        onNavigate(conversationPage(session.session_id, session.machine_id, session.manager ?? manager, undefined, true));
      },
    };
  });
}

interface Snapshot {
  scopeKey: string;
  formerMain?: FormerMain[];
  conversations?: Session[];
}

/** Load previous main chats on demand when `enabled` (main chat menu open with `main_context_menu` on). */
export function useFormerMainChats(
  enabled: boolean,
  manager: string | undefined,
  currentMainId: string | undefined,
): { items: ResolvedFormerMain[]; loading: boolean } {
  const assistant = useStore((s) => s.assistant);
  const deletionRevision = useStore(conversationDeletionRevision);
  const deletionScope = useStore(conversationDeletionScope);
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const targetManager = manager || assistant?.manager || shownManager();
  const scopeKey = JSON.stringify([targetManager ?? "", currentMainId ?? "", owner, deletionScope]);
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  const [loadingScope, setLoadingScope] = useState<string | null>(null);

  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();
    setLoadingScope(scopeKey);
    const headers = targetManager ? { [MANAGER_HEADER]: targetManager } : undefined;
    void api<AssistantInfo>("/assistant?archived=1", { headers, signal: controller.signal }).then(
      (res) => {
        if (controller.signal.aborted) return;
        if (owner !== credentialOwner() || deletionScope !== conversationDeletionScope()) return;
        if (targetManager && res.manager && res.manager !== targetManager) return;
        setSnapshot({ scopeKey, formerMain: res.former_main, conversations: res.conversations });
        setLoadingScope((cur) => (cur === scopeKey ? null : cur));
      },
      () => {
        if (controller.signal.aborted) return;
        setLoadingScope((cur) => (cur === scopeKey ? null : cur));
      },
    );
    return () => controller.abort();
  }, [enabled, targetManager, scopeKey, owner, deletionScope]);

  const activeSnapshot = snapshot?.scopeKey === scopeKey ? snapshot : null;
  const formerMain = activeSnapshot?.formerMain ?? assistant?.former_main;
  const conversations = activeSnapshot?.conversations ?? assistant?.conversations;
  const items = useMemo(
    () => (enabled ? resolveFormerMainSessions(formerMain, conversations, currentMainId) : EMPTY),
    [enabled, formerMain, conversations, currentMainId, deletionRevision],
  );
  const loading = enabled && loadingScope === scopeKey && items.length === 0 && Boolean(formerMain?.length);
  return { items, loading };
}
