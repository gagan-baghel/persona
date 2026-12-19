package persona.feature.chat

import kotlinx.coroutines.CancellationException
import persona.core.contracts.AgentState
import persona.core.contracts.ImagePayload
import persona.core.contracts.Item
import persona.core.contracts.ProtocolCompatibility
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.generated.AgentPhase
import persona.core.domain.MessageContext
import persona.core.domain.injectedOf
import persona.core.domain.isInterjectContext
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.isRetryText
import persona.core.domain.sort.canSend
import persona.core.domain.sort.isBotmux
import java.util.Base64

/** Hub hello feature required for Persona assistant compaction (`POST /api/v1/assistant/conversations/{id}/compact`). */
internal const val ASSISTANT_COMPACT_FEATURE = "assistant_compact"

/** Maximum recovered lazy image size (8 MB, matching Web `MAX_IMAGE` in `web/src/lib/attachments.ts`). */
internal const val COMPACT_RESEND_MAX_IMAGE_BYTES = 8L * 1024L * 1024L

internal enum class CompactResendMode {
    Assistant,
    ClaudeTerminal,
    Agy,
}

internal data class CompactResendSupport(
    val supported: Boolean,
    val mode: CompactResendMode? = null,
)

internal data class CompactResendOptions(
    val assistant: Boolean = false,
    val hubSupportsAssistantCompact: Boolean = false,
    val hasAssistantManagement: Boolean = true,
    val blocked: Boolean = false,
    val offline: Boolean = false,
    val composerDisabled: Boolean = false,
    val routed: Boolean = false,
    val working: Boolean = false,
    val outgoing: Boolean = false,
    val stopped: Boolean = false,
)

internal data class OutgoingPayload(
    val text: String,
    val images: List<ImagePayload> = emptyList(),
)

internal data class FailedTurnCandidate(
    val textItems: List<Item>,
    val imageItems: List<Item>,
    val clientMsgId: String? = null,
    val captured: OutgoingPayload? = null,
)

internal enum class PayloadRecoveryFailure {
    Empty,
    ImagesUnavailable,
    TextUnavailable,
}

internal sealed interface ResolvedPayload {
    data class Ready(val payload: OutgoingPayload) : ResolvedPayload
    data class Failed(val reason: PayloadRecoveryFailure) : ResolvedPayload
}

/** Writable Antigravity CLI companion runtime (handles `/compact` natively via `session.send`). */
internal fun isAgyCompanion(session: Session?): Boolean =
    session != null &&
        !session.assistant &&
        session.sourceKind == "runtime" &&
        session.agent == "agy" &&
        session.host.isNullOrEmpty() &&
        !session.isBotmux &&
        session.canSend

internal fun Session.isUnavailableActivityForCompact(): Boolean {
    val isOffline = status == "offline" || agentState == AgentState.Offline
    val isWorking = status == "working" || agentState == AgentState.Working || view?.phase == AgentPhase.Working
    return isOffline || needsYou() || isWorking
}

/**
 * Determines whether "Compact and send again" can be safely offered for [session] (aligned with Web `compactResendSupport`):
 * - Blocked (setup gate), offline/manager-offline, routed to a task, currently working/sending, stopped, or unable to send: never offered.
 * - Persona assistant conversations: requires hub `assistant_compact` and `AssistantManagement`.
 * - Agent chats: live writable Claude Code terminal sessions (`sourceKind` absent) and Antigravity sessions (terminal pane
 *   or CLI companion runtime), never Codex, Antigravity Desktop, other runtimes, external hosts, botmux, offline, or `needs_you`.
 */
internal fun compactResendSupport(session: Session?, opts: CompactResendOptions): CompactResendSupport {
    if (session == null || opts.blocked || opts.offline || opts.routed || opts.working || opts.outgoing || opts.stopped) {
        return CompactResendSupport(false, null)
    }
    if (!session.canSend) return CompactResendSupport(false, null)
    val isAssistant = opts.assistant || session.assistant
    if (isAssistant) {
        return if (opts.hubSupportsAssistantCompact && opts.hasAssistantManagement) {
            CompactResendSupport(true, CompactResendMode.Assistant)
        } else {
            CompactResendSupport(false, null)
        }
    }
    if (opts.composerDisabled) return CompactResendSupport(false, null)
    if (session.isUnavailableActivityForCompact()) return CompactResendSupport(false, null)
    if (session.host == "botmux" || session.isBotmux) return CompactResendSupport(false, null)
    if (!session.sourceKind.isNullOrEmpty()) {
        return if (isAgyCompanion(session)) CompactResendSupport(true, CompactResendMode.Agy)
        else CompactResendSupport(false, null)
    }
    if (session.agent.isNullOrEmpty() || session.agent == "claude") {
        return CompactResendSupport(true, CompactResendMode.ClaudeTerminal)
    }
    if (session.agent == "agy") {
        return CompactResendSupport(true, CompactResendMode.Agy)
    }
    return CompactResendSupport(false, null)
}

private val compactViewErrorsRe = Regex("""<persona-view-errors\b[^>]*>[\s\S]*?</persona-view-errors>\s*""")
private val compactContextAttrRe = Regex("""(\w+)="([^"]*)"""")
private val compactImagePlaceholderRe = Regex("""\[Image #\d+]\s?""")

/**
 * Strips hub-only wrappers (`<persona-view-errors>`, realtime snapshot `<persona-context>`, `skill-instructions`,
 * `message-source`, interject note) while keeping all user-supplied rich content (`<persona-context>` quotes/edits/
 * forwards, `<persona-file>`, `<pasted_content>`, `<attached_images>`, slash commands, and plain text) verbatim.
 */
internal fun cleanRawUserText(raw: String, stripImagePlaceholders: Boolean): String {
    val withoutErrors = if (raw.contains("<persona-view-errors")) compactViewErrorsRe.replace(raw, "") else raw
    val blocks = ProtocolCompatibility.findContextBlocks(withoutErrors)
    val cleanedContexts = if (blocks.isEmpty()) {
        withoutErrors
    } else {
        val out = StringBuilder(withoutErrors.length)
        var prev = 0
        for (block in blocks) {
            if (block.start < prev) continue
            out.append(withoutErrors, prev, block.start)
            val drop = if (block.attributes.isBlank()) {
                true
            } else {
                val attrs = compactContextAttrRe.findAll(block.attributes).associate { it.groupValues[1] to it.groupValues[2] }
                val kind = attrs["kind"].orEmpty()
                val title = attrs["title"].orEmpty()
                kind == "skill-instructions" ||
                    kind == "message-source" ||
                    MessageContext(kind = kind, title = title, url = attrs["url"].orEmpty(), body = block.body).isInterjectContext()
            }
            if (!drop) {
                out.append(withoutErrors, block.start, block.end)
            }
            prev = block.end
        }
        out.append(withoutErrors, prev, withoutErrors.length)
        out.toString()
    }
    val final = if (stripImagePlaceholders) compactImagePlaceholderRe.replace(cleanedContexts, "") else cleanedContexts
    return final.trim()
}

private fun isPlainRetryOnly(textItems: List<Item>, imageItems: List<Item>, hasStepsOrAnswer: Boolean): Boolean {
    if (hasStepsOrAnswer || imageItems.isNotEmpty() || textItems.size != 1) return false
    val item = textItems[0]
    if (item.injected != null || injectedOf(item) != null || item.fullSize != null) return false
    val cleaned = cleanRawUserText(item.text.orEmpty(), stripImagePlaceholders = false)
    if (cleaned.isEmpty()) return false
    if (ProtocolCompatibility.hasContextTag(cleaned) ||
        ProtocolCompatibility.hasFileTag(cleaned) ||
        cleaned.contains("<attached_images>")
    ) return false
    return isRetryText(cleaned)
}

/**
 * Finds the immediately preceding non-injected user message for [tailErrorId] (reading order: oldest first).
 * - Preserves legitimate user slash commands (including `/clear`, `/review`, or a user-typed `/compact`).
 * - Skips only internal `/compact` commands tracked in [internalCompactIds] and folded bare retry-only turns.
 * - Stops at injected messages or non-segment boundaries rather than walking into unrelated earlier history.
 */
internal fun failedTurnToResend(
    lines: List<ChatLine>,
    rawItems: List<Item>,
    tailErrorId: String,
    internalCompactIds: Set<String> = emptySet(),
    captured: Map<String, OutgoingPayload> = emptyMap(),
): FailedTurnCandidate? {
    val tailIdx = lines.indexOfLast { it.id == tailErrorId }
    var i = if (tailIdx >= 0) tailIdx - 1 else lines.lastIndex
    var hasStepsOrAnswer = false
    while (i >= 0) {
        when (val line = lines[i]) {
            is ChatLine.ApiError -> i--
            is ChatLine.Work, is ChatLine.Step, is ChatLine.End, is ChatLine.Viewed -> {
                hasStepsOrAnswer = true
                i--
            }
            is ChatLine.Row -> when (line.row.type) {
                "reply", "thinking" -> {
                    hasStepsOrAnswer = true
                    i--
                }
                "user" -> {
                    val userItem = line.row.item?.item ?: return null
                    val collected = mutableListOf(userItem)
                    var prev = i - 1
                    while (prev >= 0) {
                        val before = lines[prev]
                        val beforeImages = (before as? ChatLine.UserImages)?.images?.map { it.item }
                        if (beforeImages != null && belongsToSameUserTurn(collected, beforeImages)) {
                            collected.addAll(0, beforeImages)
                            prev--
                        } else {
                            break
                        }
                    }
                    val candidate = evaluateUserGroup(collected, rawItems, hasStepsOrAnswer, internalCompactIds, captured)
                    if (candidate == UserGroupResult.Stop) return null
                    if (candidate is UserGroupResult.Found) return candidate.candidate
                    hasStepsOrAnswer = false
                    i = prev
                }
                else -> return null
            }
            is ChatLine.UserImages -> {
                val collected = line.images.map { it.item }.toMutableList()
                var prev = i - 1
                while (prev >= 0) {
                    val before = lines[prev]
                    val beforeUser = (before as? ChatLine.Row)?.takeIf { it.row.type == "user" }?.row?.item?.item
                    if (beforeUser != null && belongsToSameUserTurn(collected, listOf(beforeUser))) {
                        collected.add(0, beforeUser)
                        prev--
                    } else {
                        break
                    }
                }
                val candidate = evaluateUserGroup(collected, rawItems, hasStepsOrAnswer, internalCompactIds, captured)
                if (candidate == UserGroupResult.Stop) return null
                if (candidate is UserGroupResult.Found) return candidate.candidate
                hasStepsOrAnswer = false
                i = prev
            }
            else -> return null
        }
    }
    return null
}

private sealed interface UserGroupResult {
    data object Stop : UserGroupResult
    data object Skip : UserGroupResult
    data class Found(val candidate: FailedTurnCandidate) : UserGroupResult
}

private fun belongsToSameUserTurn(existing: List<Item>, extra: List<Item>): Boolean {
    if (existing.isEmpty() || extra.isEmpty()) return false
    val existingMsgIds = existing.mapNotNull { it.clientMsgId?.takeIf(String::isNotBlank) }.toSet()
    val extraMsgIds = extra.mapNotNull { it.clientMsgId?.takeIf(String::isNotBlank) }.toSet()
    if (existingMsgIds.isNotEmpty() && extraMsgIds.isNotEmpty()) {
        return existingMsgIds.any { it in extraMsgIds }
    }
    val existingSeqs = existing.map { it.seq }.toSet()
    return extra.any { it.seq in existingSeqs } || extra.all { it.kind == "image" } || existing.all { it.kind == "image" }
}

private fun evaluateUserGroup(
    collected: List<Item>,
    rawItems: List<Item>,
    hasStepsOrAnswer: Boolean,
    internalCompactIds: Set<String>,
    captured: Map<String, OutgoingPayload>,
): UserGroupResult {
    if (collected.isEmpty()) return UserGroupResult.Stop
    if (collected.any { it.injected != null || injectedOf(it) != null }) return UserGroupResult.Stop
    val clientMsgId = collected.firstNotNullOfOrNull { it.clientMsgId?.takeIf(String::isNotBlank) }
    if (clientMsgId != null && clientMsgId in internalCompactIds) return UserGroupResult.Skip
    val seqs = collected.map { it.seq }.toSet()
    val merged = LinkedHashMap<String, Item>()
    for (item in rawItems) {
        if (item.role != "user" || (item.kind != "text" && item.kind != "image")) continue
        val sameMsg = clientMsgId != null && item.clientMsgId == clientMsgId
        val sameSeq = item.seq in seqs && (item.clientMsgId.isNullOrBlank() || clientMsgId == null || item.clientMsgId == clientMsgId)
        if (sameMsg || sameSeq) merged[item.id] = item
    }
    for (item in collected) {
        merged.putIfAbsent(item.id, item)
    }
    val ordered = merged.values.sortedWith(chatItemOrder)
    if (ordered.any { it.injected != null || injectedOf(it) != null }) return UserGroupResult.Stop
    val textItems = ordered.filter { it.kind == "text" }
    val imageItems = ordered.filter { it.kind == "image" }
    if (isPlainRetryOnly(textItems, imageItems, hasStepsOrAnswer)) return UserGroupResult.Skip
    val capturedPayload = clientMsgId?.let(captured::get)
    return UserGroupResult.Found(FailedTurnCandidate(textItems, imageItems, clientMsgId, capturedPayload))
}

/**
 * Static check before offering "Compact and send again": returns false when no failed user message exists or when any
 * attached image item has neither inline bytes nor a lazy image endpoint to recover it from.
 */
internal fun canResendFailedTurn(candidate: FailedTurnCandidate?): Boolean {
    if (candidate == null) return false
    if (candidate.captured != null) {
        return candidate.captured.text.isNotBlank() || candidate.captured.images.isNotEmpty()
    }
    for (img in candidate.imageItems) {
        val hasBytes = !img.image?.data.isNullOrEmpty()
        val hasLazyFetch = img.image?.lazy == true && img.id.isNotBlank()
        if (!hasBytes && !hasLazyFetch) return false
    }
    if (candidate.imageItems.isNotEmpty()) return true
    if (candidate.textItems.any { it.fullSize != null }) return true
    if (candidate.textItems.isNotEmpty()) {
        return candidate.textItems.any { cleanRawUserText(it.text.orEmpty(), stripImagePlaceholders = false).isNotEmpty() }
    }
    return false
}

/**
 * Captures the complete original [OutgoingPayload] (raw text with contexts/files/attachments + full untruncated text +
 * all image bytes) before compacting. A missing attachment or truncated text aborts cleanly instead of silently dropping data.
 */
internal suspend fun resolveFailedTurnPayload(
    candidate: FailedTurnCandidate?,
    session: SessionKey,
    fetchFullText: suspend (SessionKey, Item) -> String,
    fetchImage: suspend (SessionKey, Item) -> ByteArray?,
    maxImageBytes: Long = COMPACT_RESEND_MAX_IMAGE_BYTES,
): ResolvedPayload {
    if (candidate == null) return ResolvedPayload.Failed(PayloadRecoveryFailure.Empty)
    if (candidate.captured != null) {
        val text = candidate.captured.text
        val images = candidate.captured.images.map { ImagePayload(mime = it.mime.ifBlank { "image/png" }, data = it.data) }
        return if (text.isBlank() && images.isEmpty()) ResolvedPayload.Failed(PayloadRecoveryFailure.Empty)
        else ResolvedPayload.Ready(OutgoingPayload(text, images))
    }

    val images = mutableListOf<ImagePayload>()
    for (img in candidate.imageItems) {
        val inline = img.image?.data?.takeIf { it.isNotEmpty() }
        if (inline != null) {
            val decoded = runCatching { Base64.getMimeDecoder().decode(inline) }.getOrNull()
            if (decoded == null || decoded.isEmpty() || decoded.size.toLong() > maxImageBytes) {
                return ResolvedPayload.Failed(PayloadRecoveryFailure.ImagesUnavailable)
            }
            images += ImagePayload(mime = img.image!!.mime.ifBlank { "image/png" }, data = inline)
            continue
        }
        if (img.image?.lazy != true || img.id.isBlank()) {
            return ResolvedPayload.Failed(PayloadRecoveryFailure.ImagesUnavailable)
        }
        val bytes = try {
            fetchImage(session, img)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            null
        }
        if (bytes == null || bytes.isEmpty() || bytes.size.toLong() > maxImageBytes) {
            return ResolvedPayload.Failed(PayloadRecoveryFailure.ImagesUnavailable)
        }
        images += ImagePayload(
            mime = img.image!!.mime.ifBlank { "image/png" },
            data = Base64.getEncoder().encodeToString(bytes),
        )
    }

    val textParts = mutableListOf<String>()
    for (item in candidate.textItems) {
        val raw = if (item.fullSize != null) {
            try {
                fetchFullText(session, item)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                return ResolvedPayload.Failed(PayloadRecoveryFailure.TextUnavailable)
            }
        } else {
            item.text.orEmpty()
        }
        val cleaned = cleanRawUserText(raw, stripImagePlaceholders = images.isNotEmpty())
        if (cleaned.isNotEmpty()) textParts += cleaned
    }
    val text = textParts.joinToString("\n")
    if (text.isBlank() && images.isEmpty()) return ResolvedPayload.Failed(PayloadRecoveryFailure.Empty)
    return ResolvedPayload.Ready(OutgoingPayload(text, images))
}
