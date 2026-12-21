package persona.feature.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

/**
 * Plain-language conflict recovery banner shown when a channel or extension settings save encounters
 * a concurrent update elsewhere. Preserves the user's draft and offers explicit single-line actions.
 */
@Composable
internal fun SettingsConflictRecoveryCard(
    bodyText: String,
    latestLoaded: Boolean,
    busy: Boolean,
    onApplyMine: () -> Unit,
    onReloadKeepDraft: () -> Unit,
    onDiscardUseLatest: () -> Unit,
    modifier: Modifier = Modifier,
    testTagPrefix: String = "settings-conflict",
) {
    JCard(
        modifier = modifier
            .fillMaxWidth()
            .padding(top = Tokens.Space.m)
            .testTag("$testTagPrefix-card"),
        status = Status.NeedsYou,
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = stringResource(R.string.settings_integ_v2_conflict_title),
                style = PersonaTheme.type.headline,
                color = PersonaTheme.palette.ink,
                modifier = Modifier.weight(1f),
            )
            JTag(
                text = stringResource(R.string.settings_integ_v2_conflict_draft_badge),
                status = Status.NeedsYou,
                modifier = Modifier.testTag("$testTagPrefix-badge"),
            )
        }
        Spacer(Modifier.height(Tokens.Space.xs))
        Text(
            text = if (latestLoaded) {
                stringResource(R.string.settings_integ_v2_conflict_latest_loaded)
            } else {
                bodyText
            },
            style = PersonaTheme.type.callout,
            color = PersonaTheme.palette.ink2,
            modifier = Modifier.testTag("$testTagPrefix-body"),
        )
        Spacer(Modifier.height(Tokens.Space.m))
        Column(
            modifier = Modifier.fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JButton(
                text = stringResource(R.string.settings_integ_v2_conflict_apply_mine),
                onClick = onApplyMine,
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("$testTagPrefix-apply"),
                kind = JButtonKind.Primary,
                size = JButtonSize.Large,
                enabled = !busy,
            )
            if (!latestLoaded) {
                JButton(
                    text = stringResource(R.string.settings_integ_v2_conflict_reload_keep),
                    onClick = onReloadKeepDraft,
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("$testTagPrefix-reload"),
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Large,
                    icon = PersonaIcons.retry,
                    enabled = !busy,
                )
            }
            JButton(
                text = stringResource(R.string.settings_integ_v2_conflict_use_latest),
                onClick = onDiscardUseLatest,
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("$testTagPrefix-discard"),
                kind = JButtonKind.Secondary,
                size = JButtonSize.Large,
                enabled = !busy,
            )
        }
    }
}
