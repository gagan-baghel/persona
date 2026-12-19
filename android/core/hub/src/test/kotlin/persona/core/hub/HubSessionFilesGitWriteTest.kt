package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.*

class HubSessionFilesGitWriteTest {
    private val client = OkHttpClient()
    private val jsonType = "application/json".toMediaType()
    private val validOid = "0123456789abcdef0123456789abcdef01234567"

    private suspend fun <T> withServer(
        features: () -> Set<String> = { setOf(GIT_WRITE_FEATURE) },
        onTimeout: (String, Long) -> Unit = { _, _ -> },
        block: suspend (MockWebServer, HubSessionFiles) -> T,
    ): T {
        val server = MockWebServer()
        server.start()
        return try {
            val baseUrl = server.url("/").toString().trimEnd('/')
            val api = HubSessionFiles(
                request = { path ->
                    client.newCall(Request.Builder().url("$baseUrl$path").get().build()).execute()
                },
                slow = { path, seconds ->
                    onTimeout("GET $path", seconds)
                    client.newCall(Request.Builder().url("$baseUrl$path").get().build()).execute()
                },
                postFor = { path, body, seconds ->
                    onTimeout("POST $path", seconds)
                    client.newCall(Request.Builder().url("$baseUrl$path").post(body.toRequestBody(jsonType)).build()).execute()
                },
                features = features,
            )
            block(server, api)
        } finally {
            server.shutdown()
        }
    }

    @Test fun routesAndTimeoutsMatchHubGitWriteEndpoints() = runBlocking {
        val timeouts = mutableListOf<Pair<String, Long>>()
        var featureSet = emptySet<String>()
        withServer(
            features = { featureSet },
            onTimeout = { route, sec -> timeouts += route to sec },
        ) { server, api ->
            assertFalse(api.writesGit("m/1"))
            featureSet = setOf(GIT_WRITE_FEATURE)
            assertTrue(api.writesGit("m/1"))

            // 1. GET git/branches
            server.enqueue(MockResponse().setBody("""{"branches":[{"name":"main","current":true,"hash":"abc1234","subject":"init"}],"default":"main"}"""))
            val branches = api.branches("m/1", "/repo/wt 1")
            assertEquals("main", branches.defaultBranch)
            assertEquals(1, branches.branches.size)
            val branchesReq = server.takeRequest()
            assertEquals("GET", branchesReq.method)
            assertEquals("/api/v1/machines/m%2F1/git/branches", branchesReq.requestUrl?.encodedPath)
            assertEquals("/repo/wt 1", branchesReq.requestUrl?.queryParameter("cwd"))

            // 2. GET git/pr
            server.enqueue(MockResponse().setBody("""{"branch":"feat/a","pr":{"number":7,"title":"PR 7","state":"OPEN","base":"main","head":"feat/a","checks":[]}}"""))
            val prAns = api.pullRequest("m/1", "/repo/wt 1")
            assertEquals(7, prAns.pr?.number)
            val prGetReq = server.takeRequest()
            assertEquals("GET", prGetReq.method)
            assertEquals("/api/v1/machines/m%2F1/git/pr", prGetReq.requestUrl?.encodedPath)
            assertEquals(HubSessionFiles.GIT_PR_TIMEOUT_SECONDS, timeouts.last().second)

            // 3. POST git/stage (stage & unstage)
            server.enqueue(MockResponse().setBody("""{"status":{"is_repo":true,"branch":"feat/a","files":[]}}"""))
            val staged = api.stage("m/1", "/repo", listOf("a.kt", "b.kt"), unstage = true)
            assertEquals("feat/a", staged.status?.branch)
            val stageReq = server.takeRequest()
            assertEquals("POST", stageReq.method)
            assertEquals("/api/v1/machines/m%2F1/git/stage", stageReq.requestUrl?.encodedPath)
            val stageJson = JsonCodec.parseToJsonElement(stageReq.body.readUtf8()).jsonObject
            assertEquals("/repo", stageJson["cwd"]?.jsonPrimitive?.contentOrNull)
            assertEquals(listOf("a.kt", "b.kt"), stageJson["paths"]?.jsonArray?.map { it.jsonPrimitive.content })
            assertEquals(true, stageJson["unstage"]?.jsonPrimitive?.booleanOrNull)
            assertEquals(HubSessionFiles.GIT_WRITE_TIMEOUT_SECONDS, timeouts.last().second)

            // 4. POST git/commit (5m server budget -> 310s client timeout)
            server.enqueue(MockResponse().setBody("""{"status":{"is_repo":true,"branch":"feat/a"},"commit":{"hash":"12345678","short":"1234567","subject":"fix"}}"""))
            val committed = api.commit("m/1", "/repo", "fix bug")
            assertEquals("1234567", committed.commit?.short)
            val commitReq = server.takeRequest()
            assertEquals("/api/v1/machines/m%2F1/git/commit", commitReq.requestUrl?.encodedPath)
            assertEquals(HubSessionFiles.GIT_COMMIT_TIMEOUT_SECONDS, timeouts.last().second)

            // 5. POST git/push (3m server budget -> 190s client timeout)
            server.enqueue(MockResponse().setBody("""{"status":{"is_repo":true,"branch":"feat/a"},"output":"ok"}"""))
            val pushed = api.push("m/1", "/repo", setUpstream = true)
            assertEquals("ok", pushed.output)
            val pushReq = server.takeRequest()
            assertEquals("/api/v1/machines/m%2F1/git/push", pushReq.requestUrl?.encodedPath)
            assertEquals(true, JsonCodec.parseToJsonElement(pushReq.body.readUtf8()).jsonObject["set_upstream"]?.jsonPrimitive?.booleanOrNull)
            assertEquals(HubSessionFiles.GIT_PUSH_TIMEOUT_SECONDS, timeouts.last().second)

            // 6. POST git/switch
            server.enqueue(MockResponse().setBody("""{"status":{"is_repo":true,"branch":"feat/b"}}"""))
            val switched = api.switchBranch("m/1", "/repo", "feat/b", create = true, from = "main")
            assertEquals("feat/b", switched.status?.branch)
            val switchReq = server.takeRequest()
            assertEquals("/api/v1/machines/m%2F1/git/switch", switchReq.requestUrl?.encodedPath)
            val switchJson = JsonCodec.parseToJsonElement(switchReq.body.readUtf8()).jsonObject
            assertEquals("feat/b", switchJson["branch"]?.jsonPrimitive?.contentOrNull)
            assertEquals(true, switchJson["create"]?.jsonPrimitive?.booleanOrNull)
            assertEquals("main", switchJson["from"]?.jsonPrimitive?.contentOrNull)

            // 7. POST git/stash
            server.enqueue(MockResponse().setBody("""{"status":{"is_repo":true,"branch":"feat/b"},"stashes":[{"index":0,"oid":"$validOid","message":"wip"}]}"""))
            val stashed = api.stash("m/1", "/repo", SessionGitStashRequest(op = SessionGitStashOp.DROP, index = 0, oid = validOid))
            assertEquals(1, stashed.stashes.size)
            val stashReq = server.takeRequest()
            assertEquals("/api/v1/machines/m%2F1/git/stash", stashReq.requestUrl?.encodedPath)
            val stashJson = JsonCodec.parseToJsonElement(stashReq.body.readUtf8()).jsonObject
            assertEquals("drop", stashJson["op"]?.jsonPrimitive?.contentOrNull)
            assertEquals(0, stashJson["index"]?.jsonPrimitive?.intOrNull)
            assertEquals(validOid, stashJson["oid"]?.jsonPrimitive?.contentOrNull)

            // 8. POST git/pr create (2m server budget -> 130s client timeout)
            server.enqueue(MockResponse().setBody("""{"branch":"feat/b","pr":{"number":8,"title":"New PR","state":"OPEN","draft":true,"base":"main","head":"feat/b"}}"""))
            val created = api.createPullRequest("m/1", "/repo", SessionGitPrCreateRequest("New PR", "desc", "main", draft = true))
            assertEquals(8, created.pr?.number)
            val prCreateReq = server.takeRequest()
            assertEquals("/api/v1/machines/m%2F1/git/pr", prCreateReq.requestUrl?.encodedPath)
            assertEquals(HubSessionFiles.GIT_PR_CREATE_TIMEOUT_SECONDS, timeouts.last().second)

            // 9. POST git/pr/merge (3m server budget -> 190s client timeout)
            server.enqueue(MockResponse().setBody("""{"branch":"feat/b","pr":{"number":8,"title":"New PR","state":"MERGED","base":"main","head":"feat/b"}}"""))
            val merged = api.mergePullRequest("m/1", "/repo", SessionGitPrMergeRequest(8, SessionGitMergeMethod.SQUASH))
            assertEquals(SessionGitPullRequestState.MERGED, merged.pr?.state)
            val prMergeReq = server.takeRequest()
            assertEquals("/api/v1/machines/m%2F1/git/pr/merge", prMergeReq.requestUrl?.encodedPath)
            assertEquals(HubSessionFiles.GIT_PR_MERGE_TIMEOUT_SECONDS, timeouts.last().second)
        }
    }

    @Test fun surfaces403OldHubAndConflictErrorsWithCodeAndBody() = runBlocking {
        withServer { server, api ->
            server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"read only device","code":"read_only"}"""))
            try {
                val _ = api.push("m1", "/repo")
                fail("expected 403")
            } catch (failure: HubFailure) {
                assertEquals(403, failure.status)
                assertEquals("read_only", failure.code)
            }

            for (code in listOf(404, 405, 501)) {
                server.enqueue(MockResponse().setResponseCode(code).setBody("""{"error":"not supported"}"""))
                try {
                    val _ = api.branches("m1", "/repo")
                    fail("expected $code")
                } catch (failure: HubFailure) {
                    assertEquals(code, failure.status)
                }
            }

            server.enqueue(
                MockResponse().setResponseCode(409)
                    .setBody("""{"error":"uncommitted changes differ","code":"git_conflict","files":["a.kt","b.kt"]}"""),
            )
            try {
                val _ = api.switchBranch("m1", "/repo", "main")
                fail("expected 409")
            } catch (failure: HubFailure) {
                assertEquals(409, failure.status)
                assertEquals("git_conflict", failure.code)
                assertTrue(failure.body.orEmpty().contains("a.kt"))
            }
        }
    }
}
