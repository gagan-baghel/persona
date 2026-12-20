package persona.core.domain.tasks

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import persona.core.contracts.Item
import persona.core.contracts.JsonCodec
import persona.core.contracts.MessageSource
import persona.core.contracts.ProtocolCompatibility
import persona.core.contracts.canonicalMcpToolName
import persona.core.contracts.stripToolResultTimestampHeaders
import persona.core.domain.injectedOf
import persona.core.domain.isPersonaTool
import persona.core.domain.plainMarkdown
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.isTurnInterrupt

/**
 * Folding the main conversation's background rounds (#4314, docs/assistant/assistant.md "Background rounds"): a round
 * that another conversation, a scheduled task or a follow-up started is drawn as one line the user can open. Display
 * only: every line stays in the transcript, under that line. [open] holds the fold lines the user opened (the chat's
 * open-line set); [reveal] is an item a search or a link lands on, whose round is drawn open. [rounds]: background rounds
 * fold (the main conversation with the hub's switch on); without it only supervision rounds fold, on Glass
 * ([AssistantConversation.project]'s `inline`, iOS `SupervisionRecordLine`). A routed internal card review
 * ([InternalCardReview], web #22683) folds whatever [rounds] says.
 */
data class BackgroundFolding(
    val open: Set<String> = emptySet(),
    val reveal: String? = null,
    val rounds: Boolean = true,
    /**
     * Unified heterogeneous coalescing (#35466): consecutive folded rounds and server background folds merge into one
     * compact summary row with a total and category breakdown instead of one row per round. Defaults off so the
     * established per-round projection and its tests keep their exact output; the main/direction chat enables it.
     */
    val unified: Boolean = false,
    /** Live pending approval/decision/plan signals for settled-approval collapse under [unified]. */
    val active: ActivePendingSignals? = null,
    /** Leader (direction) focused view: untitled follow-ups stay visible there, matching the web classifier. */
    val leaderFocused: Boolean = false,
) {
    companion object {
        /** The source a folded supervision round stands under: drawn "Handled in the background" (iOS `SupervisionRecordLine`). */
        val supervision = MessageSource("supervision")

        /** The message sources whose rounds fold (the web's `supervisionRound`, widened by #4314). */
        val kinds = setOf("conversation", "followup", "patrol")

        /**
         * The source of a round's first input when that round folds, else null. A follow-up folds only as a scheduled
         * one: never a usage-limit continuation or a wake-up (they carry on the user's own exchange), and never one
         * without a title (nothing to say which task ran).
         */
        fun sourceOf(item: Item): MessageSource? {
            val source = persona.core.domain.sourceOf(item)?.takeIf { !it.ownerVisible && it.kind in kinds } ?: return null
            if (source.kind != "followup") return source
            val injected = persona.core.domain.injectedOf(item)
            if (injected?.kind == "limit_continue" || injected?.state in setOf("limit_continue", "wake")) return null
            return source.takeIf { !it.title.isNullOrBlank() }
        }

        /** The id of the line that stands for the round [roundId] (its first input's id). */
        fun lineId(roundId: String): String = "bg-$roundId"

        /** Whether conversation [sessionId] is the main conversation or one of the hub's leader (direction) conversations. */
        fun supervisesConversation(sessionId: String, main: String?, leaders: Set<String> = emptySet()): Boolean {
            if (sessionId.isBlank()) return false
            if (!main.isNullOrBlank() && sessionId == main) return true
            return sessionId in leaders
        }

        /**
         * Whether conversation [sessionId] folds its background rounds (#4314, #6595): the main conversation or one of
         * the hub's leader (direction) conversations, while the switch is on. A hub that omits the switch means on;
         * an ordinary side conversation never folds.
         */
        fun foldsConversation(sessionId: String, main: String?, on: Boolean, leaders: Set<String>): Boolean =
            on && supervisesConversation(sessionId, main, leaders)
    }
}

/**
 * One folded background round, drawn as one muted line, `<source> · Reported from the background` (`· Working in the background…`
 * while [live]); while [open] its [lines] follow it unchanged.
 */
data class BackgroundRound(
    val id: String, val source: MessageSource, val live: Boolean, val open: Boolean, val lines: List<ChatLine>,
    val summary: BackgroundSummary? = null,
) {
    /** A quiet supervision round (Glass), drawn "Handled in the background" rather than with a source mention. */
    val supervision: Boolean get() = source.kind == BackgroundFolding.supervision.kind

    /** A routed internal card review ([InternalCardReview]), drawn "Reviewed background card (…)"; [MessageSource.title] is the card's source. */
    val cardReview: Boolean get() = source.kind == InternalCardReview.KIND
}

/** The row localizes review verdicts; other outcomes retain the wording recorded in the transcript. */
data class BackgroundSummary(val text: String, val verdict: ReviewStage? = null, val round: Int? = null)

internal fun backgroundSummary(items: List<Item>, results: Map<String, Item>, source: MessageSource): BackgroundSummary? {
    fun prose(raw: String?): String? = raw?.takeIf(String::isNotBlank)?.let {
        val text = plainMarkdown(ProtocolCompatibility.stripContextBlocks(it, " ", trimTrailingWhitespace = true))
        val points = text.codePointCount(0, text.length)
        (if (points > 96) text.substring(0, text.offsetByCodePoints(0, 95)).trimEnd() + "…" else text)
            .takeIf(String::isNotBlank)
    }
    var review: BackgroundSummary? = null
    for (use in items.asReversed()) {
        if (use.kind != "tool_use") continue
        val result = use.toolUseId?.let(results::get)
        if (result?.isError == true) continue
        val receipt = summaryReceipt(result)
        val args = use.toolInput as? JsonObject
        when (supervisionTool(use.toolName)) {
            "supervision_finish" -> {
                val text = prose(stringField(receipt, "summary")) ?: prose(stringField(args, "summary"))
                if (text != null) return BackgroundSummary(text)
            }
            "task_review" -> if (review == null && result != null) {
                val verdict = stringField(args, "verdict")?.let(::reviewVerdictStage)
                val title = prose(stringField(receipt, "task_title") ?: stringField(receipt, "title") ?: stringField(args, "task_title"))
                val round = ((receipt?.get("round") ?: args?.get("round")) as? JsonPrimitive)?.intOrNull?.takeIf { it > 0 }
                if (verdict != null && title != null) review = BackgroundSummary(title, verdict, round)
            }
        }
    }
    if (review != null) return review
    for (item in items.asReversed()) {
        val injected = injectedOf(item)?.takeUnless { it.state == "supervise" } ?: continue
        for (candidate in listOf(injected.line, injected.title)) {
            val summary = prose(candidate)?.takeUnless { it == source.title }
            if (summary != null) return BackgroundSummary(summary)
        }
    }
    return prose(backgroundReply(items)?.text)?.let { BackgroundSummary(it) }
}

private fun summaryReceipt(result: Item?): JsonObject? =
    result?.text?.let { runCatching { JsonCodec.parseToJsonElement(stripToolResultTimestampHeaders(it)) as? JsonObject }.getOrNull() }

/** Only Persona's visibility tools, not similarly named tools of another MCP server (web `supervisionTool`). */
fun supervisionTool(rawName: String?): String? {
    val name = rawName?.let(::canonicalMcpToolName)
    val bare = if (name != null && name.startsWith("mcp__") && isPersonaTool(name)) name.substringAfterLast("__") else name
    return bare?.takeIf { it in setOf("notify_user", "ask_user", "supervision_finish", "task_review") }
}

/** Bare Persona tool name for any first-party tool, so the unified classifier can see urgent_call / task_plan too. */
internal fun personaBareToolName(rawName: String?): String? {
    val name = rawName?.let(::canonicalMcpToolName) ?: return null
    return if (name.startsWith("mcp__") && isPersonaTool(name)) name.substringAfterLast("__") else name
}

/** Whether an `ask_user` call is still waiting for the owner (no result yet, or in the live pending sets). */
fun isActiveAskUserCall(
    use: Item,
    result: Item?,
    active: ActivePendingSignals?,
): Boolean {
    if (result == null) return true
    val id = use.toolUseId
    if (id != null && active?.activeToolUseIds?.contains(id) == true) return true
    val interactionId = result.text?.let { receiptInteractionId(it) }
    return interactionId != null && active?.activeInteractionIds?.contains(interactionId) == true
}

private fun receiptInteractionId(rawText: String): String? = runCatching {
    JsonCodec.parseToJsonElement(stripToolResultTimestampHeaders(rawText)) as? JsonObject
}.getOrNull()?.get("interaction_id")?.let { (it as? JsonPrimitive)?.contentOrNull }

/** Explicit P1 notify without the owner's own words is background news, not a ring (web `backgroundNewsNotice`). */
private fun backgroundNewsNotice(input: JsonObject?): Boolean =
    stringField(input, "push_level") == "P1" && stringField(input, "owner_quote") == null

/**
 * Single-pass scan of a round for owner-visible signals vs a settled approval/plan. Returns `"owner"` when the round
 * must stay expanded (fail-visible), `"settled"` when an ask/plan resolved and may collapse as settled approval, or
 * null when the round carries neither signal. Ports web `roundSignal`.
 */
fun roundSignal(
    items: List<Item>,
    results: Map<String, Item>,
    active: ActivePendingSignals?,
): String? {
    var settled = false
    for (it in items) {
        // The unified path replaces supervisionVisible's whole-round promotion with this signal scan, so it must keep
        // the injected level="user" supervision fail-visible rule (#35946 follow-up; docs/android/android.md).
        if (it.supervisionUser == true || it.fold?.supervisionUser == true ||
            persona.core.domain.sourceOf(it)?.ownerVisible == true || isTurnInterrupt(it) ||
            it.modelRefusal != null ||
            injectedOf(it)?.let { injected -> injected.state == "supervise" && injected.level == "user" } == true
        ) return "owner"
        if (it.kind != "tool_use") continue
        val name = personaBareToolName(it.toolName) ?: continue
        val input = it.toolInput as? JsonObject
        val result = it.toolUseId?.let(results::get)
        if (name == "urgent_call") return "owner"
        if (name == "ask_user") {
            if (isActiveAskUserCall(it, result, active)) return "owner"
            if (result?.isError != true) settled = true
            continue
        }
        if (result?.isError == true) continue
        if (name == "task_plan") {
            if (result == null) return "owner"
            val receipt = summaryReceipt(result)
            val planId = stringField(receipt, "plan_id") ?: stringField(receipt, "id")
            if (planId != null && active?.activePlanIds?.contains(planId) == true) return "owner"
            settled = true
            continue
        }
        if (name == "notify_user") {
            if (backgroundNewsNotice(input)) continue
            return "owner"
        }
        if (name == "supervision_finish") {
            if (stringField(input, "visibility") == "user" || stringField(summaryReceipt(result ?: it), "visibility") == "user") return "owner"
        } else if (name == "task_review") {
            val verdict = stringField(input, "verdict")
            if (verdict == "needs_user") return "owner"
            if (verdict == "accepted") {
                val userCheck = (input?.get("user_check") as? JsonPrimitive)?.booleanOrNull == true
                val backgroundReceipt = stringField(summaryReceipt(result ?: it), "background")?.toBooleanStrictOrNull() == true
                if (userCheck || !backgroundReceipt) return "owner"
            }
        } else if (name == "ask_escalate" && stringField(summaryReceipt(result ?: it), "background") != "true") {
            return "owner"
        }
    }
    return if (settled) "settled" else null
}

/**
 * The unified category a folded background round belongs to (#35466), or null when fail-visible rules keep it open.
 * [source] is the round's provenance source; [active] carries live pending cards. A round whose only owner signal is
 * a now-settled ask/plan is classified [BackgroundFoldCategories.SETTLED_APPROVAL].
 */
fun unifiedRoundCategory(
    ordered: List<Item>,
    results: Map<String, Item>,
    source: MessageSource?,
    active: ActivePendingSignals?,
    leaderFocused: Boolean = false,
): String? {
    if (ordered.isEmpty()) return null
    // Interruptions and refusals are terminal and always stay expanded (roundSignal marks them owner).
    val signal = roundSignal(ordered, results, active)
    if (signal == "owner") return null
    val firstInput = ordered.firstOrNull { it.role == "user" && it.kind == "text" }
    val injected = firstInput?.let(::injectedOf)
    val sourceKind = source?.kind
    var category: String? = when {
        sourceKind == BackgroundFolding.supervision.kind ||
            (source == null && injected?.state == "supervise") -> BackgroundFoldCategories.SUPERVISION
        sourceKind == "conversation" -> BackgroundFoldCategories.CONVERSATION
        sourceKind == "patrol" || sourceKind == "followup" -> {
            // Usage-limit continuations and wakes carry on the owner's exchange and never fold; untitled follow-ups
            // stay visible in the leader focused view (web backgroundFoldCategory).
            if (injected?.kind == "limit_continue" || injected?.state in setOf("limit_continue", "limit_fallback", "wake")) null
            else if (leaderFocused && sourceKind == "followup" && source.title.isNullOrBlank()) null
            else BackgroundFoldCategories.PATROL
        }
        sourceKind == "scheduled_task" || sourceKind == "routine" || sourceKind == "schedule" ->
            BackgroundFoldCategories.SCHEDULED_TASK
        injected?.kind == "extension_event" ->
            if (injected.state == "info") BackgroundFoldCategories.EXTENSION else null
        injected?.kind == "task_notice" ->
            if (injected.state == "done") BackgroundFoldCategories.NOTICE else null
        sourceKind == "notice" -> BackgroundFoldCategories.NOTICE
        sourceKind == InternalCardReview.KIND -> BackgroundFoldCategories.INTERNAL_REVIEW
        else -> null
    }
    if (category == null) return null
    return if (signal == "settled") BackgroundFoldCategories.SETTLED_APPROVAL else category
}


/**
 * Whether a round must stay shown (web `supervisionVisible`, #1988): it told or asked the user something (a successful
 * `ask_user` / `notify_user`, or an `ask_user` still waiting while the round runs), ended in a task review verdict card
 * (`accepted` / `needs_user`), finished its supervision with user visibility, the hub's fold says so, or the round's
 * injected supervision is marked `level="user"`. A finished round with a final reply also stays shown unless it
 * successfully finished silent. Arguments alone never prove success. [results] maps a tool call's id to its result.
 */
fun supervisionVisible(ordered: List<Item>, results: Map<String, Item>, live: Boolean): Boolean {
    if (ordered.any {
            it.supervisionUser == true || it.fold?.supervisionUser == true || persona.core.domain.sourceOf(it)?.ownerVisible == true ||
                injectedOf(it)?.let { injected -> injected.state == "supervise" && injected.level == "user" } == true
        }) return true
    var silent = false
    for (use in ordered) {
        if (use.kind != "tool_use") continue
        val name = supervisionTool(use.toolName) ?: continue
        val result = use.toolUseId?.let(results::get)
        if (result == null) {
            // ask_user waits for a person before it has a result; never bury its pending answer card.
            if (name == "ask_user" && live) return true
            continue
        }
        if (result.isError == true) continue
        when (name) {
            "task_review" -> if (stringField(use.toolInput as? JsonObject, "verdict") in setOf("accepted", "needs_user")) return true
            "supervision_finish" -> {
                // A failed or malformed receipt does not decide visibility.
                val receipt = summaryReceipt(result)
                when (stringField(receipt, "visibility")) {
                    "user" -> return true
                    "silent" -> silent = true
                }
            }
            else -> return true
        }
    }
    return !live && !silent && backgroundReply(ordered) != null
}

private fun backgroundReply(ordered: List<Item>): Item? {
    val last = ordered.lastOrNull {
        isAnswerText(it) || it.kind == "tool_use" || it.kind == "thinking" || it.kind == "fold" ||
            it.wake == true || it.modelRefusal != null || isTurnInterrupt(it)
    } ?: return null
    return last.takeIf { isAnswerText(it) && it.narration != true && it.codexHeartbeatQuiet != true }
}

private fun isAnswerText(item: Item): Boolean =
    item.role == "assistant" && item.kind == "text" && !item.text.isNullOrBlank()

private fun stringField(obj: JsonObject?, key: String): String? =
    (obj?.get(key) as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull

/** A group of Needs you rows under the conversation that supervises them ([conversation]: its session id). */
data class NeedsYouGroup(val conversation: String, val entries: List<NeedsYouEntry>)

/**
 * Needs you grouped by supervising conversation (#4314): while folding is on and the task rows come from more than one
 * conversation (a to-do's `origin`), one group per conversation, [conversation]'s own first and the others in the order
 * their first row comes. A row that is not a task, and a task without an origin, is [conversation]'s. Rows keep their
 * order within a group, and the rows are the same ones: the count does not change. Otherwise one group, as before.
 */
fun needsYouGroups(needsYou: List<NeedsYouEntry>, conversation: String, folded: Boolean): List<NeedsYouGroup> {
    fun owner(entry: NeedsYouEntry): String =
        (entry as? NeedsYouEntry.Task)?.todo?.origin?.takeIf(String::isNotBlank) ?: conversation
    val origins = needsYou.filterIsInstance<NeedsYouEntry.Task>().map(::owner).distinct()
    if (!folded || origins.size < 2) return listOf(NeedsYouGroup(conversation, needsYou))
    val byOwner = needsYou.groupBy(::owner)
    val order = listOf(conversation) + byOwner.keys.filter { it != conversation }
    return order.map { NeedsYouGroup(it, byOwner[it].orEmpty()) }
}
