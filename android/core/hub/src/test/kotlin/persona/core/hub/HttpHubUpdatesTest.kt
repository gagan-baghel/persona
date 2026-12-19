package persona.core.hub

import persona.core.contracts.api.HubUpdateActionUnsupportedException
import persona.core.contracts.api.HubUpdatesUnsupported
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.ResponseBody.Companion.toResponseBody
import okhttp3.mockwebserver.MockResponse
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer
import org.junit.Assert.*
import org.junit.Test

class HttpHubUpdatesTest {
    // Like the pairing's connection: a status that is not 2xx is thrown as the hub's error before the client sees it.
    private fun withHub(block: suspend (MockWebServer, HttpHubUpdates) -> Unit): Unit = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            block(server, HttpHubUpdates({ path, method, body ->
                val response = http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
                if (!response.isSuccessful) throw response.use { HubFailure.from(it) }
                response
            }))
        }
    }

    // What the hub's updateView sends (server/internal/hub/selfupdate.go), plus a key this app does not know.
    private val waiting = """{"version":"1.42.0","build":420,"channel":"release","can_update":true,
        "latest":{"version":"1.43.0","build":431,"released":"2026-11-04T08:00:00Z","notes":"更快的同步","newer":true,"bad":false,
          "held":"这一版的代码不含 hub 部署时的提交"},
        "state":"waiting_idle","busy":[{"machine_id":"m1","machine":"工作站","session_id":"s1","title":"重构登录"}],
        "auto":true,"auto_notice":false,"last_check":"2026-11-04T09:00:00Z","confirmed":true,"future":{"x":1}}"""

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test fun slowCheckReadsTheBlockedResultWithoutPostingAgain() = runTest {
        val id = "a".repeat(32)
        val pending = """{"check_id":"$id","check_stage":"downloading","candidate_version":"v2"}"""
        val preflight = """{"check_id":"$id","check_stage":"preflight","candidate_version":"v2"}"""
        val blocked = """{"state":"available","can_update":false,"why_not":"Update requires attention",
            "error":"Update requires attention","upgrade":{"epoch":"${"b".repeat(32)}","revision":3,"risk":"hard_block"}}"""
        val paths = mutableListOf<String>()
        val replies = List(17) { pending } + preflight + blocked
        val api = checkFixture(paths, *replies.toTypedArray())
        val check = async { api.check() }
        runCurrent()
        assertFalse(check.isCompleted)
        advanceTimeBy(36_001)
        val result = check.await()
        assertTrue(result.isHardBlocked)
        assertEquals("Update requires attention", result.error)
        assertEquals(
            listOf("POST /api/v1/hub/update/check?async=1") + List(18) { "GET /api/v1/hub/update/check/$id" },
            paths,
        )
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test fun leavingThePageStopsPolling() = runTest {
        val id = "a".repeat(32)
        val paths = mutableListOf<String>()
        val api = checkFixture(paths, """{"check_id":"$id","check_stage":"downloading"}""")
        val check = async { api.check() }
        runCurrent()
        check.cancelAndJoin()
        advanceTimeBy(30_000)
        assertEquals(listOf("POST /api/v1/hub/update/check?async=1"), paths)
    }

    private fun checkFixture(paths: MutableList<String>, vararg bodies: String): HttpHubUpdates {
        val replies = bodies.iterator()
        return HttpHubUpdates { path, method, _ ->
            paths += "$method $path"
            val body = replies.next()
            okhttp3.Response.Builder()
                .request(Request.Builder().url("https://example.com").build())
                .protocol(okhttp3.Protocol.HTTP_1_1)
                .code(if ("check_id" in body) 202 else 200)
                .message("Fixture")
                .body(body.toResponseBody())
                .build()
        }
    }

    @Test fun readsTheStatusAndToleratesWhatItDoesNotKnow() = withHub { server, api ->
        server.enqueue(MockResponse().setBody(waiting))
        val s = api.status()
        val request = server.takeRequest()
        assertEquals("GET", (request.method).zhAny())
        assertEquals("/api/v1/hub/update", (request.path).zhAny())
        assertEquals("1.42.0", (s.version).zhAny())
        assertEquals(420L, s.build)
        assertTrue(s.canUpdate && s.auto && !s.autoNotice)
        assertEquals("waiting_idle", (s.state).zhAny())
        assertTrue(s.working)
        assertEquals("1.43.0", (s.latest?.version).zhAny())
        assertEquals(431L, s.latest?.build)
        assertTrue(s.latest!!.newer)
        assertEquals("这一版的代码不含 hub 部署时的提交", (s.latest?.held).zhAny())
        assertEquals("工作站", (s.busy.single().machine).zhAny())
        assertEquals("s1", (s.busy.single().sessionId).zhAny())
        assertEquals("2026-11-04T09:00:00Z", (s.lastCheck).zhAny())
    }

    @Test fun aDockerHubSaysItsImageAndOldFieldsMayBeMissing() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"version":"1.40.0","channel":"docker","can_update":false,"why_not":"Docker 部署",
            "latest":{"version":"1.41.0","build":0,"newer":true,"bad":false},"state":"available","busy":null,
            "image":{"name":"ghcr.io/example/persona","tag":"1.40.0","pinned":true}}"""))
        val s = api.status()
        assertEquals("docker", (s.channel).zhAny())
        assertEquals("Docker 部署", (s.whyNot).zhAny())
        assertEquals(emptyList<Any>(), (s.busy).zhAny())
        assertTrue(s.confirmed) // absent: the hub has nothing to confirm
        assertEquals("ghcr.io/example/persona", (s.image?.name).zhAny())
        assertTrue(s.image!!.pinned)
    }

    @Test fun aHubFromBeforeUpdatesInTheAppIsUnsupported() = withHub { server, api ->
        server.enqueue(MockResponse().setResponseCode(404).setBody("404 page not found\n"))
        assertThrows(HubUpdatesUnsupported::class.java) { runBlocking { api.status() } }
    }

    @Test fun checksStartsAndChangesTheSettings() = withHub { server, api ->
        repeat(6) { server.enqueue(MockResponse().setBody(waiting)) }
        api.check()
        server.takeRequest().let { assertEquals("POST /api/v1/hub/update/check?async=1 {}", ("${it.method} ${it.path} ${it.body.readUtf8()}").zhAny()) }
        api.start(now = false)
        server.takeRequest().let { assertEquals("POST /api/v1/hub/update {}", ("${it.method} ${it.path} ${it.body.readUtf8()}").zhAny()) }
        api.start(now = true)
        server.takeRequest().let { assertEquals("""POST /api/v1/hub/update {"now":true}""", ("${it.method} ${it.path} ${it.body.readUtf8()}").zhAny()) }
        api.settings(auto = false)
        server.takeRequest().let { assertEquals("""PUT /api/v1/hub/update/settings {"auto":false}""", ("${it.method} ${it.path} ${it.body.readUtf8()}").zhAny()) }
        api.settings(noticeSeen = true)
        server.takeRequest().let { assertEquals("""PUT /api/v1/hub/update/settings {"auto_notice_seen":true}""", ("${it.method} ${it.path} ${it.body.readUtf8()}").zhAny()) }
        api.settings(hideUpdateNotice = true)
        server.takeRequest().let { assertEquals("""PUT /api/v1/hub/update/settings {"hide_update_notice":true}""", ("${it.method} ${it.path} ${it.body.readUtf8()}").zhAny()) }
    }

    @Test fun aRefusalCarriesTheHubsWords() = withHub { server, api ->
        server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"正在更新"}"""))
        val failure = assertThrows(HubFailure::class.java) { runBlocking { api.start(now = false) } }
        assertEquals(409, failure.status)
        assertEquals("正在更新", (failure.message).zhAny())
    }

    @Test fun startSendsConfirmClientCompatAndDecodesStructured409Conflicts() = withHub { server, api ->
        val warning409 = """{
            "version":"0.17.0","build":170,"channel":"release","can_update":true,"state":"available","auto":false,
            "latest":{"version":"0.18.0","build":180,"newer":true},
            "confirm_client_compat":"confirm-token-abc",
            "upgrade":{
                "epoch":"11111111111111111111111111111111","revision":2,
                "candidate_id":"22222222222222222222222222222222",
                "risk":"client_compat_warning",
                "newly_incompatible_count":1,
                "affected_clients":[{"name":"Pixel","platform":"android","version":"0.16.0","online":true,"previously_incompatible":false,"collapsed":false}]
            }
        }"""
        server.enqueue(MockResponse().setResponseCode(409).setBody(warning409))
        val conflict = assertThrows(persona.core.contracts.api.HubUpdateConflictException::class.java) {
            runBlocking { api.start(now = false) }
        }
        assertTrue(conflict.status.isClientCompatWarning)
        assertEquals("confirm-token-abc", conflict.status.confirmClientCompat)
        assertEquals("Pixel", conflict.status.upgrade?.affectedClients?.single()?.name)
        assertEquals("POST /api/v1/hub/update {}", server.takeRequest().let { "${it.method} ${it.path} ${it.body.readUtf8()}" })

        server.enqueue(MockResponse().setBody(waiting))
        api.start(now = true, confirmClientCompat = "confirm-token-abc")
        assertEquals(
            """POST /api/v1/hub/update {"now":true,"confirm_client_compat":"confirm-token-abc"}""",
            server.takeRequest().let { "${it.method} ${it.path} ${it.body.readUtf8()}" },
        )

        val hardBlock409 = """{
            "version":"0.17.0","build":170,"channel":"release","can_update":false,"state":"available",
            "error":"Database migration check failed",
            "upgrade":{"epoch":"11111111111111111111111111111111","revision":3,"risk":"hard_block"}
        }"""
        server.enqueue(MockResponse().setResponseCode(409).setBody(hardBlock409))
        val blocked = assertThrows(persona.core.contracts.api.HubUpdateConflictException::class.java) {
            runBlocking { api.start(now = false, confirmClientCompat = "confirm-token-abc") }
        }
        assertTrue(blocked.status.isHardBlocked)
        assertNull(blocked.status.confirmClientCompat)
    }

    @Test fun readsTheHistory() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"history":[
            {"from_version":"1.41.0","to_version":"1.42.0","to_build":420,"started":"2026-11-03T10:00:00Z","ended":"2026-11-03T10:02:00Z","result":"updated","auto":true},
            {"from_version":"1.40.0","to_version":"1.41.0","to_build":410,"result":"rolled_back","reason":"新版本没起来","auto":false}]}"""))
        val history = api.history()
        assertEquals("/api/v1/hub/update/history", (server.takeRequest().path).zhAny())
        assertEquals(listOf("updated", "rolled_back"), (history.map { it.result }).zhAny())
        assertEquals(420L, history[0].toBuild)
        assertTrue(history[0].auto)
        assertEquals("新版本没起来", (history[1].reason).zhAny())
        server.enqueue(MockResponse().setBody("""{"history":null}"""))
        assertEquals(emptyList<Any>(), (api.history()).zhAny())
    }

    @Test fun aBodyItCannotReadIsTheProtocols() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("<html>"))
        val failure = assertThrows(HubFailure::class.java) { runBlocking { api.status() } }
        assertEquals(HubError.Protocol, failure.kind)
    }

    @Test fun switchesUpdateSourcePreviewsAndCancelsInProgressUpdate() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"version":"1.42.0","build":420,"channel":"release","source":"beta","can_update":true,"supports_preview":true,"state":"idle"}"""))
        val switched = api.settings(source = "beta")
        assertEquals(
            """PUT /api/v1/hub/update/settings {"source":"beta"}""",
            server.takeRequest().let { "${it.method} ${it.path} ${it.body.readUtf8()}" },
        )
        assertEquals("beta", switched.effectiveSource)
        assertTrue(switched.supportsPreview)

        server.enqueue(MockResponse().setBody("""{"version":"1.42.0","build":420,"channel":"release","source":"beta","can_update":true,"supports_preview":true,"state":"available"}"""))
        api.check(preview = true)
        assertEquals(
            """POST /api/v1/hub/update/check?async=1 {"preview":true}""",
            server.takeRequest().let { "${it.method} ${it.path} ${it.body.readUtf8()}" },
        )

        server.enqueue(MockResponse().setBody("""{"version":"1.42.0","build":420,"channel":"release","source":"web-dev","can_update":true,"can_cancel":true,"cancelling":true,"state":"building"}"""))
        val cancelled = api.cancel()
        assertEquals(
            "POST /api/v1/hub/update/cancel {}",
            server.takeRequest().let { "${it.method} ${it.path} ${it.body.readUtf8()}" },
        )
        assertTrue(cancelled.canCancel)
        assertTrue(cancelled.cancelling)
    }

    @Test fun olderHubUnsupportedStatusesMapToActionUnsupportedAnd409PassesThrough() = withHub { server, api ->
        for (code in listOf(404, 405, 501)) {
            server.enqueue(MockResponse().setResponseCode(code).setBody("unsupported"))
            assertThrows("settings HTTP $code", HubUpdateActionUnsupportedException::class.java) {
                runBlocking { api.settings(source = "beta") }
            }
            server.takeRequest()

            server.enqueue(MockResponse().setResponseCode(code).setBody("unsupported"))
            assertThrows("cancel HTTP $code", HubUpdateActionUnsupportedException::class.java) {
                runBlocking { api.cancel() }
            }
            server.takeRequest()
        }

        server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"Cannot cancel right now"}"""))
        val conflict = assertThrows(HubFailure::class.java) { runBlocking { api.cancel() } }
        assertEquals(409, conflict.status)
        assertEquals("Cannot cancel right now", conflict.message)
    }

    @Test fun readsChangelogAndSettingsAndUpdatesAutoPopupPreference() = withHub { server, api ->
        server.enqueue(
            MockResponse().setBody(
                """{
                    "head_sha":"abc123","since_sha":"old456","locale":"ja",
                    "has_user_facing_changes":true,"summary_status":"cached",
                    "summary_pending":false,"truncated":false,"auto_popup_enabled":true,
                    "highlights":[{"title":"Faster sync","description":"Less battery use."}],
                    "changes":[{"kind":"performance","title":"Trim polling","pr_number":42,"pr_url":"https://github.com/nwverse/persona/pull/42"}]
                }""",
            ),
        )
        val changelog = api.changelog(since = "old456", lang = "ja-JP")!!
        val req = server.takeRequest()
        assertEquals("GET", req.method)
        assertEquals("/api/v1/hub/changelog?since=old456&lang=ja-JP", req.path)
        assertEquals("abc123", changelog.headSha)
        assertEquals(1, changelog.cachedHighlights.size)
        assertEquals(42, changelog.changes.single().prNumber)

        server.enqueue(MockResponse().setBody("""{"head_sha":"abc123","summary_status":"empty"}"""))
        api.changelog(since = null, lang = "en")
        assertEquals("/api/v1/hub/changelog?lang=en", server.takeRequest().path)

        server.enqueue(MockResponse().setBody("""{"auto_popup_enabled":true}"""))
        val pref = api.changelogSettings()!!
        assertEquals("GET /api/v1/hub/changelog/settings", server.takeRequest().let { "${it.method} ${it.path}" })
        assertTrue(pref.autoPopupEnabled)

        server.enqueue(MockResponse().setBody("""{"auto_popup_enabled":false}"""))
        val saved = api.setChangelogAutoPopup(false)
        assertEquals(
            """PUT /api/v1/hub/changelog/settings {"auto_popup_enabled":false}""",
            server.takeRequest().let { "${it.method} ${it.path} ${it.body.readUtf8()}" },
        )
        assertFalse(saved.autoPopupEnabled)
    }

    @Test fun changelogEndpointsDegradeGracefullyOnOlderHubsAndSurfaceServerErrors() = withHub { server, api ->
        for (code in listOf(404, 405, 501)) {
            server.enqueue(MockResponse().setResponseCode(code).setBody("unsupported"))
            assertNull("changelog HTTP $code", api.changelog(lang = "en"))
            server.takeRequest()

            server.enqueue(MockResponse().setResponseCode(code).setBody("unsupported"))
            assertNull("changelogSettings HTTP $code", api.changelogSettings())
            server.takeRequest()

            server.enqueue(MockResponse().setResponseCode(code).setBody("unsupported"))
            assertThrows("setChangelogAutoPopup HTTP $code", HubUpdateActionUnsupportedException::class.java) {
                runBlocking { api.setChangelogAutoPopup(false) }
            }
            server.takeRequest()
        }

        server.enqueue(MockResponse().setResponseCode(503).setBody("""{"error":"hub settings unavailable"}"""))
        val failure = assertThrows(HubFailure::class.java) { runBlocking { api.changelogSettings() } }
        assertEquals(503, failure.status)
    }
}
