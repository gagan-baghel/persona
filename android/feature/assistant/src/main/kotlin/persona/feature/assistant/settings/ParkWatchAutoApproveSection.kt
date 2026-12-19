package persona.feature.assistant.settings

import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.contracts.api.AssistantConfig
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.icons.PersonaIcons
import persona.feature.assistant.R

/** Command-watch approvals are a separate card, independent of the high-frequency governance action list. */
internal fun LazyListScope.parkWatchAutoApproveSection(
    config: AssistantConfig,
    busy: Boolean,
    onToggle: (Boolean) -> Unit,
) {
    val on = config.parkWatchAutoApprove ?: return
    item("park-watch-auto-approve-header") {
        JSectionHeader(stringResource(R.string.assistant_park_watch_title))
    }
    item("park-watch-auto-approve-row") {
        JGroupItem(GroupPosition.Single) {
            JSwitchRow(
                title = stringResource(R.string.assistant_park_watch_auto_approve),
                checked = on,
                onCheckedChange = onToggle,
                subtitle = stringResource(R.string.assistant_park_watch_auto_approve_caption),
                leadingIcon = PersonaIcons.askFirst,
                enabled = !busy,
                modifier = Modifier.testTag("governance-switch-park-watch-auto-approve"),
            )
        }
    }
}
