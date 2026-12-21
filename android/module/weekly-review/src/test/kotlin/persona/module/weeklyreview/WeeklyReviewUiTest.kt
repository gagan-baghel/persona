package persona.module.weeklyreview

import androidx.activity.ComponentActivity
import androidx.compose.runtime.getValue
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.launch
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.HubLinks
import persona.core.navigation.HubPage
import persona.core.navigation.WeeklyReviewRoute
import java.time.ZoneOffset
import java.util.Locale

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class WeeklyReviewUiTest {
    @get:Rule
    val rule = createAndroidComposeRule<ComponentActivity>()

    @Test
    fun presenterPagesThroughSlidesToSourcesAndBooksMeetingSlot() {
        var pickedSlot: String? = null
        val api = FakeWeeklyReviewApi(
            onGet = { _, _ -> sampleReadyReview() },
            onPick = { _, pick, _ ->
                pickedSlot = pick.at
                sampleReadyReview().copy(
                    meeting = WeeklyReviewMeeting(
                        rawState = "booked",
                        slots = listOf("2026-12-06T10:00:00+08:00"),
                        at = pick.at,
                        todoId = "todo_booked",
                        minutes = 30,
                    ),
                )
            },
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                WeeklyReviewPresenterScreen(
                    reviewId = "2026-W49",
                    api = api,
                    active = true,
                    onClose = {},
                    locale = Locale.US,
                    zone = ZoneOffset.ofHours(8),
                )
            }
        }
        rule.waitForIdle()

        // First page: Summary numbers
        rule.onNodeWithText("The week in numbers").assertIsDisplayed()
        rule.onNodeWithText("12").assertIsDisplayed()

        // Step forward through Effort, Rhythm, to Sources (last page)
        repeat(3) {
            rule.onNodeWithTag("weekly-review-next").performClick()
            rule.waitForIdle()
        }
        rule.onNodeWithText("What this review read").assertIsDisplayed()
        rule.onNodeWithText("To-dos").assertIsDisplayed()
        rule.onNodeWithText("And 3 more").assertIsDisplayed()

        // Pick a meeting slot -> transitions to booked state with Call me now + Change
        val slot = "2026-12-05T10:00:00+08:00"
        rule.onNodeWithTag("weekly-review-slot-$slot").performClick()
        rule.waitForIdle()
        assertEquals(slot, pickedSlot)
        rule.onNodeWithTag("weekly-review-call-now").assertIsDisplayed()
        rule.onNodeWithTag("weekly-review-meeting-change").assertIsDisplayed()
    }

    @Test
    fun presenterPollsPreparingUntilReady() {
        var reads = 0
        val api = FakeWeeklyReviewApi(
            onGet = { _, _ ->
                reads++
                if (reads == 1) samplePreparingReview() else sampleReadyReview()
            },
        )
        val model = WeeklyReviewPresenterModel(api, preparingPollMs = 50L)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                androidx.compose.runtime.LaunchedEffect(Unit) {
                    model.follow("2026-W49", pollPreparing = true)
                }
                val state by model.state.collectAsStateWithLifecycle()
                WeeklyReviewPresenterContent(
                    state = state,
                    active = true,
                    onClose = {},
                    onRetry = {},
                    onTryAgain = {},
                    onPickMeeting = { _, _ -> },
                    onChangingSlot = {},
                    locale = Locale.US,
                    zone = ZoneOffset.ofHours(8),
                )
            }
        }
        rule.waitUntil(timeoutMillis = 3_000L) {
            reads >= 2 && model.state.value.review?.state == WeeklyReviewState.Ready
        }
        rule.waitForIdle()
        rule.onNodeWithText("The week in numbers").assertIsDisplayed()
        assertTrue(reads >= 2)
    }

    @Test
    fun settingsScreenSavesSwitchToggleAndOpensReview() {
        var saved: WeeklyReviewSettings? = null
        var openedId: String? = null
        val api = FakeWeeklyReviewApi(
            onList = { WeeklyReviewList(listOf(sampleSummary("2026-W49"), sampleSummary("2026-W48", "failed"))) },
            onGetSettings = { sampleSettings() },
            onPutSettings = { next, _ ->
                saved = next
                next
            },
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                WeeklyReviewSettingsScreen(
                    api = api,
                    active = true,
                    onBack = {},
                    onOpenReview = { openedId = it },
                    locale = Locale.US,
                    zone = ZoneOffset.ofHours(8),
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("weekly-review-enabled").performClick()
        rule.waitForIdle()
        assertEquals(false, saved?.enabled)

        rule.onNode(hasScrollAction()).performScrollToNode(hasTestTag("weekly-review-row-2026-W49"))
        rule.waitForIdle()
        rule.onNodeWithTag("weekly-review-row-2026-W49").performClick()
        rule.waitForIdle()
        assertEquals("2026-W49", openedId)
    }

    @Test
    fun deepLinkRouteOpensPresenterForTargetReviewId() {
        val parsed = HubLinks.parse("persona://open?route=%2Freviews%2F2026-W49", emptyList()) as HubLinks.Result.Page
        val route = (parsed.page as HubPage.Screen).key as WeeklyReviewRoute
        var requestedId: String? = null
        val api = FakeWeeklyReviewApi(
            onGet = { id, _ ->
                requestedId = id
                sampleReadyReview().copy(id = id)
            },
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                WeeklyReviewPresenterScreen(
                    reviewId = route.reviewId,
                    api = api,
                    active = true,
                    onClose = {},
                    locale = Locale.US,
                    zone = ZoneOffset.ofHours(8),
                )
            }
        }
        rule.waitForIdle()
        assertEquals("2026-W49", requestedId)
        rule.onNodeWithText("The week in numbers").assertIsDisplayed()
    }

    @Test
    fun callMeNowAutomaticallyPollsUntilCallEnds() {
        val booked = sampleReadyReview(
            meeting = WeeklyReviewMeeting(
                rawState = "booked",
                slots = listOf("2026-12-06T10:00:00+08:00"),
                at = "2026-12-05T10:00:00+08:00",
                todoId = "todo_booked",
                minutes = 30,
            ),
        )
        var reads = 0
        val api = FakeWeeklyReviewApi(
            onGet = { _, _ ->
                reads++
                if (reads == 1) booked
                else booked.copy(meeting = booked.meeting!!.copy(rawCall = "missed"))
            },
            onPick = { _, _, _ ->
                booked.copy(meeting = booked.meeting!!.copy(rawCall = "ringing"))
            },
        )
        val model = WeeklyReviewPresenterModel(api, callPollMs = 50L)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                val state by model.state.collectAsStateWithLifecycle()
                val scope = androidx.compose.runtime.rememberCoroutineScope()
                val isCalling = state.review?.id == "2026-W49" &&
                    (state.review?.meeting?.call == WeeklyReviewMeetingCall.Ringing ||
                        state.review?.meeting?.call == WeeklyReviewMeetingCall.Answered)
                androidx.compose.runtime.LaunchedEffect(Unit) {
                    model.follow("2026-W49", pollPreparing = true)
                }
                androidx.compose.runtime.LaunchedEffect(isCalling) {
                    if (isCalling) model.pollCall("2026-W49")
                }
                WeeklyReviewPresenterContent(
                    state = state,
                    active = true,
                    onClose = {},
                    onRetry = {},
                    onTryAgain = {},
                    onPickMeeting = { pick, key -> scope.launch { model.pickMeeting(pick, key) } },
                    onChangingSlot = model::setChangingSlot,
                    locale = Locale.US,
                    zone = ZoneOffset.ofHours(8),
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("weekly-review-call-now").performClick()
        rule.waitUntil(timeoutMillis = 3_000L) {
            reads >= 2 && model.state.value.review?.meeting?.call == WeeklyReviewMeetingCall.Missed
        }
        rule.waitForIdle()
        assertEquals(WeeklyReviewMeetingCall.Missed, model.state.value.review?.meeting?.call)
    }

    @Test
    fun inactiveModuleRendersReadOnlyHistoryWithoutSettingsOrMeetingControls() {
        var openedId: String? = null
        val api = FakeWeeklyReviewApi(
            onList = { WeeklyReviewList(listOf(sampleSummary("2026-W49"))) },
            onGetSettings = { error("settings must not be fetched when inactive") },
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true) {
                WeeklyReviewSettingsScreen(
                    api = api,
                    active = false,
                    onBack = {},
                    onOpenReview = { openedId = it },
                    locale = Locale.US,
                    zone = ZoneOffset.ofHours(8),
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("weekly-review-enabled").assertDoesNotExist()
        rule.onNodeWithTag("weekly-review-start").assertDoesNotExist()
        rule.onNodeWithTag("weekly-review-row-2026-W49").assertIsDisplayed().performClick()
        assertEquals("2026-W49", openedId)
    }
}
