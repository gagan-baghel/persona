package persona.feature.machines

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import persona.core.contracts.ComputerApp
import persona.core.contracts.Machine
import persona.core.contracts.MachineComputer
import persona.core.contracts.parseTime
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JDialog
import persona.core.designsystem.JDivider
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.LocalizedFormats
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.currentLocale
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rowPadding
import persona.core.designsystem.text
import persona.core.designsystem.tone

/**
 * "Computer control" on a Mac's page while the hub's `cua` extension is on (docs/extensions/computer-use.md,
 * Web `ComputerSection.tsx` + `AllowedComputerApps.tsx`, iOS `ComputerSection.swift`):
 * - Switch to allow the assistant to control this Mac (Cua Driver or LCU).
 * - Live state machine when enabled: offline, installing/granting job progress (with Cancel), not installed
 *   (with confirmation dialog), locked screen, missing macOS permissions (numbered System Settings checklist +
 *   Grant access / Ask again / Check again + Screen Sharing note), ready (with version + Check again), unknown.
 * - Remembered per-app approvals (`AllowedComputerApps`), readable and revocable even when offline or control is off.
 */
internal fun LazyListScope.machineComputer(
    machine: Machine,
    state: MachineHealthState,
    onSwitch: (Boolean) -> Unit,
    onRequestInstall: () -> Unit,
    onJob: (String) -> Unit,
    onRecheck: () -> Unit,
    onRefreshApps: () -> Unit,
    onRequestRevokeApp: (ComputerApp) -> Unit,
) {
    // Only shown while the hub still sends `machine.computer` (cua extension enabled for a Mac).
    val listed = machine.computer ?: return
    val c = state.computer?.takeIf { state.computerMachineId == machine.id } ?: listed
    val totalRows = if (c.enabled) 3 else 2

    item("computer-title") {
        JSectionHeader(stringResource(R.string.machines_computer_title), modifier = Modifier.testTag("computer-section-title"))
    }
    item("computer-switch") {
        JGroupItem(GroupPosition.of(0, totalRows)) {
            JSwitchRow(
                title = stringResource(R.string.machines_computer_switch),
                checked = c.enabled,
                onCheckedChange = onSwitch,
                modifier = Modifier.testTag("computer-switch"),
                subtitle = stringResource(
                    if (c.isLcuBackend()) R.string.machines_computer_switch_detail_lcu
                    else R.string.machines_computer_switch_detail,
                ),
                leadingIcon = PersonaIcons.machine,
                enabled = !state.computerSaving && machine.online,
                subtitleLines = Int.MAX_VALUE,
            )
        }
    }
    if (c.enabled) {
        item("computer-state") {
            JGroupItem(GroupPosition.of(1, totalRows)) {
                Column(
                    Modifier
                        .fillMaxWidth()
                        .padding(horizontal = rowPadding, vertical = Tokens.Space.m)
                        .testTag("computer-state"),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    ComputerStateBlock(
                        online = machine.online,
                        computer = c,
                        state = state,
                        onRequestInstall = onRequestInstall,
                        onJob = onJob,
                        onRecheck = onRecheck,
                    )
                }
            }
        }
    }
    item("computer-apps") {
        JGroupItem(GroupPosition.of(totalRows - 1, totalRows)) {
            AllowedComputerAppsBlock(
                state = state,
                onRefresh = onRefreshApps,
                onRequestRevoke = onRequestRevokeApp,
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun ComputerStateBlock(
    online: Boolean,
    computer: MachineComputer,
    state: MachineHealthState,
    onRequestInstall: () -> Unit,
    onJob: (String) -> Unit,
    onRecheck: () -> Unit,
) {
    val view = computerViewState(computer, online)
    val recheckButton: @Composable () -> Unit = {
        JButton(
            text = stringResource(R.string.machines_computer_recheck),
            onClick = onRecheck,
            modifier = Modifier.testTag("computer-recheck"),
            kind = JButtonKind.Secondary,
            size = JButtonSize.Small,
            loading = state.computerChecking,
        )
    }

    when (view) {
        ComputerViewState.Off -> Unit
        ComputerViewState.Offline -> {
            ComputerStatusLine(stringResource(R.string.machines_computer_offline), ok = false)
        }
        is ComputerViewState.Installing -> {
            JInlineStatus(
                text = view.step ?: stringResource(R.string.machines_computer_installing),
                modifier = Modifier.testTag("computer-status"),
                tone = InlineTone.Busy,
            )
            if (view.canCancel) {
                JButton(
                    text = stringResource(R.string.machines_computer_cancel),
                    onClick = { onJob("cancel") },
                    modifier = Modifier.testTag("computer-cancel"),
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    enabled = !state.computerAsking,
                )
            }
        }
        is ComputerViewState.Granting -> {
            JInlineStatus(
                text = stringResource(R.string.machines_computer_grant_hint),
                modifier = Modifier.testTag("computer-status"),
                tone = InlineTone.Busy,
            )
            ComputerGrantStepsList(computerGrantSteps(computer))
            recheckButton()
        }
        is ComputerViewState.NotInstalled -> {
            val statusText = when {
                view.failed -> stringResource(
                    R.string.machines_computer_install_failed,
                    view.error ?: stringResource(R.string.machines_computer_installer_error),
                )
                view.isLcu -> stringResource(R.string.machines_computer_not_installed_lcu)
                else -> stringResource(R.string.machines_computer_not_installed)
            }
            ComputerStatusLine(statusText, ok = false)
            MachineCaption(
                stringResource(
                    if (view.isLcu) R.string.machines_computer_install_detail_lcu
                    else R.string.machines_computer_install_detail,
                ),
            )
            val buttonLabel = when {
                view.failed -> stringResource(R.string.machines_computer_reinstall)
                view.isLcu -> stringResource(R.string.machines_computer_install_title_lcu)
                else -> stringResource(R.string.machines_computer_install_title)
            }
            JButton(
                text = buttonLabel,
                onClick = onRequestInstall,
                modifier = Modifier.testTag("computer-install"),
                size = JButtonSize.Small,
                enabled = !state.computerAsking,
            )
        }
        ComputerViewState.Locked -> {
            ComputerStatusLine(stringResource(R.string.machines_computer_locked), ok = false)
            recheckButton()
        }
        is ComputerViewState.GrantedWaiting -> {
            ComputerStatusLine(stringResource(R.string.machines_computer_grant_hint), ok = false)
            ComputerGrantStepsList(computerGrantSteps(computer))
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(R.string.machines_computer_ask_again),
                    onClick = { onJob("grant") },
                    modifier = Modifier.testTag("computer-ask-again"),
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    enabled = !state.computerAsking,
                )
                recheckButton()
            }
        }
        is ComputerViewState.MissingPermissions -> {
            val permissionsText = view.missing
                .map { stringResource(it.labelRes) }
                .joinToString(stringResource(R.string.machines_health_list_separator))
            val statusText = view.error?.let { stringResource(R.string.machines_computer_grant_failed, it) }
                ?: stringResource(R.string.machines_computer_missing_permissions, permissionsText)
            ComputerStatusLine(statusText, ok = false)
            ComputerGrantStepsList(computerGrantSteps(computer))
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(R.string.machines_computer_grant),
                    onClick = { onJob("grant") },
                    modifier = Modifier.testTag("computer-grant"),
                    size = JButtonSize.Small,
                    enabled = !state.computerAsking,
                )
                recheckButton()
            }
        }
        is ComputerViewState.Ready -> {
            val readyText = view.version?.let { version ->
                stringResource(
                    if (view.isLcu) R.string.machines_computer_ready_version_lcu
                    else R.string.machines_computer_ready_version,
                    version,
                )
            } ?: stringResource(R.string.machines_computer_ready)
            ComputerStatusLine(readyText, ok = true)
            recheckButton()
        }
        is ComputerViewState.Unknown -> {
            ComputerStatusLine(view.note ?: stringResource(R.string.machines_computer_unknown), ok = false)
            recheckButton()
        }
    }

    if (view != ComputerViewState.Off && view != ComputerViewState.Offline && !computer.screenSharing) {
        MachineCaption(stringResource(R.string.machines_computer_no_screen_sharing))
    }
}

@Composable
private fun ComputerStatusLine(text: String, ok: Boolean) {
    Row(
        modifier = Modifier.testTag("computer-status"),
        verticalAlignment = Alignment.Top,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JIcon(
            icon = if (ok) PersonaIcons.success else PersonaIcons.error,
            contentDescription = null,
            tint = PersonaTheme.palette.tone(if (ok) Tone.Positive else Tone.Caution).dot,
            decorative = true,
        )
        Text(
            text = text,
            modifier = Modifier.weight(1f),
            style = PersonaTheme.type.callout,
            color = if (ok) PersonaTheme.palette.ink else PersonaTheme.palette.ink2,
        )
    }
}

@Composable
private fun ComputerGrantStepsList(steps: List<ComputerGrantStep>) {
    var stepNumber = 0
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        steps.forEach { step ->
            Row(
                modifier = Modifier.testTag("computer-step-${step.id}"),
                verticalAlignment = Alignment.Top,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                if (step.done) {
                    JIcon(
                        icon = PersonaIcons.success,
                        contentDescription = null,
                        tint = PersonaTheme.palette.tone(Tone.Positive).dot,
                        decorative = true,
                    )
                } else {
                    Text(
                        text = "${++stepNumber}",
                        style = PersonaTheme.type.label,
                        color = PersonaTheme.palette.accent,
                    )
                }
                Text(
                    text = stringResource(step.textRes),
                    modifier = Modifier.weight(1f),
                    style = PersonaTheme.type.caption,
                    color = if (step.done) PersonaTheme.palette.ink3 else PersonaTheme.palette.ink,
                )
            }
        }
    }
}

@Composable
private fun AllowedComputerAppsBlock(
    state: MachineHealthState,
    onRefresh: () -> Unit,
    onRequestRevoke: (ComputerApp) -> Unit,
) {
    val palette = PersonaTheme.palette
    val locale = currentLocale
    Column(
        Modifier
            .fillMaxWidth()
            .padding(horizontal = rowPadding, vertical = Tokens.Space.m)
            .testTag("allowed-computer-apps"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Text(
                text = stringResource(R.string.machines_computer_apps_title),
                modifier = Modifier.weight(1f),
                style = PersonaTheme.type.headline,
                color = palette.ink,
            )
            JButton(
                text = stringResource(R.string.machines_computer_apps_refresh),
                onClick = onRefresh,
                modifier = Modifier.testTag("computer-apps-refresh"),
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                enabled = !state.computerAppsLoading && !state.computerAppsRevoking,
            )
        }
        MachineCaption(stringResource(R.string.machines_computer_apps_scope))

        if (state.computerAppsLoading) {
            JInlineStatus(
                text = stringResource(R.string.machines_computer_apps_loading),
                tone = InlineTone.Busy,
            )
        }

        state.computerAppsLoadError?.let { error ->
            val tone = if (error == ComputerAppsFailure.RevokeUnsupported) InlineTone.Caution else InlineTone.Failed
            JInlineStatus(
                text = error.messageText(),
                modifier = Modifier.testTag("computer-apps-error"),
                tone = tone,
                action = if (error != ComputerAppsFailure.RevokeUnsupported) ({
                    JButton(
                        text = stringResource(R.string.machines_computer_apps_retry),
                        onClick = onRefresh,
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                    )
                }) else null,
            )
        }

        val apps = state.computerApps
        when {
            apps != null && apps.isEmpty() -> {
                Text(
                    text = stringResource(R.string.machines_computer_apps_empty),
                    modifier = Modifier.testTag("computer-apps-empty"),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
            }
            !apps.isNullOrEmpty() -> {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    apps.forEachIndexed { index, app ->
                        if (index > 0) JDivider()
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .testTag("computer-app-${app.bundleId}"),
                            verticalAlignment = Alignment.Top,
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        ) {
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                            ) {
                                Text(
                                    text = app.name,
                                    style = PersonaTheme.type.callout,
                                    color = palette.ink,
                                )
                                Text(
                                    text = app.bundleId,
                                    style = PersonaTheme.type.code,
                                    color = palette.ink3,
                                )
                                app.at?.let(::parseTime)?.let { instant ->
                                    Text(
                                        text = stringResource(
                                            R.string.machines_computer_apps_approved_at,
                                            LocalizedFormats.format(instant, LocalizedFormats.DATE_TIME, locale),
                                        ),
                                        style = PersonaTheme.type.caption,
                                        color = palette.ink3,
                                    )
                                }
                            }
                            JButton(
                                text = stringResource(R.string.machines_computer_apps_revoke),
                                onClick = { onRequestRevoke(app) },
                                modifier = Modifier.testTag("computer-app-revoke-${app.bundleId}"),
                                kind = JButtonKind.Secondary,
                                size = JButtonSize.Small,
                                enabled = !state.computerAppsRevoking && state.computerAppsVerified,
                            )
                        }
                    }
                }
            }
        }

        if (state.computerAppsRevokedNotice) {
            Text(
                text = stringResource(R.string.machines_computer_apps_revoked),
                modifier = Modifier.testTag("computer-apps-notice"),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
            )
        }
    }
}

@Composable
internal fun ComputerAppsFailure.messageText(): String = when (this) {
    ComputerAppsFailure.OwnerChanged -> stringResource(R.string.machines_computer_apps_owner_changed)
    ComputerAppsFailure.Denied -> stringResource(R.string.machines_computer_apps_denied)
    ComputerAppsFailure.Unsupported -> stringResource(R.string.machines_computer_apps_unsupported)
    ComputerAppsFailure.InvalidResponse -> stringResource(R.string.machines_computer_apps_invalid_response)
    ComputerAppsFailure.RevokeUnsupported -> stringResource(R.string.machines_computer_apps_revoke_unsupported)
    is ComputerAppsFailure.Other -> reason.text()
}

/** Confirmation dialog before starting Cua Driver / LCU installation on the Mac (matching Web `ComputerSection.tsx`). */
@Composable
internal fun ComputerInstallDialog(
    computer: MachineComputer,
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
) {
    val isLcu = computer.isLcuBackend()
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(
            if (isLcu) R.string.machines_computer_install_title_lcu
            else R.string.machines_computer_install_title,
        ),
        text = stringResource(
            if (isLcu) R.string.machines_computer_install_confirm_lcu
            else R.string.machines_computer_install_confirm,
        ),
        confirm = stringResource(R.string.machines_computer_install) to {
            onDismiss()
            onConfirm()
        },
    )
}

/** Destructive confirmation dialog before revoking a remembered computer-app approval (matching Web `AllowedComputerApps.tsx`). */
@Composable
internal fun RevokeComputerAppDialog(
    app: ComputerApp,
    busy: Boolean,
    verified: Boolean,
    error: ComputerAppsFailure?,
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
) {
    val palette = PersonaTheme.palette
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.machines_computer_apps_confirm_title),
        text = stringResource(R.string.machines_computer_apps_confirm_detail),
        confirm = stringResource(
            if (error != null) R.string.machines_computer_apps_retry
            else R.string.machines_computer_apps_revoke,
        ) to onConfirm,
        destructive = true,
        confirmEnabled = verified && !busy,
        confirmLoading = busy,
        dismissEnabled = !busy,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
            Text(text = app.name, style = PersonaTheme.type.headline, color = palette.ink)
            Text(text = app.bundleId, style = PersonaTheme.type.code, color = palette.ink3)
        }
        error?.let { failure ->
            Text(
                text = failure.messageText(),
                modifier = Modifier.testTag("computer-app-revoke-error"),
                style = PersonaTheme.type.caption,
                color = palette.danger.text,
            )
        }
    }
}
