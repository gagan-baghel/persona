package persona.core.domain.lines

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.SessionKey

/**
 * Pure domain matcher for whether a tool step is blocked on a pending permission card, and whether a finished
 * tool result represents an approval denial rather than an ordinary command failure (parity with web
 * `web/src/lib/approval-wait.ts`, #27785, #27830, #27844).
 */
@Serializable
internal data class ApprovalDenialPrefixCatalog(
    val en: List<String> = emptyList(),
    @SerialName("zh-Hans") val zhHans: List<String> = emptyList(),
    val ja: List<String> = emptyList(),
)

internal object ApprovalDenialPrefixes {
    private const val RESOURCE_PATH = "/persona/core/domain/lines/approval-denial-prefixes.json"
    private val json = Json { ignoreUnknownKeys = true }

    val catalog: ApprovalDenialPrefixCatalog by lazy {
        val stream = ApprovalDenialPrefixes::class.java.getResourceAsStream(RESOURCE_PATH)
            ?: error("Missing approval denial prefix catalog resource: $RESOURCE_PATH")
        stream.bufferedReader(Charsets.UTF_8).use { reader ->
            json.decodeFromString<ApprovalDenialPrefixCatalog>(reader.readText())
        }
    }

    /**
     * Exact shipped agent-receipts denial prefixes (`server/internal/i18n/locales/<lang>/agent-receipts.json`,
     * `perm_prefix_owner`, `perm_prefix_dispatcher`, `perm_prefix_chain`, `perm_prefix_policy`). They are long and
     * actor-specific so an OS "Permission denied" error never matches. Timeout `perm_prefix_default` is excluded.
     */
    val all: List<String> by lazy {
        buildList {
            addAll(catalog.en)
            addAll(catalog.zhHans)
            addAll(catalog.ja)
        }
    }
}

/** Reference to one tool call checked against a single pending permission card. */
data class CallRef(
    val machineId: String? = null,
    val sessionId: String,
    /** Runtime transcript call id (`tool_use_id`), when present on the step. */
    val toolUseId: String? = null,
    /** Normalized command text for older cards that do not carry a `tool_use_id`. */
    val command: String? = null,
    /** Whether the call already has a finished result item. */
    val hasResult: Boolean,
)

/** A candidate tool call when resolving a command-only card across several identical commands. */
interface CallCandidate {
    val toolUseId: String?
    val command: String?
    val hasResult: Boolean
    /** Stable occurrence order within the transcript. */
    val order: Int?
    /** Start timestamp (ISO-8601), used for deterministic tie-breaking. */
    val useTs: String?
}

/** A tool call candidate carrying the stable step key used by the UI row. */
data class AwaitingStepCandidate(
    val key: String,
    override val toolUseId: String? = null,
    override val command: String? = null,
    override val hasResult: Boolean,
    override val order: Int? = null,
    override val useTs: String? = null,
) : CallCandidate

/** Optional machine/session filter when assigning pending permission cards to steps. */
data class AwaitingScope(
    val machineId: String? = null,
    val sessionId: String? = null,
)

private fun Interaction.isPendingPermissionCard(): Boolean =
    kind.trim().equals("permission", ignoreCase = true) && !isDisplayMirror

private fun cardCommand(ix: Interaction): String = commandFromToolInput(ix.toolInput)

private fun parseEpochMillis(iso: String?): Long =
    iso?.trim()?.takeIf(String::isNotEmpty)?.let(::parseLineInstant)?.toEpochMilli() ?: 0L

/** Normalize a Bash/exec tool input's `command` or `cmd` (string or argv array). */
fun commandFromToolInput(input: JsonElement?): String {
    val obj = input as? JsonObject ?: return ""
    val value = obj["command"] ?: obj["cmd"] ?: return ""
    return when (value) {
        is JsonArray -> value.mapNotNull { element ->
            (element as? JsonPrimitive)?.content
        }.joinToString(" ").trim()
        is JsonPrimitive -> if (value.isString) value.content.trim() else ""
        else -> ""
    }
}

/**
 * True when a tool result is an approval denial rather than an ordinary command failure.
 *
 * The structured `result.outcome?.status` (or explicit [outcomeStatus] override) wins directly (`"denied"`),
 * covering Codex `declined` and Claude local/rule/auto-mode denials without needing a hub receipt prefix.
 * Otherwise, matching is limited to error results (`isError == true`) whose text contains one of the exact shipped
 * hub denial receipt prefixes, so successful output quoting the sentence and localized OS "Permission denied" errors
 * are never mislabelled.
 */
fun resultIsApprovalDenied(result: Item?, outcomeStatus: String? = null): Boolean {
    val status = outcomeStatus ?: result?.outcome?.status
    if (status?.trim()?.equals("denied", ignoreCase = true) == true) return true
    if (result == null || result.isError != true) return false
    val text = result.text.orEmpty()
    if (text.isEmpty()) return false
    return ApprovalDenialPrefixes.all.any { prefix -> text.contains(prefix) }
}

/** Convenience helper checking whether this [ToolCall]'s result is an approval denial. */
fun ToolCall.isApprovalDenied(outcomeStatus: String? = null): Boolean =
    resultIsApprovalDenied(result?.item, outcomeStatus)

/**
 * True when a pending permission card [ix] is the one awaiting [ref].
 *
 * A finished result wins (`hasResult == true` returns `false`, so a late-arriving card removal never masks a
 * finished or denied outcome). IDs are compared only when both sides carry a non-blank `tool_use_id`; when an id
 * is missing on either side, command matching is used for unfinished calls only.
 */
fun interactionAwaitsCall(ix: Interaction, ref: CallRef): Boolean {
    if (!ix.isPendingPermissionCard()) return false
    val refSession = ref.sessionId.trim()
    if (refSession.isEmpty() || ix.sessionId.trim() != refSession) return false
    val refMachine = ref.machineId?.trim().orEmpty()
    if (refMachine.isNotEmpty() && ix.machineId.trim() != refMachine) return false
    if (ref.hasResult) return false
    val ixId = ix.toolUseId?.trim()?.takeIf(String::isNotEmpty)
    val callId = ref.toolUseId?.trim()?.takeIf(String::isNotEmpty)
    if (ixId != null && callId != null) return ixId == callId
    val command = ref.command?.trim().orEmpty()
    return command.isNotEmpty() && cardCommand(ix) == command
}

/**
 * Resolve the single call [ix] refers to among [calls].
 *
 * By default (`includeFinished == false`), finished calls are excluded. [assignAwaitingSteps] passes
 * `includeFinished = true` so a card stays pinned to its chosen call across its live -> finished transition rather
 * than jumping to an identical sibling.
 */
fun <T : CallCandidate> resolveAwaitingCall(
    ix: Interaction,
    calls: List<T>,
    includeFinished: Boolean = false,
): T? {
    if (!ix.isPendingPermissionCard()) return null
    val pool0 = if (includeFinished) calls else calls.filter { !it.hasResult }
    val ixId = ix.toolUseId?.trim()?.takeIf(String::isNotEmpty)
    if (ixId != null) {
        val byId = pool0.filter { it.toolUseId?.trim() == ixId }
        if (byId.size == 1) return byId[0]
    }
    val command = cardCommand(ix)
    if (command.isEmpty()) return null
    data class Ranked<T>(val candidate: T, val order: Int, val tsMillis: Long)
    val matches = pool0.mapIndexedNotNull { index, candidate ->
        val candidateCmd = candidate.command?.trim().orEmpty()
        if (candidateCmd != command) return@mapIndexedNotNull null
        val candidateId = candidate.toolUseId?.trim()?.takeIf(String::isNotEmpty)
        if (ixId != null && candidateId != null && candidateId != ixId) return@mapIndexedNotNull null
        Ranked(candidate, candidate.order ?: index, parseEpochMillis(candidate.useTs))
    }.sortedWith(compareBy<Ranked<T>> { it.tsMillis }.thenBy { it.order })
    if (matches.isEmpty()) return null
    if (matches.size == 1) return matches[0].candidate
    val cardAt = parseEpochMillis(ix.createdAt)
    val atOrBefore = matches.filter { it.tsMillis <= cardAt }
    val pool = if (atOrBefore.isNotEmpty()) atOrBefore else matches
    return pool.last().candidate
}

/**
 * Assign every pending permission card in [interactions] to at most one tool step in [steps], one-to-one.
 *
 * ID-bearing cards claim exact matches first; command-only cards then take their deterministic candidate via
 * [resolveAwaitingCall] without stealing an already-claimed step. Finished steps participate in pinning so a card
 * stays anchored to the call it picked once that call finishes, but only unfinished steps (`!hasResult`) are
 * returned in the awaiting set.
 */
fun assignAwaitingSteps(
    interactions: List<Interaction>,
    steps: List<AwaitingStepCandidate>,
    scope: AwaitingScope? = null,
): Set<String> {
    val awaiting = LinkedHashSet<String>()
    val claimed = HashSet<String>()
    val scopeSid = scope?.sessionId?.trim().orEmpty()
    val scopeMid = scope?.machineId?.trim().orEmpty()
    val cards = interactions.filter { ix ->
        if (!ix.isPendingPermissionCard()) return@filter false
        if (scopeSid.isNotEmpty() && ix.sessionId.trim() != scopeSid) return@filter false
        if (scopeMid.isNotEmpty() && ix.machineId.trim() != scopeMid) return@filter false
        true
    }
    val ordered = cards.sortedByDescending { !it.toolUseId.isNullOrBlank() }
    for (ix in ordered) {
        val available = steps.filter { it.key !in claimed }
        val chosen = resolveAwaitingCall(ix, available, includeFinished = true) ?: continue
        if (chosen.key.isEmpty()) continue
        claimed.add(chosen.key)
        if (!chosen.hasResult) awaiting.add(chosen.key)
    }
    return awaiting
}

/** True when [ToolCall] has a terminal result rather than an in-flight or placeholder item. */
internal fun ToolCall.hasTerminalResult(): Boolean {
    if (running) return false
    val r = result ?: return false
    val task = r.task
    if (task != null && !task.terminal) return false
    return r.kind == "tool_result" || task != null
}

/** Build [AwaitingStepCandidate] entries in occurrence order from [ToolCall] steps. */
fun candidatesFromToolCalls(calls: List<ToolCall>): List<AwaitingStepCandidate> =
    calls.mapIndexed { order, call ->
        AwaitingStepCandidate(
            key = call.id,
            toolUseId = call.use.item.toolUseId,
            command = commandFromToolInput(call.use.item.toolInput),
            hasResult = call.hasTerminalResult(),
            order = order,
            useTs = call.use.item.ts,
        )
    }

/** Collect every unique [ToolCall] across [lines] in reading order (deduplicating unfolded work steps). */
fun collectToolCalls(lines: List<ChatLine>): List<ToolCall> {
    val seen = HashSet<String>()
    val out = ArrayList<ToolCall>()
    fun record(call: ToolCall) {
        if (seen.add(call.id)) out.add(call)
    }
    for (line in lines) {
        when (line) {
            is ChatLine.Work -> line.steps.forEach { step ->
                if (step is WorkItem.Tool) record(step.call)
            }
            is ChatLine.Step -> {
                if (line.step is WorkItem.Tool) record(line.step.call)
            }
            is ChatLine.Collaboration -> record(line.call)
            else -> Unit
        }
    }
    return out
}

/** Resolve the session-scoped set of tool step IDs currently awaiting permission approval. */
fun awaitingApprovalStepIds(
    interactions: List<Interaction>,
    lines: List<ChatLine>,
    sessionKey: SessionKey,
): Set<String> {
    if (interactions.isEmpty() || lines.isEmpty()) return emptySet()
    val calls = collectToolCalls(lines)
    if (calls.isEmpty()) return emptySet()
    return assignAwaitingSteps(
        interactions = interactions,
        steps = candidatesFromToolCalls(calls),
        scope = AwaitingScope(machineId = sessionKey.machineId, sessionId = sessionKey.sessionId),
    )
}
