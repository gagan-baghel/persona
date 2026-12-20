package persona.feature.agents

import persona.core.designsystem.text
import androidx.compose.foundation.layout.*
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTag
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.api.HubNotice
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcons

/**
 * The one quiet line over the Agents list about the hub (docs/operations/hub-update.md "10. In the app", iOS `HubNoticeRow`):
 * app/hub too old, updating, rolled back, auto-update notice, or newer version/image.
 * A tap opens the hub version settings page; buttons inside handle notice-specific actions.
 */
@Composable
internal fun AgentsHubNoticeItem(notice: HubNotice, model: AgentsViewModel, navigator: persona.core.navigation.Navigator) {
    val triggerAppUpdate = LocalAppUpdateTrigger.current
    HubNoticeRow(
        notice = notice,
        onClick = { navigator.navigate(persona.core.navigation.SettingsPageRoute(persona.core.navigation.SettingsPage.HubUpdate)) },
        onAutoOff = { model.setAutoUpdate(false) },
        onNoticeSeen = model::noticeSeen,
        onUpdate = {
            model.startHubUpdate(onNeedsConfirmation = {
                navigator.navigate(persona.core.navigation.SettingsPageRoute(persona.core.navigation.SettingsPage.HubUpdate))
            })
        },
        onDismiss = model::dismissHubNotice,
        modifier = Modifier.padding(bottom = Tokens.Space.xs),
        onUpdateApp = {
            triggerAppUpdate?.invoke()
            navigator.navigate(persona.core.navigation.SettingsPageRoute(persona.core.navigation.SettingsPage.About))
        },
    )
}

@Composable
internal fun HubNoticeRow(
    notice: HubNotice,
    onClick: () -> Unit,
    onAutoOff: () -> Unit,
    onNoticeSeen: () -> Unit,
    onUpdate: () -> Unit,
    onDismiss: (HubNotice) -> Unit,
    modifier: Modifier = Modifier,
    onUpdateApp: (() -> Unit)? = null,
) {
    val palette = PersonaTheme.palette
    val cautionColor = palette.cautionText
    val accentColor = palette.accent

    val (icon, tint) = when (notice) {
        HubNotice.AppTooOld,
        HubNotice.HubTooOld,
        is HubNotice.RolledBack,
        is HubNotice.UpgradeBlocked,
        is HubNotice.AutoPaused,
        is HubNotice.ClientCompatWarning,
        -> PhIcons.Warning to cautionColor
        else -> PhIcons.ArrowsClockwise to accentColor
    }
    val rowClick = if (notice is HubNotice.AppTooOld && onUpdateApp != null) onUpdateApp else onClick

    JCard(
        modifier = modifier
            .fillMaxWidth()
            .semantics { testTag = "agents.hubNotice" },
        onClick = rowClick,
        padding = Tokens.Space.m,
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            if (notice is HubNotice.Updating) {
                JSpinner(
                    modifier = Modifier.size(Tokens.Space.Standard.l),
                    color = accentColor,
                )
            } else {
                JIcon(icon, null, tint = tint, decorative = true)
            }

            Text(
                text = hubNoticeText(notice),
                modifier = Modifier.weight(1f),
                style = PersonaTheme.type.callout,
                color = palette.ink,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )

            when (notice) {
                HubNotice.AppTooOld -> {
                    if (onUpdateApp != null) {
                        JButton(
                            stringResource(R.string.agents_hub_notice_update_app),
                            onUpdateApp,
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Small,
                        )
                    }
                }
                HubNotice.AutoOn -> {
                    JButton(stringResource(R.string.agents_hub_notice_turn_off), onAutoOff, kind = JButtonKind.Quiet, size = JButtonSize.Small)
                    JButton(stringResource(R.string.agents_hub_notice_got_it), onNoticeSeen, kind = JButtonKind.Quiet, size = JButtonSize.Small)
                }
                is HubNotice.UpgradeBlocked, is HubNotice.AutoPaused, is HubNotice.ClientCompatWarning -> {
                    JButton(stringResource(R.string.agents_hub_notice_review), onClick, kind = JButtonKind.Quiet, size = JButtonSize.Small)
                    JIconButton(PersonaIcons.close, stringResource(R.string.agents_hub_notice_dismiss), { onDismiss(notice) }, raised = false)
                }
                is HubNotice.Available -> {
                    JButton(stringResource(R.string.agents_hub_notice_update), onUpdate, kind = JButtonKind.Quiet, size = JButtonSize.Small)
                    JIconButton(PersonaIcons.close, stringResource(R.string.agents_hub_notice_dismiss), { onDismiss(notice) }, raised = false)
                }
                is HubNotice.RolledBack, HubNotice.HubTooOld, is HubNotice.NewImage -> {
                    JIconButton(PersonaIcons.close, stringResource(R.string.agents_hub_notice_dismiss), { onDismiss(notice) }, raised = false)
                }
                is HubNotice.Updating -> Unit
            }
        }
    }
}

/** The row's line in the language on screen (core:contracts' `HubNotice.text` in Chinese); the hub's own words as they are. */
@Composable
internal fun hubNoticeText(notice: HubNotice): String = when (notice) {
    HubNotice.AppTooOld -> stringResource(R.string.agents_hub_notice_app_too_old)
    HubNotice.HubTooOld -> stringResource(R.string.agents_hub_notice_hub_too_old)
    is HubNotice.Updating -> stringResource(R.string.agents_hub_notice_updating, notice.what)
    is HubNotice.RolledBack -> notice.why
    HubNotice.AutoOn -> stringResource(R.string.agents_hub_notice_auto_on)
    is HubNotice.UpgradeBlocked -> stringResource(R.string.agents_hub_notice_upgrade_blocked, notice.version)
    is HubNotice.AutoPaused -> stringResource(R.string.agents_hub_notice_auto_paused, notice.version)
    is HubNotice.ClientCompatWarning -> if (notice.count > 0) {
        pluralStringResource(R.plurals.agents_hub_notice_client_compat_warning_count, notice.count, notice.count, notice.version)
    } else {
        stringResource(R.string.agents_hub_notice_client_compat_warning, notice.version)
    }
    is HubNotice.Available -> stringResource(R.string.agents_hub_notice_available, notice.version)
    is HubNotice.NewImage -> stringResource(R.string.agents_hub_notice_new_image, notice.version)
}
