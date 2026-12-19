package persona.feature.machines

import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import persona.core.contracts.api.MachinePersonaSessionFilter
import persona.core.designsystem.JChip
import persona.core.designsystem.icons.PersonaIcons

internal const val PERSONA_FILTER_CHIP_TAG = "machine-persona-filter-chip"
internal const val PERSONA_FILTER_CHIP_OFF_TAG = "machine-persona-filter-chip-off"

/** Loads and observes a computer's Persona-only session filter while its detail screen is shown (G20, #26762). */
@Composable
internal fun MachinePersonaFilterEffects(
    actions: MachineActionsViewModel?,
    machineId: String?,
    manager: String?,
) {
    if (actions == null || machineId == null) return
    LaunchedEffect(actions, machineId, manager) {
        actions.loadPersonaSessionFilter(machineId, manager)
        actions.observePersonaSessionFilter(machineId, manager)
    }
}

/**
 * Active Persona-only filter chip shown directly above a computer's Work session list when the filter is on (G20, #26762):
 * names the filter, optionally shows the pluralized hidden session count (omitted on older hubs/nodes), and turns the
 * filter off in one tap through a >= 48dp touch target.
 */
@Composable
internal fun MachinePersonaFilterChip(
    filter: MachinePersonaSessionFilter,
    saving: Boolean,
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
) {
    if (!filter.on) return
    val label = stringResource(R.string.machines_persona_filter_chip_label)
    val hiddenText = filter.hiddenCount?.let { count ->
        pluralStringResource(R.plurals.machines_persona_filter_hidden, count, count)
    }
    val offLabel = stringResource(R.string.machines_persona_filter_chip_off)
    Row(
        modifier = modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        JChip(
            text = label,
            modifier = Modifier.testTag(PERSONA_FILTER_CHIP_TAG),
            icon = PersonaIcons.filter,
            accent = true,
            secondaryText = hiddenText,
            onRemove = onDismiss,
            removeLabel = offLabel,
            removeEnabled = !saving,
            removeBusy = saving,
            removeTestTag = PERSONA_FILTER_CHIP_OFF_TAG,
        )
    }
}
