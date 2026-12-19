package persona.core.domain.models

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.ModelPick
import persona.core.contracts.PendingSwitch
import persona.core.contracts.Session
import persona.core.contracts.SessionCompaction
import persona.core.contracts.UndeliveredMessage
import persona.core.domain.sort.ownQueued

/**
 * A summary row landing on a conversation the app holds (#5055, riba2534's note on #5055; iOS `preservingDetails`):
 * what it leaves out stays, what it carries (the model, the effort, `model_pick`) is its own.
 */
class SummaryRowsTest {
    private val full = Session(machineId = "mac", sessionId = "c1", assistant = true, launcher = "team", permissionMode = "plan",
        bypassAvailable = true, bypassPending = true,
        effort = "high", model = "sonnet", compaction = SessionCompaction("done"), modelPick = ModelPick("team", "sonnet"),
        pendingSwitch = PendingSwitch("work"), runtime = "agentsdk")

    @Test fun aSummaryKeepsTheChatsDetailsAndBringsItsOwnPick() {
        val summary = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false, model = "opus", effort = "low",
            modelPick = ModelPick("claude", "opus"))
        val merged = summary.keepingDetails(full)
        assertEquals("team", merged.launcher)
        assertEquals("plan", merged.permissionMode)
        assertEquals(true, merged.bypassAvailable)
        assertEquals(false, merged.bypassPending)
        assertEquals(SessionCompaction("done"), merged.compaction)
        assertEquals("agentsdk", merged.runtime)
        assertEquals(PendingSwitch("work"), merged.pendingSwitch)
        assertEquals("opus", merged.model)
        assertEquals("low", merged.effort)
        assertEquals(ModelPick("claude", "opus"), merged.modelPick)
    }

    @Test fun suggestionTextAndRiskAlwaysComeFromTheSameRow() {
        for (oldRisk in listOf(false, true)) {
            val old = full.copy(suggestion = "Review the old plan", suggestionRisky = oldRisk)
            val summary = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false)
            val inherited = summary.keepingDetails(old)
            assertEquals("Review the old plan", inherited.suggestion)
            assertEquals("inherited text keeps inherited risk", oldRisk, inherited.suggestionRisky)
        }
        val old = full.copy(suggestion = "Review the old plan", suggestionRisky = true)
        for (newRisk in listOf(false, true)) {
            val summary = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false,
                suggestion = "Review the new plan", suggestionRisky = newRisk)
            val merged = summary.keepingDetails(old)
            assertEquals("Review the new plan", merged.suggestion)
            assertEquals("new text brings its own risk", newRisk, merged.suggestionRisky)
        }
    }

    @Test fun aSummaryWithoutAPickMeansItFollowsTheDefault() {
        val summary = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false)
        assertNull(summary.keepingDetails(full).modelPick)
        assertEquals("high", summary.keepingDetails(full).effort)
    }

    @Test fun aCompleteRowOrNoneHeldIsTakenAsItIs() {
        val complete = Session(machineId = "mac", sessionId = "c1", assistant = true)
        assertSame(complete, complete.keepingDetails(full))
        val summary = complete.copy(waiting = true)
        assertSame(summary, summary.keepingDetails(null))
        assertSame(summary, summary.keepingDetails(full.copy(sessionId = "other")))
    }

    @Test fun aSummaryKeepsUndeliveredButACompleteEmptyListClearsIt() {
        val kept = UndeliveredMessage("kept", "words", at = "2026-11-17T10:00:00Z", state = "waiting")
        val detailed = full.copy(undelivered = listOf(kept))
        val summary = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false)
        assertEquals(listOf(kept), summary.keepingDetails(detailed).undelivered)
        val complete = Session(machineId = "mac", sessionId = "c1", assistant = true)
        assertTrue(complete.keepingDetails(detailed).undelivered.isNullOrEmpty())
    }

    @Test fun codedStartDetailsNeverCrossAChangedRawError() {
        val oldArgs = mapOf("where" to "terminal", "launcher" to "work")
        val old = full.copy(startError = "The old launcher is missing", startErrorCode = "launcher_missing", startErrorArgs = oldArgs)
        val unchanged = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false,
            startError = old.startError).keepingDetails(old)
        assertEquals("launcher_missing", unchanged.startErrorCode)
        assertEquals(oldArgs, unchanged.startErrorArgs)

        val changed = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false,
            startError = "The checkout path is taken").keepingDetails(old)
        assertNull(changed.startErrorCode)
        assertNull(changed.startErrorArgs)

        val newCode = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false,
            startError = "The checkout path is taken", startErrorCode = "worktree_path_taken").keepingDetails(old)
        assertEquals("worktree_path_taken", newCode.startErrorCode)
        assertNull("a new code never inherits the old code's arguments", newCode.startErrorArgs)

        val newArgs = mapOf("path" to "/worktrees/task")
        val newPair = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false,
            startError = "The checkout path is taken", startErrorCode = "worktree_path_taken", startErrorArgs = newArgs)
            .keepingDetails(old)
        assertEquals("worktree_path_taken", newPair.startErrorCode)
        assertEquals(newArgs, newPair.startErrorArgs)
    }

    @Test fun clearingAStartFailureDoesNotReviveItsCodeOnLaterSummaryRows() {
        val old = full.copy(startError = "The launcher is missing", startErrorCode = "launcher_missing",
            startErrorArgs = mapOf("where" to "terminal", "launcher" to "work"))
        val cleared = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false)
            .keepingDetails(old)
        assertNull(cleared.startError)
        assertNull(cleared.startErrorCode)
        assertNull(cleared.startErrorArgs)

        val laterSummary = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false)
            .keepingDetails(cleared)
        assertNull(laterSummary.startErrorCode)
        assertNull(laterSummary.startErrorArgs)

        val completeClear = Session(machineId = "mac", sessionId = "c1", assistant = true).keepingDetails(old)
        val afterCompleteClear = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false)
            .keepingDetails(completeClear)
        assertNull(afterCompleteClear.startErrorCode)
        assertNull(afterCompleteClear.startErrorArgs)
    }

    @Test fun summaryRowPreservesServiceTierAndServiceTiersFromCompleteRow() {
        val tiers = listOf(
            persona.core.contracts.ServiceTier("default", "Standard"),
            persona.core.contracts.ServiceTier("priority", "Fast"),
        )
        val old = full.copy(serviceTier = "priority", serviceTiers = tiers)
        val kept = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false).keepingDetails(old)
        assertEquals("priority", kept.serviceTier)
        assertEquals(tiers, kept.serviceTiers)
    }

    @Test fun summaryRowKeepsAndClearsAutoDegraded() {
        val old = full.copy(permissionMode = "bypassPermissions", autoDegraded = true)
        val stillDegraded = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false, autoDegraded = true)
            .keepingDetails(old)
        assertEquals("bypassPermissions", stillDegraded.permissionMode)
        assertEquals(true, stillDegraded.autoDegraded)

        val cleared = Session(machineId = "mac", sessionId = "c1", assistant = true, waiting = false, autoDegraded = false)
            .keepingDetails(old)
        assertEquals(false, cleared.autoDegraded)
    }

    @Test fun summaryRowKeepsQueuedAndQueuedRelayedPaired() {
        val relays = (1..4).map { "来自「示例对话」（不唤醒）：第 $it 条" }
        val relayedOnly = full.copy(status = "idle", queued = relays, queuedRelayed = 4)
        val summary = Session(machineId = "mac", sessionId = "c1", assistant = true, status = "working", waiting = false)
        val mergedRelayed = summary.keepingDetails(relayedOnly)
        assertEquals(relays, mergedRelayed.queued)
        assertEquals(4, mergedRelayed.queuedRelayed)
        assertEquals("relayed-only backlog must never become ownQueued", 0, mergedRelayed.ownQueued)

        val mixed = full.copy(status = "working", queued = listOf("own-1") + relays.take(2), queuedRelayed = 2)
        val mergedMixed = summary.keepingDetails(mixed)
        assertEquals(mixed.queued, mergedMixed.queued)
        assertEquals(2, mergedMixed.queuedRelayed)
        assertEquals(1, mergedMixed.ownQueued)

        // When a summary row explicitly carries queued, it brings its own queuedRelayed rather than inheriting stale counts.
        val explicitOwn = summary.copy(queued = listOf("fresh-own"), queuedRelayed = null).keepingDetails(relayedOnly)
        assertEquals(listOf("fresh-own"), explicitOwn.queued)
        assertNull(explicitOwn.queuedRelayed)
        assertEquals(1, explicitOwn.ownQueued)

        val explicitEmpty = summary.copy(queued = emptyList(), queuedRelayed = null).keepingDetails(relayedOnly)
        assertEquals(emptyList<String>(), explicitEmpty.queued)
        assertNull(explicitEmpty.queuedRelayed)
        assertEquals(0, explicitEmpty.ownQueued)

        // A complete row clears both queued and queuedRelayed.
        val completeCleared = Session(machineId = "mac", sessionId = "c1", assistant = true, status = "working")
            .keepingDetails(relayedOnly)
        assertNull(completeCleared.queued)
        assertNull(completeCleared.queuedRelayed)
        assertEquals(0, completeCleared.ownQueued)
    }
}
