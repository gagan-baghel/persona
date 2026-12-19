@file:OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)

package persona.module.knowledge

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import persona.core.contracts.Hello
import persona.core.contracts.HubScope
import persona.core.contracts.GroupKeys
import persona.core.contracts.MeetingLiveEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.pushManager
import persona.core.contracts.api.*
import persona.core.designsystem.UiText
import persona.core.designsystem.operationFeedback
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.*
import androidx.annotation.StringRes
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import java.io.IOException
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicInteger

internal data class KnowledgeFilter(
    val kind: KnowledgeKind = KnowledgeKind.Projects,
    val tag: String? = null,
    val query: String = "",
    val revision: Int = 0,
) {
    fun sameView(other: KnowledgeFilter) = kind == other.kind && tag == other.tag && query == other.query
}

internal data class KnowledgePage(
    val scope: HubScope? = null,
    val filter: KnowledgeFilter = KnowledgeFilter(),
    val loading: Boolean = false,
    val paired: Boolean = true,
    val entries: List<KnowledgeEntry> = emptyList(),
    val tags: List<String> = emptyList(),
    val groups: List<KnowledgeSearchGroup> = emptyList(),
    @StringRes val message: Int? = null,
    /** The list or search shown is the answer to [filter] (not what an earlier one left while this one loads). */
    val loaded: Boolean = false,
)

/** Tagging saved on an entry's page; the list (another view model) reloads to show it. */
internal object KnowledgeEdits {
    val revision = MutableStateFlow(0)
    fun changed() = revision.update { it + 1 }
}

internal class KnowledgeViewModel(
    private val connection: KnowledgeConnection,
    private val dispatcher: CoroutineDispatcher = Dispatchers.Default,
    edits: StateFlow<Int> = KnowledgeEdits.revision,
    initialKind: KnowledgeKind = KnowledgeKind.Projects,
) : ViewModel() {
    // Recordings live under Meetings; normalize deep links such as persona://kb/recordings to that unified list.
    private val filter = MutableStateFlow(
        KnowledgeFilter(kind = if (initialKind == KnowledgeKind.Recordings) KnowledgeKind.Meetings else initialKind),
    )
    /** Names of the entries lists have shown, per pairing: search hits carry little more than an id. */
    private val names = mutableMapOf<String, KnowledgeEntry>()
    private var namesScope: HubScope? = null
    private var last: KnowledgePage? = null
    private val _topicsCuration = MutableStateFlow(TopicsCurationState())
    val topicsCuration = _topicsCuration.asStateFlow()
    private val curationReload = MutableStateFlow(0)
    private var curationToggleJob: Job? = null
    private var curationScope: HubScope? = null

    val page = combine(connection.current, filter, edits) { repository, selection, _ -> repository to selection }
        .flatMapLatest { (repository, selection) -> flow {
            val initial = KnowledgePage(scope = repository?.scope, filter = selection, paired = repository != null)
            if (repository == null) { emit(initial); return@flow }
            // Reloading the same view keeps what it showed until the answer comes (a refresh, a save on an entry's page),
            // and after a failed answer too: the page says it could not reload over what it still shows (#3991).
            val shown = last?.takeIf { it.scope == repository.scope && it.filter.sameView(selection) }
            emit(initial.copy(loading = true, entries = shown?.entries.orEmpty(), tags = shown?.tags.orEmpty(), groups = shown?.groups.orEmpty()))
            try {
                if (selection.query.isBlank()) {
                    val result = if (selection.kind == KnowledgeKind.Meetings) coroutineScope {
                        val meetings = async(start = CoroutineStart.UNDISPATCHED) { repository.list(KnowledgeKind.Meetings, selection.tag) }
                        val recordings = async(start = CoroutineStart.UNDISPATCHED) { repository.list(KnowledgeKind.Recordings, selection.tag) }
                        mergeMeetingLists(meetings.await(), recordings.await())
                    } else repository.list(selection.kind, selection.tag)
                    val entries = withContext(dispatcher) { result.items.filter { it.inScope() }.distinctBy { it.key } }
                    remember(repository.scope, entries)
                    emit(initial.copy(entries = entries, tags = result.tags.orEmpty().distinct(), loaded = true))
                } else {
                    delay(300)
                    val hits = repository.search(selection.query.trim())
                    val missing = hits.mapNotNull { it.reference()?.first }.distinct().filter { kind -> !known(repository.scope, kind) }
                    val listed = coroutineScope { missing.map { kind -> async { runCatching { repository.list(kind).items }.getOrNull() } }.awaitAll() }
                    listed.filterNotNull().forEach { remember(repository.scope, it) }
                    val index = synchronized(names) { names.toMap() }
                    val groups = withContext(dispatcher) { searchGroups(hits, index) }
                    emit(initial.copy(groups = groups, loaded = true))
                }
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (error: Exception) {
                emit(initial.copy(entries = shown?.entries.orEmpty(), tags = shown?.tags.orEmpty(), groups = shown?.groups.orEmpty(),
                    message = loadMessage(error), loaded = shown?.loaded == true))
            }
        } }
        .onEach { if (!it.loading) last = it }
        .stateIn(viewModelScope, SharingStarted.WhileSubscribed(0, 0), KnowledgePage(loading = true))

    private fun remember(scope: HubScope, entries: List<KnowledgeEntry>) = synchronized(names) {
        if (namesScope != scope) { names.clear(); namesScope = scope }
        entries.forEach { names[it.key] = it }
    }

    private fun known(scope: HubScope, kind: KnowledgeKind) = synchronized(names) {
        namesScope == scope && names.keys.any { it.startsWith("${kind.wire}/") }
    }

    fun kind(kind: KnowledgeKind) {
        // Recordings live under Meetings; keep old callers and restored selections opening that one home.
        val listed = if (kind == KnowledgeKind.Recordings) KnowledgeKind.Meetings else kind
        filter.update { it.copy(kind = listed, tag = null) }
    }
    init {
        viewModelScope.launch {
            combine(
                connection.current,
                filter.map { it.kind }.distinctUntilChanged(),
                curationReload,
            ) { repository, kind, _ -> repository to kind }
                .collectLatest { (repository, kind) ->
                    if (repository == null) {
                        curationToggleJob?.cancel()
                        curationScope = null
                        _topicsCuration.value = TopicsCurationState()
                        return@collectLatest
                    }
                    if (curationScope != repository.scope) {
                        curationToggleJob?.cancel()
                        curationScope = repository.scope
                        _topicsCuration.value = TopicsCurationState()
                    }
                    if (kind != KnowledgeKind.Topics) return@collectLatest
                    val current = _topicsCuration.value
                    if (current.loaded && current.loadError == null) return@collectLatest
                    try {
                        val enabled = repository.topicsCurationEnabled()
                        if (connection.current.value?.scope == repository.scope) {
                            _topicsCuration.value = TopicsCurationState(supported = true, loaded = true, enabled = enabled)
                        }
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (_: UnsupportedOperationException) {
                        if (connection.current.value?.scope == repository.scope) {
                            _topicsCuration.value = TopicsCurationState(supported = false, loaded = true)
                        }
                    } catch (error: Exception) {
                        if (connection.current.value?.scope == repository.scope) {
                            _topicsCuration.value = TopicsCurationState(
                                supported = true,
                                loaded = true,
                                enabled = null,
                                loadError = operationFeedback(error).text,
                            )
                        }
                    }
                }
        }
    }

    fun setTopicsCuration(enabled: Boolean) {
        val current = _topicsCuration.value
        if (!current.supported || current.busy || current.enabled == null) return
        val repository = connection.current.value ?: return
        val previous = current.enabled
        _topicsCuration.value = current.copy(enabled = enabled, busy = true, saveError = null)
        curationToggleJob?.cancel()
        curationToggleJob = viewModelScope.launch {
            try {
                val confirmed = repository.setTopicsCurationEnabled(enabled)
                if (connection.current.value?.scope == repository.scope) {
                    _topicsCuration.update { it.copy(enabled = confirmed, busy = false, saveError = null) }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value?.scope == repository.scope) {
                    _topicsCuration.update { it.copy(enabled = previous, busy = false, saveError = operationFeedback(error).text) }
                }
            }
        }
    }

    fun tag(tag: String?) { filter.update { it.copy(tag = tag) } }
    fun query(query: String) { filter.update { it.copy(query = query) } }
    fun refresh() {
        filter.update { it.copy(revision = it.revision + 1) }
        if (filter.value.kind == KnowledgeKind.Topics) {
            _topicsCuration.update { if (it.supported) it.copy(loaded = false, loadError = null) else it }
            curationReload.update { it + 1 }
        }
    }
}

internal data class KnowledgeDetailPage(
    val scope: HubScope? = null,
    val loading: Boolean = true,
    val paired: Boolean = true,
    val detail: KnowledgeDetail? = null,
    val agents: List<Session> = emptyList(),
    val tree: KnowledgeProjectTree? = null,
    val matches: List<KnowledgeMatch>? = null,
    val inbox: List<KnowledgeChatInboxItem> = emptyList(),
    val query: String? = null,
    @StringRes val message: Int? = null,
    /** The reload this page came from ([KnowledgeDetailViewModel.refresh] counts them): a write's read-back waits for a newer one. */
    val reload: Int = 0,
)
internal data class KnowledgeSending(val busy: Boolean = false, @StringRes val message: Int? = null)

/** A recording's minutes being made or turned into to-dos (#2738): [busy] while the write and its read-back are on their way; [message] why one didn't go. */
internal data class KnowledgeMinutesWork(val busy: Boolean = false, val message: UiText? = null)

/** A meeting hand-off: [made] is the hub's answer shown before read-back. */
internal data class KnowledgeMeetingHandoffWork(
    val busy: Boolean = false,
    val error: UiText? = null,
    val made: MeetingHandoff? = null,
)

/** The sheet lives in the ViewModel so Activity recreation cannot lose Retry or replay an earlier success. */
internal data class KnowledgeMeetingHandoffSheet(val again: MeetingHandoff?)

/** The tag editor's save: [saved] counts the saves that went through, so the sheet closes on each; [error] says why one did not. */
internal data class KnowledgeTagging(val busy: Boolean = false, val error: UiText? = null, val saved: Int = 0)

/**
 * An entry's page. [owner] is the assistant whose knowledge base it was opened in (docs/assistant/managers.md "Clients"):
 * the page reads, saves and asks that one's whatever assistant is made current while it is open, so nothing it writes
 * goes to another's. Null (a page restored from before it was kept): the current one's, as the hub client names it.
 * A question about the entry goes to the default's main queue, or to [owner]'s main conversation ([conversations],
 * sent with [messages]) when it is another's.
 */
internal class KnowledgeDetailViewModel(
    private val kind: KnowledgeKind,
    private val id: String,
    private val connection: KnowledgeConnection,
    private val sender: MainConversationSender,
    val owner: String? = null,
    private val conversations: AssistantConversations? = null,
    private val messages: MessageSender? = null,
    internal val sessions: SessionsRepository? = null,
    internal val namespace: String? = null,
    private val hierarchy: () -> Boolean = { false },
    val query: String? = null,
) : ViewModel() {
    private val activeQuery: String? = query?.trim()?.takeIf { it.isNotEmpty() }
    // The hub this page was opened on: its pin names nothing on another one.
    private val pins: kotlin.coroutines.CoroutineContext = ManagerPins.of(KnowledgePrefixes, owner, AssistantManagerChoice.current.value.hubId)
        ?: kotlin.coroutines.EmptyCoroutineContext
    private val revision = MutableStateFlow(0)
    private val authoritativeOverride = MutableStateFlow<Pair<HubScope, KnowledgeDetailResponse>?>(null)
    private var sendJob: Job? = null
    private var factsJob: Job? = null
    private var relationshipJob: Job? = null
    private var allowJob: Job? = null
    private var lessonsLoadJob: Job? = null
    private var lessonsMutateJob: Job? = null
    private var treeJob: Job? = null
    private var treeTargetsJob: Job? = null
    private var attempt: Pair<String, String>? = null
    private val _sending = MutableStateFlow(KnowledgeSending())
    val sending = _sending.asStateFlow()
    private val _tagging = MutableStateFlow(KnowledgeTagging())
    val tagging = _tagging.asStateFlow()
    private val _minutes = MutableStateFlow(KnowledgeMinutesWork())
    val minutesWork = _minutes.asStateFlow()
    private val _meetingHandoff = MutableStateFlow(KnowledgeMeetingHandoffWork())
    val meetingHandoffWork = _meetingHandoff.asStateFlow()
    private val _meetingSheet = MutableStateFlow<KnowledgeMeetingHandoffSheet?>(null)
    val meetingHandoffSheet = _meetingSheet.asStateFlow()
    private val _meetingAttendance = MutableStateFlow(MeetingAttendanceState())
    val meetingAttendance = _meetingAttendance.asStateFlow()
    private val _confirmedFacts = MutableStateFlow(ConfirmedFactsState())
    val confirmedFacts = _confirmedFacts.asStateFlow()
    private val _relationshipRemoval = MutableStateFlow<RelationshipRemovalState?>(null)
    val relationshipRemoval = _relationshipRemoval.asStateFlow()
    private val _relationshipConfirmed = MutableStateFlow<RelationshipConfirmation?>(null)
    val relationshipConfirmed = _relationshipConfirmed.asStateFlow()
    private val _allowBusyKey = MutableStateFlow<String?>(null)
    val allowBusyKey = _allowBusyKey.asStateFlow()
    private val _allowFailure = MutableStateFlow<RelationshipAllowFailure?>(null)
    val allowFailure = _allowFailure.asStateFlow()
    private val _projectLessons = MutableStateFlow(ProjectLessonsState())
    val projectLessons = _projectLessons.asStateFlow()
    private val _projectTreeWork = MutableStateFlow(ProjectTreeWorkState())
    val projectTreeWork = _projectTreeWork.asStateFlow()
    private var attendanceReadJob: Job? = null
    private var attendanceSwitchJob: Job? = null
    private var attendanceReading = false
    private var attendanceReadAgain = false
    private var attendanceReadAfterSwitch = false
    private var attendanceScope: HubScope? = null
    private val opened = Channel<KnowledgeHandoff>(Channel.BUFFERED)
    /** Each question handed over, and where it went. */
    val handoffs = opened.receiveAsFlow()
    private var last: KnowledgeDetailPage? = null
    private val loadedPage = combine(connection.current, revision) { repository, reload -> repository to reload }
        .flatMapLatest { (repository, reload) -> flow {
            val initial = KnowledgeDetailPage(
                scope = repository?.scope,
                paired = repository != null,
                loading = repository != null,
                query = activeQuery,
                reload = reload,
            )
            // A reload (pull, a saved tag) keeps the page on screen until the new one comes.
            val shown = last?.takeIf { repository != null && it.scope == repository.scope && it.detail != null }
            emit(initial.copy(
                detail = shown?.detail,
                agents = shown?.agents.orEmpty(),
                tree = shown?.tree,
                matches = shown?.matches,
                inbox = shown?.inbox.orEmpty(),
            ))
            // A new reload supersedes a write's read-back: `last` already holds that snapshot, so the page stays on
            // screen while this reload's loading state and any failure message show through instead of being masked.
            authoritativeOverride.value = null
            if (repository != null) try {
                val response = withContext(pins) {
                    if (activeQuery != null) repository.entryWithQuery(kind, id, activeQuery)
                    else repository.entry(kind, id)
                }
                authoritativeOverride.value = null
                emit(initial.copy(
                    loading = false,
                    detail = response.detail,
                    agents = projectAgents(response.agents, hierarchy()),
                    tree = response.tree,
                    matches = response.matches,
                    inbox = response.inbox.orEmpty(),
                ))
            } catch (cancelled: CancellationException) { throw cancelled }
            // A failed reload keeps the entry on screen; the page says it could not reload (#3991).
            catch (error: Exception) {
                emit(initial.copy(
                    loading = false,
                    detail = shown?.detail,
                    agents = shown?.agents.orEmpty(),
                    tree = shown?.tree,
                    matches = shown?.matches,
                    inbox = shown?.inbox.orEmpty(),
                    message = loadMessage(error),
                ))
            }
        } }
        .onEach { if (!it.loading) last = it }

    val page = combine(loadedPage, authoritativeOverride) { base, override ->
        if (override != null && base.scope == override.first) {
            base.copy(
                loading = false,
                detail = override.second.detail,
                agents = projectAgents(override.second.agents, hierarchy()),
                // The read-back is a full authoritative answer: an omitted tree, match list or inbox means empty now.
                tree = override.second.tree,
                matches = override.second.matches,
                inbox = override.second.inbox.orEmpty(),
                message = null,
            ).also { last = it }
        } else base
    }.stateIn(viewModelScope, SharingStarted.WhileSubscribed(0, 0), KnowledgeDetailPage(query = activeQuery))

    init {
        viewModelScope.launch {
            connection.current.collect { repository ->
                sendJob?.cancel()
                factsJob?.cancel()
                relationshipJob?.cancel()
                allowJob?.cancel()
                lessonsLoadJob?.cancel()
                lessonsMutateJob?.cancel()
                treeJob?.cancel()
                treeTargetsJob?.cancel()
                attempt = null
                authoritativeOverride.value = null
                _sending.value = KnowledgeSending()
                _tagging.value = KnowledgeTagging()
                _minutes.value = KnowledgeMinutesWork()
                _meetingHandoff.value = KnowledgeMeetingHandoffWork()
                _meetingSheet.value = null
                _confirmedFacts.value = ConfirmedFactsState()
                _relationshipRemoval.value = null
                _relationshipConfirmed.value = null
                _allowBusyKey.value = null
                _allowFailure.value = null
                _projectLessons.value = ProjectLessonsState()
                _projectTreeWork.value = ProjectTreeWorkState()
                attendanceReadJob?.cancel()
                attendanceSwitchJob?.cancel()
                attendanceReadJob = null
                attendanceSwitchJob = null
                attendanceReading = false
                attendanceReadAgain = false
                attendanceReadAfterSwitch = false
                if (repository == null || attendanceScope != repository.scope) {
                    attendanceScope = repository?.scope
                    _meetingAttendance.value = MeetingAttendanceState()
                } else {
                    _meetingAttendance.update { it.cancelPending() }
                }
                while (opened.tryReceive().isSuccess) { }
                if (kind == KnowledgeKind.Recordings && repository != null) {
                    refreshMeetingAttendance()
                }
                if (kind == KnowledgeKind.Projects && repository != null) {
                    refreshProjectLessons()
                }
            }
        }
        if (kind == KnowledgeKind.Recordings) {
            viewModelScope.launch {
                connection.events.collect { event ->
                    when (event) {
                        is Hello -> refreshMeetingAttendance()
                        is MeetingLiveEvent -> {
                            val targetOwner = owner ?: AssistantManagerChoice.current.value.shown
                            if (event.recordingId.equals(id, ignoreCase = true) &&
                                pushManager(event.manager) == targetOwner &&
                                MeetingAttendanceState.wantsRead(event.changed, event.revs, _meetingAttendance.value.roomRev)
                            ) {
                                refreshMeetingAttendance()
                            }
                        }
                        else -> Unit
                    }
                }
            }
        }
    }

    fun refresh() {
        revision.update { it + 1 }
        if (kind == KnowledgeKind.Recordings) refreshMeetingAttendance()
        if (kind == KnowledgeKind.Projects) refreshProjectLessons()
    }

    /** Called when the screen or app returns to the foreground so remote attendance changes arrive promptly. */
    fun onForegroundResume() {
        if (kind == KnowledgeKind.Recordings) refreshMeetingAttendance()
    }

    /**
     * Reads `GET /api/v1/recordings/{id}/live?parts=room`, coalesced to one in-flight read at a time.
     * Any read started before a local switch cannot overwrite the switched role (`epoch != writes`).
     */
    fun refreshMeetingAttendance() {
        if (kind != KnowledgeKind.Recordings) return
        if (connection.current.value == null || _meetingAttendance.value.unsupported) return
        if (attendanceReading) {
            attendanceReadAgain = true
            return
        }
        attendanceReading = true
        val job = viewModelScope.launch(start = CoroutineStart.LAZY) {
            try {
                var again = true
                while (again) {
                    attendanceReadAgain = false
                    readMeetingAttendanceOnce()
                    again = attendanceReadAgain && !_meetingAttendance.value.unsupported
                }
            } finally {
                if (attendanceReadJob === coroutineContext[Job]) {
                    attendanceReading = false
                }
            }
        }
        attendanceReadJob = job
        job.start()
    }

    private suspend fun readMeetingAttendanceOnce() {
        val repository = connection.current.value ?: return
        val epoch = _meetingAttendance.value.writes
        val answer = try {
            checkCurrent(repository)
            withContext(pins) { repository.liveMeetingRoom(id) }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: UnsupportedOperationException) {
            if (connection.current.value === repository) {
                _meetingAttendance.update { it.copy(unsupported = true, canSpeak = false) }
            }
            return
        } catch (_: Exception) {
            return
        }
        if (connection.current.value !== repository) return
        val (next, applied) = _meetingAttendance.value.applyRead(answer, epoch)
        if (applied) {
            _meetingAttendance.value = next
        } else if (next.busy) {
            attendanceReadAfterSwitch = true
        } else {
            attendanceReadAgain = true
        }
    }

    /**
     * Optimistically switches Persona between Participant and Listener (`PUT /api/v1/recordings/{id}/attendance`),
     * settling with the hub's response or rolling back with the hub's failure reason inline.
     */
    fun setMeetingAttendance(role: MeetingAttendanceRole) {
        if (kind != KnowledgeKind.Recordings) return
        val repository = connection.current.value ?: return
        val currentPage = page.value
        val detail = currentPage.detail
        if (detail != null && currentPage.scope != repository.scope) return
        val fallback = detail?.let { RecordingFacts.of(it.meta, it.attendance).attendance }
        val current = _meetingAttendance.value.shown(fallback)
        val (started, ok) = _meetingAttendance.value.begin(role, current)
        if (!ok) return
        _meetingAttendance.value = started
        val job = viewModelScope.launch(start = CoroutineStart.LAZY) {
            try {
                checkCurrent(repository)
                val answer = withContext(pins) { repository.setMeetingAttendance(id, role) }
                checkCurrent(repository)
                _meetingAttendance.update { it.succeeded(answer) }
            } catch (cancelled: CancellationException) {
                if (connection.current.value === repository && attendanceSwitchJob === coroutineContext[Job]) {
                    _meetingAttendance.update { it.copy(pending = null) }
                    if (attendanceReadAfterSwitch) {
                        attendanceReadAfterSwitch = false
                        refreshMeetingAttendance()
                    }
                }
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value === repository) {
                    _meetingAttendance.update { it.failed(meetingAttendanceError(error)) }
                }
            }
            if (connection.current.value === repository && attendanceReadAfterSwitch) {
                attendanceReadAfterSwitch = false
                refreshMeetingAttendance()
            }
        }
        attendanceSwitchJob = job
        job.start()
    }

    /** Hands [question] about the entry to the main chat; [kindName] is the entry's kind in the app's language. */
    fun ask(question: String, kindName: String) {
        if (_sending.value.busy || question.isBlank()) return
        val repository = connection.current.value ?: return
        val currentPage = page.value
        val detail = currentPage.detail ?: return
        if (currentPage.scope != repository.scope) return
        val text = knowledgeContext(detail, kindName) + "\n\n" + question.trim()
        val messageId = attempt?.takeIf { it.first == text }?.second ?: UUID.randomUUID().toString()
        attempt = text to messageId
        _sending.value = KnowledgeSending(busy = true)
        sendJob = viewModelScope.launch {
            try {
                checkCurrent(repository)
                // The data layer owns durable delivery, offline queueing and deduplication.
                // Not the assistant shown now (the default's entry after a switch too): its own main conversation, opened in place.
                val other = owner?.takeIf { it != AssistantManagerChoice.current.value.shown }
                val main = if (other == null) { sender.sendToMain(text, messageId); null } else {
                    val key = checkNotNull(conversations) { "managers unavailable" }.mainConversationOf(other)
                    checkCurrent(repository)
                    checkNotNull(messages) { "agent message sender not wired" }.send(key, text, messageId)
                    key
                }
                checkCurrent(repository)
                attempt = null
                _sending.value = KnowledgeSending(message = R.string.knowledge_ui_handed)
                opened.send(KnowledgeHandoff(owner, main))
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (_: Exception) {
                _sending.value = KnowledgeSending(message = R.string.knowledge_ui_hand_failed)
            }
        }
    }

    /** Saves hand-made tagging, then reads the entry again and has the list reload. */
    fun saveTags(update: KnowledgeUpdate) {
        if (_tagging.value.busy) return
        val repository = connection.current.value ?: return
        val saved = _tagging.value.saved
        _tagging.value = KnowledgeTagging(busy = true, saved = saved)
        viewModelScope.launch {
            try {
                checkCurrent(repository)
                withContext(pins) { repository.update(kind, id, update) }
                checkCurrent(repository)
                _tagging.value = KnowledgeTagging(saved = saved + 1)
                refresh()
                KnowledgeEdits.changed()
            } catch (cancelled: CancellationException) {
                _tagging.value = KnowledgeTagging(saved = saved)
                throw cancelled
            } catch (error: Exception) {
                _tagging.value = KnowledgeTagging(error = operationFeedback(error).text, saved = saved)
            }
        }
    }

    fun dismissTagError() { _tagging.update { it.copy(error = null) } }

    /** Asks the hub for the recording's minutes, new or again (`POST …/minutes`). */
    fun makeMinutes() = minutesWrite { it.makeMinutes(id) }

    /** Makes the minutes' [actions] to-dos (`POST …/minutes/todos`) with the version shown. */
    fun addMinutesTodos(actions: List<String>) {
        val version = page.value.detail?.minutes?.version ?: return
        if (actions.isEmpty()) return
        minutesWrite { it.addMinutesTodos(id, version, actions) }
    }

    /**
     * One write to the minutes, then the recording read back before another is allowed (the web's `readback`): a to-do
     * just added shows as added, and new minutes as writing. `409 minutes_stale` (rewritten since they were shown) reads them
     * back too and says so; nothing is sent again.
     */
    private fun minutesWrite(write: suspend (KnowledgeRepository) -> Unit) {
        if (_minutes.value.busy) return
        val repository = connection.current.value ?: return
        if (page.value.scope != repository.scope) return
        _minutes.value = KnowledgeMinutesWork(busy = true)
        viewModelScope.launch {
            var message: UiText? = null
            try {
                checkCurrent(repository)
                withContext(pins) { write(repository) }
            } catch (cancelled: CancellationException) {
                _minutes.value = KnowledgeMinutesWork()
                throw cancelled
            } catch (error: Exception) {
                val failure = hubCodedFailure(error)
                message = if (failure?.status == 409 && failure.code == "minutes_stale") UiText.Res(R.string.knowledge_ui_minutes_stale)
                    else UiText.Res(R.string.knowledge_ui_minutes_request_failed, listOf(operationFeedback(error).text))
            }
            try {
                checkCurrent(repository)
                val asked = revision.value
                refresh()
                // Until the page is read again after the write (or the pairing changes, which clears all of this).
                page.first { it.scope != repository.scope || (!it.loading && it.reload > asked) }
                checkCurrent(repository)
                _minutes.value = KnowledgeMinutesWork(message = message)
            } catch (cancelled: CancellationException) {
                _minutes.value = KnowledgeMinutesWork()
                throw cancelled
            }
        }
    }

    fun dismissMinutesMessage() { _minutes.update { it.copy(message = null) } }

    /** Hands the meeting to [target], showing the kept answer at once and reading the detail again behind it. */
    fun handOff(target: Session, text: String, transcript: Boolean) {
        if (_meetingHandoff.value.busy) return
        val repository = connection.current.value ?: return
        if (kind != KnowledgeKind.Recordings || page.value.scope != repository.scope) return
        _meetingHandoff.update { it.copy(busy = true, error = null) }
        viewModelScope.launch {
            try {
                checkCurrent(repository)
                val request = MeetingHandoffRequest(GroupKeys.raw(target.machineId), target.sessionId,
                    target.displayTitle, text.trim(), transcript)
                val result = withContext(pins) { repository.handOff(id, request) }.inMeetingGroup(namespace)
                checkCurrent(repository)
                _meetingHandoff.update { it.copy(busy = false, error = null, made = result) }
                if (result.state == "sent") _meetingSheet.value = null
                refresh()
            } catch (cancelled: CancellationException) {
                _meetingHandoff.update { it.copy(busy = false) }
                throw cancelled
            } catch (error: Exception) {
                _meetingHandoff.update { it.copy(busy = false, error = meetingHandoffCallError(error)) }
            }
        }
    }

    fun showMeetingHandoff(again: MeetingHandoff?) { _meetingSheet.value = KnowledgeMeetingHandoffSheet(again) }

    fun dismissMeetingHandoff() {
        _meetingSheet.value = null
        dismissMeetingHandoffError()
    }

    fun dismissMeetingHandoffError() { _meetingHandoff.update { it.copy(error = null) } }

    // ── Confirmed facts ──────────────────────────────────────────────────────

    fun startEditConfirmedFacts() {
        val detail = page.value.detail ?: return
        if (_confirmedFacts.value.editing) return
        val current = detail.confirmedFactsValue
        _confirmedFacts.value = ConfirmedFactsState(
            editing = true,
            initial = current,
            draft = current,
            phase = ConfirmedFactsPhase.Edit,
            error = null,
        )
    }

    fun updateConfirmedFactsDraft(next: String) {
        _confirmedFacts.update { state ->
            if (state.editing && state.phase == ConfirmedFactsPhase.Edit) state.copy(draft = next) else state
        }
    }

    fun cancelEditConfirmedFacts() {
        factsJob?.cancel()
        factsJob = null
        _confirmedFacts.value = ConfirmedFactsState()
    }

    fun saveConfirmedFacts() {
        val state = _confirmedFacts.value
        if (!state.canSave) return
        val repository = connection.current.value ?: return
        val nextPinned = state.draft
        _confirmedFacts.value = state.copy(phase = ConfirmedFactsPhase.Saving, error = null)
        factsJob?.cancel()
        factsJob = viewModelScope.launch {
            try {
                checkCurrent(repository)
                withContext(pins) { repository.updateEntry(kind, id, KnowledgeUpdate(pinned = nextPinned)) }
                checkCurrent(repository)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value === repository) {
                    _confirmedFacts.update { it.copy(phase = ConfirmedFactsPhase.Edit, error = operationFeedback(error).text) }
                }
                return@launch
            }
            readbackConfirmedFacts(repository)
        }
    }

    fun retryConfirmedFactsRefresh() {
        val state = _confirmedFacts.value
        if (!state.editing || state.phase != ConfirmedFactsPhase.RefreshError) return
        val repository = connection.current.value ?: return
        factsJob?.cancel()
        factsJob = viewModelScope.launch { readbackConfirmedFacts(repository) }
    }

    private suspend fun readbackConfirmedFacts(repository: KnowledgeRepository) {
        _confirmedFacts.update { it.copy(phase = ConfirmedFactsPhase.Refreshing, error = null) }
        try {
            checkCurrent(repository)
            val response = withContext(pins) {
                if (activeQuery != null) repository.entryWithQuery(kind, id, activeQuery)
                else repository.entry(kind, id)
            }
            checkCurrent(repository)
            if (response.detail.kind != kind.wire) {
                _confirmedFacts.update {
                    it.copy(
                        phase = ConfirmedFactsPhase.RefreshError,
                        error = UiText.Res(R.string.knowledge_ui_confirmed_facts_entry_changed),
                    )
                }
                return
            }
            authoritativeOverride.value = repository.scope to response
            _confirmedFacts.value = ConfirmedFactsState()
            KnowledgeEdits.changed()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (connection.current.value === repository) {
                _confirmedFacts.update {
                    it.copy(phase = ConfirmedFactsPhase.RefreshError, error = operationFeedback(error).text)
                }
            }
        }
    }

    // ── Relationships ────────────────────────────────────────────────────────

    fun startRemoveRelationship(removal: RelationshipRemoval) {
        if (_relationshipRemoval.value != null) return
        _relationshipConfirmed.value = null
        _relationshipRemoval.value = RelationshipRemovalState(intent = removal, dialogOpen = true)
    }

    fun reopenPendingRelationshipRemoval() {
        _relationshipRemoval.update { it?.copy(dialogOpen = true) }
    }

    fun setRelationshipLockLists(lockLists: Boolean) {
        _relationshipRemoval.update { state ->
            if (state != null && state.phase == RelationshipRemovalPhase.Confirm) state.copy(lockLists = lockLists) else state
        }
    }

    fun dismissRelationshipDialog() {
        val state = _relationshipRemoval.value ?: return
        if (state.working) return
        if (state.phase == RelationshipRemovalPhase.Confirm) {
            _relationshipRemoval.value = null
        } else {
            _relationshipRemoval.value = state.copy(dialogOpen = false)
        }
    }

    fun dismissRelationshipNotice() {
        _relationshipConfirmed.value = null
    }

    fun confirmRemoveRelationship() {
        val state = _relationshipRemoval.value ?: return
        if (state.working || (state.phase != RelationshipRemovalPhase.Confirm && state.phase != RelationshipRemovalPhase.RetryWrite)) return
        val repository = connection.current.value ?: return
        val intent = state.intent
        val lockLists = state.lockLists
        _relationshipRemoval.value = state.copy(
            phase = RelationshipRemovalPhase.Writing,
            writeAccepted = false,
            writeError = null,
            readError = null,
        )
        relationshipJob?.cancel()
        relationshipJob = viewModelScope.launch {
            var accepted = false
            var writeFailure: UiText? = null
            try {
                checkCurrent(repository)
                withContext(pins) {
                    repository.updateEntry(intent.targetKind, intent.targetId, removalUpdate(intent, lockLists))
                }
                checkCurrent(repository)
                accepted = true
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value !== repository) return@launch
                writeFailure = operationFeedback(error).text
            }
            readbackRelationshipRemoval(repository, intent, lockLists, accepted, writeFailure)
        }
    }

    fun retryRelationshipReadback() {
        val state = _relationshipRemoval.value ?: return
        if (state.working || (state.phase != RelationshipRemovalPhase.ReadError && state.phase != RelationshipRemovalPhase.Unconfirmed)) return
        val repository = connection.current.value ?: return
        relationshipJob?.cancel()
        relationshipJob = viewModelScope.launch {
            readbackRelationshipRemoval(repository, state.intent, state.lockLists, state.writeAccepted, state.writeError)
        }
    }

    private suspend fun readbackRelationshipRemoval(
        repository: KnowledgeRepository,
        intent: RelationshipRemoval,
        lockLists: Boolean,
        writeAccepted: Boolean,
        writeError: UiText?,
    ) {
        _relationshipRemoval.update {
            it?.copy(
                phase = RelationshipRemovalPhase.Reading,
                writeAccepted = writeAccepted,
                writeError = writeError,
                readError = null,
            )
        }
        val details = arrayOfNulls<KnowledgeDetail>(2)
        var readFailure: UiText? = null
        coroutineScope {
            val jobs = intent.ends.mapIndexed { index, end ->
                async {
                    try {
                        checkCurrent(repository)
                        val resp = withContext(pins) {
                            if (index == 0 && activeQuery != null) repository.entryWithQuery(end.kind, end.id, activeQuery)
                            else repository.entry(end.kind, end.id)
                        }
                        index to Result.success(resp)
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        index to Result.failure<KnowledgeDetailResponse>(error)
                    }
                }
            }
            for ((index, result) in jobs.awaitAll()) {
                result.fold(
                    onSuccess = { response ->
                        if (!matchesRemovalEnd(intent, response.detail, index)) {
                            if (readFailure == null) readFailure = UiText.Res(R.string.knowledge_ui_confirmed_facts_entry_changed)
                        } else {
                            details[index] = response.detail
                            if (index == 0) authoritativeOverride.value = repository.scope to response
                        }
                    },
                    onFailure = { err ->
                        if (readFailure == null) readFailure = operationFeedback(err as? Exception ?: RuntimeException(err)).text
                    },
                )
            }
        }
        if (connection.current.value !== repository) return
        when {
            readFailure != null -> {
                _relationshipRemoval.update {
                    it?.copy(phase = RelationshipRemovalPhase.ReadError, readError = readFailure)
                }
            }
            removalConfirmed(intent, details.toList(), lockLists) -> {
                _relationshipRemoval.value = null
                _relationshipConfirmed.value = if (lockLists) RelationshipConfirmation.Locked else RelationshipConfirmation.Excluded
                KnowledgeEdits.changed()
            }
            else -> {
                _relationshipRemoval.update {
                    it?.copy(
                        phase = if (writeAccepted) RelationshipRemovalPhase.Unconfirmed else RelationshipRemovalPhase.RetryWrite,
                        readError = null,
                    )
                }
            }
        }
    }

    fun allowRemovedLink(removed: KnowledgeEntry, allowance: RelationshipAllowance) {
        if (_allowBusyKey.value != null) return
        val repository = connection.current.value ?: return
        val detail = page.value.detail ?: return
        val selfId = detail.meta.string("id").ifBlank { detail.id }
        val key = removed.key
        _allowBusyKey.value = key
        _allowFailure.value = null
        allowJob?.cancel()
        allowJob = viewModelScope.launch {
            try {
                checkCurrent(repository)
                withContext(pins) { repository.updateEntry(allowance.targetKind, allowance.targetId, allowance.update) }
                checkCurrent(repository)
                val refreshed = withContext(pins) {
                    if (activeQuery != null) repository.entryWithQuery(kind, selfId, activeQuery)
                    else repository.entry(kind, selfId)
                }
                checkCurrent(repository)
                authoritativeOverride.value = repository.scope to refreshed
                if (refreshed.detail.removed.orEmpty().any { it.kind == removed.kind && it.id == removed.id }) {
                    _allowFailure.value = RelationshipAllowFailure(
                        key = key,
                        message = UiText.Res(R.string.knowledge_ui_rel_allow_unconfirmed, listOf(UiText.Plain(removed.name))),
                    )
                } else {
                    _relationshipConfirmed.value = null
                    KnowledgeEdits.changed()
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value === repository) {
                    _allowFailure.value = RelationshipAllowFailure(
                        key = key,
                        message = UiText.Res(R.string.knowledge_ui_rel_allow_failed, listOf(operationFeedback(error).text)),
                    )
                }
            } finally {
                if (_allowBusyKey.value == key) _allowBusyKey.value = null
            }
        }
    }

    // ── Project lessons ──────────────────────────────────────────────────────

    fun refreshProjectLessons() {
        if (kind != KnowledgeKind.Projects) return
        val repository = connection.current.value ?: return
        lessonsLoadJob?.cancel()
        lessonsLoadJob = viewModelScope.launch {
            try {
                checkCurrent(repository)
                val loaded = withContext(pins) { repository.projectLessons(id) }
                checkCurrent(repository)
                _projectLessons.update { current ->
                    val editingAlive = current.editing?.takeIf { e -> loaded.lessons.any { it.id == e.id } }
                    val deletingAlive = current.deleting?.takeIf { d -> loaded.lessons.any { it.id == d.id } }
                    current.copy(
                        supported = true,
                        loaded = true,
                        list = loaded,
                        editing = editingAlive,
                        editDraft = if (editingAlive != null) current.editDraft else "",
                        editBusy = if (editingAlive != null) current.editBusy else false,
                        editError = if (editingAlive != null) current.editError else null,
                        deleting = deletingAlive,
                        deleteBusy = if (deletingAlive != null) current.deleteBusy else false,
                        deleteError = if (deletingAlive != null) current.deleteError else null,
                    )
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: UnsupportedOperationException) {
                if (connection.current.value === repository) {
                    _projectLessons.value = ProjectLessonsState(supported = false, loaded = true)
                }
            } catch (error: Exception) {
                if (connection.current.value === repository) {
                    // Older hubs (404) or no access (403) hide the section cleanly, matching Web ProjectLessons.tsx;
                    // a passing outage on a refresh keeps the lessons already shown.
                    val status = hubCodedFailure(error)?.status
                    val hides = status == 404 || status == 403
                    _projectLessons.update {
                        if (hides || it.list == null) it.copy(loaded = true, list = null) else it.copy(loaded = true)
                    }
                }
            }
        }
    }

    fun openEditLesson(lesson: ProjectLesson) {
        _projectLessons.update {
            it.copy(editing = lesson, editDraft = lesson.text, editBusy = false, editError = null, notice = null)
        }
    }

    fun updateEditLessonDraft(value: String) {
        _projectLessons.update { if (it.editing != null && !it.editBusy) it.copy(editDraft = value) else it }
    }

    fun closeEditLesson() {
        if (_projectLessons.value.editBusy) return
        _projectLessons.update { it.copy(editing = null, editDraft = "", editBusy = false, editError = null) }
    }

    fun saveEditLesson() {
        val state = _projectLessons.value
        val target = state.editing ?: return
        if (!state.canSaveEdit) return
        val repository = connection.current.value ?: return
        val nextText = state.editTrimmed
        _projectLessons.update { it.copy(editBusy = true, editError = null) }
        lessonsMutateJob?.cancel()
        lessonsMutateJob = viewModelScope.launch {
            try {
                checkCurrent(repository)
                val outcome = withContext(pins) { repository.editProjectLesson(id, target.id, nextText) }
                checkCurrent(repository)
                lessonsLoadJob?.cancel()
                val notice = if (outcome is ProjectLessonMutationResult.ChangedElsewhere) {
                    UiText.Res(R.string.knowledge_ui_lessons_changed_elsewhere)
                } else null
                _projectLessons.update {
                    it.copy(
                        loaded = true,
                        list = outcome.list,
                        editing = null,
                        editDraft = "",
                        editBusy = false,
                        editError = null,
                        notice = notice,
                    )
                }
            } catch (cancelled: CancellationException) {
                if (connection.current.value === repository) {
                    _projectLessons.update { it.copy(editBusy = false) }
                }
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value === repository) {
                    _projectLessons.update {
                        it.copy(
                            editBusy = false,
                            editError = UiText.Res(R.string.knowledge_ui_lessons_save_failed, listOf(operationFeedback(error).text)),
                        )
                    }
                }
            }
        }
    }

    fun openDeleteLesson(lesson: ProjectLesson) {
        _projectLessons.update { it.copy(deleting = lesson, deleteBusy = false, deleteError = null, notice = null) }
    }

    fun closeDeleteLesson() {
        if (_projectLessons.value.deleteBusy) return
        _projectLessons.update { it.copy(deleting = null, deleteBusy = false, deleteError = null) }
    }

    fun confirmDeleteLesson() {
        val state = _projectLessons.value
        val target = state.deleting ?: return
        if (state.deleteBusy) return
        val repository = connection.current.value ?: return
        _projectLessons.update { it.copy(deleteBusy = true, deleteError = null) }
        lessonsMutateJob?.cancel()
        lessonsMutateJob = viewModelScope.launch {
            try {
                checkCurrent(repository)
                val outcome = withContext(pins) { repository.deleteProjectLesson(id, target.id) }
                checkCurrent(repository)
                lessonsLoadJob?.cancel()
                val notice = if (outcome is ProjectLessonMutationResult.ChangedElsewhere) {
                    UiText.Res(R.string.knowledge_ui_lessons_changed_elsewhere)
                } else null
                _projectLessons.update {
                    it.copy(
                        loaded = true,
                        list = outcome.list,
                        deleting = null,
                        deleteBusy = false,
                        deleteError = null,
                        notice = notice,
                    )
                }
            } catch (cancelled: CancellationException) {
                if (connection.current.value === repository) {
                    _projectLessons.update { it.copy(deleteBusy = false) }
                }
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value === repository) {
                    _projectLessons.update {
                        it.copy(
                            deleteBusy = false,
                            deleteError = UiText.Res(R.string.knowledge_ui_lessons_delete_failed, listOf(operationFeedback(error).text)),
                        )
                    }
                }
            }
        }
    }

    fun dismissLessonNotice() {
        _projectLessons.update { it.copy(notice = null) }
    }

    // ── Project tree editing ─────────────────────────────────────────────────

    fun loadProjectMoveTargets() {
        if (kind != KnowledgeKind.Projects) return
        val repository = connection.current.value ?: return
        _projectTreeWork.update { it.copy(loadingTargets = true, error = null) }
        treeTargetsJob?.cancel()
        treeTargetsJob = viewModelScope.launch {
            try {
                checkCurrent(repository)
                val list = withContext(pins) { repository.list(KnowledgeKind.Projects) }
                checkCurrent(repository)
                _projectTreeWork.update { it.copy(loadingTargets = false, projects = list.items) }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value === repository) {
                    // A read failed, so say why it could not load (offline, timed out…), not a write's "unconfirmed".
                    _projectTreeWork.update { it.copy(loadingTargets = false, error = UiText.Res(loadMessage(error))) }
                }
            }
        }
    }

    fun moveProject(targetParentId: String?, targetParentName: String? = null) {
        if (kind != KnowledgeKind.Projects || _projectTreeWork.value.busy) return
        val repository = connection.current.value ?: return
        val currentName = page.value.detail?.entry()?.name ?: id
        val previousParent = page.value.tree?.parent?.id.orEmpty()
        _projectTreeWork.update { it.copy(busy = true, error = null) }
        treeJob?.cancel()
        treeJob = viewModelScope.launch {
            try {
                checkCurrent(repository)
                val answer = withContext(pins) {
                    repository.updateEntry(KnowledgeKind.Projects, id, KnowledgeUpdate(parent = targetParentId.orEmpty()))
                }
                checkCurrent(repository)
                val undoParent = answer.undo?.parent ?: previousParent
                val bannerText = if (targetParentId.isNullOrBlank()) {
                    UiText.Res(R.string.knowledge_ui_tree_moved_top, listOf(UiText.Plain(currentName)))
                } else {
                    UiText.Res(
                        R.string.knowledge_ui_tree_moved_under,
                        listOf(UiText.Plain(currentName), UiText.Plain(targetParentName ?: targetParentId)),
                    )
                }
                _projectTreeWork.update {
                    it.copy(
                        busy = false,
                        error = null,
                        undo = ProjectTreeUndoBanner(bannerText, id, KnowledgeUpdate(parent = undoParent)),
                    )
                }
                refresh()
                KnowledgeEdits.changed()
            } catch (cancelled: CancellationException) {
                if (connection.current.value === repository) _projectTreeWork.update { it.copy(busy = false) }
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value === repository) {
                    _projectTreeWork.update {
                        it.copy(
                            busy = false,
                            error = UiText.Res(R.string.knowledge_ui_tree_move_failed, listOf(operationFeedback(error).text)),
                        )
                    }
                }
            }
        }
    }

    fun moveChildProjectOut(childId: String, childName: String) {
        if (kind != KnowledgeKind.Projects || _projectTreeWork.value.busy) return
        val repository = connection.current.value ?: return
        val grandParent = page.value.tree?.parent
        _projectTreeWork.update { it.copy(busy = true, error = null) }
        treeJob?.cancel()
        treeJob = viewModelScope.launch {
            try {
                checkCurrent(repository)
                val answer = withContext(pins) {
                    repository.updateEntry(
                        KnowledgeKind.Projects,
                        childId,
                        KnowledgeUpdate(parent = grandParent?.id.orEmpty()),
                    )
                }
                checkCurrent(repository)
                val undoParent = answer.undo?.parent ?: id
                val bannerText = if (grandParent == null) {
                    UiText.Res(R.string.knowledge_ui_tree_moved_top, listOf(UiText.Plain(childName)))
                } else {
                    UiText.Res(
                        R.string.knowledge_ui_tree_moved_under,
                        listOf(UiText.Plain(childName), UiText.Plain(grandParent.name ?: grandParent.id)),
                    )
                }
                _projectTreeWork.update {
                    it.copy(
                        busy = false,
                        error = null,
                        undo = ProjectTreeUndoBanner(bannerText, childId, KnowledgeUpdate(parent = undoParent)),
                    )
                }
                refresh()
                KnowledgeEdits.changed()
            } catch (cancelled: CancellationException) {
                if (connection.current.value === repository) _projectTreeWork.update { it.copy(busy = false) }
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value === repository) {
                    _projectTreeWork.update {
                        it.copy(
                            busy = false,
                            error = UiText.Res(R.string.knowledge_ui_tree_move_failed, listOf(operationFeedback(error).text)),
                        )
                    }
                }
            }
        }
    }

    fun renameProject(newName: String, onDone: () -> Unit = {}) {
        val trimmed = newName.trim()
        if (kind != KnowledgeKind.Projects || trimmed.isEmpty() || _projectTreeWork.value.busy) return
        val repository = connection.current.value ?: return
        _projectTreeWork.update { it.copy(busy = true, error = null) }
        treeJob?.cancel()
        treeJob = viewModelScope.launch {
            try {
                checkCurrent(repository)
                withContext(pins) {
                    repository.updateEntry(KnowledgeKind.Projects, id, KnowledgeUpdate(name = trimmed))
                }
                checkCurrent(repository)
                _projectTreeWork.update { it.copy(busy = false, error = null) }
                onDone()
                refresh()
                KnowledgeEdits.changed()
            } catch (cancelled: CancellationException) {
                if (connection.current.value === repository) _projectTreeWork.update { it.copy(busy = false) }
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value === repository) {
                    _projectTreeWork.update { it.copy(busy = false, error = operationFeedback(error).text) }
                }
            }
        }
    }

    fun saveMilestone(edit: KnowledgeMilestoneEdit, @StringRes doneMessageRes: Int, onDone: () -> Unit = {}) {
        if (kind != KnowledgeKind.Projects || _projectTreeWork.value.busy) return
        val repository = connection.current.value ?: return
        _projectTreeWork.update { it.copy(busy = true, error = null) }
        treeJob?.cancel()
        treeJob = viewModelScope.launch {
            try {
                checkCurrent(repository)
                val answer = withContext(pins) {
                    repository.updateEntry(KnowledgeKind.Projects, id, KnowledgeUpdate(milestone = edit))
                }
                checkCurrent(repository)
                val undoBanner = answer.undo?.milestones?.let { previous ->
                    ProjectTreeUndoBanner(
                        message = UiText.Res(doneMessageRes),
                        targetProjectId = id,
                        undoUpdate = KnowledgeUpdate(milestones = previous),
                    )
                }
                _projectTreeWork.update { it.copy(busy = false, error = null, undo = undoBanner) }
                onDone()
                refresh()
                KnowledgeEdits.changed()
            } catch (cancelled: CancellationException) {
                if (connection.current.value === repository) _projectTreeWork.update { it.copy(busy = false) }
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value === repository) {
                    _projectTreeWork.update { it.copy(busy = false, error = operationFeedback(error).text) }
                }
            }
        }
    }

    fun undoProjectTree() {
        val banner = _projectTreeWork.value.undo ?: return
        if (_projectTreeWork.value.busy) return
        val repository = connection.current.value ?: return
        _projectTreeWork.update { it.copy(busy = true, error = null) }
        treeJob?.cancel()
        treeJob = viewModelScope.launch {
            try {
                checkCurrent(repository)
                withContext(pins) {
                    repository.updateEntry(KnowledgeKind.Projects, banner.targetProjectId, banner.undoUpdate)
                }
                checkCurrent(repository)
                _projectTreeWork.update { it.copy(busy = false, error = null, undo = null) }
                refresh()
                KnowledgeEdits.changed()
            } catch (cancelled: CancellationException) {
                if (connection.current.value === repository) _projectTreeWork.update { it.copy(busy = false) }
                throw cancelled
            } catch (error: Exception) {
                if (connection.current.value === repository) {
                    _projectTreeWork.update { it.copy(busy = false, error = operationFeedback(error).text) }
                }
            }
        }
    }

    fun dismissProjectTreeUndo() { _projectTreeWork.update { it.copy(undo = null) } }
    fun dismissProjectTreeError() { _projectTreeWork.update { it.copy(error = null) } }

    private fun checkCurrent(repository: KnowledgeRepository) {
        if (connection.current.value !== repository) throw CancellationException("Pairing changed")
    }
}

/** The knowledge base's routes (segments under /api/v1): an entry's page pins its assistant on them. */
internal val KnowledgePrefixes = listOf(listOf("kb"), listOf("kb-search"), listOf("recordings"))

/** A question handed over from an entry's page: to [owner]'s ([main], its main conversation; null: the main queue). */
internal data class KnowledgeHandoff(val owner: String?, val main: SessionKey?)

@StringRes
internal fun loadMessage(error: Exception): Int {
    val failure = hubCodedFailure(error)
    return when {
        failure?.code == "kb_disabled" -> R.string.knowledge_ui_disabled_text
        failure?.code == "kb_unavailable" -> R.string.knowledge_ui_opening
        failure?.code == "kb_read_only" -> persona.core.designsystem.R.string.designsystem_knowledge_read_only
        failure?.code == "assistant_offline" -> persona.core.designsystem.R.string.designsystem_feedback_assistant_restarting
        failure?.code == "node_unreachable" -> persona.core.designsystem.R.string.designsystem_feedback_computer_offline
        failure?.code == "timeout" || failure?.status == 504 -> R.string.knowledge_ui_timeout
        failure?.status == 401 -> persona.core.designsystem.R.string.designsystem_feedback_pairing_expired
        failure?.status == 403 -> R.string.knowledge_ui_forbidden
        failure?.status == 404 -> R.string.knowledge_ui_missing
        failure?.status != null -> R.string.knowledge_ui_unreadable
        error is IOException -> R.string.knowledge_ui_unreachable
        else -> R.string.knowledge_ui_unreadable
    }
}

/** The two outlines of the knowledge map: the topics' points, or the projects and what each says. */
internal enum class MapSide(val kind: KnowledgeKind) { Topics(KnowledgeKind.Topics), Projects(KnowledgeKind.Projects) }

/**
 * What the knowledge map draws: the list of [side]'s kind and, as they arrive, the details the outline is built from.
 * [loading] holds while details are still coming (the rows already there stay); [failed] counts details that could not be
 * read (their entries still have a row).
 */
internal data class KnowledgeMapPage(
    val scope: HubScope? = null,
    val side: MapSide = MapSide.Topics,
    val paired: Boolean = true,
    val loading: Boolean = true,
    /** The list is the answer to [side] (not what the other side left while this one loads). */
    val loaded: Boolean = false,
    val entries: List<KnowledgeEntry> = emptyList(),
    val details: Map<String, KnowledgeDetail> = emptyMap(),
    val failed: Int = 0,
    @StringRes val message: Int? = null,
)

/** How many details the map reads at once (as iOS's map). */
internal const val MAP_DETAIL_PARALLEL = 6

internal class KnowledgeMapViewModel(
    connection: KnowledgeConnection,
    private val dispatcher: CoroutineDispatcher = Dispatchers.Default,
    /** The assistant whose knowledge base the map was opened in: every read names it, whoever is current later. */
    val owner: String? = null,
) : ViewModel() {
    private val pins: kotlin.coroutines.CoroutineContext = ManagerPins.of(KnowledgePrefixes, owner, AssistantManagerChoice.current.value.hubId)
        ?: kotlin.coroutines.EmptyCoroutineContext
    private data class Query(val side: MapSide = MapSide.Topics, val revision: Int = 0)

    private val query = MutableStateFlow(Query())
    private val last = mutableMapOf<MapSide, KnowledgeMapPage>()

    val page = combine(connection.current, query) { repository, selection -> repository to selection }
        .flatMapLatest { (repository, selection) -> channelFlow {
            val side = selection.side
            val initial = KnowledgeMapPage(scope = repository?.scope, side = side, paired = repository != null)
            if (repository == null) { send(initial.copy(loading = false)); return@channelFlow }
            // Reloading keeps what the side showed until the new answer comes; a failed reload keeps it too.
            val shown = last[side]?.takeIf { it.scope == repository.scope }
            send(initial.copy(entries = shown?.entries.orEmpty(), details = shown?.details.orEmpty(), failed = shown?.failed ?: 0,
                loaded = shown?.loaded == true))
            try {
                val result = withContext(pins) { repository.list(side.kind) }
                val entries = withContext(dispatcher) { result.items.filter { it.kind == side.kind.wire }.distinctBy { it.key } }
                // Merged and "not a project" ones are not on the projects' map: their details are not read.
                val wanted = entries.filter { side == MapSide.Topics || it.projectStatus !in setOf("ignored", "merged") }
                val got = ConcurrentHashMap<String, KnowledgeDetail>().also { map ->
                    shown?.details?.forEach { (id, detail) -> if (wanted.any { it.id == id }) map[id] = detail }
                }
                val failures = AtomicInteger(0)
                val finished = AtomicInteger(0)
                fun snapshot(loading: Boolean) = initial.copy(loading = loading, loaded = true, entries = entries, details = got.toMap(),
                    failed = failures.get())
                send(snapshot(loading = wanted.isNotEmpty()))
                val gate = Semaphore(MAP_DETAIL_PARALLEL)
                coroutineScope {
                    wanted.forEach { entry -> launch {
                        gate.withPermit {
                            try { got[entry.id] = withContext(pins) { repository.detail(side.kind, entry.id) } }
                            catch (cancelled: CancellationException) { throw cancelled }
                            catch (_: Exception) { failures.incrementAndGet() }
                        }
                        if (finished.incrementAndGet() % MAP_DETAIL_PARALLEL == 0) send(snapshot(loading = true))
                    } }
                }
                send(snapshot(loading = false))
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (error: Exception) {
                send(initial.copy(loading = false, entries = shown?.entries.orEmpty(), details = shown?.details.orEmpty(),
                    failed = shown?.failed ?: 0, message = loadMessage(error), loaded = shown?.loaded == true))
            }
        } }
        .onEach { if (!it.loading && it.message == null && it.paired) last[it.side] = it }
        .stateIn(viewModelScope, SharingStarted.WhileSubscribed(0, 0), KnowledgeMapPage(loading = true))

    fun side(side: MapSide) { query.update { it.copy(side = side) } }
    fun refresh() { query.update { it.copy(revision = it.revision + 1) } }
}
