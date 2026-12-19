package persona.core.designsystem

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.serialization.json.JsonElement
import persona.core.contracts.api.VisualAnswersDensity
import persona.core.domain.views.AssistantCards

/** Displays evidence alongside the separate question and its answer controls. */
@Composable
fun QuestionEvidence(raw: JsonElement?, modifier: Modifier = Modifier) {
    if (raw == null) return
    val density = LocalAssistantVisualSettings.current.density
    val draw = LocalViewBlocks.current?.contextView
    val includeView = density != VisualAnswersDensity.TextOnly && draw != null
    val evidence = remember(raw, includeView) { AssistantCards.parseQuestionContext(raw, includeView) } ?: return
    val view = evidence.view
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    if (draw == null || view == null) {
        Text(evidence.fallback, modifier, style = type.body, color = palette.ink2)
    } else if (density == VisualAnswersDensity.Auto) {
        draw(view, evidence.fallback, modifier)
    } else {
        var expanded by rememberSaveable(raw) { mutableStateOf(false) }
        Column(modifier, verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            JGroupItem(GroupPosition.Single) {
                Column(Modifier.fillMaxWidth().padding(horizontal = rowPadding, vertical = Tokens.Space.s)) {
                    Text(evidence.fallback, style = type.body, color = palette.ink2,
                        maxLines = if (expanded) Int.MAX_VALUE else 3, overflow = TextOverflow.Ellipsis)
                    JTextButton(
                        stringResource(if (expanded) R.string.designsystem_details_collapse else R.string.designsystem_details_expand),
                        onClick = { expanded = !expanded },
                    )
                }
            }
            if (expanded) draw(view, evidence.fallback, Modifier)
        }
    }
}
