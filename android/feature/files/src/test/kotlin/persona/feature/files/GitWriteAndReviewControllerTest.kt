package persona.feature.files

import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.GitReview
import persona.core.contracts.GitReviewBase
import persona.core.contracts.GitReviewFile
import persona.core.contracts.GitReviewFileStatus
import persona.core.contracts.GitReviewHunk
import persona.core.contracts.GitReviewScope
import persona.core.contracts.GitReviewScopeKind
import persona.core.contracts.GitReviewTargetSpec
import persona.core.contracts.api.*
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@OptIn(ExperimentalCoroutinesApi::class)
class GitWriteAndReviewControllerTest {
    private val validOid = "0123456789abcdef0123456789abcdef01234567"

    @Test fun insertReviewTextAppendsWithoutOverwritingOrAutoSending() {
        val empty = insertReviewText(TextFieldValue(""), "Code comment 1\nFix null check")
        assertEquals("Code comment 1\nFix null check", empty.text)
        assertEquals(TextRange(empty.text.length), empty.selection)

        val existing = insertReviewText(TextFieldValue("Please address:"), "Code comment 1\nFix null check")
        assertEquals("Please address:\n\nCode comment 1\nFix null check", existing.text)
        assertEquals(TextRange(existing.text.length), existing.selection)

        val blank = insertReviewText(TextFieldValue("keep"), "   ")
        assertEquals("keep", blank.text)
    }

    @Test fun flattenHunksAndFormatReviewDraftIncludesSuggestionBlocksInFileOrder() {
        val hunks = listOf(
            GitReviewHunk(
                header = "fun greet()",
                oldStart = 10,
                newStart = 10,
                lines = listOf(" val a = 1", "-val b = 2", "+val b = 3"),
            ),
        )
        val rows = flattenReviewHunks(hunks)
        assertEquals(4, rows.size)
        assertEquals(FileLineKind.Info, rows[0].kind)
        assertNull(rows[0].target)
        assertEquals(ReviewLineSide.NEW to 10, rows[1].target)
        assertEquals(ReviewLineSide.OLD to 11, rows[2].target)
        assertEquals(ReviewLineSide.NEW to 11, rows[3].target)

        val review = GitReview(
            root = "/repo",
            scope = GitReviewScope.UNCOMMITTED,
            files = listOf(
                GitReviewFile(path = "b.kt", status = GitReviewFileStatus.MODIFIED),
                GitReviewFile(path = "a.kt", status = GitReviewFileStatus.MODIFIED),
            ),
        )
        val draft = formatReviewDraft(
            review = review,
            comments = listOf(
                ReviewLineComment("c2", "a.kt", ReviewLineSide.NEW, 5, "+val x = 1", "Prefer const"),
                ReviewLineComment("c1", "b.kt", ReviewLineSide.NEW, 11, "+val b = 3", "Use 4 instead", suggestion = "val b = 4"),
            ),
            summary = "Looks good overall.",
        )
        assertTrue(draft.indexOf("File: b.kt:11") < draft.indexOf("File: a.kt:5"))
        assertTrue(draft.contains("```suggestion\nval b = 4\n```"))
        assertTrue(draft.endsWith("Looks good overall."))
    }

    @Test fun branchValidationAndRefusalFileParsingWork() {
        assertTrue(isValidBranchName("feat/android-review_1.0"))
        assertFalse(isValidBranchName(""))
        assertFalse(isValidBranchName("-bad"))
        assertFalse(isValidBranchName("a..b"))
        assertFalse(isValidBranchName("feat with space"))

        assertEquals(listOf("a.kt", "b.kt"), parseRefusalFiles("""{"files":["a.kt","b.kt"]}"""))
        assertEquals(listOf("c.kt"), parseRefusalFiles("""{"data":{"files":["c.kt"]}}"""))
        assertEquals(emptyList<String>(), parseRefusalFiles("not json"))
    }

    @Test fun controllerDrivesGitWritesAndReviewStateMachine() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val fake = FakeGitWriteApi(validOid)
        val controller = FilesController(
            api = fake,
            machineId = "mac",
            cwd = "/repo",
            scope = this,
            computeDispatcher = dispatcher,
            ioDispatcher = dispatcher,
            sessionId = "sess-1",
            parseRefusal = { error ->
                val f = error as? HubFailure
                when (f?.status) {
                    403 -> GitWriteRefusal(GitWriteRefusalKind.READ_ONLY_403, detail = f.message)
                    404 -> GitWriteRefusal(GitWriteRefusalKind.HUB_UNSUPPORTED, detail = f.message)
                    409 -> GitWriteRefusal(
                        GitWriteRefusalKind.CODED,
                        code = SessionGitWriteErrorCode.fromWire(f.code),
                        detail = f.message,
                        files = parseRefusalFiles(f.body),
                    )
                    else -> GitWriteRefusal(GitWriteRefusalKind.OTHER, detail = error.message.orEmpty())
                }
            },
        )
        controller.start()
        runCurrent()
        advanceUntilIdle()
        assertEquals("state=${controller.state.value}", "feat/work", controller.state.value.git?.branch)

        // Stage file
        controller.stageFiles(listOf("src/App.kt"), unstage = false)
        advanceUntilIdle()
        assertEquals(1, controller.state.value.git?.stagedCount)

        // Commit staged changes
        var committedHash: String? = null
        controller.commitChanges("Add review support") { committedHash = it?.short }
        advanceUntilIdle()
        assertEquals("9999999", committedHash)
        assertEquals(0, controller.state.value.git?.files?.size)

        // Push branch
        var pushed = false
        controller.pushBranch(setUpstream = false) { pushed = true }
        advanceUntilIdle()
        assertTrue(pushed)
        assertEquals(0, controller.state.value.git?.ahead)

        // Branches + switch
        controller.loadBranches()
        advanceUntilIdle()
        assertEquals(2, controller.state.value.branches?.branches?.size)
        controller.switchToBranch("feat/next", create = true)
        advanceUntilIdle()
        assertEquals("feat/next", controller.state.value.git?.branch)

        // Stashes + drop
        controller.loadStashes()
        advanceUntilIdle()
        assertEquals(1, controller.state.value.stashes?.size)
        controller.mutateStash(SessionGitStashOp.DROP, controller.state.value.stashes!!.first())
        advanceUntilIdle()
        assertEquals(0, controller.state.value.stashes?.size)

        // PR create & merge
        controller.createPullRequest(SessionGitPrCreateRequest("Add review"))
        advanceUntilIdle()
        assertEquals(101, controller.state.value.prAnswer?.pr?.number)
        controller.mergePullRequest(SessionGitPrMergeRequest(101, SessionGitMergeMethod.SQUASH))
        advanceUntilIdle()
        assertEquals(SessionGitPullRequestState.MERGED, controller.state.value.prAnswer?.pr?.state)

        // Review scopes + viewed + line comment edit/delete
        controller.loadReview(GitReviewScopeKind.SESSION)
        advanceUntilIdle()
        assertEquals("session", fake.lastReviewTarget?.scope)
        assertEquals("sess-1", fake.lastReviewTarget?.session)
        assertEquals(1, controller.state.value.reviewState.review?.files?.size)

        controller.toggleReviewFileViewed("src/App.kt")
        assertTrue("src/App.kt" in controller.state.value.reviewState.viewedPaths)
        assertTrue("src/App.kt" in controller.state.value.reviewState.collapsedPaths)

        val comment = ReviewLineComment("id-1", "src/App.kt", ReviewLineSide.NEW, 2, "+val x = 1", "Check edge case", "val x = 2")
        controller.upsertReviewComment(comment)
        assertEquals(1, controller.state.value.reviewState.comments.size)
        controller.upsertReviewComment(comment.copy(body = "Updated comment"))
        assertEquals("Updated comment", controller.state.value.reviewState.comments.single().body)
        controller.deleteReviewComment("id-1")
        assertTrue(controller.state.value.reviewState.comments.isEmpty())

        // 409 conflict refusal surfaces files and clears busy
        fake.nextError = HubFailure(
            HubError.Server,
            message = "would overwrite local changes",
            status = 409,
            code = "git_conflict",
            body = """{"code":"git_conflict","files":["src/App.kt"]}""",
        )
        controller.switchToBranch("main", create = false)
        advanceUntilIdle()
        assertNotNull(controller.state.value.gitWriteRefusal)
        assertEquals(listOf("src/App.kt"), controller.state.value.gitWriteRefusal?.files)
        assertNull(controller.state.value.gitWriteBusy)
    }
}

private class FakeGitWriteApi(private val validOid: String) : SessionFiles {
    var status = SessionGitStatus(
        isRepo = true,
        root = "/repo",
        branch = "feat/work",
        upstream = "origin/feat/work",
        ahead = 1,
        stashes = 1,
        files = listOf(SessionGitFile("src/App.kt", index = ".", worktree = "M", added = 3, deleted = 1)),
        commits = listOf(SessionGitCommit("aaaa1111", "aaaa111", "Initial work")),
    )
    var stashes = mutableListOf(SessionGitStashEntry(0, validOid, "WIP changes"))
    var pr: SessionGitPullRequest? = null
    var lastReviewTarget: GitReviewTargetSpec? = null
    var nextError: Throwable? = null

    private fun checkError() {
        nextError?.let {
            nextError = null
            throw it
        }
    }

    override fun writesGit(machineId: String) = true
    override fun reviewsChanges(machineId: String) = true
    override suspend fun directory(machineId: String, cwd: String, path: String) = SessionDirectory(path)
    override suspend fun file(machineId: String, cwd: String, path: String) = SessionFileContent(path, "App.kt")
    override suspend fun status(machineId: String, cwd: String) = status
    override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff(path)
    override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
    override suspend fun show(machineId: String, cwd: String, hash: String) = SessionGitShow(SessionGitCommit(hash))

    override suspend fun branches(machineId: String, cwd: String) = SessionGitBranches(
        branches = listOf(
            SessionGitBranch("feat/work", current = true, hash = "aaaa111", subject = "Initial work"),
            SessionGitBranch("main", current = false, hash = "0000111", subject = "Base"),
        ),
        defaultBranch = "main",
    )

    override suspend fun pullRequest(machineId: String, cwd: String) =
        SessionGitPullRequestAnswer(branch = status.branch.orEmpty(), pr = pr)

    override suspend fun stage(machineId: String, cwd: String, paths: List<String>, unstage: Boolean): SessionGitWriteResult {
        checkError()
        status = status.copy(
            files = status.files.map { f ->
                if (f.path in paths) {
                    if (unstage) f.copy(index = ".", worktree = "M") else f.copy(index = "M", worktree = ".")
                } else f
            },
        )
        return SessionGitWriteResult(status = status)
    }

    override suspend fun commit(machineId: String, cwd: String, message: String): SessionGitWriteResult {
        checkError()
        val commit = SessionGitCommit("99999999", "9999999", message)
        status = status.copy(head = commit, files = emptyList(), ahead = status.ahead + 1, commits = listOf(commit) + status.commits)
        return SessionGitWriteResult(status = status, commit = commit)
    }

    override suspend fun push(machineId: String, cwd: String, setUpstream: Boolean): SessionGitWriteResult {
        checkError()
        status = status.copy(ahead = 0, upstream = status.upstream ?: "origin/${status.branch}")
        return SessionGitWriteResult(status = status, output = "pushed")
    }

    override suspend fun switchBranch(machineId: String, cwd: String, branch: String, create: Boolean, from: String?): SessionGitWriteResult {
        checkError()
        status = status.copy(branch = branch)
        return SessionGitWriteResult(status = status)
    }

    override suspend fun stash(machineId: String, cwd: String, request: SessionGitStashRequest): SessionGitWriteResult {
        checkError()
        when (request.op) {
            SessionGitStashOp.LIST -> return SessionGitWriteResult(stashes = stashes.toList())
            SessionGitStashOp.PUSH -> {
                stashes.add(0, SessionGitStashEntry(0, validOid, request.message ?: "WIP"))
                status = status.copy(files = emptyList(), stashes = stashes.size)
            }
            SessionGitStashOp.DROP, SessionGitStashOp.POP -> {
                stashes.removeIf { it.index == request.index }
                status = status.copy(stashes = stashes.size)
            }
            SessionGitStashOp.APPLY -> Unit
            SessionGitStashOp.UNKNOWN -> error("unknown")
        }
        return SessionGitWriteResult(status = status, stashes = stashes.toList())
    }

    override suspend fun createPullRequest(machineId: String, cwd: String, request: SessionGitPrCreateRequest): SessionGitPullRequestAnswer {
        checkError()
        pr = SessionGitPullRequest(
            number = 101,
            title = request.title,
            state = SessionGitPullRequestState.OPEN,
            draft = request.draft,
            base = request.base ?: "main",
            head = status.branch.orEmpty(),
            mergeable = SessionGitMergeableState.MERGEABLE,
            mergeState = SessionGitMergeStateStatus.CLEAN,
        )
        return SessionGitPullRequestAnswer(status.branch.orEmpty(), pr)
    }

    override suspend fun mergePullRequest(machineId: String, cwd: String, request: SessionGitPrMergeRequest): SessionGitPullRequestAnswer {
        checkError()
        pr = pr?.copy(state = SessionGitPullRequestState.MERGED)
        return SessionGitPullRequestAnswer(status.branch.orEmpty(), pr)
    }

    override suspend fun review(machineId: String, cwd: String, target: GitReviewTargetSpec): GitReview {
        checkError()
        lastReviewTarget = target
        return GitReview(
            root = "/repo",
            scope = target.scope,
            session = target.session,
            base = GitReviewBase(hash = "0000111", short = "0000111", ref = "main"),
            files = listOf(
                GitReviewFile(
                    path = "src/App.kt",
                    status = GitReviewFileStatus.MODIFIED,
                    added = 2,
                    deleted = 1,
                    hunks = listOf(
                        GitReviewHunk(
                            header = "fun main()",
                            oldStart = 1,
                            newStart = 1,
                            lines = listOf(" fun main() {", "-  println(\"old\")", "+  println(\"new\")", "+  return"),
                        ),
                    ),
                ),
            ),
        )
    }
}
