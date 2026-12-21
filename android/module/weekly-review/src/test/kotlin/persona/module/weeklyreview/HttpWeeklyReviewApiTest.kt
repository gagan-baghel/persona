package persona.module.weeklyreview

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.test.runTest
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import persona.core.hub.HubFailure
import persona.core.hub.ManagerHeader

class HttpWeeklyReviewApiTest {
    private lateinit var server: MockWebServer
    private lateinit var api: HttpWeeklyReviewApi

    @Before
    fun setUp() {
        server = MockWebServer()
        server.start()
        api = HttpWeeklyReviewApi(
            baseUrl = server.url("/").toString(),
            token = "tok_test",
            client = OkHttpClient(),
        )
    }

    @After
    fun tearDown() {
        server.shutdown()
    }

    @Test
    fun listReviewsDecodesListAndForwardsNonDefaultManagerHeader() = runTest {
        server.enqueue(
            MockResponse().setBody(
                """
                {
                  "reviews": [
                    {
                      "id": "2026-W49",
                      "state": "ready",
                      "from": "2026-11-28T00:00:00+08:00",
                      "to": "2026-12-04T17:00:00+08:00",
                      "version": 2,
                      "title": "Week 49 review",
                      "updated_at": "2026-12-04T17:00:02+08:00"
                    }
                  ]
                }
                """.trimIndent(),
            ),
        )
        server.enqueue(MockResponse().setBody("""{"reviews":[]}"""))

        val defaultList = api.listReviews()
        assertEquals(1, defaultList.reviews.size)
        assertEquals("2026-W49", defaultList.reviews[0].id)
        assertEquals(WeeklyReviewState.Ready, defaultList.reviews[0].state)

        val firstReq = server.takeRequest()
        assertEquals("GET", firstReq.method)
        assertEquals("/api/v1/weekly-reviews", firstReq.path)
        assertEquals("Bearer tok_test", firstReq.getHeader("Authorization"))
        assertNull(firstReq.getHeader(ManagerHeader))

        val scopedList = api.listReviews(manager = "work")
        assertTrue(scopedList.reviews.isEmpty())
        val secondReq = server.takeRequest()
        assertEquals("/api/v1/weekly-reviews", secondReq.path)
        assertEquals("work", secondReq.getHeader(ManagerHeader))
    }

    @Test
    fun getReviewDecodesAllPageKindsMeetingAndUnknownEnumSafely() = runTest {
        server.enqueue(
            MockResponse().setBody(
                """
                {
                  "id": "2026-W49",
                  "state": "ready",
                  "from": "2026-11-28T00:00:00+08:00",
                  "to": "2026-12-04T17:00:00+08:00",
                  "version": 2,
                  "title": "Week 49 review",
                  "updated_at": "2026-12-04T17:00:02+08:00",
                  "pages": [
                    {
                      "kind": "summary",
                      "title": "The week in numbers",
                      "lead": "12 to-dos done, 8 new.",
                      "measures": [{"label": "Done", "value": 12, "unit": "todos"}]
                    },
                    {
                      "kind": "future_kind",
                      "title": "Future slide",
                      "items": [{"text": "Still shown", "detail": "Fallback"}],
                      "more": 2
                    }
                  ],
                  "sources": [
                    {"source": "todos", "used": true, "count": 20},
                    {"source": "future_source", "used": false, "note": "Off"}
                  ],
                  "meeting": {
                    "state": "offered",
                    "slots": ["2026-12-05T10:00:00+08:00"],
                    "minutes": 30
                  }
                }
                """.trimIndent(),
            ),
        )

        val review = api.getReview("2026-W49", manager = "ops")
        assertEquals("2026-W49", review.id)
        assertEquals(WeeklyReviewState.Ready, review.state)
        assertEquals(2, review.pages.size)
        assertEquals(WeeklyReviewPageKind.Summary, review.pages[0].kind)
        assertEquals(WeeklyReviewUnit.Todos, review.pages[0].measures[0].unit)
        assertEquals(WeeklyReviewPageKind.Unknown, review.pages[1].kind)
        assertEquals(2, review.pages[1].more)
        assertEquals(WeeklyReviewSource.Unknown, review.sources[1].source)
        assertEquals(WeeklyReviewMeetingState.Offered, review.meeting?.state)
        assertEquals(listOf("2026-12-05T10:00:00+08:00"), review.meeting?.slots)

        val req = server.takeRequest()
        assertEquals("GET", req.method)
        assertEquals("/api/v1/weekly-reviews/2026-W49", req.path)
        assertEquals("ops", req.getHeader(ManagerHeader))
    }

    @Test
    fun startReviewPostsAndDecodesPreparingResponse() = runTest {
        server.enqueue(
            MockResponse().setResponseCode(202).setBody(
                """
                {
                  "id": "2026-W49",
                  "state": "preparing",
                  "from": "2026-11-28T00:00:00+08:00",
                  "to": "2026-12-04T17:00:00+08:00",
                  "version": 1,
                  "title": "Week 49 review",
                  "updated_at": "2026-12-04T17:00:00+08:00"
                }
                """.trimIndent(),
            ),
        )

        val review = api.startReview(manager = "work")
        assertEquals(WeeklyReviewState.Preparing, review.state)
        val req = server.takeRequest()
        assertEquals("POST", req.method)
        assertEquals("/api/v1/weekly-reviews", req.path)
        assertEquals("work", req.getHeader(ManagerHeader))
    }

    @Test
    fun pickMeetingPostsPayloadAndOmitsNullAtForDocument() = runTest {
        server.enqueue(
            MockResponse().setBody(
                """
                {
                  "id": "2026-W49",
                  "state": "ready",
                  "from": "2026-11-28T00:00:00+08:00",
                  "to": "2026-12-04T17:00:00+08:00",
                  "version": 2,
                  "title": "Week 49 review",
                  "updated_at": "2026-12-04T17:00:02+08:00",
                  "meeting": {
                    "state": "booked",
                    "at": "2026-12-05T10:00:00+08:00",
                    "todo_id": "todo_1",
                    "minutes": 30
                  }
                }
                """.trimIndent(),
            ),
        )
        server.enqueue(
            MockResponse().setBody(
                """
                {
                  "id": "2026-W49",
                  "state": "ready",
                  "from": "2026-11-28T00:00:00+08:00",
                  "to": "2026-12-04T17:00:00+08:00",
                  "version": 2,
                  "title": "Week 49 review",
                  "updated_at": "2026-12-04T17:00:02+08:00",
                  "meeting": {"state": "document", "minutes": 30}
                }
                """.trimIndent(),
            ),
        )

        val booked = api.pickMeeting("2026-W49", WeeklyReviewMeetingPick.slot("2026-12-05T10:00:00+08:00"))
        assertEquals(WeeklyReviewMeetingState.Booked, booked.meeting?.state)
        val slotReq = server.takeRequest()
        assertEquals("POST", slotReq.method)
        assertEquals("/api/v1/weekly-reviews/2026-W49/meeting", slotReq.path)
        val slotBody = slotReq.body.readUtf8()
        assertTrue(slotBody.contains(""""choice":"slot""""))
        assertTrue(slotBody.contains(""""at":"2026-12-05T10:00:00+08:00""""))

        val doc = api.pickMeeting("2026-W49", WeeklyReviewMeetingPick.document(), manager = "work")
        assertEquals(WeeklyReviewMeetingState.Document, doc.meeting?.state)
        val docReq = server.takeRequest()
        assertEquals("work", docReq.getHeader(ManagerHeader))
        val docBody = docReq.body.readUtf8()
        assertEquals("""{"choice":"document"}""", docBody)
    }

    @Test
    fun settingsGetAndPutRespectOptionalCallField() = runTest {
        server.enqueue(
            MockResponse().setBody(
                """
                {
                  "enabled": false,
                  "weekday": 5,
                  "time": "17:00",
                  "sources": {
                    "todos": true,
                    "assistant": true,
                    "conversations": true,
                    "agents": true,
                    "chats": false,
                    "knowledge": true
                  }
                }
                """.trimIndent(),
            ),
        )
        server.enqueue(
            MockResponse().setBody(
                """
                {
                  "enabled": true,
                  "weekday": 5,
                  "time": "18:30",
                  "call": "notify",
                  "sources": {
                    "todos": true,
                    "assistant": true,
                    "conversations": true,
                    "agents": true,
                    "chats": false,
                    "knowledge": true
                  }
                }
                """.trimIndent(),
            ),
        )

        val loaded = api.getSettings()
        assertFalse(loaded.enabled)
        assertEquals(5, loaded.weekday)
        assertEquals("17:00", loaded.time)
        assertNull(loaded.callMode)
        assertFalse(loaded.sources.chats)
        assertEquals("/api/v1/weekly-review/settings", server.takeRequest().path)

        val saved = api.putSettings(loaded.copy(enabled = true, time = "18:30"), manager = "work")
        assertTrue(saved.enabled)
        assertEquals(WeeklyReviewCallMode.Notify, saved.callMode)

        val putReq = server.takeRequest()
        assertEquals("PUT", putReq.method)
        assertEquals("/api/v1/weekly-review/settings", putReq.path)
        assertEquals("work", putReq.getHeader(ManagerHeader))
        val putBody = putReq.body.readUtf8()
        assertFalse("Older hub settings without call must not send null call", putBody.contains(""""call""""))
    }

    @Test
    fun rejectsUnsafeReviewIdsAndPropagatesHttpErrorsAndCancellation() = runTest {
        var rejected = false
        try {
            api.getReview("../secret")
        } catch (_: IllegalArgumentException) {
            rejected = true
        }
        assertTrue(rejected)

        server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"slot taken"}"""))
        var conflictStatus: Int? = null
        try {
            api.pickMeeting("2026-W49", WeeklyReviewMeetingPick.slot("2026-12-05T10:00:00+08:00"))
        } catch (error: HubFailure) {
            conflictStatus = error.status
        }
        assertEquals(409, conflictStatus)

        val staleApi = HttpWeeklyReviewApi(
            baseUrl = server.url("/").toString(),
            token = "tok_test",
            client = OkHttpClient(),
            isCurrent = { false },
        )
        var cancelled = false
        try {
            staleApi.listReviews()
        } catch (_: CancellationException) {
            cancelled = true
        }
        assertTrue(cancelled)
    }
}
