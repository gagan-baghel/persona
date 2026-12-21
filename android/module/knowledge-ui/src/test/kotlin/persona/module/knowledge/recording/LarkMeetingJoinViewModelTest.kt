package persona.module.knowledge.recording

import androidx.compose.ui.text.AnnotatedString
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import persona.core.contracts.Hello
import persona.core.contracts.HubScope
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.FeishuMeetingConfigureResponse
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.KnowledgeConnection
import persona.core.contracts.api.KnowledgeDetail
import persona.core.contracts.api.KnowledgeHit
import persona.core.contracts.api.KnowledgeKind
import persona.core.contracts.api.KnowledgeList
import persona.core.contracts.api.KnowledgeRepository
import persona.core.contracts.api.LARK_MEETING_JOIN_FEATURE
import persona.core.contracts.api.RecordingDevice
import persona.core.contracts.api.RecordingNowWire
import persona.core.contracts.api.RecordingStopResponse
import persona.core.contracts.api.RecordingStopState
import persona.core.contracts.api.RecordingsNowResponse
import persona.core.contracts.generated.LarkCalendarAccess
import persona.core.contracts.generated.LarkCalendarEventID
import persona.core.contracts.generated.LarkCalendarGrant
import persona.core.contracts.generated.LarkJoinRecordingID
import persona.core.contracts.generated.LarkMeetingJoin
import persona.core.contracts.generated.LarkMeetingJoinAction
import persona.core.contracts.generated.LarkMeetingJoinReason
import persona.core.contracts.generated.LarkMeetingJoinRequest
import persona.core.contracts.generated.LarkMeetingJoinState
import persona.core.contracts.generated.LarkUpcomingMeeting
import persona.core.contracts.generated.LarkUpcomingMeetings
import java.io.IOException

@OptIn(ExperimentalCoroutinesApi::class)
class LarkMeetingJoinViewModelTest {

    private val testDispatcher = StandardTestDispatcher()

    @Before fun setUp() {
        Dispatchers.setMain(testDispatcher)
    }

    @After fun tearDown() {
        Dispatchers.resetMain()
    }

    @Test fun meetingNumberHelpersMatchProtocolRules() {
        assertEquals("123456789", meetingDigits("123456789"))
        assertEquals("123456789", meetingDigits("123 456 789"))
        assertEquals("123456789", meetingDigits(" 123-456-789 "))
        assertEquals("123456789", meetingDigits("https://vc.feishu.cn/j/123456789"))
        assertEquals("987654321", meetingDigits("https://vc.larksuite.com/j/987654321?from=cal"))
        assertEquals("111222333", meetingDigits("https://meet.larkoffice.com/j/111222333/"))
        assertEquals("123456789", meetingDigits("vc.feishu.cn/j/123456789"))
        assertEquals("123456789", meetingDigits("https://VC.FEISHU.CN./j/123456789"))
        assertNull(meetingDigits(""))
        assertNull(meetingDigits("12345678"))
        assertNull(meetingDigits("1234567890"))
        assertNull(meetingDigits("12345678a"))
        assertNull(meetingDigits("https://vc.feishu.cn/j/1234567890"))
        assertNull(meetingDigits("https://vc.feishu.cn/j/123456789/extra"))
        // Untrusted / spoofed hosts must be rejected (matches server larkMeetingHost and iOS)
        assertNull(meetingDigits("https://evil.example.com/j/123456789"))
        assertNull(meetingDigits("https://evilfeishu.cn/j/123456789"))
        assertNull(meetingDigits("https://feishu.cn.example.com/j/123456789"))
        assertNull(meetingDigits("https://vc.feishu.cn@untrusted.example.com/j/123456789"))
        assertNull(meetingDigits("javascript://vc.feishu.cn/j/123456789"))

        // Wire request preserves valid Feishu/Lark links so hub verifies host too
        assertEquals("123456789", meetingNoForRequest("123 456 789"))
        assertEquals("https://vc.feishu.cn/j/123456789", meetingNoForRequest("https://vc.feishu.cn/j/123456789"))
        assertNull(meetingNoForRequest("https://evil.example.com/j/123456789"))

        assertEquals("123 456 789", groupMeetingDigits("123456789"))
        assertEquals("1234", normalizeMeetingNumberInput("1234"))
        assertEquals("123456789", normalizeMeetingNumberInput("123-456-789"))
        assertEquals("https://vc.feishu.cn/j/123456789", normalizeMeetingNumberInput("https://vc.feishu.cn/j/123456789"))
        assertEquals("https://vc.feishu.cn/j/123456789", normalizeMeetingNumberInput("Join meeting: https://vc.feishu.cn/j/123456789"))
        assertEquals("https://evil.example.com/j/123456789", normalizeMeetingNumberInput("https://evil.example.com/j/123456789"))
        assertEquals("Join: https://evil.example.com/j/123456789", normalizeMeetingNumberInput("Join: https://evil.example.com/j/123456789"))
        assertEquals("123456789", normalizeMeetingNumberInput("Meeting ID: 123 456 789"))
        assertEquals("123 456 789 or 987 654 321", normalizeMeetingNumberInput("123 456 789 or 987 654 321"))
        assertEquals("weekly sync", normalizeMeetingNumberInput("weekly sync"))

        // VisualTransformation groups 1..9 digits with exact bidirectional OffsetMapping
        for (len in 1..9) {
            val digits = "123456789".take(len)
            val transformed = MeetingNumberVisualTransformation.filter(AnnotatedString(digits))
            assertEquals(groupMeetingDigits(digits), transformed.text.text)
            for (orig in 0..len) {
                val mapped = transformed.offsetMapping.originalToTransformed(orig)
                assertTrue("orig=$orig len=$len mapped=$mapped", mapped in 0..transformed.text.length)
                assertEquals("roundtrip orig=$orig len=$len", orig, transformed.offsetMapping.transformedToOriginal(mapped))
            }
            for (trans in 0..transformed.text.length) {
                val orig = transformed.offsetMapping.transformedToOriginal(trans)
                assertTrue("trans=$trans len=$len orig=$orig", orig in 0..len)
            }
        }
        // Non-digit links pass through VisualTransformation unchanged
        val linkTransformed = MeetingNumberVisualTransformation.filter(AnnotatedString("https://vc.feishu.cn/j/123456789"))
        assertEquals("https://vc.feishu.cn/j/123456789", linkTransformed.text.text)

        assertEquals("https://accounts.example.com/auth", safeExternalWebUrl(" https://accounts.example.com/auth "))
        assertNull(safeExternalWebUrl("javascript:alert(1)"))
        assertNull(safeExternalWebUrl("https://user:pass@accounts.example.com/auth"))
    }

    @Test fun resolveJoinFailureActionObeysExplicitActionAndFallsBackWhenOmitted() {
        // Explicit action=none wins over reason=password_required
        assertEquals(
            LarkMeetingJoinAction.None,
            resolveJoinFailureAction(LarkMeetingJoinAction.None, LarkMeetingJoinReason.PasswordRequired),
        )
        assertEquals(
            LarkMeetingJoinAction.Password,
            resolveJoinFailureAction(LarkMeetingJoinAction.Password, LarkMeetingJoinReason.PasswordRequired),
        )
        assertEquals(
            LarkMeetingJoinAction.EnablePermissions,
            resolveJoinFailureAction(LarkMeetingJoinAction.EnablePermissions, LarkMeetingJoinReason.NoPermission),
        )
        // Unknown action reads as none
        assertEquals(
            LarkMeetingJoinAction.None,
            resolveJoinFailureAction(LarkMeetingJoinAction.Unknown("dance"), LarkMeetingJoinReason.NoPermission),
        )
        // Omitted action falls back to reason
        assertEquals(
            LarkMeetingJoinAction.Password,
            resolveJoinFailureAction(null, LarkMeetingJoinReason.PasswordWrong),
        )
        assertEquals(
            LarkMeetingJoinAction.EnablePermissions,
            resolveJoinFailureAction(null, LarkMeetingJoinReason.NoPermission),
        )
    }

    @Test fun withoutFeatureEnabledNoLarkCallsAreMade() = runTest(testDispatcher) {
        val repo = FakeLarkRepository()
        val vm = LarkMeetingJoinViewModel(FakeConnection(repo))
        try {
            vm.setFeatureEnabled(false)
            vm.setMeetingsTabVisible(true)
            runCurrent()

            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent()

            assertEquals(MeetingSourceChoice.ThisDevice, vm.state.value.sourceChoice)
            assertEquals(0, repo.upcomingCalls)
            assertEquals(0, repo.joinCalls.size)
        } finally {
            vm.closeForTest()
        }
    }

    @Test fun calendarSelectionGrantFlowAndPollingUntilReady() = runTest(testDispatcher) {
        var nowMs = 1_000L
        val repo = FakeLarkRepository().apply {
            upcomingAnswers += {
                LarkUpcomingMeetings(calendar = LarkCalendarAccess.NeedsGrant, events = emptyList())
            }
            upcomingAnswers += {
                LarkUpcomingMeetings(
                    calendar = LarkCalendarAccess.NeedsGrant,
                    events = emptyList(),
                    grantPending = true,
                    grantLink = "https://accounts.example.com/verify",
                )
            }
            upcomingAnswers += {
                LarkUpcomingMeetings(calendar = LarkCalendarAccess.Ready, events = listOf(SAMPLE_EVENT))
            }
            grantAnswer = { LarkCalendarGrant(link = "https://accounts.example.com/verify") }
        }
        val vm = LarkMeetingJoinViewModel(
            FakeConnection(repo),
            nowMillis = { nowMs },
            grantPollMillis = 5_000L,
            elsewherePollMillis = 60_000L,
        )
        try {
            vm.setFeatureEnabled(true)
            vm.setMeetingsTabVisible(true)
            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent()

            val needsGrant = vm.state.value.calendar as LarkCalendarState.NeedsGrant
            assertFalse(needsGrant.grantPending)

            val openedLinks = mutableListOf<String>()
            vm.requestCalendarGrant { openedLinks += it }
            runCurrent()
            assertEquals(1, repo.grantCalls)
            assertEquals(listOf("https://accounts.example.com/verify"), openedLinks)
            val pending = vm.state.value.calendar as LarkCalendarState.NeedsGrant
            assertTrue(pending.grantPending)

            // Calling again while pending reopens the same link without another POST calendar-grant
            vm.requestCalendarGrant { openedLinks += it }
            runCurrent()
            assertEquals(1, repo.grantCalls)
            assertEquals(2, openedLinks.size)

            // Advance 5s -> still needs_grant
            nowMs += 5_000L
            advanceTimeBy(5_000L)
            runCurrent()
            assertTrue(vm.state.value.calendar is LarkCalendarState.NeedsGrant)

            // Advance another 5s -> becomes Ready with event!
            nowMs += 5_000L
            advanceTimeBy(5_000L)
            runCurrent()
            val ready = vm.state.value.calendar as LarkCalendarState.Ready
            assertEquals(1, ready.events.size)

            // Selecting event clears manual number; typing number clears event
            vm.selectEvent(SAMPLE_EVENT)
            assertEquals(SAMPLE_EVENT.eventId, vm.state.value.pick.event?.eventId)
            assertTrue(vm.state.value.pick.isReady)
            vm.updateNumber("987654321")
            assertNull(vm.state.value.pick.event)
            assertEquals("987654321", vm.state.value.pick.number)
        } finally {
            vm.closeForTest()
        }
    }

    @Test fun waitingPollEvery15sJoinedAutoOpensAndCancelStopsWait() = runTest(testDispatcher) {
        val repo = FakeLarkRepository().apply {
            upcomingAnswers += { LarkUpcomingMeetings(LarkCalendarAccess.Ready, listOf(SAMPLE_EVENT)) }
            joinAnswer = {
                LarkMeetingJoin(
                    recordingId = LarkJoinRecordingID("rec-wait-1"),
                    state = LarkMeetingJoinState.Waiting,
                    reason = LarkMeetingJoinReason.NotStarted,
                    message = "The meeting hasn't started.",
                    giveUpAt = "2026-12-15T10:00:00Z",
                )
            }
            pollAnswers += {
                LarkMeetingJoin(
                    recordingId = LarkJoinRecordingID("rec-wait-1"),
                    state = LarkMeetingJoinState.Waiting,
                    reason = LarkMeetingJoinReason.NotStarted,
                )
            }
            pollAnswers += {
                LarkMeetingJoin(
                    recordingId = LarkJoinRecordingID("rec-wait-1"),
                    state = LarkMeetingJoinState.Joined,
                )
            }
        }
        val vm = LarkMeetingJoinViewModel(
            FakeConnection(repo),
            waitingPollMillis = 15_000L,
            elsewherePollMillis = 60_000L,
        )
        val opened = mutableListOf<String>()
        val collectJob = launch { vm.openRecordingEvents.collect { opened += it } }
        try {
            vm.setFeatureEnabled(true)
            vm.setMeetingsTabVisible(true)
            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent()

            vm.selectEvent(SAMPLE_EVENT)
            vm.updatePassword("secret123")
            vm.submitJoin()
            runCurrent()

            // Password was sent on the wire, but is NOT retained in picker or join state
            assertEquals("secret123", repo.joinCalls.single().password)
            assertEquals("", vm.state.value.pick.password)
            assertNull(vm.state.value.join?.request?.password)
            assertEquals(LarkJoinPhase.Waiting, vm.state.value.join?.phase)
            assertEquals(0, repo.pollCalls.size)

            // After 15s -> poll #1 (still waiting)
            advanceTimeBy(15_000L)
            runCurrent()
            assertEquals(1, repo.pollCalls.size)
            assertEquals(LarkJoinPhase.Waiting, vm.state.value.join?.phase)

            // After another 15s -> poll #2 (joined -> opens recording immediately!)
            advanceTimeBy(15_000L)
            runCurrent()
            assertEquals(2, repo.pollCalls.size)
            assertEquals(LarkJoinPhase.Joined, vm.state.value.join?.phase)
            assertEquals(listOf("rec-wait-1"), opened)

            // Test cancelling a waiting join via POST /api/v1/recordings/{id}/stop
            vm.leaveJoin()
            vm.updateNumber("https://vc.feishu.cn/j/987654321")
            vm.submitJoin()
            runCurrent()
            assertEquals("https://vc.feishu.cn/j/987654321", repo.joinCalls.last().meetingNo)
            assertEquals(LarkJoinPhase.Waiting, vm.state.value.join?.phase)
            vm.cancelWaiting()
            runCurrent()
            assertEquals(listOf("rec-wait-1"), repo.stopCalls)
            assertNull(vm.state.value.join)
        } finally {
            collectJob.cancel()
            vm.closeForTest()
        }
    }

    @Test fun failedPasswordRetryPermissionsConfigureRefusalsAndFallback() = runTest(testDispatcher) {
        val repo = FakeLarkRepository().apply {
            upcomingAnswers += { LarkUpcomingMeetings(LarkCalendarAccess.Unavailable, emptyList()) }
            joinAnswer = {
                LarkMeetingJoin(
                    state = LarkMeetingJoinState.Failed,
                    reason = LarkMeetingJoinReason.PasswordRequired,
                    message = "This meeting needs a password.",
                    retryable = true,
                    action = LarkMeetingJoinAction.Password,
                )
            }
        }
        val vm = LarkMeetingJoinViewModel(FakeConnection(repo), elsewherePollMillis = 60_000L)
        try {
            vm.setFeatureEnabled(true)
            vm.setMeetingsTabVisible(true)
            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent()

            vm.updateNumber("123456789")
            vm.submitJoin()
            runCurrent()

            val pwdFailed = vm.state.value.join!!
            assertEquals(LarkJoinPhase.Failed, pwdFailed.phase)
            assertEquals("This meeting needs a password.", pwdFailed.message)
            assertEquals(LarkMeetingJoinAction.Password, pwdFailed.action)
            assertTrue(pwdFailed.retryable)

            // Retry with password -> no_permission
            repo.joinAnswer = {
                LarkMeetingJoin(
                    state = LarkMeetingJoinState.Failed,
                    reason = LarkMeetingJoinReason.NoPermission,
                    message = "The Feishu bot lacks meeting permission.",
                    retryable = true,
                    action = LarkMeetingJoinAction.EnablePermissions,
                )
            }
            vm.retryJoin("2468")
            runCurrent()
            assertEquals("2468", repo.joinCalls.last().password)
            assertNull(vm.state.value.join?.request?.password)
            assertEquals(LarkMeetingJoinAction.EnablePermissions, vm.state.value.join?.action)

            // Enable permissions returns apply_url
            repo.configureAnswer = {
                FeishuMeetingConfigureResponse(
                    ok = false,
                    reason = "Approve meeting scopes in Feishu.",
                    applyUrl = "https://open.example.com/apply?scopes=vc",
                )
            }
            vm.enableMeetingPermissions()
            runCurrent()
            val outcome = vm.state.value.join?.permissionsOutcome
            assertNotNull(outcome)
            assertFalse(outcome!!.ok)
            assertTrue(outcome.isApplyLink)
            assertEquals("https://open.example.com/apply?scopes=vc", outcome.link)

            // Fallback to this device switches source back to ThisDevice and clears join card
            vm.fallbackToThisDevice()
            assertNull(vm.state.value.join)
            assertEquals(MeetingSourceChoice.ThisDevice, vm.state.value.sourceChoice)

            // 400 invalid_meeting_no sets field error without keeping join card
            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            repo.joinAnswer = {
                throw FakeHubCodedException(400, "invalid_meeting_no", """{"error":"Bad number from hub","code":"invalid_meeting_no"}""")
            }
            vm.updateNumber("123456789")
            vm.submitJoin()
            runCurrent()
            assertNull(vm.state.value.join)
            assertTrue(vm.state.value.pick.numberRefused)
            assertEquals("Bad number from hub", vm.state.value.pick.numberErrorMessage)

            // 409 lark_meeting_join_off hides the Feishu meeting option
            repo.joinAnswer = {
                throw FakeHubCodedException(409, "lark_meeting_join_off", """{"error":"Join is off","code":"lark_meeting_join_off"}""")
            }
            vm.submitJoin()
            runCurrent()
            assertTrue(vm.state.value.hiddenByHub)
            assertEquals(LarkJoinPhase.Failed, vm.state.value.join?.phase)
            assertEquals("Join is off", vm.state.value.join?.message)
            vm.leaveJoin()
            assertEquals(MeetingSourceChoice.ThisDevice, vm.state.value.sourceChoice)
            assertFalse(vm.state.value.isLarkAvailable(true))
        } finally {
            vm.closeForTest()
        }
    }

    @Test fun forbidden403OnUpcomingHidesOptionAndElsewhereListsLarkBot() = runTest(testDispatcher) {
        val repo = FakeLarkRepository().apply {
            nowAnswer = {
                RecordingsNowResponse(
                    now = listOf(
                        RecordingNowWire(
                            id = "rec-bot-live",
                            name = "Sprint Planning",
                            device = RecordingDevice.Lark,
                            startedAt = "2026-12-15T08:00:00Z",
                        ),
                    ),
                )
            }
            upcomingAnswers += {
                throw FakeHubCodedException(403, "forbidden", """{"error":"Not your device","code":"forbidden"}""")
            }
        }
        val vm = LarkMeetingJoinViewModel(FakeConnection(repo), elsewherePollMillis = 60_000L)
        try {
            vm.setFeatureEnabled(true)
            vm.setMeetingsTabVisible(true)
            runCurrent()

            assertEquals(1, vm.state.value.elsewhere.size)
            assertEquals(RecordingDevice.Lark, vm.state.value.elsewhere[0].device)

            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent()
            assertTrue(vm.state.value.hiddenByHub)
            assertEquals(MeetingSourceChoice.ThisDevice, vm.state.value.sourceChoice)

            // Stop elsewhere recording removes it
            vm.stopElsewhere("rec-bot-live")
            repo.nowAnswer = { RecordingsNowResponse(emptyList()) }
            runCurrent()
            assertEquals(listOf("rec-bot-live"), repo.stopCalls)
            assertTrue(vm.state.value.elsewhere.isEmpty())
        } finally {
            vm.closeForTest()
        }
    }

    @Test fun lostWaitingState404ProbesRecordingDetailAndOpensIfJoined() = runTest(testDispatcher) {
        val repo = FakeLarkRepository().apply {
            upcomingAnswers += { LarkUpcomingMeetings(LarkCalendarAccess.Unavailable, emptyList()) }
            joinAnswer = {
                LarkMeetingJoin(
                    recordingId = LarkJoinRecordingID("rec-lost"),
                    state = LarkMeetingJoinState.Waiting,
                    reason = LarkMeetingJoinReason.NotStarted,
                )
            }
            pollAnswers += {
                throw FakeHubCodedException(404, "join_not_found", """{"error":"Not tracked","code":"join_not_found"}""")
            }
            detailAnswer = { _, id -> KnowledgeDetail(kind = "recordings", id = id, path = "recordings/$id") }
        }
        val vm = LarkMeetingJoinViewModel(FakeConnection(repo), waitingPollMillis = 15_000L, elsewherePollMillis = 60_000L)
        val opened = mutableListOf<String>()
        val collectJob = launch { vm.openRecordingEvents.collect { opened += it } }
        try {
            vm.setFeatureEnabled(true)
            vm.setMeetingsTabVisible(true)
            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent()
            vm.updateNumber("123456789")
            vm.submitJoin()
            runCurrent()

            advanceTimeBy(15_000L)
            runCurrent()
            assertNull(vm.state.value.join)
            assertEquals(listOf("rec-lost"), opened)
        } finally {
            collectJob.cancel()
            vm.closeForTest()
        }
    }

    @Test fun lostWaitingStateProbeOnlyClearsOn404AndKeepsWaitingOn503OrNetworkError() = runTest(testDispatcher) {
        val repo = FakeLarkRepository().apply {
            upcomingAnswers += { LarkUpcomingMeetings(LarkCalendarAccess.Unavailable, emptyList()) }
            joinAnswer = {
                LarkMeetingJoin(
                    recordingId = LarkJoinRecordingID("rec-lost-probe"),
                    state = LarkMeetingJoinState.Waiting,
                    reason = LarkMeetingJoinReason.NotStarted,
                )
            }
            pollAnswers += {
                throw FakeHubCodedException(404, "join_not_found", """{"error":"Not tracked","code":"join_not_found"}""")
            }
            pollAnswers += {
                throw FakeHubCodedException(404, "join_not_found", """{"error":"Not tracked","code":"join_not_found"}""")
            }
            pollAnswers += {
                throw FakeHubCodedException(404, "join_not_found", """{"error":"Not tracked","code":"join_not_found"}""")
            }
            // Tick 1: transient 503 on detail probe -> must keep Waiting card
            detailAnswer = { _, _ -> throw FakeHubCodedException(503, "unavailable", """{"error":"Busy"}""") }
        }
        val vm = LarkMeetingJoinViewModel(FakeConnection(repo), waitingPollMillis = 15_000L, elsewherePollMillis = 60_000L)
        val opened = mutableListOf<String>()
        val collectJob = launch { vm.openRecordingEvents.collect { opened += it } }
        try {
            vm.setFeatureEnabled(true)
            vm.setMeetingsTabVisible(true)
            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent()
            vm.updateNumber("123456789")
            vm.submitJoin()
            runCurrent()
            assertEquals(LarkJoinPhase.Waiting, vm.state.value.join?.phase)

            // Tick 1: 503 -> stays Waiting
            advanceTimeBy(15_000L)
            runCurrent()
            assertEquals(LarkJoinPhase.Waiting, vm.state.value.join?.phase)
            assertTrue(opened.isEmpty())

            // Tick 2: network IOException -> stays Waiting
            repo.detailAnswer = { _, _ -> throw IOException("timeout") }
            advanceTimeBy(15_000L)
            runCurrent()
            assertEquals(LarkJoinPhase.Waiting, vm.state.value.join?.phase)
            assertTrue(opened.isEmpty())

            // Tick 3: explicit 404 -> clears card without opening
            repo.detailAnswer = { _, _ -> throw FakeHubCodedException(404, "not_found", """{"error":"Not found"}""") }
            advanceTimeBy(15_000L)
            runCurrent()
            assertNull(vm.state.value.join)
            assertTrue(opened.isEmpty())
        } finally {
            collectJob.cancel()
            vm.closeForTest()
        }
    }

    @Test fun sameScopeReconnectPreservesInFlightJoinAndSwitchesWaitingLoopToLatestRepository() = runTest(testDispatcher) {
        val joinGate = CompletableDeferred<LarkMeetingJoin>()
        val repo1 = FakeLarkRepository(scope = HubScope("hub-1", "gen-1")).apply {
            upcomingAnswers += { LarkUpcomingMeetings(LarkCalendarAccess.Unavailable, emptyList()) }
            joinSuspend = { joinGate.await() }
            // Simulate old route's HttpKnowledgeRepository.checkScope throwing CancellationException on route swap
            pollAnswers += { throw CancellationException("Pairing changed") }
        }
        val repo2 = FakeLarkRepository(scope = HubScope("hub-1", "gen-1")).apply {
            pollAnswers += {
                LarkMeetingJoin(
                    recordingId = LarkJoinRecordingID("rec-reconn"),
                    state = LarkMeetingJoinState.Waiting,
                    reason = LarkMeetingJoinReason.NotStarted,
                )
            }
            pollAnswers += {
                LarkMeetingJoin(
                    recordingId = LarkJoinRecordingID("rec-reconn"),
                    state = LarkMeetingJoinState.Joined,
                )
            }
        }
        val conn = FakeConnection(repo1)
        val vm = LarkMeetingJoinViewModel(conn, waitingPollMillis = 15_000L, elsewherePollMillis = 60_000L)
        val opened = mutableListOf<String>()
        val collectJob = launch { vm.openRecordingEvents.collect { opened += it } }
        try {
            vm.setFeatureEnabled(true)
            vm.setMeetingsTabVisible(true)
            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent()

            vm.updateNumber("123456789")
            vm.submitJoin()
            runCurrent()
            assertEquals(LarkJoinPhase.Joining, vm.state.value.join?.phase)

            // Same-scope reconnect replaces repository instance while POST /join is in flight!
            conn.current.value = repo2
            runCurrent()

            // In-flight answer from repo1 must NOT be dropped
            joinGate.complete(
                LarkMeetingJoin(
                    recordingId = LarkJoinRecordingID("rec-reconn"),
                    state = LarkMeetingJoinState.Waiting,
                    reason = LarkMeetingJoinReason.NotStarted,
                ),
            )
            runCurrent()
            assertEquals(LarkJoinPhase.Waiting, vm.state.value.join?.phase)

            // Waiting loop uses the latest repo2 on tick 1
            advanceTimeBy(15_000L)
            runCurrent()
            assertEquals(0, repo1.pollCalls.size)
            assertEquals(1, repo2.pollCalls.size)
            assertEquals(LarkJoinPhase.Waiting, vm.state.value.join?.phase)

            // Even if a route switch causes a poll to throw CancellationException("Pairing changed"),
            // the waiting loop stays alive and polls the fresh repository on the next tick!
            val repo3 = FakeLarkRepository(scope = HubScope("hub-1", "gen-1")).apply {
                pollAnswers += { throw CancellationException("Pairing changed") }
            }
            conn.current.value = repo3
            runCurrent()
            advanceTimeBy(15_000L)
            runCurrent()
            assertEquals(1, repo3.pollCalls.size)
            assertEquals(LarkJoinPhase.Waiting, vm.state.value.join?.phase)

            // Route finishes reconnecting to repo2 -> next tick sees Joined and auto-opens!
            conn.current.value = repo2
            runCurrent()
            advanceTimeBy(15_000L)
            runCurrent()
            assertEquals(2, repo2.pollCalls.size)
            assertEquals(LarkJoinPhase.Joined, vm.state.value.join?.phase)
            assertEquals(listOf("rec-reconn"), opened)
        } finally {
            collectJob.cancel()
            vm.closeForTest()
        }
    }

    @Test fun routeSwapCancellationMidJoinUnfreezesJoiningIntoRetryableFailure() = runTest(testDispatcher) {
        val repo = FakeLarkRepository().apply {
            upcomingAnswers += { LarkUpcomingMeetings(LarkCalendarAccess.Unavailable, emptyList()) }
            joinAnswer = { throw CancellationException("Pairing changed") }
        }
        val vm = LarkMeetingJoinViewModel(FakeConnection(repo), elsewherePollMillis = 60_000L)
        try {
            vm.setFeatureEnabled(true)
            vm.setMeetingsTabVisible(true)
            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent()

            vm.updateNumber("123456789")
            vm.submitJoin()
            runCurrent()

            val failed = vm.state.value.join
            assertNotNull(failed)
            assertEquals(LarkJoinPhase.Failed, failed!!.phase)
            assertTrue(failed.retryable)
            assertEquals(LarkJoinFailureNote.Request, failed.note)
        } finally {
            vm.closeForTest()
        }
    }

    @Test fun crossScopeSwitchDropsLateResponsesFromPreviousHub() = runTest(testDispatcher) {
        val hub1JoinGate = CompletableDeferred<LarkMeetingJoin>()
        val repoHub1 = FakeLarkRepository(scope = HubScope("hub-1", "gen-1")).apply {
            upcomingAnswers += { LarkUpcomingMeetings(LarkCalendarAccess.Unavailable, emptyList()) }
            joinSuspend = { hub1JoinGate.await() }
        }
        val repoHub2 = FakeLarkRepository(scope = HubScope("hub-2", "gen-1")).apply {
            upcomingAnswers += { LarkUpcomingMeetings(LarkCalendarAccess.Ready, listOf(SAMPLE_EVENT)) }
        }
        val conn = FakeConnection(repoHub1)
        val vm = LarkMeetingJoinViewModel(conn, elsewherePollMillis = 60_000L)
        try {
            vm.setFeatureEnabled(true)
            vm.setMeetingsTabVisible(true)
            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent()

            vm.updateNumber("123456789")
            vm.submitJoin()
            runCurrent()
            assertEquals(LarkJoinPhase.Joining, vm.state.value.join?.phase)

            // Switch to hub-2 -> resets state and bumps scopeGeneration
            conn.current.value = repoHub2
            runCurrent()
            assertNull(vm.state.value.join)

            // Late answer from hub-1 must be ignored and never pollute hub-2
            hub1JoinGate.complete(
                LarkMeetingJoin(
                    recordingId = LarkJoinRecordingID("rec-stale-hub1"),
                    state = LarkMeetingJoinState.Waiting,
                ),
            )
            runCurrent()
            assertNull(vm.state.value.join)
        } finally {
            vm.closeForTest()
        }
    }

    @Test fun hiddenByHubRecoversWhenHelloReEnablesLarkMeetingJoin() = runTest(testDispatcher) {
        val repo = FakeLarkRepository().apply {
            upcomingAnswers += {
                throw FakeHubCodedException(409, "lark_meeting_join_off", """{"error":"Join off","code":"lark_meeting_join_off"}""")
            }
            upcomingAnswers += {
                LarkUpcomingMeetings(LarkCalendarAccess.Ready, listOf(SAMPLE_EVENT))
            }
            upcomingAnswers += {
                throw FakeHubCodedException(403, "forbidden", """{"error":"Forbidden","code":"forbidden"}""")
            }
        }
        val conn = FakeConnection(repo)
        val vm = LarkMeetingJoinViewModel(conn, elsewherePollMillis = 60_000L)
        try {
            vm.setFeatureEnabled(true)
            vm.setMeetingsTabVisible(true)
            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent()
            assertTrue(vm.state.value.hiddenByHub)
            assertFalse(vm.state.value.isLarkAvailable(true))

            // Repeated setFeatureEnabled(true) on the same hello must NOT unhide
            vm.setFeatureEnabled(true)
            assertTrue(vm.state.value.hiddenByHub)

            // Transition false -> true (hello drops then re-lists lark_meeting_join) clears hiddenByHub
            vm.setFeatureEnabled(false)
            vm.setFeatureEnabled(true)
            assertFalse(vm.state.value.hiddenByHub)
            assertTrue(vm.state.value.isLarkAvailable(true))

            // Trigger 403 hiddenByHub again, then recover via a fresh Hello event on connection.events
            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent() // loads Ready
            vm.loadUpcoming(quiet = false)
            runCurrent() // hits 403
            assertTrue(vm.state.value.hiddenByHub)

            conn.events.emit(Hello(features = listOf(LARK_MEETING_JOIN_FEATURE)))
            runCurrent()
            assertFalse(vm.state.value.hiddenByHub)
            assertTrue(vm.state.value.isLarkAvailable(true))
        } finally {
            vm.closeForTest()
        }
    }

    @Test fun untrustedHostLinkIsRefusedWithoutCallingHub() = runTest(testDispatcher) {
        val repo = FakeLarkRepository().apply {
            upcomingAnswers += { LarkUpcomingMeetings(LarkCalendarAccess.Unavailable, emptyList()) }
        }
        val vm = LarkMeetingJoinViewModel(FakeConnection(repo), elsewherePollMillis = 60_000L)
        try {
            vm.setFeatureEnabled(true)
            vm.setMeetingsTabVisible(true)
            vm.selectSource(MeetingSourceChoice.FeishuMeeting)
            runCurrent()

            vm.updateNumber("https://evil.example.com/j/123456789")
            assertFalse(vm.state.value.pick.isReady)
            vm.submitJoin()
            runCurrent()
            assertTrue(vm.state.value.pick.numberRefused)
            assertTrue(repo.joinCalls.isEmpty())
            assertNull(vm.state.value.join)
        } finally {
            vm.closeForTest()
        }
    }

    private companion object {
        val SAMPLE_EVENT = LarkUpcomingMeeting(
            eventId = LarkCalendarEventID("ev-1"),
            title = "Weekly sync",
            start = "2026-12-15T08:00:00Z",
            end = "2026-12-15T09:00:00Z",
            meetingNo = "123456789",
            isOrganizer = false,
            organizerName = "Alex Doe",
            inProgress = true,
            private = false,
        )
    }
}

private class FakeConnection(repo: KnowledgeRepository?) : KnowledgeConnection {
    override val current = MutableStateFlow(repo)
    override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 8)
}

private class FakeHubCodedException(
    override val status: Int?,
    override val code: String?,
    override val rawBody: String?,
) : IOException("HTTP $status"), HubCodedFailure

private class FakeLarkRepository(
    override val scope: HubScope = HubScope("hub-1", "gen-1"),
) : KnowledgeRepository {
    var upcomingCalls = 0
    var grantCalls = 0
    val joinCalls = mutableListOf<LarkMeetingJoinRequest>()
    val pollCalls = mutableListOf<LarkJoinRecordingID>()
    val stopCalls = mutableListOf<String>()

    val upcomingAnswers = ArrayDeque<() -> LarkUpcomingMeetings>()
    var grantAnswer: () -> LarkCalendarGrant = { LarkCalendarGrant("https://accounts.example.com/grant") }
    var joinAnswer: () -> LarkMeetingJoin = { LarkMeetingJoin(state = LarkMeetingJoinState.Joined, recordingId = LarkJoinRecordingID("rec-1")) }
    var joinSuspend: (suspend () -> LarkMeetingJoin)? = null
    val pollAnswers = ArrayDeque<() -> LarkMeetingJoin>()
    var nowAnswer: () -> RecordingsNowResponse = { RecordingsNowResponse() }
    var configureAnswer: () -> FeishuMeetingConfigureResponse = { FeishuMeetingConfigureResponse(ok = true) }
    var detailAnswer: (KnowledgeKind, String) -> KnowledgeDetail = { _, _ -> throw IOException("404") }

    override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList()
    override suspend fun detail(kind: KnowledgeKind, id: String) = detailAnswer(kind, id)
    override suspend fun search(query: String): List<KnowledgeHit> = emptyList()

    override suspend fun recordingsNow(): RecordingsNowResponse = nowAnswer()

    override suspend fun larkUpcomingMeetings(): LarkUpcomingMeetings {
        upcomingCalls++
        return upcomingAnswers.removeFirstOrNull()?.invoke()
            ?: LarkUpcomingMeetings(LarkCalendarAccess.Ready, emptyList())
    }

    override suspend fun larkCalendarGrant(): LarkCalendarGrant {
        grantCalls++
        return grantAnswer()
    }

    override suspend fun joinLarkMeeting(request: LarkMeetingJoinRequest): LarkMeetingJoin {
        joinCalls += request
        return joinSuspend?.invoke() ?: joinAnswer()
    }

    override suspend fun larkMeetingJoinStatus(recordingId: LarkJoinRecordingID): LarkMeetingJoin {
        pollCalls += recordingId
        return pollAnswers.removeFirstOrNull()?.invoke()
            ?: LarkMeetingJoin(recordingId = recordingId, state = LarkMeetingJoinState.Waiting)
    }

    override suspend fun stopRecording(id: String): RecordingStopResponse {
        stopCalls += id
        return RecordingStopResponse(RecordingStopState.Ended)
    }

    override suspend fun configureFeishuMeetingPermissions(): FeishuMeetingConfigureResponse = configureAnswer()
}
