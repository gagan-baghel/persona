package persona.module.knowledge

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.HubScope
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.DraftSnapshot
import persona.core.contracts.api.KnowledgeConnection
import persona.core.contracts.api.KnowledgeDetail
import persona.core.contracts.api.KnowledgeDetailResponse
import persona.core.contracts.api.KnowledgeHit
import persona.core.contracts.api.KnowledgeKind
import persona.core.contracts.api.KnowledgeList
import persona.core.contracts.api.KnowledgeRepository
import persona.core.contracts.api.MainConversationSender
import persona.core.contracts.api.MeetingAttendanceRole
import persona.core.contracts.api.MeetingLiveRoom
import persona.core.contracts.api.MeetingLiveRoomState
import persona.core.contracts.api.OutboxMessage
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import java.io.File

/**
 * 360dp Robolectric Compose UI verification and visual captures for meeting-bot attendance switching (#28521).
 * Export directory defaults to `build/meeting-attendance-shots` or `-Dpersona.shots=<dir>` (outside git).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class MeetingAttendanceScreenAndShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/meeting-attendance-shots").also { it.mkdirs() }

    private fun writeShot(name: String) {
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        File(out(), name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h920dp-xhdpi")
    @Test fun liveSwitchAndFailureRollbackEnglishLight360dp() {
        var failNext = false
        val repo = ShotsAttendanceRepo(
            complete = false,
            endedAt = null,
            initialAttendance = "listener",
            liveState = { MeetingLiveRoomState(attendance = "listener", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 1)) },
            putHandler = { role ->
                if (failNext) throw HubFailure(HubError.Server, message = "The meeting has ended.", status = 409, code = "meeting_ended")
                MeetingLiveRoomState(attendance = role.wire, canSpeak = true)
            },
        )
        val model = KnowledgeDetailViewModel(KnowledgeKind.Recordings, "rec-live-en", ShotsAttendanceConnection(repo), ShotsNoSender)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    KnowledgeDetailScreen(model, ShotsNoNavigator, openLinkInApp = {})
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("recording-attendance-segmented").assertIsDisplayed()
        rule.onAllNodesWithText("Feishu meeting bot").onFirst().assertIsDisplayed()
        rule.onNodeWithText("Listener · Persona only listens and stays silent in the meeting.").assertIsDisplayed()

        // Tap Participant and verify settled state + capture.
        rule.onNodeWithText("Participant").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Participant · Persona may answer by voice when addressed.").assertIsDisplayed()
        writeShot("attendance-live-participant-en-light-360dp.png")

        // Tap Listener while hub refuses -> rolls back to Participant with inline error.
        failNext = true
        rule.onNodeWithText("Listener").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("recording-attendance-error").assertIsDisplayed()
        rule.onNodeWithText("Couldn’t change speaking mode: The meeting has ended.").assertIsDisplayed()
        rule.onNodeWithText("Participant · Persona may answer by voice when addressed.").assertIsDisplayed()
        writeShot("attendance-error-en-light-360dp.png")
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h920dp-xhdpi")
    @Test fun liveSwitchAndFailureRollbackChineseDark360dp() {
        var failNext = false
        val repo = ShotsAttendanceRepo(
            complete = false,
            endedAt = null,
            initialAttendance = "listener",
            liveState = { MeetingLiveRoomState(attendance = "listener", canSpeak = true, room = MeetingLiveRoom("ready"), revs = mapOf("room" to 1)) },
            putHandler = { role ->
                if (failNext) throw HubFailure(HubError.Server, message = "会议已结束", status = 409, code = "meeting_ended")
                MeetingLiveRoomState(attendance = role.wire, canSpeak = true)
            },
        )
        val model = KnowledgeDetailViewModel(KnowledgeKind.Recordings, "rec-live-zh", ShotsAttendanceConnection(repo), ShotsNoSender)
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    KnowledgeDetailScreen(model, ShotsNoNavigator, openLinkInApp = {})
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("recording-attendance-segmented").assertIsDisplayed()
        rule.onAllNodesWithText("飞书会议机器人").onFirst().assertIsDisplayed()
        rule.onNodeWithText("旁听模式 · Persona 仅记录会议内容，不会开口发言。").assertIsDisplayed()
        writeShot("attendance-live-listener-zh-dark-360dp.png")

        // Fail switching to Participant -> rolls back to Listener with inline Chinese error.
        failNext = true
        rule.onNodeWithText("参与").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("recording-attendance-error").assertIsDisplayed()
        rule.onNodeWithText("切换参会/旁听失败：会议已结束").assertIsDisplayed()
        writeShot("attendance-error-zh-dark-360dp.png")
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h920dp-xhdpi")
    @Test fun endedMeetingRendersReadOnlyWithoutSwitchEnglishLight360dp() {
        val repo = ShotsAttendanceRepo(
            complete = true,
            endedAt = "2026-12-14T10:00:00Z",
            initialAttendance = "participant",
            liveState = { MeetingLiveRoomState(attendance = "participant", canSpeak = false, room = MeetingLiveRoom("ended"), revs = mapOf("room" to 5)) },
        )
        val model = KnowledgeDetailViewModel(KnowledgeKind.Recordings, "rec-ended-en", ShotsAttendanceConnection(repo), ShotsNoSender)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    KnowledgeDetailScreen(model, ShotsNoNavigator, openLinkInApp = {})
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("recording-attendance-readonly").assertIsDisplayed()
        rule.onNodeWithTag("recording-attendance-segmented").assertDoesNotExist()
        rule.onNodeWithText("Participant").assertIsDisplayed()
        writeShot("attendance-readonly-ended-en-light-360dp.png")
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h920dp-xhdpi")
    @Test fun transcribingOrCannotSpeakRendersReadOnlyAndForegroundRefreshesChineseDark360dp() {
        var liveCalls = 0
        var role = "listener"
        val repo = ShotsAttendanceRepo(
            complete = false,
            endedAt = "2026-12-14T10:00:00Z",
            initialAttendance = "listener",
            liveState = {
                liveCalls++
                MeetingLiveRoomState(attendance = role, canSpeak = false, room = MeetingLiveRoom("ready"), revs = mapOf("room" to liveCalls.toLong()))
            },
        )
        val model = KnowledgeDetailViewModel(KnowledgeKind.Recordings, "rec-ro-zh", ShotsAttendanceConnection(repo), ShotsNoSender)
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    KnowledgeDetailScreen(model, ShotsNoNavigator, openLinkInApp = {})
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("recording-attendance-readonly").assertIsDisplayed()
        rule.onNodeWithTag("recording-attendance-segmented").assertDoesNotExist()
        rule.onNodeWithText("旁听").assertIsDisplayed()
        writeShot("attendance-readonly-transcribing-zh-dark-360dp.png")

        val callsBeforeBackground = liveCalls
        role = "participant"
        rule.activityRule.scenario.moveToState(Lifecycle.State.CREATED)
        rule.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
        rule.waitForIdle()
        assertTrue(liveCalls > callsBeforeBackground)
        assertEquals(MeetingAttendanceRole.Participant, model.meetingAttendance.value.hubRole)
    }
}

private object ShotsNoNavigator : Navigator {
    override fun navigate(key: NavKey) = Unit
    override fun back() = Unit
    override fun selectTab(tab: AppTab) = Unit
}

private object ShotsNoSender : MainConversationSender {
    override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
    override suspend fun sendToMain(text: String, clientMessageId: String, draft: DraftSnapshot?) = Unit
}

private class ShotsAttendanceConnection(repo: KnowledgeRepository) : KnowledgeConnection {
    override val current = MutableStateFlow<KnowledgeRepository?>(repo)
    override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 8)
}

private class ShotsAttendanceRepo(
    private val complete: Boolean,
    private val endedAt: String?,
    private val initialAttendance: String,
    private val liveState: suspend () -> MeetingLiveRoomState,
    private val putHandler: suspend (MeetingAttendanceRole) -> MeetingLiveRoomState = { MeetingLiveRoomState(attendance = it.wire, canSpeak = true) },
) : KnowledgeRepository {
    override val scope = HubScope("demo", "attendance-shots")
    override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList()
    override suspend fun detail(kind: KnowledgeKind, id: String) = KnowledgeDetail(
        kind = KnowledgeKind.Recordings.wire,
        id = id,
        path = "~/.persona/data/recordings/$id",
        meta = buildJsonObject {
            put("title", "Product Weekly Sync")
            put("one_line", "Release scope and voice attendance controls")
            put("device", "lark")
            put("language", "zh-CN")
            put("started_at", "2026-12-14T09:00:00+08:00")
            put("duration", 1420)
            put("complete", complete)
            endedAt?.let { put("ended_at", it) }
            put("attendance", initialAttendance)
        },
        summary = "- Confirm Q4 release checklist\n- Verify live attendance mode switch",
    )
    override suspend fun entry(kind: KnowledgeKind, id: String) = KnowledgeDetailResponse(detail(kind, id))
    override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
    override suspend fun liveMeetingRoom(id: String): MeetingLiveRoomState = liveState()
    override suspend fun setMeetingAttendance(id: String, role: MeetingAttendanceRole): MeetingLiveRoomState = putHandler(role)
}
