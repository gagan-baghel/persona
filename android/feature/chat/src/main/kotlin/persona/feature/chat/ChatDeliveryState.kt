package persona.feature.chat

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import persona.core.contracts.api.DeliveryState
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.resultUnknown
import persona.core.designsystem.PendingStatus
import persona.core.designsystem.UiText
import persona.core.designsystem.operationFeedback
import persona.core.designsystem.text
import persona.core.domain.FailureReason
import persona.core.domain.mapOperationFailure

internal val DeliveryState.pendingStatus: PendingStatus?
    get() = when (this) {
        DeliveryState.Queued, DeliveryState.Sending -> PendingStatus.Sending
        DeliveryState.WaitingForNetwork -> PendingStatus.Waiting
        DeliveryState.Unknown -> PendingStatus.Unconfirmed
        DeliveryState.Verifying -> PendingStatus.Verifying
        DeliveryState.NeedsConfirmation -> PendingStatus.NeedsReview
        DeliveryState.Rejected, DeliveryState.Refused -> PendingStatus.Refused
        DeliveryState.Sent, DeliveryState.Held -> null
    }

/** [RetryNow]: one still on its way (queued, waiting for the network) tries at once (iOS's Retry Now on a waiting message). */
internal enum class DeliveryAction {
    Cancel,
    Edit,
    Retry,
    RetryNow,
    Delete,
    Discard,
    ConfirmDelivered,
    ConfirmNotDelivered,
    StopBackgroundAndSend,
}

/** Sending and restoring text into a composer require an editable chat; cleanup and delivery review do not. */
internal fun DeliveryAction.available(canSend: Boolean): Boolean = canSend ||
    this !in setOf(DeliveryAction.Edit, DeliveryAction.Retry, DeliveryAction.RetryNow, DeliveryAction.StopBackgroundAndSend)

/**
 * Cancel and edit are for what has not gone out yet; a refused message (refused by the computer, or confirmed as never
 * delivered) or one the hub turned down reached nothing either, so it can be edited (back into the box, the bubble gone)
 * or deleted outright. Cancel and Delete take the bubble away with Undo ([ChatDeliveryActions.perform]'s `removed`).
 * One whose delivery is unknown can be discarded: the phone stops asking and retrying, whatever the computer got.
 */
internal fun DeliveryState.allows(action: DeliveryAction, canSend: Boolean = true): Boolean = action.available(canSend) && when (action) {
    DeliveryAction.Cancel, DeliveryAction.RetryNow -> this == DeliveryState.Queued || this == DeliveryState.WaitingForNetwork
    DeliveryAction.Edit -> this == DeliveryState.Queued || this == DeliveryState.WaitingForNetwork || this == DeliveryState.Refused
    DeliveryAction.Delete -> this == DeliveryState.Refused || this == DeliveryState.Rejected
    DeliveryAction.Retry -> this == DeliveryState.Refused || this == DeliveryState.Rejected || this == DeliveryState.NeedsConfirmation
    DeliveryAction.Discard, DeliveryAction.ConfirmDelivered, DeliveryAction.ConfirmNotDelivered -> resultUnknown
    DeliveryAction.StopBackgroundAndSend -> false
}

/** Both the timeline and the sheet share the same in-flight guard and authoritative transitions. */
internal class ChatDeliveryActions(private val sender: MessageSender) {
    var busyIds by mutableStateOf(emptySet<String>())
        private set

    /** [removed]: the message as it was before Cancel or Delete took it off, for the toast's Undo ([MessageSender.restore]). */
    suspend fun perform(id: String, action: DeliveryAction, restore: (String) -> Unit, removed: (OutboxMessage) -> Unit = {}): Boolean {
        if (id in busyIds) return false
        val message = sender.outbox.value.firstOrNull { it.clientMessageId == id } ?: return false
        if (!message.state.allows(action)) return false
        busyIds = busyIds + id
        try {
            val changed = when (action) {
                DeliveryAction.Cancel, DeliveryAction.Edit, DeliveryAction.Delete -> sender.cancel(id)
                DeliveryAction.Retry, DeliveryAction.RetryNow -> sender.retry(id)
                DeliveryAction.Discard -> sender.discard(id)
                DeliveryAction.ConfirmDelivered -> sender.confirm(id, delivered = true)
                DeliveryAction.ConfirmNotDelivered -> sender.confirm(id, delivered = false)
                DeliveryAction.StopBackgroundAndSend -> false
            }
            if (changed && action in setOf(DeliveryAction.Edit, DeliveryAction.ConfirmNotDelivered)) restore(message.text)
            if (changed && action in setOf(DeliveryAction.Cancel, DeliveryAction.Delete)) removed(message)
            return changed
        } finally {
            busyIds = busyIds - id
        }
    }
}

/** Why the computer refused the message ([refusalText]). */
@androidx.compose.runtime.Composable
internal fun OutboxMessage.refusalReason(): String = refusalText(error, reason).text()

/**
 * Why the computer refused a message, by the hub's [code]: the chat's own words for what stops typing into a session,
 * the shared words for the other codes (the computer asleep, the session changed), then the hub's own sentence for a
 * code the app has no words for ([hubWords], in the app's language: an agy open in a terminal, #16531), as iOS and the
 * web show it, and the generic refusal when the hub gave none. Never the hub's raw code or detail.
 */
internal fun refusalText(code: String?, hubWords: String? = null): UiText = when (code) {
    "input_draft" -> UiText.Res(R.string.chat_delivery_input_draft)
    "dialog_open" -> UiText.Res(R.string.chat_delivery_dialog_open)
    "codex_not_ready" -> UiText.Res(R.string.chat_delivery_codex_not_ready)
    "codex_first_text" -> UiText.Res(R.string.chat_delivery_codex_first_text)
    "codex_waiting" -> UiText.Res(R.string.chat_delivery_codex_waiting)
    "codex_first_unconfirmed" -> UiText.Res(R.string.chat_delivery_codex_first_unconfirmed)
    "op_id_reused" -> UiText.Res(R.string.chat_delivery_op_id_reused)
    "invalid" -> UiText.Res(R.string.chat_delivery_invalid)
    // The provider does not run on this computer (docs/integrations/launchers.md "Device scope and on-demand delivery").
    "launcher_out_of_scope", "launcher_own_service" -> UiText.Res(R.string.chat_delivery_out_of_scope)
    else -> mapOperationFailure(code, "none", false).takeIf { it.reason != FailureReason.Failed }
        ?.let { operationFeedback(it).text }
        ?: hubWords?.takeIf { code != null && it.isNotBlank() }?.let(UiText::Plain)
        ?: UiText.Res(R.string.chat_delivery_refused)
}
