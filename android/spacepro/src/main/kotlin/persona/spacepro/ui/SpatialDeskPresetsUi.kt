package persona.spacepro.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect
import persona.spacepro.R
import persona.spacepro.state.SpatialDeskPresetKind
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.SpatialWorkspacePrefs
import persona.spacepro.state.WorkspaceMode

/** Callbacks for applying and persisting Spatial Desk workspace presets. */
data class DeskPresetsActions(
    val onApplyPreset: (SpatialDeskPresetKind, expectedHubGen: Long) -> Unit = { _, _ -> },
    val onSaveCurrentLayout: (expectedHubGen: Long) -> Unit = {},
    val onRestoreSavedLayout: (expectedHubGen: Long) -> Unit = {},
    val onClearSavedLayout: (expectedHubGen: Long) -> Unit = {},
)

private fun SpatialPalette.presetStrongAccentFill(): Color =
    if (isDark) Color(0xFF0A54B8) else Color(0xFF0056B8)

@Composable
private fun Modifier.presetHover(palette: SpatialPalette, radius: Dp = SpatialTokens.ControlRadius): Modifier =
    this.spatialControlFocus(radius).then(if (palette.isDark) Modifier else Modifier.spatialHoverEffect())

/**
 * Collapsible secondary Settings form card (mirroring `SshTunnelSection`) for Spatial Desk Workspace Presets:
 * lets headset users switch between *Focus*, *Dual Review*, and *Multi-Agent Command* layouts or save/restore
 * their custom multi-window arrangement per Persona server.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun SpatialDeskPresetsSection(
    state: SpatialUiState,
    actions: DeskPresetsActions,
    modifier: Modifier = Modifier,
) {
    if (state.workspaceMode == WorkspaceMode.Unpaired) return
    val palette = LocalSpatialPalette.current
    var expanded by rememberSaveable { mutableStateOf(false) }
    var justSaved by rememberSaveable { mutableStateOf(false) }
    val hubGen = state.machineTelemetry.hubGeneration
    val restorable = SpatialWorkspacePrefs.resolveAvailable(
        snapshot = state.savedWorkspace,
        state = state,
        requireCompanionTarget = false,
    )
    val hasSavedSnapshot = state.savedWorkspace?.hasAnyPreference == true

    Column(
        modifier = modifier
            .fillMaxWidth()
            .readingSurface(fill = palette.readingInset, radius = SpatialTokens.ControlRadius)
            .padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(SpatialTokens.ControlRadius))
                .spatialCompactHitTarget()
                .presetHover(palette)
                .clickable { expanded = !expanded }
                .padding(vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = stringResource(R.string.spacepro_desk_presets_title),
                    style = spatialSubtitleStyle(),
                    color = PicoTheme.colorScheme.labelPrimary,
                    maxLines = 1,
                )
                Text(
                    text = state.activeDeskPreset?.let { presetLabel(it) }
                        ?: stringResource(R.string.spacepro_desk_presets_subtitle),
                    style = spatialMetaStyle(),
                    color = PicoTheme.colorScheme.labelSecondary,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            Text(
                text = stringResource(
                    if (expanded) R.string.spacepro_desk_presets_collapse
                    else R.string.spacepro_desk_presets_expand,
                ),
                style = spatialMetaStyle(),
                color = palette.accent,
                maxLines = 1,
            )
        }

        if (expanded) {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                SpatialDeskPresetKind.entries.forEach { preset ->
                    val selected = state.activeDeskPreset == preset
                    val container = if (selected) palette.presetStrongAccentFill() else palette.cardSurface
                    val titleInk = if (selected) Color.White else PicoTheme.colorScheme.labelPrimary
                    val subtitleInk = if (selected) Color.White.copy(alpha = 0.86f) else PicoTheme.colorScheme.labelSecondary
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(SpatialTokens.ControlRadius))
                            .background(container)
                            .border(
                                width = 1.dp,
                                color = if (selected) container else palette.subtleBorder,
                                shape = RoundedCornerShape(SpatialTokens.ControlRadius),
                            )
                            .spatialCompactHitTarget()
                            .presetHover(palette)
                            .clickable {
                                justSaved = false
                                actions.onApplyPreset(preset, hubGen)
                            }
                            .padding(horizontal = 14.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                text = presetLabel(preset),
                                style = spatialBodyStyle(),
                                color = titleInk,
                                maxLines = 1,
                            )
                            Text(
                                text = presetDescription(preset),
                                style = spatialMetaStyle(),
                                color = subtitleInk,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        if (selected) {
                            Text(
                                text = stringResource(R.string.spacepro_desk_preset_active),
                                style = spatialMetaStyle(),
                                color = Color.White,
                                maxLines = 1,
                            )
                        }
                    }
                }
            }

            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                PresetActionPill(
                    label = stringResource(
                        if (justSaved) R.string.spacepro_desk_preset_saved_feedback
                        else R.string.spacepro_desk_preset_save_current,
                    ),
                    primary = true,
                    onClick = {
                        actions.onSaveCurrentLayout(hubGen)
                        justSaved = true
                    },
                )
                if (restorable != null) {
                    PresetActionPill(
                        label = stringResource(R.string.spacepro_desk_preset_restore_saved),
                        primary = false,
                        onClick = {
                            justSaved = false
                            actions.onRestoreSavedLayout(hubGen)
                        },
                    )
                }
                if (hasSavedSnapshot) {
                    PresetActionPill(
                        label = stringResource(R.string.spacepro_desk_preset_clear_saved),
                        primary = false,
                        danger = true,
                        onClick = {
                            justSaved = false
                            actions.onClearSavedLayout(hubGen)
                        },
                    )
                }
            }
        }
    }
}

@Composable
private fun PresetActionPill(
    label: String,
    primary: Boolean,
    danger: Boolean = false,
    onClick: () -> Unit,
) {
    val palette = LocalSpatialPalette.current
    val fill = when {
        primary -> palette.presetStrongAccentFill()
        danger -> palette.dangerContainer
        else -> palette.controlFill
    }
    val ink = when {
        primary -> Color.White
        danger -> palette.dangerAccent
        else -> palette.primaryInk
    }
    Box(
        modifier = Modifier
            .clip(RoundedCornerShape(SpatialTokens.PillRadius))
            .background(fill)
            .spatialCompactHitTarget()
            .presetHover(palette, SpatialTokens.PillRadius)
            .clickable(onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 8.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(text = label, style = spatialMetaStyle(), color = ink, maxLines = 1)
    }
}

@Composable
internal fun presetLabel(preset: SpatialDeskPresetKind): String = when (preset) {
    SpatialDeskPresetKind.Focus -> stringResource(R.string.spacepro_desk_preset_focus)
    SpatialDeskPresetKind.DualReview -> stringResource(R.string.spacepro_desk_preset_dual_review)
    SpatialDeskPresetKind.MultiAgentCommand -> stringResource(R.string.spacepro_desk_preset_multi_agent)
}

@Composable
private fun presetDescription(preset: SpatialDeskPresetKind): String = when (preset) {
    SpatialDeskPresetKind.Focus -> stringResource(R.string.spacepro_desk_preset_focus_desc)
    SpatialDeskPresetKind.DualReview -> stringResource(R.string.spacepro_desk_preset_dual_review_desc)
    SpatialDeskPresetKind.MultiAgentCommand -> stringResource(R.string.spacepro_desk_preset_multi_agent_desc)
}
