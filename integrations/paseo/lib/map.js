// Pure mapping between Paseo's shapes and Persona's (docs/integrations/paseo.md "Mapping"): an agent → a session row, its timeline →
// items, its providers → launchers, a permission request ↔ an interaction and its answer. No I/O: the bridge
// (bridge.js) hands in what the daemon said; the tests feed recorded shapes.

import { createHash } from 'node:crypto'
import { basename, join } from 'node:path'
import { assistantPreview } from '../../runtime-sdk/lib/assistant-preview.js'
import { appToolName, clipInput, interactionId, snippet, summaryOf } from '../../runtime-sdk/index.js'

/** The runtime id: the engine's (proto.EnginePaseo), the space kind, the agent of sessions the apps do not know. */
export const RUNTIME = 'paseo'
/** The label keeping a session's id in Persona (sessions started or taken over from Persona). */
export const SESSION_LABEL = 'persona.session'
/** The label Paseo puts on an agent another agent created (its create_agent tool): the creating agent's id. */
export const PARENT_LABEL = 'paseo.parent-agent-id'
/** The label on the agent a launcher check runs (bridge.js check): never a session, deleted once it answered. */
export const CHECK_LABEL = 'persona.check'
/**
 * The label beside SESSION_LABEL when the bridge kept the id itself on an agent Persona neither started nor took over
 * (Paseo moved it to another Claude session: a fork, a rewind): the id is the session's, the agent is not Persona's own.
 */
export const KEPT_LABEL = 'persona.kept'
/** Where the bridge's copy of an agent holds the id it keeps for it before Paseo's record has the label (bridge.js keptIdOf). */
export const KEPT = Symbol('persona.kept')
/** Persona's effort levels, weakest first (proto.EffortLevels). */
export const EFFORTS = ['low', 'medium', 'high', 'xhigh', 'max']
/** Persona's permission modes (proto.PermissionModes): Claude Code's, which Paseo's Claude providers take as they are. */
export const MODES = ['default', 'acceptEdits', 'plan', 'auto', 'bypassPermissions']
/**
 * Persona's modes for the providers Paseo words differently: Codex has auto, auto-review and full-access, and only
 * full access means the same as bypassPermissions (no prompts for edits, commands or the network).
 */
export const CODEX_MODES = { bypassPermissions: 'full-access' }

/** Persona's permission mode in Paseo's words for a provider (undefined: Paseo has no such mode there). */
export function paseoMode(root, mode) {
  if (root === 'claude') return MODES.includes(mode) ? mode : undefined
  if (root === 'codex') return CODEX_MODES[mode]
  return undefined
}

/** Paseo's permission mode in Persona's words for a provider (undefined: Persona has no such mode). */
export function personaMode(root, mode) {
  if (root === 'claude') return MODES.includes(mode) ? mode : undefined
  if (root === 'codex') return Object.keys(CODEX_MODES).find((ours) => CODEX_MODES[ours] === mode)
  return undefined
}

/** Paseo's feature that answers every permission prompt of an agent with allow: Persona's bypassPermissions there. */
export const AUTO_ACCEPT = 'auto_accept'
/**
 * The built-in providers whose approval is Paseo's Auto Accept (AUTO_ACCEPT), a switch, rather than a mode: the ones it
 * runs over ACP (`acp`, which a custom provider such as Grok's `grok agent stdio` extends, Copilot, Cursor) and OpenCode.
 * Grok has no permission modes at all.
 */
export const AUTO_ACCEPT_ROOTS = new Set(['acp', 'copilot', 'cursor', 'opencode'])

/** Whether an agent's Auto Accept is on; undefined when Paseo lists no such switch for it (another provider, not loaded). */
export function autoAcceptOf(agent) {
  const f = (agent?.features ?? []).find((x) => x?.id === AUTO_ACCEPT && x.type === 'toggle')
  return f ? f.value === true : undefined
}

/**
 * The permission modes of a provider that is not Claude Code's, in Persona's words (a launcher's and a row's
 * permission_modes, #8261): its own approval (default, which a start sends as no mode), and Allow all
 * (bypassPermissions) where Paseo has one for it: Auto Accept (autoAccept: the agent lists that switch) or Codex's
 * full-access. Undefined for Claude Code's, whose five modes the apps know.
 */
export function permissionModesOf(root, autoAccept) {
  if (root === 'claude') return undefined
  return autoAccept || AUTO_ACCEPT_ROOTS.has(root) || root === 'codex' ? ['default', 'bypassPermissions'] : ['default']
}
/**
 * The bridge's own words in items and in a row's last words. Like the node's own lines they are Chinese, since neither
 * knows the reader's language, and the hub rewrites each of them, word for word, in the reader's: in items
 * (hub/transcripttext/text.go) and in a runtime row's last words (assistant/fleet_text.go). The Go side names them
 * transcript.RuntimeError… (docs/protocol/i18n.md, "Follow-up work"): change both sides together.
 */
export const ERROR_TEXT = '出错了' // a failure Paseo says nothing more of
export const ERROR_LEAD = '出错了：' // a failure, then what Paseo says of it
export const CANCELED_NOTE = '（已取消）' // a tool call cancelled before it gave anything back
/** After a failed command's output: its exit code. */
export const exitNote = (code) => `（退出码 ${code}）`
/**
 * Where the context was compacted: the node's notice for it (transcript.CompactedNotice), which stays Chinese because
 * the apps find their compaction divider by it, and draw the divider in their own language.
 */
export const COMPACTED_NOTICE = '上下文已压缩'
/**
 * What another agent hands this one (agentMessageItem), in the node's words for the same lines read from a transcript
 * (server/internal/transcript/paseo.go): the sender of a message whose agent has no title (transcript.FromSession), a
 * child's notice by how it went (the node's noteText for a subagent, transcript.PaseoPermissionNotice), a schedule's
 * run (transcript.PaseoScheduleNotice). The hub rewrites each in the reader's language: change both sides together.
 */
export const FROM_SESSION = '另一个会话'
export const AGENT_NOTICE = { completed: '子 Agent 完成', failed: '子 Agent 失败', stopped: '子 Agent 已停止', waiting: '子 Agent 等待批准' }
export const SCHEDULE_NOTICE = '定时任务到点'

/** A launcher name (the node's nameRe: what a shell function may be called). */
export const LAUNCHER_NAME = /^[A-Za-z_][A-Za-z0-9_-]*$/
/** A session id the node takes (runtimeIDRe). */
export const SESSION_ID = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/
/** A Claude Code session id (the node's idRe). */
export const CLAUDE_ID = /^[0-9a-fA-F-]{8,64}$/
/** A Codex thread id (the node's rolloutUUID). */
export const CODEX_THREAD = /^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$/
/** An Antigravity CLI conversation UUID (matches agy-<uuid> on the local Antigravity companion). */
export const AGY_CONVERSATION = CODEX_THREAD

// ---- providers ----

/**
 * The built-in provider under each provider: a custom one extends another (maybe another custom one, a chain).
 * config: get_daemon_config's providers; entries: the providers snapshot's.
 * @returns {Record<string, string>} provider id → built-in id
 */
export function providerRoots(config = {}, entries = []) {
  const ids = new Set([...Object.keys(config ?? {}), ...(entries ?? []).map((e) => e?.provider).filter(Boolean)])
  const roots = {}
  for (const id of ids) {
    let cur = id
    const seen = new Set()
    while (typeof config?.[cur]?.extends === 'string' && config[cur].extends && !seen.has(cur)) {
      seen.add(cur)
      cur = config[cur].extends
    }
    roots[id] = cur
  }
  return roots
}

/** The built-in provider an agent runs on: what its persistence records (Paseo writes it), else its provider's root. */
export function agentRoot(agent, roots = {}) {
  const m = agent?.persistence?.metadata?.provider
  if (typeof m === 'string' && m) return m
  return roots[agent?.provider] ?? agent?.provider ?? ''
}

/** Whether a Paseo provider root runs the Antigravity CLI. */
export function isAgyRoot(root) {
  return root === 'antigravity' || root === 'agy'
}

/** The agent the apps know a root as: Claude Code and Codex by name, the rest as Paseo's. */
export function appAgent(root) {
  return root === 'claude' ? 'claude' : root === 'codex' ? 'codex' : RUNTIME
}

/** A Paseo model as the new-session form's (proto.AgentModel): Persona's efforts among its thinking options. */
export function formModel(m) {
  const ids = new Set((m?.thinkingOptions ?? []).map((t) => t?.id))
  const efforts = EFFORTS.filter((e) => ids.has(e))
  const out = { id: String(m.id), name: String(m.label || m.id) }
  if (m.description) out.description = String(m.description)
  if (m.isDefault) out.default = true
  if (efforts.length) {
    out.efforts = efforts
    if (efforts.includes(m.defaultThinkingOptionId)) out.default_effort = m.defaultThinkingOptionId
  }
  return out
}

/**
 * The new-session form's launchers: one per provider that can start an agent (enabled, not failing, named like a
 * launcher), with the agent it starts, its models, its name in Paseo (display_name) and, for a provider that is not
 * Claude Code's, the permission modes a start takes (#8261); `auto_accept` when its approval is Auto Accept (#8141). A
 * Codex provider's says it starts with no first message too (prompt_optional): Paseo creates an agent without one,
 * where a Codex in a terminal used to need it.
 */
export function launchersOf(entries = [], roots = {}) {
  const out = []
  for (const e of entries ?? []) {
    if (!e?.enabled || e.status === 'unavailable' || e.status === 'error' || !LAUNCHER_NAME.test(e.provider ?? '')) continue
    const models = (e.models ?? []).filter((m) => m && m.id && m.isSelectable !== false).map(formModel)
    const def = models.find((m) => m.default) ?? models[0]
    const root = roots[e.provider] ?? e.provider
    const l = { name: e.provider, agent: appAgent(root), models }
    const model = def?.name ?? e.label
    if (model) l.model = String(model)
    if (l.agent === 'codex') l.prompt_optional = true
    if (AUTO_ACCEPT_ROOTS.has(root)) l.auto_accept = true
    const label = typeof e.label === 'string' ? e.label.trim() : ''
    if (label && label !== e.provider) l.display_name = label
    const modes = permissionModesOf(root)
    if (modes) l.permission_modes = modes
    out.push(l)
  }
  return out
}

/**
 * The effort a model runs a start at, given the one asked for and the model's thinking options (Paseo's ids): the one
 * asked when the model offers it, else the nearest lower one of Persona's it offers (xhigh → high), else the lowest
 * one it offers; undefined when it offers none of Persona's (its own default applies). Persona's order is EFFORTS.
 */
export function effortFor(asked, options = []) {
  const list = Array.isArray(options) ? options : []
  const offered = EFFORTS.filter((e) => list.includes(e))
  if (offered.includes(asked)) return asked
  const rank = EFFORTS.indexOf(asked)
  return offered.filter((e) => EFFORTS.indexOf(e) < rank).at(-1) ?? offered[0]
}

/**
 * The provider a new session runs on when the form named no launcher: Claude Code's own if it is on, else the first
 * one running Claude Code, else the first one there is. Also the form's first choice (Paseo's default).
 */
export function defaultProvider(entries = [], roots = {}) {
  const usable = (entries ?? []).filter((e) => e?.enabled && e.status !== 'unavailable' && e.status !== 'error')
  return (usable.find((e) => e.provider === 'claude') ?? usable.find((e) => roots[e.provider] === 'claude') ?? usable[0])?.provider
}

/**
 * The provider that stands in for a launcher of agent kind `kind` (a Paseo root: claude, codex, omp…) that Paseo has
 * no usable provider of: among launchers (its usable providers, its default first) those of that kind that accept
 * takes, Paseo's own provider of that kind first (its built-in claude or codex, when it is on), else the first one.
 * undefined when it has none of that kind: a start never runs another kind of agent in its place.
 */
export function sameKindProvider(launchers = [], roots = {}, kind = '', accept = () => true) {
  if (!kind) return undefined
  const fits = (launchers ?? []).filter((l) => (roots[l.name] ?? l.name) === kind && accept(l.name))
  return (fits.find((l) => l.name === kind) ?? fits[0])?.name
}

// ---- sessions ----

/**
 * The id a Paseo agent has in Persona, undefined while it has none: the label Persona left on it (it started or took
 * the session over, or the bridge kept the id); else, for Claude Code, the id the bridge keeps for it (KEPT: the session
 * it was listed under before Paseo moved it to a fork), else its Claude session id — the id the same conversation has
 * everywhere in Persona ("Offline", herdr) — once Paseo has one; else paseo-<agent id>.
 */
export function sessionIdOf(agent, roots = {}) {
  const l = agent?.labels?.[SESSION_LABEL]
  if (typeof l === 'string' && SESSION_ID.test(l)) return l
  if (agentRoot(agent, roots) === 'claude') {
    const c = agent?.[KEPT] ?? claudeId(agent)
    return c && SESSION_ID.test(c) ? c : undefined
  }
  return typeof agent?.id === 'string' && agent.id ? `${RUNTIME}-${agent.id}` : undefined
}

/** The Claude session an agent of Claude Code runs: the one persisted, else the one its runtime starts with. */
export function claudeId(agent) {
  for (const id of [agent?.persistence?.sessionId, agent?.runtimeInfo?.sessionId]) {
    if (typeof id === 'string' && CLAUDE_ID.test(id)) return id
  }
  return undefined
}

/**
 * The transcript holding an agent's conversation (runtime.sessions' transcript): its persisted Claude session — on
 * disk by then — for an agent of Claude Code; none for any other.
 */
export function transcriptOf(agent, roots = {}) {
  if (agentRoot(agent, roots) !== 'claude') return undefined
  const id = agent?.persistence?.sessionId
  return typeof id === 'string' && CLAUDE_ID.test(id) ? id : undefined
}

/**
 * The Codex thread an agent's conversation is (runtime.sessions' codex_thread): the thread its Codex persists, for an
 * agent running Codex; none for any other. The node finds the thread's rollout on its own as well: named here, it
 * lists the conversation once, as this session, with the thread's own subagents under it (#4495).
 */
export function codexThreadOf(agent, roots = {}) {
  if (agentRoot(agent, roots) !== 'codex') return undefined
  const p = agent?.persistence
  for (const id of [p?.metadata?.threadId, p?.sessionId, agent?.runtimeInfo?.sessionId]) {
    if (typeof id === 'string' && CODEX_THREAD.test(id)) return id
  }
  return undefined
}

/** Extracts a normalized lowercase UUID from a bare UUID or Paseo's `plugin:{...}` sessionId envelope. */
function parseAgySessionId(raw) {
  if (typeof raw !== 'string') return undefined
  const s = raw.trim()
  if (AGY_CONVERSATION.test(s)) return s.toLowerCase()
  if (!s.startsWith('plugin:')) return undefined
  let parsed
  try {
    parsed = JSON.parse(s.slice('plugin:'.length))
  } catch {
    return undefined
  }
  if (!parsed || typeof parsed !== 'object') return undefined
  for (const id of [parsed.data?.sessionId, parsed.data?.conversationId, parsed.sessionId, parsed.conversationId]) {
    if (typeof id === 'string') {
      const trimmed = id.trim()
      if (AGY_CONVERSATION.test(trimmed)) return trimmed.toLowerCase()
    }
  }
  return undefined
}

/**
 * The Antigravity CLI conversation an agent runs (runtime.sessions' agy_conversation): the UUID Paseo's Antigravity
 * plugin persists or runs with, for an agent running Antigravity; none for any other. The local Antigravity companion
 * lists the same conversation from ~/.gemini/antigravity-cli on its own: named here, the node lists it once, as this
 * session, with any Antigravity subagents under it (#31599).
 */
export function agyConversationOf(agent, roots = {}) {
  if (!isAgyRoot(agentRoot(agent, roots))) return undefined
  const p = agent?.persistence
  const pluginData = p?.metadata?.pluginProviderPersistence?.data
  for (const raw of [
    pluginData?.sessionId,
    pluginData?.conversationId,
    p?.metadata?.conversationId,
    p?.sessionId,
    agent?.runtimeInfo?.sessionId,
  ]) {
    const id = parseAgySessionId(raw)
    if (id) return id
  }
  return undefined
}

/**
 * Whether Persona started the agent, or took its session over (#8130): its id is on Persona's label, put there by the
 * start (bridge.js start, takeOver), and not one the bridge only kept for an agent made in Paseo's own app (KEPT_LABEL).
 * Paseo keeps the label with the agent, so this holds after a restart of the node, the bridge or Paseo.
 */
export function startedByPersona(agent) {
  const label = agent?.labels?.[SESSION_LABEL]
  return typeof label === 'string' && SESSION_ID.test(label) && !agent.labels[KEPT_LABEL]
}

/**
 * The agent that created this one, by its Paseo id: a delegated agent (Paseo's create_agent, as an orchestrator's
 * reviewers). Undefined for an agent the user started, and once Paseo detached it from its creator.
 */
export function parentAgentId(agent) {
  const id = agent?.labels?.[PARENT_LABEL]
  return typeof id === 'string' && id.trim() ? id.trim() : undefined
}

/**
 * Whether an agent archived in Paseo stays a row of its own, not running (#4771, #5129, #31599): one of the user's own
 * that ran Claude Code, Codex or Antigravity, whose session id is not its transcript's or native conversation's: one
 * Persona started (paseo-<agent id>) or took over, which keeps its id on the persona.session label. Named to the node
 * as a transcript (unlisted_transcripts) it would come back under the transcript's id, and what Persona keeps under the
 * session's own (a to-do's link, a pin, an archive mark) would be left behind. Codex and Antigravity require Persona's
 * valid label: agents started in Paseo itself keep their archive behavior.
 */
export function archivedUnderOwnId(agent, roots = {}) {
  if (!agent?.archivedAt || parentAgentId(agent)) return false
  const transcript = transcriptOf(agent, roots)
  const id = sessionIdOf(agent, roots)
  if (transcript) return Boolean(id && id !== transcript)
  const label = agent?.labels?.[SESSION_LABEL]
  if (typeof label !== 'string' || !SESSION_ID.test(label)) return false
  const thread = codexThreadOf(agent, roots)
  if (thread) return label !== thread
  const agy = agyConversationOf(agent, roots)
  return Boolean(agy && label !== agy && label !== `agy-${agy}`)
}

/**
 * How Paseo can rewind an agent's conversation (agent.rewind.request), by what its provider says it supports:
 * conversation: back to before a message of the user's; code: the files too in the same step (Paseo's "both").
 * Claude Code does both; Codex, pi and omp the conversation only; OpenCode only both at once, which is no conversation
 * rewind of Persona's. A Paseo too old to say does neither.
 */
export function rewindOf(agent) {
  const c = agent?.capabilities ?? {}
  const conversation = c.supportsRewindConversation === true
  return { conversation, code: conversation && c.supportsRewindBoth === true }
}

/**
 * A user message as a rewind compares it (bridge.js rewind): Persona's context blocks left out (the chat shows them as
 * rows of their own), white space ignored. Empty for what the user did not type (a command's echo, an interruption).
 */
export function promptKey(text) {
  if (typeof text !== 'string') return ''
  const t = text.replace(/<persona-context\b[^>]*>[\s\S]*?<\/persona-context>/g, '').trim()
  if (/^<(command-name|command-message|local-command-[a-z]+)>/.test(t) || /^\[Request interrupted/.test(t)) return ''
  return t.replace(/\s+/g, '')
}

/**
 * A session row's status for an agent: needing you while a request waits, working, "Offline" when closed. Stopped (idle,
 * or a turn that failed): done while Paseo says it waits for you to look at it (requiresAttention, cleared once you
 * open it in Paseo), idle — seen — once it does not (#2831), as herdr's done / idle carry herdr's own seen state.
 * A Paseo without that flag: done once it has run a turn. Closed with the flag still on is done too (#8133): Paseo lets
 * an idle agent's process go after a while and keeps its mark, so a finished agent nobody looked at stays Unread, from
 * when it finished, rather than turning into "Offline" until something loads it again.
 * @param {object} agent
 * @param {{ quiet?: boolean, fleet?: boolean }} [o]
 *   quiet: an agent another agent created, in that agent's workspace (#4494). It never waits to be looked at: Paseo
 *   sets the flag on it like on any agent, but shows it on no workspace and notifies nobody, its creator is told what
 *   it did, and nobody opens it there to clear the flag.
 *   fleet: agents it created have not finished. Closed meanwhile (Paseo let its process go) it is not "Offline":
 *   their reports wake it, and a list of what runs keeps it, with them under it.
 */
export function rowStatus(agent, o = {}) {
  if ((agent?.pendingPermissions?.length ?? 0) > 0) return 'blocked'
  // A positive inventory summary is work even before its details arrive (or while that read fails).
  if (o.backgroundPending) return 'working'
  switch (agent?.status) {
    case 'running':
    case 'initializing':
      return 'working'
    case 'closed':
      if (o.fleet) return 'idle'
      return !o.quiet && agent.requiresAttention === true ? 'done' : 'offline'
  }
  if (o.quiet) return 'idle'
  if (typeof agent?.requiresAttention === 'boolean') return agent.requiresAttention ? 'done' : 'idle'
  return agent?.status === 'error' || agent?.lastUserMessageAt ? 'done' : 'idle'
}

// ---- spaces ----

/**
 * The Paseo project of a placement (docs/integrations/paseo.md "Which sessions appear"): a repository's checkout and all its worktrees, as
 * in Paseo's sidebar. The placement's projectKey is Paseo's project record id (its buildProjectPlacementForWorkspace),
 * not the project's own key. Undefined without a placement.
 */
export function spaceIdOf(project) {
  const key = project?.projectKey
  return typeof key === 'string' && key ? key : undefined
}

/** Whether a placement is a worktree of a repository checked out elsewhere (Paseo's own worktree, or one git made). */
export function linkedWorktree(project) {
  const c = project?.checkout
  if (!c?.isGit) return false
  const root = c.worktreeRoot ?? c.cwd
  return c.isPaseoOwnedWorktree === true || (typeof c.mainRepoRoot === 'string' && c.mainRepoRoot !== '' && c.mainRepoRoot !== root)
}

/** Whether a placement's project record is one Paseo made for a single worktree: named after the worktree's folder. */
export function strayRecord(project) {
  if (!linkedWorktree(project)) return false
  const c = project.checkout
  return project.projectName === basename(c.worktreeRoot ?? c.cwd ?? '')
}

/** The name of the Paseo workspace an agent is in (its row's slot_name): its title, else the branch, else the folder. */
export function slotNameOf(project, cwd) {
  const title = typeof project?.workspaceName === 'string' ? project.workspaceName.trim() : ''
  const branch = project?.checkout?.currentBranch
  return title || (typeof branch === 'string' && branch) || basename(cwd ?? '')
}

/** The repository a placement belongs to: the main checkout's directory for a worktree, else its own. */
export function repoRootOf(project) {
  const c = project?.checkout
  const root = linkedWorktree(project) ? c.mainRepoRoot : (c?.worktreeRoot ?? c?.cwd)
  return typeof root === 'string' && root ? root : undefined
}

/**
 * The project spaces of what the bridge keeps per agent: each Paseo project is one. A record Paseo made for a single
 * worktree (strayRecord: handed its directory alone, #2802) goes into its repository's project when Persona knows one
 * (the main checkout's, or that of the repository's other worktrees), else stays a space of its own.
 * Names: the project's name most placements give, leaving out stray records unless there is nothing else; then the
 * repository's folder.
 * @param {Iterable<{ project?: object }>} placed
 * @param {(path: string) => string} [canon] - a path as compared (the bridge resolves symbolic links)
 * @returns {{ idOf: (project?: object) => string | undefined, names: Map<string, string> }}
 */
export function projectSpaces(placed, canon = (p) => p) {
  const list = [...placed]
  const byRepo = new Map() // repository → space id
  for (const { project } of list) {
    const id = spaceIdOf(project)
    const repo = repoRootOf(project)
    if (id && repo && !strayRecord(project) && !byRepo.has(canon(repo))) byRepo.set(canon(repo), id)
  }
  const idOf = (project) => {
    const id = spaceIdOf(project)
    if (!id || !strayRecord(project)) return id
    return byRepo.get(canon(repoRootOf(project))) ?? id
  }
  const votes = new Map() // space id → Map(name → count)
  const names = new Map()
  for (const { project } of list) {
    const id = idOf(project)
    const name = typeof project?.projectName === 'string' ? project.projectName.trim() : ''
    if (!id || !name) continue
    if (strayRecord(project)) {
      if (!names.has(id)) names.set(id, basename(repoRootOf(project) ?? '') || name)
      continue
    }
    const v = votes.get(id) ?? new Map()
    v.set(name, (v.get(name) ?? 0) + 1)
    votes.set(id, v)
  }
  for (const [id, v] of votes) {
    names.set(id, [...v].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0))[0][0])
  }
  return { idOf, names }
}

/**
 * The runtime.sessions row of an agent (docs/integrations/runtimes.md "What to implement"), undefined for one not listed.
 * @param {object} agent - an AgentSnapshotPayload
 * @param {{ project?: object, roots?: Record<string, string>, labels?: Record<string, string>, lastText?: string,
 *   spaceId?: string, spaceName?: string, parent?: string, quiet?: boolean, fleet?: object[],
 *   canon?: (path: string) => string, archived?: boolean, thinking?: string[] }} [o]
 *   project: its ProjectPlacement; labels: provider id → its label (the name of a provider the apps do not know);
 *   spaceId, spaceName: its project space and that space's name (projectSpaces); parent: the session of the agent that
 *   created it, when that one is listed beside it; quiet: Paseo shows what it did on no workspace (rowStatus); fleet:
 *   the agents it created that have not finished (the bridge knows all three); canon: a path as its physical
 *   directory (the bridge resolves symbolic links); archived: an agent archived in Paseo that is listed all the same
 *   (archivedUnderOwnId): not running, whatever its record says. Without it an archived agent has no row. thinking:
 *   the thinking options of the model it runs, as Paseo's providers list them.
 */
export function agentRow(agent, o = {}) {
  const roots = o.roots ?? {}
  const id = sessionIdOf(agent, roots)
  if (!id || (agent?.archivedAt && !o.archived)) return undefined
  const root = agentRoot(agent, roots)
  const cwd = typeof agent.cwd === 'string' ? agent.cwd : ''
  const p = o.project
  const space = spaceIdOf(p) && (o.spaceId ?? spaceIdOf(p))
  const row = {
    session_id: id,
    title: (typeof agent.title === 'string' && agent.title.trim()) || basename(cwd),
    cwd,
    status: o.archived ? 'offline' : rowStatus(agent, { quiet: o.quiet, fleet: (o.fleet?.length ?? 0) > 0, backgroundPending: o.backgroundPending }),
    updated_at: new Date(Date.parse(agent.updatedAt) || Date.now()).toISOString(),
    rev: Date.parse(agent.updatedAt) || 0,
    space_id: space ?? (agent.workspaceId || cwd),
    space_name: (space && o.spaceName) || p?.projectName || basename(cwd),
    agent: appAgent(root),
    launcher: agent.provider,
  }
  // Persona started it (or took it over): the manager finds a start whose answer it lost by this, among the sessions
  // of the same launcher and folder (#8130).
  if (startedByPersona(agent)) row.started_by_persona = true
  // When it was created: a delegated agent's card in its creator's chat counts its running time from it (#5120).
  const created = Date.parse(agent.createdAt)
  if (created) row.started_at = new Date(created).toISOString()
  // Its Paseo workspace (a worktree, or one of the tasks in a folder) names where in the project it is. It is no slot:
  // a slot is one tab, and the apps draw the agents sharing one as that tab's panes (one row for them all, each named
  // by its agent; one that stopped running "replaced" by another there). A workspace's agents are conversations of
  // their own, as in Paseo's own tabs (#4493).
  if (space && typeof agent.workspaceId === 'string' && agent.workspaceId) row.slot_name = slotNameOf(p, cwd)
  // The workspace itself, by id: the node keeps it on the row of the engine's runtime, and the apps tie the session to
  // that workspace's row in the catalog (runtime.workspaces, workspaceRow), agents in it or not.
  // Retained archived transcripts are history, not current workspace members. A native workspace pin must not
  // bring them back beside its unarchived chats; resuming restores membership from Paseo's active record.
  if (!o.archived && typeof agent.workspaceId === 'string' && SESSION_ID.test(agent.workspaceId)) row.workspace_id = agent.workspaceId
  // Its repository, for "By repo" (#2840): Paseo keeps its worktrees under its own folder, where the path names none.
  // By its physical directory (#4492), as the node names the working tree: a repository whose sessions write its path
  // two ways (a home behind a symbolic link) is two projects in the apps.
  const repo = p?.checkout?.isGit ? repoRootOf(p) : undefined
  if (repo) row.repo_root = o.canon ? o.canon(repo) : repo
  if (row.agent === RUNTIME && o.labels?.[agent.provider]) row.agent_label = o.labels[agent.provider]
  const model = agent.model ?? agent.runtimeInfo?.model
  if (typeof model === 'string' && model) row.model = model
  // Auto Accept on is Allow all; off says nothing, since the agent's own settings may still approve everything (Grok's
  // can): the apps read no mode as its own where the row lists its permission_modes (below).
  const mode = personaMode(root, agent.currentModeId) ?? (autoAcceptOf(agent) ? 'bypassPermissions' : undefined)
  if (mode) row.permission_mode = mode
  const effort = agent.effectiveThinkingOptionId ?? agent.thinkingOptionId
  if (EFFORTS.includes(effort)) row.effort = effort
  // The efforts an agent that is not Claude Code's can be switched between (the apps know Claude Code's own): its
  // model's thinking options that are Persona's levels, as the bridge's modes takes them. iOS offers the effort alone on
  // such a row, as on a Codex thread the node drives (#8133).
  if (row.agent !== 'claude' && !o.archived) {
    const efforts = EFFORTS.filter((e) => o.thinking?.includes(e))
    if (efforts.length) row.efforts = efforts
  }
  // How far a rewind goes here: the node offers it, and the files with it, only where Paseo's provider can. Paseo
  // changes nothing of an agent it keeps archived (a rewind, a mode, an effort, a model: the bridge refuses them), so
  // that row takes all of them away, whatever the record it was archived with says (#8133); the node narrows them.
  // The permission modes modes takes for an agent that is not Claude Code's: the apps' two-state switch (#8261).
  const rewind = rewindOf(agent)
  row.capabilities = o.archived ? { rewind: false, rewind_code: false, modes: false, model: false }
    : { rewind: rewind.conversation, rewind_code: rewind.code }
  if (!o.archived && !agent.archivedAt && agent.status === 'closed') row.capabilities.a2a_wake_on_send = true
  const modes = !o.archived && permissionModesOf(root, autoAcceptOf(agent) !== undefined)
  if (modes) row.capabilities.permission_modes = modes
  const t = transcriptOf(agent, roots)
  if (t) row.transcript = t
  const thread = codexThreadOf(agent, roots)
  if (thread) row.codex_thread = thread
  const agy = agyConversationOf(agent, roots)
  if (agy) row.agy_conversation = agy
  const last = agent.status === 'error' && agent.lastError ? ERROR_LEAD + agent.lastError : o.lastText
  if (last) row.last_text = snippet(last)
  // A delegated agent is its creator's subtask, as a Codex subagent is its chat's (#4494): the apps fold it under
  // that session, and the hub pushes no "done" for it and holds its creator's until the fleet has reported back.
  // While it waits for the user the node lists it without its parent (docs/integrations/runtimes.md).
  if (o.parent) {
    row.is_subagent = true
    row.parent_session_id = o.parent
  }
  // The agents it created that have not finished are its background work: its own turn ended, and theirs wake it.
  const fleet = o.archived ? [] : (o.fleet ?? []).map(backgroundOf).filter(Boolean)
  const native = o.archived ? [] : (o.nativeBackground ?? []).map(nativeBackgroundOf).filter(Boolean)
  const tasks = [...new Map([...native, ...fleet].map((task) => [task.id, task])).values()]
  if (tasks.length) row.background = tasks
  return row
}

/** Native provider jobs retain their IDs so the node can merge Claude's richer transcript copy. */
export function nativeBackgroundOf(item) {
  if (typeof item?.id !== 'string' || !item.id.trim() || !Number.isFinite(Date.parse(item.startedAt))) return undefined
  return {
    id: item.id, kind: item.kind === 'agent' ? 'agent' : 'shell', started_at: ts(item.startedAt),
    ...(typeof item.description === 'string' && item.description.trim() ? { description: snippet(item.description) } : {}),
    ...(typeof item.command === 'string' && item.command ? { command: item.command } : {}),
  }
}

/** A delegated agent that has not finished, as a background task of the agent that created it (proto.BackgroundTask). */
export function backgroundOf(agent) {
  if (typeof agent?.id !== 'string' || !agent.id) return undefined
  const title = typeof agent.title === 'string' ? agent.title.trim() : ''
  return {
    id: `${RUNTIME}-${agent.id}`, kind: 'agent', ...(title ? { description: snippet(title) } : {}),
    started_at: ts(agent.createdAt ?? agent.updatedAt),
  }
}

// ---- workspaces ----

/** A Paseo workspace id (its workspace-registry-model generateWorkspaceId). */
export const WORKSPACE_ID = /^wks_[0-9a-f]{16}$/

/**
 * A Paseo workspace (a WorkspaceDescriptorPayload) as a runtime.workspaces row (docs/protocol/protocol.md "Runtime ↔
 * node"): its id, its name (its title, else its branch or folder), its folder and kind, its branch, the space its agents'
 * rows name (o.spaceId: projectSpaces, which files a worktree's own project record under its repository's), its
 * repository's main checkout, and whether Paseo made the checkout (owned: archiving the workspace removes it).
 * Undefined for one being archived, or without a folder.
 * @param {object} d
 * @param {{ spaceId?: string, spaceName?: string, canon?: (path: string) => string }} [o]
 */
export function workspaceRow(d, o = {}) {
  const p = d?.project
  const cwd = (typeof d?.workspaceDirectory === 'string' && d.workspaceDirectory) || p?.checkout?.cwd || ''
  if (typeof d?.id !== 'string' || !SESSION_ID.test(d.id) || !cwd || d.archivingAt) return undefined
  const kind = d.workspaceKind === 'worktree' ? 'worktree' : d.workspaceKind === 'local_checkout' || d.workspaceKind === 'checkout' ? 'checkout' : 'folder'
  const row = { workspace_id: d.id, title: (typeof d.name === 'string' && d.name.trim()) || basename(cwd), cwd, kind }
  const branch = d.gitRuntime?.currentBranch ?? p?.checkout?.currentBranch
  if (kind !== 'folder' && typeof branch === 'string' && branch && branch !== 'HEAD') row.branch = branch
  const space = o.spaceId ?? spaceIdOf(p) ?? (typeof d.projectId === 'string' ? d.projectId : undefined)
  if (space) row.space_id = space
  const name = o.spaceName ?? p?.projectName ?? d.projectDisplayName
  if (typeof name === 'string' && name) row.space_name = name
  const repo = kind === 'folder' ? undefined : (repoRootOf(p) ?? d.projectRootPath)
  if (typeof repo === 'string' && repo) row.repo_root = o.canon ? o.canon(repo) : repo
  if (kind === 'worktree' && (Boolean(d.worktreeSlug) || d.gitRuntime?.isPaseoOwnedWorktree === true || p?.checkout?.isPaseoOwnedWorktree === true)) {
    row.owned = true
  }
  const pin = workspacePinTime(d)
  if (pin) row.pinned_at = pin
  return row
}

/** Paseo's native workspace pin, normalized for the catalog; absent on old daemons and cleared with null. */
export function workspacePinTime(d) {
  const value = d?.pinnedAt
  if (typeof value !== 'string' || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/.test(value)) return undefined
  const at = Date.parse(value)
  return Number.isFinite(at) ? new Date(at).toISOString() : undefined
}

/**
 * Where Paseo puts the worktrees of a repository (its utils/worktree.js getPaseoWorktreesRoot): <worktrees
 * root>/<project hash>, the hash of the main checkout's physical path, eight base-36 characters.
 * @param {string} base - the worktrees root (Paseo's worktrees.root, else <Paseo home>/worktrees)
 * @param {string} repoRoot - the repository's main checkout, symbolic links resolved
 */
export function paseoCheckouts(base, repoRoot) {
  const digest = createHash('sha256').update(repoRoot).digest()
  let value = 0n
  for (let i = 0; i < 8; i++) value = (value << 8n) | BigInt(digest[i])
  return join(base, value.toString(36).padStart(13, '0').slice(0, 8))
}

// ---- the timeline ----

const ts = (t) => new Date(Date.parse(t) || Date.now()).toISOString()

/** A tool call's detail as the apps draw that tool: Claude Code's name and arguments. */
export function toolCall(name, detail) {
  const d = detail && typeof detail === 'object' ? detail : {}
  switch (d.type) {
    case 'shell':
      return { name: 'Bash', input: dropEmpty({ command: d.command, cwd: d.cwd }) }
    case 'read':
      return { name: 'Read', input: dropEmpty({ file_path: d.filePath, offset: d.offset, limit: d.limit }) }
    case 'edit':
      return { name: 'Edit', input: clipInput(dropEmpty({ file_path: d.filePath, old_string: d.oldString, new_string: d.newString })) }
    case 'write':
      return { name: 'Write', input: clipInput(dropEmpty({ file_path: d.filePath, content: d.content })) }
    case 'search': {
      const tool = { grep: 'Grep', glob: 'Glob', web_search: 'WebSearch' }[d.toolName] ?? 'Grep'
      return { name: tool, input: dropEmpty(tool === 'WebSearch' ? { query: d.query } : { pattern: d.query }) }
    }
    case 'fetch':
      return { name: 'WebFetch', input: dropEmpty({ url: d.url, prompt: d.prompt }) }
    case 'sub_agent':
      return { name: 'Task', input: dropEmpty({ subagent_type: d.subAgentType, description: d.description }) }
    case 'plan':
      return { name: 'ExitPlanMode', input: clipInput({ plan: d.text ?? '' }) }
    case 'worktree_setup':
      return { name: 'WorktreeSetup', input: dropEmpty({ path: d.worktreePath, branch: d.branchName }) }
    case 'plain_text':
      return { name: appToolName(name || d.label || 'tool'), input: clipInput(dropEmpty({ text: d.text, label: d.label })) }
    default: {
      const input = d.input && typeof d.input === 'object' && !Array.isArray(d.input) ? d.input : d.input === undefined || d.input === null ? {} : { input: d.input }
      if (typeof input.variant === 'string' && input.variant) return variantCall(input)
      return { name: appToolName(name || 'tool'), input: clipInput(input) }
    }
  }
}

/**
 * A tool Grok CLI names in its ACP input (`variant`), which Paseo passes on as an unknown detail named `other` or after
 * the ACP title (``List `/w` ``): drawn as the apps' tool for it, else under its own name without that argument. A
 * listing is LS; a background task's output and its stop are Claude Code's TaskOutput and TaskStop (Monitor is Claude
 * Code's name already); an MCP call (UseTool, `<server>__<tool>`) is the tool itself, as Claude Code names it.
 */
function variantCall({ variant, ...input }) {
  switch (variant) {
    case 'ListDir':
      return { name: 'LS', input: dropEmpty({ path: input.target_directory }) }
    case 'TaskOutput': {
      const ids = Array.isArray(input.task_ids) ? input.task_ids.filter((x) => typeof x === 'string' && x) : []
      return { name: 'TaskOutput', input: dropEmpty({ task_id: ids.join(', ') || input.task_id }) }
    }
    case 'KillTask':
      return { name: 'TaskStop', input: dropEmpty({ task_id: input.task_id }) }
    case 'UseTool': {
      const args = input.tool_input && typeof input.tool_input === 'object' && !Array.isArray(input.tool_input) ? input.tool_input : {}
      if (typeof input.tool_name === 'string' && input.tool_name) return { name: `mcp__${input.tool_name}`, input: clipInput(args) }
      break
    }
  }
  return { name: appToolName(variant), input: clipInput(input) }
}

/**
 * What a tool Grok CLI names (variantCall) gave back, as text: a listing's tree, a background task's output with its
 * exit code after it as a command's, a stop's message, an MCP tool's text; otherwise its fields, a `key: value` line each.
 */
function variantOutput(o) {
  if (o === undefined || o === null) return ''
  if (typeof o !== 'object') return String(o)
  if (typeof o.Content?.content === 'string') return o.Content.content
  if (typeof o.output === 'string') return o.output
  const r = o.Result
  if (r && typeof r === 'object' && !Array.isArray(r)) {
    if (typeof r.output === 'string') return r.output + exitLine(r.exit_code, r.output)
    return typeof r.message === 'string' ? r.message : fieldLines(r)
  }
  // An MCP tool's answer holds one text under the outcome's name ({ OkayOutput: '…' }).
  const texts = o.output && typeof o.output === 'object' ? Object.values(o.output).filter((v) => typeof v === 'string') : []
  return texts.length === 1 ? texts[0] : fieldLines(o)
}

/** An object's fields but its `type`, a `key: value` line each (a nested one as JSON). */
function fieldLines(o) {
  return Object.entries(o).filter(([k, v]) => k !== 'type' && v !== undefined && v !== null && v !== '')
    .map(([k, v]) => `${k}: ${typeof v === 'object' ? JSON.stringify(v) : v}`).join('\n')
}

/** A command's exit code after its output, on a line of its own, when it failed. */
function exitLine(code, out) {
  return typeof code === 'number' && code !== 0 ? `${out ? '\n' : ''}${exitNote(code)}` : ''
}

/** What a finished tool call gave back, as the text of its result. */
export function toolOutput(item) {
  const d = item?.detail ?? {}
  let out
  switch (d.type) {
    case 'shell':
      out = d.output ?? ''
      out += exitLine(d.exitCode, out)
      break
    case 'read':
    case 'write':
      out = d.type === 'read' ? d.content ?? '' : ''
      break
    case 'edit':
      out = d.unifiedDiff ?? ''
      break
    case 'search':
      out = d.content ?? (Array.isArray(d.filePaths) && d.filePaths.length ? d.filePaths.join('\n') : '')
      if (!out && Array.isArray(d.webResults)) out = d.webResults.map((r) => `${r.title}\n${r.url}`).join('\n\n')
      break
    case 'fetch':
      out = d.result ?? ''
      break
    case 'sub_agent':
      out = d.log || (d.actions ?? []).map((a) => `${a.toolName}${a.summary ? ` ${a.summary}` : ''}`).join('\n')
      break
    case 'worktree_setup':
      out = d.log ?? ''
      break
    case 'plain_text':
      out = d.text ?? ''
      break
    case 'plan':
      out = ''
      break
    default:
      if (typeof d.input?.variant === 'string' && d.input.variant) out = variantOutput(d.output)
      else out = d.output === undefined || d.output === null ? '' : typeof d.output === 'string' ? d.output : JSON.stringify(d.output, null, 2)
  }
  if (item?.status === 'failed' && item.error) {
    const e = typeof item.error === 'string' ? item.error : item.error?.message ?? JSON.stringify(item.error)
    out = out ? `${out}\n${e}` : e
  } else if (item?.status === 'canceled' && !out) out = CANCELED_NOTE
  return String(out)
}

/** Whether a finished tool call failed. */
function toolFailed(item) {
  return item?.status === 'failed' || (item?.detail?.type === 'shell' && typeof item.detail.exitCode === 'number' && item.detail.exitCode !== 0)
}

// A child's notice's first line (Paseo's formatFinishNotificationBody), a schedule's run (buildScheduleFireBody) and
// Paseo's note to the model that it cut a child's answer, as the node reads them (server/internal/transcript/paseo.go).
const PASEO_STATUS = /^Agent (\S+) \((.*)\) (finished|errored|needs permission|was closed|is unavailable|was canceled)\.$/
const PASEO_SCHEDULE = /^Schedule (?:"(.*)" )?fired \(id=[^,)]*, run=[^)]*\)\.$/
const PASEO_CUT = /\n\[truncated \d+ chars; use get_agent_activity for the full response\]$/
const PASEO_EVENTS = { finished: 'finished', errored: 'errored', 'needs permission': 'permission-required', 'was closed': 'closed', 'is unavailable': 'closed', 'was canceled': 'errored' }

/** The first non-blank line of s, at most n characters (the node's oneLine). */
function oneLine(s, n = 100) {
  const line = String(s ?? '').split('\n').map((l) => l.trim()).find(Boolean) ?? ''
  const chars = [...line]
  return chars.length > n ? chars.slice(0, n - 1).join('') + '…' : line
}

/** What is between <tag> and </tag> in s, trimmed; '' when s has no such pair (the node's firstTag). */
function tagged(s, tag) {
  const i = s.indexOf(`<${tag}>`)
  if (i < 0) return ''
  const j = s.indexOf(`</${tag}>`, i)
  return j < 0 ? '' : s.slice(i + tag.length + 2, j).trim()
}

/**
 * Another agent's message, a child's notice or a schedule's run, which Paseo hands an agent in a <paseo-system>
 * envelope and its timeline projects into a tool call (`agentMessage`; a bare envelope's into `heartbeat`, whatever it
 * says). Its items as the node draws the same input read from a transcript: a message from another session, a
 * subagent's task note, a notice, none for an empty message; null for any other call. The timeline does not say whether
 * one started a run, so none is a wake.
 */
export function agentMessageItems(it) {
  const am = it?.agentMessage
  if (am && typeof am === 'object') {
    const text = typeof am.text === 'string' ? am.text : ''
    let title = oneLine(am.sender?.title)
    if (title === String(am.sender?.id ?? '').trim()) title = '' // Paseo names an untitled agent by its id
    if (am.event === 'message') {
      const words = text.trim()
      return words ? [{ role: 'user', kind: 'text', text: words, from: title || FROM_SESSION }] : []
    }
    return ['finished', 'errored', 'permission-required', 'closed'].includes(am.event) ? [childNotice(am.event, title, text)] : null
  }
  if (it?.name !== 'heartbeat' || !String(it.callId ?? '').startsWith('paseo-system:')) return null
  const body = String(it.detail?.text ?? '')
  const [first, ...rest] = body.split('\n')
  const status = PASEO_STATUS.exec(first)
  if (status) return [childNotice(PASEO_EVENTS[status[3]], oneLine(status[2]) === status[1] ? '' : oneLine(status[2]), body)]
  const schedule = PASEO_SCHEDULE.exec(first)
  if (!schedule) { // Paseo's words of another kind: a notice of its first line
    const line = snippetLine(body, 200)
    return line ? [{ role: 'system', kind: 'notice', text: line }] : []
  }
  const what = snippetLine(schedule[1], 80) || snippetLine(rest.join('\n'), 80)
  return [{ role: 'system', kind: 'notice', text: what ? `${SCHEDULE_NOTICE}：${what}` : SCHEDULE_NOTICE }]
}

/** The first line of s, at most n characters and an ellipsis (the node's snippetLine). */
function snippetLine(s, n) {
  const chars = [...String(s ?? '').trim().split('\n', 1)[0].trim()]
  return chars.length > n ? chars.slice(0, n).join('') + '…' : chars.join('')
}

/**
 * A child's notice as a subagent's task note: how it went (by its first line, which tells a cancel from an error, else
 * by the event), its title, and as the detail what a permission asks for and the child's last answer. The server it
 * runs on, the request's JSON and how to answer it are for the model.
 */
function childNotice(event, title, body) {
  const reason = PASEO_STATUS.exec(body.split('\n', 1)[0])?.[3] ?? ''
  const status = reason === 'finished' || (!reason && event === 'finished') ? 'completed'
    : reason === 'needs permission' || (!reason && event === 'permission-required') ? 'waiting'
      : ['was canceled', 'was closed', 'is unavailable'].includes(reason) || (!reason && event === 'closed') ? 'stopped'
        : 'failed'
  const detail = [status === 'waiting' ? permissionAsk(tagged(body, 'permission-request')) : '', childAnswer(body)].filter(Boolean).join('\n\n')
  const task = { kind: 'agent', status, title, ...(detail ? { detail } : {}) }
  return { role: 'system', kind: 'notice', text: title ? `${AGENT_NOTICE[status]} · ${title}` : AGENT_NOTICE[status], task }
}

/** A child's last answer, the notice's last section (<agent-response>), without Paseo's note that it was cut. */
function childAnswer(body) {
  const open = '<agent-response>\n', close = '\n</agent-response>'
  const i = body.indexOf(open)
  if (i < 0 || !body.endsWith(close) || i + open.length > body.length - close.length) return ''
  let answer = body.slice(i + open.length, body.length - close.length)
  const cut = PASEO_CUT.exec(answer)
  if (cut) answer = answer.slice(0, cut.index).trimEnd() + '…'
  return answer.trim()
}

/** What a child's permission request asks for, in a line: its title, else the tool and the call's description or command. */
function permissionAsk(raw) {
  let request
  try { request = JSON.parse(raw)?.request } catch { return '' }
  if (!request || typeof request !== 'object') return ''
  const title = oneLine(request.title)
  if (title) return title
  const input = request.input && typeof request.input === 'object' ? request.input : {}
  const what = oneLine(input.description) || oneLine(input.command)
  const name = String(request.name ?? '').trim()
  return name && what ? `${name}: ${what}` : name || what
}

/**
 * The items of one projected timeline entry (fetch_agent_timeline's). Where each lands: a message, a thought or a
 * note at its first row (seqStart); a tool call at its first row, its result — once it finished — at its last
 * (seqEnd). echoes: Paseo message id → the client_msg_id the phone sent it with.
 */
export function entryItems(entry, echoes) {
  const it = entry?.item
  const s = Number(entry?.seqStart)
  if (!it || !Number.isSafeInteger(s) || s < 1) return []
  const e = Number.isSafeInteger(Number(entry.seqEnd)) ? Math.max(s, Number(entry.seqEnd)) : s
  const at = ts(entry.timestamp)
  const out = []
  const add = (seq, x) => out.push({ id: `${seq}#${out.filter((o) => o.seq === seq).length}`, seq, ts: at, ...x })
  switch (it.type) {
    case 'user_message': {
      if (!it.text) break
      const x = { role: 'user', kind: 'text', text: it.text }
      const cm = echoes?.get?.(it.clientMessageId ?? it.messageId)
      if (cm) x.client_msg_id = cm
      add(s, x)
      break
    }
    case 'assistant_message':
      if (it.text) add(s, { role: 'assistant', kind: 'text', text: it.text })
      break
    case 'reasoning':
      if (it.text) add(s, { role: 'assistant', kind: 'thinking', text: it.text })
      break
    case 'tool_call': {
      const said = agentMessageItems(it)
      if (said) {
        for (const x of said) add(s, x)
        break
      }
      const call = toolCall(it.name, it.detail)
      const useId = it.callId || `paseo-${s}`
      add(s, { role: 'assistant', kind: 'tool_use', tool_name: call.name, tool_use_id: useId, tool_input: call.input })
      if (it.status && it.status !== 'running') add(e, { role: 'user', kind: 'tool_result', tool_use_id: useId, is_error: toolFailed(it), text: toolOutput(it) })
      break
    }
    case 'todo': {
      const todos = (it.items ?? []).map((t) => dropEmpty({ content: t.text, status: t.status ?? (t.completed ? 'completed' : 'pending'), activeForm: t.activeForm }))
      add(s, { role: 'assistant', kind: 'tool_use', tool_name: 'TodoWrite', tool_use_id: `paseo-todo-${s}`, tool_input: { todos } })
      break
    }
    case 'error': {
      const said = typeof it.message === 'string' ? it.message.trim() : ''
      add(s, { role: 'system', kind: 'notice', text: said ? ERROR_LEAD + snippet(said) : ERROR_TEXT })
      break
    }
    case 'notification':
      if (it.message) add(s, { role: 'system', kind: 'notice', text: snippet(it.message) })
      break
    case 'compaction':
      // The node's own notice for a compaction, always with compact: every app draws it as its divider, worded in the
      // app's language (#8133), as for Claude Code's compact_boundary (transcript.CompactedNotice).
      if (it.status === 'completed') {
        add(s, { role: 'system', kind: 'notice', text: COMPACTED_NOTICE, compact: dropEmpty({ trigger: it.trigger, pre_tokens: it.preTokens }) })
      }
      break
    // plugin items: a Paseo plugin's own rendering, nothing the apps can show
  }
  return out
}

/**
 * A timeline page as items, and how far they are final. running: the agent is in a turn — its last entry, when it is
 * text or a thought, is still being written: its item waits (toSeq stops before it) and the text goes live instead.
 * safeSeq: from where a later fetch must start to see every entry that can still change (running tools, that text).
 * @param {object[]} entries - projected entries, oldest first
 * @param {{ maxSeq: number, running?: boolean, echoes?: Map<string, string> }} o
 * @returns {{ items: object[], toSeq: number, safeSeq: number, lastText: string }}
 */
export function timelineItems(entries, { maxSeq, running = false, echoes } = {}) {
  const list = (entries ?? []).filter((x) => Number.isSafeInteger(Number(x?.seqStart))).sort((a, b) => a.seqStart - b.seqStart)
  let toSeq = Math.max(0, Number(maxSeq) || 0)
  for (const x of list) toSeq = Math.max(toSeq, Number(x.seqEnd) || 0)
  let safeSeq = toSeq
  const items = []
  let lastText = ''
  list.forEach((x, i) => {
    const type = x.item?.type
    const open = running && i === list.length - 1 && (type === 'assistant_message' || type === 'reasoning')
    if (open) {
      toSeq = Math.min(toSeq, x.seqStart - 1)
      safeSeq = Math.min(safeSeq, x.seqStart - 1)
      return
    }
    if (type === 'tool_call' && x.item.status === 'running') safeSeq = Math.min(safeSeq, x.seqStart - 1)
    if (type === 'assistant_message' && x.item.text) {
      const preview = assistantPreview(x.item.text)
      // A whitespace-only reply clears the cached row when the bridge receives this page.
      if (preview !== undefined) lastText = preview || x.item.text
    }
    items.push(...entryItems(x, echoes))
  })
  items.sort((a, b) => a.seq - b.seq || a.id.localeCompare(b.id))
  return { items: items.filter((it) => it.seq <= toSeq), toSeq, safeSeq: Math.max(0, safeSeq), lastText }
}

// ---- requests for the user ----

/** The questions of a request, in the apps' shape; undefined when it asks none. */
function questionsOf(input) {
  const qs = Array.isArray(input?.questions) ? input.questions : undefined
  if (!qs?.length) return undefined
  const out = []
  for (const q of qs) {
    if (!q || typeof q.question !== 'string') return undefined
    out.push({
      question: q.question,
      header: typeof q.header === 'string' ? q.header : '',
      multi_select: q.multiSelect === true,
      options: (Array.isArray(q.options) ? q.options : []).map((o) => typeof o === 'string' ? { label: o, description: '' } : { label: String(o?.label ?? ''), description: String(o?.description ?? '') }).filter((o) => o.label),
    })
  }
  return out
}

/** The rule an "always allow" adds, in words (`Bash(npm test)`), and where it applies. */
function alwaysLabel(suggestions) {
  const s = (suggestions ?? []).find((x) => x && x.type === 'addRules' && x.behavior === 'allow' && Array.isArray(x.rules) && x.rules.length)
  if (!s) return undefined
  const rules = s.rules.map((r) => (r?.ruleContent ? `${r.toolName}(${r.ruleContent})` : r?.toolName)).filter(Boolean).join('、')
  if (!rules) return undefined
  const where = s.destination === 'session' ? '本会话' : s.destination === 'userSettings' ? '所有项目' : '这个项目'
  return snippet(`${where}不再问：${rules}`)
}

/** Codex 0.167's MCP approval: `Allow the <server> MCP server to run tool "<tool>"?`. */
const CODEX_MCP_TOOL = / to run tool "([^"\n]+)"\?/

/**
 * Whether a permission request asks for MCP tool `name` (`mcp__<server>__<tool>`), whichever provider asks (#8141):
 * Claude Code by that name, OpenCode as `<server>_<tool>`, Codex in an approval of the server naming the tool, any
 * other by the call its card shows (Grok's UseTool).
 */
export function asksForTool(request, name) {
  const r = request ?? {}
  const m = /^mcp__(.+?)__(.+)$/.exec(name ?? '')
  if (!m || typeof r.name !== 'string') return false
  const [, server, tool] = m
  switch (r.provider) {
    case 'claude':
      return r.name === name
    case 'opencode': {
      const safe = (s) => s.replace(/[^a-zA-Z0-9_-]/g, '_')
      return r.name === `${safe(server)}_${safe(tool)}`
    }
    case 'codex':
      return r.name === 'CodexMcpElicitation' && r.metadata?.serverName === server && CODEX_MCP_TOOL.exec(r.description ?? '')?.[1] === tool
  }
  const input = r.input && typeof r.input === 'object' ? r.input : {}
  return toolCall(r.name, r.detail ?? { type: 'unknown', input }).name === name
}

/**
 * The interaction a pending request becomes on the phone (docs/protocol/protocol.md Interaction): a question, a plan, or a
 * permission. The id is stable (interactionId), so a restart hangs the same request on the card already shown.
 */
export function interactionOf(sessionId, request) {
  const r = request ?? {}
  const input = r.input && typeof r.input === 'object' ? r.input : {}
  const base = { session_id: sessionId }
  const useId = r.metadata?.toolUseId
  if (typeof useId === 'string' && useId) base.tool_use_id = useId
  const questions = r.kind === 'question' ? questionsOf(input) : undefined
  if (questions) {
    return { ...base, id: interactionId(RUNTIME, sessionId, 'question', r.id), kind: 'question', tool_name: 'AskUserQuestion', questions }
  }
  if (r.kind === 'plan') {
    const plan = typeof r.metadata?.planText === 'string' ? r.metadata.planText : typeof input.plan === 'string' ? input.plan : r.description ?? ''
    return { ...base, id: interactionId(RUNTIME, sessionId, 'plan', r.id), kind: 'plan', tool_name: 'ExitPlanMode', plan }
  }
  const claude = r.provider === 'claude' && typeof r.name === 'string' && r.name
  const call = claude ? { name: r.name, input: clipInput(input) } : toolCall(r.name, r.detail ?? { type: 'unknown', input })
  const ix = {
    ...base, id: interactionId(RUNTIME, sessionId, 'permission', r.id), kind: 'permission',
    tool_name: call.name, tool_input: call.input,
  }
  // The line the owner decides on is what will run (the command, the file, the URL); Paseo's title ("Run a command")
  // and description only say why, so they go under reason, and stand in as the summary when the input names nothing.
  const what = summaryOf(call.name, call.input)
  const said = [r.title, r.description].filter((x) => typeof x === 'string' && x.trim())
  if (what && what !== call.name) {
    ix.summary = what
    if (said.length) ix.reason = snippet(said.at(-1))
  } else {
    ix.summary = snippet(said[0] || call.name || '')
    if (said.length > 1) ix.reason = snippet(said[1])
  }
  const always = alwaysLabel(r.suggestions)
  if (always) ix.always_label = always
  return ix
}

/**
 * The mode a Claude Code agent had before it planned, as its plan request says: Paseo offers implement_resume only to
 * go back to that mode (bypassPermissions or auto), labelled "Implement with <the mode's label>". modes: the agent's,
 * with their labels. Undefined when the request does not say (no such action, or a label none of the modes has).
 */
export function modeBeforePlan(request, modes) {
  const label = (request?.actions ?? []).find((a) => a?.id === 'implement_resume')?.label
  if (typeof label !== 'string') return undefined
  let found
  for (const m of modes ?? []) {
    const name = typeof m?.label === 'string' ? m.label.trim() : ''
    if (m?.id && name && label.trim().endsWith(` ${name}`) && name.length > (found?.name.length ?? 0)) found = { id: m.id, name }
  }
  return found?.id
}

/**
 * The answer to send for a request (agent_permission_response's response), undefined when the phone handed it back
 * (Paseo's own app answers it). mode: for an approved plan, the mode the phone chose; the response picks the plan's
 * action, and setMode is what is left to set after it (Paseo's implement switches to acceptEdits). modes: the agent's,
 * with their labels (modeBeforePlan).
 * @returns {{ response: object, setMode?: string } | undefined}
 */
export function responseOf(request, res, root, modes) {
  if (!res || res.dismiss) return undefined
  const r = request ?? {}
  if (r.kind === 'question' && res.answers && typeof res.answers === 'object') {
    const qs = Array.isArray(r.input?.questions) ? r.input.questions : []
    const answers = {}
    for (const q of qs) {
      const a = res.answers[q?.question] ?? (q?.header ? res.answers[q.header] : undefined)
      if (typeof a !== 'string') continue
      // Claude Code's AskUserQuestion takes the question text (Paseo maps headers to it); the others, Paseo's card's key.
      answers[root === 'claude' || !q.header ? q.question : q.header] = a
    }
    if (!Object.keys(answers).length) return undefined
    return { response: { behavior: 'allow', updatedInput: { answers } } }
  }
  if (r.kind === 'plan' && typeof res.approve === 'boolean') {
    const ids = new Set((r.actions ?? []).map((a) => a?.id))
    if (!res.approve) {
      const msg = res.feedback?.trim() ? `用户在手机上打回了这个计划。修改意见：${res.feedback.trim()}` : '用户在手机上打回了这个计划。'
      return { response: { behavior: 'deny', message: msg, ...(ids.has('reject') ? { selectedActionId: 'reject' } : {}) } }
    }
    const mode = MODES.includes(res.mode) ? res.mode : 'bypassPermissions'
    // implement_resume puts the agent back in the mode it had before it planned, not in the one chosen on the phone:
    // only when the two are the same. Otherwise implement, then switch to the phone's.
    if (ids.has('implement_resume') && mode === modeBeforePlan(r, modes)) {
      return { response: { behavior: 'allow', selectedActionId: 'implement_resume' } }
    }
    if (ids.has('implement')) return { response: { behavior: 'allow', selectedActionId: 'implement' }, ...(mode !== 'acceptEdits' ? { setMode: mode } : {}) }
    return { response: { behavior: 'allow' }, ...(root === 'claude' ? { setMode: mode } : {}) }
  }
  if (typeof res.allow === 'boolean') {
    if (!res.allow) return { response: { behavior: 'deny', message: res.message?.trim() || '用户在手机上拒绝了' } }
    const response = { behavior: 'allow' }
    if (res.always) {
      const rules = (r.suggestions ?? []).filter((x) => x && ['addRules', 'replaceRules', 'removeRules'].includes(x.type) && Array.isArray(x.rules))
      if (rules.length) response.updatedPermissions = rules
    }
    return { response }
  }
  return undefined
}

function dropEmpty(o) {
  return Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined && v !== null && v !== ''))
}
