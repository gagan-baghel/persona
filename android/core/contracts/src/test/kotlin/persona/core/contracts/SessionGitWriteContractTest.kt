package persona.core.contracts

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.*

class SessionGitWriteContractTest {
    @Test fun closedEnumsFallbackToUnknownForFutureWireValues() {
        assertEquals(SessionGitStashOp.UNKNOWN, SessionGitStashOp.fromWire("future_op"))
        assertEquals(SessionGitStashOp.PUSH, SessionGitStashOp.fromWire("push"))
        assertEquals(SessionGitMergeMethod.UNKNOWN, SessionGitMergeMethod.fromWire("fast_forward"))
        assertEquals(SessionGitMergeMethod.SQUASH, SessionGitMergeMethod.fromWire("squash"))
        assertEquals(SessionGitPullRequestState.UNKNOWN, SessionGitPullRequestState.fromWire("QUEUED"))
        assertEquals(SessionGitMergeableState.UNKNOWN, SessionGitMergeableState.fromWire("PENDING"))
        assertEquals(SessionGitMergeStateStatus.UNKNOWN, SessionGitMergeStateStatus.fromWire("FUTURE_STATE"))
        assertEquals(SessionGitReviewDecision.UNKNOWN, SessionGitReviewDecision.fromWire("COMMENTED"))
        assertEquals(SessionGitCheckState.UNKNOWN, SessionGitCheckState.fromWire("cancelled"))
        assertEquals(SessionGitChecksRollupState.UNKNOWN, SessionGitChecksRollupState.fromWire("neutral"))
        assertEquals(SessionGitWriteErrorCode.UNKNOWN, SessionGitWriteErrorCode.fromWire("git_future_code"))
        assertEquals(SessionGitWriteErrorCode.GIT_STASH_CONFLICTED, SessionGitWriteErrorCode.fromWire("git_stash_conflicted"))
        assertEquals(GitReviewScopeKind.SESSION, GitReviewScopeKind.fromWire("session"))
        assertEquals(GitReviewScopeKind.UNKNOWN, GitReviewScopeKind.fromWire("future_scope"))
    }

    @Test fun pullRequestAnswerDecodesKnownAndUnknownFieldsSafely() {
        val raw = """
            {
              "branch": "feat/review",
              "pr": {
                "number": 42,
                "url": "https://github.com/example/repo/pull/42",
                "title": "Add session code review",
                "state": "OPEN",
                "draft": false,
                "base": "main",
                "head": "feat/review",
                "head_oid": "abcdef1234",
                "mergeable": "MERGEABLE",
                "merge_state": "FUTURE_MERGE_STATE",
                "review": "APPROVED",
                "auto_merge": true,
                "checks": [
                  {"name": "ci", "state": "pass", "url": "https://example.com/1"},
                  {"name": "lint", "state": "future_state"}
                ],
                "checks_state": "passing",
                "threads": [
                  {
                    "path": "src/App.kt",
                    "line": 19,
                    "outdated": false,
                    "comments": [
                      {"author": "alice", "body": "Please rename", "at": "2026-12-15T00:00:00Z"}
                    ]
                  }
                ],
                "future_field": true
              }
            }
        """.trimIndent()

        val decoded = JsonCodec.decodeFromString(SessionGitPullRequestAnswer.serializer(), raw)
        assertEquals("feat/review", decoded.branch)
        val pr = requireNotNull(decoded.pr)
        assertEquals(42, pr.number)
        assertEquals(SessionGitPullRequestState.OPEN, pr.state)
        assertEquals(SessionGitMergeableState.MERGEABLE, pr.mergeable)
        assertEquals(SessionGitMergeStateStatus.UNKNOWN, pr.mergeState)
        assertEquals(SessionGitReviewDecision.APPROVED, pr.review)
        assertTrue(pr.autoMerge)
        assertEquals(SessionGitChecksRollupState.PASSING, pr.checksState)
        assertEquals(2, pr.checks.size)
        assertEquals(SessionGitCheckState.PASS, pr.checks[0].state)
        assertEquals(SessionGitCheckState.UNKNOWN, pr.checks[1].state)
        assertEquals(1, pr.threads.size)
        assertEquals("src/App.kt", pr.threads[0].path)
        assertEquals(19, pr.threads[0].line)
    }

    @Test fun reviewSessionScopeAndTargetRefRoundTrip() {
        val raw = """
            {
              "root": "/repo",
              "scope": "session",
              "session": "sess-9",
              "base": {"hash": "1111111", "short": "1111111"},
              "target": {"hash": "2222222", "short": "2222222", "ref": "feat/x", "working": true},
              "files": []
            }
        """.trimIndent()
        val decoded = JsonCodec.decodeFromString(GitReview.serializer(), raw)
        assertEquals(GitReviewScope.SESSION, decoded.scope)
        assertEquals(GitReviewScopeKind.SESSION, decoded.scopeKind)
        assertEquals("feat/x", decoded.target?.ref)
    }

    @Test fun stashIdentityRequiresFullSha1OrSha256Hex() {
        val sha1 = "0123456789abcdef0123456789abcdef01234567"
        val sha256 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
        assertTrue(SessionGitStashEntry(0, oid = sha1, message = "wip").hasIdentity)
        assertTrue(SessionGitStashEntry(0, oid = sha256, message = "wip").hasIdentity)
        assertFalse(SessionGitStashEntry(0, oid = null, message = "wip").hasIdentity)
        assertFalse(SessionGitStashEntry(0, oid = "abcdef12", message = "wip").hasIdentity)
        assertFalse(SessionGitStashEntry(0, oid = sha1.uppercase(), message = "wip").hasIdentity)
    }

    @Test fun minimalSessionFilesDefaultsRejectGitWritesSafely() = runBlocking {
        val minimal = object : SessionFiles {
            override suspend fun directory(machineId: String, cwd: String, path: String) = throw UnsupportedOperationException()
            override suspend fun file(machineId: String, cwd: String, path: String) = throw UnsupportedOperationException()
            override suspend fun status(machineId: String, cwd: String) = throw UnsupportedOperationException()
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = throw UnsupportedOperationException()
            override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = throw UnsupportedOperationException()
            override suspend fun show(machineId: String, cwd: String, hash: String) = throw UnsupportedOperationException()
        }
        assertFalse(minimal.writesGit("m1"))
        suspend fun assertUnsupported(call: suspend () -> Any?) {
            val threw = try {
                val _ = call()
                false
            } catch (_: UnsupportedOperationException) {
                true
            }
            assertTrue(threw)
        }
        assertUnsupported { minimal.branches("m1", "/repo") }
        assertUnsupported { minimal.pullRequest("m1", "/repo") }
        assertUnsupported { minimal.stage("m1", "/repo", listOf("a.kt")) }
        assertUnsupported { minimal.commit("m1", "/repo", "msg") }
        assertUnsupported { minimal.push("m1", "/repo") }
        assertUnsupported { minimal.switchBranch("m1", "/repo", "main") }
        assertUnsupported { minimal.stash("m1", "/repo", SessionGitStashRequest(SessionGitStashOp.LIST)) }
        assertUnsupported { minimal.createPullRequest("m1", "/repo", SessionGitPrCreateRequest("t")) }
        assertUnsupported { minimal.mergePullRequest("m1", "/repo", SessionGitPrMergeRequest(1, SessionGitMergeMethod.SQUASH)) }
    }
}
