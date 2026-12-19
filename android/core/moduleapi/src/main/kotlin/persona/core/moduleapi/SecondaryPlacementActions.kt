package persona.core.moduleapi

import androidx.compose.foundation.layout.Box
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JMenu
import persona.core.designsystem.R as DesignR
import persona.core.designsystem.icons.PersonaIcons

/** Render each eligible control once, in place or in the explicitly chosen overflow menu. */
@Composable
fun SecondaryPlacementActions(
    placement: SecondaryPlacement,
    actions: List<SecondaryAction>,
    moreModifier: Modifier = Modifier,
    enabled: Boolean = true,
    content: @Composable (action: SecondaryAction, dismiss: () -> Unit) -> Unit,
) {
    val ordered = placement.order(actions)
    for (action in ordered.filter(placement::pinned)) content(action) {}
    val overflow = ordered.filter(placement::more)
    if (overflow.isEmpty()) return
    Box {
        var expanded by remember { mutableStateOf(false) }
        val expand = { expanded = true }
        val dismiss = { expanded = false }
        JIconButton(PersonaIcons.moreMenu, stringResource(DesignR.string.designsystem_more), expand,
            moreModifier, enabled = enabled)
        JMenu(expanded, dismiss, actions = emptyList()) {
            for (action in overflow) content(action, dismiss)
        }
    }
}
