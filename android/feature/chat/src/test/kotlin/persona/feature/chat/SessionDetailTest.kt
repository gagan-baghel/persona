package persona.feature.chat

import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.*
import persona.core.domain.sort.ownQueued

class SessionDetailTest {
    @Test fun aCompleteCodexRowHydratesTheWaitingFlagOmittedByASummary() {
        val summary = Session("computer", "waiting", agent = "codex", waiting = false)
        val complete = summary.copy(waiting = null, awaitingFirstMessage = true)
        val merged = sessionWithDetail(summary, null, null, complete)
        assertTrue(merged.awaitingFirstMessage)
        assertTrue(sessionWithDetail(summary, merged, null).awaitingFirstMessage)
        assertFalse(sessionWithDetail(summary.copy(sessionId = "other"), merged, null, complete).awaitingFirstMessage)
    }
    @Test fun archivedMetadataIsAvailableOnlyForItsReadOnlyConversation() {
        for (agent in listOf("claude", "codex")) {
            val archived = Session("computer", "history", agent = agent, title = "Archived $agent",
                cwd = "/projects/app", archived = true)
            val shown = readOnlySessionMetadata(archived.key, historyReadOnly = true, archived)
            assertEquals(archived, shown)
            assertEquals("Archived $agent", shown?.displayTitle)
            assertNull(readOnlySessionMetadata(archived.key, historyReadOnly = false, archived))
            assertNull(readOnlySessionMetadata(SessionKey("other", "history"), historyReadOnly = true, archived))
            assertNull(readOnlySessionMetadata(SessionKey("computer", "other"), historyReadOnly = true, archived))
            assertNull(readOnlySessionMetadata(archived.key, historyReadOnly = true, null))
        }
    }

    @Test fun summaryDoesNotEraseOpenChatDetail() {
        val held = Session("demo", "task", launcher = "example", permissionMode = "plan", effort = "high",
            model = "example-model", queued = listOf("next"), efforts = listOf("low", "high"))
        val summary = Session("demo", "task", title = "Updated", state = "working", waiting = false)
        val merged = sessionWithDetail(summary, held, null)
        assertEquals("Updated", merged.title)
        assertEquals("working", merged.state)
        assertEquals(held.launcher, merged.launcher)
        assertEquals(held.permissionMode, merged.permissionMode)
        assertEquals(held.queued, merged.queued)
        assertEquals(held.efforts, merged.efforts)
    }
    @Test fun summaryKeepsUndeliveredUntilACompleteRowClearsIt() {
        val kept = UndeliveredMessage("kept", "words", at = "2026-11-17T10:00:00Z", state = "waiting")
        val held = Session("demo", "task", undelivered = listOf(kept))
        val summary = Session("demo", "task", waiting = false)
        assertEquals(listOf(kept), sessionWithDetail(summary, held, null).undelivered)
        val complete = Session("demo", "task")
        assertTrue(sessionWithDetail(summary, held, null, complete).undelivered.isNullOrEmpty())
    }

    @Test fun infoHydratesOneSummaryAndDoesNotCrossSessionKeys() {
        val summary = Session("demo", "task", waiting = false)
        val old = Session("demo", "different", queued = listOf("unrelated"))
        val merged = sessionWithDetail(summary, old, SessionInfo(launcher = "example", permissionMode = "plan", model = "new-model"))
        assertEquals("example", merged.launcher)
        assertEquals("plan", merged.permissionMode)
        assertEquals("new-model", merged.model)
        assertNull(merged.queued)
    }
    @Test fun summaryCarriesBothQueuedRestartEdges() {
        val summary = Session("demo", "task", waiting = false)
        val queued = sessionWithDetail(summary.copy(bypassPending = true), summary, null)
        assertTrue(queued.bypassPending)
        // A later authoritative false clears the edge too, so the outcome is read without another session lookup.
        assertFalse(sessionWithDetail(summary, queued, null).bypassPending)
    }

    @Test fun legacyCompleteRowCanClearOldDetail() {
        val old = Session("demo", "task", queued = listOf("old"))
        val complete = Session("demo", "task", queued = emptyList())
        assertEquals(complete, sessionWithDetail(complete, old, null))
    }

    @Test fun summaryKeepsCompactionUntilCompleteRowConvergesIt() {
        val running = persona.core.contracts.SessionCompaction("running", startedAt = "2026-11-28T10:00:00Z")
        val done = persona.core.contracts.SessionCompaction("done", startedAt = "2026-11-28T10:00:00Z", finishedAt = "2026-11-28T10:00:10Z")
        val held = Session("demo", "task", compaction = running)
        val summary = Session("demo", "task", waiting = false)
        assertEquals(running, sessionWithDetail(summary, held, null).compaction)
        val complete = Session("demo", "task", compaction = done)
        assertEquals(done, sessionWithDetail(summary, held, null, complete).compaction)
        val obs = SessionDetailObservations(SessionKey("demo", "task"))
        obs.pushed(complete, trackSwitch = false)
        assertEquals(complete, obs.completeRow)
    }

    @Test fun summaryKeepsQueuedRelayedPairedUntilCompleteRowClearsGhostQueue() {
        val relays = (1..4).map { "来自「示例对话」（不唤醒）：第 $it 条" }
        val held = Session("demo", "task", assistant = true, status = "idle", queued = relays, queuedRelayed = 4)
        val summary = Session("demo", "task", assistant = true, status = "working", state = "working", waiting = false)

        // Before completeRow returns, held queued and queuedRelayed stay paired so ownQueued stays 0.
        val beforeComplete = sessionWithDetail(summary, held, null)
        assertEquals(relays, beforeComplete.queued)
        assertEquals(4, beforeComplete.queuedRelayed)
        assertEquals(0, beforeComplete.ownQueued)

        // Once completeRow returns with an empty/null queue, stale held.queued and held.queuedRelayed are cleared.
        val clearedComplete = Session("demo", "task", assistant = true, status = "working", state = "working")
        val afterComplete = sessionWithDetail(summary, beforeComplete, null, clearedComplete)
        assertNull(afterComplete.queued)
        assertNull(afterComplete.queuedRelayed)
        assertEquals(0, afterComplete.ownQueued)

        // A completeRow with mixed own + relayed items replaces both held fields atomically.
        val mixedComplete = clearedComplete.copy(queued = listOf("own-1", relays.first()), queuedRelayed = 1)
        val mergedMixed = sessionWithDetail(summary, beforeComplete, null, mixedComplete)
        assertEquals(listOf("own-1", relays.first()), mergedMixed.queued)
        assertEquals(1, mergedMixed.queuedRelayed)
        assertEquals(1, mergedMixed.ownQueued)

        // A summary accidentally passed as complete is ignored so it never wipes held details.
        val ignoredSummary = sessionWithDetail(summary, held, null, summary)
        assertEquals(relays, ignoredSummary.queued)
        assertEquals(4, ignoredSummary.queuedRelayed)
        assertEquals(0, ignoredSummary.ownQueued)
    }

    @Test fun completeRowHydratesAndClearsSiblingDetailCollectionsAndModes() {
        val port = ListeningPort(port = 3000, process = "node")
        val bg = BackgroundTask(id = "bg-1", command = "npm test", status = "running")
        val sub = Subagent(id = "sub-1", sessionId = "task@sub-1", type = "Explore", running = true)
        val flow = Workflow(taskId = "wf-1", name = "audit", status = "running", running = true)
        val tiers = listOf(ServiceTier("default", "Standard"), ServiceTier("priority", "Fast"))
        val summary = Session("demo", "task", waiting = false, status = "working")

        val fullComplete = Session(
            "demo", "task",
            launcher = "claude",
            permissionMode = "bypassPermissions",
            bypassAvailable = true,
            effort = "high",
            efforts = listOf("low", "high"),
            serviceTier = "priority",
            serviceTiers = tiers,
            ultracode = true,
            ports = listOf(port),
            queued = listOf("next"),
            queuedRelayed = null,
            background = listOf(bg),
            subagents = listOf(sub),
            workflows = listOf(flow),
        )
        val hydrated = sessionWithDetail(summary, previous = null, info = null, complete = fullComplete)
        assertEquals("claude", hydrated.launcher)
        assertEquals("bypassPermissions", hydrated.permissionMode)
        assertTrue(hydrated.bypassAvailable)
        assertEquals("high", hydrated.effort)
        assertEquals(listOf("low", "high"), hydrated.efforts)
        assertEquals("priority", hydrated.serviceTier)
        assertEquals(tiers, hydrated.serviceTiers)
        assertEquals(true, hydrated.ultracode)
        assertEquals(listOf(port), hydrated.ports)
        assertEquals(listOf("next"), hydrated.queued)
        assertEquals(listOf(bg), hydrated.background)
        assertEquals(listOf(sub), hydrated.subagents)
        assertEquals(listOf(flow), hydrated.workflows)

        // Later completeRow omits drained/stopped collections: every stale list clears rather than sticking from held.
        val drainedComplete = Session("demo", "task", launcher = "claude", permissionMode = "plan", bypassAvailable = false)
        val cleared = sessionWithDetail(summary, previous = hydrated, info = null, complete = drainedComplete)
        assertEquals("plan", cleared.permissionMode)
        assertFalse(cleared.bypassAvailable)
        assertEquals(emptyList<String>(), cleared.efforts)
        assertNull(cleared.serviceTier)
        assertEquals(emptyList<ServiceTier>(), cleared.serviceTiers)
        assertNull(cleared.ultracode)
        assertNull(cleared.ports)
        assertNull(cleared.queued)
        assertNull(cleared.background)
        assertNull(cleared.subagents)
        assertNull(cleared.workflows)

        // When completeRow omits permissionMode/effort/model, info still hydrates them.
        val sparseComplete = Session("demo", "task")
        val withInfo = sessionWithDetail(
            summary,
            previous = null,
            info = SessionInfo(launcher = "info-launcher", permissionMode = "plan", effort = "medium", model = "info-model"),
            complete = sparseComplete,
        )
        assertEquals("info-launcher", withInfo.launcher)
        assertEquals("plan", withInfo.permissionMode)
        assertEquals("medium", withInfo.effort)
        assertEquals("info-model", withInfo.model)
    }
}
