package persona.platform.phonetools

import android.Manifest
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.health.connect.client.HealthConnectClient
import androidx.health.connect.client.PermissionController
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.items
import persona.core.designsystem.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.navigation3.runtime.NavKey
import persona.core.designsystem.dense
import persona.core.navigation.Navigator
import persona.platform.phonetools.control.PhoneControlSection
import kotlinx.coroutines.launch
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

@Serializable @SerialName("persona.platform.phonetools.PhoneToolsRoute") data object PhoneToolsRoute : NavKey

@Composable
fun PhoneToolsScreen(runtime: PhoneToolsRuntime, navigator: Navigator) {
    val enabled by runtime.settings.enabled.collectAsStateWithLifecycle()
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    var revision by remember { mutableIntStateOf(0) }
    var error by remember { mutableStateOf<String?>(null) }
    val todoCalendarPrefs = remember(context) {
        context.applicationContext.getSharedPreferences(TODO_CALENDAR_PREFS_NAME, Context.MODE_PRIVATE)
    }
    var showCalendarEvents by remember(todoCalendarPrefs, revision) {
        mutableStateOf(todoCalendarPrefs.getBoolean(TODO_CALENDAR_SHOW_DEVICE_EVENTS_KEY, false))
    }
    var calendarEventsDenied by remember { mutableStateOf(false) }
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
        runtime.refreshPermissions(); revision++
    }
    val calendarEventsLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        runtime.refreshPermissions()
        todoCalendarPrefs.edit().putBoolean(TODO_CALENDAR_SHOW_DEVICE_EVENTS_KEY, granted).apply()
        showCalendarEvents = granted
        calendarEventsDenied = !granted
        revision++
    }
    LaunchedEffect(revision) {
        if (runtime.permissions.granted(Manifest.permission.READ_CALENDAR)) {
            calendarEventsDenied = false
        }
    }
    var healthGranted by remember { mutableStateOf<Set<String>?>(null) }
    LaunchedEffect(revision) {
        healthGranted = Health.granted(context)
    }
    val healthLauncher = rememberLauncherForActivityResult(
        PermissionController.createRequestPermissionResultContract()
    ) {
        runtime.refreshPermissions(); revision++
    }
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    DisposableEffect(lifecycle, runtime) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) { runtime.refreshPermissions(); revision++ }
        }
        lifecycle.addObserver(observer)
        onDispose { lifecycle.removeObserver(observer) }
    }
    JListPage(title = stringResource(R.string.phonetools_title), onBack = navigator::back) {
        item {
            Text(stringResource(R.string.phonetools_intro),
                Modifier.padding(bottom = 16.dp.dense), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
        }
        item(key = "remote_control") {
            PhoneControlSection(
                settings = runtime.settings,
                snapshot = runtime.control::currentSnapshot,
                revision = revision,
                onError = { error = it },
                privilegedShell = runtime.control.privilegedShell,
            )
        }
        item(key = "data_section") { JSectionHeader(stringResource(R.string.phonetools_data_section), sub = true) }
        items(PhoneSource.entries, key = { it.name }) { source ->
            val status = remember(revision, source, healthGranted) {
                if (source == PhoneSource.Health) runtime.permissions.status(source, healthGranted)
                else runtime.permissions.status(source)
            }
            val subtitle = when {
                source == PhoneSource.Health && !Health.available(context) ->
                    stringResource(R.string.phonetools_health_install_hint, Health.unavailableReason(context).orEmpty())
                source == PhoneSource.Health && source in enabled && healthGranted != null && healthGranted!!.isEmpty() ->
                    stringResource(R.string.phonetools_health_none_allowed)
                source == PhoneSource.Health && source in enabled && healthGranted != null && !healthGranted!!.containsAll(Health.permissions) ->
                    stringResource(R.string.phonetools_health_some_allowed)
                else -> stringResource(source.detail)
            }
            val toggleFailed = stringResource(R.string.phonetools_error_toggle)
            val storeFailed = stringResource(R.string.phonetools_error_store)
            val settingsFailed = stringResource(R.string.phonetools_error_settings)
            val systemSettingsFailed = stringResource(R.string.phonetools_error_system_settings)
            JGroupItem(GroupPosition.Single, Modifier.padding(bottom = 12.dp.dense)) {
                JSwitchRow(stringResource(source.title), checked = source in enabled, subtitle = subtitle, onCheckedChange = { value ->
                    scope.launch {
                        try { runtime.settings.setEnabled(source, value); error = null }
                        catch (_: Exception) { error = toggleFailed }
                    }
                })
                Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp.dense).padding(bottom = 16.dp.dense), verticalArrangement = Arrangement.spacedBy(8.dp.dense)) {
                    JTag(runtime.permissions.statusText(source, status))
                    if (source == PhoneSource.Health) {
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp.dense)) {
                            if (!Health.available(context)) {
                                JButton(stringResource(R.string.phonetools_get), {
                                    try { context.startActivity(Health.installIntent().addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }
                                    catch (_: Exception) { error = storeFailed }
                                }, kind = JButtonKind.Secondary, size = JButtonSize.Small)
                            } else {
                                JButton(stringResource(if (status == PhoneAccess.Partial) R.string.phonetools_choose_again else R.string.phonetools_allow_access), {
                                    healthLauncher.launch(Health.permissions)
                                }, kind = JButtonKind.Secondary, size = JButtonSize.Small)
                                JButton(stringResource(R.string.phonetools_health_settings), {
                                    try { context.startActivity(Intent(HealthConnectClient.ACTION_HEALTH_CONNECT_SETTINGS)) }
                                    catch (_: Exception) {
                                        try { context.startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:${context.packageName}"))) }
                                        catch (_: Exception) { error = settingsFailed }
                                    }
                                }, kind = JButtonKind.Secondary, size = JButtonSize.Small)
                            }
                        }
                    } else if (source == PhoneSource.Media) {
                        // Notification access is a switch on Android's own page, never a prompt: Allow only opens that
                        // page, a required path to system settings (docs/architecture/core-ui-governance.md).
                        JButton(stringResource(R.string.phonetools_allow_access),
                            onClick = { if (!MediaAccess.openSettings(context)) error = systemSettingsFailed },
                            kind = JButtonKind.Secondary, size = JButtonSize.Small)
                    } else if (runtime.permissions.permissions(source).isNotEmpty() || source == PhoneSource.Notifications) {
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp.dense)) {
                            JButton(stringResource(if (status == PhoneAccess.Partial) R.string.phonetools_choose_again else R.string.phonetools_allow_access), {
                                val permissions = runtime.permissions.permissions(source)
                                if (permissions.isNotEmpty()) launcher.launch(permissions)
                            }, kind = JButtonKind.Secondary, size = JButtonSize.Small,
                                enabled = runtime.permissions.permissions(source).isNotEmpty())
                            JButton(stringResource(R.string.phonetools_system_settings), {
                                try { context.startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:${context.packageName}"))) }
                                catch (_: Exception) { error = systemSettingsFailed }
                            }, kind = JButtonKind.Secondary, size = JButtonSize.Small)
                        }
                    }
                }
            }
        }
        item(key = "todo_calendar_events_section") {
            JSectionHeader(stringResource(R.string.phonetools_todo_calendar_section), sub = true)
        }
        item(key = "todo_calendar_events") {
            val systemSettingsFailed = stringResource(R.string.phonetools_error_system_settings)
            val hasCalendarRead = remember(revision) { runtime.permissions.granted(Manifest.permission.READ_CALENDAR) }
            JGroupItem(GroupPosition.Single, Modifier.padding(bottom = Tokens.Space.m)) {
                JSwitchRow(
                    title = stringResource(R.string.phonetools_todo_calendar_events_title),
                    checked = showCalendarEvents && hasCalendarRead,
                    subtitle = stringResource(R.string.phonetools_todo_calendar_events_detail),
                    onCheckedChange = { enable ->
                        if (!enable) {
                            todoCalendarPrefs.edit().putBoolean(TODO_CALENDAR_SHOW_DEVICE_EVENTS_KEY, false).apply()
                            showCalendarEvents = false
                            calendarEventsDenied = false
                        } else if (runtime.permissions.granted(Manifest.permission.READ_CALENDAR)) {
                            todoCalendarPrefs.edit().putBoolean(TODO_CALENDAR_SHOW_DEVICE_EVENTS_KEY, true).apply()
                            showCalendarEvents = true
                            calendarEventsDenied = false
                        } else {
                            calendarEventsLauncher.launch(Manifest.permission.READ_CALENDAR)
                        }
                    },
                    modifier = Modifier.testTag("phone-tools-todo-calendar-events"),
                )
                if (calendarEventsDenied) {
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .padding(horizontal = Tokens.Space.l)
                            .padding(bottom = Tokens.Space.l),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        JNotice(stringResource(R.string.phonetools_todo_calendar_events_denied), status = Status.NeedsYou)
                        JButton(
                            stringResource(R.string.phonetools_system_settings),
                            {
                                try {
                                    context.startActivity(
                                        Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:${context.packageName}")),
                                    )
                                } catch (_: Exception) {
                                    error = systemSettingsFailed
                                }
                            },
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                        )
                    }
                }
            }
        }
        item {
            Text(stringResource(R.string.phonetools_footnote),
                style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3)
        }
        error?.let { item { JNotice(it, Modifier.padding(top = 12.dp.dense), status = Status.NeedsYou) } }
    }
}

/** Mount once above the app's navigation host so any screen can confirm a pending call. */
@Composable
fun PhoneConfirmationHost(confirmations: PhoneConfirmations) {
    val pending by confirmations.pending.collectAsStateWithLifecycle()
    pending?.let { request ->
        JDialog(onDismiss = { confirmations.resolve(request.token, false) }, title = stringResource(R.string.phonetools_confirm_title),
            content = {
                Text(request.summary, Modifier.heightIn(max = 360.dp).verticalScroll(rememberScrollState()),
                    style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
            }, confirm = stringResource(R.string.phonetools_allow) to { confirmations.resolve(request.token, true) },
            dismiss = stringResource(R.string.phonetools_deny) to { confirmations.resolve(request.token, false) })
    }
}

private const val TODO_CALENDAR_PREFS_NAME = "todos_calendar"
private const val TODO_CALENDAR_SHOW_DEVICE_EVENTS_KEY = "show_device_events"
