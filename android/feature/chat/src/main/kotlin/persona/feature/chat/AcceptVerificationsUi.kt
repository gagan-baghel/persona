package persona.feature.chat

import android.content.res.Resources
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JDialog
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.tasks.AcceptVerificationsBatch
import persona.core.domain.tasks.AcceptVerificationsFeedback
import persona.core.domain.tasks.AcceptVerificationsTone

internal data class AcceptVerificationsBanner(
    val message: String,
    val tone: AcceptVerificationsTone,
)

@Stable
internal class AcceptVerificationsUiState {
    var pendingConfirm by mutableStateOf<AcceptVerificationsBatch?>(null)
    var activeBatch by mutableStateOf<AcceptVerificationsBatch?>(null)
    var feedback by mutableStateOf<AcceptVerificationsBanner?>(null)
    var shownExternally by mutableStateOf(false)

    fun clearFeedback() {
        feedback = null
        shownExternally = false
    }
}

internal fun formatAcceptVerificationsFeedback(
    feedback: AcceptVerificationsFeedback,
    res: Resources,
): String = when (feedback) {
    is AcceptVerificationsFeedback.AllVerified ->
        res.getQuantityString(R.plurals.chat_accept_all_done, feedback.verified, feedback.verified)
    is AcceptVerificationsFeedback.PartialActiveWork ->
        res.getString(R.string.chat_accept_all_active, feedback.verified, feedback.remaining)
    is AcceptVerificationsFeedback.PartialOrNone -> when {
        feedback.verified > 0 && feedback.remaining > 0 ->
            res.getString(R.string.chat_accept_all_partial, feedback.verified, feedback.remaining)
        feedback.remaining > 0 ->
            res.getString(R.string.chat_accept_all_none, feedback.remaining)
        else -> res.getString(R.string.chat_accept_all_failed)
    }
    AcceptVerificationsFeedback.UnsupportedHub ->
        res.getString(R.string.chat_accept_all_unsupported)
    is AcceptVerificationsFeedback.RequestFailed ->
        res.getString(R.string.chat_accept_all_failed)
}

internal fun AcceptVerificationsTone.toFeedbackStyle(): FeedbackStyle = when (this) {
    AcceptVerificationsTone.Success -> FeedbackStyle.Success
    AcceptVerificationsTone.Info -> FeedbackStyle.Info
    AcceptVerificationsTone.Error -> FeedbackStyle.Error
}

@Composable
internal fun AcceptAllVerificationsButton(
    count: Int,
    enabled: Boolean,
    loading: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    JButton(
        text = stringResource(R.string.chat_accept_all_button, count),
        onClick = onClick,
        modifier = modifier.testTag("assistant-accept-all-verifications"),
        kind = JButtonKind.Secondary,
        size = JButtonSize.Small,
        enabled = enabled,
        loading = loading,
    )
}

@Composable
internal fun AcceptVerificationsConfirmDialog(
    batch: AcceptVerificationsBatch,
    busy: Boolean,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    JDialog(
        onDismiss = onDismiss,
        title = pluralStringResource(R.plurals.chat_accept_all_title, batch.count, batch.count),
        text = stringResource(R.string.chat_accept_all_message),
        confirm = stringResource(R.string.chat_accept_all_confirm) to onConfirm,
        confirmEnabled = !busy,
        confirmLoading = busy,
        dismissEnabled = !busy,
    )
}

@Composable
internal fun AcceptVerificationsDialogHost(
    uiState: AcceptVerificationsUiState,
    host: AssistantTaskHost,
    busy: Boolean,
    scope: CoroutineScope,
) {
    val batch = uiState.pendingConfirm ?: return
    val resources = LocalResources.current
    val appFeedback = LocalAppFeedback.current
    AcceptVerificationsConfirmDialog(
        batch = batch,
        busy = busy,
        onDismiss = { uiState.pendingConfirm = null },
        onConfirm = {
            if (busy) return@AcceptVerificationsConfirmDialog
            uiState.pendingConfirm = null
            uiState.activeBatch = batch
            uiState.clearFeedback()
            scope.launch {
                val outcome = host.tasks.acceptVerifications(batch.conversation, batch.items, host.manager)
                uiState.activeBatch = null
                if (outcome != null) {
                    val message = formatAcceptVerificationsFeedback(outcome, resources)
                    val shown = appFeedback?.notice(message, outcome.tone.toFeedbackStyle()) == true
                    uiState.shownExternally = shown
                    uiState.feedback = AcceptVerificationsBanner(message, outcome.tone)
                }
            }
        },
    )
}

@Composable
internal fun AcceptVerificationsFeedbackStrip(
    banner: AcceptVerificationsBanner,
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val (background, icon, iconTint, textColor) = when (banner.tone) {
        AcceptVerificationsTone.Success -> Quad(palette.done.tint, PersonaIcons.success, palette.positive, palette.ink)
        AcceptVerificationsTone.Info -> Quad(palette.sunken, PersonaIcons.info, palette.ink2, palette.ink)
        AcceptVerificationsTone.Error -> Quad(palette.danger.tint, PersonaIcons.error, palette.danger.dot, palette.danger.text)
    }
    Row(
        modifier = modifier
            .fillMaxWidth()
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.xs)
            .clip(PersonaTheme.shapes.controlShape)
            .background(background)
            .padding(start = Tokens.Space.m, end = Tokens.Space.xs, top = Tokens.Space.xs, bottom = Tokens.Space.xs)
            .testTag("assistant-accept-all-feedback"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JIcon(icon, decorative = true, size = Tokens.Size.iconXS, tint = iconTint)
        Text(
            text = banner.message,
            modifier = Modifier.weight(1f),
            style = PersonaTheme.type.caption,
            color = textColor,
        )
        JIconButton(
            icon = PersonaIcons.close,
            contentDescription = stringResource(R.string.chat_accept_all_dismiss_feedback),
            onClick = onDismiss,
            raised = false,
            tint = palette.ink3,
            modifier = Modifier.testTag("assistant-accept-all-feedback-dismiss"),
        )
    }
}

private data class Quad<A, B, C, D>(val first: A, val second: B, val third: C, val fourth: D)
