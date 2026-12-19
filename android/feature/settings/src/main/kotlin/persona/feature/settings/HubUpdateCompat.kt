package persona.feature.settings

import android.content.res.Resources
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.generated.HubUpgradeAffected
import persona.core.contracts.generated.HubUpgradeClient
import persona.core.contracts.generated.HubUpgradeStatus
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JDialog
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JRow
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens

/** Whether upgrade preflight checks report that the device initiating the upgrade will lose compatibility itself. */
internal fun HubUpgradeStatus?.affectsInitiatingClient(): Boolean =
    this?.checks.orEmpty().any { check ->
        check.affected.orEmpty().any { it == HubUpgradeAffected.InitiatingClient }
    }

/**
 * Affected incompatible client rows for Settings › Hub version and its confirmation dialog:
 * online devices first, recent offline devices next, and long-offline (`collapsed`) devices folded by default.
 */
@Composable
internal fun HubUpdateAffectedClients(
    upgrade: HubUpgradeStatus?,
    modifier: Modifier = Modifier,
    inDialog: Boolean = false,
) {
    if (upgrade == null) return
    val resources = LocalResources.current
    val partitioned = remember(upgrade.affectedClients) {
        HubUpdateText.partitionAffectedClients(upgrade.affectedClients.orEmpty())
    }
    val totalCount = (upgrade.newlyIncompatibleCount ?: 0) + (upgrade.previouslyIncompatibleCount ?: 0)
    if (partitioned.primary.isEmpty() && partitioned.longOffline.isEmpty() && totalCount <= 0) return

    var showLongOffline by remember(upgrade.epoch, upgrade.revision) { mutableStateOf(false) }

    Column(
        modifier = modifier
            .fillMaxWidth()
            .testTag(if (inDialog) "hub-update-confirm-clients" else "hub-update-affected-clients"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        if (partitioned.primary.isEmpty() && partitioned.longOffline.isEmpty()) {
            Text(
                text = pluralStringResource(R.plurals.settings_hub_update_affected_count, totalCount, totalCount),
                style = PersonaTheme.type.callout,
                color = PersonaTheme.palette.ink2,
            )
        } else {
            if (partitioned.primary.isNotEmpty()) {
                AffectedClientGroup(partitioned.primary, resources)
            }
            if (partitioned.longOffline.isNotEmpty()) {
                JButton(
                    text = if (showLongOffline) {
                        pluralStringResource(
                            R.plurals.settings_hub_update_hide_long_offline,
                            partitioned.longOffline.size,
                            partitioned.longOffline.size,
                        )
                    } else {
                        pluralStringResource(
                            R.plurals.settings_hub_update_show_long_offline,
                            partitioned.longOffline.size,
                            partitioned.longOffline.size,
                        )
                    },
                    onClick = { showLongOffline = !showLongOffline },
                    modifier = Modifier.testTag("hub-update-long-offline-toggle"),
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                )
                if (showLongOffline) {
                    AffectedClientGroup(partitioned.longOffline, resources)
                }
            }
        }
    }
}

@Composable
private fun AffectedClientGroup(clients: List<HubUpgradeClient>, resources: Resources) {
    Column(modifier = Modifier.fillMaxWidth()) {
        clients.forEachIndexed { index, client ->
            JGroupItem(GroupPosition.of(index, clients.size)) {
                AffectedClientRow(client, resources)
            }
        }
    }
}

@Composable
private fun AffectedClientRow(client: HubUpgradeClient, resources: Resources) {
    val palette = PersonaTheme.palette
    val statusText = HubUpdateText.clientStatusLine(client, resources)
    val versionText = HubUpdateText.clientVersionLabel(client, resources)
    JRow(
        trailing = {
            JChip(
                text = statusText,
                status = if (client.online) Status.NeedsYou else Status.Offline,
            )
        },
    ) {
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            Text(
                text = HubUpdateText.clientTitle(client, resources),
                style = PersonaTheme.type.bodyStrong,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Text(
                    text = versionText,
                    style = PersonaTheme.type.codeSmall,
                    color = palette.ink2,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

@Composable
internal fun HubUpdateCompatConfirmDialog(
    confirm: HubUpdateCompatConfirm,
    sending: Boolean,
    onUpdateAppsFirst: () -> Unit,
    onUpgradeAnyway: () -> Unit,
) {
    val selfAffected = confirm.status.upgrade.affectsInitiatingClient()
    JDialog(
        onDismiss = onUpdateAppsFirst,
        title = stringResource(R.string.settings_hub_update_compat_confirm_title),
        text = stringResource(R.string.settings_hub_update_compat_confirm_body),
        dismiss = stringResource(R.string.settings_hub_update_compat_update_apps_first) to onUpdateAppsFirst,
        confirm = stringResource(R.string.settings_hub_update_compat_upgrade_anyway) to onUpgradeAnyway,
        destructive = selfAffected,
        confirmLoading = sending,
        content = {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                if (selfAffected) {
                    JInlineStatus(
                        text = stringResource(R.string.settings_hub_update_compat_self_lockout),
                        modifier = Modifier.testTag("hub-update-compat-self-lockout"),
                        tone = InlineTone.Failed,
                        maxLines = 6,
                    )
                }
                HubUpdateAffectedClients(confirm.status.upgrade, inDialog = true)
                Text(
                    text = stringResource(R.string.settings_hub_update_compat_confirm_footer),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                )
            }
        },
    )
}
