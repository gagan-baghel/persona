package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.GIT_REVIEW_FEATURE
import persona.core.contracts.GitReviewFileStatus
import persona.core.contracts.GitReviewScope
import persona.core.contracts.GitReviewTargetSpec

class HubSessionFilesReviewTest {
    @Test fun reviewsChangesTracksHubHelloFeatureAndEncodesGitReviewQuery() = runBlocking {
        val requests = mutableListOf<Pair<String, Long>>()
        var features = emptySet<String>()
        var status = 200
        var body = """
            {
              "root": "/repo/wt-1",
              "scope": "branch",
              "session": "sess-1",
              "base": {"hash": "111111", "short": "1111", "ref": "main"},
              "head": {"hash": "222222", "short": "2222", "branch": "persona/task-1"},
              "files": [
                {
                  "path": "src/Foo.kt",
                  "status": "modified",
                  "added": 7,
                  "deleted": 2,
                  "hunks": [{"header": "@@ -1,2 +1,7 @@", "old_start": 1, "new_start": 1, "lines": ["-old", "+new"]}]
                }
              ],
              "truncated": false
            }
        """.trimIndent()

        val api = HubSessionFiles(
            request = { path ->
                requests += path to 0L
                Response.Builder().request(Request.Builder().url("https://example.com$path").build())
                    .protocol(Protocol.HTTP_1_1).code(status).message("ok").body(body.toResponseBody()).build()
            },
            slow = { path, seconds ->
                requests += path to seconds
                Response.Builder().request(Request.Builder().url("https://example.com$path").build())
                    .protocol(Protocol.HTTP_1_1).code(status).message("ok").body(body.toResponseBody()).build()
            },
            features = { features },
        )

        assertFalse(api.reviewsChanges("m/1"))
        features = setOf(GIT_REVIEW_FEATURE)
        assertTrue(api.reviewsChanges("m/1"))

        val review = api.review(
            machineId = "m/1",
            cwd = "/repo/wt 1",
            target = GitReviewTargetSpec(
                scope = GitReviewScope.BRANCH,
                base = "origin/main",
                session = "sess-1",
                live = true,
                paths = listOf("src/Foo.kt", "README.md"),
            ),
        )
        assertEquals("/repo/wt-1", review.root)
        assertEquals(GitReviewScope.BRANCH, review.scope)
        assertEquals(1, review.files.size)
        assertEquals(GitReviewFileStatus.MODIFIED, review.files.first().status)
        assertEquals(7, review.totals().added)
        assertEquals(2, review.totals().deleted)

        val (path, timeout) = requests.last()
        assertEquals(HubSessionFiles.REVIEW_TIMEOUT_SECONDS, timeout)
        val url = ("https://example.com$path").toHttpUrl()
        assertEquals("/api/v1/machines/m%2F1/git/review", url.encodedPath)
        assertEquals("/repo/wt 1", url.queryParameter("cwd"))
        assertEquals("branch", url.queryParameter("scope"))
        assertEquals("origin/main", url.queryParameter("base"))
        assertEquals("sess-1", url.queryParameter("session"))
        assertEquals("1", url.queryParameter("live"))
        assertEquals(listOf("src/Foo.kt", "README.md"), url.queryParameterValues("path"))

        status = 404
        body = """{"error":"not found","code":"not_found"}"""
        try {
            api.review("m/1", "/repo/wt-1")
            fail("Expected HubFailure for 404")
        } catch (failure: HubFailure) {
            assertEquals(404, failure.status)
        }
    }
}
