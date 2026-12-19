package persona.feature.settings

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JRow
import persona.core.designsystem.JSwitch
import persona.core.designsystem.Tokens

/**
 * Settings › Agents › "Offer Put in terminal on commands in chats" (aligned with Web PR #24780).
 * Device-local preference persisted in [AppStyleStore]; enabled by default.
 */
@Composable
internal fun PutInTerminalSetting(store: AppStyleStore) {
    val enabled by store.putInTerminalEnabled.collectAsState()
    Column(Modifier.padding(top = Tokens.Space.l)) {
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = stringResource(R.string.settings_put_in_terminal),
                subtitle = stringResource(R.string.settings_put_in_terminal_hint),
                titleLines = 2,
                subtitleLines = 4,
                onClick = { store.setPutInTerminalEnabled(!enabled) },
                chevron = false,
                role = Role.Switch,
                modifier = Modifier.testTag("settings-put-in-terminal"),
                trailing = { JSwitch(enabled, null) },
            )
        }
    }
}
