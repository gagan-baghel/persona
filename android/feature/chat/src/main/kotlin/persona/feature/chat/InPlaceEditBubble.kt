package persona.feature.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import persona.core.designsystem.AppStyle
import persona.core.designsystem.InterfaceContent
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JIcon
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.UserBubbleFrame
import persona.core.designsystem.bubbleCorner
import persona.core.designsystem.icons.PersonaIcons

/**
 * In-place bubble editor rendered directly over an edited user message (#18238).
 * Uses design-system tokens across Glass, Brief, and Board, keeps the bottom composer draft untouched,
 * shows Track A plain-language notice, and keeps Cancel / Send single-line and non-wrapping.
 */
@Composable
internal fun InPlaceEditBubble(
    session: InPlaceEditSession,
    onDraftChange: (String) -> Unit,
    onCancel: () -> Unit,
    onSubmit: (confirmAfterBranchChange: Boolean) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val style = PersonaTheme.style
    val editing = session.phase as? InPlaceEditPhase.Editing ?: return
    val shape = when (style) {
        AppStyle.Glass -> RoundedCornerShape(Tokens.Radius.Standard.bubble.bubbleCorner)
        AppStyle.Brief -> PersonaTheme.shapes.cardShape
        AppStyle.Board -> PersonaTheme.shapes.controlShape
    }
    val containerFill = when (style) {
        AppStyle.Glass -> palette.surface
        AppStyle.Brief -> palette.statusSurface
        AppStyle.Board -> palette.surface
    }
    val borderStroke = Tokens.Size.line
    val borderColor = when {
        editing.error != null -> palette.danger.dot
        style == AppStyle.Brief -> palette.ink2
        else -> palette.accent
    }
    val noticeText = when {
        session.assistant && session.laterTurns > 0 ->
            pluralStringResource(R.plurals.chat_edit_notice_assistant_turns, session.laterTurns, session.laterTurns)
        session.assistant ->
            stringResource(R.string.chat_edit_notice_assistant_single)
        session.laterTurns > 0 ->
            pluralStringResource(R.plurals.chat_edit_notice_agent_turns, session.laterTurns, session.laterTurns)
        else ->
            stringResource(R.string.chat_edit_notice_agent_single)
    }

    val focus = remember { FocusRequester() }
    LaunchedEffect(session.itemId) { val _ = runCatching { focus.requestFocus() } }

    Column(
        modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.sm)
            .clip(shape)
            .background(containerFill)
            .border(borderStroke, borderColor, shape)
            .padding(Tokens.Space.m)
            .testTag("in-place-edit-bubble-${session.itemId}"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JTextField(
            value = session.draftText,
            onValueChange = onDraftChange,
            modifier = Modifier.fillMaxWidth().testTag("in-place-edit-input").focusRequester(focus),
            placeholder = stringResource(R.string.chat_edit_input_placeholder),
            minLines = 2,
            maxLines = 8,
            isError = editing.error != null,
            autofill = false,
            readingContent = true,
        )
        if (session.hasImages) {
            InterfaceContent {
                Row(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    JIcon(
                        icon = PersonaIcons.photo,
                        contentDescription = null,
                        size = Tokens.Size.markS,
                        tint = palette.ink3,
                        decorative = true,
                    )
                    Text(
                        text = stringResource(R.string.chat_edit_keeps_images),
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                    )
                }
            }
        }
        InterfaceContent {
            Text(
                text = noticeText,
                style = PersonaTheme.type.caption,
                color = palette.ink2,
                modifier = Modifier.testTag("in-place-edit-notice"),
            )
        }
        editing.error?.let { message ->
            InterfaceContent {
                Text(
                    text = message,
                    style = PersonaTheme.type.caption,
                    color = palette.danger.text,
                    modifier = Modifier.testTag("in-place-edit-error"),
                )
            }
        }
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            JButton(
                text = stringResource(R.string.chat_edit_cancel),
                onClick = onCancel,
                modifier = Modifier.testTag("in-place-edit-cancel"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
            )
            JButton(
                text = stringResource(
                    if (editing.branchChangedWarning) R.string.chat_edit_send_anyway else R.string.chat_edit_send,
                ),
                onClick = { onSubmit(editing.branchChangedWarning) },
                modifier = Modifier.testTag("in-place-edit-send"),
                kind = JButtonKind.Primary,
                size = JButtonSize.Small,
                enabled = session.isDirty,
            )
        }
    }
}

/** Optimistic updating bubble shown while Phase 1 (rewind) and Phase 2 (send) are executing (#18238). */
@Composable
internal fun InPlaceEditUpdatingBubble(
    text: String,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    UserBubbleFrame(
        modifier = modifier.testTag("in-place-edit-updating"),
        own = true,
        faded = true,
        footer = {
            InterfaceContent {
                Row(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    JSpinner(Modifier.size(Tokens.Size.markS), color = palette.ink3)
                    Text(
                        text = stringResource(R.string.chat_edit_updating),
                        style = PersonaTheme.type.micro,
                        color = palette.ink2,
                        maxLines = 1,
                        softWrap = false,
                    )
                }
            }
        },
    ) {
        Text(
            text = text,
            style = PersonaTheme.type.body,
            color = palette.ink,
        )
    }
}

/**
 * Recoverable Phase 2 failure bubble: shown when `rewind` succeeded but `POST …/messages` failed.
 * Keeps the edited text and offers "Retry send" without ever re-running `rewind` (#18238).
 */
@Composable
internal fun InPlaceEditSendFailedBubble(
    text: String,
    error: String,
    onRetrySend: () -> Unit,
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    Column(
        modifier = modifier.fillMaxWidth().testTag("in-place-edit-send-failed"),
        horizontalAlignment = Alignment.End,
    ) {
        UserBubbleFrame(own = true, faded = true) {
            Text(
                text = text,
                style = PersonaTheme.type.body,
                color = palette.ink,
            )
        }
        InterfaceContent {
            Column(
                modifier = Modifier.fillMaxWidth().padding(bottom = Tokens.Space.xs),
                horizontalAlignment = Alignment.End,
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = error,
                    style = PersonaTheme.type.caption,
                    color = palette.danger.text,
                    modifier = Modifier.testTag("in-place-edit-send-error"),
                )
                Spacer(Modifier.height(Tokens.Space.xxs))
                Row(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    JButton(
                        text = stringResource(R.string.chat_edit_dismiss),
                        onClick = onDismiss,
                        modifier = Modifier.testTag("in-place-edit-dismiss"),
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                    )
                    JButton(
                        text = stringResource(R.string.chat_edit_retry_send),
                        onClick = onRetrySend,
                        modifier = Modifier.testTag("in-place-edit-retry-send"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.retry,
                    )
                }
            }
        }
    }
}
