package persona.core.designsystem

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import persona.core.contracts.generated.TodoCardLink
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.tasks.cardLinkTargets

/** The same independent link actions on task, briefing and escalated question cards. */
@Composable
fun TodoCardLinks(links: List<TodoCardLink>?, legacy: String? = null) {
    val targets = remember(links, legacy) { cardLinkTargets(links, legacy) }
    val uri = LocalUriHandler.current
    if (targets.isEmpty()) return
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
        targets.forEachIndexed { index, link ->
            JButton(link.label, { uri.openUri(link.url) }, Modifier.testTag("card-link-$index"),
                kind = JButtonKind.Secondary, size = JButtonSize.Small, icon = PersonaIcons.link)
        }
    }
}
