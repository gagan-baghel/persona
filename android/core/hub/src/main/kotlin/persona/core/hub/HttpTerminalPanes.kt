package persona.core.hub

import persona.core.contracts.GroupKeys
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.FinishedPanes
import persona.core.contracts.api.MAX_TAB_LABEL_LENGTH
import persona.core.contracts.api.NewPaneTab
import persona.core.contracts.api.PANE_CWD_FEATURE
import persona.core.contracts.api.PANE_HOME_SPACE_FEATURE
import persona.core.contracts.api.PaneAgentResult
import persona.core.contracts.api.PaneGitOp
import persona.core.contracts.api.PaneGitResult
import persona.core.contracts.api.PaneSplitDirection
import persona.core.contracts.api.PaneSplitResult
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.TerminalPanes
import persona.core.contracts.api.normalizeTabLabel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.map
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response

/**
 * The terminal browser's calls on one hub (docs/integrations/terminal.md "Standalone terminal"), with that hub's plain machine ids.
 * [request] is the pairing's connection: it waits for the route, adds the token and turns refusals into [HubFailure].
 */
class HttpTerminalPanes internal constructor(
    override val available: Flow<Boolean>,
    override val homeSpaceAvailable: Flow<Boolean> = flowOf(false),
    private val writable: () -> Boolean = { true },
    private val paneCwd: () -> Boolean = { true },
    private val paneHomeSpace: () -> Boolean = { false },
    private val request: suspend (String, String, RequestBody?, Long?) -> Response,
) : TerminalPanes {
    constructor(connection: OkHttpHubConnection) : this(
        available = connection.serverFeatures.map { TERMINAL_PANES in it },
        homeSpaceAvailable = connection.serverFeatures.map { HOME_SPACE in it },
        writable = { connection.currentHello.value?.hello?.readOnly != true },
        paneCwd = { PANE_CWD in connection.serverFeatures.value },
        paneHomeSpace = { HOME_SPACE in connection.serverFeatures.value },
        request = { path, method, body, timeout ->
            connection.request(path, method, body, readTimeoutSeconds = timeout)
        },
    )

    override fun opensInFolder(machineId: String): Boolean = paneCwd()

    override fun supportsHomeSpace(machineId: String): Boolean = paneHomeSpace()

    override fun canWrite(machineId: String): Boolean = writable()

    override suspend fun panes(machineId: String): PanesResponse =
        request(panesPath(machineId), "GET", null, null).use { JsonCodec.decodeFromString(body(it)) }

    override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?): NewPaneTab {
        val payload = newTabBody(workspaceId, kind, cwd).toString().toRequestBody(JSON_MEDIA_TYPE)
        // The hub gives the node 30 s to open the tab (without taking the computer's focus).
        return request(panesPath(machineId), "POST", payload, ACTION_TIMEOUT_SECONDS).use { JsonCodec.decodeFromString(body(it)) }
    }

    override suspend fun openInFolder(machineId: String, cwd: String, workspaceId: String?): NewPaneTab {
        val trimmedCwd = cwd.trim()
        require(trimmedCwd.isNotEmpty()) { "cwd is required" }
        val payload = openInFolderBody(trimmedCwd, workspaceId).toString().toRequestBody(JSON_MEDIA_TYPE)
        return request(panesPath(machineId), "POST", payload, ACTION_TIMEOUT_SECONDS).use { JsonCodec.decodeFromString(body(it)) }
    }

    override suspend fun openHomeShell(
        machineId: String,
        reuse: Boolean,
        cwd: String?,
        kind: String?,
    ): NewPaneTab {
        val payload = homeShellBody(reuse, cwd, kind).toString().toRequestBody(JSON_MEDIA_TYPE)
        return request(panesPath(machineId), "POST", payload, ACTION_TIMEOUT_SECONDS).use { JsonCodec.decodeFromString(body(it)) }
    }

    override suspend fun close(machineId: String, pane: String) {
        postPaneAction(machineId, "close", buildJsonObject { put("pane", pane) }).use { body(it) }
    }

    override suspend fun closeFinished(machineId: String, preview: Boolean, panes: List<String>): FinishedPanes {
        require(preview || panes.isNotEmpty())
        val payload = buildJsonObject {
            if (preview) put("preview", true) else put("panes", panes.joinToString(","))
        }
        // The hub allows 60 s to recheck every candidate's foreground program, as on iOS.
        return postPaneAction(machineId, "close_finished", payload, timeout = CLOSE_FINISHED_TIMEOUT_SECONDS)
            .use { JsonCodec.decodeFromString(body(it)) }
    }

    override suspend fun splitPane(machineId: String, pane: String, direction: PaneSplitDirection): PaneSplitResult {
        val trimmedPane = pane.trim()
        require(trimmedPane.isNotEmpty()) { "pane is required" }
        val payload = buildJsonObject {
            put("pane", trimmedPane)
            put("direction", direction.wire)
        }
        return postPaneAction(machineId, "split", payload, timeout = ACTION_TIMEOUT_SECONDS)
            .use { JsonCodec.decodeFromString(body(it)) }
    }

    override suspend fun runAgentInPane(machineId: String, pane: String, launcher: String): PaneAgentResult {
        val trimmedPane = pane.trim()
        val trimmedLauncher = launcher.trim()
        require(trimmedPane.isNotEmpty()) { "pane is required" }
        require(trimmedLauncher.isNotEmpty()) { "launcher is required" }
        val payload = buildJsonObject {
            put("pane", trimmedPane)
            put("launcher", trimmedLauncher)
        }
        // Hub timeout for panes/agent is 120 s (server/internal/hub/panes.go).
        return postPaneAction(machineId, "agent", payload, timeout = RUN_AGENT_TIMEOUT_SECONDS)
            .use { JsonCodec.decodeFromString(body(it)) }
    }

    override suspend fun gitPaneAction(
        machineId: String,
        op: PaneGitOp,
        pane: String?,
        workspaceId: String?,
        kind: String?,
    ): PaneGitResult {
        val trimmedPane = pane?.trim()?.takeIf(String::isNotEmpty)
        val trimmedWorkspace = workspaceId?.trim()?.takeIf(String::isNotEmpty)
        val trimmedKind = kind?.trim()?.takeIf(String::isNotEmpty)
        require(trimmedPane != null || trimmedWorkspace != null) { "pane or workspace_id is required" }
        val payload = buildJsonObject {
            put("op", op.wire)
            trimmedPane?.let { put("pane", it) }
            trimmedWorkspace?.let { put("workspace_id", it) }
            trimmedKind?.let { put("kind", it) }
        }
        // Hub timeout for panes/git is 90 s (server/internal/hub/panes.go).
        return postPaneAction(machineId, "git", payload, timeout = GIT_TIMEOUT_SECONDS)
            .use { JsonCodec.decodeFromString(body(it)) }
    }

    override suspend fun closeTab(machineId: String, tabId: String, kind: String?) {
        val trimmedTab = tabId.trim()
        require(trimmedTab.isNotEmpty()) { "tab_id is required" }
        val payload = buildJsonObject {
            put("tab_id", trimmedTab)
            kind?.trim()?.takeIf(String::isNotEmpty)?.let { put("kind", it) }
        }
        postTabAction(machineId, "close", payload, timeout = ACTION_TIMEOUT_SECONDS).use { body(it) }
    }

    override suspend fun renameTab(machineId: String, tabId: String, label: String, kind: String?) {
        val trimmedTab = tabId.trim()
        val normalizedLabel = normalizeTabLabel(label)
        require(trimmedTab.isNotEmpty()) { "tab_id is required" }
        require(normalizedLabel.isNotEmpty()) { "label is required" }
        require(normalizedLabel.codePointCount(0, normalizedLabel.length) <= MAX_TAB_LABEL_LENGTH) {
            "label exceeds $MAX_TAB_LABEL_LENGTH characters"
        }
        val payload = buildJsonObject {
            put("tab_id", trimmedTab)
            put("label", normalizedLabel)
            kind?.trim()?.takeIf(String::isNotEmpty)?.let { put("kind", it) }
        }
        postTabAction(machineId, "rename", payload, timeout = ACTION_TIMEOUT_SECONDS).use { body(it) }
    }

    private suspend fun postPaneAction(
        machineId: String,
        action: String,
        payload: JsonObject,
        timeout: Long = ACTION_TIMEOUT_SECONDS,
    ): Response = request(
        "${panesPath(machineId)}/$action",
        "POST",
        payload.toString().toRequestBody(JSON_MEDIA_TYPE),
        timeout,
    )

    private suspend fun postTabAction(
        machineId: String,
        action: String,
        payload: JsonObject,
        timeout: Long = ACTION_TIMEOUT_SECONDS,
    ): Response = request(
        "${tabsPath(machineId)}/$action",
        "POST",
        payload.toString().toRequestBody(JSON_MEDIA_TYPE),
        timeout,
    )

    private fun body(response: Response): String {
        if (!response.isSuccessful) throw HubFailure.from(response)
        return response.body?.string().orEmpty()
    }

    companion object {
        /** The hub's feature for `/machines/{mid}/panes` and the `pane:` terminal address. */
        const val TERMINAL_PANES = "terminal_panes"
        const val NEW_SPACE = "pane_new_space"
        const val PANE_CWD = PANE_CWD_FEATURE
        const val HOME_SPACE = PANE_HOME_SPACE_FEATURE
        private val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()

        /** Matches hub `nodeActions` deadlines plus client margin (`server/internal/hub/panes.go`). */
        const val ACTION_TIMEOUT_SECONDS = 35L
        const val CLOSE_FINISHED_TIMEOUT_SECONDS = 70L
        const val GIT_TIMEOUT_SECONDS = 100L
        const val RUN_AGENT_TIMEOUT_SECONDS = 130L

        /** An unknown feature list offers the action, as on the other clients. */
        fun offersNewSpace(features: Set<String>) = features.isEmpty() || NEW_SPACE in features
    }
}

private fun normalizedMachineId(machineId: String): String =
    GroupKeys.raw(machineId.trim()).trim().also { require(it.isNotEmpty()) { "machine_id is required" } }

/** `/api/v1/machines/{mid}/panes`, with any secondary hub namespace stripped and machine id encoded as one segment. */
internal fun panesPath(machineId: String): String = HttpUrl.Builder().scheme("https").host("example.com")
    .addPathSegment("api").addPathSegment("v1").addPathSegment("machines")
    .addPathSegment(normalizedMachineId(machineId)).addPathSegment("panes")
    .build().encodedPath

/** `/api/v1/machines/{mid}/tabs`, with any secondary hub namespace stripped and machine id encoded as one segment. */
internal fun tabsPath(machineId: String): String = HttpUrl.Builder().scheme("https").host("example.com")
    .addPathSegment("api").addPathSegment("v1").addPathSegment("machines")
    .addPathSegment(normalizedMachineId(machineId)).addPathSegment("tabs")
    .build().encodedPath

/** A workspace tab, or a home-directory shell when the host has no workspace yet. */
internal fun newTabBody(workspaceId: String, kind: String?, cwd: String?): JsonObject = buildJsonObject {
    require(workspaceId.isNotBlank() || !cwd.isNullOrBlank())
    if (workspaceId.isNotBlank()) put("workspace_id", workspaceId)
    if (!kind.isNullOrBlank()) put("kind", kind)
    if (!cwd.isNullOrBlank()) put("cwd", cwd)
    if (workspaceId.isBlank() && !cwd.isNullOrBlank()) put("new_space", true)
}

/** Open Terminal Here (`POST …/panes {cwd, workspace_id?}`): never sends `new_space` so nodes with `pane_cwd` alone work. */
internal fun openInFolderBody(cwd: String, workspaceId: String?): JsonObject = buildJsonObject {
    require(cwd.isNotBlank())
    put("cwd", cwd)
    workspaceId?.trim()?.takeIf(String::isNotEmpty)?.let { put("workspace_id", it) }
}

/** Home space shell (`POST …/panes {home: true, reuse, cwd?, kind?}`): never sends `workspace_id` or `new_space`. */
internal fun homeShellBody(reuse: Boolean, cwd: String? = null, kind: String? = null): JsonObject = buildJsonObject {
    put("home", true)
    put("reuse", reuse)
    cwd?.trim()?.takeIf(String::isNotEmpty)?.let { put("cwd", it) }
    kind?.trim()?.takeIf(String::isNotEmpty)?.let { put("kind", it) }
}
