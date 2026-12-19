package persona.module.knowledge.recording

import android.app.Notification
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.service.quicksettings.Tile
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.core.content.pm.ShortcutManagerCompat
import androidx.navigation3.runtime.NavKey
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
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
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.KnowledgeDetailRoute
import persona.core.navigation.Navigator
import persona.module.knowledge.KnowledgeScreen
import persona.module.knowledge.KnowledgeViewModel
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class MeetingRecordingUiAndShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun oneTapRecordLiveStopCompletedAndOpenMinutesFlow() {
        var state by mutableStateOf(MeetingRecordingUiState(phase = MeetingRecordingPhase.Idle))
        var navigatedTo: NavKey? = null
        var startedCount = 0
        var stoppedCount = 0
        var bookmarkedCount = 0
        var retryCount = 0

        val navigator = object : Navigator {
            override fun navigate(key: NavKey) { navigatedTo = key }
            override fun back() {}
            override fun selectTab(tab: AppTab) {}
        }
        val connection = object : KnowledgeConnection {
            override val current = MutableStateFlow<KnowledgeRepository?>(SampleMeetingsRepository)
        }
        val model = KnowledgeViewModel(connection, initialKind = KnowledgeKind.Recordings)

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    KnowledgeScreen(
                        model = model,
                        navigator = navigator,
                        recordingOn = true,
                        recordingState = state,
                        recordingCallbacks = MeetingRecordingCallbacks(
                            onStart = { startedCount += 1 },
                            onStop = { stoppedCount += 1 },
                            onBookmark = { bookmarkedCount += 1 },
                            onRetrySync = { retryCount += 1 },
                            onOpenMinutes = { id -> navigator.navigate(KnowledgeDetailRoute(KnowledgeKind.Recordings, id)) },
                        ),
                    )
                }
            }
        }

        // 1) Idle: one-tap Record entry shown in Meetings/Recordings without permission dialog on open
        rule.waitForIdle()
        rule.onNodeWithTag("meeting-record-start-button").assertIsDisplayed().performClick()
        assertEquals(1, startedCount)

        // 2) Permission denied: friendly inline card with Allow microphone & Open settings
        state = state.copy(alert = MeetingRecordingAlert.PermissionDenied)
        rule.waitForIdle()
        rule.onNodeWithTag("meeting-record-permission-alert").assertIsDisplayed()
        rule.onNodeWithTag("meeting-record-permission-retry").performClick()
        assertEquals(2, startedCount)

        // 3) Live recording: timer, privacy notice, sync status, Bookmark & Stop buttons
        state = MeetingRecordingUiState(
            phase = MeetingRecordingPhase.Recording,
            activeRecordingId = "rec-live-1",
            title = "Weekly Sync",
            elapsedSeconds = 125L,
            inputLevel = 0.65f,
            finalizedSegmentCount = 4,
            uploadedSegmentCount = 3,
            syncStatus = RecordingSyncStatus.Uploading,
        )
        rule.waitForIdle()
        rule.onNodeWithTag("meeting-record-live-card").assertIsDisplayed()
        rule.onNodeWithText("02:05").assertIsDisplayed()
        rule.onNodeWithTag("meeting-record-privacy-note").assertIsDisplayed()
        rule.onNodeWithTag("meeting-record-bookmark-button").performClick()
        assertEquals(1, bookmarkedCount)
        rule.onNodeWithTag("meeting-record-stop-button").performClick()
        assertEquals(1, stoppedCount)

        // 4) Weak network retry / paused notice
        state = state.copy(
            syncStatus = RecordingSyncStatus.Paused,
            pauseReason = RecordingSyncPauseReason.KbReadOnly,
        )
        rule.waitForIdle()
        rule.onNodeWithTag("meeting-record-sync-notice").assertIsDisplayed()
        rule.onNodeWithText("Retry sync").performClick()
        assertEquals(1, retryCount)

        // 5) Completed wrap-up -> Open minutes navigates directly to KnowledgeDetailRoute(Recordings, id)
        state = MeetingRecordingUiState(
            phase = MeetingRecordingPhase.Completed,
            completedRecordingId = "rec-live-1",
            completedTitle = "Weekly Sync",
            completedDurationSeconds = 140L,
            completedSynced = true,
            syncStatus = RecordingSyncStatus.Synced,
        )
        rule.waitForIdle()
        rule.onNodeWithTag("meeting-record-open-minutes-rec-live-1").assertIsDisplayed().performClick()
        assertEquals(KnowledgeDetailRoute(KnowledgeKind.Recordings, "rec-live-1"), navigatedTo)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun notificationTileShortcutAndIntentBusSemantics() {
        val context = ApplicationProvider.getApplicationContext<Context>()

        // Ongoing notification carries elapsed time, ongoing flag, content intent, and Stop action
        val liveState = MeetingRecordingUiState(
            phase = MeetingRecordingPhase.Recording,
            activeRecordingId = "rec-1",
            title = "Product Review",
            elapsedSeconds = 83L,
            finalizedSegmentCount = 2,
            uploadedSegmentCount = 2,
            syncStatus = RecordingSyncStatus.Synced,
        )
        val notification = MeetingRecordingService.buildNotification(context, liveState)
        assertTrue((notification.flags and Notification.FLAG_ONGOING_EVENT) != 0)
        assertEquals("Product Review", notification.extras.getString(Notification.EXTRA_TITLE))
        assertTrue(notification.extras.getString(Notification.EXTRA_TEXT).orEmpty().contains("01:23"))
        assertNotNull(notification.contentIntent)
        assertEquals(1, notification.actions?.size)
        assertEquals("Stop", notification.actions[0].title.toString())

        // Quick Settings Tile state sync
        val tileService = Robolectric.setupService(MeetingRecordTileService::class.java)
        val tile = tileService.qsTile
        if (tile != null) {
            MeetingRecordTileService.applyTileState(context, tile, MeetingRecordingUiState(phase = MeetingRecordingPhase.Idle))
            assertEquals(Tile.STATE_INACTIVE, tile.state)
            MeetingRecordTileService.applyTileState(context, tile, liveState)
            assertEquals(Tile.STATE_ACTIVE, tile.state)
            assertTrue(tile.subtitle.toString().contains("01:23"))
        }

        // Dynamic launcher shortcut publish & remove
        MeetingRecordShortcuts.sync(context, enabled = true)
        val published = ShortcutManagerCompat.getDynamicShortcuts(context)
        assertTrue(published.any { it.id == MeetingRecordShortcuts.SHORTCUT_ID })
        MeetingRecordShortcuts.sync(context, enabled = false)
        assertFalse(ShortcutManagerCompat.getDynamicShortcuts(context).any { it.id == MeetingRecordShortcuts.SHORTCUT_ID })

        // IntentBus coalesces and consumes start trigger once
        MeetingRecordIntentBus.requestStart()
        assertTrue(MeetingRecordIntentBus.consumeStart())
        assertFalse(MeetingRecordIntentBus.consumeStart())

        // Android 14+ foreground service safety: catches SecurityException & IllegalStateException without crashing
        var rejectedCount = 0
        assertFalse(
            MeetingRecordingService.startForegroundSafely(
                startBlock = { throw SecurityException("Missing RECORD_AUDIO for microphone FGS") },
                onRejected = { rejectedCount += 1 },
            ),
        )
        assertFalse(
            MeetingRecordingService.startForegroundSafely(
                startBlock = { throw IllegalStateException("ForegroundServiceStartNotAllowedException") },
                onRejected = { rejectedCount += 1 },
            ),
        )
        assertEquals(2, rejectedCount)

        // MeetingRecordLaunchActivity strictly rejects foreign or missing actions
        assertFalse(MeetingRecordLaunchActivity.isAuthorizedLaunchIntent(null))
        assertFalse(MeetingRecordLaunchActivity.isAuthorizedLaunchIntent(Intent(Intent.ACTION_VIEW)))
        assertTrue(MeetingRecordLaunchActivity.isAuthorizedLaunchIntent(Intent(MeetingRecordShortcuts.ACTION_RECORD_MEETING)))

        val foreignController = Robolectric.buildActivity(
            MeetingRecordLaunchActivity::class.java,
            Intent("com.evil.EXTERNAL_ACTION"),
        ).create()
        assertTrue(foreignController.get().isFinishing)
        assertFalse(MeetingRecordIntentBus.consumeStart())

        // Runtime.bind succeeds even when audioFocus is null
        val connection = object : KnowledgeConnection {
            override val current = MutableStateFlow<KnowledgeRepository?>(SampleMeetingsRepository)
        }
        try {
            MeetingRecorderRuntime.bind(context, connection, audioFocus = null, assistantId = "assistant-test")
            assertEquals(
                RecordingScope("sample", "assistant-test"),
                MeetingRecorderRuntime.controller(context).syncEngine.currentScope(),
            )
        } finally {
            MeetingRecorderRuntime.resetForTest()
        }
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun render360dpScreenshotsWhenEnvVarSet() {
        val dirPath = System.getenv("PERSONA_4051_SHOTS_DIR")?.takeIf { it.isNotBlank() } ?: return
        val outDir = File(dirPath).apply { mkdirs() }

        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var recState by mutableStateOf(MeetingRecordingUiState())

        val connection = object : KnowledgeConnection {
            override val current = MutableStateFlow<KnowledgeRepository?>(SampleMeetingsRepository)
        }
        val model = KnowledgeViewModel(connection, initialKind = KnowledgeKind.Recordings)
        val noNav = object : Navigator {
            override fun navigate(key: NavKey) {}
            override fun back() {}
            override fun selectTab(tab: AppTab) {}
        }

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(Modifier.testTag("shot360").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                    KnowledgeScreen(
                        model = model,
                        navigator = noNav,
                        recordingOn = true,
                        recordingState = recState,
                        recordingCallbacks = MeetingRecordingCallbacks(),
                    )
                }
            }
        }

        fun snap(name: String, s: AppStyle, isDark: Boolean, state: MeetingRecordingUiState) {
            style = s
            dark = isDark
            recState = state
            rule.waitForIdle()
            val bmp = rule.onNodeWithTag("shot360").captureToImage().asAndroidBitmap()
            File(outDir, name).outputStream().use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }

        val idleState = MeetingRecordingUiState(phase = MeetingRecordingPhase.Idle)
        val liveState = MeetingRecordingUiState(
            phase = MeetingRecordingPhase.Recording,
            activeRecordingId = "rec-live-1",
            title = "Q4 Roadmap Sync",
            elapsedSeconds = 264L,
            inputLevel = 0.68f,
            bookmarkCount = 2,
            finalizedSegmentCount = 5,
            uploadedSegmentCount = 4,
            syncStatus = RecordingSyncStatus.Uploading,
        )
        val completedState = MeetingRecordingUiState(
            phase = MeetingRecordingPhase.Completed,
            completedRecordingId = "rec-live-1",
            completedTitle = "Q4 Roadmap Sync",
            completedDurationSeconds = 1842L,
            completedSynced = true,
            syncStatus = RecordingSyncStatus.Synced,
            localPending = listOf(
                LocalRecordingRecord(
                    id = "rec-recovered-2",
                    title = "Hallway Architecture Chat",
                    startedAtIso = "2026-12-15T08:15:00Z",
                    durationSeconds = 195.0,
                    active = false,
                    complete = true,
                    recovered = true,
                    segments = listOf(
                        LocalRecordingSegment(0, 0.0, 195.0, "seg-0000.m4a", "seg-0000.pcm", finalized = true),
                    ),
                ),
            ),
        )
        val permissionAndPausedState = MeetingRecordingUiState(
            phase = MeetingRecordingPhase.Recording,
            activeRecordingId = "rec-live-2",
            title = "Design Critique",
            elapsedSeconds = 92L,
            inputLevel = 0.32f,
            finalizedSegmentCount = 3,
            uploadedSegmentCount = 1,
            syncStatus = RecordingSyncStatus.Paused,
            pauseReason = RecordingSyncPauseReason.KbReadOnly,
            alert = MeetingRecordingAlert.PermissionDenied,
        )

        snap("01-list-record-entry-glass-light.png", AppStyle.Glass, false, idleState)
        snap("02-list-record-entry-glass-dark.png", AppStyle.Glass, true, idleState)
        snap("03-live-recording-glass-light.png", AppStyle.Glass, false, liveState)
        snap("04-live-recording-glass-dark.png", AppStyle.Glass, true, liveState)
        snap("05-live-recording-paper-light.png", AppStyle.Brief, false, liveState)
        snap("06-live-recording-terminal-dark.png", AppStyle.Board, true, liveState)
        snap("07-completed-open-minutes-glass-light.png", AppStyle.Glass, false, completedState)
        snap("08-permission-and-sync-paused-glass-dark.png", AppStyle.Glass, true, permissionAndPausedState)
    }
}

private object SampleMeetingsRepository : KnowledgeRepository {
    override val scope = HubScope("sample", "gen-1")
    override suspend fun list(kind: KnowledgeKind, tag: String?): KnowledgeList = when (kind) {
        KnowledgeKind.Recordings -> KnowledgeList(
            items = listOf(
                KnowledgeEntry(
                    kind = "recordings",
                    id = "rec-prev-1",
                    name = "Weekly Engineering Sync",
                    oneLine = "Agreed on Android meeting recorder milestones and hub transcription privacy flow.",
                    updated = "2026-12-15T09:00:00Z",
                    extra = "phone",
                    tags = listOf("mobile", "roadmap"),
                ),
                KnowledgeEntry(
                    kind = "recordings",
                    id = "rec-prev-2",
                    name = "Customer Onboarding Debrief",
                    oneLine = "Reviewed voice setup issues and action items for next sprint.",
                    updated = "2026-12-14T15:30:00Z",
                    extra = "phone",
                    tags = listOf("onboarding"),
                ),
            ),
            tags = listOf("mobile", "roadmap", "onboarding"),
        )
        else -> KnowledgeList()
    }

    override suspend fun detail(kind: KnowledgeKind, id: String): KnowledgeDetail =
        KnowledgeDetail(kind.wire, id, "data/${kind.wire}/$id")

    override suspend fun search(query: String): List<KnowledgeHit> = emptyList()
}
