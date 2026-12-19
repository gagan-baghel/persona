package persona.module.weeklyreview

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.moduleapi.ModuleRegistry
import java.io.IOException

class WeeklyReviewModelsTest {
    @Test
    fun presenterPollsPreparingUntilReadyAndStops() = runTest {
        var calls = 0
        val fake = FakeWeeklyReviewApi(
            onGet = { _, _ ->
                calls++
                if (calls < 3) samplePreparingReview() else sampleReadyReview()
            },
        )
        val model = WeeklyReviewPresenterModel(fake, preparingPollMs = 10L)
        model.follow("2026-W49", pollPreparing = true)

        assertEquals(3, calls)
        assertEquals(WeeklyReviewState.Ready, model.state.value.review?.state)
        assertFalse(model.state.value.loading)
        assertNull(model.state.value.loadError)
    }

    @Test
    fun presenterDoesNotPollWhenModuleIsInactive() = runTest {
        var calls = 0
        val fake = FakeWeeklyReviewApi(
            onGet = { _, _ ->
                calls++
                samplePreparingReview()
            },
        )
        val model = WeeklyReviewPresenterModel(fake, preparingPollMs = 10L)
        model.follow("2026-W49", pollPreparing = false)

        assertEquals(1, calls)
        assertEquals(WeeklyReviewState.Preparing, model.state.value.review?.state)
    }

    @Test
    fun pickMeetingUpdatesBookedStateAndRecoversFromStaleSlotFailure() = runTest {
        var refreshCalls = 0
        val refreshedSlots = listOf("2026-12-06T10:00:00+08:00")
        var failNext = true
        val fake = FakeWeeklyReviewApi(
            onGet = { _, _ ->
                refreshCalls++
                if (refreshCalls == 1) sampleReadyReview()
                else sampleReadyReview(slots = refreshedSlots)
            },
            onPick = { _, pick, _ ->
                if (failNext) {
                    failNext = false
                    throw IOException("slot taken")
                }
                sampleReadyReview().copy(
                    meeting = WeeklyReviewMeeting(
                        rawState = WeeklyReviewMeetingState.Booked.wire,
                        slots = refreshedSlots,
                        at = pick.at,
                        todoId = "todo_123",
                        minutes = 30,
                    ),
                )
            },
        )
        val model = WeeklyReviewPresenterModel(fake)
        model.follow("2026-W49", pollPreparing = true)

        // First attempt fails (409 stale slot) -> sets pickError and reloads fresh slots.
        model.pickMeeting(WeeklyReviewMeetingPick.slot("2026-12-05T10:00:00+08:00"), "2026-12-05T10:00:00+08:00")
        assertEquals("slot taken", model.state.value.pickError)
        assertEquals(2, refreshCalls)
        assertEquals(refreshedSlots, model.state.value.review?.meeting?.slots)

        // Second attempt with fresh slot succeeds -> booked.
        model.pickMeeting(WeeklyReviewMeetingPick.slot(refreshedSlots[0]), refreshedSlots[0])
        assertNull(model.state.value.pickError)
        assertEquals(WeeklyReviewMeetingState.Booked, model.state.value.review?.meeting?.state)
        assertEquals(refreshedSlots[0], model.state.value.review?.meeting?.at)
    }

    @Test
    fun settingsModelLoadsActiveVsInactiveAndRollsBackFailedSave() = runTest {
        var settingsReads = 0
        var failPut = true
        val initial = sampleSettings()
        val fake = FakeWeeklyReviewApi(
            onList = { WeeklyReviewList(listOf(sampleSummary())) },
            onGetSettings = {
                settingsReads++
                initial
            },
            onPutSettings = { next, _ ->
                if (failPut) {
                    failPut = false
                    throw IOException("read-only device")
                }
                next
            },
            onStart = { samplePreparingReview() },
        )

        // Inactive: reads only history list, never settings.
        val inactiveModel = WeeklyReviewSettingsModel(fake)
        inactiveModel.load(active = false)
        assertEquals(0, settingsReads)
        assertNull(inactiveModel.state.value.settings)
        assertEquals(1, inactiveModel.state.value.reviews?.size)

        // Active: reads settings + list, rolls back failed save, succeeds on retry.
        val activeModel = WeeklyReviewSettingsModel(fake)
        activeModel.load(active = true)
        assertEquals(1, settingsReads)
        assertNotNull(activeModel.state.value.settings)

        activeModel.save(initial.copy(enabled = false))
        assertTrue(activeModel.state.value.settings!!.enabled)
        assertEquals("read-only device", activeModel.state.value.saveError)

        activeModel.save(initial.copy(enabled = false, weekday = 1))
        assertFalse(activeModel.state.value.settings!!.enabled)
        assertEquals(1, activeModel.state.value.settings!!.weekday)
        assertNull(activeModel.state.value.saveError)

        val startedId = activeModel.startReview()
        assertEquals("2026-W49", startedId)
    }

    @Test
    fun moduleRegistrationFollowsFeatureFlagKeepsHistoryAndManagerResolution() {
        val registry = ModuleRegistry(listOf(WeeklyReviewModule))
        assertEquals("module.weekly-review", WeeklyReviewModule.feature)
        assertTrue(WeeklyReviewModule.keepsHistory)
        assertEquals(1, registry.settingsPages(emptySet()).size)
        assertEquals(1, registry.settingsPages(setOf("modules", "module.weekly-review")).size)
        assertTrue(registry.settingsPages(setOf("modules")).isEmpty())
        assertTrue(registry.active(setOf("modules")).isEmpty())
        assertEquals(listOf(WeeklyReviewModule), registry.pageModules(setOf("modules")))

        val defaultChoice = AssistantManagerChoice.Choice(hubId = "h1", manager = null, defaultId = "assistant")
        val workChoice = AssistantManagerChoice.Choice(hubId = "h1", manager = "work", defaultId = "assistant")
        assertNull(resolveManagerHeader(null, defaultChoice))
        assertNull(resolveManagerHeader("assistant", defaultChoice))
        assertEquals("work", resolveManagerHeader(null, workChoice))
        assertEquals("ops", resolveManagerHeader("ops", workChoice))
    }

    @Test
    fun callMeNowTriggersPollCallSurvivingTransientErrorUntilEnded() = runTest {
        val booked = sampleReadyReview(
            meeting = WeeklyReviewMeeting(
                rawState = "booked",
                slots = listOf("2026-12-06T10:00:00+08:00"),
                at = "2026-12-05T10:00:00+08:00",
                todoId = "todo_123",
                minutes = 30,
                rawCall = null,
            ),
        )
        var polls = 0
        val fake = FakeWeeklyReviewApi(
            onGet = { _, _ ->
                polls++
                when (polls) {
                    1 -> booked
                    2 -> throw IOException("brief disconnect")
                    3 -> booked.copy(meeting = booked.meeting!!.copy(rawCall = "answered"))
                    else -> booked.copy(meeting = booked.meeting!!.copy(rawCall = "ended"))
                }
            },
            onPick = { _, pick, _ ->
                assertEquals("call", pick.choice)
                booked.copy(meeting = booked.meeting!!.copy(rawCall = "ringing"))
            },
        )
        val model = WeeklyReviewPresenterModel(fake, callPollMs = 10L)
        model.follow("2026-W49", pollPreparing = true)
        assertEquals(1, polls)
        assertNull(model.state.value.review?.meeting?.call)

        model.pickMeeting(WeeklyReviewMeetingPick.call(), "call")
        assertEquals(WeeklyReviewMeetingCall.Ringing, model.state.value.review?.meeting?.call)

        model.pollCall("2026-W49")
        assertEquals(4, polls)
        assertEquals(WeeklyReviewMeetingCall.Ended, model.state.value.review?.meeting?.call)
        assertNull(model.state.value.loadError)
    }

    @Test
    fun tryAgainFailureSetsStartErrorWithoutClobberingFailedReview() = runTest {
        val failed = samplePreparingReview().copy(rawState = "failed", problem = "Model unavailable")
        val fake = FakeWeeklyReviewApi(
            onGet = { _, _ -> failed },
            onStart = { throw IOException("rate limited") },
        )
        val model = WeeklyReviewPresenterModel(fake)
        model.follow("2026-W49", pollPreparing = true)
        assertEquals(WeeklyReviewState.Failed, model.state.value.review?.state)

        val started = model.tryAgain()
        assertNull(started)
        assertNull(model.state.value.loadError)
        assertEquals("rate limited", model.state.value.startError)
        assertEquals(WeeklyReviewState.Failed, model.state.value.review?.state)
    }

    @Test
    fun settingsLoadPreservesSuccessfulPartOnPartialFailureAndStartUsesStartError() = runTest {
        val fake = FakeWeeklyReviewApi(
            onList = { WeeklyReviewList(listOf(sampleSummary())) },
            onGetSettings = { throw IOException("settings offline") },
            onStart = { throw IOException("cannot start") },
        )
        val model = WeeklyReviewSettingsModel(fake)
        model.load(active = true)
        assertEquals(1, model.state.value.reviews?.size)
        assertNull(model.state.value.settings)
        assertEquals("settings offline", model.state.value.loadError)

        assertNull(model.startReview())
        assertEquals("cannot start", model.state.value.startError)
        assertNull(model.state.value.saveError)
    }
}

internal class FakeWeeklyReviewApi(
    private val onList: suspend (String?) -> WeeklyReviewList = { WeeklyReviewList(listOf(sampleSummary())) },
    private val onGet: suspend (String, String?) -> WeeklyReview = { _, _ -> sampleReadyReview() },
    private val onStart: suspend (String?) -> WeeklyReview = { samplePreparingReview() },
    private val onPick: suspend (String, WeeklyReviewMeetingPick, String?) -> WeeklyReview = { _, pick, _ ->
        sampleReadyReview().copy(
            meeting = WeeklyReviewMeeting(
                rawState = when (pick.choice) {
                    "slot" -> "booked"
                    "document" -> "document"
                    "skip" -> "skipped"
                    else -> "booked"
                },
                slots = listOf("2026-12-05T10:00:00+08:00", "2026-12-06T10:00:00+08:00"),
                at = pick.at ?: "2026-12-05T10:00:00+08:00",
                todoId = "todo_booked",
                minutes = 30,
            ),
        )
    },
    private val onGetSettings: suspend (String?) -> WeeklyReviewSettings = { sampleSettings() },
    private val onPutSettings: suspend (WeeklyReviewSettings, String?) -> WeeklyReviewSettings = { s, _ -> s },
) : WeeklyReviewApi {
    override suspend fun listReviews(manager: String?) = onList(manager)
    override suspend fun getReview(id: String, manager: String?) = onGet(id, manager)
    override suspend fun startReview(manager: String?) = onStart(manager)
    override suspend fun pickMeeting(id: String, pick: WeeklyReviewMeetingPick, manager: String?) =
        onPick(id, pick, manager)
    override suspend fun getSettings(manager: String?) = onGetSettings(manager)
    override suspend fun putSettings(settings: WeeklyReviewSettings, manager: String?) =
        onPutSettings(settings, manager)
}

internal fun sampleSettings() = WeeklyReviewSettings(
    enabled = true,
    weekday = 5,
    time = "17:00",
    sources = WeeklyReviewSettingsSources(
        todos = true,
        assistant = true,
        conversations = true,
        agents = true,
        chats = false,
        knowledge = true,
    ),
    rawCall = WeeklyReviewCallMode.Ring.wire,
)

internal fun sampleSummary(id: String = "2026-W49", state: String = "ready") = WeeklyReviewSummary(
    id = id,
    rawState = state,
    from = "2026-11-28T00:00:00+08:00",
    to = "2026-12-04T17:00:00+08:00",
    version = 2,
    title = if (id == "2026-W49") "Week 49 review" else "Week 48 review",
    updatedAt = "2026-12-04T17:00:02+08:00",
)

internal fun samplePreparingReview() = WeeklyReview(
    id = "2026-W49",
    rawState = "preparing",
    from = "2026-11-28T00:00:00+08:00",
    to = "2026-12-04T17:00:00+08:00",
    version = 1,
    title = "Week 49 review",
    updatedAt = "2026-12-04T17:00:00+08:00",
)

internal fun sampleReadyReview(
    slots: List<String> = listOf("2026-12-05T10:00:00+08:00", "2026-12-06T10:00:00+08:00"),
    meeting: WeeklyReviewMeeting? = WeeklyReviewMeeting(
        rawState = "offered",
        slots = slots,
        minutes = 30,
    ),
) = WeeklyReview(
    id = "2026-W49",
    rawState = "ready",
    from = "2026-11-28T00:00:00+08:00",
    to = "2026-12-04T17:00:00+08:00",
    version = 2,
    title = "Week 49 review",
    updatedAt = "2026-12-04T17:00:02+08:00",
    pages = listOf(
        WeeklyReviewPage(
            rawKind = "summary",
            title = "The week in numbers",
            lead = "12 to-dos done, 8 new.",
            measures = listOf(
                WeeklyReviewMeasure("Done", 12, "todos"),
                WeeklyReviewMeasure("New", 8, "todos"),
                WeeklyReviewMeasure("Messages to Persona", 64, "messages"),
            ),
        ),
        WeeklyReviewPage(
            rawKind = "effort",
            title = "Where the work went",
            lead = "Most time went into Persona mobile and release prep.",
            measures = listOf(
                WeeklyReviewMeasure("example-app", 7, "todos"),
                WeeklyReviewMeasure("example-billing", 3, "todos"),
                WeeklyReviewMeasure("No project", 2, "todos"),
            ),
        ),
        WeeklyReviewPage(
            rawKind = "rhythm",
            title = "When you were active",
            lead = "Most messages came on weekday mornings.",
            days = listOf(
                WeeklyReviewDay("2026-11-28", listOf(0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 5, 2, 0, 0, 1, 2, 0, 0, 0, 0, 0, 1, 0, 0)),
                WeeklyReviewDay("2026-11-29", List(24) { 0 }),
                WeeklyReviewDay("2026-11-30", listOf(0, 0, 0, 0, 0, 0, 0, 0, 1, 4, 6, 3, 1, 0, 2, 3, 2, 1, 0, 0, 0, 0, 0, 0)),
                WeeklyReviewDay("2026-12-01", listOf(0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 3, 4, 0, 0, 1, 2, 1, 0, 0, 0, 0, 0, 0, 0)),
                WeeklyReviewDay("2026-12-02", listOf(0, 0, 0, 0, 0, 0, 0, 0, 2, 5, 4, 2, 0, 1, 3, 2, 0, 0, 0, 0, 1, 0, 0, 0)),
                WeeklyReviewDay("2026-12-03", listOf(0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 2, 1, 0, 0, 2, 4, 3, 1, 0, 0, 0, 0, 0, 0)),
                WeeklyReviewDay("2026-12-04", listOf(0, 0, 0, 0, 0, 0, 0, 0, 1, 4, 5, 3, 1, 0, 2, 1, 1, 0, 0, 0, 0, 0, 0, 0)),
            ),
        ),
        WeeklyReviewPage(
            rawKind = "sources",
            title = "What this review read",
            lead = "Nov 28, 00:00 to Dec 4, 17:00.",
            items = listOf(
                WeeklyReviewItem("To-dos", detail = "20 to-dos"),
                WeeklyReviewItem("What you wrote to Persona", detail = "64 messages"),
                WeeklyReviewItem("Chats and mail", detail = "Switched off in the review's settings"),
            ),
            more = 3,
        ),
    ),
    meeting = meeting,
)
