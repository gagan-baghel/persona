package persona.platform.notify

import persona.core.contracts.Interaction
import persona.core.contracts.NotifyEvent
import persona.core.contracts.Resolution
import persona.core.contracts.SessionKey
import persona.core.domain.answer.AnswerEntry
import persona.core.domain.answer.AnswerRequirement
import persona.core.domain.answer.ApprovalAction
import persona.core.domain.answer.ApprovalPolicy
import persona.core.domain.answer.Authentication
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerBuilder
import persona.core.domain.answer.AnswerContext
import persona.core.domain.answer.AnswerDraft
import persona.core.domain.answer.AnswerRetry
import persona.core.domain.answer.RequestExpiry
import persona.core.domain.answer.blocksQuickAllow
import persona.core.domain.answer.hasOptionPreview
import persona.core.contracts.api.QuietHours
import androidx.annotation.StringRes
import java.time.DateTimeException
import java.time.Instant
import java.time.ZoneId
import java.util.UUID

internal data class NotificationAction(
    val key: String,
    /** A question's or a dialog's own option; null when [labelRes] names a fixed button. */
    val label: String?,
    val authenticationRequired: Boolean,
    @StringRes val replyLabel: Int? = null,
    val answer: AnswerAction,
    val draft: AnswerDraft,
    val retry: AnswerRetry,
    @StringRes val labelRes: Int? = null,
)

/** Notification presentation only; action availability and authentication belong to ApprovalPolicy. */
internal object NotificationPolicy {
    fun expired(ix: Interaction, now: Instant = Instant.now()): Boolean = RequestExpiry.expired(ix.expiresAt, now)

    fun actions(ix: Interaction): List<NotificationAction> = if (ix.isSecretHandoff || ix.isSupervisorHeld) emptyList() else
        ApprovalPolicy.actions(AnswerEntry.Notification, ix.kind, locked = true).sortedBy { order(it.id) }.flatMap { policy ->
            fun action(key: String, label: String?, answer: AnswerAction, draft: AnswerDraft = AnswerDraft(), @StringRes labelRes: Int? = null) =
                NotificationAction(
                    key, label, policy.authentication != Authentication.None,
                    // A password card takes nothing typed (#1137): no box beside it where a password could go by mistake.
                    when (policy.input.takeUnless { ix.isSecretRun }) { "message" -> R.string.notify_reply_deny_reason; "feedback" -> R.string.notify_reply_feedback; else -> null },
                    answer, draft, policy.retry, labelRes,
                )
            when (policy.id) {
                // A card with fields to fill in or selectable outbound senders opens the app instead (#4987).
                ApprovalAction.Allow -> if (ix.blocksQuickAllow) emptyList()
                    else listOf(action(policy.id.wire, null, AnswerAction.Allow, labelRes = R.string.notify_action_allow))
                ApprovalAction.Deny -> listOf(action(policy.id.wire, null, AnswerAction.Deny, labelRes = R.string.notify_action_deny))
                ApprovalAction.ApproveEdits -> listOf(action(policy.id.wire, null, AnswerAction.ApproveEdits, labelRes = R.string.notify_action_approve))
                ApprovalAction.Reject -> listOf(action(policy.id.wire, null, AnswerAction.Reject, labelRes = R.string.notify_action_reject))
                ApprovalAction.ChooseOption -> when {
                    AnswerRequirement.QuestionNotIrreversible in policy.requirements && ix.reversible == false -> emptyList()
                    AnswerRequirement.SingleQuestionSingleChoice in policy.requirements ->
                        ix.questions?.singleOrNull()?.takeUnless { it.multiSelect || ix.hasOptionPreview }?.let { question ->
                            question.options.take(policy.maxOptions ?: 0).mapIndexed { index, option ->
                                action("answer.$index", option.label, AnswerAction.PickOption, AnswerDraft(optionIndex = index))
                            }
                        }.orEmpty()
                    AnswerRequirement.PlainDialogOption in policy.requirements -> ix.dialog?.takeUnless { it.multi }?.options.orEmpty()
                        .filter { it.kind == null || it.kind == "" || it.kind == "plain" }
                        .take(policy.maxOptions ?: 0).map { action("option.${it.key}", it.label, AnswerAction.ScreenOption, AnswerDraft(option = it.key)) }
                    else -> emptyList()
                }
                else -> emptyList()
            }
        }

    /**
     * Saying no on the left, yes on the right ("Deny" / "Allow", "Send back" / "Approve"), as in Android's dialogs and on the ongoing
     * notification; a question's or a terminal dialog's options keep their own order. The policy's order only keeps its
     * fixtures stable.
     */
    private fun order(id: ApprovalAction) = when (id) {
        ApprovalAction.Deny, ApprovalAction.Reject -> 0
        ApprovalAction.Allow, ApprovalAction.ApproveEdits -> 1
        else -> 2
    }

    fun resolution(ix: Interaction, key: String, reply: String?): Resolution? {
        val action = actions(ix).firstOrNull { it.key == key } ?: return null
        if (reply.orEmpty().length > 4000) return null
        if (action.replyLabel == null && !reply.isNullOrBlank()) return null
        val draft = when (action.answer) {
            AnswerAction.Deny -> action.draft.copy(message = reply.orEmpty())
            AnswerAction.Reject -> action.draft.copy(feedback = reply.orEmpty())
            else -> action.draft
        }
        return AnswerBuilder.build(ix, action.answer, draft, AnswerContext(entry = AnswerEntry.Notification)).resolution
    }

    fun suppressed(session: SessionKey, foreground: Boolean, visibleSession: SessionKey?): Boolean =
        foreground && session == visibleSession

    /**
     * The same window as the hub's quiet hours, for the one-shot fetch that has no hub-approved event. A null or
     * unreadable zone falls back to the phone's zone, which it reports as the user's zone, as on the Apple client.
     */
    fun hushForCatchUp(
        quiet: QuietHours?,
        now: Instant = Instant.now(),
        fallbackZone: ZoneId = ZoneId.systemDefault(),
    ): Boolean {
        if (quiet?.enabled != true) return false
        val start = QuietHours.minutes(quiet.start) ?: return false
        val end = QuietHours.minutes(quiet.end) ?: return false
        if (start == end) return false
        val zone = try { quiet.tz?.let(ZoneId::of) ?: fallbackZone } catch (_: DateTimeException) { fallbackZone }
        val minute = now.atZone(zone).let { it.hour * 60 + it.minute }
        return if (start < end) minute >= start && minute < end else minute >= start || minute < end
    }

    fun channel(event: NotifyEvent): String? = when (event.kind) {
        "done" -> Notifier.CH_DONE
        "reply" -> Notifier.CH_DONE // an agent still waiting on the user's answer (#5096): with its finished turn's
        // An explicit assistant reminder shows heads-up (#28878): an existing default-importance channel cannot be raised.
        "assistant" -> Notifier.CH_ALERT
        "alert" -> Notifier.CH_ALERT
        else -> null
    }

    fun session(event: NotifyEvent): SessionKey? =
        if (event.machineId.isBlank() || event.sessionId.isBlank()) null else SessionKey(event.machineId, event.sessionId)

    /** The tags of a session's result notifications (done, assistant): put away once it is seen. Its cards stay. */
    fun resultTags(session: SessionKey): List<String> = listOf("done", "assistant", "reply").map { "$it:${session.path}" }

    /**
     * The notifications [Notifier.clear] takes down when the phone is unpaired or a notification setting is turned off
     * (lock-screen details: notifications posted with details are public). Every kind [tag] gives, the request
     * notifications and their result notices (`interaction:`), and the "stopped" notice; not the ongoing status.
     */
    fun cleared(tag: String): Boolean =
        tag == "stopped" || listOf("interaction:", "failure:", "done:", "reply:", "assistant:", "alert:").any(tag::startsWith)

    /** An alert with an id keeps one tag per id (another group's id carries its suffix); one without is its own. */
    fun tag(event: NotifyEvent): String = if (event.kind == "alert") event.id?.takeIf { it.isNotEmpty() }?.let { "alert:id:$it" } ?: "alert:${UUID.randomUUID()}"
        else "${event.kind}:${SessionKey(event.machineId, event.sessionId).path}"
}
