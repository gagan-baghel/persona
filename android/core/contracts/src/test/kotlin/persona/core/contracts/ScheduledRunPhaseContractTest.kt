package persona.core.contracts

import kotlinx.serialization.json.JsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.Run
import persona.core.contracts.api.RunHistory
import persona.core.contracts.api.ScheduledRunPhase
import persona.core.contracts.api.ScheduledTask

class ScheduledRunPhaseContractTest {
    @Test fun resolveMapsAllCanonicalPhasesAndUnknownSafely() {
        assertEquals(ScheduledRunPhase.Accepted, ScheduledRunPhase.resolve("accepted", "ok"))
        assertEquals(ScheduledRunPhase.Running, ScheduledRunPhase.resolve("running", "ok"))
        assertEquals(ScheduledRunPhase.Unconfirmed, ScheduledRunPhase.resolve("unconfirmed", "failed"))
        assertEquals(ScheduledRunPhase.Succeeded, ScheduledRunPhase.resolve("succeeded", "ok"))
        assertEquals(ScheduledRunPhase.Failed, ScheduledRunPhase.resolve("failed", "failed"))
        assertEquals(ScheduledRunPhase.Skipped, ScheduledRunPhase.resolve("skipped", "skipped"))

        val future = ScheduledRunPhase.resolve("awaiting_approval", "ok")
        assertEquals(ScheduledRunPhase.Unknown("awaiting_approval"), future)
        assertTrue(future.isUnresolved)
        assertFalse(future.isConfirmedSuccess)
        assertFalse(future.isDefiniteFailure)
    }

    @Test fun deliveryUnknownAlwaysResolvesToUnconfirmed() {
        for (phase in listOf(null, "accepted", "running", "succeeded", "failed", "unconfirmed")) {
            for (status in listOf("", "ok", "failed", "skipped")) {
                val resolved = ScheduledRunPhase.resolve(phase, status, deliveryUnknown = true)
                assertEquals("phase=$phase status=$status", ScheduledRunPhase.Unconfirmed, resolved)
                assertFalse(resolved.isConfirmedSuccess)
                assertFalse(resolved.isDefiniteFailure)
                assertTrue(resolved.isUnresolved)
            }
        }
    }

    @Test fun legacyRecordsWithoutPhaseNeverPromotePlainOkToConfirmedSuccess() {
        val plainOk = ScheduledRunPhase.resolve(null, "ok")
        assertEquals(ScheduledRunPhase.LegacyRan, plainOk)
        assertFalse(plainOk.isConfirmedSuccess)
        assertFalse(plainOk.isDefiniteFailure)
        assertFalse(plainOk.isUnresolved)

        val quietOk = ScheduledRunPhase.resolve(null, "ok", quiet = true)
        assertEquals(ScheduledRunPhase.Succeeded, quietOk)
        assertTrue(quietOk.isConfirmedSuccess)

        assertEquals(ScheduledRunPhase.Failed, ScheduledRunPhase.resolve(null, "failed"))
        assertEquals(ScheduledRunPhase.Skipped, ScheduledRunPhase.resolve(null, "skipped"))
        assertEquals(ScheduledRunPhase.Unconfirmed, ScheduledRunPhase.resolve(null, ""))
        assertEquals(ScheduledRunPhase.Unconfirmed, ScheduledRunPhase.resolve(null, "mystery"))
    }

    @Test fun runHistoryPrefersRunStatesAndFallsBackToLegacyRuns() {
        val withStates = JsonCodec.decodeFromString<RunHistory>(
            """
            {
              "runs": [],
              "run_states": [
                {
                  "id": "r1",
                  "kind": "routine",
                  "ref_id": "task_1",
                  "title": "Morning brief",
                  "at": "2026-12-14T01:00:00Z",
                  "status": "ok",
                  "phase": "accepted",
                  "machine_id": "box",
                  "session_id": "chat-1",
                  "unknown_future_field": true
                }
              ]
            }
            """.trimIndent(),
        )
        assertEquals(1, withStates.effectiveRuns().size)
        val first = withStates.effectiveRuns().single()
        assertEquals(ScheduledRunPhase.Accepted, first.resolvedPhase)
        assertEquals("chat-1", first.sessionId)

        val legacy = JsonCodec.decodeFromString<RunHistory>(
            """
            {
              "runs": [
                {"id": "r0", "kind": "routine", "ref_id": "task_1", "title": "Legacy", "status": "ok"}
              ]
            }
            """.trimIndent(),
        )
        assertNull(legacy.runStates)
        assertEquals(listOf("r0"), legacy.effectiveRuns().map { it.id })
        assertEquals(ScheduledRunPhase.LegacyRan, legacy.effectiveRuns().single().resolvedPhase)

        val nullStates = JsonCodec.decodeFromString<RunHistory>(
            """{"runs": [{"id": "r2", "status": "skipped"}], "run_states": null}""",
        )
        assertEquals(listOf("r2"), nullStates.effectiveRuns().map { it.id })

        val empty = JsonCodec.decodeFromString<RunHistory>("""{"runs": null}""")
        assertTrue(empty.effectiveRuns().isEmpty())
    }

    @Test fun taskLastPhaseAndTimestampDecodeReadOnlyAndNeverWriteBack() {
        val task = JsonCodec.decodeFromString<ScheduledTask>(
            """
            {
              "id": "task_1",
              "title": "Morning brief",
              "prompt": "Summarize updates",
              "repeat": "daily",
              "time": "09:00",
              "enabled": true,
              "last_run": "2026-12-13T01:00:00Z",
              "last_status": "ok",
              "last_phase": "running",
              "last_phase_at": "2026-12-14T01:00:05Z"
            }
            """.trimIndent(),
        )
        assertEquals("running", task.lastPhase)
        assertEquals("2026-12-14T01:00:05Z", task.lastPhaseAt)
        assertEquals(ScheduledRunPhase.Running, task.resolvedLastPhase)

        val editable = task.editable()
        assertFalse(editable.containsKey("last_phase"))
        assertFalse(editable.containsKey("last_phase_at"))
        assertEquals(JsonPrimitive("Morning brief"), editable["title"])
    }

    @Test fun runDecodesOriginChatQuietSummaryAndFallbackFields() {
        val run = JsonCodec.decodeFromString<Run>(
            """
            {
              "id": "r_lost",
              "kind": "followup",
              "ref_id": "fu_1",
              "title": "Check CI",
              "status": "failed",
              "phase": "unconfirmed",
              "delivery_unknown": true,
              "origin_machine_id": "mac",
              "origin_session_id": "src-chat",
              "owner_skipped": false,
              "quiet": false,
              "summary": "Nothing new",
              "compatibility_fallback": "legacy_task_execution",
              "conversation": "source",
              "conversation_reason": "reused"
            }
            """.trimIndent(),
        )
        assertTrue(run.deliveryUnknown)
        assertEquals("mac", run.originMachineId)
        assertEquals("src-chat", run.originSessionId)
        assertEquals("Nothing new", run.summary)
        assertEquals("legacy_task_execution", run.compatibilityFallback)
        assertEquals("source", run.conversation)
        assertEquals("reused", run.conversationReason)
        assertEquals(ScheduledRunPhase.Unconfirmed, run.resolvedPhase)
    }
}
