package persona.core.contracts

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.SessionFiles

class GitReviewContractTest {
    @Test fun unknownWireEnumsMapToUnknownAndExtraFieldsAreIgnored() {
        val raw = """
            {
              "root": "/repo",
              "scope": "future_scope",
              "base": {"hash": "abc123", "short": "abc1", "ref": "main", "future_base": true},
              "head": {"hash": "def456", "short": "def4", "branch": "persona/task-1"},
              "files": [
                {
                  "path": "src/App.kt",
                  "status": "added",
                  "added": 12,
                  "deleted": 0,
                  "hunks": [{"header": "@@ -0,0 +1,2 @@", "old_start": 0, "new_start": 1, "lines": ["+a", "+b"]}],
                  "future_file": 42
                },
                {
                  "path": "src/Weird.kt",
                  "status": "brand_new_status",
                  "added": 3,
                  "deleted": 5,
                  "big": true
                }
              ],
              "truncated": true,
              "future_root": "ignored"
            }
        """.trimIndent()

        val decoded = JsonCodec.decodeFromString(GitReview.serializer(), raw)
        assertEquals(GitReviewScope.UNKNOWN, decoded.scope)
        assertEquals("main", decoded.base.ref)
        assertEquals("persona/task-1", decoded.head?.branch)
        assertTrue(decoded.truncated)
        assertEquals(2, decoded.files.size)
        assertEquals(GitReviewFileStatus.ADDED, decoded.files[0].status)
        assertEquals(GitReviewFileStatus.UNKNOWN, decoded.files[1].status)
        assertTrue(decoded.files[1].big)
        assertEquals(GitReviewTotals(files = 2, added = 15, deleted = 5), decoded.totals())
    }

    @Test fun validBranchScopePreservedOnRoundTrip() {
        val sample = GitReview(
            root = "/repo",
            scope = GitReviewScope.BRANCH,
            session = "s-1",
            base = GitReviewBase(hash = "111", short = "111", ref = "origin/main"),
            files = listOf(
                GitReviewFile(path = "a.kt", status = GitReviewFileStatus.MODIFIED, added = 4, deleted = 1),
            ),
        )
        val json = JsonCodec.encodeToString(GitReview.serializer(), sample)
        val roundTripped = JsonCodec.decodeFromString(GitReview.serializer(), json)
        assertEquals(sample, roundTripped)
        assertEquals(GitReviewTotals(1, 4, 1), roundTripped.totals())
    }

    @Test fun sessionFilesDefaultsRejectReviewSafely() = runBlocking {
        val minimal = object : SessionFiles {
            override suspend fun directory(machineId: String, cwd: String, path: String) = throw UnsupportedOperationException()
            override suspend fun file(machineId: String, cwd: String, path: String) = throw UnsupportedOperationException()
            override suspend fun status(machineId: String, cwd: String) = throw UnsupportedOperationException()
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = throw UnsupportedOperationException()
            override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = throw UnsupportedOperationException()
            override suspend fun show(machineId: String, cwd: String, hash: String) = throw UnsupportedOperationException()
            override suspend fun stat(machineId: String, cwd: String, paths: List<String>) = throw UnsupportedOperationException()
        }
        assertFalse(minimal.reviewsChanges("m-1"))
        val threw = try {
            minimal.review("m-1", "/repo")
            false
        } catch (_: UnsupportedOperationException) {
            true
        }
        assertTrue(threw)
    }
}
