package persona.core.domain.compareruns

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.longOrNull
import kotlinx.serialization.json.put
import persona.core.contracts.GitReview
import persona.core.contracts.JsonCodec
import persona.core.contracts.AgentState
import persona.core.contracts.Session
import persona.core.domain.sort.AgentPreferences
import persona.core.domain.sort.AgentSession

/** Compare runs (#8916, `web/src/lib/compare-runs.ts`): 2–4 worktree runs of one New agent task, latest 20 kept per hub. */
const val COMPARE_MIN_RUNS = 2
const val COMPARE_MAX_RUNS = 4
const val COMPARE_MAX_GROUPS = 20

/** How far this device got with one run before it became a session. */
enum class CompareRunPhase(val wire: String) {
    Waiting("waiting"),
    Worktree("worktree"),
    Launched("launched"),
    Failed("failed");

    companion object {
        fun fromWire(value: String?): CompareRunPhase? = entries.firstOrNull { it.wire == value }
    }
}

/** What every run starts with: New agent's shared choices, never task words or per-run models. */
data class CompareRunSpec(
    val launcher: String,
    val agentType: String? = null,
    val inlinePrompt: Boolean = false,
    val model: String? = null,
    val effort: String? = null,
    val serviceTier: String? = null,
    val launcherDefaultEffort: Boolean = false,
    val permissionMode: String? = null,
    val host: String? = null,
    val ultracode: Boolean = false,
)

/** One run as persisted (ids and status only, never prompt text or attachments). */
data class CompareRun(
    val n: Int,
    val branch: String,
    val phase: CompareRunPhase,
    val path: String? = null,
    val workspaceId: String? = null,
    val launch: String? = null,
    val sid: String? = null,
    val error: String? = null,
)

/** One comparison group persisted per hub scope. */
data class CompareGroup(
    val id: String,
    /** Epoch ms when the comparison started. */
    val at: Long,
    /** The computer and base folder the worktrees were made from. */
    val machineId: String,
    val cwd: String,
    val spec: CompareRunSpec,
    /** Whether the start carried attachments (a retry after restart cannot restore them). */
    val attachments: Boolean = false,
    val runs: List<CompareRun>,
)

/** Process-local launch tracking for one run (analogous to Web's `AgentLaunch` in `store.launches`). */
enum class CompareLaunchPhase { Starting, Ready, Failed }

data class CompareLaunch(
    val id: String,
    val machineId: String,
    val cwd: String,
    val operationId: String,
    val firstMessageId: String? = null,
    val phase: CompareLaunchPhase = CompareLaunchPhase.Starting,
    val session: Session? = null,
    val error: String? = null,
    val uncertain: Boolean = false,
)

/** What a retry repeats: the run's turn (worktree + start) or the failed start alone under its own op id. */
enum class CompareRetryKind { Run, Launch }

/** Resolved UI status of a single run (`web/src/lib/compare-runs.ts` `RunStatus`). */
sealed interface CompareRunStatus {
    data object Waiting : CompareRunStatus
    data object Worktree : CompareRunStatus
    data object Starting : CompareRunStatus
    data object Elsewhere : CompareRunStatus
    data class Started(val session: Session) : CompareRunStatus
    data class Failed(
        val error: String,
        val retry: CompareRetryKind?,
        val uncertain: Boolean = false,
    ) : CompareRunStatus
    data class Stopped(val retry: Boolean) : CompareRunStatus
}

/** Whether a run can currently be retried from the Compare Runs screen. */
val CompareRunStatus.isRetryable: Boolean
    get() = (this is CompareRunStatus.Failed && retry != null) || (this is CompareRunStatus.Stopped && retry)

/** Inputs used to resolve a run's live [CompareRunStatus]. */
data class CompareRunContext(
    val sessions: List<Session> = emptyList(),
    val launches: Map<String, CompareLaunch> = emptyMap(),
    val active: Boolean = false,
    val holds: Boolean = false,
)

/** Runner state for one group (`useRunner`). */
data class CompareRunnerState(
    val active: Boolean = false,
    val holds: Boolean = false,
)

/** Branch diff summary state for a started run (`CompareChangesState`). */
sealed interface CompareChangesState {
    data object Loading : CompareChangesState
    data class Ready(val files: Int, val added: Int, val deleted: Int, val review: GitReview? = null) : CompareChangesState
    data class Error(val error: String) : CompareChangesState
}

/** The branch each run gets: the stem with `-1` … `-N`, never doubling trailing `-` or `/`. */
fun runBranches(base: String, count: Int): List<String> {
    val stem = base.trim().trimEnd('-', '/')
    return List(count.coerceAtLeast(0)) { index -> "$stem-${index + 1}" }
}

internal fun trimTrailingSlashes(path: String): String {
    val trimmed = path.trimEnd('/', '\\')
    return trimmed.ifEmpty { path }
}

/**
 * The session a run became: the recorded [CompareRun.sid], else a session on [machineId] whose
 * `cwd`, `workspaceCwd`, or `worktree` matches [CompareRun.path] (surviving process restarts).
 */
fun runSession(run: CompareRun, machineId: String, sessions: List<Session>): Session? {
    val machineSessions = sessions.filter { it.machineId == machineId }
    val sid = run.sid?.takeIf(String::isNotEmpty)
    if (sid != null) {
        machineSessions.firstOrNull { it.sessionId == sid }?.let { return it }
    }
    val rawPath = run.path?.takeIf(String::isNotEmpty) ?: return null
    val normalized = trimTrailingSlashes(rawPath)
    return machineSessions.firstOrNull { candidate ->
        sequenceOf(candidate.cwd, candidate.workspaceCwd, candidate.worktree)
            .filterNotNull()
            .filter(String::isNotEmpty)
            .any { trimTrailingSlashes(it) == normalized }
    }
}

/** The comparison group a [session] belongs to (by recorded sid or worktree path), if kept. */
fun groupOfSession(groups: List<CompareGroup>, session: Session): CompareGroup? {
    val single = listOf(session)
    return groups.firstOrNull { group ->
        group.machineId == session.machineId && group.runs.any { run -> runSession(run, group.machineId, single) != null }
    }
}

/** Resolves a run's live status in exact priority order (`web/src/lib/compare-runs.ts` `runStatus`). */
fun runStatus(run: CompareRun, group: CompareGroup, ctx: CompareRunContext): CompareRunStatus {
    val session = runSession(run, group.machineId, ctx.sessions)
    if (session != null) return CompareRunStatus.Started(session)
    if (run.phase == CompareRunPhase.Failed) {
        return CompareRunStatus.Failed(
            error = run.error.orEmpty(),
            retry = if (ctx.holds) CompareRetryKind.Run else null,
        )
    }
    if (run.phase == CompareRunPhase.Launched) {
        val launch = run.launch?.let(ctx.launches::get) ?: return CompareRunStatus.Elsewhere
        if (launch.phase == CompareLaunchPhase.Ready && launch.session != null) {
            return CompareRunStatus.Started(launch.session)
        }
        if (launch.phase == CompareLaunchPhase.Failed) {
            return if (launch.uncertain) {
                CompareRunStatus.Failed(error = launch.error.orEmpty(), retry = null, uncertain = true)
            } else {
                CompareRunStatus.Failed(error = launch.error.orEmpty(), retry = CompareRetryKind.Launch)
            }
        }
        return CompareRunStatus.Starting
    }
    if (ctx.active) {
        return when (run.phase) {
            CompareRunPhase.Waiting -> CompareRunStatus.Waiting
            CompareRunPhase.Worktree -> CompareRunStatus.Worktree
            CompareRunPhase.Launched -> CompareRunStatus.Starting
            CompareRunPhase.Failed -> CompareRunStatus.Failed(run.error.orEmpty(), if (ctx.holds) CompareRetryKind.Run else null)
        }
    }
    return CompareRunStatus.Stopped(retry = ctx.holds)
}

/** Prepends [group] (deduplicating by id) and caps the list at [COMPARE_MAX_GROUPS]. */
fun addCompareGroup(groups: List<CompareGroup>, group: CompareGroup): List<CompareGroup> =
    (listOf(group) + groups.filterNot { it.id == group.id }).take(COMPARE_MAX_GROUPS)

/** Updates run [runNumber] inside group [groupId] in place; no-op when either is absent. */
fun updateCompareRun(
    groups: List<CompareGroup>,
    groupId: String,
    runNumber: Int,
    transform: (CompareRun) -> CompareRun,
): List<CompareGroup> {
    val index = groups.indexOfFirst { it.id == groupId }
    if (index < 0) return groups
    val target = groups[index]
    if (target.runs.none { it.n == runNumber }) return groups
    val updated = target.copy(runs = target.runs.map { if (it.n == runNumber) transform(it) else it })
    return groups.mapIndexed { i, item -> if (i == index) updated else item }
}

/**
 * Mute predicate aligned with `OverviewModel.isVisibleUnmutedAgent` and `WorkspaceBoardModel.isSessionReviewable`:
 * builds `spaceKey` from `session.spaceName` and passes `session.key.path` first to [AgentPreferences.mutes].
 */
fun isCompareSessionMuted(session: Session, mutes: AgentPreferences): Boolean {
    val spaceKey = session.spaceName?.takeIf { it.isNotBlank() }?.let { "${session.machineId}/$it" }
    return mutes.mutes(session.key.path, spaceKey)
}

/** Whether a started run's session needs the user or awaits a reply, respecting hub view and local mutes. */
fun compareSessionAwaitsReply(session: Session, mutes: AgentPreferences): Boolean {
    val visible = session.view != null || !isCompareSessionMuted(session, mutes)
    if (!visible) return false
    return session.agentState == AgentState.NeedsYou || AgentSession(session).asksYou
}

/** Whether a started run's session is unread or just finished, respecting hub view and local mutes. */
fun compareSessionJustFinished(session: Session, mutes: AgentPreferences): Boolean {
    val visible = session.view != null || !isCompareSessionMuted(session, mutes)
    if (!visible) return false
    return session.agentState == AgentState.Unread || AgentSession(session).justFinished
}

/** Converts a loaded [GitReview] to [CompareChangesState.Ready]. */
fun compareChangesReady(review: GitReview): CompareChangesState.Ready {
    val totals = review.totals()
    return CompareChangesState.Ready(
        files = totals.files,
        added = totals.added,
        deleted = totals.deleted,
        review = review,
    )
}

/**
 * Strict persistence codec mirroring `web/src/lib/compare-runs.ts` (`loadGroups`/`readGroup`):
 * keeps ONLY known id/choice fields (never task words or attachments), drops invalid phases,
 * drops groups with fewer than [COMPARE_MIN_RUNS] valid runs, and caps at [COMPARE_MAX_GROUPS].
 */
object CompareRunsCodec {
    fun encode(groups: List<CompareGroup>): String =
        JsonArray(groups.take(COMPARE_MAX_GROUPS).map(::groupToJson)).toString()

    fun decode(raw: String?): List<CompareGroup> {
        if (raw.isNullOrBlank()) return emptyList()
        val array = try {
            JsonCodec.parseToJsonElement(raw).jsonArray
        } catch (_: Exception) {
            return emptyList()
        }
        return array.mapNotNull { (it as? JsonObject)?.let(::readGroup) }.take(COMPARE_MAX_GROUPS)
    }

    private fun str(obj: JsonObject, key: String): String? =
        (obj[key] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull?.takeIf(String::isNotEmpty)

    private fun readRun(obj: JsonObject): CompareRun? {
        val n = (obj["n"] as? JsonPrimitive)?.takeIf { !it.isString }?.intOrNull ?: return null
        val branch = (obj["branch"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull ?: return null
        val phase = CompareRunPhase.fromWire(str(obj, "phase")) ?: return null
        return CompareRun(
            n = n,
            branch = branch,
            phase = phase,
            path = str(obj, "path"),
            workspaceId = str(obj, "workspaceId"),
            launch = str(obj, "launch"),
            sid = str(obj, "sid"),
            error = str(obj, "error"),
        )
    }

    private fun readSpec(obj: JsonObject): CompareRunSpec? {
        val launcher = (obj["launcher"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull ?: return null
        return CompareRunSpec(
            launcher = launcher,
            agentType = str(obj, "agentType"),
            inlinePrompt = (obj["inlinePrompt"] as? JsonPrimitive)?.booleanOrNull == true,
            model = str(obj, "model"),
            effort = str(obj, "effort"),
            serviceTier = str(obj, "serviceTier"),
            launcherDefaultEffort = (obj["launcherDefaultEffort"] as? JsonPrimitive)?.booleanOrNull == true,
            permissionMode = str(obj, "permissionMode"),
            host = str(obj, "host"),
            ultracode = (obj["ultracode"] as? JsonPrimitive)?.booleanOrNull == true,
        )
    }

    private fun readGroup(obj: JsonObject): CompareGroup? {
        val id = str(obj, "id") ?: return null
        val at = (obj["at"] as? JsonPrimitive)?.takeIf { !it.isString }?.longOrNull ?: return null
        val mid = str(obj, "mid") ?: return null
        val cwd = (obj["cwd"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull ?: return null
        val spec = (obj["spec"] as? JsonObject)?.let(::readSpec) ?: return null
        val runsArray = obj["runs"] as? JsonArray ?: return null
        val runs = runsArray.mapNotNull { (it as? JsonObject)?.let(::readRun) }
        if (runs.size < COMPARE_MIN_RUNS) return null
        return CompareGroup(
            id = id,
            at = at,
            machineId = mid,
            cwd = cwd,
            spec = spec,
            attachments = (obj["attachments"] as? JsonPrimitive)?.booleanOrNull == true,
            runs = runs,
        )
    }

    private fun runToJson(run: CompareRun): JsonObject = buildJsonObject {
        put("n", run.n)
        put("branch", run.branch)
        put("phase", run.phase.wire)
        run.path?.takeIf(String::isNotEmpty)?.let { put("path", it) }
        run.workspaceId?.takeIf(String::isNotEmpty)?.let { put("workspaceId", it) }
        run.launch?.takeIf(String::isNotEmpty)?.let { put("launch", it) }
        run.sid?.takeIf(String::isNotEmpty)?.let { put("sid", it) }
        run.error?.takeIf(String::isNotEmpty)?.let { put("error", it) }
    }

    private fun specToJson(spec: CompareRunSpec): JsonObject = buildJsonObject {
        put("launcher", spec.launcher)
        spec.agentType?.takeIf(String::isNotEmpty)?.let { put("agentType", it) }
        if (spec.inlinePrompt) put("inlinePrompt", true)
        spec.model?.takeIf(String::isNotEmpty)?.let { put("model", it) }
        spec.effort?.takeIf(String::isNotEmpty)?.let { put("effort", it) }
        spec.serviceTier?.takeIf(String::isNotEmpty)?.let { put("serviceTier", it) }
        if (spec.launcherDefaultEffort) put("launcherDefaultEffort", true)
        spec.permissionMode?.takeIf(String::isNotEmpty)?.let { put("permissionMode", it) }
        spec.host?.takeIf(String::isNotEmpty)?.let { put("host", it) }
        if (spec.ultracode) put("ultracode", true)
    }

    private fun groupToJson(group: CompareGroup): JsonObject = buildJsonObject {
        put("id", group.id)
        put("at", group.at)
        put("mid", group.machineId)
        put("cwd", group.cwd)
        put("spec", specToJson(group.spec))
        put("attachments", group.attachments)
        put("runs", JsonArray(group.runs.map(::runToJson)))
    }
}
