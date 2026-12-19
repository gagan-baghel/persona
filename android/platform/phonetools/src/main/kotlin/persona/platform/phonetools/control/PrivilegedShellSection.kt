package persona.platform.phonetools.control

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.KeyboardType
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.launch
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCollapsibleSectionHeader
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.platform.phonetools.PhoneToolSettings
import persona.platform.phonetools.R
import persona.platform.phonetools.control.shell.PrivilegedShellBackend
import persona.platform.phonetools.control.shell.PrivilegedShellController
import persona.platform.phonetools.control.shell.PrivilegedShellStatus
import persona.platform.phonetools.control.shell.PrivilegedShellUiState

/**
 * Collapsed-by-default optional background display settings section mounted inside [PhoneControlSection].
 * Keeps everyday settings uncluttered while exposing the opt-in `privilegedShellEnabled` toggle and
 * wireless ADB / Shizuku pairing controls when expanded.
 */
@Composable
internal fun PrivilegedShellSection(
    settings: PhoneToolSettings,
    controller: PrivilegedShellController,
    onError: (String?) -> Unit,
) {
    val privilegedEnabled by settings.privilegedShellEnabled.collectAsStateWithLifecycle()
    val shellState by controller.state.collectAsStateWithLifecycle()
    var expanded by rememberSaveable { mutableStateOf(false) }

    Column(Modifier.fillMaxWidth().testTag("phonetools-bg-display-section")) {
        JCollapsibleSectionHeader(
            title = stringResource(R.string.phonetools_bg_display_section),
            open = expanded,
            onToggle = { expanded = !expanded },
            modifier = Modifier.padding(horizontal = Tokens.Space.m),
            topSpacing = Tokens.Space.s,
            toggleTestTag = "phonetools-bg-display-toggle",
        )
        if (!expanded) {
            Row(
                Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.l).padding(bottom = Tokens.Space.m),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                PrivilegedShellStatusTag(privilegedEnabled, shellState)
            }
            return
        }
        PrivilegedShellExpandedBody(
            settings = settings,
            controller = controller,
            privilegedEnabled = privilegedEnabled,
            shellState = shellState,
            onError = onError,
        )
    }
}

@Composable
private fun PrivilegedShellExpandedBody(
    settings: PhoneToolSettings,
    controller: PrivilegedShellController,
    privilegedEnabled: Boolean,
    shellState: PrivilegedShellUiState,
    onError: (String?) -> Unit,
) {
    val scope = rememberCoroutineScope()
    val toggleFailed = stringResource(R.string.phonetools_error_toggle)

    DisposableEffect(privilegedEnabled, shellState.isReady, controller) {
        if (privilegedEnabled && !shellState.isReady) {
            controller.startPairingDiscovery()
        } else {
            controller.stopDiscovery()
        }
        onDispose {
            controller.stopDiscovery()
        }
    }

    JSwitchRow(
        title = stringResource(R.string.phonetools_bg_display_switch_title),
        checked = privilegedEnabled,
        subtitle = stringResource(R.string.phonetools_bg_display_switch_detail),
        subtitleLines = Int.MAX_VALUE,
        titleLines = 2,
        onCheckedChange = { value ->
            scope.launch {
                try {
                    settings.setPrivilegedShellEnabled(value)
                    onError(null)
                } catch (_: Exception) {
                    onError(toggleFailed)
                }
            }
        },
    )

    Column(
        Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.l).padding(bottom = Tokens.Space.l),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        PrivilegedShellStatusTag(privilegedEnabled, shellState)
        if (privilegedEnabled) {
            PrivilegedShellControls(controller = controller, shellState = shellState, onError = onError)
        }
    }
}

@Composable
private fun PrivilegedShellControls(
    controller: PrivilegedShellController,
    shellState: PrivilegedShellUiState,
    onError: (String?) -> Unit,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var pairingCode by rememberSaveable { mutableStateOf("") }
    var manualPort by rememberSaveable { mutableStateOf("") }
    val pairFailed = stringResource(R.string.phonetools_bg_display_pair_error)
    val settingsFailed = stringResource(R.string.phonetools_error_settings)

    backendLabelRes(shellState.backend)?.let { labelRes ->
        Text(
            stringResource(labelRes),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2,
        )
    }

    if (!shellState.isReady) {
        Text(
            stringResource(R.string.phonetools_bg_display_pair_hint),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2,
        )
        shellState.discoveredPairingPort?.let { port ->
            Text(
                stringResource(R.string.phonetools_bg_display_port_detected, port),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink3,
            )
        }
        JTextField(
            value = pairingCode,
            onValueChange = { raw -> pairingCode = raw.filter(Char::isDigit).take(6) },
            modifier = Modifier.fillMaxWidth().testTag("phonetools-bg-display-code"),
            label = stringResource(R.string.phonetools_bg_display_code_label),
            singleLine = true,
            autofill = false,
            monospace = true,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
        )
        JTextField(
            value = manualPort,
            onValueChange = { raw -> manualPort = raw.filter(Char::isDigit).take(5) },
            modifier = Modifier.fillMaxWidth().testTag("phonetools-bg-display-port"),
            label = stringResource(R.string.phonetools_bg_display_port_label),
            singleLine = true,
            autofill = false,
            monospace = true,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
        )
    }

    FlowRow(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        val showReconnect = shellState.isReady || shellState.hasConfiguredBackend
        if (showReconnect && !shellState.isReady) {
            JButton(
                stringResource(R.string.phonetools_bg_display_action_connect),
                onClick = { scope.launch { controller.connectNow() } },
                kind = JButtonKind.Primary,
                size = JButtonSize.Small,
                enabled = shellState.status != PrivilegedShellStatus.Connecting &&
                    shellState.status != PrivilegedShellStatus.Pairing,
            )
        }
        if (!shellState.isReady) {
            JButton(
                stringResource(R.string.phonetools_bg_display_action_pair),
                onClick = {
                    val code = pairingCode
                    val port = manualPort.toIntOrNull()
                    scope.launch {
                        val paired = controller.pairWithCode(code, port)
                        if (paired) {
                            pairingCode = ""
                            manualPort = ""
                            onError(null)
                        } else {
                            onError(pairFailed)
                        }
                    }
                },
                kind = if (showReconnect) JButtonKind.Secondary else JButtonKind.Primary,
                size = JButtonSize.Small,
                enabled = pairingCode.length == 6 && shellState.status != PrivilegedShellStatus.Pairing,
            )
            JButton(
                stringResource(R.string.phonetools_bg_display_action_wireless_settings),
                onClick = {
                    if (!controller.openWirelessDebuggingSettings(context)) {
                        onError(settingsFailed)
                    } else {
                        onError(null)
                    }
                },
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
            )
        } else {
            JButton(
                stringResource(R.string.phonetools_bg_display_action_connect),
                onClick = { scope.launch { controller.connectNow() } },
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
            )
        }
        if (shellState.hasConfiguredBackend) {
            JButton(
                stringResource(R.string.phonetools_bg_display_action_unpair),
                onClick = { scope.launch { controller.unpair() } },
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
            )
        }
        if (!shellState.isReady && (shellState.shizukuInstalled || shellState.shizukuRunning)) {
            JButton(
                stringResource(R.string.phonetools_bg_display_action_shizuku),
                onClick = {
                    if (!controller.requestShizukuOrOpen(context)) {
                        onError(settingsFailed)
                    } else {
                        onError(null)
                    }
                },
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
            )
        }
    }
}

@Composable
private fun PrivilegedShellStatusTag(
    privilegedEnabled: Boolean,
    shellState: PrivilegedShellUiState,
) {
    val (labelRes, status) = privilegedShellTagSpec(privilegedEnabled, shellState)
    JTag(stringResource(labelRes), status = status)
}

internal fun privilegedShellTagSpec(
    privilegedEnabled: Boolean,
    shellState: PrivilegedShellUiState,
): Pair<Int, Status?> = when {
    !privilegedEnabled -> R.string.phonetools_bg_display_status_off to null
    shellState.status == PrivilegedShellStatus.Running -> R.string.phonetools_bg_display_status_ready to Status.Unread
    shellState.status == PrivilegedShellStatus.Pairing -> R.string.phonetools_bg_display_status_pairing to Status.Working
    shellState.status == PrivilegedShellStatus.Connecting -> R.string.phonetools_bg_display_status_connecting to Status.Working
    shellState.status == PrivilegedShellStatus.AwaitingAuthorization -> R.string.phonetools_bg_display_status_awaiting_auth to Status.NeedsYou
    shellState.status == PrivilegedShellStatus.WirelessDebuggingOff -> R.string.phonetools_bg_display_status_wireless_off to Status.NeedsYou
    shellState.status == PrivilegedShellStatus.Failed -> R.string.phonetools_bg_display_status_failed to Status.NeedsYou
    else -> R.string.phonetools_bg_display_status_not_configured to null
}

private fun backendLabelRes(backend: String): Int? = when (backend) {
    PrivilegedShellBackend.BuiltinWirelessAdb.wireName -> R.string.phonetools_bg_display_backend_wireless
    PrivilegedShellBackend.BuiltinLoopbackTcpAdb.wireName -> R.string.phonetools_bg_display_backend_loopback
    PrivilegedShellBackend.Shizuku.wireName -> R.string.phonetools_bg_display_backend_shizuku
    else -> null
}
