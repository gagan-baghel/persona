package persona.feature.chat

import persona.core.designsystem.text
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.Interaction
import persona.core.contracts.SettingsApprovalDiff
import persona.core.designsystem.PersonaTypography
import persona.core.designsystem.cardLinkAnnotatedString
import persona.core.domain.answer.permissionSummary

/** Shared by the request inbox and the conversation authorization panel. */
@Composable
fun PermissionRequestSummary(request: Interaction, maxLines: Int = Int.MAX_VALUE, linkify: Boolean = true) {
    val diff = remember(request) { SettingsApprovalDiff.from(request) }
    if (diff != null) {
        SettingsApprovalDiffView(diff)
        return
    }
    val summary = remember(request) { request.permissionSummary() }
    val whole = request.showsWholeCardLinks
    val text = summary.text.text()
    Text(if (summary.monospace || !linkify) AnnotatedString(text) else cardLinkAnnotatedString(text, whole = whole),
        style = PersonaTypography.cardBody,
        fontFamily = if (summary.monospace) FontFamily.Monospace else null,
        maxLines = if (summary.monospace) 2 else maxLines, overflow = TextOverflow.Ellipsis)
    summary.description?.let {
        Text(
            if (linkify) cardLinkAnnotatedString(it, whole = whole) else AnnotatedString(it),
            style = PersonaTypography.meta,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}
