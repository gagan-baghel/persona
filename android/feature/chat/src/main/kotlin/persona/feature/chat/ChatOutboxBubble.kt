package persona.feature.chat

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.semantics
import kotlinx.coroutines.delay
import persona.core.contracts.api.DeliveryState
import persona.core.designsystem.JAction
import persona.core.designsystem.JIcon
import persona.core.designsystem.JMenu
import persona.core.designsystem.PendingStatus
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.SharedMotion
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

/** Grace window before a healthy online send reveals its outer clock mark. */
internal const val SEND_MARK_DELAY_MS = 500L

/**
 * The mark before an unsent message's bubble on Glass (iOS `PendingBubble`): a quiet clock while it sends (including
 * while freshly queued or within the reconnect/connect send grace); a clock with a small menu while it waits for the
 * network; a red mark with a small menu once it did not go (refused, or turned down). A delivery the phone has to check
 * keeps Android's status line, and a delivered one has no mark.
 */
internal enum class OutboxMark { Sending, Waiting, Failed }

internal fun outboxMark(state: DeliveryState): OutboxMark? = when (state) {
    DeliveryState.Queued, DeliveryState.Sending -> OutboxMark.Sending
    DeliveryState.WaitingForNetwork -> OutboxMark.Waiting
    DeliveryState.Refused, DeliveryState.Rejected -> OutboxMark.Failed
    DeliveryState.Held, DeliveryState.Sent, DeliveryState.Unknown, DeliveryState.Verifying, DeliveryState.NeedsConfirmation -> null
}

/** Glass draws [state] as iOS's bubble: one with a [OutboxMark], or one delivered and waiting for the chat history. */
internal fun drawsAsPendingBubble(state: DeliveryState): Boolean = state == DeliveryState.Sent || outboxMark(state) != null

/** The mark's menu actions for [mark]: Edit, Retry now and Don't send while it waits; Resend and Delete once it failed. */
internal fun outboxMarkActions(mark: OutboxMark, canSend: Boolean = true): List<DeliveryAction> = when (mark) {
    OutboxMark.Sending -> emptyList()
    OutboxMark.Waiting -> listOf(DeliveryAction.Edit, DeliveryAction.RetryNow, DeliveryAction.Cancel)
    OutboxMark.Failed -> listOf(DeliveryAction.Retry, DeliveryAction.Delete)
}.filter { it.available(canSend) }

/**
 * The mark's menu actions for a concrete [state]: adds [DeliveryAction.Edit] wherever [DeliveryState.allows] permits
 * pulling the unsent message back into the composer (WaitingForNetwork and Refused, matching Brief and Board).
 */
internal fun outboxMarkActions(state: DeliveryState, canSend: Boolean = true): List<DeliveryAction> = when (outboxMark(state)) {
    OutboxMark.Sending, null -> emptyList()
    OutboxMark.Waiting -> listOf(DeliveryAction.Edit, DeliveryAction.RetryNow, DeliveryAction.Cancel)
    OutboxMark.Failed -> listOf(DeliveryAction.Edit, DeliveryAction.Retry, DeliveryAction.Delete)
}.filter { state.allows(it, canSend) }

/**
 * An unsent message on Glass, as iOS's `PendingBubble`: its [OutboxMark] in the outer gutter before the bubble,
 * delayed [SEND_MARK_DELAY_MS] while sending online and hidden once accepted by the hub; immediate while waiting or
 * failed. A tap on the waiting/failed mark opens the small menu ([outboxMarkActions], also TalkBack's actions); the
 * bubble stays solid while sending and dims only while waiting or after it failed. Its long press is the bubble's own
 * (Copy, Select, Share, Edit when editable, then Don't send or Delete). [onAction] null: a read-only chat, the mark has no menu.
 */
@Composable
internal fun OutboxBubble(
    text: String,
    id: String,
    state: DeliveryState,
    busy: Boolean,
    canSend: Boolean = true,
    accepted: Boolean = false,
    bubbleModifier: Modifier = Modifier,
    onAction: ((DeliveryAction) -> Unit)?,
) {
    val mark = outboxMark(state)
    var sendingRevealed by remember(id, mark, accepted) { mutableStateOf(false) }
    LaunchedEffect(id, mark, accepted) {
        if (mark == OutboxMark.Sending && !accepted) {
            delay(SEND_MARK_DELAY_MS)
            sendingRevealed = true
        }
    }
    val visibleMark = when {
        mark == null -> null
        mark == OutboxMark.Sending && (accepted || !sendingRevealed) -> null
        else -> mark
    }
    Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        UserBubble(text, id, state, faded = mark == OutboxMark.Waiting || mark == OutboxMark.Failed,
            leading = visibleMark?.let { { OutboxMarkButton(it, state, busy, canSend, onAction, fadeIn = it == OutboxMark.Sending) } },
            bubbleModifier = bubbleModifier)
        if (mark == OutboxMark.Waiting) Text(PendingStatus.Waiting.localizedLabel, style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2, maxLines = 1)
    }
}

@Composable
private fun OutboxMarkButton(
    mark: OutboxMark,
    state: DeliveryState,
    busy: Boolean,
    canSend: Boolean,
    onAction: ((DeliveryAction) -> Unit)?,
    fadeIn: Boolean = false,
) {
    val palette = PersonaTheme.palette
    val res = LocalResources.current
    var open by remember { mutableStateOf(false) }
    var appeared by remember(mark, fadeIn) { mutableStateOf(!fadeIn) }
    LaunchedEffect(mark, fadeIn) {
        if (fadeIn) appeared = true
    }
    val markAlpha by animateFloatAsState(
        targetValue = if (appeared) 1f else 0f,
        animationSpec = if (PersonaTheme.reduceMotion) SharedMotion.instant() else SharedMotion.reveal(),
        label = "outboxMarkAlpha",
    )
    val actions = if (onAction == null || busy) emptyList() else outboxMarkActions(state, canSend)
    fun label(action: DeliveryAction) = res.getString(when (action) {
        DeliveryAction.Edit -> R.string.chat_delivery_edit
        DeliveryAction.RetryNow -> R.string.chat_outbox_retry_now
        DeliveryAction.Cancel -> R.string.chat_outbox_dont_send
        DeliveryAction.Retry -> R.string.chat_outbox_resend
        else -> R.string.chat_delivery_delete
    })
    val spoken = if (!canSend && mark != OutboxMark.Sending) PendingStatus.Refused.localizedLabel else when (mark) {
        OutboxMark.Sending -> PendingStatus.Sending.localizedLabel
        OutboxMark.Waiting -> stringResource(R.string.chat_outbox_waiting_spoken)
        OutboxMark.Failed -> stringResource(R.string.chat_outbox_failed_spoken)
    }
    Box(
        Modifier.size(Tokens.MinTouch.android).clip(CircleShape)
            .then(if (actions.isEmpty()) Modifier else Modifier.clickable(role = Role.Button) { open = true })
            .padding(end = Tokens.Space.s)
            .graphicsLayer { alpha = markAlpha }
            .semantics {
                contentDescription = spoken
                if (actions.isNotEmpty()) customActions = actions.map { action ->
                    CustomAccessibilityAction(label(action)) { onAction?.invoke(action); true }
                }
            },
        contentAlignment = Alignment.CenterEnd,
    ) {
        when (mark) {
            OutboxMark.Sending -> JIcon(PersonaIcons.time, null, size = Tokens.Size.markS, tint = palette.ink3, decorative = true)
            OutboxMark.Waiting -> JIcon(PersonaIcons.time, null, size = Tokens.Size.markS, tint = palette.ink2, decorative = true)
            OutboxMark.Failed -> JIcon(PersonaIcons.errorFilled, null, size = Tokens.Size.iconXS, tint = palette.danger.dot, decorative = true)
        }
        JMenu(open, { open = false }, actions.map { action ->
            val icon = when (action) {
                DeliveryAction.Edit -> PersonaIcons.edit
                DeliveryAction.Cancel, DeliveryAction.Delete -> PersonaIcons.delete
                else -> PersonaIcons.retry
            }
            JAction(label(action), icon,
                destructive = action == DeliveryAction.Cancel || action == DeliveryAction.Delete) { onAction?.invoke(action) }
        })
    }
}
