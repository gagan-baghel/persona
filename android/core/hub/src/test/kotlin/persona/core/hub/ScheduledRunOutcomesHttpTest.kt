package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonObject
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ScheduledRunPhase
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class ScheduledRunOutcomesHttpTest {
    @Test fun runsPrefersRunStatesOverLegacyRunsAndCoversAllPhasesAndUnknownPhase() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "runs": [
                        {"id": "r_done", "kind": "routine", "ref_id": "t1", "title": "Brief", "at": "2026-12-14T00:00:00Z", "status": "ok", "phase": "succeeded", "machine_id": "mac", "session_id": "s_done"}
                      ],
                      "run_states": [
                        {"id": "r_acc", "kind": "routine", "ref_id": "t1", "title": "Brief", "at": "2026-12-14T01:05:00Z", "status": "ok", "phase": "accepted", "machine_id": "mac", "session_id": "s_exec"},
                        {"id": "r_run", "kind": "routine", "ref_id": "t1", "title": "Brief", "at": "2026-12-14T01:04:00Z", "status": "ok", "phase": "running", "machine_id": "mac", "session_id": "s_exec"},
                        {"id": "r_unc", "kind": "followup", "ref_id": "t2", "title": "Watch", "at": "2026-12-14T01:03:00Z", "status": "failed", "phase": "unconfirmed", "delivery_unknown": true, "origin_machine_id": "box", "origin_session_id": "s_src"},
                        {"id": "r_future", "kind": "routine", "ref_id": "t3", "title": "Future", "at": "2026-12-14T01:02:00Z", "status": "ok", "phase": "paused_on_user", "extra_nested": {"v": 2}},
                        {"id": "r_fail", "kind": "routine", "ref_id": "t4", "title": "Deploy", "at": "2026-12-14T01:01:00Z", "status": "failed", "phase": "failed", "error": "model_not_found"},
                        {"id": "r_skip", "kind": "routine", "ref_id": "t5", "title": "Skipped", "at": "2026-12-14T01:00:00Z", "status": "skipped", "phase": "skipped", "owner_skipped": true},
                        {"id": "r_quiet", "kind": "routine", "ref_id": "t6", "title": "Patrol", "at": "2026-12-14T00:30:00Z", "status": "ok", "phase": "succeeded", "quiet": true, "summary": "All systems healthy"},
                        {"id": "r_done", "kind": "routine", "ref_id": "t1", "title": "Brief", "at": "2026-12-14T00:00:00Z", "status": "ok", "phase": "succeeded", "machine_id": "mac", "session_id": "s_done"}
                      ]
                    }
                    """.trimIndent(),
                ),
            )

            val runs = api.runs()
            assertEquals("/api/v1/assistant/runs", server.takeRequest().requestUrl?.encodedPath)
            assertEquals(
                listOf("r_acc", "r_run", "r_unc", "r_future", "r_fail", "r_skip", "r_quiet", "r_done"),
                runs.map { it.id },
            )
            assertEquals(ScheduledRunPhase.Accepted, runs[0].resolvedPhase)
            assertEquals(ScheduledRunPhase.Running, runs[1].resolvedPhase)
            assertEquals(ScheduledRunPhase.Unconfirmed, runs[2].resolvedPhase)
            assertTrue(runs[2].deliveryUnknown)
            assertEquals("box", runs[2].originMachineId)
            assertEquals("s_src", runs[2].originSessionId)
            assertNull(runs[2].sessionId)

            assertEquals(ScheduledRunPhase.Unknown("paused_on_user"), runs[3].resolvedPhase)
            assertFalse(runs[3].resolvedPhase.isConfirmedSuccess)
            assertFalse(runs[3].resolvedPhase.isDefiniteFailure)
            assertTrue(runs[3].resolvedPhase.isUnresolved)

            assertEquals(ScheduledRunPhase.Failed, runs[4].resolvedPhase)
            assertEquals("model_not_found", runs[4].error)
            assertEquals(ScheduledRunPhase.Skipped, runs[5].resolvedPhase)
            assertTrue(runs[5].ownerSkipped)
            assertEquals(ScheduledRunPhase.Succeeded, runs[6].resolvedPhase)
            assertTrue(runs[6].quiet)
            assertEquals("All systems healthy", runs[6].summary)
            assertEquals(ScheduledRunPhase.Succeeded, runs[7].resolvedPhase)
        }
    }

    @Test fun runsFallsBackToLegacyRunsOnOlderHubAndReconcilesLateCompletion() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())

            // Older hub: no run_states and no phase fields.
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "runs": [
                        {"id": "legacy_1", "kind": "routine", "ref_id": "t1", "title": "Daily", "at": "2026-12-14T00:00:00Z", "status": "ok", "machine_id": "mac", "session_id": "s_old"}
                      ]
                    }
                    """.trimIndent(),
                ),
            )
            val legacy = api.runs()
            assertEquals(1, legacy.size)
            assertEquals(ScheduledRunPhase.LegacyRan, legacy.single().resolvedPhase)
            assertFalse(legacy.single().resolvedPhase.isConfirmedSuccess)

            // Delayed completion lifecycle: run_states starts unconfirmed with empty legacy runs, then reconciles to succeeded.
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "runs": [],
                      "run_states": [
                        {"id": "late_1", "kind": "routine", "ref_id": "t1", "title": "Daily", "at": "2026-12-14T01:00:00Z", "status": "failed", "phase": "unconfirmed", "machine_id": "mac", "session_id": "s_late"}
                      ]
                    }
                    """.trimIndent(),
                ),
            )
            val beforeReconcile = api.runs().single()
            assertEquals("late_1", beforeReconcile.id)
            assertEquals(ScheduledRunPhase.Unconfirmed, beforeReconcile.resolvedPhase)
            assertEquals("s_late", beforeReconcile.sessionId)

            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "runs": [
                        {"id": "late_1", "kind": "routine", "ref_id": "t1", "title": "Daily", "at": "2026-12-14T01:00:00Z", "status": "ok", "phase": "succeeded", "machine_id": "mac", "session_id": "s_late"}
                      ]
                    }
                    """.trimIndent(),
                ),
            )
            val afterReconcile = api.runs().single()
            assertEquals("late_1", afterReconcile.id)
            assertEquals(ScheduledRunPhase.Succeeded, afterReconcile.resolvedPhase)
            assertTrue(afterReconcile.resolvedPhase.isConfirmedSuccess)
        }
    }

    @Test fun tasksDecodesLastPhaseAndTimestampWithoutSendingThemOnSave() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "tasks": [
                        {
                          "id": "t1",
                          "title": "Morning brief",
                          "prompt": "Check updates",
                          "repeat": "daily",
                          "time": "09:00",
                          "enabled": true,
                          "last_run": "2026-12-13T01:00:00Z",
                          "last_status": "ok",
                          "last_phase": "accepted",
                          "last_phase_at": "2026-12-14T01:00:00Z"
                        }
                      ]
                    }
                    """.trimIndent(),
                ),
            )
            val task = api.tasks().single()
            server.takeRequest()
            assertEquals("accepted", task.lastPhase)
            assertEquals("2026-12-14T01:00:00Z", task.lastPhaseAt)
            assertEquals(ScheduledRunPhase.Accepted, task.resolvedLastPhase)

            server.enqueue(
                MockResponse().setBody(
                    """{"task":{"id":"t1","title":"Morning brief","prompt":"Check updates","repeat":"daily","time":"09:00","enabled":false}}""",
                ),
            )
            api.saveTask(task.copy(enabled = false))
            val sent = JsonCodec.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
            assertFalse(sent.containsKey("last_phase"))
            assertFalse(sent.containsKey("last_phase_at"))
        }
    }
}
