package persona.feature.chat

import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import persona.core.contracts.AnswerDelivery
import persona.core.contracts.Interaction
import persona.core.designsystem.PersonaTheme

@Composable
fun AnswerDeliveryLine(interaction: Interaction, modifier: Modifier = Modifier) {
    val label = when (interaction.answerDeliveryState) {
        AnswerDelivery.Queued -> R.string.chat_answer_queued
        AnswerDelivery.Unconfirmed -> persona.core.designsystem.R.string.designsystem_core_codex_answer_unconfirmed
        AnswerDelivery.InputDraft -> R.string.chat_answer_draft
        AnswerDelivery.DialogOpen -> R.string.chat_answer_dialog
        null -> return
    }
    Text(stringResource(label), modifier.semantics { liveRegion = LiveRegionMode.Polite },
        style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
}
