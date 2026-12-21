package persona.core.designsystem

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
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
import persona.core.contracts.api.TodoAnswerDeliveryStatus
import persona.core.designsystem.icons.PersonaIcons

/**
 * Displays the authoritative delivery state of a recorded owner answer (#25289 / #25446):
 * - [TodoAnswerDeliveryStatus.Pending]: neutral delivering status ("Recorded. Delivering to the Agent…"), never shown
 *   as delivered or failed.
 * - [TodoAnswerDeliveryStatus.Delivered]: positive confirmation once the hub confirms delivery.
 * - [TodoAnswerDeliveryStatus.RecordedForSupervisor]: confirmation that the supervisor will pass the recorded answer on.
 * - [TodoAnswerDeliveryStatus.RecordedRefused]: caution banner with optional reason/dialog and an explicit **Send again**
 *   action via [BlockedRoundSection], never presented as an unsaved failure.
 */
@Composable
fun RecordedAnswerDeliveryBanner(
    status: TodoAnswerDeliveryStatus,
    modifier: Modifier = Modifier,
    chosen: String? = null,
    dialog: String? = null,
    reason: String? = null,
    enabled: Boolean = true,
    sendingAgain: Boolean = false,
    declining: Boolean = false,
    onSendAgain: (() -> Unit)? = null,
    onOpenTerminal: (() -> Unit)? = null,
    onDontHandle: (() -> Unit)? = null,
    testTagPrefix: String = "recorded-answer",
) {
    if (status == TodoAnswerDeliveryStatus.RecordedRefused) {
        BlockedRoundSection(
            chosen = chosen.orEmpty(),
            modifier = modifier,
            dialog = dialog,
            reason = reason,
            enabled = enabled,
            sendingAgain = sendingAgain,
            declining = declining,
            onSendAgain = onSendAgain,
            onOpenTerminal = onOpenTerminal,
            onDontHandle = onDontHandle,
            testTagPrefix = testTagPrefix,
        )
        return
    }

    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val shape = PersonaTheme.shapes.controlShape
    val trimmedChoice = chosen?.trim()?.takeIf(String::isNotEmpty)
    val (background, textColor, icon, text) = when (status) {
        TodoAnswerDeliveryStatus.Pending -> Quad(
            palette.working.tint,
            palette.working.text,
            PersonaIcons.time,
            if (trimmedChoice != null) {
                stringResource(R.string.designsystem_recorded_answer_pending_choice, trimmedChoice)
            } else {
                stringResource(R.string.designsystem_recorded_answer_pending)
            },
        )
        TodoAnswerDeliveryStatus.Delivered -> Quad(
            palette.done.tint,
            palette.done.text,
            PersonaIcons.success,
            if (trimmedChoice != null) {
                stringResource(R.string.designsystem_recorded_answer_delivered_choice, trimmedChoice)
            } else {
                stringResource(R.string.designsystem_recorded_answer_delivered)
            },
        )
        TodoAnswerDeliveryStatus.RecordedForSupervisor -> Quad(
            palette.done.tint,
            palette.done.text,
            PersonaIcons.info,
            stringResource(R.string.designsystem_recorded_answer_supervisor),
        )
        TodoAnswerDeliveryStatus.RecordedRefused -> error("Handled above")
    }

    Row(
        modifier = modifier
            .fillMaxWidth()
            .clip(shape)
            .background(background)
            .border(Tokens.Size.line, palette.line, shape)
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.sm)
            .testTag("$testTagPrefix-${status.name.lowercase()}"),
        verticalAlignment = Alignment.Top,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JIcon(
            icon = icon,
            decorative = true,
            size = Tokens.Size.iconXS,
            tint = textColor,
            modifier = Modifier.padding(top = Tokens.Space.xxs),
        )
        Column(modifier = Modifier.weight(1f)) {
            Text(
                text = text,
                style = type.callout,
                color = textColor,
                modifier = Modifier.testTag("$testTagPrefix-status-text"),
            )
        }
    }
}

private data class Quad<A, B, C, D>(val first: A, val second: B, val third: C, val fourth: D)
