package persona.core.contracts.api

import persona.core.contracts.SessionKey
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.flowOf
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** Hub hello capability announcing opening a new terminal tab in a folder (`POST /api/v1/machines/{mid}/panes` with `cwd`). */
const val PANE_CWD_FEATURE = "pane_cwd"

/** Hub hello capability announcing each computer's personal home terminal space (`POST /api/v1/machines/{mid}/panes {home, reuse}`). */
const val PANE_HOME_SPACE_FEATURE = "pane_home_space"

/**
 * The terminal browser (docs/integrations/terminal.md "Standalone terminal"): a machine's terminal hosts with their workspaces, tabs and panes,
 * agent or plain shell, and a new shell tab in a workspace. Hubs with the feature `terminal_panes` only; both calls
 * need a full device. Machine ids are the merged lists' (the app routes each call to the machine's hub group).
 */
interface TerminalPanes {
    /** Whether a paired hub lists panes (feature `terminal_panes`): the Terminal entry shows only then. */
    val available: Flow<Boolean>

    /** Whether a paired hub offers each computer's home terminal space (feature `pane_home_space`). */
    val homeSpaceAvailable: Flow<Boolean> get() = flowOf(false)

    /** Whether the hub of [machineId] lists panes; machines of a hub without the feature are not asked. */
    fun lists(machineId: String): Boolean = true

    /** Whether the hub offers `new_space`; an unknown feature list offers it. */
    fun opensNewSpaces(machineId: String): Boolean = true

    /** Whether the hub of [machineId] supports opening a new terminal tab in a folder (`pane_cwd`). */
    fun opensInFolder(machineId: String): Boolean = false

    /** Whether the hub of [machineId] supports opening or reusing a shell in the computer's home space (`pane_home_space`). */
    fun supportsHomeSpace(machineId: String): Boolean = false

    /** Whether this device can perform mutating terminal actions on [machineId]'s hub (full device, not read-only). */
    fun canWrite(machineId: String): Boolean = true

    /** `GET /api/v1/machines/{mid}/panes`. */
    suspend fun panes(machineId: String): PanesResponse

    /**
     * `POST /api/v1/machines/{mid}/panes {workspace_id, kind?}` opens a shell tab in that workspace. With no workspace
     * yet, `{kind, cwd: "~", new_space: true}` opens one in the home directory instead.
     */
    suspend fun newTab(machineId: String, workspaceId: String, kind: String? = null, cwd: String? = null): NewPaneTab

    /**
     * `POST /api/v1/machines/{mid}/panes {cwd, workspace_id?}` (docs/integrations/terminal.md "Standalone terminal"):
     * opens a shell tab in [cwd], using [workspaceId] when supplied or the host's first workspace otherwise.
     */
    suspend fun openInFolder(machineId: String, cwd: String, workspaceId: String? = null): NewPaneTab =
        newTab(machineId, workspaceId.orEmpty(), kind = null, cwd = cwd)

    /**
     * `POST /api/v1/machines/{mid}/panes {home: true, reuse, cwd?, kind?}` (docs/integrations/terminal.md "Home space"):
     * opens or reuses a plain shell in the computer's home space (My terminals). Only call when [supportsHomeSpace] is true.
     * Older nodes without `pane_home_space` return `409 node_outdated` ([HomeShellFailureKind.NodeOutdated]).
     */
    suspend fun openHomeShell(
        machineId: String,
        reuse: Boolean = true,
        cwd: String? = null,
        kind: String? = null,
    ): NewPaneTab = error("Home terminal space is unavailable")

    /** User-confirmed close of one pane, including a plain terminal. */
    suspend fun close(machineId: String, pane: String): Unit = error("Closing panes is unavailable")

    /** Full devices only. Preview first, then send only the pane ids that the user confirmed. */
    suspend fun closeFinished(machineId: String, preview: Boolean = false, panes: List<String> = emptyList()): FinishedPanes =
        error("Closing finished terminals is unavailable")

    /** `POST /api/v1/machines/{mid}/panes/split {pane, direction}` splits [pane] side-by-side or stacked. */
    suspend fun splitPane(machineId: String, pane: String, direction: PaneSplitDirection): PaneSplitResult =
        error("Splitting panes is unavailable")

    /** `POST /api/v1/machines/{mid}/panes/agent {pane, launcher}` starts an agent in a plain shell [pane]. */
    suspend fun runAgentInPane(machineId: String, pane: String, launcher: String): PaneAgentResult =
        error("Running an agent in a pane is unavailable")

    /** `POST /api/v1/machines/{mid}/panes/git {op, pane?, workspace_id?, kind?}` runs fetch, pull, or push. */
    suspend fun gitPaneAction(
        machineId: String,
        op: PaneGitOp,
        pane: String? = null,
        workspaceId: String? = null,
        kind: String? = null,
    ): PaneGitResult = error("Git actions are unavailable")

    /** `POST /api/v1/machines/{mid}/tabs/close {tab_id, kind?}` closes a whole tab and every pane in it. */
    suspend fun closeTab(machineId: String, tabId: String, kind: String? = null): Unit =
        error("Closing tabs is unavailable")

    /** `POST /api/v1/machines/{mid}/tabs/rename {tab_id, label, kind?}` renames a tab (1..80 characters). */
    suspend fun renameTab(machineId: String, tabId: String, label: String, kind: String? = null): Unit =
        error("Renaming tabs is unavailable")
}

/** What `GET /api/v1/machines/{mid}/panes` answers (server proto.PanesResponse); ids are the host's own. */
@Serializable
data class PanesResponse(val hosts: List<PaneHost> = emptyList())

/**
 * What the node's menu methods (docs/integrations/terminal.md "Node menus") do on one terminal host
 * (`server/internal/proto/panes.go` `PaneAbilities`, #17053), read from what the host implements so clients gate
 * actions on reported capabilities instead of hardcoding engine names.
 *
 * When a node sends `abilities`, omitted fields decode as `false`. An older node omits `abilities` (`null` on
 * [PaneHost]), and clients fall back to the legacy host table in `core:domain`.
 */
@Serializable
data class PaneAbilities(
    /** Workspaces and tabs can be renamed (`spaces/{wid}/rename`, `tabs/rename`; `host.Organizer`). */
    val rename: Boolean = false,
    /** One pane can be closed (`panes/close`; `host.Organizer`). */
    @SerialName("close_pane") val closePane: Boolean = false,
    /** A pane can be split (`panes/split`; `host.Splitter`). */
    val split: Boolean = false,
    /** A whole tab can be closed (`tabs/close`; `host.SlotCloser`). */
    @SerialName("close_tab") val closeTab: Boolean = false,
    /** Git Pull / Push / Fetch run in its panes' and workspaces' folders (`panes/git`). */
    val git: Boolean = false,
    /** "Run agent here" starts an agent in one of its plain shell panes (`panes/agent`). */
    @SerialName("run_here") val runHere: Boolean = false,
    /** The node keeps this computer's home space (My terminals) on this host (`panes.home`). Requires explicit announcement. */
    @SerialName("home_space") val homeSpace: Boolean = false,
)

/** One terminal host (herdr, herdr-core, Orca…) of the machine and what it can do with a pane. */
@Serializable
data class PaneHost(
    val kind: String = "",
    /** The host streams a pane's terminal; without it a pane is read once a second. */
    val stream: Boolean = false,
    /** A phone can drive a pane at its own size ("Take over"). */
    val control: Boolean = false,
    /** A shell tab can be opened in a workspace ("New tab"). */
    @SerialName("new_tab") val newTab: Boolean = false,
    val workspaces: List<PaneSpace> = emptyList(),
    val tabs: List<PaneTab> = emptyList(),
    val panes: List<PaneItem> = emptyList(),
    /** The host can make a Git worktree of a workspace's repository and open it as a workspace (`worktree.create`). */
    val worktree: Boolean = false,
    /**
     * What else the node's menu methods do on this host (`proto.PaneAbilities`, #17053); null from an older node
     * that predates `abilities`, in which case clients use the legacy host fallback table.
     */
    val abilities: PaneAbilities? = null,
)

/**
 * Closed-set role of a terminal workspace (`server/internal/proto/panes.go` `PaneSpaceRole`, #24420).
 * Unknown wire values decode as [Unknown] and are treated as ordinary workspaces for forward compatibility.
 */
enum class PaneSpaceRole {
    Ordinary,
    Home,
    Unknown;

    companion object {
        const val WIRE_HOME = "home"

        fun of(raw: String?): PaneSpaceRole = when (raw?.trim()) {
            null, "" -> Ordinary
            WIRE_HOME -> Home
            else -> Unknown
        }
    }
}

/**
 * Typed classification of a failed `POST /api/v1/machines/{mid}/panes {home: true}` request
 * (aligned with Web `openFailure` and iOS `HomeTerminalView`).
 */
enum class HomeShellFailureKind {
    /** `409 node_outdated`: the computer's Persona node does not support the home space yet. */
    NodeOutdated,
    /** `403`: this device does not have full access to open terminals. */
    Forbidden,
    /** Any other hub, network, or engine refusal. */
    Other;

    companion object {
        const val CODE_NODE_OUTDATED = "node_outdated"

        fun from(error: Throwable): HomeShellFailureKind {
            val coded = hubCodedFailure(error) ?: return Other
            return when {
                coded.status == 409 && coded.code == CODE_NODE_OUTDATED -> NodeOutdated
                coded.status == 403 -> Forbidden
                else -> Other
            }
        }
    }
}

@Serializable
data class PaneSpace(
    val id: String,
    val label: String = "",
    val number: Int? = null,
    val cwd: String? = null,
    val branch: String? = null,
    /** Wire role (`"home"` for the computer's My terminals home space; absent for ordinary workspaces). */
    val role: String? = null,
) {
    val spaceRole: PaneSpaceRole get() = PaneSpaceRole.of(role)
    val isHome: Boolean get() = spaceRole == PaneSpaceRole.Home
}

@Serializable
data class PaneTab(
    val id: String,
    @SerialName("workspace_id") val workspaceId: String = "",
    val label: String = "",
    val number: Int? = null,
)

/**
 * One pane. [terminal] is what the terminal stream calls it (`pane:<pane>`); [sessionId] is the agent session running
 * in it, which the pane opens by when there is one (it shares the stream of that session's own terminal).
 */
@Serializable
data class PaneItem(
    val pane: String,
    val terminal: String = "",
    @SerialName("tab_id") val tabId: String = "",
    @SerialName("workspace_id") val workspaceId: String = "",
    /** The kind of agent running there ("claude", "codex"…); null for a plain shell. */
    val agent: String? = null,
    /** The host's status for the agent: idle / working / blocked / done. */
    val status: String? = null,
    val title: String? = null,
    val cwd: String? = null,
    @SerialName("session_id") val sessionId: String? = null,
    /** The foreground program of a plain terminal, without reading its screen. */
    val foreground: String? = null,
    /** The stopped Agent whose terminal this was; not an Agent currently running in it. */
    @SerialName("agent_session") val agentSession: String? = null,
)

@Serializable
data class FinishedPanes(val closed: List<FinishedPane> = emptyList(), val kept: List<FinishedPane> = emptyList())

@Serializable
data class FinishedPane(
    val pane: String,
    @SerialName("session_id") val sessionId: String = "",
    @SerialName("tab_id") val tabId: String = "",
    @SerialName("workspace_id") val workspaceId: String = "",
    val why: String = "",
)

/** What `POST …/panes` opened: the new tab's pane and its terminal address. */
@Serializable
data class NewPaneTab(
    val pane: String,
    val terminal: String,
    @SerialName("tab_id") val tabId: String? = null,
)

/** Direction for `POST /api/v1/machines/{mid}/panes/split`. */
enum class PaneSplitDirection(val wire: String) {
    Right("right"),
    Down("down"),
}

/** What `POST …/panes/split` opened (`server/internal/proto/panes.go` `PaneSplitResult`). */
@Serializable
data class PaneSplitResult(
    val pane: String,
    val terminal: String,
)

/** What `POST …/panes/agent` started (`server/internal/node/node.go` `panes.agent`). */
@Serializable
data class PaneAgentResult(
    @SerialName("session_id") val sessionId: String = "",
)

/** Git operation for `POST /api/v1/machines/{mid}/panes/git`. */
enum class PaneGitOp(val wire: String) {
    Fetch("fetch"),
    Pull("pull"),
    Push("push"),
}

/** What `POST …/panes/git` did (`server/internal/proto/panes.go` `PaneGitResult`). */
@Serializable
data class PaneGitResult(
    val op: String = "",
    val outcome: String = "",
    val message: String = "",
    val output: String = "",
) {
    companion object {
        const val OUTCOME_FETCHED = "fetched"
        const val OUTCOME_UP_TO_DATE = "up_to_date"
        const val OUTCOME_PULLED = "pulled"
        const val OUTCOME_NOTHING_TO_PUSH = "nothing_to_push"
        const val OUTCOME_PUSHED = "pushed"
    }
}

/** Maximum Unicode code-point length of a tab label (`server/internal/node/panes_actions.go` `maxLabel`). */
const val MAX_TAB_LABEL_LENGTH = 80

/** Collapses whitespace runs to single spaces and trims ends, matching `node.renameTab`. */
fun normalizeTabLabel(label: String): String =
    label.trim().replace(Regex("\\s+"), " ")

/**
 * A terminal opened by pane instead of by session (docs/protocol/protocol.md "Terminal stream"): a pane with no agent has no session id,
 * so `terminal_subscribe` / `terminal_input` / `terminal_unsubscribe` and the `/screen` read take `pane:<pane id>` in
 * the place of the session id. Such a key is a [SessionKey] whose session id is the address; nothing else of a
 * session (`/keys`, sending, closing) takes it.
 */
object TerminalAddress {
    const val PREFIX = "pane:"

    fun isPane(sessionId: String): Boolean = sessionId.startsWith(PREFIX)

    /** The key a pane's terminal goes by: [terminal] as `/panes` gives it (`pane:w1:p2`), or the bare pane id. */
    fun key(machineId: String, terminal: String): SessionKey =
        SessionKey(machineId, if (isPane(terminal)) terminal else PREFIX + terminal)
}

val SessionKey.isPaneAddress: Boolean get() = TerminalAddress.isPane(sessionId)
