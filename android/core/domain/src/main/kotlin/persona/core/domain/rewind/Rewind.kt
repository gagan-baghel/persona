package persona.core.domain.rewind

import persona.core.contracts.Item
import persona.core.contracts.Session
import persona.core.contracts.api.DeliveryState
import persona.core.contracts.api.RewindReason
import persona.core.contracts.api.RewindTarget
import persona.core.domain.WithdrawnMessages
import persona.core.domain.injectedOf
import persona.core.domain.sourceOf

/**
 * "Rewind to here" (#2436) and in-place bubble editing (#18238): go back to before one of your messages.
 *
 * The node identifies a message by exact `target_item_id` when supported (headless Assistant and newer nodes), and
 * continues receiving `prompt`, `occurrence` from the end, and `prompts_after` for backwards compatibility with older
 * terminal Claude / Codex / runtime nodes.
 */
object Rewind {
    /** One message of yours as Claude lists it: the lines of one transcript entry are one message. */
    data class Prompt(val id: String, val raw: String, val imageOnly: Boolean = false)

    private fun entryOf(item: Item) = item.id.substringBefore('#')

    private fun isUserAuthored(item: Item): Boolean =
        item.role == "user" &&
            !item.withdrawn &&
            item.queued != true &&
            item.wake != true &&
            item.from.isNullOrEmpty() &&
            item.injected == null &&
            item.source?.kind.isNullOrEmpty()

    /**
     * Your messages in order. Photos alone are a message too (Claude lists them), with no text; queued, withdrawn,
     * or system-injected rows are not.
     */
    fun prompts(items: List<Item>): List<Prompt> {
        val hidden = WithdrawnMessages.hiddenItemIds(items)
        val out = ArrayList<Prompt>()
        var entry = ""
        for (item in items) {
            if (item.id in hidden || !isUserAuthored(item)) continue
            if (!(item.kind == "text" || (item.kind == "image" && item.toolUseId == null))) continue
            if (out.isNotEmpty() && entryOf(item) == entry) {
                if (item.kind == "text" && !item.text.isNullOrEmpty()) {
                    val last = out.last()
                    val combined = if (last.raw.isEmpty()) item.text!! else last.raw + "\n" + item.text
                    out[out.lastIndex] = last.copy(raw = combined, imageOnly = false)
                }
                continue
            }
            entry = entryOf(item)
            val isImageOnly = item.kind == "image"
            out += Prompt(
                id = item.id,
                raw = if (item.kind == "text") item.text.orEmpty() else "",
                imageOnly = isImageOnly,
            )
        }
        return out
    }

    /**
     * Returns the newest editable user prompt for edit-last-message, skipping withdrawn prompts (#24370) so a
     * withdrawn prompt is never recalled. Non-withdrawn image-only, truncated, injected, or cross-session tail prompts
     * still return `null` rather than silently rewinding an earlier turn.
     */
    fun lastEditablePrompt(items: List<Item>): Prompt? {
        val hidden = WithdrawnMessages.hiddenItemIds(items)
        val last = prompts(items).lastOrNull() ?: return null
        if (last.raw.isBlank() || last.imageOnly) return null
        val entry = last.id.substringBefore('#')
        val blocks = items.filter { it.id == last.id || ('#' in it.id && entryOf(it) == entry) }
        if (blocks.any {
                it.id in hidden ||
                    it.withdrawn ||
                    it.kind == "image" ||
                    it.fullSize != null ||
                    !it.from.isNullOrBlank() ||
                    injectedOf(it) != null ||
                    sourceOf(it) != null
            }
        ) return null
        return last
    }

    private fun squash(s: String) = s.replace(Regex("\\s+"), "")

    /**
     * Which message [messageId] (its first item's id, or any item id belonging to its transcript entry) stands for,
     * in the node's words; null when not found, or when it has no text and [allowImageOnly] is false.
     */
    fun target(
        items: List<Item>,
        messageId: String,
        expectedHistory: String? = null,
        reason: RewindReason = RewindReason.Rewind,
        allowImageOnly: Boolean = false,
    ): RewindTarget? {
        val all = prompts(items)
        val entryPrefix = messageId.substringBefore('#')
        val at = all.indexOfFirst { it.id == messageId }.takeIf { it >= 0 }
            ?: all.indexOfFirst { it.id.substringBefore('#') == entryPrefix }
        if (at < 0) return null
        val match = all[at]
        if (match.raw.isBlank() && !allowImageOnly) return null
        val same = squash(match.raw)
        val occurrence = if (same.isEmpty()) 1 else 1 + all.drop(at + 1).count { squash(it.raw) == same }
        return RewindTarget(
            prompt = match.raw,
            occurrence = occurrence,
            promptsAfter = all.size - 1 - at,
            targetItemId = messageId,
            expectedHistory = expectedHistory?.takeIf(String::isNotBlank),
            reason = reason,
        )
    }

    /** How many later user turns follow [messageId] in [items] (0 when it is the latest user message). */
    fun laterTurnsAfter(items: List<Item>, messageId: String): Int {
        val all = prompts(items)
        val entryPrefix = messageId.substringBefore('#')
        val at = all.indexOfFirst { it.id == messageId }.takeIf { it >= 0 }
            ?: all.indexOfFirst { it.id.substringBefore('#') == entryPrefix }
        return if (at < 0) 0 else (all.size - 1 - at).coerceAtLeast(0)
    }

    /** Whether any assistant/work items follow [messageId] (so replacing it folds at least its own reply). */
    fun hasItemsAfter(items: List<Item>, messageId: String): Boolean {
        val entryPrefix = messageId.substringBefore('#')
        val lastOfEntry = items.indexOfLast { it.id == messageId || it.id.substringBefore('#') == entryPrefix }
        return lastOfEntry >= 0 && lastOfEntry < items.lastIndex
    }

    /**
     * Why "Rewind to here" is off for a session right now: [ClaudeOnly] where the node says nothing and it is no Claude in a
     * terminal, [Unsupported] where the node says it can't (capabilities.rewind false or Assistant without rewind=true).
     */
    enum class Block(internal val editReason: EditBlockReason) {
        ClaudeOnly(EditBlockReason.Unsupported),
        Unsupported(EditBlockReason.Unsupported),
        Offline(EditBlockReason.Offline),
        Switching(EditBlockReason.Switching),
        NeedsYou(EditBlockReason.NeedsYou),
        Working(EditBlockReason.Working),
        Queued(EditBlockReason.Queued),
    }

    /** Whether any of these outbox messages is still on its way: a failed one (refused, rejected) waits for you, not the session (web `outgoing`). */
    fun outgoing(states: List<DeliveryState>): Boolean = states.any { it != DeliveryState.Rejected && it != DeliveryState.Refused }

    /**
     * Why the session cannot rewind now, null when it can ([busy]: a local send or rewind is in progress).
     * Assistant conversations are allowed only when `capabilities.rewind == true` (#18238).
     */
    fun block(
        session: Session?,
        busy: Boolean,
        assistant: Boolean = session?.assistant == true,
        localQueued: Boolean = false,
    ): Block? {
        if (session == null) return Block.ClaudeOnly
        if (session.archived || session.readOnlyReason != null || session.capabilities?.send == false ||
            session.guest || session.origin == "guest" || session.space == "guest" ||
            session.isSubagent || '@' in session.sessionId
        ) {
            return Block.Unsupported
        }
        if (assistant) {
            if (session.capabilities?.rewind != true) return Block.Unsupported
        } else {
            when (session.capabilities?.rewind) {
                false -> return Block.Unsupported
                null -> if (session.sourceKind != null || (session.agent != null && session.agent != "claude")) return Block.ClaudeOnly
                true -> Unit
            }
        }
        return session.liveRewindBlock(assistant, busy, localQueued)
    }

    /**
     * "Code and conversation" is offered: never on Assistant conversations (#18238); otherwise the node's
     * capabilities.rewind_code where it declares rewind, or both for a legacy Claude terminal (web `rewindCode`).
     */
    fun restoresCode(session: Session?): Boolean {
        if (session == null || session.assistant) return false
        return session.capabilities?.rewindCode ?: (session.capabilities?.rewind != true)
    }

    /**
     * "Branch to new chat" is offered on a reply that is a transcript line of its own (`<uuid>#<n>`): lines without a uuid are
     * `line<seq>`, which the node cannot find (web `moreActions`).
     */
    fun forkable(itemId: String): Boolean =
        itemId.contains('#') && !itemId.startsWith("line") && !itemId.startsWith("realtime-")

    /** Evaluates the shared rewind/edit eligibility contract (`spec/fixtures/rewind-edit/eligibility.json`, #18238). */
    fun evaluate(input: RewindEligibilityInput): RewindEligibility = evaluateEligibility(input)

    /** Evaluates rewind and in-place edit eligibility for a live [session] and [item]. */
    fun eligibility(
        session: Session?,
        item: Item,
        viewerRole: String = "full",
        readOnly: Boolean = false,
        localSending: Boolean = false,
        switching: Boolean = false,
        hasImages: Boolean = false,
        imageOnly: Boolean = false,
        assistant: Boolean = session?.assistant == true,
        localQueued: Boolean = false,
    ): RewindEligibility = evaluateLiveEligibility(
        session = session,
        item = item,
        viewerRole = viewerRole,
        readOnly = readOnly,
        localSending = localSending,
        switching = switching,
        hasImages = hasImages,
        imageOnly = imageOnly,
        assistant = assistant,
        localQueued = localQueued,
    )
}
