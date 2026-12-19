package persona.feature.settings

import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.launch
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ASSISTANT_CONFIGURATION_CONFLICT_CODE
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.HubCodedFailure

class LabsStateTest {
    private class FakeLabsApi(
        private var current: AssistantConfig,
        private val onUpdate: ((AssistantConfigUpdate) -> AssistantConfig)? = null,
    ) : LabsAssistantApi {
        var configCalls = 0
        val updates = mutableListOf<AssistantConfigUpdate>()

        fun setServerConfig(next: AssistantConfig) {
            current = next
        }

        override suspend fun config(): AssistantConfig {
            configCalls++
            return current
        }

        override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig {
            updates += update
            val next = onUpdate?.invoke(update) ?: current.copy(
                timelineHighlights = update.timelineHighlights ?: current.timelineHighlights,
                agentsHighlights = update.agentsHighlights ?: current.agentsHighlights,
                collaborationRoles = update.collaborationRoles ?: current.collaborationRoles,
            )
            current = next
            return next
        }
    }

    private class ConflictError(message: String = "setting changed") : Exception(message), HubCodedFailure {
        override val status: Int = 409
        override val code: String = ASSISTANT_CONFIGURATION_CONFLICT_CODE
    }

    @Test fun togglesEveryFlagWithExpectedCasAndSyncsImmediately() = runTest {
        val api = FakeLabsApi(
            AssistantConfig(
                manager = "assistant",
                timelineHighlights = false,
                agentsHighlights = false,
                collaborationRoles = false,
            ),
        )
        val synced = mutableListOf<Pair<AssistantConfig, Boolean>>()
        val controller = LabsController("assistant", api, onSynced = { cfg, fromWrite -> synced += cfg to fromWrite })

        controller.load()
        assertEquals(1, api.configCalls)
        assertEquals(1, synced.size)
        assertFalse(synced.last().second)

        controller.toggle(AssistantLabFlag.TimelineHighlights, true)
        assertEquals(AssistantConfigUpdate(timelineHighlights = true, expectedTimelineHighlights = false), api.updates[0])
        assertEquals(true, controller.state.value.valueOf(AssistantLabFlag.TimelineHighlights))
        assertEquals(LabsNoticeKind.Info, controller.state.value.notice?.kind)
        assertEquals(R.string.settings_labs_saved, controller.state.value.notice?.messageRes)
        assertTrue(synced.last().second)

        controller.toggle(AssistantLabFlag.AgentsHighlights, true)
        assertEquals(AssistantConfigUpdate(agentsHighlights = true, expectedAgentsHighlights = false), api.updates[1])
        assertEquals(true, controller.state.value.valueOf(AssistantLabFlag.AgentsHighlights))

        val roleFlag = AssistantLabFlag.CollaborationRoles
        assertFalse(roleFlag.defaultValue)
        assertEquals(false, controller.state.value.valueOf(roleFlag))
        controller.toggle(roleFlag, true)
        assertEquals(AssistantConfigUpdate(collaborationRoles = true, expectedCollaborationRoles = false), api.updates.last())
        assertEquals(true, synced.last().first.collaborationRoles)
        controller.toggle(roleFlag, false)
        assertEquals(AssistantConfigUpdate(collaborationRoles = false, expectedCollaborationRoles = true), api.updates.last())
        assertEquals(false, controller.state.value.valueOf(roleFlag))
    }

    @Test fun liveCollaborationRoleChangesWinOverEarlierReadsForTheirOwnerOnly() = runTest {
        val started = CompletableDeferred<Unit>()
        val response = CompletableDeferred<AssistantConfig>()
        val flag = AssistantLabFlag.CollaborationRoles
        val api = object : LabsAssistantApi {
            override suspend fun config(): AssistantConfig {
                started.complete(Unit)
                return response.await()
            }
            override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig = error("Unexpected write")
        }
        val controller = LabsController("work", api, initialConfig = AssistantConfig(manager = "work", collaborationRoles = false))
        val load = launch { controller.load() }
        started.await()
        controller.syncCollaborationRoles(AssistantConfig(manager = "other", collaborationRoles = true))
        assertEquals(false, controller.state.value.valueOf(flag))
        controller.syncCollaborationRoles(AssistantConfig(manager = "work", collaborationRoles = true))
        response.complete(AssistantConfig(manager = "work", collaborationRoles = false))
        load.join()
        assertEquals(true, controller.state.value.valueOf(flag))
    }

    @Test fun conflict409AutoRefreshesAuthoritativeConfigAndShowsNonSilentNotice() = runTest {
        lateinit var api: FakeLabsApi
        api = FakeLabsApi(
            current = AssistantConfig(
                manager = "assistant",
                timelineHighlights = true,
                agentsHighlights = false,
            ),
            onUpdate = {
                api.setServerConfig(
                    AssistantConfig(
                        manager = "assistant",
                        timelineHighlights = false,
                        agentsHighlights = true,
                    ),
                )
                throw ConflictError()
            },
        )
        val synced = mutableListOf<AssistantConfig>()
        val controller = LabsController("assistant", api, onSynced = { cfg, _ -> synced += cfg })

        controller.load()
        assertEquals(1, api.configCalls)

        controller.toggle(AssistantLabFlag.TimelineHighlights, false)
        // Expected CAS was sent, 409 triggered automatic refresh, latest values synced, error notice surfaced.
        assertEquals(AssistantConfigUpdate(timelineHighlights = false, expectedTimelineHighlights = true), api.updates.single())
        assertEquals(2, api.configCalls)
        assertEquals(false, controller.state.value.valueOf(AssistantLabFlag.TimelineHighlights))
        assertEquals(true, controller.state.value.valueOf(AssistantLabFlag.AgentsHighlights))
        assertTrue(controller.state.value.savingFlags.isEmpty())
        assertEquals(LabsNoticeKind.Error, controller.state.value.notice?.kind)
        assertEquals(R.string.settings_labs_conflict, controller.state.value.notice?.messageRes)
        assertEquals(true, synced.last().agentsHighlights)
    }

    @Test fun nonConflictFailureKeepsConfirmedValueAndShowsErrorNotice() = runTest {
        val api = FakeLabsApi(
            current = AssistantConfig(manager = "assistant", timelineHighlights = true),
            onUpdate = { throw IllegalStateException("hub offline") },
        )
        val controller = LabsController("assistant", api)
        controller.load()

        controller.toggle(AssistantLabFlag.TimelineHighlights, false)
        assertEquals(true, controller.state.value.valueOf(AssistantLabFlag.TimelineHighlights))
        assertTrue(controller.state.value.savingFlags.isEmpty())
        assertEquals(LabsNoticeKind.Error, controller.state.value.notice?.kind)
        assertEquals(R.string.settings_labs_save_failed, controller.state.value.notice?.messageRes)
        assertEquals("hub offline", controller.state.value.notice?.detail)
    }

    @Test fun olderHubNullFlagsNeverSendWrites() = runTest {
        val api = FakeLabsApi(AssistantConfig(manager = "assistant"))
        val controller = LabsController("assistant", api)
        controller.load()

        for (flag in AssistantLabFlag.entries) {
            assertNull(controller.state.value.valueOf(flag))
            controller.toggle(flag, true)
            controller.toggle(flag, false)
        }
        assertTrue(api.updates.isEmpty())
    }

    @Test fun demoNullApiPerformsZeroNetworkWork() = runTest {
        val controller = LabsController("assistant", api = null)
        controller.load()
        controller.toggle(AssistantLabFlag.TimelineHighlights, false)
        assertFalse(controller.state.value.loading)
        assertNull(controller.state.value.config)
        assertNull(controller.state.value.notice)
    }
}
