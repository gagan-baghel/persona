package persona.spacepro.ui

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.ColorScheme
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import persona.core.contracts.api.ConnectionState
import persona.spacepro.R

internal enum class SpatialConnectionTone {
    Online,
    Connecting,
    Warning,
    Offline,
}

internal data class SpatialConnectionPresentation(
    val tone: SpatialConnectionTone,
    @StringRes val badgeRes: Int,
    @StringRes val statusRes: Int,
    @StringRes val guidanceRes: Int? = null,
) {
    val isCompatibilityBlocked: Boolean
        get() = tone == SpatialConnectionTone.Warning
}

internal fun ConnectionState.spatialPresentation(): SpatialConnectionPresentation = when (this) {
    ConnectionState.Online -> SpatialConnectionPresentation(
        tone = SpatialConnectionTone.Online,
        badgeRes = R.string.spacepro_hub_live_connected,
        statusRes = R.string.spacepro_hub_live_connected,
    )
    ConnectionState.Connecting -> SpatialConnectionPresentation(
        tone = SpatialConnectionTone.Connecting,
        badgeRes = R.string.spacepro_connecting_badge,
        statusRes = R.string.spacepro_connecting_badge,
    )
    ConnectionState.AppTooOld -> SpatialConnectionPresentation(
        tone = SpatialConnectionTone.Warning,
        badgeRes = R.string.spacepro_connection_app_too_old,
        statusRes = R.string.spacepro_connection_app_too_old,
        guidanceRes = R.string.spacepro_connection_app_too_old_guidance,
    )
    ConnectionState.HubTooOld -> SpatialConnectionPresentation(
        tone = SpatialConnectionTone.Warning,
        badgeRes = R.string.spacepro_connection_hub_too_old,
        statusRes = R.string.spacepro_connection_hub_too_old,
        guidanceRes = R.string.spacepro_connection_hub_too_old_guidance,
    )
    ConnectionState.Updating,
    ConnectionState.WaitingForNetwork,
    ConnectionState.NeedsLocalNetworkPermission,
    ConnectionState.CertificateMismatch,
    ConnectionState.Revoked,
    -> SpatialConnectionPresentation(
        tone = SpatialConnectionTone.Offline,
        badgeRes = R.string.spacepro_offline_badge,
        statusRes = R.string.spacepro_sessions_offline,
    )
}

internal fun SpatialConnectionTone.dotColor(
    palette: SpatialPalette,
    colorScheme: ColorScheme = palette.picoColorScheme,
): Color = when (this) {
    SpatialConnectionTone.Online -> palette.unreadDot
    SpatialConnectionTone.Connecting -> palette.accent
    SpatialConnectionTone.Warning -> palette.workingDot
    SpatialConnectionTone.Offline -> colorScheme.labelTertiary
}

internal fun SpatialConnectionTone.labelColor(
    palette: SpatialPalette,
    colorScheme: ColorScheme = palette.picoColorScheme,
): Color = when (this) {
    SpatialConnectionTone.Online -> palette.positiveText
    SpatialConnectionTone.Connecting -> colorScheme.labelSecondary
    SpatialConnectionTone.Warning -> palette.cautionText
    SpatialConnectionTone.Offline -> colorScheme.labelSecondary
}

@Composable
internal fun SpatialConnectionWarningBanner(
    presentation: SpatialConnectionPresentation,
    modifier: Modifier = Modifier,
) {
    val guidanceRes = presentation.guidanceRes ?: return
    val palette = LocalSpatialPalette.current
    Row(
        modifier = modifier
            .fillMaxWidth()
            .readingSurface(fill = palette.cautionContainer, radius = SpatialTokens.ControlRadius)
            .padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapCozy),
    ) {
        StatusDot(
            color = presentation.tone.dotColor(palette, PicoTheme.colorScheme),
            size = 9.dp,
        )
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            Text(
                text = stringResource(presentation.statusRes),
                style = spatialSubtitleStyle(),
                color = palette.cautionText,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Text(
                text = stringResource(guidanceRes),
                style = spatialBodyStyle(),
                color = PicoTheme.colorScheme.labelPrimary,
            )
        }
    }
}
