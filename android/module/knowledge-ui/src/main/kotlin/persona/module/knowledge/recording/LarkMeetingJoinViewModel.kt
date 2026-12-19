package persona.module.knowledge.recording

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.receiveAsFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import persona.core.contracts.Hello
import persona.core.contracts.HubScope
import persona.core.contracts.api.KnowledgeConnection
import persona.core.contracts.api.KnowledgeKind
import persona.core.contracts.api.KnowledgeRepository
import persona.core.contracts.api.LARK_MEETING_JOIN_FEATURE
import persona.core.contracts.api.hubCodedFailure
import persona.core.contracts.generated.LarkCalendarAccess
import persona.core.contracts.generated.LarkJoinRecordingID
import persona.core.contracts.generated.LarkMeetingJoin
import persona.core.contracts.generated.LarkMeetingJoinAction
import persona.core.contracts.generated.LarkMeetingJoinErrorCode
import persona.core.contracts.generated.LarkMeetingJoinRequest
import persona.core.contracts.generated.LarkMeetingJoinState
import persona.core.contracts.generated.LarkUpcomingMeeting

/**
 * State machine and polling coordinator for sending the Feishu meeting bot into an owner-picked meeting
 * (`docs/protocol/protocol.md` "Joining a Feishu meeting the owner picks", #32151) and watching active
 * recordings elsewhere (`GET /api/v1/recordings?now=1`).
 */
internal class LarkMeetingJoinViewModel(
    private val connection: KnowledgeConnection,
    private val nowMillis: () -> Long = { System.currentTimeMillis() },
    private val waitingPollMillis: Long = LARK_WAITING_POLL_MILLIS,
    private val grantPollMillis: Long = LARK_GRANT_POLL_MILLIS,
    private val grantWaitMillis: Long = LARK_GRANT_WAIT_MILLIS,
    private val elsewherePollMillis: Long = RECORDINGS_ELSEWHERE_POLL_MILLIS,
) : ViewModel() {

    private val _state = MutableStateFlow(LarkMeetingUiState())
    val state: StateFlow<LarkMeetingUiState> = _state.asStateFlow()

    private val _openRecordingEvents = Channel<String>(Channel.BUFFERED)
    val openRecordingEvents = _openRecordingEvents.receiveAsFlow()

    private var currentScope: HubScope? = connection.current.value?.scope
    private var scopeGeneration: Long = 0L
    private var featureEnabled: Boolean = false
    private var meetingsVisible: Boolean = false
    private var appForeground: Boolean = true
    private var joinGeneration: Long = 0L

    private enum class LostStateProbe {
        Exists,
        NotFound,
        TransientError,
    }

    private var upcomingJob: Job? = null
    private var grantPollJob: Job? = null
    private var grantJob: Job? = null
    private var joinJob: Job? = null
    private var waitingPollJob: Job? = null
    private var waitingOneShotJob: Job? = null
    private var cancelJob: Job? = null
    private var permissionsJob: Job? = null
    private var elsewherePollJob: Job? = null
    private var elsewhereRefreshJob: Job? = null

    init {
        viewModelScope.launch {
            connection.current.collect { repository ->
                val nextScope = repository?.scope
                if (nextScope != currentScope) {
                    currentScope = nextScope
                    resetForScopeChange()
                    if (repository != null && meetingsVisible) {
                        syncLoops()
                        refreshElsewhere()
                        if (_state.value.isLarkSelected(featureEnabled)) {
                            loadUpcoming(quiet = false)
                        }
                    }
                } else if (repository != null) {
                    // Same-scope route reconnect replaced the KnowledgeRepository instance.
                    // Keep active state and ensure polling loops continue against the fresh instance.
                    syncLoops()
                }
            }
        }
        viewModelScope.launch {
            connection.events.collect { event ->
                if (event is Hello) {
                    val listed = LARK_MEETING_JOIN_FEATURE in event.features
                    if (listed) {
                        // A new hello handshake confirmed lark_meeting_join is available again:
                        // clear hiddenByHub so the Feishu option recovers without hub switch.
                        if (_state.value.hiddenByHub) {
                            _state.update { it.copy(hiddenByHub = false) }
                        }
                        if (!featureEnabled) {
                            setFeatureEnabled(true)
                        }
                    } else if (event.features.isNotEmpty() && featureEnabled) {
                        setFeatureEnabled(false)
                    }
                }
            }
        }
    }

    private fun isScopeCurrent(scope: HubScope, scopeGen: Long): Boolean =
        scopeGen == scopeGeneration && currentScope == scope

    fun setFeatureEnabled(enabled: Boolean) {
        if (featureEnabled == enabled) return
        featureEnabled = enabled
        if (!enabled) {
            stopLarkJobs()
            _state.update { current ->
                current.copy(
                    sourceChoice = MeetingSourceChoice.ThisDevice,
                    join = null,
                )
            }
        } else {
            // Re-enabled by hello capabilities (false -> true): clear hiddenByHub (mirrors iOS).
            if (_state.value.hiddenByHub) {
                _state.update { it.copy(hiddenByHub = false) }
            }
            if (meetingsVisible && _state.value.isLarkSelected(featureEnabled) && !_state.value.calendarLoadedOnce) {
                loadUpcoming(quiet = false)
            }
        }
        syncLoops()
    }

    fun setMeetingsTabVisible(visible: Boolean) {
        if (meetingsVisible == visible) return
        meetingsVisible = visible
        if (visible) {
            refreshElsewhere()
            val cur = _state.value
            if (cur.isLarkSelected(featureEnabled) && cur.join == null && !cur.calendarLoadedOnce) {
                loadUpcoming(quiet = false)
            }
            if (cur.join?.phase == LarkJoinPhase.Waiting && cur.join.recordingId != null) {
                pollWaitingOnce()
            }
        }
        syncLoops()
    }

    fun setAppForeground(foreground: Boolean) {
        val resumed = !appForeground && foreground
        appForeground = foreground
        if (resumed && meetingsVisible) {
            refreshElsewhere()
            val cur = _state.value
            if (cur.join?.phase == LarkJoinPhase.Waiting && cur.join.recordingId != null) {
                pollWaitingOnce()
            } else if (cur.isLarkSelected(featureEnabled) && cur.join == null) {
                loadUpcoming(quiet = true)
            }
        }
        syncLoops()
    }

    fun refresh() {
        if (!meetingsVisible) return
        refreshElsewhere()
        val cur = _state.value
        if (cur.join?.phase == LarkJoinPhase.Waiting && cur.join.recordingId != null) {
            pollWaitingOnce()
        } else if (cur.isLarkSelected(featureEnabled) && cur.join == null) {
            loadUpcoming(quiet = false)
        }
    }

    fun selectSource(choice: MeetingSourceChoice) {
        if (choice == MeetingSourceChoice.FeishuMeeting && !_state.value.isLarkAvailable(featureEnabled)) return
        _state.update { it.copy(sourceChoice = choice) }
        if (choice == MeetingSourceChoice.FeishuMeeting && _state.value.join == null && !_state.value.calendarLoadedOnce) {
            loadUpcoming(quiet = false)
        }
        syncLoops()
    }

    fun selectEvent(event: LarkUpcomingMeeting) {
        _state.update { cur ->
            val alreadyPicked = cur.pick.event?.eventId == event.eventId
            cur.copy(
                pick = if (alreadyPicked) {
                    cur.pick.copy(event = null)
                } else {
                    cur.pick.copy(
                        event = event,
                        number = "",
                        numberRefused = false,
                        numberErrorMessage = null,
                    )
                },
            )
        }
    }

    fun updateNumber(raw: String) {
        val normalized = normalizeMeetingNumberInput(raw)
        _state.update { cur ->
            cur.copy(
                pick = cur.pick.copy(
                    number = normalized,
                    event = if (normalized.isNotBlank()) null else cur.pick.event,
                    numberRefused = false,
                    numberErrorMessage = null,
                ),
            )
        }
    }

    fun updatePassword(raw: String) {
        val bounded = raw.take(LARK_PASSWORD_MAX)
        _state.update { cur -> cur.copy(pick = cur.pick.copy(password = bounded)) }
    }

    fun togglePasswordExpanded() {
        _state.update { cur ->
            cur.copy(pick = cur.pick.copy(passwordExpanded = !cur.pick.passwordExpanded))
        }
    }

    fun loadUpcoming(quiet: Boolean = false) {
        if (!_state.value.isLarkAvailable(featureEnabled)) return
        val repository = connection.current.value ?: return
        val scope = repository.scope
        val scopeGen = scopeGeneration
        upcomingJob?.cancel()
        if (!quiet) {
            _state.update { it.copy(calendar = LarkCalendarState.Loading) }
        }
        upcomingJob = viewModelScope.launch {
            try {
                val response = repository.larkUpcomingMeetings()
                if (!isScopeCurrent(scope, scopeGen)) return@launch
                val calendarState = when (response.calendar) {
                    LarkCalendarAccess.Ready -> {
                        val validEvents = response.events.filter { event ->
                            event.eventId.raw.isNotBlank() &&
                                event.meetingNo.isNotBlank() &&
                                parseLarkInstant(event.start) != null
                        }
                        LarkCalendarState.Ready(validEvents)
                    }
                    LarkCalendarAccess.NeedsGrant -> {
                        val link = if (response.grantPending == true) safeExternalWebUrl(response.grantLink) else null
                        val previous = _state.value.calendar as? LarkCalendarState.NeedsGrant
                        LarkCalendarState.NeedsGrant(
                            grantPending = link != null,
                            grantLink = link,
                            askingGrant = false,
                            openedGrant = if (link != null) previous?.openedGrant == true else false,
                            grantError = false,
                        )
                    }
                    LarkCalendarAccess.Unavailable,
                    is LarkCalendarAccess.Unknown,
                    -> LarkCalendarState.Unavailable
                }
                _state.update { cur ->
                    val syncedPick = if (calendarState is LarkCalendarState.Ready && cur.pick.event != null) {
                        val updated = calendarState.events.firstOrNull { it.eventId == cur.pick.event.eventId }
                        cur.pick.copy(event = updated)
                    } else if (calendarState !is LarkCalendarState.Ready && cur.pick.event != null) {
                        cur.pick.copy(event = null)
                    } else {
                        cur.pick
                    }
                    cur.copy(
                        calendar = calendarState,
                        calendarLoadedOnce = true,
                        pick = syncedPick,
                    )
                }
                syncLoops()
            } catch (cancelled: CancellationException) {
                currentCoroutineContext().ensureActive()
                if (!isScopeCurrent(scope, scopeGen)) return@launch
                if (!quiet) {
                    _state.update { it.copy(calendar = LarkCalendarState.Failed, calendarLoadedOnce = true) }
                }
            } catch (error: Exception) {
                if (!isScopeCurrent(scope, scopeGen)) return@launch
                val larkError = parseLarkMeetingJoinError(error)
                if (larkError?.code?.hidesLarkOption() == true) {
                    hideLarkOption()
                    return@launch
                }
                if (!quiet) {
                    _state.update { it.copy(calendar = LarkCalendarState.Failed, calendarLoadedOnce = true) }
                }
            }
        }
    }

    fun requestCalendarGrant(onOpenLink: (String) -> Unit) {
        if (!_state.value.isLarkAvailable(featureEnabled)) return
        val currentCalendar = _state.value.calendar as? LarkCalendarState.NeedsGrant ?: return
        if (currentCalendar.askingGrant) return
        if (currentCalendar.grantPending && currentCalendar.grantLink != null) {
            markGrantOpened()
            onOpenLink(currentCalendar.grantLink)
            return
        }
        val repository = connection.current.value ?: return
        val scope = repository.scope
        val scopeGen = scopeGeneration
        grantJob?.cancel()
        _state.update { cur ->
            val cal = cur.calendar as? LarkCalendarState.NeedsGrant ?: return@update cur
            cur.copy(calendar = cal.copy(askingGrant = true, grantError = false))
        }
        grantJob = viewModelScope.launch {
            try {
                val answer = repository.larkCalendarGrant()
                if (!isScopeCurrent(scope, scopeGen)) return@launch
                val link = safeExternalWebUrl(answer.link)
                if (link == null) {
                    _state.update { cur ->
                        val cal = cur.calendar as? LarkCalendarState.NeedsGrant ?: return@update cur
                        cur.copy(calendar = cal.copy(askingGrant = false, grantError = true))
                    }
                    return@launch
                }
                _state.update { cur ->
                    cur.copy(
                        calendar = LarkCalendarState.NeedsGrant(
                            grantPending = true,
                            grantLink = link,
                            askingGrant = false,
                            openedGrant = true,
                            grantError = false,
                        ),
                    )
                }
                syncLoops()
                onOpenLink(link)
            } catch (cancelled: CancellationException) {
                currentCoroutineContext().ensureActive()
                if (!isScopeCurrent(scope, scopeGen)) return@launch
                _state.update { cur ->
                    val cal = cur.calendar as? LarkCalendarState.NeedsGrant ?: return@update cur
                    cur.copy(calendar = cal.copy(askingGrant = false, grantError = true))
                }
            } catch (error: Exception) {
                if (!isScopeCurrent(scope, scopeGen)) return@launch
                val larkError = parseLarkMeetingJoinError(error)
                when {
                    larkError?.code?.hidesLarkOption() == true -> hideLarkOption()
                    larkError?.code == LarkMeetingJoinErrorCode.LarkCalendarGrantUnavailable -> {
                        _state.update { it.copy(calendar = LarkCalendarState.Unavailable) }
                        syncLoops()
                    }
                    else -> {
                        _state.update { cur ->
                            val cal = cur.calendar as? LarkCalendarState.NeedsGrant ?: return@update cur
                            cur.copy(calendar = cal.copy(askingGrant = false, grantError = true))
                        }
                    }
                }
            }
        }
    }

    fun markGrantOpened() {
        _state.update { cur ->
            val cal = cur.calendar as? LarkCalendarState.NeedsGrant ?: return@update cur
            cur.copy(calendar = cal.copy(openedGrant = true))
        }
        startGrantPollingLoop(restart = true)
    }

    fun submitJoin() {
        if (!_state.value.isLarkAvailable(featureEnabled)) return
        val pick = _state.value.pick
        val event = pick.event
        val meetingNo = event?.meetingNo?.takeIf { it.isNotBlank() } ?: meetingNoForRequest(pick.number)
        if (meetingNo == null) {
            _state.update { cur ->
                cur.copy(pick = cur.pick.copy(numberRefused = true, numberErrorMessage = null))
            }
            return
        }
        val password = pick.password.trim().take(LARK_PASSWORD_MAX).takeIf { it.isNotEmpty() }
        val wireRequest = LarkMeetingJoinRequest(
            meetingNo = meetingNo,
            password = password,
            eventId = event?.eventId,
        )
        // Clear in-memory picker password on submit; never retain password in join state.
        _state.update { cur -> cur.copy(pick = cur.pick.copy(password = "", numberRefused = false, numberErrorMessage = null)) }
        startJoin(wireRequest, title = event?.title?.trim().orEmpty())
    }

    fun retryJoin(password: String? = null) {
        val curJoin = _state.value.join ?: return
        val trimmedPassword = password?.trim()?.take(LARK_PASSWORD_MAX)?.takeIf { it.isNotEmpty() }
        val wireRequest = curJoin.request.copy(password = trimmedPassword)
        startJoin(wireRequest, title = curJoin.title)
    }

    private fun startJoin(wireRequest: LarkMeetingJoinRequest, title: String) {
        val repository = connection.current.value ?: return
        val scope = repository.scope
        val scopeGen = scopeGeneration
        joinJob?.cancel()
        waitingPollJob?.cancel()
        waitingOneShotJob?.cancel()
        cancelJob?.cancel()
        permissionsJob?.cancel()
        val generation = ++joinGeneration
        // Never keep the meeting password inside card state.
        val keptRequest = wireRequest.copy(password = null)
        _state.update { cur ->
            cur.copy(
                join = LarkJoinCardState(
                    phase = LarkJoinPhase.Joining,
                    request = keptRequest,
                    title = title,
                ),
            )
        }
        joinJob = viewModelScope.launch {
            try {
                val answer = repository.joinLarkMeeting(wireRequest)
                if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) return@launch
                applyJoinAnswer(answer)
            } catch (cancelled: CancellationException) {
                currentCoroutineContext().ensureActive()
                if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) return@launch
                applyJoinRequestError(cancelled, wireRequest)
            } catch (error: Exception) {
                if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) return@launch
                applyJoinRequestError(error, wireRequest)
            }
        }
    }

    private fun applyJoinRequestError(error: Exception, wireRequest: LarkMeetingJoinRequest) {
        val larkError = parseLarkMeetingJoinError(error)
        if (larkError?.code == LarkMeetingJoinErrorCode.InvalidMeetingNo && wireRequest.eventId == null) {
            _state.update { cur ->
                cur.copy(
                    join = null,
                    pick = cur.pick.copy(
                        numberRefused = true,
                        numberErrorMessage = larkError.error.trim().takeIf { it.isNotEmpty() },
                    ),
                )
            }
            return
        }
        val code = larkError?.code
        val note = when (code) {
            LarkMeetingJoinErrorCode.LarkMeetingJoinOff -> LarkJoinFailureNote.Off
            LarkMeetingJoinErrorCode.Forbidden -> LarkJoinFailureNote.Forbidden
            else -> LarkJoinFailureNote.Request
        }
        val retryable = code == null || code is LarkMeetingJoinErrorCode.Unknown
        val message = larkError?.error?.trim().orEmpty()
        _state.update { cur ->
            val existing = cur.join ?: return@update cur
            cur.copy(
                hiddenByHub = cur.hiddenByHub || code?.hidesLarkOption() == true,
                join = existing.copy(
                    phase = LarkJoinPhase.Failed,
                    message = message,
                    retryable = retryable,
                    action = LarkMeetingJoinAction.None,
                    note = note,
                    cancelling = false,
                ),
            )
        }
    }

    private fun applyJoinAnswer(answer: LarkMeetingJoin) {
        val current = _state.value.join ?: return
        val recordingId = answer.recordingId?.takeIf { it.raw.isNotBlank() } ?: current.recordingId
        val message = answer.message?.trim().orEmpty()
        val action = resolveJoinFailureAction(answer.action, answer.reason)
        val retryable = answer.retryable ?: (answer.action == null && action != LarkMeetingJoinAction.None)
        when (answer.state) {
            LarkMeetingJoinState.Cancelled -> {
                _state.update { it.copy(join = null) }
                syncLoops()
            }
            LarkMeetingJoinState.Joined -> {
                _state.update { cur ->
                    cur.copy(
                        join = current.copy(
                            phase = LarkJoinPhase.Joined,
                            recordingId = recordingId,
                            message = "",
                            retryable = false,
                            action = LarkMeetingJoinAction.None,
                            cancelling = false,
                            cancelError = false,
                            note = null,
                        ),
                    )
                }
                syncLoops()
                recordingId?.raw?.takeIf { it.isNotBlank() }?.let { id ->
                    _openRecordingEvents.trySend(id)
                }
            }
            LarkMeetingJoinState.Waiting -> {
                _state.update { cur ->
                    cur.copy(
                        join = current.copy(
                            phase = LarkJoinPhase.Waiting,
                            recordingId = recordingId,
                            message = message,
                            retryable = false,
                            action = LarkMeetingJoinAction.None,
                            giveUpAt = answer.giveUpAt ?: current.giveUpAt,
                            cancelling = false,
                            cancelError = false,
                            note = null,
                        ),
                    )
                }
                syncLoops()
            }
            LarkMeetingJoinState.Failed,
            is LarkMeetingJoinState.Unknown,
            -> {
                _state.update { cur ->
                    cur.copy(
                        join = current.copy(
                            phase = LarkJoinPhase.Failed,
                            recordingId = recordingId,
                            message = message,
                            retryable = retryable,
                            action = action,
                            cancelling = false,
                            cancelError = false,
                            note = null,
                        ),
                    )
                }
                syncLoops()
            }
        }
    }

    fun pollWaitingOnce() {
        val curJoin = _state.value.join ?: return
        val recordingId = curJoin.recordingId ?: return
        if (curJoin.phase != LarkJoinPhase.Waiting || curJoin.cancelling) return
        val repository = connection.current.value ?: return
        val scope = repository.scope
        val scopeGen = scopeGeneration
        val generation = joinGeneration
        waitingOneShotJob?.cancel()
        waitingOneShotJob = viewModelScope.launch {
            pollWaitingInternal(repository, scope, scopeGen, recordingId, generation)
        }
    }

    private suspend fun pollWaitingInternal(
        repository: KnowledgeRepository,
        scope: HubScope,
        scopeGen: Long,
        recordingId: LarkJoinRecordingID,
        generation: Long,
    ) {
        try {
            val answer = repository.larkMeetingJoinStatus(recordingId)
            if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) return
            if (_state.value.join?.recordingId != recordingId) return
            applyJoinAnswer(answer)
        } catch (cancelled: CancellationException) {
            // Re-throw genuine coroutine cancellation, but absorb route-switch CancellationException
            // thrown by HttpKnowledgeRepository.checkScope so the waiting loop stays alive for the next tick.
            currentCoroutineContext().ensureActive()
            return
        } catch (error: Exception) {
            if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) return
            if (_state.value.join?.recordingId != recordingId) return
            val larkError = parseLarkMeetingJoinError(error)
            when {
                larkError?.code == LarkMeetingJoinErrorCode.JoinNotFound -> {
                    // Lost state (protocol.md): probe GET /api/v1/kb/recordings/{id} to check if bot joined.
                    // Only clear the card on an explicit 404; keep waiting on transient 503/network errors.
                    val probeRepo = connection.current.value?.takeIf { it.scope == scope } ?: repository
                    val probeOutcome = try {
                        probeRepo.detail(KnowledgeKind.Recordings, recordingId.raw)
                        LostStateProbe.Exists
                    } catch (cancelled: CancellationException) {
                        currentCoroutineContext().ensureActive()
                        LostStateProbe.TransientError
                    } catch (probeError: Exception) {
                        if (hubCodedFailure(probeError)?.status == 404) {
                            LostStateProbe.NotFound
                        } else {
                            LostStateProbe.TransientError
                        }
                    }
                    if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) return
                    if (_state.value.join?.recordingId != recordingId) return
                    when (probeOutcome) {
                        LostStateProbe.Exists -> {
                            _state.update { it.copy(join = null) }
                            syncLoops()
                            _openRecordingEvents.trySend(recordingId.raw)
                        }
                        LostStateProbe.NotFound -> {
                            _state.update { it.copy(join = null) }
                            syncLoops()
                        }
                        LostStateProbe.TransientError -> Unit
                    }
                }
                larkError?.code?.hidesLarkOption() == true -> hideLarkOption()
                else -> Unit // Transient network error: keep waiting until next 15s tick.
            }
        }
    }

    fun cancelWaiting() {
        val curJoin = _state.value.join ?: return
        val recordingId = curJoin.recordingId
        if (recordingId == null) {
            leaveJoin()
            return
        }
        val repository = connection.current.value ?: return
        val scope = repository.scope
        val scopeGen = scopeGeneration
        val generation = joinGeneration
        cancelJob?.cancel()
        _state.update { cur ->
            val existing = cur.join ?: return@update cur
            cur.copy(join = existing.copy(cancelling = true, cancelError = false))
        }
        cancelJob = viewModelScope.launch {
            try {
                repository.stopRecording(recordingId.raw)
                if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) return@launch
                if (_state.value.join?.recordingId == recordingId) {
                    leaveJoin()
                }
            } catch (cancelled: CancellationException) {
                currentCoroutineContext().ensureActive()
                if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) return@launch
                _state.update { cur ->
                    val existing = cur.join?.takeIf { it.recordingId == recordingId } ?: return@update cur
                    cur.copy(join = existing.copy(cancelling = false, cancelError = true))
                }
            } catch (error: Exception) {
                if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) return@launch
                val status = hubCodedFailure(error)?.status
                if (status == 404) {
                    if (_state.value.join?.recordingId == recordingId) leaveJoin()
                } else {
                    _state.update { cur ->
                        val existing = cur.join?.takeIf { it.recordingId == recordingId } ?: return@update cur
                        cur.copy(join = existing.copy(cancelling = false, cancelError = true))
                    }
                }
            }
        }
    }

    fun enableMeetingPermissions() {
        val curJoin = _state.value.join ?: return
        if (curJoin.enablingPermissions) return
        val repository = connection.current.value ?: return
        val scope = repository.scope
        val scopeGen = scopeGeneration
        val generation = joinGeneration
        permissionsJob?.cancel()
        _state.update { cur ->
            val existing = cur.join ?: return@update cur
            cur.copy(join = existing.copy(enablingPermissions = true, permissionsError = false))
        }
        permissionsJob = viewModelScope.launch {
            try {
                val res = repository.configureFeishuMeetingPermissions()
                if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) return@launch
                if (res.ok) {
                    _state.update { cur ->
                        val existing = cur.join ?: return@update cur
                        cur.copy(
                            join = existing.copy(
                                enablingPermissions = false,
                                permissionsError = false,
                                permissionsOutcome = LarkPermissionsOutcome(ok = true),
                            ),
                        )
                    }
                    return@launch
                }
                val applyLink = safeExternalWebUrl(res.applyUrl)
                val consoleLink = safeExternalWebUrl(res.consoleUrl)
                val link = applyLink ?: consoleLink
                val words = res.reason?.trim().orEmpty()
                val outcome = if (link != null || words.isNotEmpty()) {
                    LarkPermissionsOutcome(
                        ok = false,
                        words = words,
                        link = link,
                        isApplyLink = applyLink != null,
                    )
                } else null
                _state.update { cur ->
                    val existing = cur.join ?: return@update cur
                    cur.copy(
                        join = existing.copy(
                            enablingPermissions = false,
                            permissionsOutcome = outcome,
                            permissionsError = outcome == null,
                        ),
                    )
                }
            } catch (cancelled: CancellationException) {
                currentCoroutineContext().ensureActive()
                if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) return@launch
                _state.update { cur ->
                    val existing = cur.join ?: return@update cur
                    cur.copy(join = existing.copy(enablingPermissions = false, permissionsError = true))
                }
            } catch (_: Exception) {
                if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) return@launch
                _state.update { cur ->
                    val existing = cur.join ?: return@update cur
                    cur.copy(join = existing.copy(enablingPermissions = false, permissionsError = true))
                }
            }
        }
    }

    fun leaveJoin() {
        joinGeneration++
        joinJob?.cancel()
        waitingPollJob?.cancel()
        waitingOneShotJob?.cancel()
        cancelJob?.cancel()
        permissionsJob?.cancel()
        _state.update { cur ->
            cur.copy(
                join = null,
                sourceChoice = if (cur.hiddenByHub) MeetingSourceChoice.ThisDevice else cur.sourceChoice,
            )
        }
        syncLoops()
    }

    fun fallbackToThisDevice() {
        joinGeneration++
        joinJob?.cancel()
        waitingPollJob?.cancel()
        waitingOneShotJob?.cancel()
        cancelJob?.cancel()
        permissionsJob?.cancel()
        _state.update { cur ->
            cur.copy(
                join = null,
                sourceChoice = MeetingSourceChoice.ThisDevice,
            )
        }
        syncLoops()
    }

    fun refreshElsewhere() {
        val repository = connection.current.value ?: return
        val scope = repository.scope
        val scopeGen = scopeGeneration
        elsewhereRefreshJob?.cancel()
        elsewhereRefreshJob = viewModelScope.launch {
            try {
                val res = repository.recordingsNow()
                if (!isScopeCurrent(scope, scopeGen)) return@launch
                val valid = res.now.filter { it.id.isNotBlank() }
                val activeIds = valid.mapTo(HashSet()) { it.id }
                _state.update { cur ->
                    cur.copy(
                        elsewhere = valid,
                        stoppingElsewhereIds = cur.stoppingElsewhereIds.intersect(activeIds),
                    )
                }
            } catch (cancelled: CancellationException) {
                currentCoroutineContext().ensureActive()
            } catch (_: Exception) {
                // Keep whatever was already shown; older hubs or transient offline states stay quiet.
            }
        }
    }

    fun stopElsewhere(recordingId: String) {
        if (recordingId.isBlank()) return
        val repository = connection.current.value ?: return
        val scope = repository.scope
        val scopeGen = scopeGeneration
        _state.update { cur ->
            cur.copy(
                stoppingElsewhereIds = cur.stoppingElsewhereIds + recordingId,
                elsewhereStopError = false,
            )
        }
        viewModelScope.launch {
            try {
                val res = repository.stopRecording(recordingId)
                if (!isScopeCurrent(scope, scopeGen)) return@launch
                if (res.state == persona.core.contracts.api.RecordingStopState.Ended) {
                    _state.update { cur ->
                        cur.copy(
                            elsewhere = cur.elsewhere.filterNot { it.id == recordingId },
                            stoppingElsewhereIds = cur.stoppingElsewhereIds - recordingId,
                        )
                    }
                }
                refreshElsewhere()
            } catch (cancelled: CancellationException) {
                currentCoroutineContext().ensureActive()
                if (!isScopeCurrent(scope, scopeGen)) return@launch
                _state.update { cur ->
                    cur.copy(
                        stoppingElsewhereIds = cur.stoppingElsewhereIds - recordingId,
                        elsewhereStopError = true,
                    )
                }
            } catch (_: Exception) {
                if (!isScopeCurrent(scope, scopeGen)) return@launch
                _state.update { cur ->
                    cur.copy(
                        stoppingElsewhereIds = cur.stoppingElsewhereIds - recordingId,
                        elsewhereStopError = true,
                    )
                }
            }
        }
    }

    fun dismissElsewhereStopError() {
        _state.update { it.copy(elsewhereStopError = false) }
    }

    private fun hideLarkOption() {
        stopLarkJobs()
        _state.update { cur ->
            cur.copy(
                hiddenByHub = true,
                sourceChoice = MeetingSourceChoice.ThisDevice,
                join = null,
            )
        }
    }

    private fun syncLoops() {
        val scope = currentScope
        val visibleAndForeground = meetingsVisible && appForeground && scope != null

        // 1) Waiting join 15s poll — reads connection.current.value on every tick so same-scope
        //    reconnects seamlessly switch to the latest repository without dropping answers.
        val waitingJoin = _state.value.join?.takeIf { it.phase == LarkJoinPhase.Waiting && it.recordingId != null }
        if (visibleAndForeground && waitingJoin != null && scope != null) {
            if (waitingPollJob?.isActive != true) {
                val recordingId = waitingJoin.recordingId!!
                val generation = joinGeneration
                val scopeGen = scopeGeneration
                waitingPollJob = viewModelScope.launch {
                    while (true) {
                        delay(waitingPollMillis)
                        val latest = _state.value.join
                        if (latest?.phase != LarkJoinPhase.Waiting || latest.recordingId != recordingId) break
                        if (!isScopeCurrent(scope, scopeGen) || generation != joinGeneration) break
                        if (!latest.cancelling) {
                            val repository = connection.current.value ?: continue
                            if (repository.scope != scope) break
                            pollWaitingInternal(repository, scope, scopeGen, recordingId, generation)
                        }
                    }
                }
            }
        } else {
            waitingPollJob?.cancel()
            waitingPollJob = null
        }

        // 2) Grant pending 5s poll (up to 10 minutes)
        val pendingGrant = (_state.value.calendar as? LarkCalendarState.NeedsGrant)?.grantPending == true
        if (visibleAndForeground && _state.value.isLarkSelected(featureEnabled) && _state.value.join == null && pendingGrant) {
            startGrantPollingLoop(restart = false)
        } else {
            grantPollJob?.cancel()
            grantPollJob = null
        }

        // 3) Active recordings elsewhere 30s poll
        if (visibleAndForeground) {
            if (elsewherePollJob?.isActive != true) {
                elsewherePollJob = viewModelScope.launch {
                    while (true) {
                        delay(elsewherePollMillis)
                        refreshElsewhere()
                    }
                }
            }
        } else {
            elsewherePollJob?.cancel()
            elsewherePollJob = null
        }
    }

    private fun startGrantPollingLoop(restart: Boolean) {
        if (!restart && grantPollJob?.isActive == true) return
        grantPollJob?.cancel()
        val deadline = nowMillis() + grantWaitMillis
        grantPollJob = viewModelScope.launch {
            while (nowMillis() < deadline) {
                delay(grantPollMillis)
                val cal = _state.value.calendar as? LarkCalendarState.NeedsGrant
                if (cal == null || !cal.grantPending) break
                loadUpcoming(quiet = true)
            }
        }
    }

    private fun stopLarkJobs() {
        joinGeneration++
        upcomingJob?.cancel()
        grantPollJob?.cancel()
        grantJob?.cancel()
        joinJob?.cancel()
        waitingPollJob?.cancel()
        waitingOneShotJob?.cancel()
        cancelJob?.cancel()
        permissionsJob?.cancel()
        upcomingJob = null
        grantPollJob = null
        grantJob = null
        joinJob = null
        waitingPollJob = null
        waitingOneShotJob = null
        cancelJob = null
        permissionsJob = null
    }

    internal fun closeForTest() {
        meetingsVisible = false
        resetForScopeChange()
    }

    private fun resetForScopeChange() {
        scopeGeneration++
        stopLarkJobs()
        elsewherePollJob?.cancel()
        elsewhereRefreshJob?.cancel()
        elsewherePollJob = null
        elsewhereRefreshJob = null
        _state.value = LarkMeetingUiState()
    }
}
