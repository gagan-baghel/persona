package persona.feature.files

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertHasClickAction
import androidx.compose.ui.test.assertHasNoClickAction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.GitReview
import persona.core.contracts.GitReviewBase
import persona.core.contracts.GitReviewFile
import persona.core.contracts.GitReviewFileStatus
import persona.core.contracts.GitReviewHunk
import persona.core.contracts.GitReviewScopeKind
import persona.core.contracts.GitReviewTargetSpec
import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.api.*
import persona.core.contracts.generated.UIPlacementBinding
import persona.core.contracts.generated.UIPlacementBucket
import persona.core.contracts.generated.UIPlacementEntry
import persona.core.contracts.generated.UIPlacementLayout
import persona.core.contracts.generated.UIPlacementRecommendation
import persona.core.contracts.generated.UIPlacementRevision
import persona.core.contracts.generated.UIPlacementScope
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.contracts.generated.UIPlacementVisibility.Hidden
import persona.core.contracts.generated.UIPlacementVisibility.More
import persona.core.contracts.generated.UIPlacementVisibility.Pinned
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.moduleapi.LocalUIPlacementState
import persona.core.moduleapi.SecondaryAction
import persona.core.moduleapi.SecondaryAction.*
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.navigation.ChatRoute
import java.io.File
import java.time.Instant
import java.time.ZoneOffset

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class GitWriteAndReviewUiTest {
    @get:Rule val rule = createComposeRule()

    private val placements = MutableStateFlow(UIPlacementEditorState())

    private fun layout(vararg choices: Pair<SecondaryAction, UIPlacementVisibility>): UIPlacementEditorState {
        val region = SecondaryPlacementRegion.FileWorkspace
        val baseline = listOf(UIPlacementBucket(UIPlacementScope("global"), region.region.id, entries = region.actions.map {
            UIPlacementEntry(it.id, UIPlacementBinding(hosts = listOf("android")), it.defaultVisibility)
        }))
        val overrides = UIPlacementBucket(UIPlacementScope("android:compact"), region.region.id, entries = choices.map { (action, value) ->
            UIPlacementEntry(action.id, visibility = value)
        })
        return UIPlacementEditorState(UIPlacementSnapshot(
            UIPlacementLayout(revision = UIPlacementRevision("accepted"), baseline = baseline, overrides = listOf(overrides)),
            UIPlacementRecommendation("current", baseline),
        ), UIPlacementAccess.Ready)
    }

    private fun showGit(machine: UiGitWriteMachine, insertReview: ((String) -> Unit)? = null) {
        rule.setContent {
            CompositionLocalProvider(LocalUIPlacementState provides placements) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    SessionFilesScreen(
                        session = ChatRoute("mac", "sess-1"),
                        cwd = machine.root,
                        api = machine,
                        onBackToChat = {},
                        onInsertPath = {},
                        onInsertReviewText = insertReview,
                        initialPane = FilesPane.Git,
                    )
                }
            }
        }
        rule.waitForIdle()
    }

    private fun assertGitActionsHidden() {
        for (tag in listOf("git-open-review", "git-open-branches", "git-open-stashes", "git-push-button", "git-stage-all")) {
            rule.onNodeWithTag(tag).assertDoesNotExist()
        }
        rule.onNodeWithText("origin/feat/session-review").assertHasNoClickAction()
        rule.onNodeWithContentDescription("File options").assertDoesNotExist()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun newActionsStayHiddenByDefaultAndOnAnOlderHubWithCachedChoices() {
        showGit(UiGitWriteMachine())
        assertGitActionsHidden()
        placements.value = layout()
        rule.waitForIdle()
        assertGitActionsHidden()
        placements.value = layout(GitBranches to Pinned, WorkspaceReview to More).copy(access = UIPlacementAccess.Unsupported)
        rule.waitForIdle()
        assertGitActionsHidden()
        rule.onNodeWithTag("git-stage-src/App.kt").assertExists()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun explicitChoicesStillRequireHubCapabilities() {
        placements.value = layout(WorkspaceReview to Pinned, GitBranches to Pinned, GitStashes to More, GitPush to More, GitStageAll to Pinned)
        showGit(UiGitWriteMachine(writable = false, reviewable = false))
        assertGitActionsHidden()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun branchRowAndButtonFollowTheSamePinAndRehideTogether() {
        showGit(UiGitWriteMachine())
        placements.value = layout(GitBranches to Pinned)
        rule.waitForIdle()
        rule.onNodeWithTag("git-open-branches").assertIsDisplayed()
        rule.onNodeWithText("origin/feat/session-review").assertHasClickAction()
        placements.value = layout(GitBranches to Hidden)
        rule.waitForIdle()
        assertGitActionsHidden()
        placements.value = layout(GitBranches to Pinned)
        rule.waitForIdle()
        rule.onNodeWithText("origin/feat/session-review").performClick()
        rule.onNodeWithTag("git-branch-search").assertIsDisplayed()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun branchButtonAndBulkStagingWorkWhenPinned() {
        val machine = UiGitWriteMachine()
        placements.value = layout(GitBranches to Pinned, GitStageAll to Pinned)
        showGit(machine)
        rule.onNodeWithTag("git-stage-all").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("git-stage-all").performClick()
        rule.waitForIdle()
        assertEquals(listOf("src/App.kt" to false, "README.md" to false, "src/App.kt" to true, "README.md" to true), machine.stageCalls)
        rule.onNodeWithTag("git-open-branches").performScrollTo().performClick()
        rule.onNodeWithTag("git-branch-search").assertIsDisplayed()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun moreKeepsBothBranchShortcutsOffThePageAndHiddenActionsOutOfTheMenu() {
        placements.value = layout(GitBranches to More)
        showGit(UiGitWriteMachine())
        rule.onNodeWithTag("git-open-branches").assertDoesNotExist()
        rule.onNodeWithText("origin/feat/session-review").assertHasNoClickAction()
        rule.onNodeWithContentDescription("File options").performClick()
        for (label in listOf("Review", "Push", "Stashes (1)", "Stage all")) {
            rule.onNodeWithText(label).assertDoesNotExist()
        }
        rule.onNodeWithText("Branches").performClick()
        rule.onNodeWithTag("git-branch-search").assertIsDisplayed()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun pushInMoreRequiresConfirmationEvenWithoutReviewSupport() {
        val machine = UiGitWriteMachine(reviewable = false)
        placements.value = layout(WorkspaceReview to Pinned, GitPush to More)
        showGit(machine)
        rule.onNodeWithTag("git-open-review").assertDoesNotExist()
        rule.onNodeWithTag("git-push-button").assertDoesNotExist()
        rule.onNodeWithContentDescription("File options").performClick()
        rule.onNodeWithText("Push").performClick()
        rule.onNodeWithText("Push changes?").assertIsDisplayed()
        assertTrue(machine.pushCalls.isEmpty())
        rule.onNodeWithText("Push").performClick()
        rule.waitForIdle()
        assertEquals(listOf(false), machine.pushCalls)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun gitWriteStageCommitPushAndConfirmationsWork() {
        val machine = UiGitWriteMachine()
        placements.value = layout(GitPush to Pinned, GitStashes to Pinned)
        showGit(machine)

        // Commit button disabled until staged & non-empty message
        rule.onNodeWithTag("git-commit-submit").performScrollTo().assertIsNotEnabled()

        // Stage the file
        rule.onNodeWithTag("git-stage-src/App.kt").performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals(listOf("src/App.kt" to false), machine.stageCalls)

        // Enter commit message and commit
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("git-commit-input")))
            .performScrollTo()
            .performTextInput("feat: wire git writes")
        rule.waitForIdle()
        rule.onNodeWithTag("git-commit-submit").performScrollTo().assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals(listOf("feat: wire git writes"), machine.commitMessages)

        // Push opens confirmation dialog first
        rule.onNodeWithTag("git-push-button").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Push changes?").assertIsDisplayed()
        assertTrue(machine.pushCalls.isEmpty())
        rule.onAllNodesWithText("Push")[1].performClick()
        rule.waitForIdle()
        assertEquals(1, machine.pushCalls.size)

        // Open Stashes and verify Drop requires confirmation
        rule.onNodeWithTag("git-open-stashes").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("git-stash-drop-0").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Drop this stash?").assertIsDisplayed()
        assertEquals(0, machine.dropCalls)
        rule.onAllNodesWithText("Drop")[1].performClick()
        rule.waitForIdle()
        assertEquals(1, machine.dropCalls)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun reviewSupportsScopesViewedLineCommentSuggestionAndDraftInsertion() {
        val machine = UiGitWriteMachine(writable = false)
        val insertedDrafts = mutableListOf<String>()
        placements.value = layout(WorkspaceReview to Pinned)
        showGit(machine) { insertedDrafts += it }
        rule.onNodeWithTag("git-open-review").performScrollTo().performClick()
        rule.waitForIdle()

        // Switch scope to Branch
        rule.onNodeWithTag("review-scope-branch").performClick()
        rule.waitForIdle()
        assertEquals("branch", machine.reviewScopes.last())

        // Tap a diff line to add a line-level comment with suggestion
        rule.onNodeWithTag("review-line-src/App.kt-new-2").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("review-comment-body-input")))
            .performTextInput("Handle blank input")
        rule.onNodeWithText("Include suggested code").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("review-comment-save").performClick()
        rule.waitForIdle()

        // Mark file as viewed
        rule.onNodeWithTag("review-viewed-src/App.kt").performScrollTo().performClick()
        rule.waitForIdle()

        // Insert review into chat draft (never auto-sends)
        rule.onNodeWithTag("review-insert-draft").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals(1, insertedDrafts.size)
        val draft = insertedDrafts.single()
        assertTrue(draft.contains("File: src/App.kt:2"))
        assertTrue(draft.contains("Handle blank input"))
        assertTrue(draft.contains("```suggestion"))
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun reviewFallsBackToCopyWhenDraftCallbackAbsent() {
        val machine = UiGitWriteMachine()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                SessionFilesScreen(
                    session = ChatRoute("mac", "sess-1"),
                    cwd = machine.root,
                    api = machine,
                    onBackToChat = {},
                    onInsertPath = {},
                    onInsertReviewText = null,
                    initialPane = FilesPane.Git,
                    initialSelection = FileSelection.Review(GitReviewScopeKind.UNCOMMITTED),
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Copy review").assertIsDisplayed()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun capture360dpEnglishShots() = capture360dpMatrix("en")

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun capture360dpChineseShots() = capture360dpMatrix("zh")

    @Config(sdk = [35], qualifiers = "ja-w360dp-h780dp-xhdpi")
    @Test fun capture360dpJapaneseShots() = capture360dpMatrix("ja")

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi", fontScale = 2f)
    @Test fun capture360dpLargeTextShots() = capture360dpMatrix("en-large")

    private fun capture360dpMatrix(language: String) {
        val dirPath = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))
            ?.takeIf(String::isNotBlank) ?: return
        val outDir = File(dirPath).apply { mkdirs() }
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var screen by mutableStateOf("git")
        val machine = UiGitWriteMachine()

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(Modifier.testTag("shot360").size(360.dp, 780.dp).background(PersonaTheme.palette.background)) {
                    CompositionLocalProvider(LocalUIPlacementState provides placements) {
                        key(screen) {
                            val selection = when (screen) {
                                "review" -> FileSelection.Review(GitReviewScopeKind.UNCOMMITTED)
                                "branches" -> FileSelection.Branches
                                "stashes" -> FileSelection.Stashes
                                "pr" -> FileSelection.PullRequest
                                else -> null
                            }
                            SessionFilesScreen(
                                session = ChatRoute("mac", "sess-1"),
                                cwd = machine.root,
                                api = machine,
                                onBackToChat = {},
                                onInsertPath = {},
                                onInsertReviewText = {},
                                initialPane = FilesPane.Git,
                                initialSelection = selection,
                            )
                        }
                    }
                }
            }
        }

        fun snap(name: String) {
            rule.waitForIdle()
            val bmp = rule.onNodeWithTag("shot360").captureToImage().asAndroidBitmap()
            File(outDir, "${name}-${language}-${style.name.lowercase()}-${if (dark) "dark" else "light"}.png")
                .outputStream().use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }

        for (s in AppStyle.entries) {
            for (d in listOf(false, true)) {
                style = s
                dark = d
                placements.value = layout()
                screen = "git"; snap("git-default")
                placements.value = layout(WorkspaceReview to Pinned, GitBranches to Pinned, GitStashes to Pinned, GitPush to Pinned, GitStageAll to Pinned)
                snap("git-write")
                screen = "review"; snap("code-review")
                if (language == "en" && s == AppStyle.Glass) {
                    screen = "branches"; snap("git-branches")
                    screen = "stashes"; snap("git-stashes")
                    screen = "pr"; snap("git-pr")
                }
            }
        }
    }
}

private class UiGitWriteMachine(private val writable: Boolean = true, private val reviewable: Boolean = true) : SessionFiles {
    val root = "/Users/dev/project"
    private val now = Instant.now()
    private fun ago(seconds: Long) = now.minusSeconds(seconds).atOffset(ZoneOffset.UTC).toString()
    private val oid = "0123456789abcdef0123456789abcdef01234567"

    val stageCalls = mutableListOf<Pair<String, Boolean>>()
    val commitMessages = mutableListOf<String>()
    val pushCalls = mutableListOf<Boolean>()
    val reviewScopes = mutableListOf<String>()
    var dropCalls = 0

    private var status = SessionGitStatus(
        isRepo = true,
        root = root,
        branch = "feat/session-review",
        head = SessionGitCommit("a1b2c3d4", "a1b2c3d", "Add review sheet", author = "Dev", date = ago(600)),
        upstream = "origin/feat/session-review",
        ahead = 1,
        stashes = 1,
        files = listOf(
            SessionGitFile("src/App.kt", index = ".", worktree = "M", added = 12, deleted = 3),
            SessionGitFile("README.md", index = "M", worktree = ".", added = 4, deleted = 0),
        ),
        commits = listOf(
            SessionGitCommit("a1b2c3d4", "a1b2c3d", "Add review sheet", author = "Dev", date = ago(600)),
            SessionGitCommit("b2c3d4e5", "b2c3d4e", "Wire Git panel", author = "Dev", date = ago(3600)),
        ),
    )

    private val stashes = mutableListOf(
        SessionGitStashEntry(0, oid, "WIP: review comment bar", ago(1200)),
    )

    private var pr = SessionGitPullRequest(
        number = 88,
        url = "https://github.com/example/repo/pull/88",
        title = "Add Android session code review and Git writes",
        state = SessionGitPullRequestState.OPEN,
        base = "main",
        head = "feat/session-review",
        mergeable = SessionGitMergeableState.MERGEABLE,
        mergeState = SessionGitMergeStateStatus.CLEAN,
        review = SessionGitReviewDecision.APPROVED,
        checks = listOf(
            SessionGitCheck("android-unit-tests", SessionGitCheckState.PASS),
            SessionGitCheck("static-guards", SessionGitCheckState.PASS),
        ),
        checksState = SessionGitChecksRollupState.PASSING,
        threads = listOf(
            SessionGitPullRequestThread(
                path = "src/App.kt",
                line = 24,
                comments = listOf(
                    SessionGitPullRequestComment("reviewer", "Consider guarding empty commit messages.", at = ago(900)),
                ),
            ),
        ),
    )

    override fun writesGit(machineId: String) = writable
    override fun reviewsChanges(machineId: String) = reviewable
    override suspend fun directory(machineId: String, cwd: String, path: String) = SessionDirectory(root)
    override suspend fun file(machineId: String, cwd: String, path: String) = SessionFileContent(path, "App.kt")
    override suspend fun status(machineId: String, cwd: String) = status
    override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff(path, "")
    override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
    override suspend fun show(machineId: String, cwd: String, hash: String) = SessionGitShow(SessionGitCommit(hash))

    override suspend fun branches(machineId: String, cwd: String) = SessionGitBranches(
        branches = listOf(
            SessionGitBranch("feat/session-review", current = true, hash = "a1b2c3d", subject = "Add review sheet", date = ago(600)),
            SessionGitBranch("main", current = false, hash = "0000111", subject = "Merge previous PR", date = ago(86400)),
            SessionGitBranch("origin/release-1.5", remote = true, hash = "2222333", subject = "Release branch", date = ago(172800)),
        ),
        defaultBranch = "main",
    )

    override suspend fun pullRequest(machineId: String, cwd: String) =
        SessionGitPullRequestAnswer(branch = status.branch.orEmpty(), pr = pr)

    override suspend fun stage(machineId: String, cwd: String, paths: List<String>, unstage: Boolean): SessionGitWriteResult {
        paths.forEach { stageCalls += it to unstage }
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
        commitMessages += message
        val c = SessionGitCommit("9999aaaa", "9999aaa", message, author = "Dev", date = ago(5))
        status = status.copy(head = c, files = emptyList(), ahead = status.ahead + 1, commits = listOf(c) + status.commits)
        return SessionGitWriteResult(status = status, commit = c)
    }

    override suspend fun push(machineId: String, cwd: String, setUpstream: Boolean): SessionGitWriteResult {
        pushCalls += setUpstream
        status = status.copy(ahead = 0)
        return SessionGitWriteResult(status = status, output = "pushed")
    }

    override suspend fun switchBranch(machineId: String, cwd: String, branch: String, create: Boolean, from: String?): SessionGitWriteResult {
        status = status.copy(branch = branch)
        return SessionGitWriteResult(status = status)
    }

    override suspend fun stash(machineId: String, cwd: String, request: SessionGitStashRequest): SessionGitWriteResult {
        when (request.op) {
            SessionGitStashOp.LIST -> return SessionGitWriteResult(stashes = stashes.toList())
            SessionGitStashOp.PUSH -> {
                stashes.add(0, SessionGitStashEntry(0, oid, request.message ?: "WIP", ago(5)))
                status = status.copy(files = emptyList(), stashes = stashes.size)
            }
            SessionGitStashOp.DROP -> {
                dropCalls++
                stashes.removeIf { it.index == request.index }
                status = status.copy(stashes = stashes.size)
            }
            SessionGitStashOp.POP -> {
                stashes.removeIf { it.index == request.index }
                status = status.copy(stashes = stashes.size)
            }
            SessionGitStashOp.APPLY, SessionGitStashOp.UNKNOWN -> Unit
        }
        return SessionGitWriteResult(status = status, stashes = stashes.toList())
    }

    override suspend fun createPullRequest(machineId: String, cwd: String, request: SessionGitPrCreateRequest): SessionGitPullRequestAnswer =
        SessionGitPullRequestAnswer(status.branch.orEmpty(), pr.copy(title = request.title, draft = request.draft))

    override suspend fun mergePullRequest(machineId: String, cwd: String, request: SessionGitPrMergeRequest): SessionGitPullRequestAnswer {
        pr = pr.copy(state = SessionGitPullRequestState.MERGED)
        return SessionGitPullRequestAnswer(status.branch.orEmpty(), pr)
    }

    override suspend fun review(machineId: String, cwd: String, target: GitReviewTargetSpec): GitReview {
        reviewScopes += target.scope
        return GitReview(
            root = root,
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
                            header = "fun render()",
                            oldStart = 1,
                            newStart = 1,
                            lines = listOf(
                                " fun render(input: String) {",
                                "-    println(input)",
                                "+    val clean = input.trim()",
                                "+    println(clean)",
                            ),
                        ),
                    ),
                ),
            ),
        )
    }
}
