package persona.platform.shortcuts

import android.appwidget.AppWidgetManager
import android.content.Context
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.android.EntryPointAccessors
import dagger.hilt.android.qualifiers.ApplicationContext
import dagger.hilt.components.SingletonComponent
import persona.core.contracts.FleetState
import persona.core.contracts.GroupKeys
import persona.core.contracts.Interaction
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.PairingService
import persona.core.contracts.api.SessionsRepository
import persona.core.domain.fleet.FleetSummary
import persona.platform.notify.FleetFeed
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.FlowPreview
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.debounce
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.onEach
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import javax.inject.Inject
import javax.inject.Singleton

/**
 * Keeps the surfaces outside the app in step with the pairing: the widget and the tile redraw when the fleet changes,
 * the launcher's recent agents follow the session list, and all of it empties when the hub is unpaired.
 * Start it once from Application.onCreate; its first reads wait for the pairing restore.
 */
@Singleton
@OptIn(FlowPreview::class)
class SurfacesRuntime internal constructor(
    private val context: Context,
    private val fleet: FleetFeed,
    private val sessions: SessionsRepository,
    private val assistant: AssistantRepository,
    private val interactions: InteractionCenter,
    private val mainChatTray: MainChatTraySource = MainChatTraySource.None,
    private val onlineWarmupGraceMillis: Long = ONLINE_WARMUP_GRACE_MILLIS,
    private val redrawDebounceMillis: Long = REDRAW_DEBOUNCE_MILLIS,
    private val scope: CoroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.Default),
    private val refreshHooks: WidgetRefreshHooks = WidgetRefreshHooks(),
) {
    @Inject constructor(
        @ApplicationContext context: Context,
        fleet: FleetFeed,
        sessions: SessionsRepository,
        assistant: AssistantRepository,
        interactions: InteractionCenter,
        mainChatTray: MainChatTraySource,
    ) : this(
        context = context,
        fleet = fleet,
        sessions = sessions,
        assistant = assistant,
        interactions = interactions,
        mainChatTray = mainChatTray,
        onlineWarmupGraceMillis = ONLINE_WARMUP_GRACE_MILLIS,
    )

    private var started = false
    private val mutableMainChatLivePairing = MutableStateFlow<String?>(null)

    /**
     * Pairing scope whose live main-chat repositories have explicitly settled (either via a live
     * repository emission or after the bounded online warmup window); null while unpaired or warming up.
     */
    internal val mainChatLivePairing: StateFlow<String?> = mutableMainChatLivePairing.asStateFlow()

    @Synchronized fun start() {
        if (started) return
        started = true
        fleet.start()
        ShortcutPublisher.publishFixed(context)
        scope.launch(start = CoroutineStart.UNDISPATCHED) {
            fleet.settled()
            combine(fleet.state, fleet.paired) { state, paired ->
                PersonaWidgetRenderSignature.from(paired = paired, state = state)
            }
                .distinctUntilChanged()
                .debounce(redrawDebounceMillis)
                .collect {
                    refreshHooks.refreshPersona(context)
                    refreshHooks.refreshTile(context)
                }
        }
        scope.launch(start = CoroutineStart.UNDISPATCHED) {
            fleet.settled()
            var warmupJob: Job? = null
            var warmupPairing: String? = null
            var observedPairing: String? = null
            var repoReadiness = MainChatWidgetState.MainChatRepoReadiness()
            var loadedFeed: String? = null

            val repoFlow = combine(assistant.assistant, sessions.sessions, interactions.pending, mainChatTray.tray) { snapshot, list, pending, tray ->
                RepoObservation(snapshot, list, pending, tray)
            }
            combine(
                fleet.paired,
                fleet.connectionState,
                repoFlow,
                mutableMainChatLivePairing,
            ) { paired, connState, repo, settledPairing ->
                MainChatObservation(
                    paired = paired,
                    activePairing = if (paired) fleet.activePairing()?.takeIf(String::isNotBlank) else null,
                    online = connState == ConnectionState.Online,
                    assistant = repo.assistant,
                    sessions = repo.sessions,
                    interactions = repo.interactions,
                    settledPairing = settledPairing,
                    tray = repo.tray,
                )
            }
                .distinctUntilChanged()
                .onEach { obs ->
                    if (!obs.paired) {
                        warmupJob?.cancel()
                        warmupJob = null
                        warmupPairing = null
                        observedPairing = null
                        loadedFeed = null
                        repoReadiness = MainChatWidgetState.MainChatRepoReadiness()
                        mutableMainChatLivePairing.value = null
                        refreshHooks.clearMainChatSnapshots(context)
                        return@onEach
                    }

                    // the main conversation's plans and drafts are in its feed, which no page may have read yet
                    obs.assistant.mainSession?.sessionId?.takeIf { obs.tray != null }?.let { main ->
                        if (main != loadedFeed) {
                            loadedFeed = main
                            mainChatTray.load(main)
                        }
                    }
                    val activePairing = obs.activePairing
                    if (activePairing != observedPairing) {
                        warmupJob?.cancel()
                        warmupJob = null
                        warmupPairing = null
                        observedPairing = activePairing
                        loadedFeed = null
                        repoReadiness = MainChatWidgetState.MainChatRepoReadiness()
                        if (mutableMainChatLivePairing.value != activePairing) {
                            mutableMainChatLivePairing.value = null
                        }
                        // Immediately evict any persisted snapshot belonging to a different or unscoped pairing.
                        MainChatWidgetStore.read(context, activePairing)
                    }

                    repoReadiness = MainChatWidgetState.repositoryReadiness(
                        assistant = obs.assistant,
                        sessions = obs.sessions,
                        interactions = obs.interactions,
                        previous = repoReadiness,
                    )
                    if (activePairing != null && repoReadiness.allReady) {
                        warmupJob?.cancel()
                        warmupJob = null
                        warmupPairing = null
                        if (mutableMainChatLivePairing.value != activePairing) {
                            mutableMainChatLivePairing.value = activePairing
                        }
                    } else if (activePairing != null && mutableMainChatLivePairing.value != activePairing) {
                        if (obs.online) {
                            if (warmupPairing != activePairing || warmupJob?.isActive != true) {
                                warmupJob?.cancel()
                                warmupPairing = activePairing
                                warmupJob = scope.launch {
                                    delay(onlineWarmupGraceMillis)
                                    if (isActive &&
                                        fleet.paired.value &&
                                        fleet.connectionState.value == ConnectionState.Online &&
                                        fleet.activePairing()?.takeIf(String::isNotBlank) == activePairing
                                    ) {
                                        mutableMainChatLivePairing.value = activePairing
                                    }
                                }
                            }
                        } else {
                            warmupJob?.cancel()
                            warmupJob = null
                            warmupPairing = null
                        }
                    }
                }
                .map { obs -> buildMainChatRenderPayload(obs) }
                .distinctUntilChanged()
                .debounce(redrawDebounceMillis)
                .collect { payload ->
                    if (!payload.paired) {
                        refreshHooks.clearMainChatSnapshots(context)
                        refreshHooks.refreshMainChat(context)
                        return@collect
                    }

                    if (payload.liveSettled && payload.activePairing != null && payload.mainSnapshot != null) {
                        refreshHooks.saveMainChatSnapshot(context, payload.activePairing, payload.mainSnapshot, ConversationWidgetPrefs.MAIN_CONVERSATION_KEY)
                        payload.boundSnapshots.forEach { (conversationKey, boundSnapshot) ->
                            refreshHooks.saveMainChatSnapshot(context, payload.activePairing, boundSnapshot, conversationKey)
                        }
                    }
                    refreshHooks.refreshMainChat(context)
                }
        }
        scope.launch(start = CoroutineStart.UNDISPATCHED) {
            fleet.settled()
            fleet.paired
                .drop(1)
                .debounce(redrawDebounceMillis)
                .collect { refreshHooks.refreshAskPersona(context) }
        }
        scope.launch(start = CoroutineStart.UNDISPATCHED) {
            fleet.settled()
            combine(sessions.sessions, fleet.paired) { list, paired ->
                if (paired) list.groupBy { GroupKeys.namespaceOf(it.machineId) }.values.flatMap { rows ->
                    RecentAgents.pick(rows, sessions.supportsFeature(rows.first().machineId, "sessions_hierarchy"))
                }.let { RecentAgents.pick(it, hierarchy = true) } else emptyList()
            }
                .distinctUntilChanged { old, new -> old.map(::label) == new.map(::label) }
                .collect { ShortcutPublisher.publishRecent(context, it) }
        }
    }

    private fun buildMainChatRenderPayload(obs: MainChatObservation): MainChatRenderPayload {
        if (!obs.paired) {
            return MainChatRenderPayload(
                paired = false,
                activePairing = null,
                liveSettled = false,
                mainSnapshot = null,
                boundSnapshots = emptyMap(),
            )
        }
        val activePairing = obs.activePairing
        val liveSettled = MainChatWidgetState.isLiveSettled(
            paired = true,
            activePairing = activePairing,
            settledPairing = obs.settledPairing,
            assistant = obs.assistant,
            sessions = obs.sessions,
            interactions = obs.interactions,
        )
        val mainSnapshot = MainChatWidgetState.build(
            paired = true,
            assistant = obs.assistant,
            sessions = obs.sessions,
            interactions = obs.interactions,
            resources = context.resources,
            tray = obs.tray,
        )
        val boundSnapshots = LinkedHashMap<String, MainChatWidgetSnapshot>()
        if (activePairing != null) {
            ConversationWidgetPrefs.allBindings(context, activePairing).values
                .filterNot { it.isMain }
                .distinctBy { it.conversationKey }
                .forEach { binding ->
                    boundSnapshots[binding.conversationKey] = MainChatWidgetState.build(
                        paired = true,
                        assistant = obs.assistant,
                        sessions = obs.sessions,
                        interactions = obs.interactions,
                        resources = context.resources,
                        targetBinding = binding,
                    )
                }
        }
        return MainChatRenderPayload(
            paired = true,
            activePairing = activePairing,
            liveSettled = liveSettled,
            mainSnapshot = mainSnapshot,
            boundSnapshots = boundSnapshots,
        )
    }

    /**
     * Triggers the initial or reconfigured render for [appWidgetId] on the application-scoped [scope]
     * so destroying [ConversationWidgetConfigureActivity] cannot cancel the Glance update.
     * Targets the matching widget provider when known, or safely updates both configurable widgets otherwise.
     */
    fun refreshConfiguredWidget(appWidgetId: Int): Job = scope.launch {
        when (refreshHooks.resolveWidgetProviderClass(context, appWidgetId)) {
            MainChatWidgetReceiver::class.java.name -> refreshHooks.updateMainChatWidget(context, appWidgetId)
            AskPersonaWidgetReceiver::class.java.name -> refreshHooks.updateAskPersonaWidget(context, appWidgetId)
            else -> {
                refreshHooks.updateMainChatWidget(context, appWidgetId)
                refreshHooks.updateAskPersonaWidget(context, appWidgetId)
            }
        }
    }

    /** What a recent agent's shortcut shows: republish only when that changes. */
    private fun label(session: Session) = Triple(session.key, session.displayTitle, session.assistant)

    private data class RepoObservation(
        val assistant: AssistantSnapshot,
        val sessions: List<Session>,
        val interactions: List<Interaction>,
        val tray: MainChatTray?,
    )

    private data class MainChatObservation(
        val paired: Boolean,
        val activePairing: String?,
        val online: Boolean,
        val assistant: AssistantSnapshot,
        val sessions: List<Session>,
        val interactions: List<Interaction>,
        val settledPairing: String?,
        val tray: MainChatTray? = null,
    )

    private data class MainChatRenderPayload(
        val paired: Boolean,
        val activePairing: String?,
        val liveSettled: Boolean,
        val mainSnapshot: MainChatWidgetSnapshot?,
        val boundSnapshots: Map<String, MainChatWidgetSnapshot>,
    )

    private data class PersonaWidgetVisibleItem(
        val id: String,
        val title: String,
        val place: String,
        val kind: String,
        val detail: String,
        val interaction: String?,
    )

    private data class PersonaWidgetRenderSignature(
        val paired: Boolean,
        val phase: String,
        val needsYou: Int,
        val working: Int,
        val unread: Int,
        val itemCount: Int,
        val visibleItems: List<PersonaWidgetVisibleItem>,
    ) {
        companion object {
            private const val MAX_VISIBLE_ROWS = 3

            fun from(paired: Boolean, state: FleetState): PersonaWidgetRenderSignature {
                if (!paired) {
                    return PersonaWidgetRenderSignature(
                        paired = false,
                        phase = "",
                        needsYou = 0,
                        working = 0,
                        unread = 0,
                        itemCount = 0,
                        visibleItems = emptyList(),
                    )
                }
                return PersonaWidgetRenderSignature(
                    paired = true,
                    phase = FleetSummary.phase(state),
                    needsYou = state.needsYou,
                    working = state.working,
                    unread = state.unread,
                    itemCount = state.items.size,
                    visibleItems = state.items.take(MAX_VISIBLE_ROWS).map { item ->
                        PersonaWidgetVisibleItem(
                            id = item.id,
                            title = item.title,
                            place = item.place,
                            kind = item.kind,
                            detail = item.detail,
                            interaction = item.interaction,
                        )
                    },
                )
            }
        }
    }

    internal companion object {
        const val REDRAW_DEBOUNCE_MILLIS = 1_200L
        const val ONLINE_WARMUP_GRACE_MILLIS = 3_000L
    }
}

/** Injectable side-effect hooks for [SurfacesRuntime] widget persistence and refresh calls. */
internal class WidgetRefreshHooks(
    val saveMainChatSnapshot: (Context, String, MainChatWidgetSnapshot, String) -> Unit = { ctx, pairing, snapshot, key ->
        MainChatWidgetStore.save(ctx, pairing, snapshot, key)
    },
    val clearMainChatSnapshots: (Context) -> Unit = { ctx -> MainChatWidgetStore.clear(ctx) },
    val refreshMainChat: suspend (Context) -> Unit = { ctx -> MainChatWidget.refreshData(ctx) },
    val refreshPersona: suspend (Context) -> Unit = { ctx -> PersonaWidget.refreshData(ctx) },
    val refreshAskPersona: suspend (Context) -> Unit = { ctx -> AskPersonaWidget.refreshData(ctx) },
    val updateMainChatWidget: suspend (Context, Int) -> Unit = { ctx, id -> MainChatWidget.updateWidget(ctx, id) },
    val updateAskPersonaWidget: suspend (Context, Int) -> Unit = { ctx, id -> AskPersonaWidget.updateWidget(ctx, id) },
    val resolveWidgetProviderClass: (Context, Int) -> String? = { ctx, id ->
        val appContext = ctx.applicationContext ?: ctx
        runCatching {
            AppWidgetManager.getInstance(appContext)?.getAppWidgetInfo(id)?.provider?.className
        }.getOrNull()
    },
    val refreshTile: (Context) -> Unit = { ctx -> PersonaTileService.refresh(ctx) },
)

/** For the widget, the tile and the dialog, which the system creates outside Hilt's reach. */
@EntryPoint
@InstallIn(SingletonComponent::class)
internal interface SurfacesDependencies {
    fun fleet(): FleetFeed
    fun sessions(): SessionsRepository
    fun assistant(): AssistantRepository
    fun interactions(): InteractionCenter
    fun pairing(): PairingService
    fun surfaces(): SurfacesRuntime
    fun mainChatTray(): MainChatTraySource
    fun safePause(): persona.platform.phonetools.control.SafePauseController

    companion object {
        fun of(context: Context): SurfacesDependencies =
            EntryPointAccessors.fromApplication(context.applicationContext, SurfacesDependencies::class.java)
    }
}

/** Whether a session is the assistant's, when the session list knows it (null before it has loaded). */
internal fun SessionsRepository.assistant(key: SessionKey): Boolean? = sessions.value.firstOrNull { it.key == key }?.assistant
