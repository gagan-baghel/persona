package persona.module.knowledge

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.repeatOnLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.navigation3.runtime.EntryProviderScope
import androidx.navigation3.runtime.NavKey
import persona.core.contracts.api.*
import persona.core.designsystem.LocalHubFeatures
import persona.core.moduleapi.AudioFocus
import persona.core.moduleapi.HubModule
import persona.core.moduleapi.ModuleRegistry
import persona.core.navigation.KnowledgeDetailRoute
import persona.core.navigation.KnowledgeKindRoute
import persona.core.navigation.KnowledgeMapRoute
import persona.core.navigation.KnowledgeRoute
import persona.core.navigation.Navigator
import persona.module.knowledge.recording.LarkJoinPhase
import persona.module.knowledge.recording.LarkMeetingCallbacks
import persona.module.knowledge.recording.LarkMeetingJoinViewModel
import persona.module.knowledge.recording.MeetingRecordIntentBus
import persona.module.knowledge.recording.MeetingRecordShortcuts
import persona.module.knowledge.recording.MeetingRecorderRuntime
import persona.module.knowledge.recording.MeetingRecordingCallbacks

/**
 * The host must route links to its in-app reader, never to an external ACTION_VIEW intent. [onNewAgent] opens
 * "New session" with a project's directory and context filled in ("Start agent"); without it the page copies the context and
 * switches to Agents, where the user starts the session.
 */
fun EntryProviderScope<NavKey>.knowledgeEntries(
    navigator: Navigator,
    connection: KnowledgeConnection,
    assistant: AssistantConversations,
    sender: MessageSender,
    /** The main conversation's sender ("Ask Persona"); asked for only when an entry opens with a [sender] that is not one. */
    mainConversationSender: () -> MainConversationSender,
    sessions: SessionsRepository? = null,
    namespace: String? = null,
    openLinkInApp: (String) -> Unit,
    audioFocus: AudioFocus? = null,
    onNewAgent: ((KnowledgeAgentStart) -> Unit)? = null,
) {
    entry<KnowledgeRoute> {
        // The current assistant's knowledge base (docs/assistant/managers.md "Clients": the hub client names it on `kb…`):
        // a model per assistant, so switching reads the other one's and nothing of the last one's stays.
        val assistant = persona.core.designsystem.currentAssistant().id
        val model = viewModel(key = "knowledge:$assistant") { KnowledgeViewModel(connection) }
        KnowledgeListHost(model, navigator, connection, audioFocus, openLinkInApp)
    }
    entry<KnowledgeKindRoute> { route ->
        val assistant = persona.core.designsystem.currentAssistant().id
        val model = viewModel(key = "knowledge:$assistant:${route.kind.wire}") {
            KnowledgeViewModel(connection, initialKind = route.kind)
        }
        KnowledgeListHost(model, navigator, connection, audioFocus, openLinkInApp)
    }
    entry<KnowledgeMapRoute> { route ->
        val current = persona.core.designsystem.currentAssistant().id
        val owner = route.manager ?: androidx.compose.runtime.saveable.rememberSaveable { current }
        val model = viewModel(key = "knowledge-map:$owner") { KnowledgeMapViewModel(connection, owner = owner) }
        KnowledgeMapScreen(model, navigator, owner)
    }
    entry<KnowledgeDetailRoute> { route ->
        val mainSender = remember(sender) { sender as? MainConversationSender ?: mainConversationSender() }
        // The assistant it was opened for, kept for good: switching while it is open leaves it that one's.
        val current = persona.core.designsystem.currentAssistant().id
        val owner = route.manager ?: androidx.compose.runtime.saveable.rememberSaveable { current }
        val hierarchy = rememberUpdatedState("sessions_hierarchy" in LocalHubFeatures.current)
        val model = viewModel(key = "knowledge/$owner/${route.kind.wire}/${route.id}?q=${route.query.orEmpty()}") {
            KnowledgeDetailViewModel(route.kind, route.id, connection, mainSender, owner, assistant, sender,
                sessions = sessions, namespace = namespace, hierarchy = { hierarchy.value }, query = route.query)
        }
        // The hub's recording module, by the rule every module follows (#15214): the one place its flag is read.
        val features = LocalHubFeatures.current
        val recordingOn = remember(features) { ModuleRegistry.isActive(HubModule.Recording, features) }
        KnowledgeDetailScreen(model, navigator, openLinkInApp, onNewAgent, recordingOn)
    }
}

@Composable
private fun KnowledgeListHost(
    model: KnowledgeViewModel,
    navigator: Navigator,
    connection: KnowledgeConnection,
    audioFocus: AudioFocus?,
    openLinkInApp: (String) -> Unit,
) {
    val context = LocalContext.current
    val resources = LocalResources.current
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val features = LocalHubFeatures.current
    val recordingOn = remember(features) { ModuleRegistry.isActive(HubModule.Recording, features) }
    val larkFeatureOn = remember(features) { LARK_MEETING_JOIN_FEATURE in features }
    val owner = persona.core.designsystem.currentAssistant().id
    val controller = remember(context) { MeetingRecorderRuntime.controller(context) }
    val larkModel = viewModel(key = "lark-meeting-join:$owner") { LarkMeetingJoinViewModel(connection) }
    val currentOpenLink by rememberUpdatedState(openLinkInApp)

    LaunchedEffect(context, connection, audioFocus, owner) {
        MeetingRecorderRuntime.bind(context, connection, audioFocus, owner)
    }

    LaunchedEffect(context, recordingOn) {
        MeetingRecordShortcuts.sync(context, enabled = recordingOn)
    }

    LaunchedEffect(larkModel, larkFeatureOn) {
        larkModel.setFeatureEnabled(larkFeatureOn)
    }

    LaunchedEffect(larkModel, lifecycle, navigator, owner) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            larkModel.openRecordingEvents.collect { recordingId ->
                if (larkModel.state.value.join?.phase == LarkJoinPhase.Joined) {
                    larkModel.leaveJoin()
                }
                navigator.navigate(KnowledgeDetailRoute(KnowledgeKind.Recordings, recordingId, owner))
            }
        }
    }

    DisposableEffect(controller, larkModel, lifecycle) {
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_START, Lifecycle.Event.ON_RESUME -> {
                    controller.setAppForeground(true)
                    larkModel.setAppForeground(true)
                }
                Lifecycle.Event.ON_STOP -> {
                    controller.setAppForeground(false)
                    larkModel.setAppForeground(false)
                }
                else -> Unit
            }
        }
        lifecycle.addObserver(observer)
        onDispose { lifecycle.removeObserver(observer) }
    }

    val startAfterGrant: () -> Unit = {
        controller.startRecording(
            languageTag = java.util.Locale.getDefault().toLanguageTag().ifBlank { "en-US" },
            defaultTitleFormat = { time -> resources.getString(R.string.knowledge_ui_record_default_title, time) },
            recordingModuleEnabled = recordingOn,
        )
    }

    val permissionLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) startAfterGrant()
        else controller.reportPermissionDenied()
    }

    val requestStart: () -> Unit = {
        if (!recordingOn) {
            controller.reportModuleOff()
        } else if (ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
            startAfterGrant()
        } else {
            // Microphone permission is requested strictly on explicit Record intent (never when merely browsing Knowledge).
            permissionLauncher.launch(Manifest.permission.RECORD_AUDIO)
        }
    }

    val pendingStart by MeetingRecordIntentBus.pendingStart.collectAsStateWithLifecycle()
    val currentRequestStart by rememberUpdatedState(requestStart)
    LaunchedEffect(pendingStart) {
        if (pendingStart && MeetingRecordIntentBus.consumeStart()) {
            currentRequestStart()
        }
    }

    val recordingState by controller.state.collectAsStateWithLifecycle()
    val larkState by larkModel.state.collectAsStateWithLifecycle()
    val callbacks = remember(controller, navigator, owner, context, recordingOn) {
        MeetingRecordingCallbacks(
            onStart = { currentRequestStart() },
            onStop = { controller.stopRecording() },
            onBookmark = { controller.addBookmark() },
            onRetrySync = { controller.retrySync() },
            onOpenMinutes = { id ->
                navigator.navigate(KnowledgeDetailRoute(KnowledgeKind.Recordings, id, owner))
            },
            onDeleteLocal = { id -> controller.deleteLocalRecording(id) },
            onDismissCompleted = { controller.dismissCompleted() },
            onDismissAlert = { controller.dismissAlert() },
            onOpenSettings = {
                val intent = Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS).apply {
                    data = Uri.fromParts("package", context.packageName, null)
                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                }
                try { context.startActivity(intent) } catch (_: Throwable) {}
            },
        )
    }
    val larkCallbacks = remember(larkModel, navigator, owner) {
        LarkMeetingCallbacks(
            onSelectSource = larkModel::selectSource,
            onSelectEvent = larkModel::selectEvent,
            onNumberChange = larkModel::updateNumber,
            onPasswordChange = larkModel::updatePassword,
            onTogglePassword = larkModel::togglePasswordExpanded,
            onRetryCalendar = { larkModel.loadUpcoming(quiet = false) },
            onAllowCalendarGrant = { larkModel.requestCalendarGrant { url -> currentOpenLink(url) } },
            onOpenGrantLink = { url ->
                larkModel.markGrantOpened()
                currentOpenLink(url)
            },
            onSubmitJoin = larkModel::submitJoin,
            onRetryJoin = larkModel::retryJoin,
            onCancelWaiting = larkModel::cancelWaiting,
            onEnablePermissions = larkModel::enableMeetingPermissions,
            onOpenPermissionsLink = { url -> currentOpenLink(url) },
            onOpenJoinedRecording = { id ->
                larkModel.leaveJoin()
                navigator.navigate(KnowledgeDetailRoute(KnowledgeKind.Recordings, id, owner))
            },
            onOpenElsewhereRecording = { id ->
                navigator.navigate(KnowledgeDetailRoute(KnowledgeKind.Recordings, id, owner))
            },
            onLeaveJoin = larkModel::leaveJoin,
            onRecordWithThisDevice = {
                larkModel.fallbackToThisDevice()
                currentRequestStart()
            },
            onStopElsewhere = larkModel::stopElsewhere,
            onDismissElsewhereError = larkModel::dismissElsewhereStopError,
            onMeetingsTabVisible = larkModel::setMeetingsTabVisible,
            onRefresh = larkModel::refresh,
        )
    }

    KnowledgeScreen(
        model = model,
        navigator = navigator,
        recordingOn = recordingOn,
        recordingState = recordingState,
        recordingCallbacks = callbacks,
        larkFeatureOn = larkFeatureOn,
        larkState = larkState,
        larkCallbacks = larkCallbacks,
    )
}
