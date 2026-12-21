package persona.feature.settings

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.height
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.DIRECTIONS_MAX_VISIBLE_DEFAULT
import persona.core.designsystem.DIRECTIONS_MAX_VISIBLE_PRESETS
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.Tokens

/**
 * Settings › Appearance › Directions in the sidebar (`0` = No limit, `3`, `5`, `8`, `10`; saved on this device only).
 * Mirrors Web `DirectionsCountRow` (`web/src/views/settings/LookSettings.tsx`) while keeping untouched defaults unchanged.
 */
@Composable
internal fun SidebarDirectionsOption(store: AppStyleStore) {
    val maxVisible by store.directionsMaxVisible.collectAsState()
    val options = remember(maxVisible) {
        if (maxVisible in DIRECTIONS_MAX_VISIBLE_PRESETS) DIRECTIONS_MAX_VISIBLE_PRESETS
        else (DIRECTIONS_MAX_VISIBLE_PRESETS + maxVisible).sorted()
    }
    val unlimited = stringResource(R.string.settings_directions_unlimited)
    Column(Modifier.testTag("settings-directions-max-visible-option")) {
        JSectionHeader(stringResource(R.string.settings_directions_max_visible), sub = true)
        JSegmented(
            options = options.map { value ->
                JSegment(if (value == DIRECTIONS_MAX_VISIBLE_DEFAULT) unlimited else value.toString())
            },
            selected = options.indexOf(maxVisible).coerceAtLeast(0),
            onSelect = { index -> store.setDirectionsMaxVisible(options[index]) },
            modifier = Modifier.testTag("settings-directions-max-visible"),
        )
        Spacer(Modifier.height(Tokens.Space.s))
        SettingsCaption(stringResource(R.string.settings_directions_max_visible_hint))
    }
}
