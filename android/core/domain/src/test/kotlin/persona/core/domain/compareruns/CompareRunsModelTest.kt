package persona.core.domain.compareruns

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.AgentState
import persona.core.contracts.GitReview
import persona.core.contracts.GitReviewFile
import persona.core.contracts.Session
import persona.core.domain.sort.AgentPreferences

class CompareRunsModelTest {
    private val baseSpec = CompareRunSpec(launcher = "claude", model = "sonnet", effort = "high")

    private fun sampleGroup(id: String = "g-1", runs: List<CompareRun> = listOf(
        CompareRun(n = 1, branch = "persona/task-1", phase = CompareRunPhase.Waiting),
        CompareRun(n = 2, branch = "persona/task-2", phase = CompareRunPhase.Waiting),
    )) = CompareGroup(
        id = id,
        at = 1_700_000_000_000L,
        machineId = "m-1",
        cwd = "/repo",
        spec = baseSpec,
        attachments = false,
        runs = runs,
    )

    @Test fun runBranchesTrimsTrailingDashesAndSlashes() {
        assertEquals(listOf("persona/fix-1", "persona/fix-2", "persona/fix-3"), runBranches("persona/fix--", 3))
        assertEquals(listOf("persona/fix-1", "persona/fix-2"), runBranches(" persona/fix/ ", 2))
        assertTrue(runBranches("persona/fix", 0).isEmpty())
    }

    @Test fun runSessionMatchesBySidOrNormalizedWorktreePathOnSameMachine() {
        val bySid = Session(machineId = "m-1", sessionId = "s-1", cwd = "/other")
        val byPath = Session(machineId = "m-1", sessionId = "s-2", cwd = "/wt/run-2/")
        val wrongMachine = Session(machineId = "m-2", sessionId = "s-1", cwd = "/wt/run-2")

        val run1 = CompareRun(n = 1, branch = "b-1", phase = CompareRunPhase.Launched, sid = "s-1", path = "/wt/run-1")
        val run2 = CompareRun(n = 2, branch = "b-2", phase = CompareRunPhase.Launched, path = "/wt/run-2")

        assertEquals(bySid, runSession(run1, "m-1", listOf(wrongMachine, bySid, byPath)))
        assertEquals(byPath, runSession(run2, "m-1", listOf(wrongMachine, byPath)))
        assertNull(runSession(run2, "m-2", listOf(byPath)))

        val group = sampleGroup(runs = listOf(run1, run2))
        assertEquals(group, groupOfSession(listOf(group), byPath))
        assertNull(groupOfSession(listOf(group), wrongMachine))
    }

    @Test fun runStatusCoversEveryLifecycleTransition() {
        val group = sampleGroup()
        val liveSession = Session(machineId = "m-1", sessionId = "s-live", cwd = "/wt/1", state = AgentState.Working.wire)

        // 1. Live session always wins.
        val launched = CompareRun(n = 1, branch = "b-1", phase = CompareRunPhase.Launched, sid = "s-live", launch = "l-1")
        assertEquals(
            CompareRunStatus.Started(liveSession),
            runStatus(launched, group, CompareRunContext(sessions = listOf(liveSession))),
        )

        // 2. Failed run: retryable iff holds.
        val failed = CompareRun(n = 1, branch = "b-1", phase = CompareRunPhase.Failed, error = "branch exists")
        assertEquals(
            CompareRunStatus.Failed("branch exists", CompareRetryKind.Run),
            runStatus(failed, group, CompareRunContext(holds = true)),
        )
        assertEquals(
            CompareRunStatus.Failed("branch exists", null),
            runStatus(failed, group, CompareRunContext(holds = false)),
        )

        // 3. Launched without in-memory launch -> Elsewhere.
        assertEquals(
            CompareRunStatus.Elsewhere,
            runStatus(launched.copy(sid = null), group, CompareRunContext()),
        )

        // 4. Launched with uncertain failure -> NEVER retryable.
        val uncertainLaunch = CompareLaunch(
            id = "l-1", machineId = "m-1", cwd = "/wt/1", operationId = "op-1",
            phase = CompareLaunchPhase.Failed, uncertain = true, error = "",
        )
        val uncertainStatus = runStatus(
            launched.copy(sid = null),
            group,
            CompareRunContext(launches = mapOf("l-1" to uncertainLaunch), holds = true),
        )
        assertEquals(CompareRunStatus.Failed("", null, uncertain = true), uncertainStatus)
        assertFalse(uncertainStatus.isRetryable)

        // 5. Launched with definitive rejection -> Launch retry when holds.
        val rejectedLaunch = uncertainLaunch.copy(uncertain = false, error = "refused")
        val rejectedStatus = runStatus(
            launched.copy(sid = null),
            group,
            CompareRunContext(launches = mapOf("l-1" to rejectedLaunch), holds = true),
        )
        assertEquals(CompareRunStatus.Failed("refused", CompareRetryKind.Launch, uncertain = false), rejectedStatus)
        assertTrue(rejectedStatus.isRetryable)

        // 6. Waiting when active vs Stopped when inactive.
        val waiting = CompareRun(n = 1, branch = "b-1", phase = CompareRunPhase.Waiting)
        assertEquals(CompareRunStatus.Waiting, runStatus(waiting, group, CompareRunContext(active = true, holds = true)))
        assertEquals(CompareRunStatus.Stopped(retry = true), runStatus(waiting, group, CompareRunContext(active = false, holds = true)))
        assertEquals(CompareRunStatus.Stopped(retry = false), runStatus(waiting, group, CompareRunContext(active = false, holds = false)))
    }

    @Test fun codecRoundTripsCapsAtTwentyAndRejectsInvalidGroups() {
        var list = emptyList<CompareGroup>()
        for (i in 1..25) {
            list = addCompareGroup(list, sampleGroup(id = "g-$i"))
        }
        assertEquals(COMPARE_MAX_GROUPS, list.size)
        assertEquals("g-25", list.first().id)

        val encoded = CompareRunsCodec.encode(list)
        val decoded = CompareRunsCodec.decode(encoded)
        assertEquals(list, decoded)

        // Drops groups with fewer than 2 valid runs and corrupt JSON.
        assertTrue(CompareRunsCodec.decode("not json").isEmpty())
        val singleRunJson = """[{"id":"bad","at":1,"mid":"m1","cwd":"/r","spec":{"launcher":"claude"},"runs":[{"n":1,"branch":"b","phase":"waiting"}]}]"""
        assertTrue(CompareRunsCodec.decode(singleRunJson).isEmpty())
    }

    @Test fun muteChecksUseSpaceNameAndSessionKeyPath() {
        val session = Session(
            machineId = "m-1",
            sessionId = "s-1",
            spaceName = "alpha",
            state = AgentState.NeedsYou.wire,
            awaitsReply = true,
        )
        val mutedBySpace = AgentPreferences(spaces = listOf("m-1/alpha"))
        val mutedBySession = AgentPreferences(sessions = listOf("m-1/s-1"))
        val allowedInMutedSpace = AgentPreferences(spaces = listOf("m-1/alpha"), allowed = setOf("m-1/s-1"))
        val unmuted = AgentPreferences()

        assertTrue(isCompareSessionMuted(session, mutedBySpace))
        assertTrue(isCompareSessionMuted(session, mutedBySession))
        assertFalse(isCompareSessionMuted(session, allowedInMutedSpace))
        assertFalse(isCompareSessionMuted(session, unmuted))
        assertFalse(compareSessionAwaitsReply(session, mutedBySpace))
        assertTrue(compareSessionAwaitsReply(session, unmuted))

        val ready = compareChangesReady(
            GitReview(files = listOf(GitReviewFile(path = "a.kt", added = 5, deleted = 2))),
        )
        assertEquals(1, ready.files)
        assertEquals(5, ready.added)
        assertEquals(2, ready.deleted)
        assertNotNull(ready.review)
    }
}
