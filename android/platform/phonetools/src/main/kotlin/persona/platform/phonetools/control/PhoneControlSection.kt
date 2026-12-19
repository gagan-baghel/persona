package persona.platform.phonetools.control

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.launch
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JDivider
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JNotice
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.platform.phonetools.PhoneToolSettings
import persona.platform.phonetools.R
import persona.platform.phonetools.control.shell.PrivilegedShellController

/** What the status tag under the Remote screen control switch says. */
internal enum class PhoneControlStatus { Off, NeedsAccessibility, Ready }

internal fun phoneControlStatus(enabled: Boolean, accessibility: Boolean): PhoneControlStatus = when {
    !enabled -> PhoneControlStatus.Off
    !accessibility -> PhoneControlStatus.NeedsAccessibility
    else -> PhoneControlStatus.Ready
}

/**
 * Settings › Connectors › This phone › Remote control: the switch (off by default), its status, the accessibility
 * permission it needs, notification access while verification codes are on, the battery notice and the two safety
 * switches (verification codes from notifications, stop at payments). [revision] changes whenever the screen
 * resumes, so permissions granted in Android's settings show at once.
 */
@Composable
internal fun PhoneControlSection(
    settings: PhoneToolSettings,
    snapshot: () -> DeviceControlSnapshot,
    revision: Int,
    onError: (String?) -> Unit,
    privilegedShell: PrivilegedShellController = PrivilegedShellController.NoOp,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val enabled by settings.remoteControlEnabled.collectAsStateWithLifecycle()
    val blockPayment by settings.blockRealPayment.collectAsStateWithLifecycle()
    val allowOtp by settings.allowNotificationOtpAutoLogin.collectAsStateWithLifecycle()
    val service by PhoneControlAccessibilityService.instance.collectAsStateWithLifecycle()
    val listener by PhoneControlNotificationListener.isConnected.collectAsStateWithLifecycle()
    val current = remember(revision, enabled, blockPayment, allowOtp, service, listener) { snapshot() }
    val toggleFailed = stringResource(R.string.phonetools_error_toggle)
    val settingsFailed = stringResource(R.string.phonetools_error_settings)
    fun openSettings(open: () -> Unit) {
        try {
            open()
            onError(null)
        } catch (_: Exception) {
            onError(settingsFailed)
        }
    }

    // One lazy-list item: a Column keeps the header above the group instead of stacking them.
    Column(Modifier.fillMaxWidth()) {
        JSectionHeader(stringResource(R.string.phonetools_control_section_title), sub = true)
        JGroupItem(GroupPosition.Single, Modifier.padding(bottom = Tokens.Space.m).testTag("phonetools-remote-control")) {
            JSwitchRow(
                title = stringResource(R.string.phonetools_control_title),
                checked = enabled,
                subtitle = stringResource(R.string.phonetools_control_subtitle),
                subtitleLines = Int.MAX_VALUE,
                titleLines = 2,
                onCheckedChange = { value ->
                    scope.launch {
                        try {
                            settings.setRemoteControlEnabled(value)
                            onError(null)
                        } catch (_: Exception) {
                            onError(toggleFailed)
                        }
                    }
                },
            )
            val status = phoneControlStatus(enabled, current.permissions.accessibility)
            Column(Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.l).padding(bottom = Tokens.Space.l)) {
                when (status) {
                    PhoneControlStatus.Off -> JTag(stringResource(R.string.phonetools_control_status_off))
                    PhoneControlStatus.NeedsAccessibility ->
                        JTag(stringResource(R.string.phonetools_control_status_needs_permission), status = Status.NeedsYou)
                    PhoneControlStatus.Ready -> JTag(stringResource(R.string.phonetools_control_status_ready), status = Status.Unread)
                }
            }
            if (enabled) {
                JDivider()
                Column(
                    Modifier.fillMaxWidth().padding(Tokens.Space.l),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    PermissionRow(
                        title = stringResource(R.string.phonetools_control_perm_a11y_title),
                        detail = stringResource(R.string.phonetools_control_perm_a11y_detail),
                        granted = current.permissions.accessibility,
                        onOpen = { openSettings { PhoneControlPermissionsChecker.openAccessibilitySettings(context) } },
                    )
                    if (allowOtp) {
                        PermissionRow(
                            title = stringResource(R.string.phonetools_control_perm_notif_title),
                            detail = stringResource(R.string.phonetools_control_perm_notif_detail),
                            granted = current.permissions.notificationListener,
                            onOpen = { openSettings { PhoneControlPermissionsChecker.openNotificationListenerSettings(context) } },
                            modifier = Modifier.padding(top = Tokens.Space.s).testTag("phonetools-control-notification-access"),
                        )
                    }
                    if (!current.permissions.batteryOptimizationIgnored) {
                        JNotice(
                            text = stringResource(R.string.phonetools_control_bg_notice),
                            status = Status.NeedsYou,
                            actionLabel = stringResource(R.string.phonetools_control_bg_action),
                            onAction = { openSettings { PhoneControlPermissionsChecker.openBatteryOptimizationSettings(context) } },
                        )
                    }
                }
                JDivider()
                JSwitchRow(
                    title = stringResource(R.string.phonetools_control_gate_otp_title),
                    checked = allowOtp,
                    subtitle = stringResource(R.string.phonetools_control_gate_otp_detail),
                    subtitleLines = Int.MAX_VALUE,
                    titleLines = 2,
                    onCheckedChange = { value ->
                        scope.launch {
                            try {
                                settings.setAllowNotificationOtpAutoLogin(value)
                                onError(null)
                            } catch (_: Exception) {
                                onError(toggleFailed)
                            }
                        }
                    },
                )
                JDivider()
                JSwitchRow(
                    title = stringResource(R.string.phonetools_control_gate_payment_title),
                    checked = blockPayment,
                    subtitle = stringResource(R.string.phonetools_control_gate_payment_detail),
                    subtitleLines = Int.MAX_VALUE,
                    titleLines = 2,
                    onCheckedChange = { value ->
                        scope.launch {
                            try {
                                settings.setBlockRealPayment(value)
                                onError(null)
                            } catch (_: Exception) {
                                onError(toggleFailed)
                            }
                        }
                    },
                )
                Text(
                    stringResource(R.string.phonetools_control_safety_footnote),
                    Modifier.padding(horizontal = Tokens.Space.l).padding(bottom = Tokens.Space.l),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                )
                JDivider()
                PrivilegedShellSection(
                    settings = settings,
                    controller = privilegedShell,
                    onError = onError,
                )
            }
        }
    }
}

/** A system permission remote screen control needs: what it is for, whether it is granted, and a shortcut to grant it. */
@Composable
private fun PermissionRow(
    title: String,
    detail: String,
    granted: Boolean,
    onOpen: () -> Unit,
    modifier: Modifier = Modifier,
) {
    Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        Text(title, style = PersonaTheme.type.headline, color = PersonaTheme.palette.ink)
        Text(detail, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
        Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s), verticalAlignment = Alignment.CenterVertically) {
            JTag(
                stringResource(if (granted) R.string.phonetools_status_granted else R.string.phonetools_status_denied),
                status = if (granted) Status.Unread else Status.NeedsYou,
            )
            JButton(
                stringResource(R.string.phonetools_control_open_settings),
                onOpen,
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
            )
        }
    }
}
