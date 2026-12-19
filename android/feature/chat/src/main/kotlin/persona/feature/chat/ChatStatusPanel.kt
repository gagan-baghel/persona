package persona.feature.chat

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import persona.core.contracts.Session
import persona.core.contracts.UndeliveredMessage
import persona.core.contracts.api.ComposerDelivery
import persona.core.contracts.api.DeliveryState
import persona.core.contracts.api.MessageSendReceipt
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.resultUnknown
import persona.core.designsystem.*
import persona.core.domain.lines.ChatLine

/**
 * Whether an outbox bubble in [ChatPageReaderContent] already renders its own immediate sending badge: Brief / Board's
 * [OutboxStatus] [PendingStatus.Sending] badge. Glass delays its outer sending clock by 500ms, so Glass keeps the
 * immediate status line as the single home for "Sending..." and hands off in place to "Processing...".
 */
internal fun outboxShowsSendingIndicator(
    deliveryState: DeliveryState,
    receipt: MessageSendReceipt?,
    glass: Boolean,
): Boolean = if (glass && drawsAsPendingBubble(deliveryState)) {
    false
} else {
    deliveryState.pendingStatus == PendingStatus.Sending ||
        (deliveryState.pendingStatus == null && receipt?.state == "sending")
}

/**
 * Status line at an Assistant conversation's message-list tail: suppresses [StatusLineState.submitting] once a visible
 * outbox bubble already renders a sending indicator, while keeping [StatusLineState.processing] until a visible work
 * row takes over, [StatusLineState.unconfirmed] receipts, and the no-bubble fallback before the message enters the outbox.
 */
internal fun assistantChatFooterStatus(
    status: StatusLineState,
    messages: List<OutboxMessage>,
    composerDeliveries: Map<String, ComposerDelivery>,
    sendReceipts: List<MessageSendReceipt>,
    keptMessages: List<UndeliveredMessage>,
    glass: Boolean,
    workStarted: Boolean = false,
): StatusLineState? {
    val hasSendingBubble = messages.any { message ->
        val deliveryState = effectiveOutboxState(message.state, composerDeliveries[message.clientMessageId]?.state)
        val receipt = sendReceipts.lastOrNull { it.clientMessageId == message.clientMessageId }
        outboxShowsSendingIndicator(deliveryState, receipt, glass)
    }
    val showProcessing =
        status.processing && !workStarted && keptMessages.none { it.hasDeliveryReason }
    val showUnconfirmed = status.unconfirmed && sendReceipts.isNotEmpty()
    val effective =
        if (hasSendingBubble || showProcessing || showUnconfirmed) status.copy(submitting = false) else status
    val show = effective.submitting || showProcessing || showUnconfirmed
    return effective.takeIf { show }
}

internal fun assistantListTailStatus(
    status: StatusLineState,
    renderStyle: ChatRenderStyle,
    lines: List<ChatLine>,
    glass: Boolean,
    messages: List<OutboxMessage>,
    composerDeliveries: Map<String, ComposerDelivery>,
    sendReceipts: List<MessageSendReceipt>,
    keptMessages: List<UndeliveredMessage>,
): StatusLineState? {
    if (renderStyle != ChatRenderStyle.Assistant) return null
    // Every style renders live ticking WorkGroup rows for Assistant turns, so any live work line takes over the receipt.
    val liveWorkShown = lines.any { (it is ChatLine.Work && it.live) || (it is ChatLine.Collaboration && it.live) }
    return assistantChatFooterStatus(status, messages, composerDeliveries, sendReceipts, keptMessages, glass,
        workStarted = liveWorkShown)
}

@Composable
internal fun OutboxStatus(
    message: OutboxMessage, busy: Boolean, onAction: ((DeliveryAction) -> Unit)?,
    receipt: persona.core.contracts.api.MessageSendReceipt? = null,
    canSend: Boolean = true,
    onDetails: (() -> Unit)? = null,
) {
    var retryConfirmation by remember(message.clientMessageId) { mutableStateOf(false) }
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        val pending = message.state.pendingStatus
        if (pending != null) PendingBadge(pending, reason = message.refusalReason())
        else if (receipt?.state == "sending") PendingBadge(PendingStatus.Sending)
        else Text(stringResource(persona.core.designsystem.R.string.designsystem_message_processing),
            style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        if (onAction != null) Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            if (message.state.allows(DeliveryAction.Cancel)) {
                JButton(kind = JButtonKind.Secondary, size = JButtonSize.Small, text = stringResource(R.string.chat_delivery_cancel), onClick = { onAction(DeliveryAction.Cancel) }, enabled = !busy)
            }
            if (message.state.allows(DeliveryAction.Cancel) && message.state.allows(DeliveryAction.Edit, canSend))
                JButton(kind = JButtonKind.Secondary, size = JButtonSize.Small, text = stringResource(R.string.chat_delivery_edit), onClick = { onAction(DeliveryAction.Edit) }, enabled = !busy)
            if (message.state.allows(DeliveryAction.Retry, canSend)) JButton(kind = JButtonKind.Secondary, size = JButtonSize.Small, text = stringResource(R.string.chat_delivery_retry), onClick = {
                if (message.state.resultUnknown) retryConfirmation = true else onAction(DeliveryAction.Retry)
            }, enabled = !busy)
            // Nothing of a refused message reached the computer: it can simply go.
            if (message.state.allows(DeliveryAction.Delete))
                JButton(kind = JButtonKind.Secondary, size = JButtonSize.Small, text = stringResource(R.string.chat_delivery_delete), onClick = { onAction(DeliveryAction.Delete) }, enabled = !busy)
            if (message.state.resultUnknown && onDetails != null)
                JButton(kind = JButtonKind.Secondary, size = JButtonSize.Small, text = stringResource(R.string.chat_delivery_check), onClick = onDetails, enabled = !busy)
            if (message.state.allows(DeliveryAction.Discard))
                JButton(kind = JButtonKind.Secondary, size = JButtonSize.Small, text = stringResource(R.string.chat_delivery_discard), onClick = { onAction(DeliveryAction.Discard) }, enabled = !busy)
        }
    }
    val canConfirmResend = canSend && message.state.resultUnknown && message.state.allows(DeliveryAction.Retry, canSend)
    LaunchedEffect(canConfirmResend) { if (!canConfirmResend) retryConfirmation = false }
    if (retryConfirmation && canConfirmResend) JDialog(onDismiss = { retryConfirmation = false }, title = stringResource(R.string.chat_delivery_resend_title),
        text = stringResource(R.string.chat_delivery_resend_text),
        confirm = stringResource(R.string.chat_delivery_resend_confirm) to { retryConfirmation = false; onAction?.invoke(DeliveryAction.Retry) },
        confirmEnabled = !busy, dismiss = stringResource(R.string.chat_delivery_resend_dismiss) to { retryConfirmation = false })
}

/** Keep session state and secondary facts on one line; details open in the status sheet. */
@Composable
internal fun ChatSessionStatusLine(
    state: StatusLineState, session: Session?, recordedDuration: Long?, tools: Int,
    onDetails: () -> Unit, terminal: (() -> Unit)?, draftSaveError: String? = null,
    /** The header shows the loop and background work (Glass, #4339 C8): their chips are not repeated here. */
    activityInHeader: Boolean = false,
) {
    val chips = listOfNotNull(
        session?.queued?.takeIf { it.isNotEmpty() }?.let { stringResource(R.string.chat_status_chip_queued, it.size) },
        session?.loop?.takeIf { !activityInHeader }?.let { stringResource(R.string.chat_status_loop) },
        session?.takeUnless { activityInHeader }?.let { backgroundRunningCount(it, java.time.Instant.now()) }
            ?.takeIf { it > 0 }?.let { stringResource(R.string.chat_status_chip_background, it) },
        draftSaveError?.let { stringResource(R.string.chat_status_draft_failed) },
    )
    // The header's title line says the state, once (#3957; iOS shows none above its composer): this line keeps only what
    // the header does not say, the facts and an unconfirmed delivery, and is gone without them. The header's title still
    // opens the status sheet it opened.
    StatusLine(state, chips = chips, onClick = { onDetails() }, sayState = false)
}
