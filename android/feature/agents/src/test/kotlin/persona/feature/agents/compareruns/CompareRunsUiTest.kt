package persona.feature.agents.compareruns

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.AgentState
import persona.core.contracts.GitReview
import persona.core.contracts.GitReviewBase
import persona.core.contracts.GitReviewFile
import persona.core.contracts.GitReviewFileStatus
import persona.core.contracts.GitReviewHunk
import persona.core.contracts.GitReviewScope
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.designsystem.PersonaTheme
import persona.core.domain.compareruns.CompareChangesState
import persona.core.domain.compareruns.CompareGroup
import persona.core.domain.compareruns.CompareRetryKind
import persona.core.domain.compareruns.CompareRun
import persona.core.domain.compareruns.CompareRunPhase
import persona.core.domain.compareruns.CompareRunSpec
import persona.core.domain.compareruns.CompareRunStatus
import persona.core.domain.sort.AgentPreferences

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class CompareRunsUiTest {
    @get:Rule val rule = createComposeRule()

    private val now = persona.core.contracts.parseTime("2026-12-03T20:00:00Z")!!
    private val machine = Machine(id = "m-1", name = "Studio", online = true, home = "/Users/dev")

    private fun sampleGroup(id: String = "g-1") = CompareGroup(
        id = id,
        at = now.toEpochMilli() - 120_000L,
        machineId = "m-1",
        cwd = "/Users/dev/repo",
        spec = CompareRunSpec(launcher = "claude"),
        runs = listOf(
            CompareRun(n = 1, branch = "persona/fix-1", phase = CompareRunPhase.Launched, path = "/wt/1", sid = "s-1"),
            CompareRun(n = 2, branch = "persona/fix-2", phase = CompareRunPhase.Worktree),
            CompareRun(n = 3, branch = "persona/fix-3", phase = CompareRunPhase.Failed, error = "branch exists"),
        ),
    )

    @Test fun rendersRunCardsActionsAndReviewSheet() {
        val group = sampleGroup()
        val session1 = Session(
            machineId = "m-1",
            sessionId = "s-1",
            title = "Run one title",
            cwd = "/wt/1",
            branch = "persona/fix-1",
            state = AgentState.Idle.wire,
            updatedAt = "2026-12-03T19:59:00Z",
        )
        val review1 = GitReview(
            root = "/wt/1",
            scope = GitReviewScope.BRANCH,
            base = GitReviewBase(ref = "main", short = "abc123"),
            files = listOf(
                GitReviewFile(
                    path = "src/Main.kt",
                    status = GitReviewFileStatus.MODIFIED,
                    added = 4,
                    deleted = 1,
                    hunks = listOf(GitReviewHunk(header = "@@ -1,2 +1,5 @@", lines = listOf("-old", "+new"))),
                ),
            ),
        )
        var openedSession: Session? = null
        var retriedRun: Int? = null
        var showReview by mutableStateOf(false)

        rule.setContent {
            PersonaTheme {
                CompareRunsContent(
                    group = group,
                    allGroups = listOf(group, sampleGroup(id = "g-0")),
                    loaded = true,
                    statuses = mapOf(
                        1 to CompareRunStatus.Started(session1),
                        2 to CompareRunStatus.Worktree,
                        3 to CompareRunStatus.Failed("branch exists", CompareRetryKind.Run),
                    ),
                    changesByRun = mapOf(
                        1 to CompareChangesState.Ready(files = 1, added = 4, deleted = 1, review = review1),
                    ),
                    machines = listOf(machine),
                    mutes = AgentPreferences(),
                    reviewsSupported = true,
                    now = now,
                    onBack = {},
                    onRefresh = {},
                    onOpenHistory = {},
                    onOpenSession = { openedSession = it },
                    onOpenUncertain = {},
                    onReview = { _, _, _ -> showReview = true },
                    onRetry = { retriedRun = it.n },
                    onGoAgents = {},
                )
                if (showReview) {
                    CompareRunsReviewSheet(
                        run = group.runs[0],
                        session = session1,
                        changes = CompareChangesState.Ready(1, 4, 1, review1),
                        onRefresh = {},
                        onOpenSession = { openedSession = it },
                        onDismiss = { showReview = false },
                    )
                }
            }
        }

        rule.onNodeWithTag("compareRuns.card.1").assertIsDisplayed()
        rule.onNodeWithTag("compareRuns.changes.1", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("compareRuns.open.1").performClick()
        assertEquals("s-1", openedSession?.sessionId)

        rule.onNodeWithTag("compareRuns.review.1").performClick()
        rule.onNodeWithTag("compareRuns.reviewSheet").assertIsDisplayed()
        rule.onNodeWithTag("compareRuns.reviewSheet.file.0").assertIsDisplayed()

        rule.runOnUiThread { showReview = false }
        rule.onNodeWithTag("compareRuns.retry.3").performScrollTo().performClick()
        assertEquals(3, retriedRun)
    }

    @Test fun rendersNotFoundEmptyStateAndNavigatesToAgents() {
        var wentAgents = false
        rule.setContent {
            PersonaTheme {
                CompareRunsContent(
                    group = null,
                    allGroups = emptyList(),
                    loaded = true,
                    statuses = emptyMap(),
                    changesByRun = emptyMap(),
                    machines = listOf(machine),
                    mutes = AgentPreferences(),
                    reviewsSupported = true,
                    now = now,
                    onBack = {},
                    onRefresh = {},
                    onOpenHistory = {},
                    onOpenSession = {},
                    onOpenUncertain = {},
                    onReview = { _, _, _ -> },
                    onRetry = {},
                    onGoAgents = { wentAgents = true },
                )
            }
        }

        rule.onNodeWithTag("compareRuns.empty").assertIsDisplayed()
        rule.onNodeWithTag("compareRuns.goAgents").performClick()
        assertTrue(wentAgents)
    }

    @Test fun uncertainLaunchSheetChecksReceiptReadOnlyAndOpensConfirmedSession() {
        val run = CompareRun(n = 2, branch = "persona/fix-2", phase = CompareRunPhase.Launched, launch = "l-2")
        val recovered = Session(machineId = "m-1", sessionId = "s-recovered", cwd = "/wt/2")
        var checked = false
        var opened: Session? = null

        rule.setContent {
            PersonaTheme {
                CompareUncertainLaunchSheet(
                    run = run,
                    onCheckReceipt = {
                        checked = true
                        CompareReceiptCheck.Confirmed(recovered)
                    },
                    onConfirmed = { opened = it },
                    onGoAgents = {},
                    onDismiss = {},
                )
            }
        }

        rule.onNodeWithTag("compareRuns.uncertainSheet").assertIsDisplayed()
        rule.onNodeWithTag("compareRuns.uncertainSheet.check").performClick()
        rule.waitForIdle()
        assertTrue(checked)
        assertEquals("s-recovered", opened?.sessionId)
    }
}
