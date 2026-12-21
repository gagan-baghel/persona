package persona.module.knowledge.recording

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.HubScope
import persona.core.contracts.api.KnowledgeConnection
import persona.core.contracts.api.KnowledgeDetail
import persona.core.contracts.api.KnowledgeEntry
import persona.core.contracts.api.KnowledgeHit
import persona.core.contracts.api.KnowledgeKind
import persona.core.contracts.api.KnowledgeList
import persona.core.contracts.api.KnowledgeRepository
import persona.core.contracts.api.RecordingDevice
import persona.core.contracts.api.RecordingNowWire
import persona.core.contracts.generated.LarkCalendarAccess
import persona.core.contracts.generated.LarkCalendarEventID
import persona.core.contracts.generated.LarkJoinRecordingID
import persona.core.contracts.generated.LarkMeetingJoin
import persona.core.contracts.generated.LarkMeetingJoinAction
import persona.core.contracts.generated.LarkMeetingJoinRequest
import persona.core.contracts.generated.LarkMeetingJoinState
import persona.core.contracts.generated.LarkUpcomingMeeting
import persona.core.contracts.generated.LarkUpcomingMeetings
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import persona.module.knowledge.KnowledgeScreen
import persona.module.knowledge.KnowledgeViewModel
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class LarkMeetingJoinUiAndShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun withoutFeatureScreenRemainsUnchanged() {
        val model = sampleModel()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    KnowledgeScreen(
                        model = model,
                        navigator = NoOpNavigator,
                        recordingOn = true,
                        recordingState = MeetingRecordingUiState(phase = MeetingRecordingPhase.Idle),
                        recordingCallbacks = MeetingRecordingCallbacks(),
                        larkFeatureOn = false,
                        larkState = LarkMeetingUiState(),
                        larkCallbacks = LarkMeetingCallbacks(),
                    )
                }
            }
        }

        rule.waitForIdle()
        rule.onNodeWithTag("meeting-record-start-button").assertIsDisplayed()
        assertEquals(0, rule.onAllNodesWithTag("meeting-source-selector").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithTag("lark-join-submit-button").fetchSemanticsNodes().size)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun feishuPickerStatesWaitingFailedFallbackAndElsewhereBotLabel() {
        var localRecordStarts = 0
        var larkJoins = 0
        var cancelledCount = 0
        var retriedPassword: String? = null
        var enabledPermissionsCount = 0
        var fallbackCount = 0
        var openedRecordingId: String? = null

        var larkState by mutableStateOf(
            LarkMeetingUiState(
                sourceChoice = MeetingSourceChoice.FeishuMeeting,
                calendar = LarkCalendarState.Ready(SAMPLE_EVENTS),
                elsewhere = listOf(
                    RecordingNowWire(
                        id = "rec-bot-live",
                        name = "Architecture Sync",
                        device = RecordingDevice.Lark,
                        startedAt = "2026-12-15T08:00:00Z",
                    ),
                ),
            ),
        )

        val model = sampleModel()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    KnowledgeScreen(
                        model = model,
                        navigator = NoOpNavigator,
                        recordingOn = true,
                        recordingState = MeetingRecordingUiState(phase = MeetingRecordingPhase.Idle),
                        recordingCallbacks = MeetingRecordingCallbacks(
                            onStart = { localRecordStarts++ },
                        ),
                        larkFeatureOn = true,
                        larkState = larkState,
                        larkCallbacks = LarkMeetingCallbacks(
                            onSelectSource = { choice -> larkState = larkState.copy(sourceChoice = choice) },
                            onSelectEvent = { ev ->
                                larkState = larkState.copy(pick = larkState.pick.copy(event = ev, number = ""))
                            },
                            onNumberChange = { raw ->
                                larkState = larkState.copy(
                                    pick = larkState.pick.copy(number = normalizeMeetingNumberInput(raw), event = null),
                                )
                            },
                            onTogglePassword = {
                                larkState = larkState.copy(
                                    pick = larkState.pick.copy(passwordExpanded = !larkState.pick.passwordExpanded),
                                )
                            },
                            onSubmitJoin = { larkJoins++ },
                            onCancelWaiting = { cancelledCount++ },
                            onRetryJoin = { pwd -> retriedPassword = pwd },
                            onEnablePermissions = { enabledPermissionsCount++ },
                            onOpenElsewhereRecording = { id -> openedRecordingId = id },
                            onRecordWithThisDevice = {
                                fallbackCount++
                                larkState = larkState.copy(join = null, sourceChoice = MeetingSourceChoice.ThisDevice)
                            },
                        ),
                    )
                }
            }
        }

        rule.waitForIdle()
        // Elsewhere notice names device="lark" as Feishu meeting bot, never phone
        rule.onNodeWithTag("recording-elsewhere-card-rec-bot-live").assertIsDisplayed()
        rule.onNodeWithText("Feishu meeting bot is taking notes").assertIsDisplayed()
        rule.onNodeWithTag("recording-elsewhere-open-rec-bot-live").performClick()
        assertEquals("rec-bot-live", openedRecordingId)

        // Calendar events rendered; submit disabled until selection or 9 digits
        rule.onNodeWithTag("meeting-source-selector").assertIsDisplayed()
        rule.onNodeWithTag("lark-event-row-ev-1").assertIsDisplayed()
        rule.onNodeWithText("In progress").assertIsDisplayed()
        rule.onNodeWithText("Organizer: Alex Doe").assertIsDisplayed()
        rule.onNodeWithTag("lark-join-submit-button").performScrollTo().assertIsNotEnabled()

        // Selecting event enables "Let Persona join" and NEVER triggers local phone recording
        rule.onNodeWithTag("lark-event-row-ev-1").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("lark-join-submit-button").performScrollTo().assertIsEnabled().performClick()
        assertEquals(1, larkJoins)
        assertEquals(0, localRecordStarts)

        // Waiting status card shows message, give-up time, and Cancel button
        larkState = larkState.copy(
            elsewhere = emptyList(),
            join = LarkJoinCardState(
                phase = LarkJoinPhase.Waiting,
                request = LarkMeetingJoinRequest(meetingNo = "123456789", eventId = LarkCalendarEventID("ev-1")),
                title = "Weekly sync",
                recordingId = LarkJoinRecordingID("rec-wait-1"),
                message = "The meeting hasn't started. Persona will join when it does.",
                giveUpAt = "2026-12-15T10:00:00Z",
            ),
        )
        rule.waitForIdle()
        rule.onNodeWithTag("lark-join-status-card").assertIsDisplayed()
        rule.onNodeWithTag("lark-join-cancel-button").assertIsDisplayed().performClick()
        assertEquals(1, cancelledCount)

        // Failed with password_required shows hub's verbatim message + masked password field
        larkState = larkState.copy(
            join = LarkJoinCardState(
                phase = LarkJoinPhase.Failed,
                request = LarkMeetingJoinRequest(meetingNo = "123456789"),
                title = "Weekly sync",
                message = "This meeting needs a password.",
                retryable = true,
                action = LarkMeetingJoinAction.Password,
            ),
        )
        rule.waitForIdle()
        rule.onNodeWithText("This meeting needs a password.").assertIsDisplayed()
        rule.onNodeWithTag("lark-join-retry-button").assertIsNotEnabled()
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("lark-retry-password-field")))
            .performTextInput("2468")
        rule.waitForIdle()
        rule.onNodeWithTag("lark-join-retry-button").assertIsEnabled().performClick()
        assertEquals("2468", retriedPassword)

        // Failed with no_permission shows Enable meeting permissions + fallback to this device
        larkState = larkState.copy(
            join = LarkJoinCardState(
                phase = LarkJoinPhase.Failed,
                request = LarkMeetingJoinRequest(meetingNo = "123456789"),
                title = "Weekly sync",
                message = "The Feishu bot doesn't have permission to join meetings yet.",
                retryable = true,
                action = LarkMeetingJoinAction.EnablePermissions,
            ),
        )
        rule.waitForIdle()
        rule.onNodeWithTag("lark-enable-permissions-button").assertIsDisplayed().performClick()
        assertEquals(1, enabledPermissionsCount)
        rule.onNodeWithTag("lark-record-here-button").assertIsDisplayed().performClick()
        assertEquals(1, fallbackCount)
        rule.waitForIdle()
        rule.onNodeWithTag("meeting-record-start-button").assertIsDisplayed()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun typingNineDigitsOneCharacterAtATimePreservesOrderAndGroupedDisplay() {
        val submittedRequests = mutableListOf<LarkMeetingJoinRequest>()
        val repo = object : KnowledgeRepository {
            override val scope = HubScope("hub-1", "gen-1")
            override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList()
            override suspend fun detail(kind: KnowledgeKind, id: String) = KnowledgeDetail(kind.wire, id, "${kind.wire}/$id")
            override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
            override suspend fun larkUpcomingMeetings() = LarkUpcomingMeetings(LarkCalendarAccess.Unavailable, emptyList())
            override suspend fun joinLarkMeeting(request: LarkMeetingJoinRequest): LarkMeetingJoin {
                submittedRequests += request
                return LarkMeetingJoin(recordingId = LarkJoinRecordingID("rec-typed"), state = LarkMeetingJoinState.Joined)
            }
        }
        val connection = object : KnowledgeConnection {
            override val current = MutableStateFlow<KnowledgeRepository?>(repo)
        }
        val vm = LarkMeetingJoinViewModel(connection, elsewherePollMillis = 60_000L)
        vm.setFeatureEnabled(true)
        vm.setMeetingsTabVisible(true)
        vm.selectSource(MeetingSourceChoice.FeishuMeeting)
        val model = sampleModel()

        try {
            rule.setContent {
                val larkState by vm.state.collectAsStateWithLifecycle()
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        KnowledgeScreen(
                            model = model,
                            navigator = NoOpNavigator,
                            recordingOn = true,
                            recordingState = MeetingRecordingUiState(phase = MeetingRecordingPhase.Idle),
                            recordingCallbacks = MeetingRecordingCallbacks(),
                            larkFeatureOn = true,
                            larkState = larkState,
                            larkCallbacks = LarkMeetingCallbacks(
                                onSelectSource = vm::selectSource,
                                onNumberChange = vm::updateNumber,
                                onSubmitJoin = vm::submitJoin,
                            ),
                        )
                    }
                }
            }

            rule.waitForIdle()
            val input = rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("lark-number-field")))
            input.performScrollTo()
            for (digit in listOf("1", "2", "3", "4", "5", "6", "7", "8")) {
                input.performTextInput(digit)
                rule.waitForIdle()
            }
            assertEquals("12345678", vm.state.value.pick.number)
            rule.onNodeWithTag("lark-join-submit-button").performScrollTo().assertIsNotEnabled()

            // 9th digit completes the number in exact order and displays grouped as "123 456 789"
            input.performScrollTo().performTextInput("9")
            rule.waitForIdle()
            assertEquals("123456789", vm.state.value.pick.number)
            input.assertTextEquals("123 456 789")

            rule.onNodeWithTag("lark-join-submit-button").performScrollTo().assertIsEnabled().performClick()
            rule.waitForIdle()
            assertEquals(listOf("123456789"), submittedRequests.map { it.meetingNo })
        } finally {
            vm.closeForTest()
        }
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun openingElsewhereRecordingDoesNotClearWaitingFeishuCard() {
        var openedElsewhere: String? = null
        var openedJoined: String? = null
        var leaveJoinCalls = 0
        var larkState by mutableStateOf(
            LarkMeetingUiState(
                sourceChoice = MeetingSourceChoice.FeishuMeeting,
                elsewhere = listOf(
                    RecordingNowWire(
                        id = "rec-mac-live",
                        name = "Design Sync on Mac",
                        device = RecordingDevice.Computer,
                        startedAt = "2026-12-15T08:00:00Z",
                    ),
                ),
                join = LarkJoinCardState(
                    phase = LarkJoinPhase.Waiting,
                    request = LarkMeetingJoinRequest(meetingNo = "123456789"),
                    title = "Weekly Product Sync",
                    recordingId = LarkJoinRecordingID("rec-wait-1"),
                    message = "The meeting hasn't started. Persona will join when it does.",
                ),
            ),
        )
        val model = sampleModel()

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    KnowledgeScreen(
                        model = model,
                        navigator = NoOpNavigator,
                        recordingOn = true,
                        recordingState = MeetingRecordingUiState(phase = MeetingRecordingPhase.Idle),
                        recordingCallbacks = MeetingRecordingCallbacks(),
                        larkFeatureOn = true,
                        larkState = larkState,
                        larkCallbacks = LarkMeetingCallbacks(
                            onOpenElsewhereRecording = { id -> openedElsewhere = id },
                            onOpenJoinedRecording = { id ->
                                leaveJoinCalls++
                                openedJoined = id
                                larkState = larkState.copy(join = null)
                            },
                            onLeaveJoin = {
                                leaveJoinCalls++
                                larkState = larkState.copy(join = null)
                            },
                        ),
                    )
                }
            }
        }

        rule.waitForIdle()
        rule.onNodeWithTag("recording-elsewhere-card-rec-mac-live").assertIsDisplayed()
        rule.onNodeWithTag("lark-join-status-card").assertIsDisplayed()

        // Opening the Mac's elsewhere recording must NOT clear the waiting Feishu card
        rule.onNodeWithTag("recording-elsewhere-open-rec-mac-live").performClick()
        rule.waitForIdle()
        assertEquals("rec-mac-live", openedElsewhere)
        assertNull(openedJoined)
        assertEquals(0, leaveJoinCalls)
        rule.onNodeWithTag("lark-join-status-card").assertIsDisplayed()

        // By contrast, tapping Open on a Joined Feishu card invokes onOpenJoinedRecording
        larkState = larkState.copy(
            join = larkState.join!!.copy(phase = LarkJoinPhase.Joined),
        )
        rule.waitForIdle()
        rule.onNodeWithTag("lark-join-open-button").performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals("rec-wait-1", openedJoined)
        assertEquals(1, leaveJoinCalls)
    }

    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h780dp-xhdpi")
    @Test fun zhLocaleRendersPickerElsewhereAndCaptureShotsWhenEnabled() {
        val model = sampleModel()
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        var larkState by mutableStateOf(pickerAndElsewhereState())

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(
                    Modifier
                        .width(360.dp)
                        .height(780.dp)
                        .background(PersonaTheme.palette.background)
                        .testTag("shot-root"),
                ) {
                    key(style) {
                        KnowledgeScreen(
                            model = model,
                            navigator = NoOpNavigator,
                            recordingOn = true,
                            recordingState = MeetingRecordingUiState(phase = MeetingRecordingPhase.Idle),
                            recordingCallbacks = MeetingRecordingCallbacks(),
                            larkFeatureOn = true,
                            larkState = larkState,
                            larkCallbacks = LarkMeetingCallbacks(),
                        )
                    }
                }
            }
        }

        rule.waitForIdle()
        rule.onNodeWithText("飞书会议机器人正在记录").assertIsDisplayed()
        rule.onNodeWithText("飞书会议").assertIsDisplayed()
        captureShotIfRequested("zh_picker_elsewhere_glass_light")

        dark = true
        rule.waitForIdle()
        captureShotIfRequested("zh_picker_elsewhere_glass_dark")

        // Grant row (needs_grant) in Brief light
        dark = false
        style = AppStyle.Brief
        larkState = grantNeedsAuthState()
        rule.waitForIdle()
        rule.onNodeWithTag("lark-calendar-grant-row").assertIsDisplayed()
        captureShotIfRequested("zh_grant_brief_light")

        // Waiting status card in Board dark
        dark = true
        style = AppStyle.Board
        larkState = waitingCardState()
        rule.waitForIdle()
        rule.onNodeWithTag("lark-join-status-card").assertIsDisplayed()
        captureShotIfRequested("zh_waiting_board_dark")

        // Failed + password + fallback in Glass light & dark
        style = AppStyle.Glass
        dark = false
        larkState = failedPasswordCardState()
        rule.waitForIdle()
        rule.onNodeWithTag("lark-record-here-button").assertIsDisplayed()
        captureShotIfRequested("zh_failed_password_glass_light")

        dark = true
        larkState = failedNoPermissionCardState()
        rule.waitForIdle()
        rule.onNodeWithTag("lark-enable-permissions-button").assertIsDisplayed()
        captureShotIfRequested("zh_failed_permissions_glass_dark")
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun enLocaleCaptureShotsWhenEnabled() {
        val model = sampleModel()
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        var larkState by mutableStateOf(pickerAndElsewhereState())

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(
                    Modifier
                        .width(360.dp)
                        .height(780.dp)
                        .background(PersonaTheme.palette.background)
                        .testTag("shot-root"),
                ) {
                    key(style) {
                        KnowledgeScreen(
                            model = model,
                            navigator = NoOpNavigator,
                            recordingOn = true,
                            recordingState = MeetingRecordingUiState(phase = MeetingRecordingPhase.Idle),
                            recordingCallbacks = MeetingRecordingCallbacks(),
                            larkFeatureOn = true,
                            larkState = larkState,
                            larkCallbacks = LarkMeetingCallbacks(),
                        )
                    }
                }
            }
        }

        rule.waitForIdle()
        rule.onNodeWithText("Feishu meeting bot is taking notes").assertIsDisplayed()
        captureShotIfRequested("en_picker_elsewhere_glass_light")

        dark = true
        style = AppStyle.Brief
        larkState = waitingCardState()
        rule.waitForIdle()
        captureShotIfRequested("en_waiting_brief_dark")

        dark = false
        style = AppStyle.Board
        larkState = failedNoPermissionCardState()
        rule.waitForIdle()
        captureShotIfRequested("en_failed_permissions_board_light")
    }

    @Config(sdk = [35], qualifiers = "ja-w360dp-h780dp-xhdpi")
    @Test fun jaLocaleCaptureShotsWhenEnabled() {
        val model = sampleModel()
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        var larkState by mutableStateOf(pickerAndElsewhereState())

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(
                    Modifier
                        .width(360.dp)
                        .height(780.dp)
                        .background(PersonaTheme.palette.background)
                        .testTag("shot-root"),
                ) {
                    key(style) {
                        KnowledgeScreen(
                            model = model,
                            navigator = NoOpNavigator,
                            recordingOn = true,
                            recordingState = MeetingRecordingUiState(phase = MeetingRecordingPhase.Idle),
                            recordingCallbacks = MeetingRecordingCallbacks(),
                            larkFeatureOn = true,
                            larkState = larkState,
                            larkCallbacks = LarkMeetingCallbacks(),
                        )
                    }
                }
            }
        }

        rule.waitForIdle()
        rule.onNodeWithText("Feishu 会議ボットが記録中").assertIsDisplayed()
        captureShotIfRequested("ja_picker_elsewhere_glass_light")

        dark = true
        larkState = failedPasswordCardState()
        rule.waitForIdle()
        captureShotIfRequested("ja_failed_password_glass_dark")
    }

    private fun captureShotIfRequested(name: String) {
        val dirPath = System.getenv("PERSONA_32151_SHOTS")?.trim().orEmpty()
        if (dirPath.isEmpty()) return
        val dir = File(dirPath).apply { mkdirs() }
        val bitmap = rule.onNodeWithTag("shot-root").captureToImage().asAndroidBitmap()
        val out = File(dir, "$name.png")
        out.outputStream().use { stream ->
            assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, stream))
        }
    }

    private fun sampleModel(): KnowledgeViewModel {
        val connection = object : KnowledgeConnection {
            override val current = MutableStateFlow<KnowledgeRepository?>(ShotsSampleRepository)
        }
        return KnowledgeViewModel(connection, initialKind = KnowledgeKind.Meetings)
    }

    private fun pickerAndElsewhereState() = LarkMeetingUiState(
        sourceChoice = MeetingSourceChoice.FeishuMeeting,
        calendar = LarkCalendarState.Ready(SAMPLE_EVENTS),
        pick = LarkMeetingPick(event = SAMPLE_EVENTS[0]),
        elsewhere = listOf(
            RecordingNowWire(
                id = "rec-bot-live",
                name = "Q4 Architecture Review",
                device = RecordingDevice.Lark,
                startedAt = "2026-12-15T08:00:00Z",
            ),
        ),
    )

    private fun grantNeedsAuthState() = LarkMeetingUiState(
        sourceChoice = MeetingSourceChoice.FeishuMeeting,
        calendar = LarkCalendarState.NeedsGrant(grantPending = false),
        pick = LarkMeetingPick(number = "123456789"),
    )

    private fun waitingCardState() = LarkMeetingUiState(
        sourceChoice = MeetingSourceChoice.FeishuMeeting,
        join = LarkJoinCardState(
            phase = LarkJoinPhase.Waiting,
            request = LarkMeetingJoinRequest(meetingNo = "123456789", eventId = LarkCalendarEventID("ev-1")),
            title = "Weekly Product Sync",
            recordingId = LarkJoinRecordingID("rec-wait-1"),
            message = "The meeting hasn't started. Persona will join when it does.",
            giveUpAt = "2026-12-15T10:00:00Z",
        ),
    )

    private fun failedPasswordCardState() = LarkMeetingUiState(
        sourceChoice = MeetingSourceChoice.FeishuMeeting,
        join = LarkJoinCardState(
            phase = LarkJoinPhase.Failed,
            request = LarkMeetingJoinRequest(meetingNo = "123456789"),
            title = "Weekly Product Sync",
            message = "This meeting needs a password.",
            retryable = true,
            action = LarkMeetingJoinAction.Password,
        ),
    )

    private fun failedNoPermissionCardState() = LarkMeetingUiState(
        sourceChoice = MeetingSourceChoice.FeishuMeeting,
        join = LarkJoinCardState(
            phase = LarkJoinPhase.Failed,
            request = LarkMeetingJoinRequest(meetingNo = "123456789"),
            title = "Weekly Product Sync",
            message = "The Feishu bot doesn't have permission to join meetings yet. Enable meeting permissions in its settings.",
            retryable = true,
            action = LarkMeetingJoinAction.EnablePermissions,
        ),
    )

    private companion object {
        val SAMPLE_EVENTS = listOf(
            LarkUpcomingMeeting(
                eventId = LarkCalendarEventID("ev-1"),
                title = "Weekly Product Sync",
                start = "2026-12-15T08:00:00Z",
                end = "2026-12-15T09:00:00Z",
                meetingNo = "123456789",
                isOrganizer = false,
                organizerName = "Alex Doe",
                inProgress = true,
                private = false,
            ),
            LarkUpcomingMeeting(
                eventId = LarkCalendarEventID("ev-2"),
                title = "1:1 Planning",
                start = "2026-12-15T11:00:00Z",
                end = "2026-12-15T11:30:00Z",
                meetingNo = "987654321",
                isOrganizer = true,
                inProgress = false,
                private = true,
            ),
        )
    }
}

private object NoOpNavigator : Navigator {
    override fun navigate(key: NavKey) {}
    override fun back() {}
    override fun selectTab(tab: AppTab) {}
}

private object ShotsSampleRepository : KnowledgeRepository {
    override val scope = HubScope("hub-1", "gen-1")
    override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList(
        items = if (kind == KnowledgeKind.Recordings) listOf(
            KnowledgeEntry(
                kind = KnowledgeKind.Recordings.wire,
                id = "rec-prev-1",
                name = "Design Critique",
                updated = "2026-12-14T10:00:00Z",
                extra = "lark",
            ),
        ) else emptyList(),
    )
    override suspend fun detail(kind: KnowledgeKind, id: String) = KnowledgeDetail(kind.wire, id, "${kind.wire}/$id")
    override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
}
