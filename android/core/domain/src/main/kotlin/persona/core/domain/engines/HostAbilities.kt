package persona.core.domain.engines

import persona.core.contracts.Session
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PanesResponse
import persona.core.domain.sort.canTerminal
import persona.core.domain.sort.hasSource
import persona.core.domain.sort.hostKind

/**
 * What a terminal host on a computer can do with its workspaces, tabs and panes (#17053, aligned with Web
 * `web/src/lib/host-abilities.ts` and `server/internal/proto/panes.go` `PaneAbilities`).
 *
 * The node reports `abilities` per host in `GET /machines/{mid}/panes` from what the host implements, so a host
 * that gains an ability gets its actions without a client change. An older node leaves `abilities` out (`null`),
 * and [fallback] supplies what such a node does.
 */
data class HostAbilities(
    /** Rename a workspace or a tab (`spaces/{wid}/rename`, `tabs/rename`; `host.Organizer`). */
    val rename: Boolean = false,
    /** Close one pane (`panes/close`; `host.Organizer`). */
    val closePane: Boolean = false,
    /** Split a pane (`panes/split`; `host.Splitter`). */
    val split: Boolean = false,
    /** Close a whole tab (`tabs/close`; `host.SlotCloser`). */
    val closeTab: Boolean = false,
    /** Run Git Pull / Push / Fetch in a pane's or workspace's folder (`panes/git`). */
    val git: Boolean = false,
    /** Start an agent in a plain shell pane (`panes/agent`). */
    val runHere: Boolean = false,
    /** The node keeps this computer's home space (My terminals) on this host (`abilities.home_space`). Never inferred by fallback. */
    val homeSpace: Boolean = false,
) {
    companion object {
        val NONE = HostAbilities()
        val ALL = HostAbilities(
            rename = true,
            closePane = true,
            split = true,
            closeTab = true,
            git = true,
            runHere = true,
        )

        /**
         * What a node that does not report `abilities` does, by host kind:
         * classic herdr everything; Orca rename, close pane and Git; Tern and Rex rename; any other host none.
         */
        private val FALLBACK: Map<String, HostAbilities> = mapOf(
            "herdr" to ALL,
            "orca" to HostAbilities(rename = true, closePane = true, git = true),
            "tern" to HostAbilities(rename = true),
            "rex" to HostAbilities(rename = true),
        )

        /** A host's abilities when its node does not report them; null and empty default to `herdr`. */
        fun fallback(host: String?): HostAbilities =
            FALLBACK[normalizeHostKind(host)] ?: NONE

        /** Converts a wire [PaneAbilities] reported by a node; omitted JSON fields stay `false`. */
        fun fromWire(abilities: PaneAbilities): HostAbilities = HostAbilities(
            rename = abilities.rename,
            closePane = abilities.closePane,
            split = abilities.split,
            closeTab = abilities.closeTab,
            git = abilities.git,
            runHere = abilities.runHere,
            homeSpace = abilities.homeSpace,
        )

        /** A listed host's abilities: the node's own report when present, else [fallback] for [host.kind]. */
        fun of(host: PaneHost): HostAbilities = of(host.kind, host.abilities)

        /** Resolves [reported] abilities when present, else [fallback] for [kind]. */
        fun of(kind: String?, reported: PaneAbilities?): HostAbilities =
            reported?.let(::fromWire) ?: fallback(kind)
    }
}

private fun normalizeHostKind(host: String?): String =
    host?.takeIf(String::isNotEmpty) ?: Engines.DEFAULT

/**
 * Immutable snapshot of the latest abilities reported per `(machineId, hostKind)` from `GET /machines/{mid}/panes`
 * (aligned with Web `rememberHostAbilities` / `hostAbilities`).
 *
 * Pure value object with no global mutable state: [remember] replaces a machine's entries with its latest panes
 * response and drops hosts that are no longer listed so they fall back to [HostAbilities.fallback].
 */
data class HostAbilitiesSnapshot(
    private val entries: Map<Pair<String, String>, HostAbilities> = emptyMap(),
) {
    /** What [host] on [machineId] can do: the node's latest report, else [HostAbilities.fallback]. */
    fun forHost(machineId: String, host: String?): HostAbilities {
        val normalized = normalizeHostKind(host)
        return entries[machineId to normalized] ?: HostAbilities.fallback(normalized)
    }

    /** What [session]'s host on [Session.machineId] can do, from the latest report or [HostAbilities.fallback]. */
    fun forSession(session: Session): HostAbilities =
        forHost(session.machineId, session.abilityHostKind)

    /**
     * Records every host in [response] for [machineId]. Any host previously remembered for [machineId] that is
     * absent from [response] is removed so it falls back to [HostAbilities.fallback]. Returns `this` when unchanged.
     */
    fun remember(machineId: String, response: PanesResponse?): HostAbilitiesSnapshot {
        val next = LinkedHashMap<Pair<String, String>, HostAbilities>(entries.size + (response?.hosts?.size ?: 0))
        for ((key, value) in entries) {
            if (key.first != machineId) next[key] = value
        }
        for (host in response?.hosts.orEmpty()) {
            next[machineId to normalizeHostKind(host.kind)] = HostAbilities.of(host)
        }
        return if (next == entries) this else HostAbilitiesSnapshot(next)
    }

    /** Drops every remembered host ability entry for [machineId]. */
    fun clear(machineId: String): HostAbilitiesSnapshot {
        if (entries.none { it.key.first == machineId }) return this
        return HostAbilitiesSnapshot(entries.filterKeys { it.first != machineId })
    }

    companion object {
        val EMPTY = HostAbilitiesSnapshot()
    }
}

/**
 * The host kind whose [HostAbilities] govern this session's terminal and space actions:
 * the explicit [Session.host] reported by the hub when present (so any future host works without updating
 * [hostKind]), else a known non-default prefix from [Session.paneId], else a non-directory [Session.spaceKind]
 * (e.g. `orca` for an Orca native chat whose space is an Orca worktree, or a future host's space), else
 * [Session.hostKind] (`herdr` for bare pane ids), else `null` (which falls back to `herdr` for legacy rows).
 */
val Session.abilityHostKind: String?
    get() = host?.takeIf(String::isNotEmpty)
        ?: hostKind.takeIf { it.isNotEmpty() && it != Engines.DEFAULT }
        ?: spaceKind?.takeIf { it.isNotEmpty() && it != "directory" }
        ?: hostKind.takeIf(String::isNotEmpty)

/**
 * An Orca native chat (a runtime session in an Orca worktree) whose computer's Orca renames worktrees
 * (aligned with Web `orcaChatRenamesSpace`, #17053).
 */
fun Session.orcaChatRenamesSpace(abilities: HostAbilities): Boolean =
    !spaceId.isNullOrEmpty() && sourceKind == "runtime" && spaceKind == "orca" && abilities.rename

fun Session.orcaChatRenamesSpace(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    orcaChatRenamesSpace(reported.forHost(machineId, "orca"))

/** Whether this session's terminal tab can be renamed (`tabs/rename` / `session.rename` tab field). */
fun Session.canRenameTab(abilities: HostAbilities): Boolean =
    !paneId.isNullOrBlank() && abilities.rename

fun Session.canRenameTab(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canRenameTab(reported.forSession(this))

/**
 * Whether this session's workspace/space can be renamed from space menus (`spaces/{wid}/rename`), gated by
 * reported [HostAbilities] rather than hardcoded host names. Paseo runtime spaces keep their bridge-level rename,
 * and Orca native chats follow Orca's reported `rename` ability.
 */
fun Session.canRenameSpace(abilities: HostAbilities): Boolean {
    if (persona.core.contracts.api.PaneSpaceRole.of(spaceRole) == persona.core.contracts.api.PaneSpaceRole.Home) return false
    val hasWorkspace = !workspaceId.isNullOrBlank() ||
        (!spaceId.isNullOrBlank() && spaceId != "-" && spaceKind != "directory")
    if (assistant || !hasWorkspace) return false
    if (sourceKind == "runtime") {
        return when (spaceKind) {
            "orca" -> abilities.rename
            "paseo" -> true
            else -> false
        }
    }
    if (hasSource) return false
    return abilities.rename
}

fun Session.canRenameSpace(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canRenameSpace(reported.forSession(this))

/**
 * Whether this session's terminal pane can be closed via `panes/close` (gated by [HostAbilities.closePane]).
 * Session-level close (`POST sessions/{id}/close`, [persona.core.domain.sort.canClose]) follows
 * `capabilities.close ?: canTerminal` (matching Web `sessionCan(..., "close")` and iOS `canClose`) and is not gated on
 * host pane abilities.
 */
fun Session.canClosePaneWith(abilities: HostAbilities): Boolean =
    !assistant && !paneId.isNullOrBlank() && canTerminal && abilities.closePane

fun Session.canClosePaneWith(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canClosePaneWith(reported.forSession(this))

/** Whether this session's terminal pane can be split (`panes/split`). */
fun Session.canSplitWith(abilities: HostAbilities): Boolean =
    !assistant && !paneId.isNullOrBlank() && canTerminal && abilities.split

fun Session.canSplitWith(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canSplitWith(reported.forSession(this))

/** Whether this session's terminal tab can be closed whole (`tabs/close`). */
fun Session.canCloseTabWith(abilities: HostAbilities): Boolean =
    !assistant && (!slotId.isNullOrBlank() || !tabId.isNullOrBlank()) && canTerminal && abilities.closeTab

fun Session.canCloseTabWith(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canCloseTabWith(reported.forSession(this))

/** Whether node-level Git actions (`panes/git`) are supported for this session's host. */
fun Session.canGitWith(abilities: HostAbilities): Boolean =
    !assistant && (!paneId.isNullOrBlank() || !workspaceId.isNullOrBlank() || !spaceId.isNullOrBlank()) && abilities.git

fun Session.canGitWith(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canGitWith(reported.forSession(this))

/** Whether "Run agent here" (`panes/agent`) is supported on this session's host. */
fun Session.canRunHereWith(abilities: HostAbilities): Boolean =
    !assistant && !paneId.isNullOrBlank() && abilities.runHere

fun Session.canRunHereWith(reported: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY): Boolean =
    canRunHereWith(reported.forSession(this))
