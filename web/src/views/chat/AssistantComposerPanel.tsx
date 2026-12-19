// Assistant composer's @ / + panel wrapper (#12531): loads assistant-only mention sources
// (directions, hub workspaces and bound repositories) on demand when the panel opens, keeping them off
// both the first-screen and idle tiers.
import { useEffect, useMemo, useRef, useState, useSyncExternalStore, type ComponentProps } from "react";
import { t } from "../../i18n";
import { api, credentialOwner, subscribeCredentialOwner } from "../../lib/api";
import { conversationTitle } from "../../lib/conversations";
import { resolveSidebarDirections, sidebarConversations } from "../../lib/direction-conversations";
import { directionExternal, directionLabel, useCachedDirectionNames } from "../../lib/direction-names";
import { forwardURL } from "../../lib/forward-block";
import { sameManager } from "../../lib/manager-choice";
import { byPrefix, foldSearch, workspaceContext, workspaceDetail, workspaceMatches, workspaceTitle } from "../../lib/mentions-panel";
import { loadMentionRepositories, repositoryMentionRows, type MentionRepository } from "../../lib/mentions-repositories";
import { machineWithHub } from "../../lib/mesh";
import { getSession, useStore } from "../../lib/store";
import type { AssistantInfo, Machine, Session } from "../../lib/types";
import type { Workspace, WorkspaceList } from "../../lib/workspace-board";
import { ComposerPanel, type AssistantMentions, type MentionRow } from "../shell/chat/ComposerPanel";

type PanelProps = Omit<ComponentProps<typeof ComposerPanel>, "assistant">;
const NO_MACHINES: Machine[] = [];

export interface AssistantComposerPanelProps extends PanelProps {
  /** Controlled machines list used to label workspace computers; skips the global store when supplied. */
  machines?: Machine[];
  /** Controlled machine display-name resolver; overrides `machines` and skips the global store when supplied. */
  machineName?: (machineId: string) => string;
  /** Controlled hub workspaces (`null` while loading, `[]` when empty); skips fetching when supplied. */
  workspaces?: Workspace[] | null;
  /** Controlled workspace loader replacing `GET /workspaces` when `workspaces` is omitted. */
  loadWorkspaces?: (signal: AbortSignal) => Promise<Workspace[]>;
  /** Controlled bound repositories (`null` while loading, `[]` when empty); skips fetching and credential-owner subscription when supplied. */
  repositories?: MentionRepository[] | null;
  /** Controlled repository loader replacing `loadMentionRepositories` when `repositories` is omitted. */
  loadRepositories?: (manager: string | undefined, signal: AbortSignal) => Promise<MentionRepository[]>;
  /** Controlled credential-owner scope key for repository fetches; skips the global credential-owner subscription when supplied. */
  credentialOwner?: string;
}

/** The hub's workspaces, read once each time the panel opens (null while reading; empty when unavailable). */
function useWorkspaces(
  on: boolean,
  controlled: Workspace[] | null | undefined,
  loader: ((signal: AbortSignal) => Promise<Workspace[]>) | undefined,
): Workspace[] | null {
  const isControlled = controlled !== undefined;
  const loaderRef = useRef(loader);
  useEffect(() => {
    loaderRef.current = loader;
  }, [loader]);
  const hasLoader = Boolean(loader);
  const [list, setList] = useState<Workspace[] | null>(null);
  useEffect(() => {
    if (!on || isControlled) return;
    const ac = new AbortController();
    let req: Promise<Workspace[]>;
    try {
      req = loaderRef.current
        ? Promise.resolve(loaderRef.current(ac.signal))
        : api<WorkspaceList>("/workspaces", { signal: ac.signal }).then((l) => l.workspaces ?? []);
    } catch {
      setList((cur) => cur ?? []);
      return () => ac.abort();
    }
    req
      .then((l) => {
        if (!ac.signal.aborted) setList(l ?? []);
      })
      .catch(() => {
        if (!ac.signal.aborted) setList((cur) => cur ?? []);
      });
    return () => ac.abort();
  }, [on, isControlled, hasLoader]);
  return isControlled ? controlled : list;
}

/** The assistant's bound repositories, read once per panel opening (null while reading; empty when unavailable). */
function useRepositories(
  repositories: string | boolean | undefined,
  owner: string,
  controlled: MentionRepository[] | null | undefined,
  loader: ((manager: string | undefined, signal: AbortSignal) => Promise<MentionRepository[]>) | undefined,
): MentionRepository[] | null {
  const isControlled = controlled !== undefined;
  const enabled = Boolean(repositories);
  const manager = typeof repositories === "string" && repositories ? repositories : undefined;
  const loaderRef = useRef(loader);
  useEffect(() => {
    loaderRef.current = loader;
  }, [loader]);
  const hasLoader = Boolean(loader);
  const key = enabled && !isControlled ? `${owner}\n${manager ?? ""}` : "";
  const [state, setState] = useState<{ key: string; list: MentionRepository[] } | null>(null);
  useEffect(() => {
    if (!enabled || isControlled) return;
    const ac = new AbortController();
    let req: Promise<MentionRepository[]>;
    try {
      req = loaderRef.current
        ? Promise.resolve(loaderRef.current(manager, ac.signal))
        : loadMentionRepositories(manager, ac.signal);
    } catch {
      setState((cur) => (cur?.key === key ? cur : { key, list: [] }));
      return () => ac.abort();
    }
    req
      .then((list) => {
        if (!ac.signal.aborted) setState({ key, list: list ?? [] });
      })
      .catch(() => {
        if (!ac.signal.aborted) setState((cur) => (cur?.key === key ? cur : { key, list: [] }));
      });
    return () => ac.abort();
  }, [enabled, isControlled, hasLoader, key, manager]);
  if (!enabled) return null;
  if (isControlled) return controlled;
  return state?.key === key ? state.list : null;
}

type DirectionRow = Extract<MentionRow, { kind: "direction" }>;
type DirectionCandidate = { row: DirectionRow; search: string[] };
const NO_DIRECTIONS: DirectionCandidate[] = [];

function directionCandidates(assistant: AssistantInfo, live: readonly Session[], names: ReadonlyMap<string, string>, self?: string): DirectionCandidate[] {
  const directions = resolveSidebarDirections({
    leaders: assistant.leaders ?? [],
    main: assistant.main,
    backgroundSupervisor: assistant.background_supervisor,
    conversations: sidebarConversations(assistant.conversations, live, assistant.manager),
    externalOf: directionExternal,
  });
  return directions.flatMap(({ id, conversation, external }): DirectionCandidate[] => {
    const mid = conversation?.machine_id || external?.machine_id;
    const sid = conversation?.session_id || external?.session_id;
    if (!mid || !sid || `${mid}/${sid}` === self) return [];
    const title = conversation ? conversationTitle(conversation) : "";
    const name = directionLabel(names, id, title || t("lib-format.untitled_session"));
    const attrs = { direction_id: id, session_id: sid, machine_id: mid,
      ...(conversation && { conversation_id: sid }), ...(assistant.manager && { manager: assistant.manager }) };
    return [{
      row: {
        kind: "direction", id: `direction:${id}`, name, detail: title === name ? "" : title,
        toContext: () => {
          const session = getSession(mid, sid) ?? conversation;
          const last = session?.last_text?.trim();
          const text = [t("chat-composerpanel.direction_context", { title: name })];
          if (last) text.push(t("lib-mentions.quote_last", { text: [...last].slice(0, 600).join("") }));
          return { kind: "context", title: name, url: forwardURL(mid, sid, ""), text: text.join("\n"), attrs };
        },
      },
      search: [name, title, id, sid].map((value) => foldSearch(value)),
    }];
  });
}

function AssistantComposerPanelInner({
  machines = NO_MACHINES,
  machineName,
  workspaces: controlledWorkspaces,
  loadWorkspaces,
  repositories: controlledRepositories,
  loadRepositories,
  credentialOwner: owner = "",
  directions = NO_DIRECTIONS,
  ...panelProps
}: AssistantComposerPanelProps & { directions?: DirectionCandidate[] }) {
  const wantWorkspaces = Boolean(panelProps.source?.workspaces);
  const wantRepositories = Boolean(panelProps.source?.repositories);
  const workspaces = useWorkspaces(wantWorkspaces, controlledWorkspaces, loadWorkspaces);
  const repositories = useRepositories(panelProps.source?.repositories, owner, controlledRepositories, loadRepositories);

  const assistant = useMemo<AssistantMentions>(() => {
    const resolveMachineName = machineName ?? (machines.length ? (id: string) => (machines.some((m) => m.id === id) ? machineWithHub(id, machines) : "") : undefined);
    return {
      rows: (query: string) => {
        const q = foldSearch(query.trim());
        const hits = directions.filter(({ search }) => search.some((value) => value.includes(q))).map(({ row }) => row);
        const out: MentionRow[] = byPrefix(hits, (row) => row.name, q);
        if (wantWorkspaces) {
          const name = machineName ?? ((id: string) => machineWithHub(id, machines));
          for (const w of workspaceMatches(workspaces ?? [], query, name)) {
            out.push({ kind: "workspace", id: `workspace:${w.id}`, name: workspaceTitle(w), detail: workspaceDetail(w, name), workspace: w, toContext: () => ({ kind: "workspace", ...workspaceContext(w, name) }) });
          }
        }
        if (wantRepositories) {
          out.push(...repositoryMentionRows(repositories ?? [], query));
        }
        return out;
      },
      browsingRows: wantRepositories ? (query: string) => repositoryMentionRows(repositories ?? [], query) : undefined,
      machineName: resolveMachineName,
      loading: Boolean((wantWorkspaces && workspaces === null) || (wantRepositories && repositories === null)),
    };
  }, [directions, wantWorkspaces, wantRepositories, machines, machineName, workspaces, repositories]);

  return <ComposerPanel {...panelProps} assistant={assistant} />;
}

function StoreDirectionsBridge({ scope, ...props }: AssistantComposerPanelProps & { scope: string | true }) {
  const profile = useStore((s) => scope === true || sameManager(scope, s.assistant?.manager) ? s.assistant : null);
  const live = useStore((s) => profile ? s.sessions[profile.machine_id] : undefined);
  const names = useCachedDirectionNames();
  const self = props.source?.self;
  const directions = useMemo(() => profile ? directionCandidates(profile, live ?? [], names, self) : NO_DIRECTIONS, [profile, live, names, self]);
  return <AssistantComposerPanelInner {...props} directions={directions} />;
}

function AssistantComposerPanelWithDirections(props: AssistantComposerPanelProps) {
  const scope = props.source?.directions;
  return scope && props.rows === undefined ? <StoreDirectionsBridge {...props} scope={scope} /> : <AssistantComposerPanelInner {...props} />;
}

function DefaultCredentialOwnerBridge(props: AssistantComposerPanelProps) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, () => "");
  return <AssistantComposerPanelWithDirections {...props} credentialOwner={owner} />;
}

function AssistantComposerPanelWithOwner(props: AssistantComposerPanelProps) {
  if (props.source?.repositories && props.repositories === undefined && props.credentialOwner === undefined && !props.loadRepositories) {
    return <DefaultCredentialOwnerBridge {...props} />;
  }
  return <AssistantComposerPanelWithDirections {...props} />;
}

function StoreMachinesBridge(props: AssistantComposerPanelProps) {
  const machines = useStore((s) => s.machines);
  return <AssistantComposerPanelWithOwner {...props} machines={machines} />;
}

export function AssistantComposerPanel(props: AssistantComposerPanelProps) {
  if (props.source?.workspaces && props.machines === undefined && !props.machineName) {
    return <StoreMachinesBridge {...props} />;
  }
  return <AssistantComposerPanelWithOwner {...props} />;
}
