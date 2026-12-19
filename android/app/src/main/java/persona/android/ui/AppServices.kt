package persona.android.ui

import persona.feature.inbox.forPages
import persona.android.AppText
import persona.android.R
import android.app.Application
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ProcessLifecycleOwner
import androidx.room.Room
import dagger.Module
import dagger.Provides
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import persona.android.PersonaApp
import persona.android.di.ConnectionRuntime
import persona.core.contracts.*
import persona.core.contracts.api.*
import persona.core.contracts.generated.*
import persona.core.data.*
import persona.core.demo.DemoHub
import persona.core.demo.fromAssets
import persona.core.hub.*
import persona.feature.agents.AgentsDependencies
import persona.feature.agents.AgentsPreferences
import persona.platform.notify.HubService
import persona.platform.phonetools.PhoneToolsRuntime
import persona.platform.phonetools.control.shell.PrivilegedShellController
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import java.io.File
import javax.inject.Inject
import javax.inject.Singleton

class ShellSession(
    val identity: String,
    val connection: HubConnection,
    val sessions: SessionsRepository,
    val chats: ChatRepository,
    val interactions: InteractionCenter,
    val sender: MessageSender,
    val assistant: AssistantConversations,
    val inbox: persona.feature.inbox.InboxRepository,
    val preferences: AgentsPreferences,
    val terminal: TerminalTransport? = null,
    val files: SessionFiles? = null,
    val metrics: MachineMetricsApi? = null,
    val knowledge: KnowledgeConnection? = null,
    val actions: ChatActions? = null,
    val phone: PhoneToolsRuntime? = null,
    val demo: DemoHub? = null,
    val agentsWiring: persona.feature.agents.AgentsWiring = persona.feature.agents.AgentsWiring.Empty,
    val listAdapter: persona.core.data.AgentListAdapter = persona.core.data.AgentListAdapters.create(),
    /** Launchers, "Reconnect", "Redeploy" and the engine of the hub's machines; null in demo mode. */
    val machines: MachineManagement? = null,
    /** Each carried module's part of this pairing, by module id (Modules.kt); none in demo mode. */
    val modules: Map<String, persona.core.moduleapi.ModuleServices> = emptyMap(),
    /** The paired hub's hello features, which switch feature-gated modules on and off; none in demo mode. */
    val features: StateFlow<Set<String>> = MutableStateFlow(emptySet()),
    /** The phone's hub groups; a demo has none. */
    val groups: HubGroups = HubGroups.None,
    val tasks: persona.core.domain.tasks.TasksStore? = null,
    val hubUpdates: persona.core.contracts.api.HubUpdates? = null,
    /** The addresses the selected group's hubs go by (their links open in the app, ShellLinks.kt); none in demo mode. */
    val hubAddresses: () -> List<String> = { emptyList() },
    /** "Add computer" and "Confirm computer" (docs/assistant/onboarding.md 4.2); null in demo mode. */
    val computers: ComputerPairing? = null,
    /** The selected hub group's suffix in the merged session list; null for the primary group and demo. */
    val knowledgeNamespace: String? = null,
    /** Saved prompts use only the selected group's socket and transport. */
    val savedPromptsConnection: OkHttpHubConnection? = null,
    /** Latest reported host abilities from `GET /machines/{mid}/panes` (#17053). */
    val hostAbilities: StateFlow<persona.core.domain.engines.HostAbilitiesSnapshot> =
        MutableStateFlow(persona.core.domain.engines.HostAbilitiesSnapshot.EMPTY),
    /** Hub-synced sidebar page arrangement (`/api/v1/navigation`), cached per hub group. */
    val sidebarNavigation: SidebarNavigationStore? = null,
    /** Hub-relayed canonical counts views (`counts_view`), scoped to the selected hub group. */
    val countsViews: CountsViewStore? = null,
    /** Selected hub group assistant management API (`GET`/`PUT /api/v1/assistant`); null in demo mode. */
    val assistantManagement: AssistantManagement? = null,
    /** Selected hub group review & second-opinion API; null in demo mode. */
    val review: ReviewApi? = null,
    /** Scoped Tasks Kernel clients; null in demo mode. */
    val coreTasksApi: CoreTasksApi? = null,
    val personalTodosApi: PersonalTodosApi? = null,
    val assistantModulesApi: AssistantModulesApi? = null,
    val capabilitiesCatalogApi: CapabilitiesCatalogApi? = null,
    val integrationsProjectionApi: IntegrationsProjectionApi? = null,
    /** Terminal panes across every hub group (Open Terminal Here, #5832); null in demo mode. */
    val panes: TerminalPanes? = null,
    /** Selected hub group standing authorizations (for Core Task communication grants); null in demo mode. */
    val standingAuthorizations: StandingAuthorizationsSource? = null,
    /** Short-lived single-resource URL signer (`POST /api/v1/auth/url-sign`) for components without Authorization headers; null in demo mode. */
    val urlSigner: HubUrlSigner? = null,
    /** Selected hub group Web Publishing API (`/api/v1/artifacts*`); null in demo mode. */
    val artifactsApi: ArtifactsApi? = null,
) {
    val agents = object : AgentsDependencies {
        override fun sessions() = this@ShellSession.sessions
        override fun interactions() = this@ShellSession.interactions
        override fun connection() = this@ShellSession.connection
        override fun sender() = this@ShellSession.sender
        override fun preferences() = this@ShellSession.preferences
        override fun wiring() = this@ShellSession.agentsWiring
        override fun groups() = this@ShellSession.groups
        override fun tasks() = this@ShellSession.tasks
        override fun hubUpdates() = this@ShellSession.hubUpdates
        override fun machines() = this@ShellSession.machines
        override fun listAdapter() = this@ShellSession.listAdapter
        override fun hostAbilities() = this@ShellSession.hostAbilities
        override fun coreTasksApi() = this@ShellSession.coreTasksApi
        override fun personalTodosApi() = this@ShellSession.personalTodosApi
        override fun assistantModulesApi() = this@ShellSession.assistantModulesApi
        override fun standingAuthorizations() = this@ShellSession.standingAuthorizations
        override fun hubFeatures() = this@ShellSession.features
    }
}

/** Assembles entry points around the existing pairing; owns no additional socket. */
@Singleton
class AppServices @Inject constructor(
    application: Application,
    private val runtime: ConnectionRuntime,
    private val sessions: SessionsRepository,
    private val chats: ChatRepository,
    private val interactions: InteractionCenter,
    private val sender: MessageSender,
    private val assistant: AssistantConversations,
    private val inbox: persona.feature.inbox.InboxRepository,
    private val preferences: AgentsPreferences,
    private val agentsWiring: persona.feature.agents.AgentsWiring,
    private val machineManagement: MachineManagement,
    private val stacks: persona.android.di.GroupStacks,
    private val hubGroups: HubGroups,
    private val hubUpdates: persona.core.contracts.api.HubUpdates,
    private val computers: ComputerPairing,
    private val privilegedShell: PrivilegedShellController,
    private val standingAuthorizations: StandingAuthorizationsSource,
) {
    private val app = application as PersonaApp
    /** Terminal, files, chat actions and machine metrics of every hub group (docs/android/android.md "Multiple hubs"). */
    private val shell = persona.android.di.MergedShellServices(stacks)
    /** Terminal's pane lists of every hub group (feature terminal_panes). */
    val terminalPanes: TerminalPanes get() = shell.panes
    /** The terminal of another hub group's machine (`~group` ids, as Terminal lists them); null for this hub's own. */
    fun groupTerminal(key: SessionKey): TerminalTransport? = if (mutableSession.value?.demo != null) null else shell.groupTerminal(key.machineId)
    private val mergedMetrics = shell.metrics { stack ->
        val route = stack.connection.route.value ?: return@metrics null
        HttpMachineMetricsApi(route.endpoint.url, stack.connection.token, stack.connection.http.client,
            isCurrent = { stack.current && stack.connection.route.value == route }, cache = stack.metricSnapshots)
    }
    private val mutableSession = MutableStateFlow<ShellSession?>(null)
    val session = mutableSession.asStateFlow()
    private val mode = app.getSharedPreferences("app-shell-mode", Application.MODE_PRIVATE)
    private var demoJob: Job? = null
    internal val feedback = FeedbackGate(connection = { mutableSession.value?.connection?.state?.value ?: ConnectionState.WaitingForNetwork },
        localize = { it.resolve(app) })
    var automation = false
        set(value) { field = value; if (value) mutableSession.value?.phone?.close() }
    /** The core's audio broker over Android's audio focus (#13847): who owns the microphone and the speaker. */
    val audioFocus = persona.core.moduleapi.AudioBroker(persona.android.platform.AndroidAudioFocus(app))
    /** Debug captures only: a pretend fold posture (see LaunchInput.posture). */
    val posture = androidx.compose.runtime.mutableStateOf<String?>(null)

    init {
        app.scope.launch {
            app.hub.collectLatest { hub ->
                if (hub == null) {
                    if (demoJob == null) mutableSession.value = null
                    return@collectLatest
                }
                if (demoJob != null) exitDemo()
                val data = runtime.dataStore.restore() ?: return@collectLatest
                if (app.hub.value !== hub) return@collectLatest
                val socket = hub.connection
                val knowledgeState = MutableStateFlow<KnowledgeRepository?>(null)
                val knowledgeConnection = object : KnowledgeConnection {
                    override val current = knowledgeState.asStateFlow()
                    override val events = socket.events
                }
                fun current() = app.hub.value === hub
                // Each carried module's part of this pairing (Modules.kt); its calls follow the live route with the pairing's
                // pinned client and active route's token, like metrics.
                val moduleServices = persona.android.Modules.carried.services(moduleHubFor(data.scope.path, hub, ::current))
                val phoneTransport = data.credentials.deviceId?.let { HubPhoneToolsTransport(socket) }
                // Generic device relay channels (device_relay_call / device_relay_cancel) share the same socket hook; a
                // channel's owner (remote screen control in PhoneToolsRuntime) collects its calls from this transport.
                val deviceRelayTransport = data.credentials.deviceId?.let { HubDeviceRelayTransport(socket) }
                // A remote screen control task keeps the connection's foreground service while it runs; a service it
                // started is stopped again afterwards unless Persona is on screen.
                var controlStartedHubService = false
                val phone = phoneTransport?.let {
                    PhoneToolsRuntime(app, data.scope, requireNotNull(data.credentials.deviceId), socket, it, data.coroutineScope,
                        simulator = android.os.Build.FINGERPRINT.contains("generic"), automation = automation,
                        relayTransport = deviceRelayTransport,
                        privilegedShell = privilegedShell,
                        onControlKeepAliveChanged = { active ->
                            if (active) {
                                if (!HubService.runningState.value) controlStartedHubService = HubService.start(app)
                            } else if (controlStartedHubService) {
                                controlStartedHubService = false
                                if (!ProcessLifecycleOwner.get().lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) {
                                    HubService.stop(app)
                                }
                            }
                        })
                }
                socket.phoneMessageHandler = if (phoneTransport != null || deviceRelayTransport != null) {
                    { raw -> phoneTransport?.accept(raw) == true || deviceRelayTransport?.accept(raw) == true }
                } else {
                    null
                }
                val boundInteractions = object : InteractionCenter by interactions {
                    override suspend fun resolve(id: String, resolution: Resolution) { resolveOutcome(id, resolution) }
                    override suspend fun resolveOutcome(id: String, resolution: Resolution) =
                        resolveOutcome(id, resolution, handoffCard = false)
                    override suspend fun resolveOutcome(id: String, resolution: Resolution, handoffCard: Boolean) =
                        try { interactions.resolveOutcome(id, resolution, handoffCard) }
                        catch (cancelled: CancellationException) { throw cancelled }
                        catch (error: Exception) { answerFailure(error); throw error }
                    override suspend fun resolveOccurrence(interaction: Interaction, resolution: Resolution, handoffCard: Boolean) =
                        try { interactions.resolveOccurrence(interaction, resolution, handoffCard) }
                        catch (cancelled: CancellationException) { throw cancelled }
                        catch (error: Exception) { answerFailure(error); throw error }

                    private fun answerFailure(error: Exception) {
                        // Codex delivery has its own card status and a closure notice from the center.
                        if (error !is CodexAnswerGoneException && error !is CodexAnswerUnconfirmedException) feedback.failure(error, true)
                    }
                }
                // Share the group stack's single TasksStore so shell badges, To-dos and chat cards never run
                // duplicate concurrent /api/v1/todos reads for the same hub. A new hub builds a new GroupStack
                // and TasksStore, so todosReady still starts false mid-switch (#5110).
                val stack = resolveHubStack(stacks.stacks, data)
                if (app.hub.value !== hub) return@collectLatest
                val tasksStore = stack.tasks
                // Files, chat actions and machine metrics go to the group of the machine they name (one group: this hub).
                mutableSession.value = ShellSession(data.scope.path, runtime, sessions, chats, boundInteractions, sender,
                    assistant, inbox, preferences, HubTerminalTransport(socket), shell.files, mergedMetrics,
                    knowledgeConnection, shell.actions, phone, agentsWiring = agentsWiring, machines = machineManagement,
                    modules = moduleServices, features = socket.serverFeatures, groups = hubGroups, tasks = tasksStore, hubUpdates = hubUpdates,
                    hubAddresses = { listOf(data.credentials.hubAddress) + data.credentials.candidateAddresses + socket.knownAddresses() },
                    computers = computers, listAdapter = app.agentListAdapter, knowledgeNamespace = stack.namespace,
                    savedPromptsConnection = socket, hostAbilities = shell.hostAbilities, sidebarNavigation = stack.sidebarNavigation,
                    countsViews = stack.countsViews, assistantManagement = stack.bindings.assistantManagement,
                    review = stack.bindings.review, coreTasksApi = stack.coreTasksApi,
                    personalTodosApi = stack.personalTodosApi, assistantModulesApi = stack.assistantModulesApi,
                    capabilitiesCatalogApi = stack.capabilitiesCatalogApi,
                    integrationsProjectionApi = stack.integrationsProjectionApi, panes = shell.panes,
                    standingAuthorizations = standingAuthorizations, urlSigner = HubUrlSigner(socket),
                    artifactsApi = stack.artifactsApi)
                try {
                    coroutineScope {
                        launch {
                            // A reconnect drops the route for a few seconds: the page keeps its repository (not the
                            // unpaired empty state) and reloads when the next route comes (#4030). Without a route it
                            // sends nothing and fails as unreachable.
                            socket.route.followingLastRoute { route ->
                                OnlyWithRoute(HttpKnowledgeRepository(data.scope, route.endpoint.url, hub.api.token, socket.http.client,
                                    isCurrent = { current() && socket.route.value == route })) { socket.route.value != null }
                            }.collect { knowledgeState.value = it }
                        }
                        launch {
                            ProcessLifecycleOwner.get().lifecycle.currentStateFlow.collect {
                                phone?.setForeground(it.isAtLeast(Lifecycle.State.STARTED))
                            }
                        }
                        // The assistant overlay stops MainActivity while the user talks to Persona in it: foreground-only
                        // tools may run there, but confirmations still follow the activities alone (PhoneToolsRuntime).
                        launch { persona.android.assist.AssistOverlayPresence.visible.collect { phone?.setOverlayForeground(it) } }
                        launch { HubService.runningState.collect { phone?.setResidentConnection(it) } }
                        awaitCancellation()
                    }
                } finally {
                    moduleServices.values.forEach { it.close() }
                    knowledgeState.value = null
                    socket.phoneMessageHandler = null
                    phone?.close()
                    deviceRelayTransport?.close()
                    phoneTransport?.close()
                    if (mutableSession.value?.identity == data.scope.path) mutableSession.value = null
                }
            }
        }
    }

    /** Whether the last run was in demo mode; readable before the demo session is rebuilt. */
    fun demoSaved(): Boolean = mode.getBoolean("demo", false)

    suspend fun restoreDemo() {
        app.pairingReady.first { it }
        if (mode.getBoolean("demo", false) && app.hub.value == null) enterDemo()
    }

    @Suppress("DEPRECATION")
    suspend fun enterDemo() {
        if (demoJob != null) return
        check(app.hub.value == null) { "Disconnect pairing before demo" }
        val job = SupervisorJob(app.scope.coroutineContext[Job])
        demoJob = job
        val scope = CoroutineScope(app.scope.coroutineContext + job)
        val demo = persona.core.demo.DemoHub.fromAssets(app, scope)
        val localPreferences = object : HubPreferences {
            override val preferences = MutableStateFlow(HubPreferencesSnapshot())
            override suspend fun refresh() = Unit
            override suspend fun togglePin(path: String, space: Boolean) = Unit
            override suspend fun toggleMute(path: String, space: Boolean) = Unit
            override suspend fun markSeen(session: SessionKey, version: String) = Unit
        }
        val local = withContext(Dispatchers.IO) {
            ChatDataRepositories(app, demo.hubScope, demo, demo, scope, MutableStateFlow(true))
        }
        val database = Room.inMemoryDatabaseBuilder(app, PersistentDatabase::class.java).build()
        val messages = OutboxMessageSender(demo.hubScope, RoomOutboxStore(database, demo.hubScope), demo, scope)
        // "Hand to Persona" and the Persona tab write to the main conversation: without a resolver such a message waits for
        // ever and holds every message queued after it ("send automatically once connected"), the Agents' included.
        messages.connectMainConversation(AssistantMainConversationResolver(demo))
        val directory = File(app.noBackupFilesDir, "demo/${demo.hubScope.path}")
        val snapshots = ListSnapshotStore(File(directory, "lists"))
        val journal = InboxReplyJournal(File(directory, "replies"), demo.scope)
        // Demo list settings live with the demo data and disappear when it is discarded.
        val listPreferences = androidx.datastore.preferences.core.PreferenceDataStoreFactory.create(scope = scope) {
            File(directory, "lists.preferences_pb")
        }
        val localInbox = RealInboxRepository(demo.inboxConnection, journal, local.sessions, local.interactions, scope,
            snapshots = snapshots, hubPreferences = localPreferences, mainConversationSender = messages, messageSender = messages,
            download = { _, _ -> error(AppText.get(R.string.app_error_demo_no_data)) })
        val conversations = RealAssistantRepository(demo.inboxConnection, local.sessions, scope, snapshots, localPreferences)
        mode.edit().putBoolean("demo", true).apply()
        app.quota.demoChanged()
        mutableSession.value = ShellSession(demo.hubScope.path, demo, local.sessions, local.chats, local.interactions,
            messages, conversations, localInbox.forPages(), AgentsPreferences(listPreferences, localPreferences), demo = demo,
            sidebarNavigation = SidebarNavigationRepository(api = null, connection = null, scope = scope, snapshots = snapshots))
        scope.launch { demo.notices.collect { feedback.notice(it) } }
        scope.launch {
            try { awaitCancellation() }
            finally { withContext(NonCancellable + Dispatchers.IO) {
                demo.close(); messages.close(); local.close(discard = true); database.close(); journal.close()
                directory.deleteRecursively()
            } }
        }
        local.sessions.refresh(); local.interactions.refresh(); conversations.refresh(); localInbox.refresh()
        demo.reconnect()
    }

    fun exitDemo() {
        mode.edit().putBoolean("demo", false).apply()
        app.quota.demoChanged()
        mutableSession.value = null
        demoJob?.cancel()
        demoJob = null
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    val terminalFacade = object : TerminalTransport {
        private fun active() = requireNotNull(mutableSession.value?.terminal) { AppText.get(R.string.app_error_terminal_unavailable) }
        /** The terminal of the session's group, with the group's plain key; the demo has its own. */
        private fun routed(key: SessionKey): Pair<TerminalTransport, SessionKey> =
            if (mutableSession.value?.demo != null || stacks.of(key.machineId) == null && 
                persona.core.contracts.GroupKeys.namespaceOf(key.machineId) == null) active() to key
            else shell.terminal(key) to persona.core.contracts.GroupKeys.rawKey(key)
        override val connection = runtime.state
        override val features = session.flatMapLatest { it?.terminal?.features ?: flowOf(emptySet()) }
            .stateIn(app.scope, SharingStarted.Eagerly, emptySet())
        override val events = runtime.events
        override fun subscribe(key: SessionKey, epoch: String?, after: Int, size: TerminalSize?, takeover: Boolean) =
            routed(key).let { (terminal, plain) -> terminal.subscribe(plain, epoch, after, size, takeover) }
        override fun subscribeFit(key: SessionKey, epoch: String?, after: Int, size: TerminalSize, takeover: Boolean) =
            routed(key).let { (terminal, plain) -> terminal.subscribeFit(plain, epoch, after, size, takeover) }
        override fun unsubscribe(key: SessionKey) {
            runCatching { routed(key) }.getOrNull()?.let { (terminal, plain) -> terminal.unsubscribe(plain) }
        }
        override fun input(key: SessionKey, text: String, size: TerminalSize?, scroll: Int, at: TerminalCellPosition?, click: TerminalCellPosition?) =
            routed(key).let { (terminal, plain) -> terminal.input(plain, text, size, scroll, at, click) }
        override suspend fun screen(key: SessionKey) = routed(key).let { (terminal, plain) -> terminal.screen(plain) }
        override suspend fun keys(key: SessionKey, keys: List<String>, text: String) =
            routed(key).let { (terminal, plain) -> terminal.keys(plain, keys, text) }
    }
}

/** Builds the [persona.core.moduleapi.ModuleHub] view passed to carried modules for a hub pairing. */
internal fun moduleHubFor(
    identity: String,
    hub: persona.android.data.Hub,
    isCurrent: () -> Boolean,
): persona.core.moduleapi.ModuleHub {
    val socket = hub.connection
    return object : persona.core.moduleapi.ModuleHub {
        override val identity = identity
        override val features = socket.serverFeatures
        override val token: String get() = socket.token
        override val http = socket.http.client
        override fun address() = socket.route.value?.endpoint?.url
        override fun isCurrent() = isCurrent()
    }
}

/** Wait for the [persona.android.di.GroupStack] built for [data] so [AppServices] reuses its single TasksStore. */
internal suspend fun resolveHubStack(
    stacks: Flow<List<persona.android.di.GroupStack>>,
    data: ScopedHubData,
): persona.android.di.GroupStack = stacks.mapNotNull { list -> list.firstOrNull { it.data === data } }.first()

/** What was built for the last route, while the connection has none (reconnecting); a new route builds anew. */
internal fun <R : Any> Flow<HubRoute?>.followingLastRoute(build: (HubRoute) -> R): Flow<R> = filterNotNull().map(build)

/** [delegate] kept through a reconnect: while there is no route its requests fail as unreachable, nothing is sent. */
internal class OnlyWithRoute(private val delegate: KnowledgeRepository, private val hasRoute: () -> Boolean) : KnowledgeRepository {
    override val scope get() = delegate.scope
    private fun <T> routed(block: () -> T): T = if (hasRoute()) block() else throw HubFailure(HubError.NoNetwork)
    override suspend fun list(kind: KnowledgeKind, tag: String?) = routed { delegate }.list(kind, tag)
    override suspend fun detail(kind: KnowledgeKind, id: String) = routed { delegate }.detail(kind, id)
    override suspend fun search(query: String) = routed { delegate }.search(query)
    override suspend fun entry(kind: KnowledgeKind, id: String) = routed { delegate }.entry(kind, id)
    override suspend fun entryWithQuery(kind: KnowledgeKind, id: String, query: String?) =
        routed { delegate }.entryWithQuery(kind, id, query)
    override suspend fun update(kind: KnowledgeKind, id: String, update: KnowledgeUpdate) = routed { delegate }.update(kind, id, update)
    override suspend fun updateEntry(kind: KnowledgeKind, id: String, update: KnowledgeUpdate) =
        routed { delegate }.updateEntry(kind, id, update)
    override suspend fun projectLessons(projectId: String) = routed { delegate }.projectLessons(projectId)
    override suspend fun editProjectLesson(projectId: String, lessonId: String, text: String) =
        routed { delegate }.editProjectLesson(projectId, lessonId, text)
    override suspend fun deleteProjectLesson(projectId: String, lessonId: String) =
        routed { delegate }.deleteProjectLesson(projectId, lessonId)
    override suspend fun makeMinutes(id: String) = routed { delegate }.makeMinutes(id)
    override suspend fun addMinutesTodos(id: String, version: Int, actions: List<String>) =
        routed { delegate }.addMinutesTodos(id, version, actions)
    override suspend fun handOff(id: String, request: MeetingHandoffRequest) = routed { delegate }.handOff(id, request)
    override suspend fun topicsCurationEnabled() = routed { delegate }.topicsCurationEnabled()
    override suspend fun setTopicsCurationEnabled(enabled: Boolean) = routed { delegate }.setTopicsCurationEnabled(enabled)
    override suspend fun liveMeetingRoom(id: String) = routed { delegate }.liveMeetingRoom(id)
    override suspend fun setMeetingAttendance(id: String, role: MeetingAttendanceRole) = routed { delegate }.setMeetingAttendance(id, role)
    override suspend fun putRecording(id: String, upload: RecordingUploadRequest) = routed { delegate }.putRecording(id, upload)
    override suspend fun putRecordingAudio(id: String, atSeconds: Double, pcm16Bytes: ByteArray) =
        routed { delegate }.putRecordingAudio(id, atSeconds, pcm16Bytes)
    override suspend fun appendRecordingSegments(id: String, append: RecordingSegmentsAppendRequest) =
        routed { delegate }.appendRecordingSegments(id, append)
    override suspend fun recordingStates() = routed { delegate }.recordingStates()
    override suspend fun deleteRecording(id: String) = routed { delegate }.deleteRecording(id)
    override suspend fun stopRecording(id: String) = routed { delegate }.stopRecording(id)
    override suspend fun recordingsNow() = routed { delegate }.recordingsNow()
    override suspend fun larkUpcomingMeetings() = routed { delegate }.larkUpcomingMeetings()
    override suspend fun larkCalendarGrant() = routed { delegate }.larkCalendarGrant()
    override suspend fun joinLarkMeeting(request: LarkMeetingJoinRequest) = routed { delegate }.joinLarkMeeting(request)
    override suspend fun larkMeetingJoinStatus(recordingId: LarkJoinRecordingID) = routed { delegate }.larkMeetingJoinStatus(recordingId)
    override suspend fun configureFeishuMeetingPermissions() = routed { delegate }.configureFeishuMeetingPermissions()
}

@Module
@InstallIn(SingletonComponent::class)
object ShellModule {
    @Provides @Singleton fun terminal(services: AppServices): TerminalTransport = services.terminalFacade
}
