package persona.feature.terminal

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.disabled
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.toggleableState
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JChipTokens
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.pagePadding

/** Prepared payload emitted by [TerminalLineBox] before sending to the terminal transport. */
internal data class TerminalLineBoxPayload(
    val text: String,
    val sendEnter: Boolean,
    val multiline: Boolean,
    val isSecret: Boolean,
)

private val SECRET_LINE_UNSAFE_CONTROLS = Regex("[\\u0000-\\u001f\\u007f-\\u009f]")

/**
 * Pure submission rules for [TerminalLineBox]:
 * - Secret mode strips all control characters including CR/LF, sends a single hidden line with Enter, and never logs
 *   or persists the input.
 * - Normal mode reuses [sanitizeCommandForTerminalPaste] to clean control characters and trailing newlines.
 * Returns null when nothing safe remains to send.
 */
internal fun prepareLineBoxSubmission(
    raw: String,
    secretMode: Boolean,
    multiline: Boolean,
): TerminalLineBoxPayload? {
    if (secretMode) {
        val cleaned = raw.replace(SECRET_LINE_UNSAFE_CONTROLS, "")
        if (cleaned.isEmpty()) return null
        return TerminalLineBoxPayload(
            text = cleaned,
            sendEnter = true,
            multiline = false,
            isSecret = true,
        )
    }
    val cleaned = sanitizeCommandForTerminalPaste(raw, multiline = multiline)
    if (cleaned.isEmpty()) return null
    return TerminalLineBoxPayload(
        text = cleaned,
        sendEnter = true,
        multiline = cleaned.contains('\n'),
        isSecret = false,
    )
}

/**
 * Whether [payload] can be submitted under the current read-only ([canSend]) and active-stream
 * ([canSendMultiline]) states. Multi-line payloads require an active driving stream for atomic bracketed paste,
 * matching [TerminalViewModel.sendLineBox] and [TerminalViewModel.pasteCommandWithoutEnter].
 */
internal fun canSendLineBoxPayload(
    payload: TerminalLineBoxPayload?,
    canSend: Boolean,
    canSendMultiline: Boolean,
): Boolean = canSend && payload != null && (!payload.multiline || canSendMultiline)

/**
 * Collapsible bottom line-input composer for mobile IME editing and masked password entry (aligned with Web `LineBox`).
 *
 * Security invariants for password mode:
 * - State is held strictly in transient composition memory (`remember`, never `rememberSaveable` / SharedPreferences).
 * - Autofill, autocorrect, and suggestions are disabled; `PasswordVisualTransformation` masks characters by default.
 * - Text is cleared immediately after sending, when toggling secret mode off, and on disposal; nothing is ever logged.
 */
@Composable
internal fun TerminalLineBox(
    canSend: Boolean,
    onSend: (TerminalLineBoxPayload) -> Boolean,
    onClose: () -> Unit,
    modifier: Modifier = Modifier,
    canSendMultiline: Boolean = canSend,
    initialSecretMode: Boolean = false,
    initialMultiline: Boolean = false,
) {
    // Transient in-memory state only — never use rememberSaveable so secrets never enter Android's saved state bundle.
    var text by remember { mutableStateOf("") }
    var secretMode by remember { mutableStateOf(initialSecretMode) }
    var revealSecret by remember { mutableStateOf(false) }
    var multiline by remember { mutableStateOf(initialMultiline && !initialSecretMode && canSendMultiline) }

    DisposableEffect(Unit) {
        onDispose { text = "" }
    }
    LaunchedEffect(canSend) {
        if (!canSend && secretMode) text = ""
    }
    LaunchedEffect(canSendMultiline) {
        if (!canSendMultiline && text.isEmpty()) multiline = false
    }

    val palette = PersonaTheme.palette
    val effectiveMultiline = multiline && !secretMode
    val canToggleMultiline = canSend && (canSendMultiline || multiline)
    val submission = prepareLineBoxSubmission(text, secretMode = secretMode, multiline = effectiveMultiline)
    val sendEnabled = canSendLineBoxPayload(submission, canSend = canSend, canSendMultiline = canSendMultiline)
    val multilineBlocked = canSend && !secretMode && !canSendMultiline && (effectiveMultiline || submission?.multiline == true)

    fun submit() {
        val payload = prepareLineBoxSubmission(text, secretMode = secretMode, multiline = effectiveMultiline) ?: return
        if (!canSendLineBoxPayload(payload, canSend = canSend, canSendMultiline = canSendMultiline)) return
        val sent = onSend(payload)
        if (sent) {
            text = ""
            if (secretMode) {
                revealSecret = false
                onClose()
            }
        }
    }

    val passwordToggleLabel = stringResource(R.string.terminal_line_box_password)
    val multilineToggleLabel = stringResource(R.string.terminal_line_box_multiline)

    Column(
        modifier = modifier
            .fillMaxWidth()
            .background(palette.surfaceOpaque)
            .testTag("terminal-line-box"),
    ) {
        JDivider()
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(start = pagePadding, end = Tokens.Space.xs, top = Tokens.Space.xxs),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text(
                text = stringResource(if (secretMode) R.string.terminal_line_box_password_title else R.string.terminal_line_box_title),
                style = PersonaTheme.type.labelSmall,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            JIconButton(
                icon = PersonaIcons.close,
                contentDescription = stringResource(R.string.terminal_line_box_close),
                onClick = {
                    text = ""
                    revealSecret = false
                    onClose()
                },
                modifier = Modifier.testTag("terminal-line-box-close"),
            )
        }

        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .padding(horizontal = pagePadding),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JChip(
                text = passwordToggleLabel,
                selected = secretMode,
                icon = PersonaIcons.locked,
                role = Role.Switch,
                onClick = {
                    // Always clear draft when entering or leaving password mode so plain drafts never leak into a secret prompt and secrets never leak back to plain text.
                    text = ""
                    revealSecret = false
                    if (secretMode) {
                        secretMode = false
                    } else {
                        multiline = false
                        secretMode = true
                    }
                },
                modifier = Modifier
                    .semantics {
                        role = Role.Switch
                        contentDescription = passwordToggleLabel
                        selected = secretMode
                        toggleableState = ToggleableState(secretMode)
                    }
                    .testTag("terminal-line-box-password-toggle"),
            )
            if (!secretMode) {
                JChip(
                    text = multilineToggleLabel,
                    selected = multiline,
                    muted = !canToggleMultiline,
                    role = Role.Switch,
                    onClick = if (canToggleMultiline) ({ multiline = !multiline }) else null,
                    modifier = Modifier
                        .heightIn(min = JChipTokens.height)
                        .semantics {
                            role = Role.Switch
                            contentDescription = multilineToggleLabel
                            selected = multiline
                            toggleableState = ToggleableState(multiline)
                            if (!canToggleMultiline) disabled()
                        }
                        .testTag("terminal-line-box-multiline-toggle"),
                )
            } else {
                JIconButton(
                    icon = PersonaIcons.view,
                    contentDescription = stringResource(
                        if (revealSecret) R.string.terminal_line_box_hide_secret
                        else R.string.terminal_line_box_show_secret,
                    ),
                    onClick = { revealSecret = !revealSecret },
                    selected = revealSecret,
                    tint = if (revealSecret) palette.accent else palette.ink2,
                    modifier = Modifier.testTag("terminal-line-box-reveal"),
                )
            }
        }

        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = pagePadding, vertical = Tokens.Space.xs),
            verticalAlignment = Alignment.Bottom,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JTextField(
                value = text,
                onValueChange = { updated ->
                    text = if (secretMode) updated.replace("\r", "").replace("\n", "") else updated
                },
                modifier = Modifier
                    .weight(1f)
                    .testTag("terminal-line-box-input"),
                placeholder = stringResource(
                    if (secretMode) R.string.terminal_line_box_password_placeholder
                    else if (effectiveMultiline) R.string.terminal_line_box_multiline_placeholder
                    else R.string.terminal_line_box_placeholder,
                ),
                singleLine = !effectiveMultiline,
                minLines = if (effectiveMultiline) 2 else 1,
                maxLines = if (effectiveMultiline) 4 else 1,
                enabled = canSend,
                monospace = true,
                autofill = false,
                visualTransformation = if (secretMode && !revealSecret) PasswordVisualTransformation() else VisualTransformation.None,
                keyboardOptions = KeyboardOptions(
                    keyboardType = if (secretMode) KeyboardType.Password else KeyboardType.Text,
                    autoCorrectEnabled = false,
                    imeAction = if (effectiveMultiline) ImeAction.Default else ImeAction.Send,
                ),
                keyboardActions = KeyboardActions(
                    onSend = { submit() },
                ),
            )
            JButton(
                text = stringResource(R.string.terminal_line_box_send),
                onClick = ::submit,
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                icon = PersonaIcons.send,
                enabled = sendEnabled,
                modifier = Modifier.testTag("terminal-line-box-send"),
            )
        }

        val hintText = when {
            !canSend -> stringResource(R.string.terminal_line_box_readonly_hint)
            secretMode -> stringResource(R.string.terminal_line_box_password_hint)
            !canSendMultiline -> stringResource(R.string.terminal_paste_multiline_needs_control)
            else -> stringResource(R.string.terminal_line_box_hint)
        }
        Text(
            text = hintText,
            style = PersonaTheme.type.micro,
            color = if (!canSend || multilineBlocked) palette.cautionText else palette.ink3,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier
                .fillMaxWidth()
                .padding(start = pagePadding, end = pagePadding, bottom = Tokens.Space.s),
        )
    }
}
