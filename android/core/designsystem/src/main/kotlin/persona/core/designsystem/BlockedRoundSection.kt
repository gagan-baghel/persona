package persona.core.designsystem

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.designsystem.icons.PersonaIcons

/**
 * Displays a blocked decision round (`delivery == "blocked"`, #25490 / #25534 / #25571):
 * shows the recorded [chosen] answer verbatim (never stripping Markdown), optional blocking terminal dialog
 * detail, and offers only **Send again**, **Open terminal** (when a terminal target is available), and
 * **Don't handle** (handing the recorded answer to the supervisor).
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun BlockedRoundSection(
    chosen: String,
    modifier: Modifier = Modifier,
    dialog: String? = null,
    reason: String? = null,
    enabled: Boolean = true,
    sendingAgain: Boolean = false,
    declining: Boolean = false,
    onSendAgain: (() -> Unit)? = null,
    onOpenTerminal: (() -> Unit)? = null,
    onDontHandle: (() -> Unit)? = null,
    testTagPrefix: String = "blocked-round",
) {
    val palette = PersonaTheme.palette
    val needsTone = palette.needsYou
    val type = PersonaTheme.type
    val shape = PersonaTheme.shapes.controlShape
    val busy = sendingAgain || declining
    val bannerText = if (chosen.isNotBlank()) {
        stringResource(R.string.designsystem_blocked_round_recorded, chosen)
    } else {
        stringResource(R.string.designsystem_blocked_round_recorded_generic)
    }

    Column(
        modifier = modifier.fillMaxWidth().testTag("$testTagPrefix-section"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clip(shape)
                .background(needsTone.tint)
                .border(Tokens.Size.line, palette.line, shape)
                .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.sm)
                .testTag("$testTagPrefix-banner"),
            verticalAlignment = Alignment.Top,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JIcon(
                PersonaIcons.error,
                decorative = true,
                size = Tokens.Size.iconXS,
                tint = needsTone.text,
                modifier = Modifier.padding(top = Tokens.Space.xxs),
            )
            Column(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                Text(
                    text = bannerText,
                    style = type.callout,
                    color = needsTone.text,
                    modifier = Modifier.testTag("$testTagPrefix-chosen"),
                )
                val trimmedDialog = dialog?.trim()?.takeIf(String::isNotEmpty)
                val trimmedReason = reason?.trim()?.takeIf(String::isNotEmpty)
                if (trimmedDialog != null) {
                    Text(
                        text = stringResource(R.string.designsystem_blocked_round_dialog_open, trimmedDialog),
                        style = type.caption,
                        color = palette.ink2,
                        modifier = Modifier.testTag("$testTagPrefix-dialog"),
                    )
                } else if (trimmedReason != null) {
                    Text(
                        text = stringResource(R.string.designsystem_recorded_answer_refused_reason, trimmedReason),
                        style = type.caption,
                        color = palette.ink2,
                        modifier = Modifier.testTag("$testTagPrefix-reason"),
                    )
                }
            }
        }

        if (onSendAgain != null || onOpenTerminal != null || onDontHandle != null) {
            FlowRow(
                modifier = Modifier.fillMaxWidth().testTag("$testTagPrefix-actions"),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                if (onSendAgain != null) {
                    JButton(
                        text = stringResource(R.string.designsystem_blocked_round_send_again),
                        onClick = onSendAgain,
                        modifier = Modifier.testTag("$testTagPrefix-send-again"),
                        kind = JButtonKind.Primary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.send,
                        enabled = enabled && !busy,
                        loading = sendingAgain,
                    )
                }
                if (onOpenTerminal != null) {
                    JButton(
                        text = stringResource(R.string.designsystem_blocked_round_open_terminal),
                        onClick = onOpenTerminal,
                        modifier = Modifier.testTag("$testTagPrefix-open-terminal"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.terminal,
                        enabled = enabled && !busy,
                    )
                }
                if (onDontHandle != null) {
                    JButton(
                        text = stringResource(R.string.designsystem_blocked_round_dont_handle),
                        onClick = onDontHandle,
                        modifier = Modifier.testTag("$testTagPrefix-dont-handle"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        enabled = enabled && !busy,
                        loading = declining,
                    )
                }
            }
        }

        if (onDontHandle != null && chosen.isNotBlank()) {
            Text(
                text = stringResource(R.string.designsystem_blocked_round_dont_handle_detail, chosen),
                style = type.caption,
                color = palette.ink2,
                modifier = Modifier.testTag("$testTagPrefix-dont-handle-detail"),
            )
        }
    }
}
